package tui

import (
	"slices"
	"time"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// Mark as Unread (or Read) and Remind Me, for an agent that has finished,
// failed or waits for you: MarkAgent (the daemon's unread.go).

// hasAttention: the pane has an item in Needs You.
func (a *App) hasAttention(pane string) bool {
	for _, at := range a.attention {
		if at.PaneId == pane {
			return true
		}
	}
	return false
}

// unreadItems are the menu's items for a pane's agent, their ids the
// palette's: none while it's at work, or in a Group you only watch.
func (a *App) unreadItems(pane string) []menuItem {
	p := a.panes[pane]
	ag := p.GetAgent()
	if ag == nil {
		return nil
	}
	g := a.group(a.groupOfPane(pane))
	if g == nil || !canDrive(g) || g.Offline {
		return nil
	}
	unread := a.hasAttention(pane)
	switch ag.State {
	case pb.AgentState_AGENT_STATE_IDLE:
		unread = unread || !ag.Seen
	case pb.AgentState_AGENT_STATE_ERRORED:
	case pb.AgentState_AGENT_STATE_NEEDS_INPUT:
		if p.Exited {
			return nil
		}
	default:
		return nil
	}
	var items []menuItem
	switch {
	case !unread:
		items = append(items, menuItem{id: "mark-unread", label: "Mark as Unread", run: func() { a.markUnread(pane) }})
	case ag.State != pb.AgentState_AGENT_STATE_NEEDS_INPUT: // (that goes once it's answered)
		items = append(items, menuItem{id: "mark-read", label: "Mark as Read", run: func() { a.markAgent(pane, true, time.Time{}, nil) }})
	}
	if a.sharedWithMe(g) {
		return items // its host's reminders are theirs
	}
	now := time.Now()
	for _, t := range client.RemindTimes(now) {
		items = append(items, menuItem{id: "remind-" + t.ID, label: "Remind Me " + remindWords[t.ID], run: func() { a.remindMe(pane, t.At) }})
	}
	if r := ag.Reminder; r != nil {
		items = append(items, menuItem{id: "cancel-reminder", label: "Cancel Reminder (" + client.WhenWords(time.UnixMilli(r.AtUnixMs), now) + ")",
			run: func() { a.markAgent(pane, true, time.Time{}, nil) }})
	}
	return items
}

// remindWords are client.RemindTimes after "Remind Me" (no submenus here).
var remindWords = map[string]string{"hour": "in 1 Hour", "evening": "This Evening", "tomorrow": "Tomorrow Morning"}

// markableIn is the pane of a tab whose agent its menu marks: its focused
// one's, else the first there is.
func (a *App) markableIn(t *pb.Tab) string {
	if len(a.unreadItems(t.FocusedPaneId)) > 0 {
		return t.FocusedPaneId
	}
	for _, id := range tabIDs(t) {
		if len(a.unreadItems(id)) > 0 {
			return id
		}
	}
	return ""
}

func (a *App) markAgent(pane string, seen bool, at time.Time, then func()) {
	m := &pb.MarkAgent{PaneId: pane, Seen: seen}
	if !at.IsZero() {
		m.RemindAtUnixMs = at.UnixMilli()
	}
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_MarkAgent{MarkAgent: m}}, func(*pb.ServerMessage) {
		if then != nil {
			then()
		}
	})
}

// markUnread puts the pane's agent back in Finished (or Needs You). The
// pane you're in stays so until you leave it and come back.
func (a *App) markUnread(pane string) {
	if pane == a.focus {
		a.unread = unreadPane{pane, a.panes[pane].GetAgent().GetStateSinceUnixMs()}
	}
	a.markAgent(pane, false, time.Time{}, nil)
}

func (a *App) remindMe(pane string, at time.Time) {
	a.markAgent(pane, true, at, func() { a.flash("Reminding you " + client.WhenWords(at, time.Now())) })
}

// An unreadPane is the pane you're in, marked as unread, and when its
// agent's state then began.
type unreadPane struct {
	id    string
	since int64
}

// keptUnread: id is the pane you marked as unread and haven't left, its
// agent still where it was.
func (a *App) keptUnread(id string) bool {
	if a.unread.id == "" || a.unread.id != id {
		return false
	}
	// (Its item stays through a background task's turn, a new state.)
	return a.unread.since == a.panes[id].GetAgent().GetStateSinceUnixMs() ||
		slices.ContainsFunc(a.attention, func(at *pb.AttentionItem) bool { return at.PaneId == id && at.PutBack })
}
