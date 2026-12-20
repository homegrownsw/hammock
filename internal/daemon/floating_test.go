package daemon

import (
	"context"
	"math"
	"time"

	"google.golang.org/protobuf/proto"
	"slices"
	"testing"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

func TestFloatingPanes(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	cat := &pb.PaneSpec{Command: []string{"/bin/cat"}}
	g := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "g"}}}))
	tb := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g, Pane: cat}}}))
	d.mu.Lock()
	p1 := d.tabs[tb].FocusedPaneId
	d.mu.Unlock()
	split := func(target string) string {
		return client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreatePane{CreatePane: &pb.CreatePane{SplitPaneId: target, Spec: cat}}}))
	}
	float := func(m *pb.FloatPane) error {
		_, err := callErr(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_FloatPane{FloatPane: m}})
		return err
	}
	state := func() (layout []string, floats []*pb.FloatingPane, focused string) {
		d.mu.Lock()
		defer d.mu.Unlock()
		tab := d.tabs[tb]
		return layoutPanes(tab.Layout), slices.Clone(tab.Floating), tab.FocusedPaneId
	}

	// A tab's only pane in its layout can't float.
	if err := float(&pb.FloatPane{Action: pb.FloatPane_ACTION_FLOAT, PaneId: p1}); err == nil {
		t.Fatal("floated the only pane")
	}

	// A new floating pane: over the tab, focused, bottom right.
	f1 := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreatePane{CreatePane: &pb.CreatePane{SplitPaneId: p1, Floating: true, Spec: cat}}}))
	layout, floats, focused := state()
	if !slices.Equal(layout, []string{p1}) || len(floats) != 1 || floats[0].PaneId != f1 || focused != f1 {
		t.Fatalf("layout=%v floats=%v focused=%s", layout, floats, focused)
	}
	if fr := floats[0].Frame; fr.X+fr.W > 1 || fr.Y+fr.H > 1 || fr.X < 0.4 || fr.Y < 0.4 {
		t.Fatalf("frame %v", fr)
	}

	// Lift a split pane out (its frame clamped), then dock it back where it was.
	p2 := split(p1)
	if err := float(&pb.FloatPane{Action: pb.FloatPane_ACTION_FLOAT, PaneId: p2, Frame: &pb.Frame{X: -1, Y: 0.9, W: 0.05, H: 2}}); err != nil {
		t.Fatal(err)
	}
	layout, floats, _ = state()
	if !slices.Equal(layout, []string{p1}) || len(floats) != 2 || floats[1].PaneId != p2 || floats[1].OriginPaneId != p1 {
		t.Fatalf("after float: layout=%v floats=%v", layout, floats)
	}
	if fr := floats[1].Frame; fr.X != 0 || fr.W != minFloatSize || fr.H != 1 || fr.Y != 0 {
		t.Fatalf("frame not clamped: %v", fr)
	}
	if err := float(&pb.FloatPane{Action: pb.FloatPane_ACTION_DOCK, PaneId: p2}); err != nil {
		t.Fatal(err)
	}
	if layout, floats, _ = state(); !slices.Equal(layout, []string{p1, p2}) || len(floats) != 1 {
		t.Fatalf("after dock: layout=%v floats=%v", layout, floats)
	}

	// Focusing a minimised float brings it back to the front.
	f2 := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreatePane{CreatePane: &pb.CreatePane{SplitPaneId: p1, Floating: true, Spec: cat}}}))
	if err := float(&pb.FloatPane{Action: pb.FloatPane_ACTION_MINIMISE, PaneId: f1}); err != nil {
		t.Fatal(err)
	}
	if _, floats, _ = state(); !floats[0].Minimised || floats[1].PaneId != f2 {
		t.Fatalf("after minimise: %v", floats)
	}
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Focus{Focus: &pb.Focus{PaneId: f1}}})
	if _, floats, focused = state(); floats[1].PaneId != f1 || floats[1].Minimised || focused != f1 {
		t.Fatalf("after focus: %v focused=%s", floats, focused)
	}

	// Toggle all: both minimised, focus back in the layout; again, both back.
	if err := float(&pb.FloatPane{Action: pb.FloatPane_ACTION_TOGGLE_ALL, TabId: tb}); err != nil {
		t.Fatal(err)
	}
	_, floats, focused = state()
	if !floats[0].Minimised || !floats[1].Minimised || !slices.Contains([]string{p1, p2}, focused) {
		t.Fatalf("after toggle: %v focused=%s", floats, focused)
	}
	if err := float(&pb.FloatPane{Action: pb.FloatPane_ACTION_TOGGLE_ALL, TabId: tb}); err != nil {
		t.Fatal(err)
	}
	if _, floats, _ = state(); floats[0].Minimised || floats[1].Minimised {
		t.Fatalf("after second toggle: %v", floats)
	}

	// Closing the layout's panes: the front float docks in as the layout.
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_ClosePane{ClosePane: &pb.ClosePane{PaneId: p2}}})
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_ClosePane{ClosePane: &pb.ClosePane{PaneId: p1}}})
	layout, floats, _ = state()
	if !slices.Equal(layout, []string{f1}) || len(floats) != 1 || floats[0].PaneId != f2 {
		t.Fatalf("after closing the layout: layout=%v floats=%v", layout, floats)
	}

	// Closing the tab closes its floats too.
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CloseTab{CloseTab: &pb.CloseTab{TabId: tb}}})
	d.mu.Lock()
	gone := d.panes[f2] == nil
	d.mu.Unlock()
	if !gone {
		t.Fatal("float outlived its tab")
	}
}

func TestMinimiseSplitPane(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	cat := &pb.PaneSpec{Command: []string{"/bin/cat"}}
	g := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "g"}}}))
	tb := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g, Pane: cat}}}))
	d.mu.Lock()
	p1 := d.tabs[tb].FocusedPaneId
	d.mu.Unlock()
	split := func(target string, dir pb.Split_Direction) string {
		return client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreatePane{CreatePane: &pb.CreatePane{SplitPaneId: target, Direction: dir, Spec: cat}}}))
	}
	float := func(action pb.FloatPane_Action, id string) error {
		_, err := callErr(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_FloatPane{FloatPane: &pb.FloatPane{Action: action, PaneId: id}}})
		return err
	}
	tab := func() *pb.Tab {
		d.mu.Lock()
		defer d.mu.Unlock()
		return proto.CloneOf(d.tabs[tb])
	}

	// A tab's only pane can't be minimised: floats are never all it has.
	if err := float(pb.FloatPane_ACTION_MINIMISE, p1); err == nil {
		t.Fatal("minimised the only pane")
	}

	// p1 | (p2 over p3), p2 focused, then minimised: on the shelf, focus
	// back on another split pane, and the rest close up.
	p2 := split(p1, pb.Split_DIRECTION_HORIZONTAL)
	p3 := split(p2, pb.Split_DIRECTION_VERTICAL)
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Focus{Focus: &pb.Focus{PaneId: p2}}})
	was := tab().Layout
	if err := float(pb.FloatPane_ACTION_MINIMISE, p2); err != nil {
		t.Fatal(err)
	}
	got := tab()
	if !slices.Equal(layoutPanes(got.Layout), []string{p1, p3}) || len(got.Floating) != 1 ||
		!got.Floating[0].Minimised || !got.Floating[0].FromLayout || got.FocusedPaneId == p2 {
		t.Fatalf("after minimise: %v", got)
	}

	// Restored, it's back in its split as it was, focused.
	if err := float(pb.FloatPane_ACTION_RESTORE, p2); err != nil {
		t.Fatal(err)
	}
	if got = tab(); !layoutsClose(got.Layout, was) || len(got.Floating) != 0 || got.FocusedPaneId != p2 {
		t.Fatalf("after restore: %v", got)
	}

	// Two out, and back in either order: as they were.
	for _, back := range [][]string{{p2, p1}, {p1, p2}} {
		for _, id := range []string{p2, p1} {
			if err := float(pb.FloatPane_ACTION_MINIMISE, id); err != nil {
				t.Fatal(err)
			}
		}
		for _, id := range back {
			if err := float(pb.FloatPane_ACTION_RESTORE, id); err != nil {
				t.Fatal(err)
			}
		}
		if got = tab(); !layoutsClose(got.Layout, was) || len(got.Floating) != 0 {
			t.Fatalf("restored %v: %v", back, got)
		}
	}

	// Only looked at, on a phone: it stays on the shelf, focus where it was.
	if err := float(pb.FloatPane_ACTION_MINIMISE, p3); err != nil {
		t.Fatal(err)
	}
	focused := tab().FocusedPaneId
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Focus{Focus: &pb.Focus{PaneId: p3, KeepShelved: true}}})
	if got = tab(); len(got.Floating) != 1 || !got.Floating[0].Minimised || got.FocusedPaneId != focused {
		t.Fatalf("after looking: %v", got)
	}

	// Revealed (a notification, Needs You focuses it), it's back too.
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Focus{Focus: &pb.Focus{PaneId: p3}}})
	if got = tab(); !layoutsClose(got.Layout, was) || len(got.Floating) != 0 {
		t.Fatalf("after focus: %v", got)
	}

	// Hiding the floats leaves it be; Float brings it out as a float.
	if err := float(pb.FloatPane_ACTION_MINIMISE, p3); err != nil {
		t.Fatal(err)
	}
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_FloatPane{FloatPane: &pb.FloatPane{Action: pb.FloatPane_ACTION_TOGGLE_ALL, TabId: tb}}})
	if got = tab(); len(got.Floating) != 1 || !got.Floating[0].Minimised || !got.Floating[0].FromLayout {
		t.Fatalf("after toggle all: %v", got)
	}
	if err := float(pb.FloatPane_ACTION_FLOAT, p3); err != nil {
		t.Fatal(err)
	}
	if got = tab(); len(got.Floating) != 1 || got.Floating[0].Minimised || got.Floating[0].FromLayout || got.FocusedPaneId != p3 {
		t.Fatalf("after float: %v", got)
	}
	if err := float(pb.FloatPane_ACTION_DOCK, p3); err != nil {
		t.Fatal(err)
	}

	// Closed while minimised and reopened: back in its split.
	if err := float(pb.FloatPane_ACTION_MINIMISE, p3); err != nil {
		t.Fatal(err)
	}
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_ClosePane{ClosePane: &pb.ClosePane{PaneId: p3, Remember: true}}})
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_ReopenClosed{ReopenClosed: &pb.ReopenClosed{}}})
	got = tab()
	if ids := layoutPanes(got.Layout); len(ids) != 3 || ids[0] != p1 || ids[1] != p2 || len(got.Floating) != 0 {
		t.Fatalf("after reopen: %v", got)
	}

	// The split's last pane closed with one on the shelf: that one takes its place.
	if err := float(pb.FloatPane_ACTION_MINIMISE, p2); err != nil {
		t.Fatal(err)
	}
	for _, id := range layoutPanes(tab().Layout) {
		call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_ClosePane{ClosePane: &pb.ClosePane{PaneId: id}}})
	}
	if got = tab(); !slices.Equal(layoutPanes(got.Layout), []string{p2}) || len(got.Floating) != 0 {
		t.Fatalf("after closing the rest: %v", got)
	}
}

func TestFloatOrigin(t *testing.T) {
	split := func(dir pb.Split_Direction, w []float32, children ...*pb.Layout) *pb.Layout {
		return &pb.Layout{Node: &pb.Layout_Split{Split: &pb.Split{Direction: dir, Children: children, Weights: w}}}
	}
	h, v := pb.Split_DIRECTION_HORIZONTAL, pb.Split_DIRECTION_VERTICAL
	// a | (b over c): c sits after b, vertically; a before (b over c).
	l := split(h, []float32{0.3, 0.7}, leaf("a"), split(v, []float32{0.4, 0.6}, leaf("b"), leaf("c")))
	if o := origin(l, "c"); o.pane != "b" || o.dir != v || o.before || !slices.Equal(o.panes, []string{"b"}) {
		t.Fatalf("c: %+v", o)
	}
	if o := origin(l, "a"); o.pane != "b" || o.dir != h || !o.before || !slices.Equal(o.panes, []string{"b", "c"}) || o.weight != 0.3 {
		t.Fatalf("a: %+v", o)
	}
	// Any pane taken out and docked back home: the layout is as it was,
	// sizes and all.
	layouts := []*pb.Layout{
		l,
		split(h, []float32{0.2, 0.5, 0.3}, leaf("a"), leaf("b"), leaf("c")),
		split(v, []float32{0.75, 0.25}, split(h, []float32{0.6, 0.4}, leaf("a"), leaf("b")), leaf("c")),
		split(h, []float32{0.1, 0.8, 0.1}, leaf("a"), split(v, []float32{0.5, 0.5}, leaf("b"), split(h, []float32{0.3, 0.7}, leaf("c"), leaf("d"))), leaf("e")),
		dragged(split(h, []float32{0.4, 0.3, 0.3}, leaf("a"), leaf("b"), leaf("c")), 0, 380, 0),
		dragged(split(h, []float32{0.5, 0.5}, leaf("a"), leaf("b")), 260, 0),
	}
	for _, l := range layouts {
		for _, id := range layoutPanes(l) {
			f := &pb.FloatingPane{PaneId: id}
			setOrigin(f, origin(l, id))
			tab := &pb.Tab{Layout: removeFromLayout(cloneLayout(l), id), Floating: []*pb.FloatingPane{f}}
			if !dockHome(tab, f) || len(tab.Floating) != 0 || !layoutsClose(tab.Layout, l) {
				t.Fatalf("%s out of %v and back: %v", id, l, tab.Layout)
			}
		}
	}
	// The panes it was beside (b over c) since parted: no home to go back to.
	f := &pb.FloatingPane{PaneId: "a"}
	setOrigin(f, origin(l, "a"))
	tab := &pb.Tab{Layout: split(v, nil, split(h, nil, leaf("b"), leaf("d")), leaf("c"))}
	if dockHome(tab, f) {
		t.Fatalf("docked into a layout changed since: %v", tab.Layout)
	}
}

// dragged sets a split's dragged sizes (Split.sizes).
func dragged(l *pb.Layout, sizes ...float32) *pb.Layout {
	l.GetSplit().Sizes = sizes
	return l
}

// layoutsClose reports whether two layouts have the same shape and panes,
// weights within rounding and dragged sizes.
func layoutsClose(a, b *pb.Layout) bool {
	if a.GetPaneId() != "" || b.GetPaneId() != "" {
		return a.GetPaneId() == b.GetPaneId()
	}
	x, y := a.GetSplit(), b.GetSplit()
	if x.GetDirection() != y.GetDirection() || len(x.GetChildren()) != len(y.GetChildren()) {
		return false
	}
	wx, wy := normalise(x.Weights, len(x.Children)), normalise(y.Weights, len(y.Children))
	for i := range x.Children {
		if math.Abs(float64(wx[i]-wy[i])) > 1e-4 || sizeAt(x, i) != sizeAt(y, i) || !layoutsClose(x.Children[i], y.Children[i]) {
			return false
		}
	}
	return true
}

func callErr(t *testing.T, c *client.Client, m *pb.ClientMessage) (*pb.ServerMessage, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c.Call(ctx, m)
}

func cloneLayout(l *pb.Layout) *pb.Layout { return proto.CloneOf(l) }
