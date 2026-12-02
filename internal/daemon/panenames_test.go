package daemon

import (
	"strings"
	"testing"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// A pane takes the name it's made with, keeps it through a restart of the
// daemon, and is renamed (or unnamed) by RenamePane.
func TestPaneNames(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	ui := dial(t, dir)
	call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_Subscribe{Subscribe: &pb.Subscribe{}}})
	g := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "a"}}}))
	tab := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g, Pane: &pb.PaneSpec{Command: []string{"/bin/cat"}}}}}))
	d.mu.Lock()
	first := d.tabs[tab].FocusedPaneId
	d.mu.Unlock()
	id := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreatePane{CreatePane: &pb.CreatePane{
		SplitPaneId: first, Spec: &pb.PaneSpec{Command: []string{"/bin/cat"}, Name: "  Metro\n(list   filters) "},
	}}}))
	name := func() string {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.panes[id].snapshotInfo().Name
	}
	if n := name(); n != "Metro (list filters)" {
		t.Fatalf("made with name %q", n)
	}
	call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_RenamePane{RenamePane: &pb.RenamePane{PaneId: id, Name: "iOS build"}}})
	if n := name(); n != "iOS build" {
		t.Fatalf("renamed %q", n)
	}
	d.Shutdown()
	d = startDaemon(t, dir)
	defer d.Shutdown()
	if n := name(); n != "iOS build" {
		t.Fatalf("after a restart %q", n)
	}
	ui = dial(t, dir)
	call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_RenamePane{RenamePane: &pb.RenamePane{PaneId: id}}})
	if n := name(); n != "" {
		t.Fatalf("unnamed %q", n)
	}
}

// A float made minimised waits on the shelf, and focus stays where it was.
func TestCreateFloatMinimised(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	ui := dial(t, dir)
	g := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "a"}}}))
	tab := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g, Pane: &pb.PaneSpec{Command: []string{"/bin/cat"}}}}}))
	d.mu.Lock()
	first := d.tabs[tab].FocusedPaneId
	d.mu.Unlock()
	id := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreatePane{CreatePane: &pb.CreatePane{
		SplitPaneId: first, Floating: true, Minimised: true, Spec: &pb.PaneSpec{Command: []string{"/bin/cat"}},
	}}}))
	d.mu.Lock()
	defer d.mu.Unlock()
	tb := d.tabs[tab]
	if len(tb.Floating) != 1 || tb.Floating[0].PaneId != id || !tb.Floating[0].Minimised {
		t.Fatalf("floating %v", tb.Floating)
	}
	if tb.FocusedPaneId != first {
		t.Fatalf("focus moved to %q", tb.FocusedPaneId)
	}
}

// An agent another agent started may message it back, as a subagent
// reports to its parent, but not anyone else it didn't start.
func TestStartedAgentMessagesItsStarter(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	ui := dial(t, dir)
	cat := &pb.PaneSpec{Command: []string{"/bin/cat"}}
	g := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "a"}}}))
	tab := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g, Pane: cat}}}))
	d.mu.Lock()
	parent := d.tabs[tab].FocusedPaneId
	d.mu.Unlock()
	stranger := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreatePane{CreatePane: &pb.CreatePane{SplitPaneId: parent, Spec: cat}}}))

	p := dialAs(t, dir, &caller{pane: parent, agent: true}, "cli")
	child := client.CreatedID(call(t, p, &pb.ClientMessage{Msg: &pb.ClientMessage_CreatePane{CreatePane: &pb.CreatePane{SplitPaneId: parent, Spec: cat}}}))

	c := dialAs(t, dir, &caller{pane: child, agent: true}, "cli")
	send := func(to string) error {
		_, err := try(c, &pb.ClientMessage{Msg: &pb.ClientMessage_AgentSend{AgentSend: &pb.AgentSend{PaneId: to, Text: "done"}}})
		return err
	}
	// No agent runs in the parent's pane here: the message gets past the
	// check and fails on that, not on scope.
	if err := send(parent); err != nil && strings.Contains(err.Error(), errAgentScope.Error()) {
		t.Fatalf("to the agent that started it: %v", err)
	}
	if err := send(stranger); err == nil || !strings.Contains(err.Error(), errAgentScope.Error()) {
		t.Fatalf("to a pane it didn't start: %v", err)
	}
}
