package tui

import (
	"testing"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// A pane's name, set by you or an agent, wins over its title and its
// agent's name; a tab of one named pane goes by it.
func TestPaneNameShown(t *testing.T) {
	p := &pb.Pane{Id: "p1", TabId: "t1", Title: "node", Agent: &pb.Agent{Harness: "claude"}}
	a := &App{anim: newSprings(), panes: map[string]*pb.Pane{"p1": p}}
	if n := a.paneName(p); n == "Metro" {
		t.Fatalf("unnamed: %q", n)
	}
	p.Name = "Metro"
	if n := a.paneName(p); n != "Metro" {
		t.Fatalf("named: %q", n)
	}
	tab := &pb.Tab{Id: "t1", FocusedPaneId: "p1", AutoName: "main", Layout: &pb.Layout{Node: &pb.Layout_PaneId{PaneId: "p1"}}}
	if n := a.tabTitle(tab); n != "Metro" {
		t.Fatalf("tab of one named pane: %q", n)
	}
	tab.Name = "Mine"
	if n := a.tabTitle(tab); n != "Mine" {
		t.Fatalf("named tab: %q", n)
	}
}
