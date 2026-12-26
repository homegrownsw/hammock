package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

func labels(items []menuItem) string {
	var out []string
	for _, it := range items {
		if it.label != "Remind Me This Evening" { // (only until then)
			out = append(out, it.label)
		}
	}
	return strings.Join(out, "|")
}

// What a pane's menu offers: by its agent's state, and whether it's in
// Finished or Needs You now; nothing while it works, or in a Group you
// only watch, and no reminders in one shared with you.
func TestUnreadItems(t *testing.T) {
	const remind = "|Remind Me in 1 Hour|Remind Me Tomorrow Morning"
	for _, c := range []struct {
		name  string
		state pb.AgentState
		card  bool
		seen  bool
		want  string
	}{
		{"finished", finished, true, false, "Mark as Read" + remind},
		{"seen", finished, false, true, "Mark as Unread" + remind},
		{"failed", failed, true, false, "Mark as Read" + remind},
		{"failed, dismissed", failed, false, false, "Mark as Unread" + remind},
		{"waiting", waiting, true, false, strings.TrimPrefix(remind, "|")},
		{"working", pb.AgentState_AGENT_STATE_WORKING, false, false, ""},
	} {
		a := needsApp(map[string]pb.AgentState{"p1": c.state}, "p1")
		if !c.card {
			a.attention = nil
		}
		a.panes["p1"].Agent = &pb.Agent{State: c.state, Seen: c.seen}
		if got := labels(a.unreadItems("p1")); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	a := needsApp(map[string]pb.AgentState{"p1": finished}, "p1")
	a.panes["p1"].Agent = &pb.Agent{State: finished, Reminder: &pb.AgentReminder{AtUnixMs: time.Now().Add(30 * 24 * time.Hour).UnixMilli()}}
	if items := a.unreadItems("p1"); !slices.ContainsFunc(items, func(it menuItem) bool { return strings.HasPrefix(it.label, "Cancel Reminder (") }) {
		t.Errorf("no way to cancel: %s", labels(items))
	}
	a.groups[0].HostUserId, a.groups[0].MyRole = "someone", pb.Role_ROLE_DRIVER
	a.panes["p1"].Agent.Reminder = nil
	if got := labels(a.unreadItems("p1")); got != "Mark as Read" {
		t.Errorf("shared with you: %s", got)
	}
	a.groups[0].MyRole = pb.Role_ROLE_VIEWER
	if got := a.unreadItems("p1"); len(got) != 0 {
		t.Errorf("only watching: %s", labels(got))
	}
}

// The pane you're in, marked as unread, stays so until its agent moves on
// (or you leave it: setFocus on another).
func TestKeptUnread(t *testing.T) {
	a := needsApp(map[string]pb.AgentState{"p1": finished}, "p1")
	a.panes["p1"].Agent = &pb.Agent{State: finished, StateSinceUnixMs: 5}
	a.unread = unreadPane{"p1", 5}
	if !a.keptUnread("p1") || a.keptUnread("p2") {
		t.Error("the pane you're in isn't kept unread, or another is")
	}
	a.panes["p1"].Agent.StateSinceUnixMs = 9
	if a.keptUnread("p1") {
		t.Error("kept after its agent finished again")
	}
}
