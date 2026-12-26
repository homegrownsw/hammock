package tui

import (
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// hmkd hears which panes are on screen, and in front, once the terminal
// says it has the focus, and when it loses it.
func TestPresence(t *testing.T) {
	a := &App{focus: "b", paneRects: map[string]rect{"b": {}, "a": {}}, ended: make(chan struct{})}
	close(a.ended)
	if p := a.presence(); p != nil {
		t.Fatalf("a terminal that hasn't said: %v", p)
	}
	for _, front := range []bool{true, false} {
		a.input([]event{{kind: evFocus, focus: front}})
		want := &pb.Presence{VisiblePaneIds: []string{"a", "b"}, FocusedPaneId: "b", Foreground: front}
		if p := a.presence(); !proto.Equal(p, want) {
			t.Fatalf("%v, want %v", p, want)
		}
	}
	a.front, a.suspended = true, true
	if a.presence().Foreground {
		t.Error("an external editor has the terminal: nothing's in sight")
	}
}

// Coming back to the terminal is looking at the pane focused there, unless
// you've moved on or left again by the time it settles.
func TestReturnLooksAtPane(t *testing.T) {
	was := returnSettle
	returnSettle = 0
	t.Cleanup(func() { returnSettle = was })
	a := &App{focus: "a", actions: make(chan func(), 1), ended: make(chan struct{})}
	a.focusChanged(true)
	<-a.actions // it's asked for once settled
	if !a.returned("a") {
		t.Error("back at it")
	}
	if a.returned("b") {
		t.Error("another pane is focused by then")
	}
	a.focusChanged(false)
	if a.returned("a") {
		t.Error("away again")
	}
}

// A tab whose bell rang shows it, unless an agent's state has the place.
func TestTabGlyphBell(t *testing.T) {
	a := &App{panes: map[string]*pb.Pane{"p1": {Id: "p1", Kind: pb.PaneKind_PANE_KIND_TERMINAL, Bell: true}}}
	a.th = newTheme(RGB{0, 0, 0}, RGB{255, 255, 255})
	tab := &pb.Tab{Id: "t", FocusedPaneId: "p1", Layout: &pb.Layout{Node: &pb.Layout_PaneId{PaneId: "p1"}}}
	if g, _ := a.tabGlyph(tab); g.ch != "♪" {
		t.Errorf("rang: %q", g.ch)
	}
	a.panes["p1"].Agent = &pb.Agent{Reported: true, State: pb.AgentState_AGENT_STATE_IDLE}
	if g, _ := a.tabGlyph(tab); g.ch != "✓" {
		t.Errorf("and finished: %q", g.ch)
	}
}
