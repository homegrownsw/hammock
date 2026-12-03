package daemon

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

func TestDeviceGrantMinutes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HMK_CONFIG_DIR", dir)
	if got := deviceGrantMinutes(); !slices.Equal(got, []int32{15, 60, 240}) {
		t.Fatalf("default: %v", got)
	}
	os.WriteFile(filepath.Join(dir, "config"), []byte("device-grant-times = 2h, 5m, nonsense, 30\n"), 0o600)
	if got := deviceGrantMinutes(); !slices.Equal(got, []int32{5, 30, 120}) {
		t.Fatalf("configured: %v", got)
	}
}

// An agent uses a real device only while the person allows it, for the
// time they pick, and only one the pane lets agents ask for.
func TestDeviceGrant(t *testing.T) {
	t.Setenv("HMK_CONFIG_DIR", t.TempDir())
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	ui := dial(t, dir)
	call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_Subscribe{Subscribe: &pb.Subscribe{}}})
	cat := &pb.PaneSpec{Command: []string{"/bin/cat"}}
	g := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "a"}}}))
	tab := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g, Pane: cat}}}))
	d.mu.Lock()
	agentPane := d.tabs[tab].FocusedPaneId
	d.mu.Unlock()
	const udid = "TEST-DEVICE"
	devPane := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreatePane{CreatePane: &pb.CreatePane{
		SplitPaneId: agentPane, Spec: &pb.PaneSpec{Simulator: "ios:" + udid}}}}))
	d.mu.Lock()
	physical := d.panes[devPane].snapshotInfo().DevicePhysical
	d.mu.Unlock()
	if !physical {
		t.Fatal("a Device pane isn't marked physical")
	}

	agent := dialAs(t, dir, &caller{pane: agentPane, agent: true}, "mcp")
	shot := func() error {
		_, err := try(agent, &pb.ClientMessage{Msg: &pb.ClientMessage_SimulatorCall{SimulatorCall: &pb.SimulatorCall{PaneId: devPane, Op: "screenshot"}}})
		return err
	}
	// An agent can't open a device's pane itself: only "use" shows it.
	if _, err := try(agent, &pb.ClientMessage{Msg: &pb.ClientMessage_CreatePane{CreatePane: &pb.CreatePane{
		SplitPaneId: agentPane, Spec: &pb.PaneSpec{Simulator: "ios:" + udid}}}}); err == nil {
		t.Fatal("an agent opened a Device pane")
	}
	// Off (as it starts): agents can't use it at all.
	if err := shot(); err == nil || !strings.Contains(err.Error(), "Agents Can Ask") {
		t.Fatalf("with agents off: %v", err)
	}
	// Nor can an agent turn it on.
	if _, err := try(agent, &pb.ClientMessage{Msg: &pb.ClientMessage_SimulatorCall{SimulatorCall: &pb.SimulatorCall{PaneId: devPane, Op: "agents", ArgsJson: `{"on":true}`}}}); err == nil {
		t.Fatal("an agent let agents use a device")
	}
	call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_SimulatorCall{SimulatorCall: &pb.SimulatorCall{PaneId: devPane, Op: "agents", ArgsJson: `{"on":true}`}}})
	if !deviceAgentsAllowed(udid) {
		t.Fatal("agents still can't ask")
	}

	// Even a screenshot asks, with the lengths to pick from.
	ask := func() *pb.GrantRequest {
		ev := waitEvent(t, ui, func(ev *pb.ServerMessage) bool { return len(ev.GetState().GetGrants()) > 0 })
		return ev.GetState().Grants[0]
	}
	done := make(chan error, 1)
	go func() { done <- shot() }()
	gr := ask()
	if !slices.Equal(gr.Minutes, []int32{15, 60, 240}) || !strings.Contains(gr.Headline, "wants to use") {
		t.Fatalf("asked %q with %v", gr.Headline, gr.Minutes)
	}
	// The agent can't answer it.
	if _, err := try(agent, &pb.ClientMessage{Msg: &pb.ClientMessage_RespondGrant{RespondGrant: &pb.RespondGrant{Id: gr.Id, Decision: pb.RespondGrant_DECISION_ALLOW_ONCE, Minutes: 60}}}); err == nil {
		t.Fatal("an agent answered its own device grant")
	}
	call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_RespondGrant{RespondGrant: &pb.RespondGrant{Id: gr.Id, Decision: pb.RespondGrant_DECISION_ALLOW_ONCE, Minutes: 60}}})
	<-done // the screenshot itself fails: there's no such device
	d.mu.Lock()
	granted := d.deviceGranted(agentPane, udid)
	driver := d.deviceDriver(udid)
	d.mu.Unlock()
	if !granted || driver == nil || driver.AgentPaneId != agentPane {
		t.Fatalf("not granted after allowing it: %v %v", granted, driver)
	}
	if left := time.Until(time.UnixMilli(driver.ExpiresUnixMs)); left < 59*time.Minute || left > 61*time.Minute {
		t.Fatalf("granted for %v, not an hour", left)
	}
	// The pane shows who's using it.
	waitFor(t, "the pane to show its driver", func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.panes[devPane].snapshotInfo().DeviceDriver.GetAgentPaneId() == agentPane
	})
	// Granted: no more asking.
	shot()
	d.mu.Lock()
	pending := len(d.grants)
	d.mu.Unlock()
	if pending != 0 {
		t.Fatal("asked again while granted")
	}

	// You end it: the next call asks again, and No is no.
	call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_SimulatorCall{SimulatorCall: &pb.SimulatorCall{PaneId: devPane, Op: "end_grant"}}})
	d.mu.Lock()
	granted = d.deviceGranted(agentPane, udid)
	d.mu.Unlock()
	if granted {
		t.Fatal("still granted after End")
	}
	go func() { done <- shot() }()
	gr = ask()
	call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_RespondGrant{RespondGrant: &pb.RespondGrant{Id: gr.Id, Decision: pb.RespondGrant_DECISION_DENY}}})
	if err := <-done; err == nil || !strings.Contains(err.Error(), "didn't let you") {
		t.Fatalf("denied: %v", err)
	}

	// An older client's Allow (no minutes): the shortest.
	go func() { done <- shot() }()
	gr = ask()
	call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_RespondGrant{RespondGrant: &pb.RespondGrant{Id: gr.Id, Decision: pb.RespondGrant_DECISION_ALLOW_ONCE}}})
	<-done
	d.mu.Lock()
	driver = d.deviceDriver(udid)
	d.mu.Unlock()
	if left := time.Until(time.UnixMilli(driver.GetExpiresUnixMs())); left > 16*time.Minute {
		t.Fatalf("an answer without minutes granted %v", left)
	}

	// The device's pane closing ends it.
	call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_ClosePane{ClosePane: &pb.ClosePane{PaneId: devPane}}})
	waitFor(t, "the grant to end", func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.deviceDriver(udid) == nil
	})
}

// A program outside Hammock's panes can't use a real device: they'd all
// share one grant.
func TestDeviceRefusesOutside(t *testing.T) {
	t.Setenv("HMK_CONFIG_DIR", t.TempDir())
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	ui := dial(t, dir)
	g := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "a"}}}))
	tab := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g, Pane: &pb.PaneSpec{Simulator: "ios:TEST-DEVICE"}}}}))
	d.mu.Lock()
	devPane := d.tabs[tab].FocusedPaneId
	d.mu.Unlock()
	call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_SimulatorCall{SimulatorCall: &pb.SimulatorCall{PaneId: devPane, Op: "agents", ArgsJson: `{"on":true}`}}})
	outside := dialAs(t, dir, &caller{pane: outsidePane, agent: true}, "cli")
	_, err := try(outside, &pb.ClientMessage{Msg: &pb.ClientMessage_SimulatorCall{SimulatorCall: &pb.SimulatorCall{PaneId: devPane, Op: "screenshot"}}})
	if err == nil || !strings.Contains(err.Error(), "Hammock pane") {
		t.Fatalf("a program outside the panes: %v", err)
	}
	// Nor does a client's own claim to be another computer's agent count.
	agentFields := &pb.SimulatorCall{PaneId: devPane, Op: "agents", ArgsJson: `{"on":false}`, AgentPaneId: "pn_x", AgentWho: "Someone"}
	call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_SimulatorCall{SimulatorCall: agentFields}})
	if deviceAgentsOn("ios:TEST-DEVICE") {
		t.Fatal("the person's switch didn't go off")
	}
}
