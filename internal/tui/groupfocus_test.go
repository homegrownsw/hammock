package tui

import (
	"testing"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

func focusApp() *App {
	a, _ := paletteApp()
	a.prefs = prefs{Collapsed: map[string]bool{}} // no path: never saved
	// Empty Groups: showing one needs no daemon.
	a.groups = []*pb.Group{{Id: "a"}, {Id: "b"}, {Id: "c"}}
	a.selGroup = "a"
	return a
}

func TestGroupFocusToggles(t *testing.T) {
	a := focusApp()
	a.toggleGroupFocus()
	if a.focusedGroup() == nil || a.focusedGroup().Id != "a" {
		t.Fatalf("focused %v, want a", a.focusedGroup())
	}
	if !a.horizontal() && a.focusHidesSidebar() {
		t.Error("Focus hid the sidebar with vertical tabs")
	}
	a.prefs.Layout = "horizontal"
	if !a.focusHidesSidebar() {
		t.Error("Focus kept the sidebar with Horizontal Tabs")
	}
	a.toggleGroupFocus()
	if a.focusedGroup() != nil {
		t.Fatal("Focus stayed on")
	}
}

func TestNextGroupMovesFocus(t *testing.T) {
	a := focusApp()
	a.setGroupFocus("a")
	a.cycleGroup(1)
	if a.selGroup != "b" || a.prefs.FocusGroup != "b" {
		t.Fatalf("on %q, focused %q; want b, b", a.selGroup, a.prefs.FocusGroup)
	}
	a.cycleGroup(-2)
	if a.prefs.FocusGroup != "c" {
		t.Fatalf("focused %q, want c", a.prefs.FocusGroup)
	}
}

func TestGoingElsewhereEndsFocus(t *testing.T) {
	a := focusApp()
	a.setGroupFocus("a")
	a.selectGroup("b") // the palette, Needs You, a click
	if a.prefs.FocusGroup != "" {
		t.Fatalf("still focused on %q", a.prefs.FocusGroup)
	}
}

func TestGroupYouMakeTakesFocus(t *testing.T) {
	a := focusApp()
	a.setGroupFocus("a")
	a.carryGroupFocus("d")
	a.groups = append(a.groups, &pb.Group{Id: "d"})
	a.selectGroup("d")
	if a.prefs.FocusGroup != "d" {
		t.Fatalf("focused %q, want d", a.prefs.FocusGroup)
	}
}

func TestFocusedGroupGoingEndsFocus(t *testing.T) {
	a := focusApp()
	a.setGroupFocus("b")
	a.groups = a.groups[:1] // b closed
	a.keepGroupFocus()
	if a.prefs.FocusGroup != "" {
		t.Fatalf("still focused on %q", a.prefs.FocusGroup)
	}
}
