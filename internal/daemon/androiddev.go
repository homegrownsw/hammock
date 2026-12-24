package daemon

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/homegrownsw/hammock/internal/androiddevice"
	"github.com/homegrownsw/hammock/internal/hammockconfig"
	"github.com/homegrownsw/hammock/internal/iosdevice"
)

// Device panes for Android phones, tablets and TVs ("adb:SERIAL"), as
// device.go's are for iPhones: the daemon drives the device, the simulator
// host shows its picture (and encodes it for remote viewers).
//
//   - Finding it: adb devices -l, every few seconds; its name, model and
//     screen from getprop, settings and wm.
//   - The picture and input: scrcpy's server on the device
//     (internal/androiddevice), its H.264 stream passed on to the host over a
//     Unix socket of the device's own (run/adb-<hash>.sock), which the host
//     decodes with VideoToolbox; touches go live (down, move, up), with keys,
//     text and the clipboard, on its control socket. Without the server (a
//     build without it), screenshots a couple of times a second, and adb's
//     input for touches and keys.
//   - Apps, URLs, rotation and the view hierarchy: adb.
//
// One adbDevice per device, whatever number of panes show it. Agents use it
// only with a timed grant (devicegrants.go), as an iPhone.

type adbHub struct {
	d       *Daemon
	mu      sync.Mutex
	devices map[string]*adbDevice // by serial
	panes   map[string]string     // pane → serial
}

func newADBHub(d *Daemon) *adbHub {
	return &adbHub{d: d, devices: map[string]*adbDevice{}, panes: map[string]string{}}
}

type adbDevice struct {
	hub    *adbHub
	serial string
	ctx    context.Context
	cancel context.CancelFunc
	ops    chan func()
	kick   chan struct{}
	pubMu  sync.Mutex // one publish at a time: an older state never lands after a newer one

	mu      sync.Mutex
	info    androiddevice.Device
	known   bool // info has been read from the device
	note    string
	sc      *androiddevice.Scrcpy
	vw, vh  int    // the picture's frames, in pixels, as shown
	shotW   int    // without scrcpy: the last screenshot's width, in pixels
	session []byte // the stream's last session packet, for a host that connects
	config  []byte // and its last config (SPS, PPS)
	clients map[*adbStreamClient]struct{}
	reset   time.Time // when a keyframe was last asked for
	touch   []touchPoint
	sock    string
	ln      net.Listener
}

// isAndroidDeviceID reports whether a device id names a real Android device.
func isAndroidDeviceID(id string) bool { return androiddevice.IsDevice(id) }

// isPhysicalDevice reports whether a device id names a real device, an
// iPhone's or an Android device's: a Device pane.
func isPhysicalDevice(id string) bool { return isDeviceID(id) || isAndroidDeviceID(id) }

// openDevice shows a real device in a pane, whichever kind.
func (d *Daemon) openDevice(pane, id string) {
	if isAndroidDeviceID(id) {
		d.androidDevices.open(pane, id)
		return
	}
	d.devices.open(pane, id)
}

// closeDevice ends a pane's view of its real device.
func (d *Daemon) closeDevice(pane, id string) {
	if isAndroidDeviceID(id) {
		d.androidDevices.close(pane)
		return
	}
	d.devices.close(pane)
}

// adbForTests stands in for adb in tests ("": none).
var adbForTests atomic.Pointer[string]

// adbPath is adb (the android-sdk key's SDK's, else wherever it is).
func adbPath() string {
	if p := adbForTests.Load(); p != nil {
		return *p
	}
	v, _ := hammockconfig.Value("android-sdk")
	return androiddevice.FindADB(v)
}

// scrcpyServerPath is scrcpy's server, as the simulator host carries it
// (helpers/simulator/build.sh), or, run from the repository, its cache.
func scrcpyServerPath() string {
	name := "scrcpy-server-v" + androiddevice.ScrcpyVersion
	if host := simulatorHostPath(); host != "" {
		if p := filepath.Join(filepath.Dir(host), "..", "Resources", name); fileExists(p) {
			return p
		}
	}
	if exe, err := os.Executable(); err == nil {
		if p := filepath.Join(filepath.Dir(exe), ".scrcpy", name); fileExists(p) {
			return p
		}
	}
	return ""
}

// open shows a device in a pane, starting its driver if it has none.
func (h *adbHub) open(pane, id string) {
	serial := androiddevice.Serial(id)
	h.mu.Lock()
	h.panes[pane] = serial
	ad := h.devices[serial]
	if ad == nil {
		ctx, cancel := context.WithCancel(context.Background())
		ad = &adbDevice{hub: h, serial: serial, ctx: ctx, cancel: cancel, ops: make(chan func(), 256), kick: make(chan struct{}, 1),
			clients: map[*adbStreamClient]struct{}{}}
		ad.info = androiddevice.Device{Serial: serial}
		h.devices[serial] = ad
		go ad.run()
		go ad.work()
	}
	h.mu.Unlock()
	h.d.simulators.ensure()
	ad.announce()
	go ad.publish() // callers may hold d.mu
}

// close ends a pane's view of its device; the driver (and scrcpy on the
// device) stops with its last pane, and any agent's grant to use it.
func (h *adbHub) close(pane string) {
	h.mu.Lock()
	serial := h.panes[pane]
	delete(h.panes, pane)
	var last *adbDevice
	if ad := h.devices[serial]; ad != nil && len(h.paneIDsLocked(serial)) == 0 {
		last = ad
		delete(h.devices, serial)
	}
	h.mu.Unlock()
	if last != nil {
		last.cancel()
		go func() { // callers may hold d.mu
			h.d.mu.Lock()
			h.d.endDeviceGrant(androiddevice.Prefix+serial, "its pane closed")
			h.d.mu.Unlock()
		}()
	}
}

func (h *adbHub) paneIDsLocked(serial string) []string {
	var ids []string
	for p, s := range h.panes {
		if s == serial {
			ids = append(ids, p)
		}
	}
	slices.Sort(ids)
	return ids
}

func (h *adbHub) paneIDs(serial string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.paneIDsLocked(serial)
}

// bySerial is a device's driver, if a pane shows it.
func (h *adbHub) bySerial(serial string) *adbDevice {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.devices[serial]
}

// announceAll tells a (re)started simulator host about every Android Device pane.
func (h *adbHub) announceAll() {
	h.mu.Lock()
	ads := make([]*adbDevice, 0, len(h.devices))
	for _, ad := range h.devices {
		ads = append(ads, ad)
	}
	h.mu.Unlock()
	for _, ad := range ads {
		ad.announce()
	}
}

func (ad *adbDevice) id() string { return androiddevice.Prefix + ad.serial }

func (ad *adbDevice) adb() androiddevice.ADB {
	return androiddevice.ADB{Path: adbPath(), Serial: ad.serial}
}

func (ad *adbDevice) work() {
	for {
		select {
		case <-ad.ctx.Done():
			return
		case op := <-ad.ops:
			op()
		}
	}
}

func (ad *adbDevice) enqueue(op func()) bool {
	select {
	case ad.ops <- op:
		return true
	default:
		return false
	}
}

func (ad *adbDevice) wait(d time.Duration) bool {
	select {
	case <-ad.ctx.Done():
		return false
	case <-ad.kick:
		return true
	case <-time.After(d):
		return true
	}
}

func (ad *adbDevice) poke() {
	select {
	case ad.kick <- struct{}{}:
	default:
	}
}

// name is what to call it in notes.
func (ad *adbDevice) name() string {
	ad.mu.Lock()
	defer ad.mu.Unlock()
	if ad.info.Name != "" {
		return ad.info.Name
	}
	return cmp.Or(ad.info.Model, "This device")
}

// scale is pixels of the picture per point (dp): the screen's density,
// and the picture's size against the screen's, if scrcpy made it smaller.
func (ad *adbDevice) scaleLocked() float64 {
	s := ad.info.Scale()
	long := max(ad.info.Width, ad.info.Height)
	if v := max(ad.vw, ad.vh); v > 0 && long > 0 && v < long {
		s *= float64(v) / float64(long)
	}
	return s
}

// announce tells the host how to show the device in each of its panes:
// scrcpy's stream (decoded by the host) or screenshots (jpegFrame).
func (ad *adbDevice) announce() {
	ad.mu.Lock()
	info, known, scale, sock, streaming := ad.info, ad.known, ad.scaleLocked(), ad.sock, ad.sc != nil
	ad.mu.Unlock()
	name := "" // until it's known: the pane keeps its title
	if known {
		name = info.DisplayName()
	}
	for _, pane := range ad.hub.paneIDs(ad.serial) {
		m := map[string]any{"t": "emuOpen", "id": pane, "udid": ad.id(), "name": name,
			"platform": info.Platform(), "scale": scale, "booted": known && info.Connected(), "path": ""}
		if streaming {
			m["stream"] = sock
		}
		ad.hub.d.simulators.send(m)
	}
}

// publish puts the device's state in its panes: its name and note.
func (ad *adbDevice) publish() {
	ad.pubMu.Lock()
	defer ad.pubMu.Unlock()
	ad.mu.Lock()
	info, note, known := ad.info, ad.note, ad.known
	ad.mu.Unlock()
	d := ad.hub.d
	id := ad.id()
	agents := deviceAgentsOn(id)
	for _, pid := range ad.hub.paneIDs(ad.serial) {
		d.mu.Lock()
		p := d.panes[pid]
		driver := d.deviceDriver(id)
		if p == nil {
			d.mu.Unlock()
			continue
		}
		p.mu.Lock()
		before := proto.CloneOf(p.info)
		if known && info.DisplayName() != "" {
			p.info.Title = info.DisplayName()
		} else if p.info.Title == "Simulator" {
			p.info.Title = "Android device"
		}
		p.info.DevicePhysical = true
		if known {
			p.info.DevicePlatform = info.Platform()
		} else {
			p.info.DevicePlatform = cmp.Or(p.info.DevicePlatform, "Android")
		}
		p.info.DeviceBooted = known && info.Connected()
		p.info.DeviceNote = note
		p.info.DeviceSetup = nil
		p.info.DeviceAgents = agents
		p.info.DeviceDriver = driver
		changed := !proto.Equal(before, p.info)
		p.mu.Unlock()
		if changed {
			d.paneChangedIfLive(p)
		}
		d.mu.Unlock()
	}
}

// say sets the pane's note (why it shows nothing, or what to do); empty clears it.
func (ad *adbDevice) say(note string) {
	ad.mu.Lock()
	changed := ad.note != note
	ad.note = note
	ad.mu.Unlock()
	if changed {
		ad.publish()
	}
}

// adbStateNote is what a pane says of a device adb can't use, by its state.
func adbStateNote(name, state string) string {
	switch state {
	case "":
		return name + " isn't connected. Connect it with a cable and turn on USB debugging (Settings ▸ Developer options), or pair it over Wi-Fi with Wireless debugging."
	case "unauthorized":
		return "Unlock " + name + " and allow USB debugging from this Mac."
	case "authorizing", "connecting":
		return "Connecting to " + name + "…"
	case "offline":
		return name + " is offline. Unplug it and plug it in again, or turn USB debugging off and on."
	case "no permissions":
		return "This Mac doesn't have permission to use " + name + " over USB."
	}
	return name + " can't be used now (adb says it's " + state + ")."
}

// run follows the device until its last pane closes: whether adb can reach
// it, and its picture.
func (ad *adbDevice) run() {
	log := ad.hub.d.log.With("component", "android-device", "serial", ad.serial)
	ad.listen(log)
	defer ad.stopListening()
	lastProps := time.Time{}
	for ad.ctx.Err() == nil {
		path := adbPath()
		if path == "" {
			ad.say(androiddevice.ErrNoADB.Error() + ".")
			if !ad.wait(10 * time.Second) {
				return
			}
			continue
		}
		dev, err := ad.look(path)
		if err != nil {
			log.Info("adb", "err", err)
			ad.say("Can't reach adb: " + err.Error())
			if !ad.wait(5 * time.Second) {
				return
			}
			continue
		}
		if !dev.Connected() {
			ad.setState(dev)
			ad.say(adbStateNote(ad.name(), dev.State))
			if !ad.wait(3 * time.Second) {
				return
			}
			continue
		}
		if !ad.isKnown() || time.Since(lastProps) > time.Minute {
			ctx, cancel := context.WithTimeout(ad.ctx, 20*time.Second)
			err := dev.Props(ctx, path)
			cancel()
			if err != nil {
				log.Info("getprop", "err", err)
				ad.say(adbStateNote(ad.name(), "offline"))
				if !ad.wait(3 * time.Second) {
					return
				}
				continue
			}
			lastProps = time.Now()
			ad.setInfo(dev)
		}
		ad.say("")
		if jar := scrcpyServerPath(); jar != "" {
			ad.stream(log, jar)
		} else {
			ad.screenshots(log, path)
		}
		if !ad.wait(2 * time.Second) {
			return
		}
	}
}

// look is the device as adb lists it now (State empty: not listed).
func (ad *adbDevice) look(path string) (androiddevice.Device, error) {
	ctx, cancel := context.WithTimeout(ad.ctx, 15*time.Second)
	defer cancel()
	out, err := androiddevice.ADB{Path: path}.RunGlobal(ctx, "devices", "-l")
	if err != nil {
		return androiddevice.Device{}, err
	}
	for _, dev := range androiddevice.ParseDevices(out) {
		if dev.Serial == ad.serial {
			return dev, nil
		}
	}
	return androiddevice.Device{Serial: ad.serial}, nil
}

func (ad *adbDevice) isKnown() bool {
	ad.mu.Lock()
	defer ad.mu.Unlock()
	return ad.known && ad.info.Connected()
}

// setState records that it isn't usable now, keeping what's known of it.
func (ad *adbDevice) setState(dev androiddevice.Device) {
	ad.mu.Lock()
	changed := ad.info.State != dev.State
	ad.info.State = dev.State
	if ad.info.Model == "" {
		ad.info.Model = dev.Model
	}
	ad.mu.Unlock()
	if changed {
		ad.announce()
		ad.publish()
	}
}

// setInfo records what the device said of itself.
func (ad *adbDevice) setInfo(dev androiddevice.Device) {
	ad.mu.Lock()
	changed := !ad.known || ad.info != dev
	ad.info, ad.known = dev, true
	ad.mu.Unlock()
	if changed {
		ad.announce()
		ad.publish()
	}
}

// stream shows the screen through scrcpy until it stops (the device was
// unplugged, or its pane closed).
func (ad *adbDevice) stream(log interface{ Info(string, ...any) }, jar string) {
	var logw io.Writer = io.Discard
	if f, err := os.OpenFile(filepath.Join(ad.hub.d.cfg.Dir, "logs", "android-device.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		defer f.Close()
		logw = f
	}
	ctx, cancel := context.WithTimeout(ad.ctx, 30*time.Second)
	sc, err := androiddevice.StartScrcpy(ctx, ad.adb(), jar, logw)
	cancel()
	if err != nil {
		if ad.ctx.Err() == nil {
			log.Info("scrcpy", "err", err)
			ad.say("Can't show " + ad.name() + "'s screen: " + oneLine(err.Error(), 200))
		}
		return
	}
	stop := context.AfterFunc(ad.ctx, sc.Close)
	defer stop()
	ad.mu.Lock()
	ad.sc = sc
	ad.mu.Unlock()
	ad.announce()
	for {
		p, err := sc.ReadPacket()
		if err != nil {
			if ad.ctx.Err() == nil {
				log.Info("scrcpy stream ended", "err", err)
			}
			break
		}
		ad.packet(p)
	}
	sc.Close()
	ad.mu.Lock()
	ad.sc = nil
	ad.session, ad.config = nil, nil
	ad.mu.Unlock()
	ad.announce()
}

// packet passes a packet of the stream on to the host's connections.
func (ad *adbDevice) packet(p androiddevice.Packet) {
	b := p.Encode()
	ad.mu.Lock()
	rescaled := false
	switch {
	case p.Session:
		before := ad.scaleLocked()
		ad.vw, ad.vh = p.W, p.H
		ad.session, ad.config = b, nil
		rescaled = ad.scaleLocked() != before
	case p.Config:
		ad.config = b
	}
	var lagging bool
	for c := range ad.clients {
		lagging = c.offer(p, b) || lagging
	}
	sc := ad.sc
	ask := lagging && time.Since(ad.reset) > 2*time.Second
	if ask {
		ad.reset = time.Now()
	}
	ad.mu.Unlock()
	if ask && sc != nil {
		_ = sc.Send(androiddevice.ResetVideoMsg()) // a keyframe for whoever dropped frames
	}
	if rescaled {
		ad.announce()
	}
}

// adbStreamClient is a host's connection to a device's stream.
type adbStreamClient struct {
	c       net.Conn
	out     chan []byte
	needKey bool // since joining, or dropping frames: wait for a keyframe
}

// offer queues a packet for the host; true if it's waiting for a keyframe
// because it fell behind. Callers hold ad.mu.
func (c *adbStreamClient) offer(p androiddevice.Packet, b []byte) bool {
	if c.needKey && !p.Session && !p.Config && !p.Key {
		return false
	}
	select {
	case c.out <- b:
		if p.Key {
			c.needKey = false
		}
		return false
	default:
		c.needKey = true // behind: drop frames until the next keyframe
		return true
	}
}

// streamSocket is where the host connects for a device's stream: short,
// for Unix sockets' 104-byte paths, whatever the serial.
func streamSocket(dir, serial string) string {
	h := sha256.Sum256([]byte(serial))
	return filepath.Join(dir, "run", "adb-"+hex.EncodeToString(h[:4])+".sock")
}

// listen opens the device's stream socket for the host.
func (ad *adbDevice) listen(log interface{ Info(string, ...any) }) {
	sock := streamSocket(ad.hub.d.cfg.Dir, ad.serial)
	_ = os.MkdirAll(filepath.Dir(sock), 0o700)
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		log.Info("android stream socket", "err", err)
		return
	}
	_ = os.Chmod(sock, 0o600)
	ad.mu.Lock()
	ad.sock, ad.ln = sock, ln
	ad.mu.Unlock()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go ad.serve(c)
		}
	}()
}

func (ad *adbDevice) stopListening() {
	ad.mu.Lock()
	ln, sock := ad.ln, ad.sock
	clients := ad.clients
	ad.clients = map[*adbStreamClient]struct{}{}
	ad.mu.Unlock()
	if ln != nil {
		ln.Close()
		_ = os.Remove(sock)
	}
	for c := range clients {
		c.c.Close()
	}
}

// serve sends a host's connection the stream: scrcpy's own framing (its
// codec id, then session and media packets: androiddevice.Packet), from the
// current session's config and the next keyframe on.
func (ad *adbDevice) serve(conn net.Conn) {
	c := &adbStreamClient{c: conn, out: make(chan []byte, 240), needKey: true}
	head := binary.BigEndian.AppendUint32(nil, androiddevice.CodecH264)
	ad.mu.Lock()
	if ad.ctx.Err() != nil {
		ad.mu.Unlock()
		conn.Close()
		return
	}
	head = append(head, ad.session...)
	head = append(head, ad.config...)
	ad.clients[c] = struct{}{}
	sc := ad.sc
	ad.reset = time.Now()
	ad.mu.Unlock()
	defer func() {
		ad.mu.Lock()
		delete(ad.clients, c)
		ad.mu.Unlock()
		conn.Close()
	}()
	if sc != nil {
		_ = sc.Send(androiddevice.ResetVideoMsg()) // a keyframe now, not at the next interval
	}
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write(head); err != nil {
		return
	}
	// The host only reads; this notices it going away.
	gone := make(chan struct{})
	go func() {
		var b [1]byte
		_, _ = conn.Read(b[:])
		close(gone)
	}()
	for {
		select {
		case b := <-c.out:
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if _, err := conn.Write(b); err != nil {
				return
			}
		case <-gone:
			return
		case <-ad.ctx.Done():
			return
		}
	}
}

// screenshots shows the screen without scrcpy: adb's screencap, a couple
// of times a second, until the device goes.
func (ad *adbDevice) screenshots(log interface{ Info(string, ...any) }, path string) {
	file := strings.TrimSuffix(streamSocket(ad.hub.d.cfg.Dir, ad.serial), ".sock") + ".png"
	defer func() { // a picture of someone's phone: not kept
		os.Remove(file + ".tmp")
		os.Remove(file)
	}()
	a := androiddevice.ADB{Path: path, Serial: ad.serial}
	for ad.ctx.Err() == nil {
		start := time.Now()
		ctx, cancel := context.WithTimeout(ad.ctx, 10*time.Second)
		b, err := a.Screenshot(ctx)
		cancel()
		if err != nil {
			if ad.ctx.Err() == nil {
				log.Info("screencap", "err", err)
			}
			return // look at the device again
		}
		if cfg, err := png.DecodeConfig(bytes.NewReader(b)); err == nil {
			ad.mu.Lock()
			changed := ad.shotW != cfg.Width
			ad.shotW = cfg.Width
			ad.vw, ad.vh = cfg.Width, cfg.Height
			ad.mu.Unlock()
			if changed {
				ad.announce()
			}
		}
		tmp := file + ".tmp"
		if os.WriteFile(tmp, b, 0o600) == nil && os.Rename(tmp, file) == nil {
			for _, pane := range ad.hub.paneIDs(ad.serial) {
				ad.hub.d.simulators.send(map[string]any{"t": "jpegFrame", "id": pane, "path": file})
			}
		}
		if !ad.wait(max(0, 400*time.Millisecond-time.Since(start))) {
			return
		}
	}
}

// px turns a point as the pane shows the screen into the picture's pixels,
// and the picture's size, as scrcpy takes touches.
func (ad *adbDevice) px(x, y float64) (int, int, int, int) {
	ad.mu.Lock()
	defer ad.mu.Unlock()
	s := ad.scaleLocked()
	return px(x, s), px(y, s), ad.vw, ad.vh
}

// screenPx turns a point into the screen's own pixels (adb input's, and
// uiautomator's), as it's turned now.
func (ad *adbDevice) screenPx(x, y float64) (int, int) {
	ad.mu.Lock()
	defer ad.mu.Unlock()
	s := ad.info.Scale()
	return px(x, s), px(y, s)
}

// scrcpy is its scrcpy server, if it's running.
func (ad *adbDevice) scrcpy() *androiddevice.Scrcpy {
	ad.mu.Lock()
	defer ad.mu.Unlock()
	return ad.sc
}

var errNoStream = errors.New("this needs the device's screen stream (scrcpy), which isn't running: see its pane")

// touchAt sends a finger's touch, through scrcpy.
func (ad *adbDevice) touchAt(sc *androiddevice.Scrcpy, action uint8, pointer uint64, x, y float64) error {
	sx, sy, w, h := ad.px(x, y)
	if w == 0 || h == 0 {
		return errors.New("the device's screen isn't showing yet")
	}
	pressure := 1.0
	if action == androiddevice.ActionUp {
		pressure = 0
	}
	return sc.Send(androiddevice.TouchMsg(action, pointer, sx, sy, w, h, pressure))
}

var touchActions = map[string]uint8{"down": androiddevice.ActionDown, "move": androiddevice.ActionMove, "up": androiddevice.ActionUp}

// key presses a key (an Android keycode): down, then up.
func (ad *adbDevice) key(ctx context.Context, keycode, meta int) error {
	if sc := ad.scrcpy(); sc != nil {
		if err := sc.Send(androiddevice.KeycodeMsg(androiddevice.ActionDown, keycode, 0, meta)); err != nil {
			return err
		}
		return sc.Send(androiddevice.KeycodeMsg(androiddevice.ActionUp, keycode, 0, meta))
	}
	return ad.adb().KeyEvent(ctx, keycode)
}

// playPaths plays fingers' paths (points, ms from the start) as live touches.
func (ad *adbDevice) playPaths(ctx context.Context, paths [][]struct{ X, Y, T float64 }) error {
	sc := ad.scrcpy()
	if sc == nil {
		// adb's input: one finger, from its start to its end.
		if len(paths) != 1 || len(paths[0]) == 0 {
			return errNoStream
		}
		p := paths[0]
		a, b := p[0], p[len(p)-1]
		x, y := ad.screenPx(a.X, a.Y)
		x2, y2 := ad.screenPx(b.X, b.Y)
		return ad.adb().Swipe(ctx, x, y, x2, y2, int(max(b.T-a.T, 50)))
	}
	var times []float64
	for _, path := range paths {
		for _, s := range path {
			times = append(times, s.T)
		}
	}
	slices.Sort(times)
	times = slices.Compact(times)
	if len(times) == 0 {
		return errors.New("gesture: no paths")
	}
	start := time.Now()
	down := make([]bool, len(paths))
	for _, t := range times {
		if d := time.Duration(t-times[0])*time.Millisecond - time.Since(start); d > 0 {
			select {
			case <-time.After(d):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		for i, path := range paths {
			for j, s := range path {
				if s.T != t {
					continue
				}
				action := androiddevice.ActionMove
				switch {
				case !down[i]:
					action, down[i] = androiddevice.ActionDown, true
				case j == len(path)-1:
					action = androiddevice.ActionUp
				}
				if err := ad.touchAt(sc, uint8(action), uint64(i), s.X, s.Y); err != nil {
					return err
				}
			}
		}
	}
	for i, path := range paths { // a path of one sample: down, then up where it was
		if len(path) == 1 {
			_ = ad.touchAt(sc, androiddevice.ActionUp, uint64(i), path[0].X, path[0].Y)
		}
	}
	return nil
}

// typeText types text: through scrcpy, ASCII as keys and anything else
// pasted (Android's key map has no keys for it); else adb's input.
func (ad *adbDevice) typeText(ctx context.Context, text string) error {
	sc := ad.scrcpy()
	if sc == nil {
		return ad.adb().InputText(ctx, text)
	}
	ascii := strings.IndexFunc(text, func(r rune) bool { return r > 126 }) < 0
	if !ascii {
		return sc.SetClipboard(ctx, text, true)
	}
	for _, m := range androiddevice.TextMsgs(text) {
		if err := sc.Send(m); err != nil {
			return err
		}
	}
	return nil
}

// Android's meta state for held modifiers: Shift, and ⌘ as Ctrl (Android's
// shortcuts: select all, copy, paste).
const (
	metaShift = 0x1 | 0x40
	metaCtrl  = 0x1000 | 0x2000
)

// androidCall runs an Android Device pane's operation (a person's touch,
// an agent's tap). Called in the device's queue, in order.
func (d *Daemon) androidCall(ad *adbDevice, op string, args simArgs, raw map[string]any) (any, error) {
	ctx, cancel := context.WithTimeout(ad.ctx, 5*time.Minute)
	defer cancel()
	a := ad.adb()
	ad.mu.Lock()
	platform := ad.info.Platform()
	ad.mu.Unlock()
	if err := simulatorOpRefused(platform, op); err != nil {
		return nil, err
	}
	switch op {
	case "touch":
		action, ok := touchActions[args.Phase]
		if !ok {
			return nil, fmt.Errorf("unknown touch phase %q (down, move, up)", args.Phase)
		}
		sc := ad.scrcpy()
		if sc == nil {
			return nil, ad.touchByInput(ctx, args.Phase, args.X, args.Y)
		}
		if err := ad.touchAt(sc, action, androiddevice.PointerFinger, args.X, args.Y); err != nil {
			return nil, err
		}
		if f := args.Second; f != nil { // two fingers (a pinch as it's made)
			return nil, ad.touchAt(sc, action, androiddevice.PointerVirtual, f.X, f.Y)
		}
		return nil, nil
	case "tap":
		return nil, ad.playPaths(ctx, [][]struct{ X, Y, T float64 }{{{args.X, args.Y, 0}, {args.X, args.Y, 50}}})
	case "swipe":
		ms := float64(cmp.Or(args.Ms, 300))
		path := []struct{ X, Y, T float64 }{}
		steps := max(int(ms/16), 4)
		for i := 0; i <= steps; i++ {
			f := float64(i) / float64(steps)
			path = append(path, struct{ X, Y, T float64 }{args.X + (args.X2-args.X)*f, args.Y + (args.Y2-args.Y)*f, ms * f})
		}
		return nil, ad.playPaths(ctx, [][]struct{ X, Y, T float64 }{path})
	case "pinch":
		paths := pinchPaths(args.X, args.Y, args.Scale, args.Ms)
		if paths == nil {
			return nil, errors.New("pinch: scale must be above 0 and not 1 (above 1 zooms in)")
		}
		return nil, ad.playPaths(ctx, paths)
	case "gesture":
		if len(args.Paths) == 0 {
			return nil, errors.New("gesture: no paths")
		}
		return nil, ad.playPaths(ctx, args.Paths)
	case "text":
		return nil, ad.typeText(ctx, args.Text)
	case "key":
		k, ok := androiddevice.UsageKeycode(args.Usage)
		if !ok {
			return nil, nil // a key Android has none for here
		}
		meta := 0
		if args.Shift {
			meta |= metaShift
		}
		if args.Cmd {
			meta |= metaCtrl
		}
		return nil, ad.key(ctx, k, meta)
	case "button":
		k, ok := androiddevice.Buttons[args.Name]
		if !ok {
			return nil, fmt.Errorf("unknown button %q (back, home, recents, power, volume_up, volume_down)", args.Name)
		}
		return nil, ad.key(ctx, k, 0)
	case "remote":
		return nil, ad.remote(ctx, args)
	case "rotate":
		r := a.Rotation(ctx)
		switch args.Value {
		case "left":
			r = (r + 1) % 4
		case "right":
			r = (r + 3) % 4
		default:
			v, ok := androiddevice.Rotations[args.Value]
			if !ok {
				return nil, errors.New("rotate: portrait, upside-down, landscape-left, landscape-right, left or right")
			}
			r = v
		}
		if err := a.Rotate(ctx, r); err != nil {
			return nil, err
		}
		time.Sleep(700 * time.Millisecond) // it turns, then redraws
		return nil, nil
	case "copy", "get_clipboard":
		sc := ad.scrcpy()
		if sc == nil {
			return nil, errNoStream
		}
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		text, err := sc.Clipboard(c)
		return map[string]any{"text": text}, err
	case "set_clipboard", "paste":
		sc := ad.scrcpy()
		if sc == nil {
			return nil, errNoStream
		}
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return map[string]any{"ok": true}, sc.SetClipboard(c, args.Text, op == "paste")
	case "describe", "tree":
		dump, err := a.UIDump(ctx)
		if err != nil {
			return nil, err
		}
		ad.mu.Lock()
		scale := ad.info.Scale()
		ad.mu.Unlock()
		roots, err := androiddevice.ParseUI(dump, scale)
		if err != nil {
			return nil, err
		}
		if op == "describe" {
			return map[string]any{"element": androiddevice.ElementAt(roots, args.X, args.Y)}, nil
		}
		if pkg, _ := raw["bundle"].(string); pkg != "" {
			roots = slices.DeleteFunc(roots, func(e *androiddevice.Element) bool { return e.Package != pkg })
		}
		return map[string]any{"tree": roots}, nil
	case "apps":
		all, _ := raw["all"].(bool)
		apps, err := a.Apps(ctx, all)
		return map[string]any{"apps": apps}, err
	case "install":
		path, _ := raw["path"].(string)
		if path == "" {
			return nil, errors.New("install: the path of an .apk")
		}
		pkg, err := a.Install(ctx, path)
		return map[string]any{"bundle_id": pkg}, err
	case "launch":
		app, _ := raw["app"].(string)
		var launchArgs []string
		if l, ok := raw["args"].([]any); ok {
			for _, s := range l {
				if s, ok := s.(string); ok {
					launchArgs = append(launchArgs, s)
				}
			}
		}
		if app == "" {
			return nil, errors.New("launch: an app's package name")
		}
		return map[string]any{"ok": true}, a.Launch(ctx, app, launchArgs)
	case "open_url":
		url, _ := raw["url"].(string)
		app, _ := raw["app"].(string)
		if url == "" {
			return nil, errors.New("open_url: a URL")
		}
		return map[string]any{"ok": true}, a.OpenURL(ctx, url, app)
	case "terminate":
		app, _ := raw["app"].(string)
		return map[string]any{"ok": true}, a.Terminate(ctx, app)
	case "uninstall":
		app, _ := raw["app"].(string)
		return map[string]any{"ok": true}, a.Uninstall(ctx, app)
	case "setup_retry":
		ad.say("")
		ad.poke()
		return map[string]any{"ok": true}, nil
	case "setup_team":
		return nil, errors.New("an Android device needs no team")
	}
	return nil, fmt.Errorf("an Android device pane can't %q", op)
}

// remote presses an Android TV remote's buttons.
func (ad *adbDevice) remote(ctx context.Context, args simArgs) error {
	sc := ad.scrcpy()
	press := func(k int, action uint8) error {
		if sc == nil {
			if action == androiddevice.ActionUp {
				return nil
			}
			return ad.adb().KeyEvent(ctx, k)
		}
		return sc.Send(androiddevice.KeycodeMsg(action, k, 0, 0))
	}
	if args.Phase != "" {
		k, ok := androiddevice.Remote[args.Name]
		if !ok {
			return fmt.Errorf("an Android TV remote has no %q button", args.Name)
		}
		action, ok := map[string]uint8{"down": androiddevice.ActionDown, "up": androiddevice.ActionUp}[args.Phase]
		if !ok {
			return fmt.Errorf("unknown remote phase %q (down, up)", args.Phase)
		}
		return press(k, action)
	}
	presses, err := remotePresses(args)
	if err != nil {
		return err
	}
	for i, name := range presses {
		k, ok := androiddevice.Remote[name]
		if !ok {
			return fmt.Errorf("an Android TV remote has no %q button", name)
		}
		if i > 0 {
			time.Sleep(150 * time.Millisecond)
		}
		if err := press(k, androiddevice.ActionDown); err != nil {
			return err
		}
		time.Sleep(time.Duration(cmp.Or(args.HoldMs, 60)) * time.Millisecond)
		if err := press(k, androiddevice.ActionUp); err != nil {
			return err
		}
	}
	return nil
}

// touchByInput takes a person's touch without scrcpy: played with adb's
// input when they let go (a tap, a long press or a swipe).
func (ad *adbDevice) touchByInput(ctx context.Context, phase string, x, y float64) error {
	ad.mu.Lock()
	if phase == "down" {
		ad.touch = nil
	}
	if phase != "down" && len(ad.touch) == 0 {
		ad.mu.Unlock()
		return nil
	}
	now := float64(time.Now().UnixMilli())
	ad.touch = append(ad.touch, touchPoint{x, y, now})
	if phase != "up" {
		ad.mu.Unlock()
		return nil
	}
	pts := ad.touch
	ad.touch = nil
	ad.mu.Unlock()
	a, b := pts[0], pts[len(pts)-1]
	ax, ay := ad.screenPx(a.x, a.y)
	bx, by := ad.screenPx(b.x, b.y)
	ms := int(b.t - a.t)
	if abs(bx-ax) < 10 && abs(by-ay) < 10 && ms < 400 {
		return ad.adb().Tap(ctx, ax, ay)
	}
	return ad.adb().Swipe(ctx, ax, ay, bx, by, ms)
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// androidShot is a screenshot of an Android device: the host's picture of
// it, else adb's screencap.
func (d *Daemon) androidShot(ad *adbDevice, pane string, args simArgs) ([]byte, int, int, error) {
	if r, err := d.simulators.ask(map[string]any{"t": "shot", "id": pane, "pixels": args.Pixels}, 15*time.Second); err == nil {
		if b, err := base64.StdEncoding.DecodeString(r.PNG); err == nil && len(b) > 0 {
			return b, int(r.W), int(r.H), nil
		}
	}
	ctx, cancel := context.WithTimeout(ad.ctx, 30*time.Second)
	defer cancel()
	b, err := ad.adb().Screenshot(ctx)
	if err != nil {
		return nil, 0, 0, err
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, 0, 0, err
	}
	ad.mu.Lock()
	s := ad.info.Scale()
	ad.mu.Unlock()
	if args.Pixels {
		return b, cfg.Width, cfg.Height, nil
	}
	return b, int(float64(cfg.Width) / s), int(float64(cfg.Height) / s), nil
}

// deviceAgentsOn reports whether agents may ask to use a device (its pane's
// switch, in the config file's device-agents); off, they can't see it. An
// iPhone's entry is its bare UDID, as it always has been; an Android
// device's, its full id ("adb:SERIAL").
func deviceAgentsOn(id string) bool {
	id = deviceKey(id)
	vals, _ := hammockconfig.Repeated("device-agents")
	return slices.ContainsFunc(vals, func(v string) bool { return deviceKey(v) == id })
}

// setDeviceAgentsOn turns a device's switch on or off.
func setDeviceAgentsOn(id string, on bool) error {
	id = deviceKey(id)
	vals, _ := hammockconfig.Repeated("device-agents")
	vals = slices.DeleteFunc(vals, func(v string) bool { return deviceKey(v) == id })
	if on {
		vals = append(vals, deviceAgentsEntry(id))
	}
	if len(vals) == 0 {
		return hammockconfig.Unset("device-agents")
	}
	return hammockconfig.SetRepeated("device-agents", vals)
}

// deviceAgentsEntry is how device-agents names a device.
func deviceAgentsEntry(id string) string {
	if isDeviceID(id) {
		return strings.TrimPrefix(id, "ios:")
	}
	return id
}

// deviceKey is a real device's full id, "ios:UDID" or "adb:SERIAL", whether
// it's given so or as an iPhone's bare UDID (as device.go and the config
// file name iPhones): what grants are kept by.
func deviceKey(id string) string {
	if isPhysicalDevice(id) {
		return id
	}
	return "ios:" + id
}

// realDevice is a real device as device_list gives it, either kind.
type realDevice struct {
	ID         string // "ios:UDID", "adb:SERIAL"
	UDID       string // the UDID, or adb's serial
	Name       string
	Model      string
	Platform   string // iOS, iPadOS, tvOS, Android, Android TV
	OS         string
	Connected  bool
	Connection string // USB, Wi-Fi, or empty
	State      string // an Android device's, when adb can't use it: unauthorized, offline…
}

// listRealDevices is every real device this Mac can use: the iPhones,
// iPads and Apple TVs devicectl knows, and the Android devices adb does
// (but emulators). It fails only if neither can say.
func listRealDevices(ctx context.Context) ([]realDevice, error) {
	var (
		out        []realDevice
		ios, droid []realDevice
		iosErr     error
		droidErr   error
		wg         sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		devs, err := iosdevice.List(ctx)
		iosErr = err
		for _, dev := range devs {
			ios = append(ios, realDevice{ID: iosdevice.Prefix + dev.UDID, UDID: dev.UDID, Name: dev.Name, Model: dev.Model,
				Platform: dev.Platform, OS: dev.OS, Connected: dev.Connected(),
				Connection: map[string]string{"wired": "USB", "localNetwork": "Wi-Fi"}[dev.Transport]})
		}
	}()
	go func() {
		defer wg.Done()
		path := adbPath()
		if path == "" {
			droidErr = androiddevice.ErrNoADB
			return
		}
		devs, err := androiddevice.List(ctx, path)
		droidErr = err
		for _, dev := range devs {
			rd := realDevice{ID: androiddevice.Prefix + dev.Serial, UDID: dev.Serial, Name: dev.DisplayName(), Model: dev.Model,
				Platform: dev.Platform(), OS: dev.OS, Connected: dev.Connected()}
			if dev.Connected() {
				rd.Connection = dev.Connection()
			} else {
				rd.State = dev.State
			}
			droid = append(droid, rd)
		}
	}()
	wg.Wait()
	if iosErr != nil && droidErr != nil {
		return nil, iosErr
	}
	out = append(append(out, ios...), droid...)
	return out, nil
}
