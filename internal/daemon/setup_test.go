package daemon

import (
	"path/filepath"
	"testing"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// Claude Code's first run is marked so (no agent view), until its trust
// dialog, which the agent view shows though there's no session file yet.
func TestClaudeFirstRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	bin := shortDir(t)
	fakeClaude(t, bin)
	claude := filepath.Join(bin, "claude")
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	g := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "g"}}}))
	script := claude + ` & printf 'Select login method:\n\n \342\235\257 1. Claude account\n'; read x; ` +
		`printf '\033[2J\033[H Accessing workspace:\n\n ~/app\n\n \342\235\257 No, exit\n   Yes, I trust this folder\n\n enter to confirm \302\267 esc to cancel\n'; wait`
	tab := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g,
		Pane: &pb.PaneSpec{Command: []string{"/bin/sh", "-c", script}}}}}))
	d.mu.Lock()
	paneID := d.tabs[tab].FocusedPaneId
	p := d.panes[paneID]
	d.mu.Unlock()
	agent := func() *pb.Agent {
		d.mu.Lock()
		d.detectAgents(nil)
		d.mu.Unlock()
		return p.snapshotInfo().Agent
	}
	waitFor(t, "its setup", func() bool { return agent().GetSettingUp() })
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Input{Input: &pb.Input{PaneId: paneID, Data: []byte("\n")}}})
	waitFor(t, "the setup's end", func() bool { a := agent(); return a != nil && !a.SettingUp })
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_WatchAgent{WatchAgent: &pb.WatchAgent{PaneId: paneID, Watch: true}}})
	waitEvent(t, c, func(ev *pb.ServerMessage) bool {
		v := ev.GetAgentView()
		return v != nil && v.Error == "" && len(v.Prompt.GetOptions()) == 2
	})
}

// The colours you see here reach a linked computer's panes, unless it has
// the app open itself.
func TestColorsReachLinkedComputers(t *testing.T) {
	t.Parallel()
	a, b := startComputer(t), startComputer(t)
	set := func(tc *testComputer, bg uint32) {
		call(t, tc.c, &pb.ClientMessage{Msg: &pb.ClientMessage_SetColors{SetColors: &pb.SetColors{Background: bg}}})
	}
	has := func(bg uint32) func() bool {
		return func() bool { c := b.d.colors.Load(); return c != nil && c.Background == bg }
	}
	set(a, 0xffffff) // before they're linked: told on connecting
	link(t, a, b)
	waitFor(t, "a's colours on b", has(0xffffff))
	set(a, 0x111111)
	waitFor(t, "a's new colours on b", has(0x111111))

	msg := &pb.ClientMessage{Msg: &pb.ClientMessage_SetColors{SetColors: &pb.SetColors{}}}
	from := &conn{d: b.d, peer: a.uid}
	app := &conn{d: b.d, kind: "mac", subscribed: true}
	b.d.mu.Lock()
	defer b.d.mu.Unlock()
	b.d.conns[app] = struct{}{}
	ignore, err := b.d.ownerCheck(from, msg)
	delete(b.d.conns, app)
	if err != nil || !ignore {
		t.Errorf("with b's own app open: ignore %v, err %v", ignore, err)
	}
}
