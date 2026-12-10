package main

import (
	"fmt"
	"slices"
	"testing"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// A world kept from updates is the one a full state would give.
func TestWorldApply(t *testing.T) {
	w := newWorld()
	w.apply(&pb.StateUpdate{Full: true, Version: 1,
		Groups:    []*pb.Group{{Id: "g2", Order: 2}, {Id: "g1", Order: 1}},
		Tabs:      []*pb.Tab{{Id: "t1", GroupId: "g1"}},
		Panes:     []*pb.Pane{{Id: "p1", TabId: "t1"}, {Id: "p2", TabId: "t1"}},
		Attention: []*pb.AttentionItem{{Id: "a1"}},
		People:    []*pb.Person{{UserId: "me"}},
	})
	if ids := groupIDs(w); !slices.Equal(ids, []string{"g1", "g2"}) {
		t.Fatalf("groups %v, want in their order", ids)
	}
	w.apply(&pb.StateUpdate{Version: 2,
		Groups:              []*pb.Group{{Id: "g3", Order: 0}, {Id: "g2", Order: 2, Name: "renamed"}},
		DeletedGroupIds:     []string{"g1"},
		Panes:               []*pb.Pane{{Id: "p1", TabId: "t1", Exited: true}},
		DeletedPaneIds:      []string{"p2"},
		ClearedAttentionIds: []string{"a1"},
		ClosedGroups:        []*pb.ClosedGroup{{Group: &pb.Group{Id: "c1"}, ClosedUnixMs: 1}, {Group: &pb.Group{Id: "c2"}, ClosedUnixMs: 2}},
	})
	if ids := groupIDs(w); !slices.Equal(ids, []string{"g3", "g2"}) || w.group("g2").Name != "renamed" {
		t.Fatalf("groups %v after the update", ids)
	}
	if !w.panes["p1"].Exited || w.panes["p2"] != nil || len(w.attn) != 0 {
		t.Fatalf("panes or attention not updated: %v, %v", w.panes, w.attn)
	}
	if len(w.closed) != 2 || w.closed[0].Group.Id != "c2" {
		t.Fatalf("closed Groups %v, want newest first", w.closed)
	}
	// A full one starts again.
	w.apply(&pb.StateUpdate{Full: true, Version: 3, Panes: []*pb.Pane{{Id: "p9"}}})
	if len(w.groups) != 0 || len(w.panes) != 1 || len(w.closed) != 0 {
		t.Fatalf("a full update kept what it didn't name")
	}
}

// A copy given to a tool doesn't change as later updates come.
func TestWorldCloneIsolated(t *testing.T) {
	w := newWorld()
	w.apply(&pb.StateUpdate{Full: true, Groups: []*pb.Group{{Id: "g1"}}, Panes: []*pb.Pane{{Id: "p1"}}})
	c := w.clone()
	w.apply(&pb.StateUpdate{Groups: []*pb.Group{{Id: "g1", Name: "new"}}, DeletedPaneIds: []string{"p1"}})
	if c.groups[0].Name != "" || c.panes["p1"] == nil {
		t.Fatal("the copy changed with the world")
	}
}

// Updates older than the world are dropped, newer ones applied; while no
// world is from the connection, they're kept for after it.
func TestLiveWorldDrain(t *testing.T) {
	c := &client.Client{Events: make(chan *pb.ServerMessage, 8)}
	state := func(v uint64, p *pb.Pane) *pb.ServerMessage {
		return &pb.ServerMessage{Msg: &pb.ServerMessage_State{State: &pb.StateUpdate{Version: v, Panes: []*pb.Pane{p}}}}
	}
	var l liveWorld
	c.Events <- state(4, &pb.Pane{Id: "early"})
	l.mu.Lock()
	l.drain(c)
	l.mu.Unlock()
	if len(l.early) != 1 {
		t.Fatalf("%d updates kept before the world, want 1", len(l.early))
	}
	l.c, l.w, l.version, l.early = c, newWorld(), 5, nil
	c.Events <- state(5, &pb.Pane{Id: "old"})
	c.Events <- &pb.ServerMessage{Msg: &pb.ServerMessage_PaneOutput{PaneOutput: &pb.PaneOutput{PaneId: "p"}}}
	c.Events <- state(6, &pb.Pane{Id: "new"})
	l.mu.Lock()
	l.drain(c)
	l.mu.Unlock()
	if l.w.panes["old"] != nil || l.w.panes["new"] == nil || l.version != 6 {
		t.Fatalf("panes %v at version %d", l.w.panes, l.version)
	}
}

// While follow reads the connection, what's waiting when the world is
// asked for is applied before it answers, and the world goes with the
// connection.
func TestLiveWorldFollow(t *testing.T) {
	c := &client.Client{Events: make(chan *pb.ServerMessage, 8)}
	var l liveWorld
	l.c, l.w = c, newWorld()
	ended := make(chan struct{})
	go func() { l.follow(c); close(ended) }()
	for following := false; !following; {
		l.mu.Lock()
		following = l.following == c
		l.mu.Unlock()
	}
	for v := uint64(1); v <= 5; v++ {
		c.Events <- &pb.ServerMessage{Msg: &pb.ServerMessage_State{State: &pb.StateUpdate{Version: v,
			Panes: []*pb.Pane{{Id: "p", Name: fmt.Sprint(v)}}}}}
	}
	l.takeWaiting(c)
	l.mu.Lock()
	if l.version != 5 || l.w.panes["p"].Name != "5" {
		t.Errorf("version %d, pane %v: not all taken in order", l.version, l.w.panes["p"])
	}
	l.mu.Unlock()
	close(c.Events)
	<-ended
	if l.w != nil || l.following != nil {
		t.Error("the world outlived its connection")
	}
}

func groupIDs(w *world) []string {
	var ids []string
	for _, g := range w.groups {
		ids = append(ids, g.Id)
	}
	return ids
}
