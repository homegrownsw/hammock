package daemon

import (
	"testing"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// A client that stays connected (the Mac app, for weeks) doesn't keep the
// panes it once showed and sized after they've closed.
func TestClientForgetsClosedPanes(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	g := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "g"}}}))
	open := func() string {
		tab := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g, Pane: &pb.PaneSpec{Command: []string{"/bin/cat"}}}}}))
		d.mu.Lock()
		id := d.tabs[tab].FocusedPaneId
		d.mu.Unlock()
		call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Resize{Resize: &pb.Resize{PaneId: id, Cols: 80, Rows: 24}}})
		call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_AttachPane{AttachPane: &pb.AttachPane{PaneId: id}}})
		return id
	}
	for range 3 {
		call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_ClosePane{ClosePane: &pb.ClosePane{PaneId: open()}}})
	}
	last := open()
	d.mu.Lock()
	var served *conn
	for sc := range d.conns {
		if _, ok := sc.attached[last]; ok { // (idle: its last message was answered)
			served = sc
		}
	}
	d.mu.Unlock()
	if served == nil {
		t.Fatal("the open pane isn't attached")
	}
	if len(served.attached) != 1 || len(served.sized) != 1 {
		t.Errorf("after closing 3 panes and opening 1, the client keeps %d attached and %d sized, want 1 and 1", len(served.attached), len(served.sized))
	}
}
