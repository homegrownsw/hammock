package daemon

import (
	"context"
	"errors"
	"testing"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
	"github.com/homegrownsw/hammock/internal/vt"
)

// testPhone is a phone's connection to d whose pings the test answers.
type testPhone struct {
	t      *testing.T
	d      *Daemon
	c      *conn
	hangUp context.CancelFunc
	pings  chan chan struct{} // each ping, closed to answer it
}

func phoneOn(t *testing.T, d *Daemon, device string) *testPhone {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	p := &testPhone{t: t, d: d, hangUp: cancel, pings: make(chan chan struct{}, 100)}
	p.c = &conn{d: d, deviceID: device, remote: true, authed: true, ctx: ctx, cancel: cancel, out: make(chan outMsg, sendQueue), attached: map[string]*pane{}}
	p.c.ping = func(ctx context.Context) error {
		answer := make(chan struct{})
		p.pings <- answer
		select {
		case <-answer:
			return nil
		case <-ctx.Done():
			return errors.New("gone")
		}
	}
	d.mu.Lock()
	d.conns[p.c] = struct{}{}
	d.mu.Unlock()
	t.Cleanup(p.drop)
	return p
}

// drop ends its connection, as the daemon does once it's noticed.
func (p *testPhone) drop() {
	p.hangUp()
	p.d.mu.Lock()
	delete(p.d.conns, p.c)
	p.d.mu.Unlock()
}

// shows says what's on its screen ("": nothing).
func (p *testPhone) shows(pane string) {
	p.t.Helper()
	m := &pb.Presence{}
	if pane != "" {
		m = &pb.Presence{OnScreen: true, VisiblePaneIds: []string{pane}, FocusedPaneId: pane}
	}
	p.says(m)
}

func (p *testPhone) says(m *pb.Presence) {
	p.t.Helper()
	if _, err := p.c.handle(&pb.ClientMessage{Msg: &pb.ClientMessage_Presence{Presence: m}}); err != nil {
		p.t.Fatal(err)
	}
}

func (p *testPhone) answer() { close(<-p.pings) }

// seenPane is a daemon with an agent's pane, and what it says of it.
type seenPane struct {
	t      *testing.T
	d      *Daemon
	tc     *testComputer
	app    *client.Client // the Mac app
	id     string
	pushes *int // notifications asked for since the last check
}

func newSeenPane(t *testing.T) *seenPane {
	t.Helper()
	t.Cleanup(func() { pushed = nil })                           // (once the daemon's stopped)
	s := &seenPane{t: t, tc: startComputer(t), pushes: new(int)} // (one phones can connect to: else nothing's pushed)
	s.d, s.app = s.tc.d, s.tc.c
	g := client.CreatedID(call(t, s.app, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "Agents"}}}))
	tab := client.CreatedID(call(t, s.app, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g,
		Pane: &pb.PaneSpec{Command: []string{"/bin/cat"}}}}}))
	s.d.mu.Lock()
	s.id = s.d.tabs[tab].FocusedPaneId
	s.d.mu.Unlock()
	s.d.mu.Lock()
	pushed = func(string, string) { *s.pushes++ } // (called with d.mu held)
	s.d.mu.Unlock()
	return s
}

func (s *seenPane) finishes() {
	hook(s.d, s.id, "UserPromptSubmit", map[string]any{"prompt": "go"})
	hook(s.d, s.id, "Stop", map[string]any{"last_assistant_message": "done"})
}

// is checks whether its finish counts as seen, and that you've been told of
// it once since the last check if not (and not at all if so).
func (s *seenPane) is(what string, seen, held bool) {
	s.t.Helper()
	s.d.mu.Lock()
	defer s.d.mu.Unlock()
	want := 1
	if seen {
		want = 0
	}
	got, item := s.d.panes[s.id].snapshotInfo().GetAgent().GetSeen(), s.d.attention["at_"+s.id]
	if got != seen || (item == nil) != seen || *s.pushes != want || (s.d.holds[s.id] != nil) != held {
		s.t.Fatalf("%s: seen %v, item %v, told %d times, held %v; want seen %v, held %v", what, got, item, *s.pushes, s.d.holds[s.id] != nil, seen, held)
	}
	*s.pushes = 0
}

func (s *seenPane) settles() {
	s.t.Helper()
	waitFor(s.t, "the finish to be settled", func() bool {
		s.d.mu.Lock()
		defer s.d.mu.Unlock()
		return s.d.holds[s.id] == nil
	})
}

// timesOut is the end of the time phones have to answer.
func (s *seenPane) timesOut() {
	s.d.mu.Lock()
	defer s.d.mu.Unlock()
	s.d.holdTimedOut(s.d.holds[s.id], s.id)
}

// An agent finishing on a phone's screen is seen once the phone shows it's
// there; you're told, once, if it isn't.
func TestFinishOnAPhoneThatMayBeGone(t *testing.T) {
	s := newSeenPane(t)
	a := phoneOn(t, s.d, "dv_a")
	a.shows(s.id)

	s.finishes()
	s.is("asking the phone", true, true)
	a.answer()
	s.settles()
	s.is("it answered", true, false)

	s.finishes()
	s.timesOut()
	s.is("it's gone", false, false)
	s.finishes()
	s.is("still gone", false, false)
	a.answer() // the ping before: only a slow link
	waitFor(t, "the phone to count again", func() bool {
		s.d.mu.Lock()
		defer s.d.mu.Unlock()
		return s.d.looker(s.id) == maybeLooking
	})
	s.finishes()
	s.is("asking it again", true, true)
	a.shows("")
	s.is("it had just left", false, false)
	a.answer()

	// An app that says it's in front (Android's, or an older one).
	a.says(&pb.Presence{Foreground: true, VisiblePaneIds: []string{s.id}})
	s.finishes()
	a.answer()
	s.settles()
	s.is("an app in front answered", true, false)

	a.shows("pn_other")
	s.finishes()
	s.is("another pane on screen", false, false)
	a.shows(s.id)

	// Its agent is given more to do before it has answered: nothing's left to tell.
	s.finishes()
	hook(s.d, s.id, "UserPromptSubmit", map[string]any{"prompt": "more"})
	s.d.mu.Lock()
	if n, item := *s.pushes, s.d.attention["at_"+s.id]; n != 0 || item != nil || s.d.holds[s.id] != nil {
		t.Errorf("working again: told %d times, item %v, still held %v", n, item, s.d.holds[s.id] != nil)
	}
	s.d.mu.Unlock()
}

// What the agent does while the phone's asked doesn't lose its finish: a
// background task waking it for a turn, or its session ending.
func TestHeldFinishOutlivesWhatFollows(t *testing.T) {
	s := newSeenPane(t)
	a := phoneOn(t, s.d, "dv_a")
	notice := map[string]any{"prompt": "<task-notification>\n<task-id>m1</task-id>\n<summary>Monitor event</summary>\n</task-notification>"}
	told := func(what string, unseen bool) {
		t.Helper()
		s.d.mu.Lock()
		defer s.d.mu.Unlock()
		s.d.holdTimedOut(s.d.holds[s.id], s.id)
		ag, item := s.d.panes[s.id].snapshotInfo().GetAgent(), s.d.attention["at_"+s.id]
		if item.GetSummary() != "done" || *s.pushes != 1 || unseen && ag.Seen {
			t.Fatalf("%s: agent %v, item %v, told %d times", what, ag, item, *s.pushes)
		}
		*s.pushes = 0
	}
	again := func() {
		a.shows(s.id)
		s.finishes()
		s.is("asking the phone", true, true)
	}
	again()
	hook(s.d, s.id, "UserPromptSubmit", notice)
	hook(s.d, s.id, "Stop", map[string]any{"last_assistant_message": "still fine"})
	s.is("after a background turn", true, true)
	told("after a background turn", true)

	again()
	hook(s.d, s.id, "UserPromptSubmit", notice)
	told("in a background turn", false)
	hook(s.d, s.id, "Stop", map[string]any{"last_assistant_message": "still fine"})
	s.d.mu.Lock()
	if s.d.panes[s.id].snapshotInfo().Agent.Seen {
		t.Error("the background turn's end took it as seen")
	}
	s.d.mu.Unlock()

	again()
	hook(s.d, s.id, "SessionEnd", nil)
	told("after its session ended", false)
}

// A phone that reconnects as an agent finishes is asked on its new connection.
func TestFinishAsAPhoneReconnects(t *testing.T) {
	s := newSeenPane(t)
	a := phoneOn(t, s.d, "dv_a")
	a.shows(s.id)
	s.finishes()
	a.drop()
	s.is("its connection dropped", true, true)
	b := phoneOn(t, s.d, "dv_a")
	b.shows(s.id)
	s.is("back", true, true)
	b.answer()
	s.settles()
	s.is("back, and answered", true, false)

	s.finishes()
	b.drop()
	phoneOn(t, s.d, "dv_a").shows("")
	s.is("back with nothing on screen", false, false)

	c := phoneOn(t, s.d, "dv_a")
	c.shows(s.id)
	s.finishes()
	c.drop()
	s.timesOut()
	s.is("never back", false, false)
}

// Any one of those showing the pane is enough.
func TestFinishOnSeveralScreens(t *testing.T) {
	s := newSeenPane(t)
	a, b := phoneOn(t, s.d, "dv_a"), phoneOn(t, s.d, "dv_b")
	a.shows(s.id)
	b.shows(s.id)
	s.finishes()
	a.shows("")
	s.is("one of two left", true, true)
	b.answer()
	s.settles()
	s.is("the other answered", true, false)

	// The Mac, which says when it looks away, needs no asking.
	mac := func(on bool) {
		t.Helper()
		call(t, s.app, &pb.ClientMessage{Msg: &pb.ClientMessage_Presence{Presence: &pb.Presence{Foreground: on, VisiblePaneIds: []string{s.id}}}})
	}
	mac(true)
	s.finishes()
	s.is("on the Mac too", true, false)
	mac(false)
	s.finishes()
	s.is("only on the phone", true, true)
	mac(true)
	s.is("then on the Mac", true, false)
	mac(false)

	s.finishes()
	call(t, s.app, &pb.ClientMessage{Msg: &pb.ClientMessage_Focus{Focus: &pb.Focus{PaneId: s.id}}})
	s.is("focused on the Mac", true, false)
}

// So with an agent that stops at its usage limit.
func TestUsageLimitOnAPhoneThatMayBeGone(t *testing.T) {
	s := newSeenPane(t)
	t.Setenv("HMK_CONFIG_DIR", t.TempDir())
	a := phoneOn(t, s.d, "dv_a")
	a.shows(s.id)
	stop := func() {
		hook(s.d, s.id, "UserPromptSubmit", map[string]any{"prompt": "go"})
		limitStop(t, s.d, s.id, "You've hit your weekly limit · resets in 3 days")
	}
	stop()
	s.is("asking the phone", true, true)
	a.answer()
	s.settles()
	s.is("it answered", true, false)
	stop()
	s.timesOut()
	s.is("it's gone", false, false)
}

// A finish still being asked about as the daemon stops is in Needs You when
// it's back.
func TestHeldFinishSurvivesARestart(t *testing.T) {
	s := newSeenPane(t)
	a := phoneOn(t, s.d, "dv_a")
	a.shows(s.id)
	s.finishes()
	s.is("held", true, true)
	a.drop()
	s.d = restartComputer(t, s.tc).d
	s.d.mu.Lock()
	defer s.d.mu.Unlock()
	if a, item := s.d.panes[s.id].snapshotInfo().GetAgent(), s.d.attention["at_"+s.id]; a.GetSeen() || item.GetSummary() != "done" {
		t.Fatalf("after a restart: agent %v, item %v", a, item)
	}
}

// So with what a program reports it finished (OSC 7501).
func TestReportedFinishOnAPhoneThatMayBeGone(t *testing.T) {
	gap := statusGap
	statusGap = 0
	defer func() { statusGap = gap }()
	s := newSeenPane(t)
	a := phoneOn(t, s.d, "dv_a")
	a.shows(s.id)
	report := func(st vt.StatusState, msg string) {
		s.d.mu.Lock()
		defer s.d.mu.Unlock()
		s.d.applyStatus(s.d.panes[s.id], []statusEvent{{report: vt.StatusReport{State: st, App: "brew", Message: msg, Progress: -1}}})
	}
	report(vt.StatusWorking, "")
	report(vt.StatusDone, "Upgraded")
	s.is("asking the phone", true, true)
	a.answer()
	s.settles()
	s.is("it answered", true, false)
	report(vt.StatusWorking, "")
	report(vt.StatusDone, "Upgraded")
	s.timesOut()
	s.is("it's gone", false, false)

	// Finishing again within one write, so it's never shown working.
	a.shows(s.id)
	call(t, s.app, &pb.ClientMessage{Msg: &pb.ClientMessage_Focus{Focus: &pb.Focus{PaneId: s.id}}})
	s.d.mu.Lock()
	s.d.applyStatus(s.d.panes[s.id], []statusEvent{
		{report: vt.StatusReport{State: vt.StatusWorking, App: "brew", Progress: -1}},
		{report: vt.StatusReport{State: vt.StatusDone, App: "brew", Message: "Upgraded", Progress: -1}},
	})
	s.d.mu.Unlock()
	s.is("asking about another", true, true)
	s.timesOut()
	s.is("gone again", false, false)
}

// In a Group shared with you, a finish on your phone's screen is held the
// same way: what its host raised for it is shown if the phone's gone.
func TestSharedGroupsFinishOnAPhoneThatMayBeGone(t *testing.T) {
	d := startDaemon(t, shortDir(t))
	d.mu.Lock()
	l := fakeLinked(t, d)
	l.linked = false
	d.mu.Unlock()
	a := phoneOn(t, d, "dv_a")
	a.shows("pn_s")
	host := func(state pb.AgentState, since int64) {
		u := linkedState(false, state)
		u.Panes[0].Agent = &pb.Agent{Harness: "claude", State: state, StateSinceUnixMs: since, Summary: "Done"}
		u.Attention[0].CreatedUnixMs = since
		if state == pb.AgentState_AGENT_STATE_WORKING {
			u.Attention = nil
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		l.applyLocked(u, true)
	}
	is := func(what string, want bool) {
		t.Helper()
		d.mu.Lock()
		defer d.mu.Unlock()
		if seen, item := l.panes["pn_s"].Agent.Seen, l.attn["at_pn_s"]; seen != want || (item == nil) != want {
			t.Fatalf("%s: seen %v, item %v", what, seen, item)
		}
	}
	host(pb.AgentState_AGENT_STATE_WORKING, 1)
	host(pb.AgentState_AGENT_STATE_IDLE, 2)
	is("asking the phone", true)
	a.answer()
	waitFor(t, "the finish to be settled", func() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.holds["pn_s"] == nil })
	is("it answered", true)
	host(pb.AgentState_AGENT_STATE_WORKING, 3)
	host(pb.AgentState_AGENT_STATE_IDLE, 4)
	timesOut := func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.holdTimedOut(d.holds["pn_s"], "pn_s")
	}
	timesOut()
	is("it's gone", false)

	// A background task's turn there meanwhile raises nothing, and loses nothing.
	host(pb.AgentState_AGENT_STATE_WORKING, 5)
	a.shows("pn_s")
	host(pb.AgentState_AGENT_STATE_IDLE, 6)
	background := func(state pb.AgentState, since int64) {
		u := linkedState(false, state)
		u.Attention = nil
		u.Panes[0].Agent = &pb.Agent{Harness: "claude", State: state, StateSinceUnixMs: since, Summary: "Still fine"}
		d.mu.Lock()
		defer d.mu.Unlock()
		l.applyLocked(u, true)
	}
	background(pb.AgentState_AGENT_STATE_WORKING, 7)
	background(pb.AgentState_AGENT_STATE_IDLE, 8)
	is("after a background turn", true)
	timesOut()
	is("gone after a background turn", false)

	// This daemon restarts before the phone has answered.
	host(pb.AgentState_AGENT_STATE_WORKING, 9)
	a.shows("pn_s")
	host(pb.AgentState_AGENT_STATE_IDLE, 10)
	is("asking again", true)
	a.drop()
	d.mu.Lock()
	caches, _ := d.store.Records("peercache")
	d.dropHold("pn_s")
	l = newLink(d, l.tok)
	clear(d.routes)
	d.links["cert_studio"] = l
	l.restore(caches[linkKey(l.tok)], nil)
	l.online = true
	d.mu.Unlock()
	host(pb.AgentState_AGENT_STATE_IDLE, 10)
	is("after a restart", false)

	// Its owner sees it there first.
	a = phoneOn(t, d, "dv_a")
	a.shows("pn_s")
	host(pb.AgentState_AGENT_STATE_WORKING, 11)
	host(pb.AgentState_AGENT_STATE_IDLE, 12)
	d.mu.Lock()
	u := linkedState(false, pb.AgentState_AGENT_STATE_IDLE)
	u.Attention = nil
	u.ClearedAttentionIds = []string{"at_pn_s"}
	u.Panes[0].Agent = &pb.Agent{Harness: "claude", State: pb.AgentState_AGENT_STATE_IDLE, StateSinceUnixMs: 12, Summary: "Done", Seen: true}
	l.applyLocked(u, true)
	if d.holds["pn_s"] != nil {
		t.Error("still asking about what its owner has seen")
	}
	d.mu.Unlock()
	is("seen by its owner", true)
}

// A host that takes back that a finish was seen (its owner's phone was gone)
// makes it news to a guest who wasn't looking, not to one who was.
func TestHostTakesBackSeen(t *testing.T) {
	d := startDaemon(t, shortDir(t))
	d.mu.Lock()
	defer d.mu.Unlock()
	l := fakeLinked(t, d)
	l.linked = false
	c := &conn{d: d}
	d.conns[c] = struct{}{}
	defer delete(d.conns, c)
	for i, looking := range []bool{false, true} {
		since := int64(10 * (i + 1))
		host := func(state pb.AgentState, since int64, seen bool) {
			u := linkedState(false, state)
			u.Panes[0].Agent = &pb.Agent{Harness: "claude", State: state, StateSinceUnixMs: since, Seen: seen}
			u.Attention[0].CreatedUnixMs = since
			if seen || state == pb.AgentState_AGENT_STATE_WORKING {
				u.Attention, u.ClearedAttentionIds = nil, []string{"at_pn_s"}
			}
			l.applyLocked(u, true)
		}
		c.presence = &pb.Presence{Foreground: looking, VisiblePaneIds: []string{"pn_s"}}
		host(pb.AgentState_AGENT_STATE_WORKING, since, false)
		host(pb.AgentState_AGENT_STATE_IDLE, since+1, true)
		c.presence = nil
		host(pb.AgentState_AGENT_STATE_IDLE, since+1, false)
		if seen, item := l.panes["pn_s"].Agent.Seen, l.attn["at_pn_s"]; seen != looking || (item == nil) != looking {
			t.Errorf("looking %v: seen %v, item %v", looking, seen, item)
		}
	}
}

// A pane on a linked computer, on the screen of a phone connected to this
// one: the linked computer waits for this one to have asked the phone, and
// hears when the phone leaves the pane.
func TestLinkedFinishOnAPhoneThatMayBeGone(t *testing.T) {
	a, b := startComputer(t), startComputer(t)
	link(t, a, b)
	g := client.CreatedID(call(t, b.c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "Agents"}}}))
	tab := client.CreatedID(call(t, b.c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g,
		Pane: &pb.PaneSpec{Command: []string{"/bin/cat"}}}}}))
	b.d.mu.Lock()
	id := b.d.tabs[tab].FocusedPaneId
	b.d.mu.Unlock()
	waitFor(t, "the pane on the other computer", func() bool { a.d.mu.Lock(); defer a.d.mu.Unlock(); return a.d.routes[id] != nil })
	s := &seenPane{t: t, d: b.d, id: id, pushes: new(int)}
	looks := func(want looking) {
		t.Helper()
		waitFor(t, "the linked computer to hear what the phone shows", func() bool {
			b.d.mu.Lock()
			defer b.d.mu.Unlock()
			return b.d.looker(id) == want
		})
	}
	held := func() {
		t.Helper()
		waitFor(t, "this computer to ask its phone", func() bool { a.d.mu.Lock(); defer a.d.mu.Unlock(); return a.d.holds[id] != nil })
	}
	is := func(what string, want bool) {
		t.Helper()
		b.d.mu.Lock()
		defer b.d.mu.Unlock()
		if seen, item := b.d.panes[id].snapshotInfo().GetAgent().GetSeen(), b.d.attention["at_"+id]; seen != want || (item == nil) != want {
			t.Fatalf("%s: seen %v, item %v", what, seen, item)
		}
	}
	p := phoneOn(t, a.d, "dv_a")
	p.shows(id)
	looks(maybeLooking)

	s.finishes()
	held()
	is("asking the phone", true)
	b.d.mu.Lock()
	if b.d.holds[id] == nil {
		t.Error("taken as seen before the phone had answered")
	}
	b.d.mu.Unlock()
	p.answer()
	s.settles()
	is("it answered", true)

	// The phone's connection drops, and it's back before its time is up.
	s.finishes()
	held()
	p.drop()
	a.d.mu.Lock()
	a.d.presenceChanged() // (as its going does)
	for _, l := range a.d.links {
		if len(l.telling) != 0 || !l.sent.GetRelayed() {
			t.Errorf("told the linked computer %v of a phone that may be reconnecting", l.sent)
		}
	}
	a.d.mu.Unlock()
	p = phoneOn(t, a.d, "dv_a")
	p.shows(id)
	is("reconnected", true)
	p.answer()
	s.settles()
	is("reconnected, and answered", true)

	s.finishes()
	held()
	a.d.mu.Lock()
	a.d.holdTimedOut(a.d.holds[id], id)
	a.d.mu.Unlock()
	s.settles()
	is("it's gone", false)

	p.shows(id)
	looks(maybeLooking)
	p.shows("")
	looks(notLooking)
}
