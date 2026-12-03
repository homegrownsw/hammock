package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

func simLabels(items []menuItem) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.label)
	}
	return out
}

func TestSimItemsByPlatform(t *testing.T) {
	a := &App{panes: map[string]*pb.Pane{}}
	sim := func(id, platform string) *pb.Pane {
		p := &pb.Pane{Id: id, Kind: pb.PaneKind_PANE_KIND_SIMULATOR, DevicePlatform: platform}
		a.panes[id] = p
		return p
	}
	sim("iphone", "iOS")
	sim("appletv", "tvOS")
	sim("androidtv", "Android TV")
	phone := sim("android", "Android")

	if l := simLabels(a.simItems("iphone")); !slices.Contains(l, "Lock") || !slices.Contains(l, "Toggle Software Keyboard") {
		t.Errorf("iPhone: %v", l)
	}
	if l := simLabels(a.simItems("appletv")); !slices.Contains(l, "Siri") || slices.Contains(l, "Lock") {
		t.Errorf("Apple TV: %v", l)
	}
	if l := simLabels(a.simItems("androidtv")); !slices.Contains(l, "Select") || slices.Contains(l, "Siri") || slices.Contains(l, "Lock") {
		t.Errorf("Android TV: %v", l)
	}
	l := simLabels(a.simItems("android"))
	for _, want := range []string{"Back", "Home", "Recents", "Power", "Rotate Left"} {
		if !slices.Contains(l, want) {
			t.Errorf("Android: missing %q in %v", want, l)
		}
	}
	if slices.Contains(l, "Lock") || slices.ContainsFunc(l, func(s string) bool { return s == "Start in Hammock" }) {
		t.Errorf("Android, running in Hammock: %v", l)
	}
	// Offered: started, or taken over from Android Studio.
	phone.DeviceElsewhere, phone.DeviceNote = true, "The emulator isn't running"
	if l := simLabels(a.simItems("android")); !slices.Contains(l, "Start in Hammock") {
		t.Errorf("stopped: %v", l)
	}
	phone.DeviceNote = "Running in Android Studio"
	if l := simLabels(a.simItems("android")); !slices.Contains(l, "Restart in Hammock (stops it in Android Studio)") {
		t.Errorf("in Studio: %v", l)
	}
	// Each copies the device's clipboard to the terminal's.
	for _, id := range []string{"iphone", "androidtv", "android"} {
		if !slices.Contains(simLabels(a.simItems(id)), "Copy Device Clipboard") {
			t.Errorf("%s: no Copy Device Clipboard", id)
		}
	}
	if slices.Contains(simLabels(a.simItems("appletv")), "Copy Device Clipboard") {
		t.Error("an Apple TV has no clipboard")
	}
	if !isTVPane(a.panes["androidtv"]) || !isTVPane(a.panes["appletv"]) || isTVPane(phone) {
		t.Error("isTVPane")
	}
}

// A Device pane (a real iPhone): no simulator's buttons until it's set up,
// End while an agent uses it, and the agents toggle, ticked when on.
func TestDeviceItems(t *testing.T) {
	a := &App{panes: map[string]*pb.Pane{}}
	p := &pb.Pane{Id: "d", Kind: pb.PaneKind_PANE_KIND_SIMULATOR, DevicePlatform: "iOS", DevicePhysical: true, DeviceUdid: "ios:0000",
		DeviceSetup: &pb.DeviceSetup{Step: "team"}}
	a.panes["d"] = p
	if l := simLabels(a.simItems("d")); !slices.Equal(l, []string{"Agents Can Ask to Use This Device"}) {
		t.Errorf("setting up: %v", l)
	}
	p.DeviceSetup, p.DeviceBooted, p.DeviceAgents = nil, true, true
	p.DeviceDriver = &pb.DeviceDriver{AgentPaneId: "a1", Who: "Claude in Work ▸ api"}
	l := simLabels(a.simItems("d"))
	for _, want := range []string{"End Claude in Work ▸ api's Use", "✓ Agents Can Ask to Use This Device", "Home", "Lock", "Screenshot to File"} {
		if !slices.Contains(l, want) {
			t.Errorf("missing %q in %v", want, l)
		}
	}
	if slices.Contains(l, "Toggle Software Keyboard") || slices.Contains(l, "Open Phone") {
		t.Errorf("a simulator's: %v", l)
	}
	if isLive(p) {
		t.Error("a real device's picture is the apps' alone")
	}
}

func TestDeviceTexts(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	d := &pb.DeviceDriver{Who: "Claude in Work ▸ api", ExpiresUnixMs: now.Add(14*time.Minute + 10*time.Second).UnixMilli()}
	if got := deviceDriverText(d, now); got != "Claude in Work ▸ api is using it · 15 min left" {
		t.Errorf("%q", got)
	}
	d.ExpiresUnixMs = now.Add(90 * time.Minute).UnixMilli()
	if got := deviceDriverText(d, now); got != "Claude in Work ▸ api is using it · 1 hour 30 min left" {
		t.Errorf("%q", got)
	}
	if deviceDriverText(nil, now) != "" {
		t.Error("nobody's using it")
	}
	for m, want := range map[int32]string{15: "15 min", 60: "1 hour", 240: "4 hours", 0: "0 min"} {
		if got := minutesText(m); got != want {
			t.Errorf("%d: %q, want %q", m, got, want)
		}
	}
	for _, c := range []struct {
		p    *pb.Pane
		want string
	}{
		{&pb.Pane{DeviceSetup: &pb.DeviceSetup{Step: "automation"}}, "Enter the passcode on the device to finish setting it up"},
		{&pb.Pane{DeviceSetup: &pb.DeviceSetup{Step: "error", Detail: "No signing team"}}, "Setup failed: No signing team"},
		{&pb.Pane{DeviceNote: "Unlock it to connect"}, "Unlock it to connect"},
		{&pb.Pane{DeviceBooted: true}, "Connected"},
	} {
		if got := deviceState(c.p); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}

// Its placeholder: the device's name, its state and who's using it, and
// never "simulator".
func TestDevicePlaceholder(t *testing.T) {
	a := scheduleApp()
	p := &pb.Pane{Id: "d", Title: "Sam's iPhone", Kind: pb.PaneKind_PANE_KIND_SIMULATOR, DevicePhysical: true, DeviceBooted: true,
		DeviceDriver: &pb.DeviceDriver{Who: "Claude in Work ▸ api", ExpiresUnixMs: time.Now().Add(time.Hour).UnixMilli()}}
	a.drawSimulatorPlaceholder(p, rect{0, 0, a.w, 12})
	all := screenText(a.scr)
	for _, want := range []string{"Sam's iPhone", "Connected", "Claude in Work ▸ api is using it · ", "Devices show in the Hammock app."} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in\n%s", want, all)
		}
	}
	if strings.Contains(strings.ToLower(all), "simulator") {
		t.Errorf("says simulator:\n%s", all)
	}
}

// A timed request (an agent asking to use a real device) offers one Allow
// per length, and Deny, with no Always.
func TestTimedGrantMenu(t *testing.T) {
	a := scheduleApp()
	a.grants = []*pb.GrantRequest{{Id: "gr1", Headline: "Claude in Work ▸ api wants to use Sam's iPhone", Minutes: []int32{15, 60, 240}}}
	a.grantMenu("gr1", 0, 0)
	m, ok := a.overlay.(*menu)
	if !ok {
		t.Fatal("no menu")
	}
	var acts []string
	for _, it := range m.items {
		if !it.disabled && !it.sep {
			acts = append(acts, it.label)
		}
	}
	if want := []string{"Allow for 15 min", "Allow for 1 hour", "Allow for 4 hours", "Deny"}; !slices.Equal(acts, want) {
		t.Errorf("%v, want %v", acts, want)
	}
}
