package daemon

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/homegrownsw/hammock/internal/androiddevice"
	"github.com/homegrownsw/hammock/internal/iosdevice"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// What callers ask of real devices (SimulatorCall): a Device pane's ops,
// and, by device, the list and an agent asking to use one.

// agentPane is the pane of the agent behind c, if it's an agent's.
func (c *conn) agentPane() string {
	if c.caller.isAgent() {
		return c.caller.pane
	}
	if c.isAgent() {
		return c.fromPane
	}
	return ""
}

var errDeviceAgentsOff = errors.New("agents can't use this device: its pane's Agents Can Ask to Use This Device is off")

// deviceRequest lists devices, or has an agent ask to use one ("use"
// {device, reason}): once allowed, it's shown in a Device pane beside the
// agent, whose id the answer gives.
func (d *Daemon) deviceRequest(c *conn, reqID uint64, op string, raw map[string]any, reply func(any, []byte)) error {
	d.mu.Lock()
	peer := c.peer
	d.mu.Unlock()
	if peer != "" {
		return errors.New("real devices aren't shared: only their owner uses them")
	}
	agent := c.agentPane()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		devs, err := listRealDevices(ctx)
		if err != nil {
			c.replyErr(reqID, err)
			return
		}
		var shown []realDevice
		for _, dev := range devs {
			if agent == "" || deviceAgentsOn(dev.ID) {
				shown = append(shown, dev)
			}
		}
		if op == "device_list" {
			out := make([]map[string]any, 0, len(shown))
			d.mu.Lock()
			for _, dev := range shown {
				m := map[string]any{"id": dev.ID, "udid": dev.UDID, "name": dev.Name, "model": dev.Model, "platform": dev.Platform, "os": dev.OS,
					"connected": dev.Connected, "connection": dev.Connection}
				if dev.State != "" {
					m["state"] = dev.State
				}
				if id := d.devicePaneLocked(dev.ID); id != "" {
					m["pane_id"] = id
				}
				if dr := d.deviceDriver(dev.ID); dr != nil {
					m["used_by"] = dr.Who
					m["yours"] = dr.AgentPaneId == agent
					m["until"] = time.UnixMilli(dr.ExpiresUnixMs).Format(time.Kitchen)
					m["until_ms"] = dr.ExpiresUnixMs
				}
				out = append(out, m)
			}
			d.mu.Unlock()
			reply(out, nil)
			return
		}
		// use
		if agent == "" || agent == outsidePane {
			c.replyErr(reqID, errors.New("only an agent in a Hammock pane asks to use a device: open its Device pane yourself"))
			return
		}
		want, _ := raw["device"].(string)
		reason, _ := raw["reason"].(string)
		var dev *realDevice
		for i, s := range shown {
			if strings.EqualFold(s.ID, want) || strings.EqualFold(s.UDID, want) || strings.EqualFold(s.Name, want) || (want == "" && len(shown) == 1) {
				dev = &shown[i]
			}
		}
		if dev == nil {
			if want == "" && len(shown) > 1 {
				c.replyErr(reqID, errors.New("which device? name one (device_list)"))
			} else {
				c.replyErr(reqID, fmt.Errorf("no device %q you can use (device_list lists them)", want))
			}
			return
		}
		show := func() {
			// Callers hold d.mu.
			id, err := d.showDevice(agent, dev.ID)
			if err != nil {
				c.replyErr(reqID, err)
				return
			}
			dr := d.deviceDriver(dev.ID)
			until := ""
			if dr != nil {
				until = time.UnixMilli(dr.ExpiresUnixMs).Format(time.Kitchen)
			}
			reply(map[string]any{"pane_id": id, "name": dev.Name, "until": until}, nil)
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.deviceGranted(agent, dev.ID) {
			show()
			return
		}
		d.askDevice(agent, dev.ID, dev.Name, reason, func(allowed bool) {
			if !allowed {
				c.replyErr(reqID, errDeviceDenied)
				return
			}
			show()
		})
	}()
	return errDeferred
}

var errDeviceDenied = errors.New("the person didn't let you use the device (or didn't answer)")

// devicePaneLocked is a pane showing a device (by its id, or an iPhone's
// bare UDID), if any. Callers hold d.mu.
func (d *Daemon) devicePaneLocked(dev string) string {
	dev = deviceKey(dev)
	for id, p := range d.panes {
		if p.snapshotInfo().DeviceUdid == dev {
			return id
		}
	}
	return ""
}

// showDevice is the pane showing a device, opened beside the agent's
// if there's none. Callers hold d.mu.
func (d *Daemon) showDevice(agent, dev string) (string, error) {
	dev = deviceKey(dev)
	if id := d.devicePaneLocked(dev); id != "" {
		return id, nil
	}
	p, err := d.splitPane(agent, pb.Split_DIRECTION_HORIZONTAL, &pb.PaneSpec{Simulator: dev, CreatedByPaneId: agent}, false)
	if err != nil {
		return "", err
	}
	return p.id, nil
}

// devicePaneCall runs an op on a Device pane: the person's at once, an
// agent's only while it's allowed to use the device.
func (d *Daemon) devicePaneCall(c *conn, reqID uint64, p *pane, m *pb.SimulatorCall, args simArgs, raw map[string]any, reply func(any, []byte)) error {
	op := m.Op
	udid := p.snapshotInfo().DeviceUdid // its full id: "ios:UDID", "adb:SERIAL"
	d.mu.Lock()
	peer := c.peer
	linked := d.isLinked(peer)
	computer := ""
	if linked {
		computer = d.computerName(peer)
	}
	d.mu.Unlock()
	// Your other computers are you; a shared Group's guests never reach a device.
	if peer != "" && !linked {
		return errors.New("real devices aren't shared: only their owner uses them")
	}
	agent := c.agentPane()
	// An agent on your other computer: its daemon says which, and this one
	// asks you about it by that computer's name.
	// One that doesn't say how its agents' calls are told apart (an older
	// Hammock there) can't: refused, rather than taken for you.
	if linked && !m.DeviceGated {
		return fmt.Errorf("update Hammock on %s to use this device from there", firstNonBlank(computer, "your other computer"))
	}
	if linked && m.AgentPaneId != "" {
		agent = "peer:" + peer + ":" + m.AgentPaneId
		d.mu.Lock()
		d.deviceAgentNames[agent] = firstNonBlank(m.AgentWho, "An agent") + " on " + firstNonBlank(computer, "your other computer")
		d.mu.Unlock()
	}
	switch op {
	case "shutdown":
		return errors.New("Hammock doesn't shut a real device down: close its pane instead")
	case "takeover", "fold":
		return fmt.Errorf("a real device can't %s", op)
	case "remote":
		if pl := p.snapshotInfo().DevicePlatform; pl != "tvOS" && pl != "Android TV" {
			return errors.New("only an Apple TV or Android TV has a remote")
		}
	case "tap", "swipe", "touch", "pinch", "gesture", "rotate", "button":
		if p.snapshotInfo().DevicePlatform == "tvOS" {
			return errors.New("an Apple TV has no touch screen and doesn't turn: use its remote (device_remote)")
		}
	case "end_grant":
		d.mu.Lock()
		defer d.mu.Unlock()
		if agent != "" && !d.deviceGranted(agent, udid) {
			return errors.New("you aren't using this device")
		}
		d.endDeviceGrant(udid, map[bool]string{true: "the agent ended it", false: "you ended it"}[agent != ""])
		reply(map[string]any{"ok": true}, nil)
		return nil
	case "agents", "setup_team", "setup_retry":
		if agent != "" {
			return errors.New("that's for the person to do, in the device's pane")
		}
		if op == "agents" {
			on, _ := raw["on"].(bool)
			if err := setDeviceAgentsOn(udid, on); err != nil {
				return err
			}
			if !on {
				d.mu.Lock()
				d.endDeviceGrant(udid, "you turned off agents' access")
				d.mu.Unlock()
			}
			d.publishDevice(udid)
			reply(map[string]any{"ok": true}, nil)
			return nil
		}
	}
	// Its driver: device.go's for an iPhone, androiddev.go's for an Android device.
	var (
		enqueue func(func()) bool
		shot    func() ([]byte, int, int, error)
		call    func() (any, error)
	)
	if ad := d.androidDevices.bySerial(androiddevice.Serial(udid)); isAndroidDeviceID(udid) && ad != nil {
		enqueue = ad.enqueue
		shot = func() ([]byte, int, int, error) { return d.androidShot(ad, p.id, args) }
		call = func() (any, error) { return d.androidCall(ad, op, args, raw) }
	} else if dv := d.devices.byUDID(iosdevice.UDID(udid)); isDeviceID(udid) && dv != nil {
		enqueue = dv.enqueue
		shot = func() ([]byte, int, int, error) { return d.deviceShot(dv, p.id, args) }
		call = func() (any, error) { return d.deviceCall(dv, op, args, raw) }
	} else {
		return errNotReady
	}
	h := d.simulators
	run := func() {
		// An agent's op runs only while it may still use the device: one
		// queued before you pressed End, or before its time ran out, doesn't.
		if agent != "" {
			d.mu.Lock()
			ok := d.deviceGranted(agent, udid) && deviceAgentsOn(udid)
			d.mu.Unlock()
			if !ok {
				c.replyErr(reqID, errDeviceEnded)
				return
			}
		}
		h.mu.Lock()
		size := h.size[p.id]
		h.mu.Unlock()
		d.simulatorPresence(c, p.id, op, args, size)
		if op == "screenshot" {
			png, w, hh, err := shot()
			if err != nil {
				c.replyErr(reqID, err)
				return
			}
			if args.Format == "jpeg" {
				if j, err := toJPEG(png); err == nil {
					png = j
				}
			}
			reply(map[string]any{"width": w, "height": hh, "format": firstNonBlank(args.Format, "png")}, png)
			return
		}
		r, err := call()
		if err != nil {
			c.replyErr(reqID, err)
			return
		}
		if r == nil {
			r = map[string]any{"ok": true}
		}
		reply(r, nil)
	}
	queue := func() {
		if !enqueue(run) {
			c.replyErr(reqID, errors.New("the device isn't keeping up"))
		}
	}
	if agent == "" {
		if c.remote && op != "screenshot" && !strings.HasPrefix(op, "touch") {
			d.mu.Lock()
			d.audit(c.auditActor(), "device "+op, p.id, "")
			d.mu.Unlock()
		}
		queue()
		return errDeferred
	}
	// A program outside Hammock's panes isn't one agent: they'd all share
	// a grant.
	if agent == outsidePane {
		return errors.New("only an agent in a Hammock pane can use a real device")
	}
	if !deviceAgentsOn(udid) {
		return errDeviceAgentsOff
	}
	if err := agentGestureLength(args); err != nil {
		return err
	}
	if op == "setup_team" || op == "setup_retry" {
		return errors.New("that's for the person to do, in the device's pane")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.paneHeld(p.id) {
		return errTakenOver
	}
	name := d.phoneName(udid)
	act := func() {
		// Callers hold d.mu.
		if op != "screenshot" && op != "tree" && op != "describe" && op != "apps" {
			d.audit(c.auditActor(), "device "+op, p.id, name)
		}
		if op == "uninstall" {
			app, _ := raw["app"].(string)
			d.askDeviceOnce(agent, fmt.Sprintf("wants to delete the app %s from %s", app, name), "", func(ok bool) {
				if !ok {
					c.replyErr(reqID, errDeviceDenied)
					return
				}
				queue()
			})
			return
		}
		queue()
	}
	if d.deviceGranted(agent, udid) {
		act()
		return errDeferred
	}
	reason, _ := raw["reason"].(string)
	d.askDevice(agent, udid, name, reason, func(allowed bool) {
		if !allowed {
			c.replyErr(reqID, errDeviceDenied)
			return
		}
		act()
	})
	return errDeferred
}

// msgSpec is the pane a message would open, if it opens one.
func msgSpec(msg *pb.ClientMessage) *pb.PaneSpec {
	switch m := msg.Msg.(type) {
	case *pb.ClientMessage_CreatePane:
		return m.CreatePane.Spec
	case *pb.ClientMessage_CreateTab:
		return m.CreateTab.Pane
	case *pb.ClientMessage_ReplacePane:
		return m.ReplacePane.Spec
	}
	return nil
}

var errNoDevice = errors.New("real devices aren't shared: only their owner uses them")

// physicalPane reports whether a pane shows a real device. Callers hold d.mu.
func (d *Daemon) physicalPane(id string) bool {
	p := d.panes[id]
	return p != nil && isPhysicalDevice(p.snapshotInfo().DeviceUdid)
}

var errDeviceEnded = errors.New("your use of the device ended before this ran: ask again to use it")

// agentGestureLength keeps an agent's gesture to a minute at most: one
// queued just before its grant ends shouldn't go on long after.
func agentGestureLength(args simArgs) error {
	const most = 60_000.0
	if float64(args.Ms) > most || float64(args.HoldMs) > most {
		return errors.New("a gesture can last a minute at most")
	}
	for _, path := range args.Paths {
		for _, s := range path {
			if s.T > most {
				return errors.New("a gesture can last a minute at most")
			}
		}
	}
	return nil
}
