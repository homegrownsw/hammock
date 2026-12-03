package daemon

import "testing"

// A drag replayed on a device: its pauses cut short, thinned to a point
// every 8 ms; a long press kept as long as it was.
func TestTouchReplayed(t *testing.T) {
	// Rests 800 ms, then drags down over 400 ms.
	pts := []touchPoint{{0.5, 0.2, 0}}
	for ms := 800.0; ms <= 1200; ms += 4 {
		pts = append(pts, touchPoint{0.5, 0.2 + (ms-800)/1000, ms})
	}
	out := replayed(pts, 390, 844)
	if got := out[len(out)-1]["t"]; got > 400+touchMaxPause+0.001 {
		t.Fatalf("the drag replays over %v ms", got)
	}
	for i := 1; i < len(out); i++ {
		if out[i]["t"]-out[i-1]["t"] < 8 && i != len(out)-1 {
			t.Fatalf("points %v ms apart", out[i]["t"]-out[i-1]["t"])
		}
	}
	press := []touchPoint{{0.5, 0.5, 0}, {0.501, 0.5, 900}}
	if got := replayed(press, 390, 844); got[len(got)-1]["t"] != 900 {
		t.Fatalf("a long press replays over %v ms", got[len(got)-1]["t"])
	}
}

// An agent's gesture is a minute at most.
func TestAgentGestureLength(t *testing.T) {
	if agentGestureLength(simArgs{Ms: 300}) != nil {
		t.Fatal("refused a short swipe")
	}
	if agentGestureLength(simArgs{Ms: 600_000}) == nil {
		t.Fatal("allowed a ten-minute swipe")
	}
	long := simArgs{Paths: [][]struct{ X, Y, T float64 }{{{1, 1, 0}, {2, 2, 120_000}}}}
	if agentGestureLength(long) == nil {
		t.Fatal("allowed a two-minute gesture")
	}
}
