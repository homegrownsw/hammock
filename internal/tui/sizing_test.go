package tui

import (
	"math"
	"slices"
	"testing"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

func roundAll(v []float64) []float64 {
	out := make([]float64, len(v))
	for i, x := range v {
		out[i] = math.Round(x*10) / 10
	}
	return out
}

// The same cases as the Mac's SplitSizingTests, in cells.
func TestSplitLengths(t *testing.T) {
	agent := newIntent(30, 65, true, 0)
	terminal := newIntent(58, 72, true, 1)
	diff := newIntent(72, 130, true, 3)
	files := newIntent(15, 23, false, 4)
	simW := 40.0
	sim := intent{min: 16, want: 40, yields: 5, max: &simW}
	cases := []struct {
		name           string
		kids           []intent
		weights, sizes []float64
		total          float64
		want           []float64
	}{
		{"simulator its width, terminal the rest", []intent{terminal, sim}, nil, nil, 125, []float64{85, 40}},
		{"growers share evenly", []intent{terminal, terminal, sim}, nil, nil, 200, []float64{80, 80, 40}},
		{"each gets its want", []intent{agent, diff}, nil, nil, 240, []float64{110, 130}},
		{"the agent gives way first", []intent{agent, diff}, nil, nil, 165, []float64{35, 130}},
		{"then the diff", []intent{agent, diff}, nil, nil, 150, []float64{30, 120}},
		{"a terminal stops at its least", []intent{terminal, diff}, nil, nil, 188, []float64{58, 130}},
		{"weights dragged apart are shares", []intent{terminal, terminal}, []float64{0.25, 0.75}, nil, 320, []float64{80, 240}},
		{"a dragged size kept", []intent{terminal, files}, nil, []float64{0, 50}, 150, []float64{100, 50}},
		{"until the others are at their least", []intent{terminal, files}, nil, []float64{0, 50}, 100, []float64{58, 42}},
		{"never past what it can use", []intent{terminal, sim}, nil, []float64{0, 90}, 150, []float64{110, 40}},
	}
	for _, c := range cases {
		if got := roundAll(splitLengths(c.kids, c.weights, c.sizes, c.total)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestLayoutGivesASimulatorItsWidth(t *testing.T) {
	a := &App{panes: map[string]*pb.Pane{
		"t": {Id: "t", Kind: pb.PaneKind_PANE_KIND_TERMINAL},
		"s": {Id: "s", Kind: pb.PaneKind_PANE_KIND_SIMULATOR},
	}}
	l := &pb.Layout{Node: &pb.Layout_Split{Split: &pb.Split{Direction: pb.Split_DIRECTION_HORIZONTAL,
		Children: []*pb.Layout{{Node: &pb.Layout_PaneId{PaneId: "t"}}, {Node: &pb.Layout_PaneId{PaneId: "s"}}},
		Weights:  []float32{0.5, 0.5}}}}
	out := map[string]rect{}
	a.layoutPanes(l, rect{0, 0, 161, 40}, out, nil)
	if out["t"].w != 120 || out["s"].w != 40 {
		t.Fatalf("got %+v", out)
	}
	// Dragging the divider sets the simulator's size, not the shares.
	a.dragDivider(a.dividers[0], 130)
	if s := l.GetSplit(); s.Sizes[1] != 30*pointsPerCol || s.Weights[0] != 0.5 {
		t.Fatalf("after drag: %v %v", s.Sizes, s.Weights)
	}
}

func TestTerminalsLeaveAFilesPaneItsWidth(t *testing.T) {
	a := &App{panes: map[string]*pb.Pane{
		"a": {Id: "a", Kind: pb.PaneKind_PANE_KIND_TERMINAL},
		"b": {Id: "b", Kind: pb.PaneKind_PANE_KIND_TERMINAL},
		"f": {Id: "f", Kind: pb.PaneKind_PANE_KIND_FILES},
	}}
	leaf := func(id string) *pb.Layout { return &pb.Layout{Node: &pb.Layout_PaneId{PaneId: id}} }
	l := &pb.Layout{Node: &pb.Layout_Split{Split: &pb.Split{Direction: pb.Split_DIRECTION_HORIZONTAL,
		Children: []*pb.Layout{leaf("a"), leaf("b"), leaf("f")}, Weights: []float32{1. / 3, 1. / 3, 1. / 3}}}}
	out := map[string]rect{}
	a.layoutPanes(l, rect{0, 0, 146, 40}, out, nil)
	if out["f"].w != 32 || out["a"].w != 56 || out["b"].w != 56 {
		t.Fatalf("got %+v", out)
	}
}
