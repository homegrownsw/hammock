package tui

import "testing"

func TestPaneToward(t *testing.T) {
	// a | b
	//   |---
	//   | c | d
	rects := map[string]rect{
		"a": {0, 0, 40, 30}, "b": {41, 0, 60, 10}, "c": {41, 11, 30, 19}, "d": {72, 11, 29, 19},
	}
	for _, c := range []struct {
		from   string
		dx, dy int
		want   string
	}{
		{"a", 1, 0, "c"}, // both are beside it: c's middle is nearer its own
		{"a", -1, 0, ""},
		{"a", 0, 1, ""}, // it's the full height
		{"b", -1, 0, "a"},
		{"b", 0, 1, "c"},
		{"b", 0, -1, ""},
		{"c", 0, -1, "b"},
		{"c", 1, 0, "d"},
		{"c", -1, 0, "a"},
		{"d", -1, 0, "c"},
		{"d", 0, -1, "b"},
		{"gone", 1, 0, ""},
	} {
		if got := paneToward(rects, c.from, c.dx, c.dy); got != c.want {
			t.Errorf("from %s by %d,%d: %q, want %q", c.from, c.dx, c.dy, got, c.want)
		}
	}
}
