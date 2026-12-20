package daemon

import (
	"crypto/rand"
	"encoding/base32"
	"math"
	"slices"
	"strings"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

var idEncoding = base32.NewEncoding("abcdefghijkmnpqrstuvwxyz23456789").WithPadding(base32.NoPadding)

// newID returns a short random id with a type prefix, e.g. "pn_k3x9q2ma".
func newID(prefix string) string {
	var b [5]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + strings.ToLower(idEncoding.EncodeToString(b[:]))
}

// validID: an ID as newID makes them, with this prefix (one a client chose).
func validID(id, prefix string) bool {
	rest, ok := strings.CutPrefix(id, prefix+"_")
	if !ok || len(rest) != 8 {
		return false
	}
	_, err := idEncoding.DecodeString(rest)
	return err == nil
}

func leaf(paneID string) *pb.Layout { return &pb.Layout{Node: &pb.Layout_PaneId{PaneId: paneID}} }

// splitLayout inserts newPane next to target. If target's parent is already a
// split in the same direction the new pane joins it, and the split's panes
// share it out evenly (see spread); otherwise target is replaced by a
// two-way split of equal halves. before puts newPane ahead of target (left
// of it, or above). Reports whether target was found.
func splitLayout(root *pb.Layout, target, newPane string, dir pb.Split_Direction, before bool) bool {
	return insertLayout(root, target, leaf(newPane), dir, before)
}

// insertLayout is splitLayout for a whole subtree (a merged tab's layout).
// A subtree split in the same direction has its children spliced in.
func insertLayout(root *pb.Layout, target string, node *pb.Layout, dir pb.Split_Direction, before bool) bool {
	if root == nil {
		return false
	}
	nodes := []*pb.Layout{node}
	if s := node.GetSplit(); s != nil && s.Direction == dir {
		nodes = s.Children
	}
	pair := func() *pb.Split {
		children := append([]*pb.Layout{leaf(target)}, nodes...)
		if before {
			children = append(slices.Clone(nodes), leaf(target))
		}
		return &pb.Split{Direction: dir, Children: children, Weights: equalWeights(len(children))}
	}
	if s := root.GetSplit(); s != nil {
		for i, child := range s.Children {
			if child.GetPaneId() == target {
				if s.Direction == dir {
					at := i + 1
					if before {
						at = i
					}
					add, sizes := equalWeights(len(nodes)), []float32(nil)
					if ns := node.GetSplit(); ns != nil && len(ns.Children) == len(nodes) {
						add, sizes = normalise(slices.Clone(ns.Weights), len(nodes)), ns.Sizes
					}
					spliceChildren(s, at, nodes, add, sizes)
				} else {
					s.Children[i] = &pb.Layout{Node: &pb.Layout_Split{Split: pair()}}
				}
				return true
			}
			if insertLayout(child, target, node, dir, before) {
				return true
			}
		}
		return false
	}
	if root.GetPaneId() == target {
		root.Node = &pb.Layout_Split{Split: pair()}
		return true
	}
	return false
}

// spliceChildren inserts nodes into s at index at, sharing their weights
// (add, summing to 1) as k of n+k equal shares: the children already there
// keep their proportions among themselves, scaled down to make room. So a
// row split evenly stays even (three splits of one pane are quarters, not a
// half, a quarter and two eighths), and one someone has resized keeps their
// proportions, its newcomers taking an average share each. sizes, when not
// empty, are the dragged sizes (Split.sizes) of nodes.
func spliceChildren(s *pb.Split, at int, nodes []*pb.Layout, add, sizes []float32) {
	n, k := len(s.Children), len(nodes)
	w := normalise(slices.Clone(s.Weights), n)
	keep := float32(n) / float32(n+k)
	for i := range w {
		w[i] *= keep
	}
	add = slices.Clone(add)
	for i := range add {
		add[i] *= 1 - keep
	}
	s.Weights = slices.Insert(w, at, add...)
	s.Children = slices.Insert(s.Children, at, nodes...)
	s.Sizes = insertSizes(s.Sizes, n, at, k, sizes)
}

// insertSizes is a split's dragged sizes (of n children) with k more at
// index at: sizes, when it's k long, else none. Empty when none is set.
func insertSizes(have []float32, n, at, k int, sizes []float32) []float32 {
	if len(have) != n {
		have = make([]float32, n)
	}
	if len(sizes) != k {
		sizes = make([]float32, k)
	}
	return compactSizes(slices.Insert(slices.Clone(have), at, sizes...))
}

// compactSizes is sizes, or nil when none is set.
func compactSizes(sizes []float32) []float32 {
	if slices.ContainsFunc(sizes, func(v float32) bool { return v > 0 }) {
		return sizes
	}
	return nil
}

// removeFromLayout removes paneID, collapsing single-child splits. It returns
// the new root (nil when the layout is now empty). The pane's share is spread
// over the rest of its split in their proportions (an even split stays even),
// which inserting it again with that share (dockHome) undoes exactly.
func removeFromLayout(root *pb.Layout, paneID string) *pb.Layout {
	if root == nil {
		return nil
	}
	if root.GetPaneId() == paneID {
		return nil
	}
	s := root.GetSplit()
	if s == nil {
		return root
	}
	w := normalise(slices.Clone(s.Weights), len(s.Children))
	var kept []*pb.Layout
	var weights, sizes []float32
	for i, child := range s.Children {
		if c := removeFromLayout(child, paneID); c != nil {
			kept = append(kept, c)
			weights = append(weights, w[i])
			sizes = append(sizes, sizeAt(s, i))
		}
	}
	switch len(kept) {
	case 0:
		return nil
	case 1:
		return kept[0]
	}
	s.Children = kept
	s.Weights = normalise(weights, len(kept))
	s.Sizes = compactSizes(sizes)
	return root
}

// sizeAt is child i's dragged size in s (0: none).
func sizeAt(s *pb.Split, i int) float32 {
	if len(s.Sizes) == len(s.Children) {
		return s.Sizes[i]
	}
	return 0
}

// layoutWellFormed reports whether every node in a layout is a pane or a
// split with children.
func layoutWellFormed(l *pb.Layout) bool {
	if l.GetPaneId() != "" {
		return true
	}
	s := l.GetSplit()
	if s == nil || len(s.Children) == 0 {
		return false
	}
	for _, c := range s.Children {
		if !layoutWellFormed(c) {
			return false
		}
	}
	return true
}

// layoutPanes lists pane ids in layout order.
func layoutPanes(root *pb.Layout) []string {
	if root == nil {
		return nil
	}
	if id := root.GetPaneId(); id != "" {
		return []string{id}
	}
	var out []string
	for _, c := range root.GetSplit().GetChildren() {
		out = append(out, layoutPanes(c)...)
	}
	return out
}

func equalWeights(n int) []float32 {
	w := make([]float32, n)
	for i := range w {
		w[i] = 1 / float32(n)
	}
	return w
}

// normalise scales weights for n children to sum to 1; any missing, not
// positive or not finite, they're made equal.
func normalise(w []float32, n int) []float32 {
	if len(w) != n {
		return equalWeights(n)
	}
	var sum float32
	for _, v := range w {
		if !(v > 0) || math.IsInf(float64(v), 0) {
			return equalWeights(n)
		}
		sum += v
	}
	if math.IsInf(float64(sum), 0) {
		return equalWeights(n)
	}
	for i := range w {
		w[i] /= sum
	}
	return w
}

// replaceLeaf puts newPane where oldPane is. Reports whether it was found.
func replaceLeaf(root *pb.Layout, oldPane, newPane string) bool {
	if root == nil {
		return false
	}
	if root.GetPaneId() == oldPane {
		root.Node = &pb.Layout_PaneId{PaneId: newPane}
		return true
	}
	for _, c := range root.GetSplit().GetChildren() {
		if replaceLeaf(c, oldPane, newPane) {
			return true
		}
	}
	return false
}

// maxDraggedSize bounds a dragged size (Split.sizes), in points: past any
// screen, and short of what a float can't hold.
const maxDraggedSize = 100_000
