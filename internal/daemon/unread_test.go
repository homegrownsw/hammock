package daemon

import (
	"slices"
	"testing"
	"time"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

func markMsg(pane string, seen bool, at time.Time) *pb.ClientMessage {
	m := &pb.MarkAgent{PaneId: pane, Seen: seen}
	if !at.IsZero() {
		m.RemindAtUnixMs = at.UnixMilli()
	}
	return &pb.ClientMessage{Msg: &pb.ClientMessage_MarkAgent{MarkAgent: m}}
}

// markedAgent is the pane's agent and its Needs You item now.
func markedAgent(d *Daemon, pane string) (*pb.Agent, *pb.AttentionItem) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.panes[pane].snapshotInfo().GetAgent(), d.attention["at_"+pane]
}

func remindAt(d *Daemon, t time.Time) {
	d.mu.Lock()
	d.remindDue(t)
	d.mu.Unlock()
}

// pushes records the pushes asked for, by event.
func pushes(t *testing.T, d *Daemon) func() []string {
	var got []string
	d.mu.Lock()
	pushed = func(event, _ string) { got = append(got, event) }
	d.mu.Unlock()
	t.Cleanup(func() { d.mu.Lock(); pushed = nil; d.mu.Unlock() })
	_ = d.store.SetSetting("remote", "true") // (off, nothing's pushed)
	return func() []string { d.mu.Lock(); defer d.mu.Unlock(); return slices.Clone(got) }
}

func finish(d *Daemon, pane, said string) {
	hook(d, pane, "UserPromptSubmit", map[string]any{"session_id": "s1", "prompt": "go"})
	hook(d, pane, "Stop", map[string]any{"session_id": "s1", "last_assistant_message": said})
}

const idle = pb.AgentState_AGENT_STATE_IDLE

// A finished agent marked as seen rests, without its pane being focused; as
// unread it's back in Finished, without a notification, typing in it leaves
// it there, and coming to its pane clears it.
func TestMarkAgentSeenAndUnseen(t *testing.T) {
	d, c, pane := limitPane(t, "")
	finish(d, pane, "Fixed the test")
	call(t, c, markMsg(pane, true, time.Time{}))
	if a, at := markedAgent(d, pane); !a.Seen || at != nil {
		t.Fatalf("marked as seen: seen %v, item %v", a.Seen, at)
	}
	got := pushes(t, d)
	call(t, c, markMsg(pane, false, time.Time{}))
	a, at := markedAgent(d, pane)
	if a.Seen || at.GetState() != idle || !at.GetPutBack() || at.GetSummary() != "Fixed the test" || at.GetCreatedUnixMs() != a.StateSinceUnixMs {
		t.Fatalf("marked as unread: seen %v, item %v", a.Seen, at)
	}
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Input{Input: &pb.Input{PaneId: pane, Data: []byte("x")}}})
	if a, at := markedAgent(d, pane); a.Seen || at == nil {
		t.Fatalf("typed in: seen %v, item %v", a.Seen, at)
	}
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Focus{Focus: &pb.Focus{PaneId: pane}}})
	if a, at := markedAgent(d, pane); !a.Seen || at != nil {
		t.Fatalf("come back to: seen %v, item %v", a.Seen, at)
	}
	if p := got(); len(p) != 0 {
		t.Errorf("pushed %v, want nothing", p)
	}
}

// One waiting for your answer stays in Needs You when it's marked as seen;
// a failure goes, and comes back when marked as unread. One at work has
// nothing to mark.
func TestMarkAgentByState(t *testing.T) {
	d, c, pane := limitPane(t, "")
	hook(d, pane, "Notification", map[string]any{"session_id": "s1", "message": "Claude needs your permission to use Bash", "notification_type": "permission_prompt"})
	call(t, c, markMsg(pane, true, time.Time{}))
	if _, at := markedAgent(d, pane); at.GetState() != pb.AgentState_AGENT_STATE_NEEDS_INPUT {
		t.Fatalf("waiting, marked as seen: item %v", at)
	}
	hook(d, pane, "UserPromptSubmit", map[string]any{"session_id": "s1", "prompt": "go"})
	for _, m := range []*pb.ClientMessage{markMsg(pane, false, time.Time{}), markMsg(pane, true, time.Now().Add(time.Hour))} {
		if _, err := callErr(t, c, m); err == nil {
			t.Errorf("%v: accepted while it works", m)
		}
	}
	call(t, c, markMsg(pane, true, time.Time{})) // it started again meanwhile: nothing to do
	hook(d, pane, "StopFailure", map[string]any{"session_id": "s1", "error": "unknown"})
	call(t, c, markMsg(pane, true, time.Time{}))
	if _, at := markedAgent(d, pane); at != nil {
		t.Fatalf("failed, marked as seen: item %v", at)
	}
	call(t, c, markMsg(pane, false, time.Time{}))
	if _, at := markedAgent(d, pane); at.GetState() != pb.AgentState_AGENT_STATE_ERRORED {
		t.Fatalf("failed, marked as unread: item %v", at)
	}
	if _, err := callErr(t, c, markMsg(pane, true, time.Now().Add(-time.Minute))); err == nil {
		t.Error("a reminder in the past was accepted")
	}
}

// A reminder puts the agent away until its time, then brings its item back
// and says so, also when that passed while the computer slept.
func TestRemindMe(t *testing.T) {
	d, c, pane := limitPane(t, "")
	finish(d, pane, "Fixed the test")
	got := pushes(t, d)
	at := time.Now().Add(time.Hour)
	call(t, c, markMsg(pane, false, at))
	a, item := markedAgent(d, pane)
	if !a.Seen || item != nil || a.GetReminder().GetAtUnixMs() != at.UnixMilli() {
		t.Fatalf("put away: seen %v, item %v, reminder %v", a.Seen, item, a.GetReminder())
	}
	// Looked at meanwhile, it still comes back.
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Focus{Focus: &pb.Focus{PaneId: pane}}})
	remindAt(d, at.Add(-time.Second))
	if _, item := markedAgent(d, pane); item != nil {
		t.Fatalf("early: %v", item)
	}
	remindAt(d, at.Add(9*time.Hour))
	a, item = markedAgent(d, pane)
	if a.Seen || a.GetReminder() != nil || !item.GetReminder() || item.GetPutBack() || item.GetSummary() != "Fixed the test" {
		t.Fatalf("due: seen %v, reminder %v, item %v", a.Seen, a.GetReminder(), item)
	}
	if p := got(); !slices.Equal(p, []string{"finished"}) {
		t.Errorf("pushed %v, want one", p)
	}
	// Taken away before its time.
	call(t, c, markMsg(pane, true, at))
	call(t, c, markMsg(pane, true, time.Time{}))
	remindAt(d, at.Add(time.Hour))
	if a, item := markedAgent(d, pane); !a.Seen || item != nil {
		t.Fatalf("taken away: seen %v, item %v", a.Seen, item)
	}
}

// A prompt put off isn't back because the agent says it's still asking;
// something else it asks is.
func TestRemindMeOfAPrompt(t *testing.T) {
	d, c, pane := limitPane(t, "")
	ask := func(what string) {
		hook(d, pane, "Notification", map[string]any{"session_id": "s1", "message": what, "notification_type": "permission_prompt"})
	}
	ask("Claude needs your permission to use Bash")
	at := time.Now().Add(time.Hour)
	call(t, c, markMsg(pane, true, at))
	ask("Claude needs your permission to use Bash")
	if a, item := markedAgent(d, pane); item != nil || a.GetReminder() == nil {
		t.Fatalf("put off: item %v, reminder %v", item, a.GetReminder())
	}
	remindAt(d, at)
	if _, item := markedAgent(d, pane); item.GetState() != pb.AgentState_AGENT_STATE_NEEDS_INPUT || !item.GetReminder() {
		t.Fatalf("due: %v", item)
	}
	call(t, c, markMsg(pane, true, at))
	ask("Claude needs your permission to use WebFetch")
	if a, item := markedAgent(d, pane); item.GetReminder() || item == nil || a.GetReminder() != nil {
		t.Fatalf("asking for something else: item %v, reminder %v", item, a.GetReminder())
	}
}

// The agent moving on by itself takes its reminder away; a background
// task's progress turn doesn't.
func TestReminderGoesWhenTheAgentMovesOn(t *testing.T) {
	d, c, pane := limitPane(t, "")
	finish(d, pane, "Watching the build")
	at := time.Now().Add(time.Hour)
	call(t, c, markMsg(pane, true, at))
	hook(d, pane, "UserPromptSubmit", map[string]any{"session_id": "s1",
		"prompt": "<task-notification>\n<task-id>b1</task-id>\n<summary>Monitor event: \"build\"</summary>\n<event>step 1</event>\n</task-notification>"})
	remindAt(d, at)
	if a, item := markedAgent(d, pane); item != nil || a.GetReminder() == nil {
		t.Fatalf("in a progress turn: item %v, reminder %v", item, a.GetReminder())
	}
	hook(d, pane, "Stop", map[string]any{"session_id": "s1", "last_assistant_message": "ok"})
	if a, _ := markedAgent(d, pane); a.GetReminder() == nil {
		t.Fatal("a progress turn took the reminder away")
	}
	hook(d, pane, "UserPromptSubmit", map[string]any{"session_id": "s1", "prompt": "carry on"})
	hook(d, pane, "Stop", map[string]any{"session_id": "s1", "last_assistant_message": "Done"})
	call(t, c, markMsg(pane, true, time.Time{}))
	remindAt(d, at)
	if a, item := markedAgent(d, pane); item != nil || a.GetReminder() != nil {
		t.Fatalf("moved on: item %v, reminder %v", item, a.GetReminder())
	}
}

// A reminder outlives the daemon, and its session being resumed: a time
// that passed meanwhile comes once the agent's back.
func TestReminderSurvivesRestart(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	c := dial(t, dir)
	g := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "g"}}}))
	tab := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g, Pane: &pb.PaneSpec{Command: []string{"/bin/sh", "-c", "echo ready; exec cat"}}}}}))
	d.mu.Lock()
	pane := d.tabs[tab].FocusedPaneId
	d.mu.Unlock()
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_AttachPane{AttachPane: &pb.AttachPane{PaneId: pane}}})
	waitOutput(t, c, pane, "ready")
	finish(d, pane, "Fixed the test")
	at := time.Now().Add(time.Hour)
	call(t, c, markMsg(pane, true, at))
	c.Close()
	d.Shutdown()

	d2 := startDaemon(t, dir)
	defer d2.Shutdown()
	if a, item := markedAgent(d2, pane); item != nil || a.GetReminder().GetAtUnixMs() != at.UnixMilli() {
		t.Fatalf("after the restart: item %v, reminder %v", item, a.GetReminder())
	}
	// As after the computer restarts: its session is resumed.
	p := d2.panes[pane]
	p.mu.Lock()
	carry := carryReminder(p.info.Agent, true)
	p.info.Agent.State, p.info.Agent.StateSinceUnixMs = pb.AgentState_AGENT_STATE_STARTING, time.Now().UnixMilli()+1
	carry()
	p.mu.Unlock()
	remindAt(d2, at)
	if _, item := markedAgent(d2, pane); item != nil {
		t.Fatalf("while its session is resumed: %v", item)
	}
	hook(d2, pane, "SessionStart", map[string]any{"session_id": "s1"})
	remindAt(d2, at)
	if a, item := markedAgent(d2, pane); a.Seen || !item.GetReminder() || item.GetSummary() != "Fixed the test" {
		t.Fatalf("due: seen %v, item %v", a.Seen, item)
	}
}

// A program that reported it's done can be marked as unread, and put off,
// as an agent can.
func TestMarkReportingProgram(t *testing.T) {
	d, c, pane := limitPane(t, "")
	hook(d, pane, "SessionEnd", map[string]any{"session_id": "s1"})
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Input{Input: &pb.Input{PaneId: pane, Data: []byte("\x1b]7501;state=done:app=brew:msg=VXBncmFkZWQ=\x07\n")}}})
	waitFor(t, "the report", func() bool { a, _ := markedAgent(d, pane); return a.GetReported() && a.State == idle })
	call(t, c, markMsg(pane, true, time.Time{}))
	if a, item := markedAgent(d, pane); !a.Seen || item != nil {
		t.Fatalf("marked as seen: %v, item %v", a, item)
	}
	call(t, c, markMsg(pane, false, time.Time{}))
	if a, item := markedAgent(d, pane); a.Seen || !item.GetProgram() || item.GetSummary() != "Upgraded" {
		t.Fatalf("marked as unread: %v, item %v", a, item)
	}
	at := time.Now().Add(time.Hour)
	call(t, c, markMsg(pane, true, at))
	remindAt(d, at)
	if a, item := markedAgent(d, pane); a.Seen || !item.GetReminder() || item.GetSummary() != "Upgraded" {
		t.Fatalf("due: %v, item %v", a, item)
	}
}

// A program's reminder outlasts it: the shell's back at its prompt, and
// what it finished is still to come back.
func TestReminderOutlastsItsProgram(t *testing.T) {
	d, c, pane := limitPane(t, "")
	hook(d, pane, "SessionEnd", map[string]any{"session_id": "s1"})
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Input{Input: &pb.Input{PaneId: pane, Data: []byte("\x1b]7501;state=done:app=brew:msg=VXBncmFkZWQ=\x07\n")}}})
	waitFor(t, "the report", func() bool { a, _ := markedAgent(d, pane); return a.GetReported() && a.State == idle })
	at := time.Now().Add(time.Hour)
	call(t, c, markMsg(pane, true, at))
	d.mu.Lock()
	d.statusEnded(d.panes[pane])
	d.mu.Unlock()
	remindAt(d, at)
	if a, item := markedAgent(d, pane); !item.GetReminder() || item.GetSummary() != "Upgraded" {
		t.Fatalf("due: %v, item %v", a, item)
	}
}

// Going to the pane from your other computer is seeing it, without moving
// this one's focus.
func TestSeenFromLinkedComputer(t *testing.T) {
	d, c, pane := limitPane(t, "")
	finish(d, pane, "Fixed the test")
	call(t, c, markMsg(pane, true, time.Time{}))
	call(t, c, markMsg(pane, false, time.Time{}))
	d.mu.Lock()
	d.comp.links["us_studio"] = &pb.StoredLink{Record: &pb.Computer{UserId: "us_studio"}}
	d.mu.Unlock()
	other := &conn{d: d, peer: "us_studio"}
	if _, err := other.handle(&pb.ClientMessage{Msg: &pb.ClientMessage_Focus{Focus: &pb.Focus{PaneId: pane}}}); err != nil {
		t.Fatal(err)
	}
	if a, item := markedAgent(d, pane); !a.Seen || item != nil {
		t.Fatalf("seen %v, item %v", a.Seen, item)
	}
}

// The reminder you set is yours: a guest gets its item quietly, and isn't
// told when it's due.
func TestReminderIsNotTheGuests(t *testing.T) {
	d, _, pane := limitPane(t, "")
	d.mu.Lock()
	defer d.mu.Unlock()
	g := d.groups[d.groupOfPane(pane)]
	g.Members = []*pb.Member{{UserId: "us_driver", Role: pb.Role_ROLE_DRIVER}}
	info := d.panes[pane].snapshotInfo()
	info.Agent = &pb.Agent{State: idle, Reminder: &pb.AgentReminder{AtUnixMs: 1}}
	u := &pb.StateUpdate{Panes: []*pb.Pane{info}, Attention: []*pb.AttentionItem{{Id: "at_" + pane, PaneId: pane, State: idle, Reminder: true}}}
	got := d.filterFor(&conn{d: d, peer: "us_driver"}, u)
	if a := got.Attention[0]; a.Reminder || !a.PutBack || got.Panes[0].Agent.Reminder != nil {
		t.Errorf("a guest: %v", got)
	}
	if !u.Attention[0].Reminder || info.Agent.Reminder == nil {
		t.Error("the host's own changed")
	}
}

// One that failed is still to come back once its session is resumed.
func TestReminderOfAFailureThroughResuming(t *testing.T) {
	a := &pb.Agent{State: pb.AgentState_AGENT_STATE_ERRORED, StateSinceUnixMs: 5,
		Reminder: &pb.AgentReminder{State: pb.AgentState_AGENT_STATE_ERRORED, StateSinceUnixMs: 5}}
	for i, s := range []pb.AgentState{pb.AgentState_AGENT_STATE_STARTING, idle} {
		carry := carryReminder(a, true)
		a.State, a.StateSinceUnixMs = s, int64(6+i)
		carry()
	}
	if r := liveReminder(a); r == nil || r.State != idle {
		t.Errorf("reminder %v", r)
	}
}

// Whether you've seen an agent's work is yours to say: an agent can't, a
// guest who drives can (but not set a reminder, which would notify the
// host), and it goes to the computer the pane is on.
func TestWhoMayMarkAgents(t *testing.T) {
	d, _, pane := limitPane(t, "")
	agent := &conn{d: d, caller: &caller{pane: pane, agent: true}}
	if err := agent.agentCheck(markMsg(pane, true, time.Time{})); err != errAgentOnly {
		t.Errorf("an agent: %v", err)
	}
	if !plainAllowed(markMsg(pane, true, time.Time{})) {
		t.Error("asked about from a shell of yours")
	}
	d.mu.Lock()
	g := d.groups[d.groupOfPane(pane)]
	g.Members = []*pb.Member{{UserId: "us_driver", Role: pb.Role_ROLE_DRIVER}, {UserId: "us_viewer", Role: pb.Role_ROLE_VIEWER}}
	d.mu.Unlock()
	for _, tc := range []struct {
		peer string
		at   time.Time
		ok   bool
	}{{"us_driver", time.Time{}, true}, {"us_driver", time.Now().Add(time.Hour), false}, {"us_viewer", time.Time{}, false}} {
		if _, err := (&conn{d: d, peer: tc.peer}).peerCheck(markMsg(pane, false, tc.at)); (err == nil) != tc.ok {
			t.Errorf("%s, reminder %v: %v", tc.peer, !tc.at.IsZero(), err)
		}
	}
	d.mu.Lock()
	l := fakeLinked(t, d)
	l.applyLocked(linkedState(true, idle), true)
	d.mu.Unlock()
	if route, err := d.routeFor(nil, markMsg("pn_s", false, time.Now().Add(time.Hour))); route != l || err != nil {
		t.Errorf("a linked computer's pane: %v, %v", route, err)
	}
}

// What you put back on a linked computer isn't news for this one's phones.
func TestPutBackOnLinkedComputerIsQuiet(t *testing.T) {
	a := startComputer(t)
	got := pushes(t, a.d)
	a.d.mu.Lock()
	l := fakeLinked(t, a.d)
	u := linkedState(true, idle)
	u.Attention[0].PutBack = true
	l.applyLocked(u, true)
	a.d.mu.Unlock()
	if p := got(); len(p) != 0 {
		t.Errorf("pushed %v", p)
	}
}

// In a Group shared with you, an agent you watched finish comes back when you
// mark it as unread, not when its host does.
func TestGuestMarksWhatItWatched(t *testing.T) {
	d := startDaemon(t, shortDir(t))
	d.mu.Lock()
	defer d.mu.Unlock()
	l := newLink(d, &pb.InviteToken{HostUserId: "us_host"})
	c := &conn{d: d, presence: &pb.Presence{Foreground: true, VisiblePaneIds: []string{"pn_s"}}}
	d.conns[c] = struct{}{}
	defer delete(d.conns, c)
	says := func(state pb.AgentState, since int64, putBack bool) {
		u := linkedState(true, state)
		u.Panes[0].Agent = &pb.Agent{Harness: "claude", State: state, StateSinceUnixMs: since}
		u.Attention[0].CreatedUnixMs, u.Attention[0].PutBack = since, putBack
		if state != idle {
			u.Attention = nil
		}
		l.applyLocked(u, false)
	}
	check := func(what string, unread bool) {
		t.Helper()
		if seen, item := l.panes["pn_s"].Agent.Seen, l.attn["at_pn_s"]; seen == unread || (item != nil) != unread {
			t.Errorf("%s: seen %v, item %v", what, seen, item)
		}
	}
	says(pb.AgentState_AGENT_STATE_WORKING, 1, false)
	says(idle, 2, false)
	check("watched", false)
	says(idle, 2, true)
	check("marked by its host", false)
	d.mu.Unlock()
	_, _ = l.forward(c, markMsg("pn_s", false, time.Time{})) // (no host to answer)
	d.mu.Lock()
	says(idle, 2, true)
	check("marked by you", true)
}

// A phone that wants no word of finished agents still gets the reminders
// you set; one that wants no notifications doesn't.
func TestReminderPushes(t *testing.T) {
	for _, tc := range []struct {
		events []string
		want   bool
	}{{[]string{"needs_input"}, true}, {[]string{liveEvent, badgeEvent}, false}, {nil, false}} {
		if got := notifies(&pb.RegisterPush{Events: tc.events}); got != tc.want {
			t.Errorf("notifies(%v) = %v", tc.events, got)
		}
	}
}
