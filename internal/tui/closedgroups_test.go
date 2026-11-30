package tui

import (
	"testing"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

func TestApplyClosedGroups(t *testing.T) {
	a, _ := paletteApp()
	cg := func(id, name string, at int64) *pb.ClosedGroup {
		return &pb.ClosedGroup{Group: &pb.Group{Id: id, Name: name, Folder: "/Users/me/Developer/" + id}, ClosedUnixMs: at}
	}
	ids := func() (out []string) {
		for _, c := range a.closedGroups {
			out = append(out, c.Group.Id)
		}
		return out
	}
	a.apply(&pb.StateUpdate{Full: true, ClosedGroups: []*pb.ClosedGroup{cg("a", "A", 1), cg("b", "", 2)}})
	if got := ids(); len(got) != 2 || got[0] != "b" {
		t.Fatalf("newest first: %v", got)
	}
	if got := closedGroupTitle(a.closedGroups[0].Group); got != "b" {
		t.Fatalf("unnamed closed Group titled %q, want its folder's name", got)
	}
	a.apply(&pb.StateUpdate{ClosedGroups: []*pb.ClosedGroup{cg("c", "C", 3)}, ForgottenClosedGroupIds: []string{"b"}})
	if got := ids(); len(got) != 2 || got[0] != "c" || got[1] != "a" {
		t.Fatalf("after an upsert and a forget: %v", got)
	}
	if items := a.reopenGroupItems(); len(items) != 2 || items[0].label != "Reopen “C”" {
		t.Fatalf("menu items: %+v", items)
	}
	a.apply(&pb.StateUpdate{Full: true})
	if len(a.closedGroups) != 0 {
		t.Fatal("a full update kept old closed Groups")
	}
}
