package daemon

import (
	"errors"
	"fmt"
	"slices"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
	"google.golang.org/protobuf/proto"
)

// Floating panes: a tab's panes floating over its layout (Tab.floating,
// back to front) rather than in it. A tab always keeps a layout: the last
// pane in it can't float, and when it closes the front float docks in.
// Frames are fractions of the tab's area, so every client (the Mac, the
// TUI) draws the same arrangement at its own size.

// The smallest float, as a fraction of the tab: clients also hold it to a
// minimum in points or cells.
const minFloatSize = 0.15

// newFloatFrame is where a new floating pane opens: the tab's bottom right,
// half its width and a little under half its height, each one more a step
// up and left of the ones already there so they don't sit exactly on top of
// each other.
func newFloatFrame(t *pb.Tab) *pb.Frame {
	const w, h, step = 0.5, 0.45, 0.04
	n := 0
	for _, f := range t.Floating {
		if !f.Minimised {
			n++
		}
	}
	off := float32(n%5) * step
	return &pb.Frame{X: 1 - w - 0.03 - off, Y: 1 - h - 0.05 - off, W: w, H: h}
}

// clampFrame keeps a frame inside the tab and no smaller than minFloatSize.
func clampFrame(f *pb.Frame) *pb.Frame {
	c := &pb.Frame{W: f.GetW(), H: f.GetH(), X: f.GetX(), Y: f.GetY()}
	c.W = min(max(c.W, minFloatSize), 1)
	c.H = min(max(c.H, minFloatSize), 1)
	c.X = min(max(c.X, 0), 1-c.W)
	c.Y = min(max(c.Y, 0), 1-c.H)
	return c
}

// tabPanes lists every pane of a tab: its layout's, then its floats' (back
// to front).
func tabPanes(t *pb.Tab) []string {
	ids := layoutPanes(t.GetLayout())
	for _, f := range t.GetFloating() {
		ids = append(ids, f.PaneId)
	}
	return ids
}

// floatIndex is where pane id is in t's floats, or -1.
func floatIndex(t *pb.Tab, id string) int {
	return slices.IndexFunc(t.GetFloating(), func(f *pb.FloatingPane) bool { return f.PaneId == id })
}

// place is where a pane sits in its tab's layout, to put it back there.
type place struct {
	pane   string             // the nearest pane beside it
	dir    pb.Split_Direction // of the split they share
	before bool               // it comes before them (left, or above)
	panes  []string           // every pane of the part of the layout beside it
	weight float32            // its share of that split
	size   float32            // the size it was dragged to there (Split.sizes)
	beside float32            // the panes beside it's, when theirs was the split's only other place
}

// origin is where id sits in layout: beside its split's child before it
// (or, when it's first, the one after it). Empty when id is the whole
// layout. Taking id out spreads its share over the rest of the split
// (removeFromLayout), so docking it back there with it (dockHome) undoes it.
func origin(l *pb.Layout, id string) place {
	s := l.GetSplit()
	if s == nil {
		return place{}
	}
	w := normalise(slices.Clone(s.Weights), len(s.Children))
	for i, c := range s.Children {
		if c.GetPaneId() == id {
			if i > 0 {
				ids := layoutPanes(s.Children[i-1])
				return place{pane: ids[len(ids)-1], dir: s.Direction, panes: ids, weight: w[i], size: sizeAt(s, i), beside: pairSize(s, i-1)}
			}
			if len(s.Children) > 1 {
				ids := layoutPanes(s.Children[1])
				return place{pane: ids[0], dir: s.Direction, before: true, panes: ids, weight: w[i], size: sizeAt(s, i), beside: pairSize(s, 1)}
			}
			return place{}
		}
		if p := origin(c, id); p.pane != "" {
			return p
		}
	}
	return place{}
}

// pairSize is child i's dragged size in s when s has only two children
// (taking the other out closes s up around child i, losing it).
func pairSize(s *pb.Split, i int) float32 {
	if len(s.Children) != 2 {
		return 0
	}
	return sizeAt(s, i)
}

// remapOrigin renames the panes f's origin names (a pane replaced, a tab
// reopened with new ids), dropping those mapped to "".
func remapOrigin(f *pb.FloatingPane, to func(string) string) {
	f.OriginPaneId = to(f.OriginPaneId)
	var panes []string
	for _, id := range f.OriginPanes {
		if n := to(id); n != "" {
			panes = append(panes, n)
		}
	}
	f.OriginPanes = panes
}

// withShelved adds to panes, the part of t's layout beside a pane leaving
// it, the split panes on t's shelf that were beside that part too: back
// first, they're in it again, so the one leaving now still goes back beside
// all of it.
func withShelved(t *pb.Tab, panes []string) []string {
	for changed := true; changed; {
		changed = false
		for _, f := range t.Floating {
			if f.FromLayout && len(f.OriginPanes) > 0 && !slices.Contains(panes, f.PaneId) &&
				!slices.ContainsFunc(f.OriginPanes, func(id string) bool { return !slices.Contains(panes, id) }) {
				panes, changed = append(panes, f.PaneId), true
			}
		}
	}
	return panes
}

// setOrigin records in f where its pane was, for docking it back.
func setOrigin(f *pb.FloatingPane, p place) {
	f.OriginPaneId, f.OriginDirection, f.OriginBefore = p.pane, p.dir, p.before
	f.OriginPanes, f.OriginWeight, f.OriginSize, f.OriginBesideSize = p.panes, p.weight, p.size, p.beside
}

// dockHome puts float f back in t's layout where it came from: beside the
// part of the layout it was beside (its panes still there, as they were),
// with the share it had. Reports false, changing nothing, when that part
// isn't there as it was (its panes moved or rearranged since).
func dockHome(t *pb.Tab, f *pb.FloatingPane) bool {
	inLayout := layoutPanes(t.Layout)
	var want []string
	for _, id := range f.OriginPanes {
		if slices.Contains(inLayout, id) {
			want = append(want, id)
		}
	}
	if len(want) == 0 {
		return false
	}
	node, parent, at := findPanes(t.Layout, nil, 0, want)
	if node == nil {
		return false
	}
	dir := f.OriginDirection
	if dir == pb.Split_DIRECTION_UNSPECIFIED {
		dir = pb.Split_DIRECTION_HORIZONTAL
	}
	share := f.OriginWeight
	if !(share > 0 && share < 1) {
		share = 0.5
	}
	size := max(f.OriginSize, 0)
	if parent != nil && parent.Direction == dir {
		// Beside it in the split it's still in: it takes back the share it
		// gave the others, and they go back to what they had.
		w := normalise(slices.Clone(parent.Weights), len(parent.Children))
		for j := range w {
			w[j] *= 1 - share
		}
		i := at + 1
		if f.OriginBefore {
			i = at
		}
		n := len(parent.Children)
		parent.Children = slices.Insert(parent.Children, i, leaf(f.PaneId))
		parent.Weights = slices.Insert(w, i, share)
		parent.Sizes = insertSizes(parent.Sizes, n, i, 1, []float32{size})
	} else {
		// Its split closed up around it when it left: the two of them again.
		share = min(max(share, 0.1), 0.9)
		beside := max(f.OriginBesideSize, 0)
		children, weights, sizes := []*pb.Layout{{Node: node.Node}, leaf(f.PaneId)}, []float32{1 - share, share}, []float32{beside, size}
		if f.OriginBefore {
			children, weights, sizes = []*pb.Layout{children[1], children[0]}, []float32{share, 1 - share}, []float32{size, beside}
		}
		node.Node = &pb.Layout_Split{Split: &pb.Split{Direction: dir, Children: children, Weights: weights, Sizes: compactSizes(sizes)}}
	}
	t.Floating = slices.DeleteFunc(t.Floating, func(x *pb.FloatingPane) bool { return x == f })
	return true
}

// findPanes finds the node of l holding exactly the panes ids (in any
// order), with the split it's in and its place there (nil, 0 at the root).
func findPanes(l *pb.Layout, parent *pb.Split, at int, ids []string) (*pb.Layout, *pb.Split, int) {
	has := layoutPanes(l)
	if len(has) < len(ids) {
		return nil, nil, 0
	}
	if len(has) == len(ids) {
		for _, id := range ids {
			if !slices.Contains(has, id) {
				return nil, nil, 0
			}
		}
		return l, parent, at
	}
	s := l.GetSplit()
	for i, c := range s.GetChildren() {
		if n, p, j := findPanes(c, s, i, ids); n != nil {
			return n, p, j
		}
	}
	return nil, nil, 0
}

// createFloating starts a pane floating over targetID's tab. Callers hold d.mu.
func (d *Daemon) createFloating(targetID string, spec *pb.PaneSpec, frame *pb.Frame, minimised bool) (*pane, error) {
	target, ok := d.panes[targetID]
	if !ok {
		return nil, fmt.Errorf("no such pane %q", targetID)
	}
	t := d.tabs[target.tabID()]
	if t == nil {
		return nil, fmt.Errorf("pane %q has no tab", targetID)
	}
	if spec == nil {
		spec = &pb.PaneSpec{}
	}
	if spec.Cwd == "" {
		spec.Cwd = target.cwd()
	}
	p, err := d.startPane(t, spec)
	if err != nil {
		return nil, err
	}
	if frame == nil {
		frame = newFloatFrame(t)
	}
	t.Floating = append(t.Floating, &pb.FloatingPane{PaneId: p.id, Frame: clampFrame(frame), Minimised: minimised})
	if !minimised {
		// Minimised, it starts on the shelf, out of the way: focus stays.
		d.noteFocus(t.Id, targetID)
		d.noteFocus(t.Id, p.id)
		t.FocusedPaneId = p.id
	}
	d.persist(d.store.PutTab(t))
	d.publish(&pb.StateUpdate{Tabs: []*pb.Tab{proto.CloneOf(t)}, Panes: []*pb.Pane{p.snapshotInfo()}})
	return p, nil
}

// floatTarget is what a FloatPane acts on: the tab for TOGGLE_ALL (or when
// no pane is named), else the pane. Checks and routing use it, so they look
// at the same id floatPane does.
func floatTarget(m *pb.FloatPane) string {
	if m.Action == pb.FloatPane_ACTION_TOGGLE_ALL || m.PaneId == "" {
		return m.TabId
	}
	return m.PaneId
}

// floatPane applies a FloatPane request. Callers hold d.mu.
func (d *Daemon) floatPane(m *pb.FloatPane) error {
	if m.Action == pb.FloatPane_ACTION_TOGGLE_ALL {
		t := d.tabs[m.TabId]
		if t == nil {
			return fmt.Errorf("no such tab %q", m.TabId)
		}
		if !toggleAllFloats(t) {
			return nil
		}
		if i := floatIndex(t, t.FocusedPaneId); i >= 0 && t.Floating[i].Minimised {
			t.FocusedPaneId = d.previousFocus(t, t.FocusedPaneId)
		}
		return d.tabChanged(t)
	}
	p, ok := d.panes[m.PaneId]
	if !ok {
		return fmt.Errorf("no such pane %q", m.PaneId)
	}
	t := d.tabs[p.tabID()]
	if t == nil {
		return fmt.Errorf("pane %q has no tab", m.PaneId)
	}
	i := floatIndex(t, m.PaneId)
	if i < 0 && (m.Action == pb.FloatPane_ACTION_FLOAT || m.Action == pb.FloatPane_ACTION_MINIMISE) {
		// Out of the layout: floating, or minimised onto the shelf, to dock
		// back where it was when restored.
		minimise := m.Action == pb.FloatPane_ACTION_MINIMISE
		if len(layoutPanes(t.Layout)) < 2 {
			if minimise {
				return errors.New("a tab's only pane in its layout can't be minimised")
			}
			return errors.New("a tab's only pane in its layout can't float")
		}
		at := origin(t.Layout, m.PaneId)
		at.panes = withShelved(t, at.panes)
		t.Layout = removeFromLayout(t.Layout, m.PaneId)
		frame := m.Frame
		if frame == nil {
			frame = newFloatFrame(t)
		}
		f := &pb.FloatingPane{PaneId: m.PaneId, Frame: clampFrame(frame), Minimised: minimise, FromLayout: minimise}
		setOrigin(f, at)
		t.Floating = append(t.Floating, f)
		if !minimise {
			d.noteFocus(t.Id, m.PaneId)
			t.FocusedPaneId = m.PaneId
		} else if t.FocusedPaneId == m.PaneId {
			t.FocusedPaneId = d.previousFocus(t, m.PaneId)
		}
		return d.tabChanged(t)
	}
	if i < 0 {
		return errors.New("the pane isn't floating")
	}
	f := t.Floating[i]
	if m.Action == pb.FloatPane_ACTION_FLOAT {
		if f.FromLayout {
			// A split pane on the shelf: out as a float instead.
			f.FromLayout = false
			raiseFloat(t, f.PaneId)
			d.noteFocus(t.Id, f.PaneId)
			t.FocusedPaneId = f.PaneId
			return d.tabChanged(t)
		}
		return nil // already floating
	}
	switch m.Action {
	case pb.FloatPane_ACTION_DOCK:
		if err := d.dock(t, f, m.TargetPaneId, m.Direction, m.Before); err != nil {
			return err
		}
		d.noteFocus(t.Id, m.PaneId)
		t.FocusedPaneId = m.PaneId
	case pb.FloatPane_ACTION_FRAME:
		if m.Frame == nil {
			return errors.New("frame is required")
		}
		f.Frame = clampFrame(m.Frame)
		f.Zoomed = false
	case pb.FloatPane_ACTION_MINIMISE:
		if f.Minimised {
			return nil
		}
		f.Minimised, f.MinimisedByAll = true, false
		if t.FocusedPaneId == f.PaneId {
			t.FocusedPaneId = d.previousFocus(t, f.PaneId)
		}
	case pb.FloatPane_ACTION_RESTORE, pb.FloatPane_ACTION_RAISE:
		d.unshelve(t, f.PaneId)
		d.noteFocus(t.Id, f.PaneId)
		t.FocusedPaneId = f.PaneId
	case pb.FloatPane_ACTION_ZOOM:
		if f.FromLayout {
			return errors.New("the pane is minimised")
		}
		f.Zoomed = !f.Zoomed
		raiseFloat(t, f.PaneId)
	default:
		return fmt.Errorf("unknown action %v", m.Action)
	}
	return d.tabChanged(t)
}

// unshelve shows pane id, a float, again: a split pane minimised docks back
// where it was; a float comes to the front, off the shelf. Reports whether
// that changed anything. Callers hold d.mu.
func (d *Daemon) unshelve(t *pb.Tab, id string) bool {
	if i := floatIndex(t, id); i >= 0 && t.Floating[i].FromLayout {
		return d.dock(t, t.Floating[i], "", 0, false) == nil
	}
	return raiseFloat(t, id)
}

// dock moves float f into t's layout: beside target (dir, before), or with
// no target back where it came from, else right of the focused pane.
func (d *Daemon) dock(t *pb.Tab, f *pb.FloatingPane, target string, dir pb.Split_Direction, before bool) error {
	inLayout := func(id string) bool { return id != "" && slices.Contains(layoutPanes(t.Layout), id) }
	if target == "" && dockHome(t, f) {
		return nil
	}
	if target == "" {
		target, dir, before = f.OriginPaneId, f.OriginDirection, f.OriginBefore
		if !inLayout(target) {
			target, dir, before = t.FocusedPaneId, pb.Split_DIRECTION_HORIZONTAL, false
		}
		if !inLayout(target) {
			// Focus is on a float: its last focused pane in the layout, else the first.
			target = layoutPanes(t.Layout)[0]
			o := d.focusOrder[t.Id]
			for _, id := range slices.Backward(o) {
				if inLayout(id) {
					target = id
					break
				}
			}
		}
	}
	if !inLayout(target) {
		return fmt.Errorf("pane %q is not in its tab's layout", target)
	}
	if dir == pb.Split_DIRECTION_UNSPECIFIED {
		dir = pb.Split_DIRECTION_HORIZONTAL
	}
	if !splitLayout(t.Layout, target, f.PaneId, dir, before) {
		return fmt.Errorf("pane %q is not in its tab's layout", target)
	}
	t.Floating = slices.DeleteFunc(t.Floating, func(x *pb.FloatingPane) bool { return x == f })
	return nil
}

// raiseFloat brings a float to the front, off the shelf. Reports whether
// that changed anything.
func raiseFloat(t *pb.Tab, id string) bool {
	i := floatIndex(t, id)
	if i < 0 {
		return false
	}
	f := t.Floating[i]
	changed := f.Minimised || i != len(t.Floating)-1
	f.Minimised, f.MinimisedByAll = false, false
	t.Floating = append(slices.Delete(t.Floating, i, i+1), f)
	return changed
}

// toggleAllFloats minimises every float showing, or when none is, restores
// those it minimised. Reports whether anything changed.
func toggleAllFloats(t *pb.Tab) bool {
	changed := false
	for _, f := range t.Floating {
		if !f.Minimised {
			f.Minimised, f.MinimisedByAll = true, true
			changed = true
		}
	}
	if changed {
		return true
	}
	for _, f := range t.Floating {
		if f.MinimisedByAll {
			f.Minimised, f.MinimisedByAll = false, false
			changed = true
		}
	}
	return changed
}

// tabChanged persists and publishes t. Callers hold d.mu.
func (d *Daemon) tabChanged(t *pb.Tab) error {
	d.persist(d.store.PutTab(t))
	d.publish(&pb.StateUpdate{Tabs: []*pb.Tab{proto.CloneOf(t)}})
	return nil
}

// removeFloat takes pane id off t's floats. Reports whether it was one.
func removeFloat(t *pb.Tab, id string) bool {
	n := len(t.Floating)
	t.Floating = slices.DeleteFunc(t.Floating, func(f *pb.FloatingPane) bool { return f.PaneId == id })
	return len(t.Floating) != n
}

// promoteFloat docks t's front float as its whole layout, when the layout's
// last pane has gone. Reports whether there was one.
func promoteFloat(t *pb.Tab) bool {
	if t.Layout != nil || len(t.Floating) == 0 {
		return false
	}
	// A split pane minimised (the last), else the front one showing, else
	// the front one on the shelf.
	i := -1
	for j := range t.Floating {
		if !t.Floating[j].Minimised {
			i = j
		}
	}
	for j := range t.Floating {
		if t.Floating[j].FromLayout {
			i = j
		}
	}
	if i < 0 {
		i = len(t.Floating) - 1
	}
	t.Layout = leaf(t.Floating[i].PaneId)
	t.Floating = slices.Delete(t.Floating, i, i+1)
	return true
}

// pruneFloats drops floats whose panes are gone or also in the layout (a
// tab stored by a daemon that crashed mid-change), and gives a tab with
// none in its layout one of them. Reports whether t changed.
func (d *Daemon) pruneFloats(t *pb.Tab) bool {
	n := len(t.Floating)
	inLayout := layoutPanes(t.Layout)
	seen := map[string]bool{}
	t.Floating = slices.DeleteFunc(t.Floating, func(f *pb.FloatingPane) bool {
		gone := d.panes[f.PaneId] == nil || slices.Contains(inLayout, f.PaneId) || seen[f.PaneId]
		seen[f.PaneId] = true
		return gone
	})
	changed := len(t.Floating) != n
	return promoteFloat(t) || changed
}
