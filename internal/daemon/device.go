package daemon

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/homegrownsw/hammock/internal/hammockconfig"
	"github.com/homegrownsw/hammock/internal/iosdevice"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// Device panes: a real iPhone or iPad ("ios:UDID") in a simulator pane.
// People call them Device panes, never simulators. As with an Android
// emulator (emulator.go), the daemon drives the device and the simulator
// host only shows its picture (and encodes it for remote viewers):
//
//   - The picture: over USB, the host shows the device's screen live, as
//     macOS offers it to QuickTime (a CoreMediaIO capture device); over
//     Wi-Fi, Hammock Helper's screenshots, a few a second, which the daemon
//     writes to a file and the host shows.
//   - Input, the accessibility tree and screenshots: Hammock Helper, an
//     XCTest runner built and signed on this Mac with the person's own team
//     (internal/iosdevice), reached through CoreDevice's tunnel.
//   - Apps, the clipboard and rotation: devicectl.
//
// One devDevice per device, whatever number of panes show it. Agents use it
// only with a timed grant (devicegrants.go).

type devHub struct {
	d       *Daemon
	mu      sync.Mutex
	devices map[string]*devDevice // by UDID
	panes   map[string]string     // pane → UDID
}

func newDevHub(d *Daemon) *devHub {
	return &devHub{d: d, devices: map[string]*devDevice{}, panes: map[string]string{}}
}

type devDevice struct {
	hub    *devHub
	udid   string
	ctx    context.Context
	cancel context.CancelFunc
	ops    chan func() // its input, in order, one at a time
	kick   chan struct{}
	pubMu  sync.Mutex // one publish at a time: an older state never lands after a newer one

	mu         sync.Mutex
	info       iosdevice.Device
	known      bool // info has been read
	addr       string
	proc       *iosdevice.Process
	conn       *iosdevice.Conn
	setup      *pb.DeviceSetup
	note       string
	w, h       float64 // its screen in points, portrait
	scale      float64
	turned     int                  // UIDeviceOrientation, from the helper
	frames     int                  // Wi-Fi frames written
	touch      *touchStream         // a person's touch in progress
	team       string               // what the helper was built with
	failures   int                  // the helper's failed starts in a row
	remoteDown map[string]time.Time // an Apple TV remote's buttons held down, since when
}

// isDeviceID reports whether a device id names a real iOS device.
func isDeviceID(udid string) bool { return iosdevice.IsDevice(udid) }

// open shows a device in a pane, starting its driver if it has none.
func (h *devHub) open(pane, id string) {
	udid := iosdevice.UDID(id)
	h.mu.Lock()
	h.panes[pane] = udid
	dv := h.devices[udid]
	if dv == nil {
		ctx, cancel := context.WithCancel(context.Background())
		dv = &devDevice{hub: h, udid: udid, ctx: ctx, cancel: cancel, ops: make(chan func(), 256), kick: make(chan struct{}, 1),
			scale: 3}
		h.devices[udid] = dv
		go dv.run()
		go dv.work()
	}
	h.mu.Unlock()
	h.d.simulators.ensure()
	dv.announce()
	go dv.publish() // callers may hold d.mu
}

// close ends a pane's view of its device; the device's driver (and Hammock
// Helper on it) stops with its last pane, and any agent's grant to use it.
func (h *devHub) close(pane string) {
	h.mu.Lock()
	udid := h.panes[pane]
	delete(h.panes, pane)
	var last *devDevice
	if dv := h.devices[udid]; dv != nil && len(h.paneIDsLocked(udid)) == 0 {
		last = dv
		delete(h.devices, udid)
	}
	h.mu.Unlock()
	if last != nil {
		last.cancel()
		last.stopHelper()
		go func() { // callers may hold d.mu
			h.d.mu.Lock()
			h.d.endDeviceGrant(udid, "its pane closed")
			h.d.mu.Unlock()
		}()
	}
}

func (h *devHub) paneIDsLocked(udid string) []string {
	var ids []string
	for p, u := range h.panes {
		if u == udid {
			ids = append(ids, p)
		}
	}
	slices.Sort(ids)
	return ids
}

// paneIDs are the panes showing a device.
func (h *devHub) paneIDs(udid string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.paneIDsLocked(udid)
}

// device is a pane's device driver (nil if it isn't a Device pane).
func (h *devHub) device(pane string) *devDevice {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.devices[h.panes[pane]]
}

// byUDID is a device's driver, if a pane shows it.
func (h *devHub) byUDID(udid string) *devDevice {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.devices[udid]
}

// announceAll tells a (re)started simulator host about every Device pane.
func (h *devHub) announceAll() {
	h.mu.Lock()
	dvs := make([]*devDevice, 0, len(h.devices))
	for _, dv := range h.devices {
		dvs = append(dvs, dv)
	}
	h.mu.Unlock()
	for _, dv := range dvs {
		dv.announce()
	}
}

func (dv *devDevice) work() {
	for {
		select {
		case <-dv.ctx.Done():
			return
		case op := <-dv.ops:
			op()
		}
	}
}

func (dv *devDevice) enqueue(op func()) bool {
	select {
	case dv.ops <- op:
		return true
	default:
		return false
	}
}

func (dv *devDevice) wait(d time.Duration) bool {
	select {
	case <-dv.ctx.Done():
		return false
	case <-dv.kick:
		return true
	case <-time.After(d):
		return true
	}
}

// poke has the driver look again now (a team chosen, Try Again).
func (dv *devDevice) poke() {
	select {
	case dv.kick <- struct{}{}:
	default:
	}
}

// framePath is where its Wi-Fi frames go, for the host to read.
func (dv *devDevice) framePath() string {
	return filepath.Join(dv.hub.d.cfg.Dir, "run", "device-"+dv.udid+".jpg")
}

// announce tells the host how to show the device in each of its panes.
func (dv *devDevice) announce() {
	dv.mu.Lock()
	info, known, scale := dv.info, dv.known, dv.scale
	dv.mu.Unlock()
	name := cmp.Or(info.Name, "iPhone")
	for _, pane := range dv.hub.paneIDs(dv.udid) {
		m := map[string]any{"t": "emuOpen", "id": pane, "udid": iosdevice.Prefix + dv.udid, "name": name,
			"platform": cmp.Or(info.Platform, "iOS"), "scale": scale, "booted": known && info.Connected(), "path": ""}
		// Over USB the host shows macOS's live picture of its screen; its
		// capture device is found by the device's name.
		if info.USB() {
			m["capture"] = name
		}
		dv.hub.d.simulators.send(m)
	}
}

// publish puts the device's state in its panes: its name, setup and note.
func (dv *devDevice) publish() {
	dv.pubMu.Lock()
	defer dv.pubMu.Unlock()
	dv.mu.Lock()
	info, note := dv.info, dv.note
	var setup *pb.DeviceSetup
	if dv.setup != nil {
		setup = proto.CloneOf(dv.setup)
	}
	dv.mu.Unlock()
	d := dv.hub.d
	agents := deviceAgentsAllowed(dv.udid)
	for _, id := range dv.hub.paneIDs(dv.udid) {
		d.mu.Lock()
		p := d.panes[id]
		driver := d.deviceDriver(dv.udid)
		if p == nil {
			d.mu.Unlock()
			continue
		}
		p.mu.Lock()
		before := proto.CloneOf(p.info)
		if info.Name != "" {
			p.info.Title = info.Name
		}
		p.info.DevicePhysical = true
		p.info.DevicePlatform = cmp.Or(info.Platform, p.info.DevicePlatform, "iOS")
		p.info.DeviceBooted = info.Connected()
		p.info.DeviceNote = note
		p.info.DeviceSetup = setup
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

// say sets the pane's note (why it shows nothing, or what to do), and its
// setup step; either empty clears it.
func (dv *devDevice) say(note string, setup *pb.DeviceSetup) {
	dv.mu.Lock()
	changed := dv.note != note || !proto.Equal(dv.setup, setup)
	dv.note, dv.setup = note, setup
	dv.mu.Unlock()
	if changed {
		dv.publish()
	}
}

// run follows the device until its last pane closes: how it's connected,
// Hammock Helper on it, and, over Wi-Fi, its picture.
func (dv *devDevice) run() {
	log := dv.hub.d.log.With("component", "device", "udid", dv.udid)
	lastLook := time.Time{}
	for dv.ctx.Err() == nil {
		// devicectl, every few seconds: how it's connected, and the
		// tunnel's address (it changes when the tunnel's made again).
		if time.Since(lastLook) > 5*time.Second || !dv.ready() {
			lastLook = time.Now()
			if !dv.look(log) {
				if !dv.wait(3 * time.Second) {
					break
				}
				continue
			}
		}
		if !dv.helper(log) {
			if !dv.wait(2 * time.Second) {
				break
			}
			continue
		}
		// Running: Wi-Fi frames, else just keep an eye on it.
		dv.mu.Lock()
		usb := dv.info.USB()
		dv.mu.Unlock()
		if usb {
			if !dv.wait(time.Second) {
				break
			}
			continue
		}
		start := time.Now()
		if err := dv.frame(); err != nil && dv.ctx.Err() == nil {
			log.Info("device frame", "err", err)
			// The helper said no (no picture yet, as an Apple TV wakes):
			// ask again in a moment. Anything else: connect again.
			if _, said := errors.AsType[iosdevice.ReplyError](err); said {
				dv.wait(time.Second)
			} else {
				dv.dropConn()
			}
		}
		// About 4 a second (a screenshot takes ~150 ms over Wi-Fi).
		if !dv.wait(max(0, 250*time.Millisecond-time.Since(start))) {
			break
		}
	}
	dv.stopHelper()
	// Its last frame is a picture of someone's phone: not kept (unless a
	// pane has opened on it again, with frames of its own).
	if dv.hub.byUDID(dv.udid) == nil {
		os.Remove(dv.framePath() + ".tmp")
		os.Remove(dv.framePath())
	}
}

// look reads the device's state from devicectl; false (the pane saying
// why) when it can't be used now.
func (dv *devDevice) look(log interface{ Info(string, ...any) }) bool {
	ctx, cancel := context.WithTimeout(dv.ctx, 30*time.Second)
	defer cancel()
	info, addr, err := iosdevice.Details(ctx, dv.udid)
	if err != nil {
		if dv.ctx.Err() != nil {
			return false
		}
		// Not connected: devicectl knows it, but can't reach it.
		if list, lerr := iosdevice.List(ctx); lerr == nil {
			for _, d := range list {
				if d.UDID == dv.udid {
					info = d
				}
			}
		}
		dv.setInfo(info, "")
		name := cmp.Or(info.Name, "This device")
		if info.UDID == "" {
			dv.say("This Mac doesn't know this device. Connect it with a cable, unlock it and tap Trust.", nil)
		} else {
			dv.say(name+" isn't connected. Connect it with a cable, or to the same Wi-Fi as this Mac, and unlock it.", nil)
		}
		log.Info("device not reachable", "err", err)
		return false
	}
	changed := dv.setInfo(info, addr)
	if changed {
		dv.announce()
	}
	switch {
	case !info.Paired:
		dv.say("Unlock "+info.Name+" and tap Trust, to let this Mac use it.", nil)
		return false
	case !info.DeveloperMode:
		dv.say("Turn on Developer Mode on "+info.Name+": Settings ▸ Privacy & Security ▸ Developer Mode. It restarts.", nil)
		return false
	case addr == "":
		dv.say(info.Name+" isn't connected. Connect it with a cable, or to the same Wi-Fi as this Mac, and unlock it.", nil)
		return false
	}
	// Locked, it shows nothing (its screen's off, or the Lock Screen) and
	// Hammock Helper can't start or act: say so, rather than a black screen.
	if locked, err := iosdevice.Locked(ctx, dv.udid); err == nil && locked {
		dv.say(info.Name+" is locked. Unlock it to see and use it here.", nil)
		return false
	}
	// Reachable: whatever it said about why it wasn't goes (its setup stays).
	dv.mu.Lock()
	setup := dv.setup
	dv.mu.Unlock()
	dv.say("", setup)
	return true
}

// setInfo records what devicectl said; it reports whether how it's shown
// changes (connected, by cable or not).
func (dv *devDevice) setInfo(info iosdevice.Device, addr string) bool {
	dv.mu.Lock()
	changed := !dv.known || dv.info.USB() != info.USB() || dv.info.Connected() != info.Connected() || dv.info.Name != info.Name
	if info.UDID != "" {
		dv.info, dv.known = info, true
	}
	moved := dv.addr != addr
	dv.addr = addr
	if moved && dv.conn != nil {
		dv.conn.Close() // the tunnel was made again: connect over the new one
		dv.conn = nil
	}
	if dv.w == 0 {
		switch info.Platform {
		case "iPadOS":
			dv.scale = 2
		case "tvOS":
			dv.scale = 1 // until Hammock Helper says (2 at 4K)
		}
	}
	dv.mu.Unlock()
	if changed {
		dv.publish()
	}
	return changed
}

// ready reports whether Hammock Helper is running and connected.
func (dv *devDevice) ready() bool {
	dv.mu.Lock()
	defer dv.mu.Unlock()
	return dv.conn != nil
}

func (dv *devDevice) dropConn() {
	dv.mu.Lock()
	if dv.conn != nil {
		dv.conn.Close()
		dv.conn = nil
	}
	dv.mu.Unlock()
}

// stopHelper stops Hammock Helper on the device.
func (dv *devDevice) stopHelper() {
	dv.mu.Lock()
	proc, conn := dv.proc, dv.conn
	dv.proc, dv.conn = nil, nil
	dv.mu.Unlock()
	if conn != nil {
		conn.Close()
	}
	if proc != nil {
		go proc.Stop()
	}
}

// deviceHelperSources is Hammock Helper's sources the app carries
// (helpers/simulator/build.sh), or, run from the repository, its own.
func deviceHelperSources() string {
	if host := simulatorHostPath(); host != "" {
		dir := filepath.Join(filepath.Dir(host), "..", "Resources", "device-helper")
		if fileExists(filepath.Join(dir, "prepare-device.sh")) {
			return dir
		}
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Join(filepath.Dir(exe), "..", "helpers", "simulator", "runner")
		if fileExists(filepath.Join(dir, "prepare-device.sh")) {
			return dir
		}
	}
	return ""
}

// helper sees that Hammock Helper is built, running on the device and
// connected; false (the pane saying why, or what to do) until it is.
func (dv *devDevice) helper(log interface {
	Info(string, ...any)
	Warn(string, ...any)
}) bool {
	if dv.ready() {
		return true
	}
	dv.mu.Lock()
	proc, name, addr := dv.proc, cmp.Or(dv.info.Name, "the device"), dv.addr
	dv.mu.Unlock()
	if proc != nil {
		select {
		case <-proc.Done():
			proc = nil // ended: start it again
		default:
		}
	}
	if proc == nil {
		sources := deviceHelperSources()
		if sources == "" {
			dv.say("This Hammock can show "+name+" but not control it: it was built without Hammock Helper.", nil)
			return false
		}
		team, ok := dv.chooseTeam()
		if !ok {
			return false
		}
		dv.mu.Lock()
		platform := dv.info.Platform
		dv.mu.Unlock()
		helper := iosdevice.NewHelper(dv.hub.d.cfg.Dir, team, platform, sources)
		if ok, why := helper.Ready(dv.udid); !ok {
			log.Info("building Hammock Helper", "team", team, "why", why)
			dv.say("", &pb.DeviceSetup{Step: "building"})
			logPath := filepath.Join(dv.hub.d.cfg.Dir, "logs", "device-helper-build.log")
			ctx, cancel := context.WithTimeout(dv.ctx, 10*time.Minute)
			err := helper.Build(ctx, sources, team, dv.udid, logPath)
			cancel()
			if err != nil {
				log.Warn("Hammock Helper didn't build", "err", err)
				dv.say("", &pb.DeviceSetup{Step: "error", Detail: err.Error()})
				dv.waitRetry()
				return false
			}
			if ok, why := helper.Ready(dv.udid); !ok {
				dv.say("", &pb.DeviceSetup{Step: "error", Detail: "Hammock Helper built, but can't run on " + name + ": " + why + "."})
				dv.waitRetry()
				return false
			}
		}
		dv.say("", &pb.DeviceSetup{Step: "starting"})
		logPath := filepath.Join(dv.hub.d.cfg.Dir, "logs", "device-helper.log")
		p, err := iosdevice.StartRunner(helper.Dir, dv.udid, platform, logPath, func(s iosdevice.RunnerState, line string) {
			dv.runnerState(s, line)
		})
		if err != nil {
			dv.say("", &pb.DeviceSetup{Step: "error", Detail: err.Error()})
			dv.waitRetry()
			return false
		}
		dv.mu.Lock()
		dv.proc, dv.team = p, team
		dv.mu.Unlock()
		proc = p
	}
	if proc.State() != iosdevice.RunnerListening {
		return false // starting: runnerState says how it's going
	}
	ctx, cancel := context.WithTimeout(dv.ctx, 15*time.Second)
	c, err := iosdevice.Dial(ctx, addr, proc.Port, proc.Token)
	cancel()
	if err != nil {
		log.Info("can't reach Hammock Helper", "err", err)
		return false
	}
	dv.mu.Lock()
	dv.conn, dv.failures = c, 0
	if c.W > 0 && c.H > 0 {
		dv.w, dv.h = c.W, c.H
	}
	if c.Scale > 0 {
		dv.scale = c.Scale
	}
	dv.turned = c.Orientation
	dv.mu.Unlock()
	dv.say("", nil)
	dv.announce()
	// What the device shows as the helper starts (it can leave the App
	// Switcher up), logged to settle it properly.
	var where map[string]any
	if err := dv.call(map[string]any{"cmd": "where"}, &where, 30*time.Second); err == nil {
		log.Info("Hammock Helper started", "showing", where)
	}
	return true
}

// runnerState follows Hammock Helper starting and running on the device.
func (dv *devDevice) runnerState(s iosdevice.RunnerState, line string) {
	dv.mu.Lock()
	name := cmp.Or(dv.info.Name, "the device")
	dv.mu.Unlock()
	switch s {
	case iosdevice.RunnerListening:
		dv.poke()
	case iosdevice.RunnerLocked:
		dv.say("", &pb.DeviceSetup{Step: "automation", Detail: "Unlock " + name + " to start Hammock Helper."})
	case iosdevice.RunnerAutomation:
		dv.say("", &pb.DeviceSetup{Step: "automation",
			Detail: "Unlock " + name + ", and if it asks, enter its passcode to allow UI Automation."})
	case iosdevice.RunnerNotAuthorized:
		// UI Automation stopped answering it (locked for a long while): start
		// it again.
		dv.stopHelper()
		dv.poke()
	case iosdevice.RunnerExpired:
		// Its profile ran out (a free team's lasts a week): build it again.
		dv.mu.Lock()
		team, platform := dv.team, dv.info.Platform
		dv.mu.Unlock()
		if sources := deviceHelperSources(); sources != "" && team != "" {
			os.RemoveAll(iosdevice.NewHelper(dv.hub.d.cfg.Dir, team, platform, sources).Dir)
		}
	case iosdevice.RunnerEnded:
		dv.mu.Lock()
		dv.failures++
		failures := dv.failures
		if dv.conn != nil {
			dv.conn.Close()
			dv.conn = nil
		}
		dv.mu.Unlock()
		if dv.ctx.Err() == nil && failures >= 3 {
			detail := "Hammock Helper stopped on " + name + "."
			if line != "" {
				detail += " " + oneLine(line, 300)
			}
			dv.say("", &pb.DeviceSetup{Step: "error", Detail: detail})
		}
	}
}

// waitRetry waits for Try Again (or a minute) after setup failed.
func (dv *devDevice) waitRetry() { dv.wait(time.Minute) }

// chooseTeam is the team to sign Hammock Helper with: the config file's,
// the only one this Mac has, or, with several, the one picked in the pane.
func (dv *devDevice) chooseTeam() (string, bool) {
	if t, ok := hammockconfig.Value("device-team"); ok && t != "" {
		return t, true
	}
	ctx, cancel := context.WithTimeout(dv.ctx, 10*time.Second)
	teams, err := iosdevice.Teams(ctx)
	cancel()
	if err != nil {
		dv.say("", &pb.DeviceSetup{Step: "error", Detail: err.Error()})
		return "", false
	}
	if len(teams) == 1 {
		_ = hammockconfig.Set("device-team", teams[0].ID)
		return teams[0].ID, true
	}
	setup := &pb.DeviceSetup{Step: "team"}
	for _, t := range teams {
		setup.Teams = append(setup.Teams, &pb.DeviceTeam{Id: t.ID, Name: t.Name})
	}
	dv.say("", setup)
	return "", false
}

// frame shows the device's screen over Wi-Fi: Hammock Helper's
// screenshot, written for the host.
func (dv *devDevice) frame() error {
	var r struct {
		Image string `json:"image"`
	}
	if err := dv.call(map[string]any{"cmd": "screenshot", "quality": 0.5}, &r, 10*time.Second); err != nil {
		return err
	}
	b, err := base64.StdEncoding.DecodeString(r.Image)
	if err != nil {
		return err
	}
	path := dv.framePath()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	for _, pane := range dv.hub.paneIDs(dv.udid) {
		dv.hub.d.simulators.send(map[string]any{"t": "jpegFrame", "id": pane, "path": path})
	}
	return nil
}

// errHelperNotReady: what needs Hammock Helper, before it's running.
var errHelperNotReady = errors.New("Hammock Helper isn't running on the device yet: see its pane")

// call sends Hammock Helper a command and waits for its answer.
func (dv *devDevice) call(cmd map[string]any, out any, timeout time.Duration) error {
	dv.mu.Lock()
	c := dv.conn
	dv.mu.Unlock()
	if c == nil {
		return errHelperNotReady
	}
	ctx, cancel := context.WithTimeout(dv.ctx, timeout)
	defer cancel()
	err := c.Call(ctx, cmd, out)
	if errors.Is(err, iosdevice.ErrNotAuthorized) {
		dv.stopHelper() // start it again
		dv.poke()
		return errors.New("UI Automation stopped answering on the device; Hammock Helper is starting again: try again in a moment")
	}
	if err != nil && dv.ctx.Err() == nil {
		var ne interface{ Timeout() bool }
		_, said := errors.AsType[iosdevice.ReplyError](err) // the helper's own no
		if !said && !errors.As(err, &ne) {
			dv.dropConn() // the connection broke: connect again
		}
	}
	return err
}

// size is the screen in points, portrait.
func (dv *devDevice) size() (float64, float64) {
	dv.mu.Lock()
	defer dv.mu.Unlock()
	if dv.w == 0 {
		return 0, 0
	}
	return dv.w, dv.h
}

// ratio turns points, as the pane shows the screen (turned with the
// device), into 0–1 of the screen in its own portrait, as the helper takes
// them.
func (dv *devDevice) ratio(x, y float64) (float64, float64) {
	dv.mu.Lock()
	w, h, o := dv.w, dv.h, dv.turned
	dv.mu.Unlock()
	if w == 0 || h == 0 {
		return x, y
	}
	switch o {
	case 3: // landscape left: the top of the device is to the right
		return 1 - y/w, x / h
	case 4: // landscape right
		return y / w, 1 - x/h
	case 2: // upside down
		return 1 - x/w, 1 - y/h
	}
	return x / w, y / h
}

// shownSize is the screen in points as the pane shows it.
func (dv *devDevice) shownSize() (float64, float64) {
	dv.mu.Lock()
	defer dv.mu.Unlock()
	if dv.turned == 3 || dv.turned == 4 {
		return dv.h, dv.w
	}
	return dv.w, dv.h
}

// gesture plays fingers' paths (points, ms) on the device.
func (dv *devDevice) gesture(paths [][]struct{ X, Y, T float64 }) error {
	out := make([][]map[string]float64, len(paths))
	for i, path := range paths {
		for _, s := range path {
			rx, ry := dv.ratio(s.X, s.Y)
			out[i] = append(out[i], map[string]float64{"x": rx, "y": ry, "t": s.T})
		}
	}
	return dv.call(map[string]any{"cmd": "gesture", "paths": out}, nil, time.Minute)
}

// A person's touch, played on the device whole once they let go. XCTest
// plays a touch only whole: a path left down when its event record ends is
// lifted there, so it can't follow the pointer live (each piece would be a
// touch of its own, tapping what's under it).
type touchStream struct {
	start  time.Time
	points []touchPoint
}

type touchPoint struct{ x, y, t float64 } // 0–1 of the screen's portrait; ms since the touch began

// The longest pause a replayed drag keeps: resting before it moves, or
// slowing on the way, needn't be waited out again.
const touchMaxPause = 60.0

// touchPhase takes a person's touch (down, move, up), and plays it at up.
func (dv *devDevice) touchPhase(phase string, x, y float64) error {
	rx, ry := dv.ratio(x, y)
	dv.mu.Lock()
	s := dv.touch
	if phase == "down" {
		s = &touchStream{start: time.Now()}
		dv.touch = s
	}
	if s == nil {
		dv.mu.Unlock()
		return nil // a move or up without its down
	}
	s.points = append(s.points, touchPoint{rx, ry, float64(time.Since(s.start).Milliseconds())})
	if phase != "up" {
		dv.mu.Unlock()
		return nil
	}
	dv.touch = nil
	dv.mu.Unlock()
	w, h := dv.screenPoints()
	return dv.call(map[string]any{"cmd": "gesture", "paths": [][]map[string]float64{replayed(s.points, w, h)}}, nil, time.Minute)
}

// screenPoints is the screen's size in points, for how far a touch moved.
func (dv *devDevice) screenPoints() (float64, float64) {
	dv.mu.Lock()
	defer dv.mu.Unlock()
	return cmp.Or(dv.w, 390), cmp.Or(dv.h, 844)
}

// replayed is a touch's path as the helper plays it: its pauses cut to
// touchMaxPause, unless it never moved (a long press keeps its length), and
// no finer than a point every 8 ms.
func replayed(pts []touchPoint, w, h float64) []map[string]float64 {
	moved := false
	for _, p := range pts {
		if math.Abs(p.x-pts[0].x)*w > 10 || math.Abs(p.y-pts[0].y)*h > 10 {
			moved = true
		}
	}
	out := make([]map[string]float64, 0, len(pts))
	t, lastT := 0.0, 0.0
	for i, p := range pts {
		if i > 0 {
			gap := p.t - pts[i-1].t
			if moved {
				gap = min(gap, touchMaxPause)
			}
			t += gap
		}
		if i == 0 || i == len(pts)-1 || t-lastT >= 8 {
			out = append(out, map[string]float64{"x": p.x, "y": p.y, "t": t})
			lastT = t
		}
	}
	return out
}

// deviceKeys are what typing keys send through the helper (XCUIKeyboardKey's).
var deviceKeys = map[int]string{40: "\n", 41: "\x1b", 42: "\b", 43: "\t", 76: "\x7f", 44: " "}

// deviceButtons are the buttons the helper presses (Runner.m).
var deviceButtons = []string{"home", "lock", "side", "siri", "volume_up", "volume_down"}

// deviceOrientations: devicectl's names for the pane's.
var deviceOrientations = map[string]string{"portrait": "portrait", "upside-down": "portraitUpsideDown",
	"landscape-left": "landscapeLeft", "landscape-right": "landscapeRight"}

// deviceCall runs a Device pane's operation (a person's touch, an agent's
// tap). Called in the device's queue, in order.
func (d *Daemon) deviceCall(dv *devDevice, op string, args simArgs, raw map[string]any) (any, error) {
	ctx, cancel := context.WithTimeout(dv.ctx, 5*time.Minute)
	defer cancel()
	switch op {
	case "touch":
		if !slices.Contains([]string{"down", "move", "up"}, args.Phase) {
			return nil, fmt.Errorf("unknown touch phase %q (down, move, up)", args.Phase)
		}
		return nil, dv.touchPhase(args.Phase, args.X, args.Y)
	case "tap":
		return nil, dv.gesture([][]struct{ X, Y, T float64 }{{{args.X, args.Y, 0}, {args.X, args.Y, 50}}})
	case "swipe":
		ms := float64(cmp.Or(args.Ms, 300))
		return nil, dv.gesture([][]struct{ X, Y, T float64 }{{{args.X, args.Y, 0}, {(args.X + args.X2) / 2, (args.Y + args.Y2) / 2, ms / 2}, {args.X2, args.Y2, ms}}})
	case "pinch":
		paths := pinchPaths(args.X, args.Y, args.Scale, args.Ms)
		if paths == nil {
			return nil, errors.New("pinch: scale must be above 0 and not 1 (above 1 zooms in)")
		}
		return nil, dv.gesture(paths)
	case "gesture":
		if len(args.Paths) == 0 {
			return nil, errors.New("gesture: no paths")
		}
		return nil, dv.gesture(args.Paths)
	case "text":
		return nil, dv.call(map[string]any{"cmd": "type", "text": args.Text}, nil, 2*time.Minute)
	case "key":
		s, ok := deviceKeys[args.Usage]
		if !ok {
			return nil, nil // a key iOS's keyboard has no way to type: arrows, function keys
		}
		return nil, dv.call(map[string]any{"cmd": "type", "text": s}, nil, 30*time.Second)
	case "remote":
		return nil, dv.remote(args)
	case "button":
		if !slices.Contains(deviceButtons, args.Name) {
			return nil, fmt.Errorf("unknown button %q (%s)", args.Name, strings.Join(deviceButtons, ", "))
		}
		return nil, dv.call(map[string]any{"cmd": "button", "name": args.Name}, nil, 30*time.Second)
	case "rotate":
		v := args.Value
		if v == "left" || v == "right" {
			order := []string{"portrait", "landscape-right", "upside-down", "landscape-left"}
			dv.mu.Lock()
			now := map[int]string{1: "portrait", 2: "upside-down", 3: "landscape-left", 4: "landscape-right"}[dv.turned]
			dv.mu.Unlock()
			i := max(0, slices.Index(order, cmp.Or(now, "portrait")))
			if v == "right" {
				v = order[(i+1)%4]
			} else {
				v = order[(i+3)%4]
			}
		}
		name, ok := deviceOrientations[v]
		if !ok {
			return nil, errors.New("rotate: portrait, upside-down, landscape-left, landscape-right, left or right")
		}
		return nil, iosdevice.SetOrientation(ctx, dv.udid, name)
	case "describe":
		rx, ry := dv.ratio(args.X, args.Y)
		var r struct {
			Element any `json:"element"`
		}
		err := dv.call(map[string]any{"cmd": "describe", "x": rx, "y": ry}, &r, 30*time.Second)
		return map[string]any{"element": r.Element}, err
	case "tree":
		bundle, _ := raw["bundle"].(string)
		var r struct {
			Tree any `json:"tree"`
		}
		err := dv.call(map[string]any{"cmd": "tree", "bundle": bundle}, &r, time.Minute)
		return map[string]any{"tree": r.Tree}, err
	case "copy", "get_clipboard":
		text, err := iosdevice.Pasteboard(ctx, dv.udid)
		return map[string]any{"text": text}, err
	case "set_clipboard":
		return map[string]any{"ok": true}, iosdevice.SetPasteboard(ctx, dv.udid, args.Text)
	case "apps":
		all, _ := raw["all"].(bool)
		apps, err := iosdevice.Apps(ctx, dv.udid, all)
		return map[string]any{"apps": apps}, err
	case "install":
		path, _ := raw["path"].(string)
		if path == "" {
			return nil, errors.New("install: the path of a built .app or .ipa")
		}
		id, err := iosdevice.Install(ctx, dv.udid, path)
		return map[string]any{"bundle_id": id}, err
	case "launch":
		app, _ := raw["app"].(string)
		var launchArgs []string
		if a, ok := raw["args"].([]any); ok {
			for _, s := range a {
				if s, ok := s.(string); ok {
					launchArgs = append(launchArgs, s)
				}
			}
		}
		if app == "" {
			return nil, errors.New("launch: an app's bundle id")
		}
		return map[string]any{"ok": true}, iosdevice.Launch(ctx, dv.udid, app, true, "", launchArgs)
	case "open_url":
		url, _ := raw["url"].(string)
		app, _ := raw["app"].(string)
		if url == "" {
			return nil, errors.New("open_url: a URL")
		}
		// devicectl opens a URL in an app: Safari for a web page, else the app given.
		return map[string]any{"ok": true}, iosdevice.Launch(ctx, dv.udid, cmp.Or(app, "com.apple.mobilesafari"), false, url, nil)
	case "terminate":
		app, _ := raw["app"].(string)
		return map[string]any{"ok": true}, iosdevice.Terminate(ctx, dv.udid, app)
	case "uninstall":
		app, _ := raw["app"].(string)
		return map[string]any{"ok": true}, iosdevice.Uninstall(ctx, dv.udid, app)
	case "setup_team":
		team, _ := raw["team"].(string)
		if team == "" {
			return nil, errors.New("setup_team: a team id")
		}
		if err := hammockconfig.Set("device-team", team); err != nil {
			return nil, err
		}
		dv.poke()
		return map[string]any{"ok": true}, nil
	case "setup_retry":
		dv.mu.Lock()
		dv.failures = 0
		dv.mu.Unlock()
		dv.say("", nil)
		dv.poke()
		return map[string]any{"ok": true}, nil
	}
	return nil, fmt.Errorf("a device pane can't %q", op)
}

// deviceShot is a screenshot of a device: the host's picture of it (live
// over USB, the latest over Wi-Fi), else the helper's, else devicectl's.
func (d *Daemon) deviceShot(dv *devDevice, pane string, args simArgs) ([]byte, int, int, error) {
	if r, err := d.simulators.ask(map[string]any{"t": "shot", "id": pane, "pixels": args.Pixels}, 15*time.Second); err == nil {
		if png, err := base64.StdEncoding.DecodeString(r.PNG); err == nil && len(png) > 0 {
			return png, int(r.W), int(r.H), nil
		}
	}
	var r struct {
		Image string `json:"image"`
	}
	if err := dv.call(map[string]any{"cmd": "screenshot", "png": true}, &r, 30*time.Second); err == nil {
		if png, err := base64.StdEncoding.DecodeString(r.Image); err == nil {
			w, h := dv.shownSize()
			return png, int(w), int(h), nil
		}
	}
	ctx, cancel := context.WithTimeout(dv.ctx, 30*time.Second)
	defer cancel()
	png, err := iosdevice.Screenshot(ctx, dv.udid)
	w, h := dv.shownSize()
	return png, int(w), int(h), err
}

// deviceAgentsAllowed reports whether agents may ask to use a device (its
// pane's switch, in the config file); off, they can't see it.
func deviceAgentsAllowed(udid string) bool { return deviceAgentsOn(udid) }

// setDeviceAgents turns a device's switch on or off.
func setDeviceAgents(udid string, on bool) error { return setDeviceAgentsOn(udid, on) }

// tvRemote are the Siri Remote's buttons Hammock Helper presses on an
// Apple TV (XCUIRemote's): the rest (volume, Mute, Siri) it can't.
var tvRemote = []string{"up", "down", "left", "right", "select", "menu", "play_pause", "home"}

// remote presses an Apple TV's remote: a press (repeated, held), a swipe
// as presses, or half of one (a person holding the button on screen): the
// press goes at its up, held as long as it was.
func (dv *devDevice) remote(args simArgs) error {
	press := func(name string, ms int) error {
		if !slices.Contains(tvRemote, name) {
			return fmt.Errorf("an Apple TV's %s button can't be pressed from Hammock (%s can)", name, strings.Join(tvRemote, ", "))
		}
		return dv.call(map[string]any{"cmd": "remote", "name": args.Name, "ms": ms}, nil, time.Minute)
	}
	switch args.Phase {
	case "down":
		dv.mu.Lock()
		if dv.remoteDown == nil {
			dv.remoteDown = map[string]time.Time{}
		}
		dv.remoteDown[args.Name] = time.Now()
		dv.mu.Unlock()
		return nil
	case "up":
		dv.mu.Lock()
		at, ok := dv.remoteDown[args.Name]
		delete(dv.remoteDown, args.Name)
		dv.mu.Unlock()
		ms := 0
		if ok && time.Since(at) > 400*time.Millisecond {
			ms = int(time.Since(at).Milliseconds()) // a long press
		}
		return press(args.Name, ms)
	}
	presses, err := remotePresses(args)
	if err != nil {
		return err
	}
	for _, name := range presses {
		args.Name = name
		if err := press(name, args.HoldMs); err != nil {
			return err
		}
	}
	return nil
}
