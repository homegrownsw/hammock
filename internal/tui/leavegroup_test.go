package tui

import (
	"testing"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// Leave Group asks first (Cancel focused), naming the Group.
func TestLeaveGroupAsks(t *testing.T) {
	a := &App{groups: []*pb.Group{{Id: "g", Name: "Widgets"}}}
	a.leaveGroup("g")
	d, ok := a.overlay.(*dialog)
	if !ok {
		t.Fatal("Leave Group didn't ask first")
	}
	if !d.confirm || d.okLabel != "Leave Group" || d.title != "Leave “Widgets”?" {
		t.Fatalf("asked %q (%q, confirm %v)", d.title, d.okLabel, d.confirm)
	}
}
