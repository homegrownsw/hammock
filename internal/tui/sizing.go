package tui

import (
	"math"
	"slices"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// intent is what a pane, or a part of a layout, wants along a split, in
// cells: the Mac's PaneSizeIntent and SplitSizing (HammockKit), which say
// why; keep the two alike.
type intent struct {
	min, want float64
	grows     bool
	yields    int      // when it gives room up, short of it: lower first
	max       *float64 // the most it can use
}

// draggedYields: a child dragged to a size gives room up last.
const draggedYields = math.MaxInt

// pointsPerCol and pointsPerRow turn a dragged size (Split.sizes, the
// Mac's points) into cells, at the Mac's default text size.
const pointsPerCol, pointsPerRow = 8.0, 16.0

func newIntent(lo, want float64, grows bool, yields int) intent {
	return intent{min: lo, want: max(want, lo), grows: grows, yields: yields}
}

// dragged is in dragged to size cells: it keeps that until everything
// beside it is down to its least.
func (in intent) dragged(size float64) intent {
	to := max(size, in.min)
	if in.max != nil {
		to = min(to, *in.max)
	}
	return intent{min: in.min, want: to, yields: draggedYields, max: in.max}
}

// paneIntent is what a pane wants in the TUI, across (horizontal) or down.
// A simulator or browser shows only its name here, so wants little.
func (a *App) paneIntent(id string, horizontal bool) intent {
	p := a.panes[id]
	kind := pb.PaneKind_PANE_KIND_TERMINAL
	if p != nil {
		kind = p.Kind
	}
	if !horizontal {
		switch kind {
		case pb.PaneKind_PANE_KIND_SIMULATOR:
			return newIntent(4, 8, false, 5)
		case pb.PaneKind_PANE_KIND_FILES:
			return newIntent(4, 10, true, 4)
		case pb.PaneKind_PANE_KIND_DIFF, pb.PaneKind_PANE_KIND_BROWSER:
			return newIntent(8, 24, true, 3)
		case pb.PaneKind_PANE_KIND_EDITOR:
			return newIntent(6, 16, true, 2)
		}
		return newIntent(8, 8, true, 1)
	}
	switch kind {
	case pb.PaneKind_PANE_KIND_SIMULATOR:
		w := 40.0
		return intent{min: 20, want: w, yields: 5, max: &w}
	case pb.PaneKind_PANE_KIND_FILES:
		return newIntent(20, 32, false, 4)
	case pb.PaneKind_PANE_KIND_DIFF:
		return newIntent(100, 160, true, 3)
	case pb.PaneKind_PANE_KIND_BROWSER:
		return newIntent(40, 80, true, 3)
	case pb.PaneKind_PANE_KIND_EDITOR:
		return newIntent(50, 80, true, 2)
	}
	// A terminal wants nothing of its own: it takes what the others leave.
	return newIntent(40, 40, true, 1)
}

// layoutIntent is what l wants along a split running across (horizontal) or down.
func (a *App) layoutIntent(l *pb.Layout, horizontal bool) intent {
	if id := l.GetPaneId(); id != "" {
		return a.paneIntent(id, horizontal)
	}
	s := l.GetSplit()
	n := len(s.GetChildren())
	if n == 0 {
		return newIntent(0, 0, true, 0)
	}
	kids := make([]intent, n)
	along := (s.Direction != pb.Split_DIRECTION_VERTICAL) == horizontal
	sizes := cellSizes(s, horizontal)
	for i, c := range s.Children {
		kids[i] = a.layoutIntent(c, horizontal)
		if along && sizes[i] > 0 {
			kids[i] = kids[i].dragged(sizes[i])
		}
	}
	out := intent{grows: slices.ContainsFunc(kids, func(k intent) bool { return k.grows }), yields: draggedYields}
	gaps := 0.0
	if along {
		gaps = float64(n - 1)
	}
	for _, k := range kids {
		out.yields = min(out.yields, k.yields)
		if along {
			out.min += k.min
			out.want += k.want
		} else {
			out.min, out.want = max(out.min, k.min), max(out.want, k.want)
		}
	}
	out.min += gaps
	out.want += gaps
	return out
}

// cellSizes is s's dragged sizes in cells along it (0: none), one a child.
func cellSizes(s *pb.Split, horizontal bool) []float64 {
	out := make([]float64, len(s.Children))
	if len(s.Sizes) != len(s.Children) {
		return out
	}
	per := pointsPerCol
	if !horizontal {
		per = pointsPerRow
	}
	for i, v := range s.Sizes {
		out[i] = float64(v) / per
	}
	return out
}

// splitLengths shares total out among children wanting intents: the
// Mac's SplitSizing.lengths, which says how.
func splitLengths(kids []intent, weights, sizes []float64, total float64) []float64 {
	n := len(kids)
	total = max(total, 0)
	w := equalOr(weights, n)
	kids = slices.Clone(kids)
	for i := range kids {
		if len(sizes) == n && sizes[i] > 0 {
			kids[i] = kids[i].dragged(sizes[i])
		}
	}
	var growers []int
	for i, k := range kids {
		if k.grows {
			growers = append(growers, i)
		}
	}
	byHand := draggedApart(growers, w)
	length := make([]float64, n)
	sum := 0.0
	for i, k := range kids {
		length[i] = k.want
		if k.grows && byHand {
			length[i] = k.min
		}
		sum += length[i]
	}
	if sum <= total {
		spare := total - sum
		if len(growers) > 0 {
			room := spare
			for _, g := range growers {
				room += length[g]
			}
			fill(length, growers, w, room)
			return length
		}
		var to []int
		for i, k := range kids {
			if k.yields != draggedYields {
				to = append(to, i)
			}
		}
		if len(to) == 0 {
			for i := range kids {
				to = append(to, i)
			}
		}
		tw := 0.0
		for _, i := range to {
			tw += w[i]
		}
		for _, i := range to {
			length[i] += spare * w[i] / tw
		}
		return length
	}
	excess := sum - total
	ranks := []int{}
	for _, k := range kids {
		if !slices.Contains(ranks, k.yields) {
			ranks = append(ranks, k.yields)
		}
	}
	slices.Sort(ranks)
	for _, r := range ranks {
		if excess <= 0 {
			break
		}
		give := 0.0
		for i, k := range kids {
			if k.yields == r {
				give += max(length[i]-k.min, 0)
			}
		}
		if give <= 0 {
			continue
		}
		take := min(excess, give)
		for i, k := range kids {
			if k.yields == r {
				length[i] -= max(length[i]-k.min, 0) * take / give
			}
		}
		excess -= take
	}
	if excess > 0.01 {
		all := 0.0
		for _, v := range length {
			all += v
		}
		for i := range length {
			length[i] *= total / all
		}
	}
	return length
}

func equalOr(w []float64, n int) []float64 {
	sum := 0.0
	ok := len(w) == n
	for _, v := range w {
		ok = ok && v > 0
		sum += v
	}
	out := make([]float64, n)
	for i := range out {
		if ok && sum > 0 {
			out[i] = w[i] / sum
		} else {
			out[i] = 1 / float64(n)
		}
	}
	return out
}

func draggedApart(growers []int, w []float64) bool {
	if len(growers) < 2 {
		return false
	}
	lo, hi := math.Inf(1), 0.0
	for _, g := range growers {
		lo, hi = min(lo, w[g]), max(hi, w[g])
	}
	return lo > 0 && hi/lo > 1.01
}

// fill shares room among children of by weight, none below what it has.
func fill(length []float64, of []int, w []float64, room float64) {
	floor := slices.Clone(length)
	open := slices.Clone(of)
	for len(open) > 0 {
		tw := 0.0
		for _, i := range open {
			tw += w[i]
		}
		per := room / tw
		var pinned []int
		for _, i := range open {
			if w[i]*per < floor[i] {
				pinned = append(pinned, i)
			}
		}
		if len(pinned) == 0 {
			for _, i := range open {
				length[i] = w[i] * per
			}
			return
		}
		for _, i := range pinned {
			length[i] = floor[i]
			room -= floor[i]
		}
		open = slices.DeleteFunc(open, func(i int) bool { return slices.Contains(pinned, i) })
	}
}

// cellsOf rounds lengths to whole cells that add up to total.
func cellsOf(lengths []float64, total int) []int {
	out := make([]int, len(lengths))
	at, pos := 0.0, 0
	for i, l := range lengths {
		at += l
		end := int(math.Round(at))
		if i == len(lengths)-1 {
			end = total
		}
		out[i] = max(end-pos, 1)
		pos = end
	}
	return out
}
