package main

import (
	"testing"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// An exact id or name is what was meant, whatever else begins with it, and
// an empty reference is never the only Group or pane there is.
func TestResolve(t *testing.T) {
	w := newWorld()
	w.apply(&pb.StateUpdate{Full: true,
		Groups: []*pb.Group{{Id: "gp_1", Name: "web"}, {Id: "gp_12", Name: "gp"}, {Id: "gp_2", Name: "twin"}, {Id: "gp_3", Name: "twin"}},
		Panes:  []*pb.Pane{{Id: "pn_1"}},
	})
	for _, c := range []struct{ ref, kind, want string }{
		{"gp_1", "group", "gp_1"},
		{"web", "group", "gp_1"},
		{"gp", "group", "gp_12"}, // its name, though every id begins with it
		{"gp_2", "", "gp_2"},
		{"pn", "pane", "pn_1"},
		{"gp_", "group", ""}, // ambiguous
		{"twin", "group", ""},
		{"nope", "", ""},
		{"", "pane", ""},
	} {
		got, err := w.resolve(c.ref, c.kind)
		if got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("resolve(%q, %q) = %q, %v; want %q", c.ref, c.kind, got, err, c.want)
		}
	}
}
