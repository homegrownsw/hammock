package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
	"github.com/homegrownsw/hammock/internal/simshot"
)

// The TUI can't show a simulator, but it can drive one: its buttons and
// rotation, as the app's menus do.

// simOp runs a simulator op on a pane. Rotations wait longer: the first on
// a device starts its XCTest runner.
func (a *App) simOp(id, op string, args any) {
	aj, _ := json.Marshal(args)
	m := &pb.ClientMessage{Msg: &pb.ClientMessage_SimulatorCall{SimulatorCall: &pb.SimulatorCall{PaneId: id, Op: op, ArgsJson: string(aj)}}}
	wait := 10 * time.Second
	if op == "rotate" || op == "fold" {
		wait = 4 * time.Minute
		a.flash(map[string]string{"rotate": "Rotating…", "fold": "Folding…"}[op])
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		_, err := a.c.Call(ctx, m)
		if err != nil {
			a.do(func() { a.flash("⚠ " + err.Error()) })
		}
	}()
}

// simClipboardGet copies a simulator's clipboard onto the terminal's (OSC 52).
func (a *App) simClipboardGet(id string) {
	m := &pb.ClientMessage{Msg: &pb.ClientMessage_SimulatorCall{SimulatorCall: &pb.SimulatorCall{PaneId: id, Op: "get_clipboard"}}}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		r, err := a.c.Call(ctx, m)
		var j struct{ Text string }
		if err == nil {
			err = json.Unmarshal([]byte(r.GetSimulatorResult().GetJson()), &j)
		}
		a.do(func() {
			switch {
			case err != nil:
				a.flash("⚠ " + err.Error())
			case j.Text == "":
				a.flash("The device's clipboard is empty")
			default:
				a.copyText(j.Text)
			}
		})
	}()
}

// simClipboardSet puts text on a simulator's clipboard, not pasted (a paste
// with the pane focused).
func (a *App) simClipboardSet(id, text string) {
	aj, _ := json.Marshal(map[string]string{"text": text})
	m := &pb.ClientMessage{Msg: &pb.ClientMessage_SimulatorCall{SimulatorCall: &pb.SimulatorCall{PaneId: id, Op: "set_clipboard", ArgsJson: string(aj)}}}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := a.c.Call(ctx, m)
		a.do(func() {
			if err != nil {
				a.flash("⚠ " + err.Error())
			} else {
				a.flash("✓ On the device's clipboard")
			}
		})
	}()
}

// simScreenshot saves a simulator pane's screen, in the device's pixels,
// where macOS puts screenshots (as the Mac app does).
func (a *App) simScreenshot(id string) {
	device := ""
	if p := a.panes[id]; p != nil {
		device = p.Title
	}
	m := &pb.ClientMessage{Msg: &pb.ClientMessage_SimulatorCall{SimulatorCall: &pb.SimulatorCall{PaneId: id, Op: "screenshot", ArgsJson: `{"pixels":true}`}}}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		r, err := a.c.Call(ctx, m)
		var path string
		if err == nil {
			path, err = simshot.Save(simshot.Folder(), simshot.FileName(device, time.Now()), r.GetSimulatorResult().GetPng())
		}
		a.do(func() {
			if err != nil {
				a.flash("⚠ " + err.Error())
			} else {
				a.flash("Screenshot saved to " + filepath.Base(filepath.Dir(path)))
			}
		})
	}()
}

// isTVPane reports whether a pane shows a TV (an Apple TV, or an Android TV
// emulator), which its remote drives (it has no touch screen).
func isTVPane(p *pb.Pane) bool {
	return p != nil && p.Kind == pb.PaneKind_PANE_KIND_SIMULATOR && (p.DevicePlatform == "tvOS" || p.DevicePlatform == "Android TV")
}

// tvKeys are the keys that are an Apple TV remote's buttons (edKey names;
// a space is Play/Pause).
var tvKeys = map[string]string{"up": "up", "down": "down", "left": "left", "right": "right", "enter": "select", "esc": "menu", " ": "play_pause"}

// tvEditKeys are keys without text a text field takes, as HID keyboard
// usages (as the Mac sends them).
var tvEditKeys = map[string]int{"backspace": 42, "tab": 43, "delete": 76}

// tvInput sends typed bytes to a focused Apple TV pane: its remote's keys
// as its remote's presses, anything else typed (for its text fields).
// Send, not Call, keeps them in order.
func (a *App) tvInput(id string, b []byte) {
	if !canDrive(a.paneGroup(id)) {
		return
	}
	send := func(op string, args map[string]any) {
		aj, _ := json.Marshal(args)
		_ = a.c.Send(bgctx, &pb.ClientMessage{Msg: &pb.ClientMessage_SimulatorCall{SimulatorCall: &pb.SimulatorCall{PaneId: id, Op: op, ArgsJson: string(aj)}}})
	}
	for _, k := range editorKeysOf(b) {
		name := k.name
		if name == "" && k.r == ' ' {
			name = " "
		}
		switch {
		case tvKeys[name] != "" && !k.ctrl && !k.alt:
			// A terminal doesn't say when a key's let go: a whole press each time.
			send("remote", map[string]any{"name": tvKeys[name], "phase": "down"})
			send("remote", map[string]any{"name": tvKeys[name], "phase": "up"})
		case tvEditKeys[name] != 0:
			send("key", map[string]any{"usage": tvEditKeys[name], "shift": k.shift})
		case k.name == "" && k.r != 0:
			send("text", map[string]any{"text": string(k.r)})
		}
	}
	a.liveSoon(id)
}

// simItems: what you can do to a simulator pane, for its menu and the palette.
func (a *App) simItems(id string) []menuItem {
	if isTVPane(a.panes[id]) {
		press := func(label, name string) menuItem {
			return menuItem{label: label, run: func() { a.simOp(id, "remote", map[string]string{"name": name}) }}
		}
		items := []menuItem{
			press("Home (TV)", "home"), press("Back", "menu"), press("Select", "select"), press("Play/Pause", "play_pause"),
			press("Volume Up", "volume_up"), press("Volume Down", "volume_down"), press("Mute", "mute"),
		}
		if a.panes[id].DevicePlatform == "tvOS" {
			items = append(items, press("Siri", "siri"))
		}
		if a.panes[id].DeviceElsewhere {
			items = append(items, startItem(a, id))
		}
		if a.panes[id].DevicePlatform == "Android TV" {
			items = append(items, menuItem{label: "Copy Device Clipboard", run: func() { a.simClipboardGet(id) }}) // an Apple TV has none
		}
		return append(items, menuItem{label: "Screenshot to File", run: func() { a.simScreenshot(id) }})
	}
	if p := a.panes[id]; p != nil && p.DevicePlatform == "Android" {
		button := func(label, name string) menuItem {
			return menuItem{label: label, run: func() { a.simOp(id, "button", map[string]string{"name": name}) }}
		}
		items := []menuItem{
			button("Back", "back"), button("Home", "home"), button("Recents", "recents"), button("Power", "power"),
			button("Volume Up", "volume_up"), button("Volume Down", "volume_down"),
			{label: "Rotate Left", run: func() { a.simOp(id, "rotate", map[string]string{"value": "left"}) }},
			{label: "Rotate Right", run: func() { a.simOp(id, "rotate", map[string]string{"value": "right"}) }},
			{label: "Copy Device Clipboard", run: func() { a.simClipboardGet(id) }},
			{label: "Screenshot to File", run: func() { a.simScreenshot(id) }},
		}
		if p.DeviceFoldable {
			items = append(items,
				menuItem{label: "Open Phone", run: func() { a.simOp(id, "fold", map[string]string{"value": "open"}) }},
				menuItem{label: "Close Phone", run: func() { a.simOp(id, "fold", map[string]string{"value": "closed"}) }})
		}
		if p.DeviceElsewhere {
			items = append(items, startItem(a, id))
		}
		return items
	}
	if p := a.panes[id]; p != nil && p.DevicePhysical {
		return a.deviceItems(id)
	}
	items := []menuItem{
		{label: "Home", run: func() { a.simOp(id, "button", map[string]string{"name": "home"}) }},
		{label: "Lock", run: func() { a.simOp(id, "button", map[string]string{"name": "lock"}) }},
		{label: "Rotate Left", run: func() { a.simOp(id, "rotate", map[string]string{"value": "left"}) }},
		{label: "Rotate Right", run: func() { a.simOp(id, "rotate", map[string]string{"value": "right"}) }},
		{label: "Toggle Software Keyboard", run: func() { a.simOp(id, "button", map[string]string{"name": "keyboard"}) }},
		{label: "Copy Device Clipboard", run: func() { a.simClipboardGet(id) }},
		// The screenshot not to the clipboard: OSC 52 only carries text.
		{label: "Screenshot to File", run: func() { a.simScreenshot(id) }},
	}
	if p := a.panes[id]; p != nil && p.DeviceFoldable {
		items = append(items,
			menuItem{label: "Open Phone", run: func() { a.simOp(id, "fold", map[string]string{"value": "open"}) }},
			menuItem{label: "Half Open Phone", run: func() { a.simOp(id, "fold", map[string]string{"value": "half"}) }},
			menuItem{label: "Close Phone", run: func() { a.simOp(id, "fold", map[string]string{"value": "closed"}) }})
	}
	return items
}

// startItem starts an Android emulator in Hammock, as its pane offers:
// restarting it there (stopping it in Android Studio), or booting a stopped one.
func startItem(a *App, id string) menuItem {
	label := "Start in Hammock"
	if p := a.panes[id]; p != nil && p.DeviceNote == "Running in Android Studio" {
		label = "Restart in Hammock (stops it in Android Studio)"
	}
	return menuItem{label: label, run: func() { a.simOp(id, "takeover", nil) }}
}

// A Device pane is a real iPhone or iPad. The TUI can't show it, but says
// whose hands it's in (an agent you allowed for a while), and ends that.

// deviceItems: what you can do to a Device pane, for its menu and the palette.
func (a *App) deviceItems(id string) []menuItem {
	p := a.panes[id]
	var items []menuItem
	if p.DeviceDriver != nil {
		items = append(items, menuItem{label: "End " + p.DeviceDriver.Who + "'s Use", danger: true, run: func() { a.simOp(id, "end_grant", nil) }})
	}
	agents := "Agents Can Ask to Use This Device"
	if p.DeviceAgents {
		agents = "✓ " + agents
	}
	on := !p.DeviceAgents
	items = append(items, menuItem{label: agents, run: func() { a.simOp(id, "agents", map[string]bool{"on": on}) }})
	if p.DeviceSetup != nil || !p.DeviceBooted {
		return items // nothing to press until it's set up and connected
	}
	button := func(label, name string) menuItem {
		return menuItem{label: label, run: func() { a.simOp(id, "button", map[string]string{"name": name}) }}
	}
	return append(items,
		button("Home", "home"), button("Lock", "lock"), button("Volume Up", "volume_up"), button("Volume Down", "volume_down"),
		menuItem{label: "Rotate Left", run: func() { a.simOp(id, "rotate", map[string]string{"value": "left"}) }},
		menuItem{label: "Rotate Right", run: func() { a.simOp(id, "rotate", map[string]string{"value": "right"}) }},
		menuItem{label: "Copy Device Clipboard", run: func() { a.simClipboardGet(id) }},
		menuItem{label: "Screenshot to File", run: func() { a.simScreenshot(id) }})
}

// deviceState is a Device pane's state in a few words: setting it up (on
// the Mac), its note, or whether it's connected.
func deviceState(p *pb.Pane) string {
	if s := p.DeviceSetup; s != nil {
		switch s.Step {
		case "team":
			return "Set it up in the Hammock app on your Mac"
		case "building":
			return "Setting up: building Hammock Helper…"
		case "starting":
			return "Setting up: starting Hammock Helper on it…"
		case "automation":
			return "Enter the passcode on the device to finish setting it up"
		case "error":
			if s.Detail != "" {
				return "Setup failed: " + s.Detail
			}
			return "Setup failed: try again in the Hammock app on your Mac"
		}
		return "Setting up…"
	}
	if p.DeviceNote != "" {
		return p.DeviceNote
	}
	if p.DeviceBooted {
		return "Connected"
	}
	return "Not connected"
}

// deviceDriverText says who's using a Device pane's device, and for how
// much longer ("" when no agent is).
func deviceDriverText(d *pb.DeviceDriver, now time.Time) string {
	if d == nil {
		return ""
	}
	s := d.Who + " is using it"
	if left := time.UnixMilli(d.ExpiresUnixMs).Sub(now); d.ExpiresUnixMs > 0 && left > 0 {
		s += " · " + minutesText(int32((left+time.Minute-1)/time.Minute)) + " left"
	}
	return s
}

// minutesText: 15 → "15 min", 60 → "1 hour", 90 → "1 hour 30 min".
func minutesText(m int32) string {
	h, mm := m/60, m%60
	var parts []string
	switch {
	case h == 1:
		parts = append(parts, "1 hour")
	case h > 1:
		parts = append(parts, fmt.Sprintf("%d hours", h))
	}
	if mm > 0 || h == 0 {
		parts = append(parts, fmt.Sprintf("%d min", mm))
	}
	return strings.Join(parts, " ")
}

// deviceDriven reports whether an agent is using any Device pane's device
// (its minutes left count down on screen).
func (a *App) deviceDriven() bool {
	for _, p := range a.panes {
		if p.DevicePhysical && p.DeviceDriver != nil {
			return true
		}
	}
	return false
}
