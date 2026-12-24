package tui

import (
	"context"
	"maps"
	"slices"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// presence is which panes are on screen and whether this terminal is in
// front, as the apps tell hmkd: what finishes, notifies or rings in a pane
// you're watching isn't news. Nil from a terminal that hasn't said whether
// it's focused (mode 1004): it may be out of sight (a detached tmux).
func (a *App) presence() *pb.Presence {
	if !a.frontKnown {
		return nil
	}
	return &pb.Presence{VisiblePaneIds: slices.Sorted(maps.Keys(a.paneRects)), FocusedPaneId: a.focus, Foreground: a.front && !a.suspended}
}

// returnSettle is how long the terminal is in front before the focused pane
// counts as looked at: the click that brought it there may be on another tab.
var returnSettle = time.Second

// focusChanged: the terminal came to the front, or left it. Coming back to
// a pane is looking at it, if it's still the focused one a moment later.
func (a *App) focusChanged(front bool) {
	a.front, a.frontKnown = front, true
	pane := a.focus
	if !front || pane == "" {
		return
	}
	time.AfterFunc(returnSettle, func() {
		a.do(func() {
			if a.returned(pane) {
				a.setFocus(pane)
			}
		})
	})
}

// returned: the terminal is still in front, with pane focused.
func (a *App) returned(pane string) bool { return a.front && !a.suspended && a.focus == pane }

// reportPresence tells hmkd the presence when it has changed.
func (a *App) reportPresence() {
	now := a.presence()
	if now == nil || a.offline || proto.Equal(now, a.presenceSent) {
		return
	}
	a.presenceSent = now
	_ = a.c.Send(context.Background(), &pb.ClientMessage{Msg: &pb.ClientMessage_Presence{Presence: now}})
}
