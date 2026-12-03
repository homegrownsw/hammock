package daemon

import (
	"testing"
	"time"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// A pane shown only in the agent view takes the agent view's roomy size; a
// client showing its terminal decides it, and when that one stops (0×0, or
// detaching), the one that last sized it takes over.
func TestAgentViewSize(t *testing.T) {
	p := &pane{d: &Daemon{}, id: "pn_1", info: &pb.Pane{Id: "pn_1", Cols: 80, Rows: 24},
		attached: map[*conn]struct{}{}, sizes: map[*conn]viewSize{}}
	size := func(want string, cols, rows uint32) {
		t.Helper()
		if p.info.Cols != cols || p.info.Rows != rows {
			t.Fatalf("%s: %d×%d, want %d×%d", want, p.info.Cols, p.info.Rows, cols, rows)
		}
	}
	mac, phone, cli := &conn{}, &conn{}, &conn{}

	p.resize(mac, 100, 30)
	size("the Mac's terminal", 100, 30)
	if p.agentViewing("pn_1", true) {
		t.Error("the agent view opening resized a terminal someone shows")
	}
	p.resize(phone, 70, 40)
	size("the Mac still driving", 100, 30)

	// The Mac switches to the agent view: the phone's terminal decides.
	if !p.resize(mac, 0, 0) {
		t.Error("0×0 didn't resize")
	}
	size("the phone's terminal", 70, 40)
	// Neither shows it: the agent view's size.
	p.detach(phone)
	size("only the agent view", agentViewCols, agentViewRows)

	// Typing (or focusing) from a client not showing the terminal doesn't
	// take it over.
	p.mu.Lock()
	took := p.setDriverLocked(cli)
	p.mu.Unlock()
	if took || p.driver != nil {
		t.Errorf("a client with no terminal drives it: %v", p.driver)
	}

	// Closing the agent view keeps its size; a terminal showing it again
	// takes it.
	p.agentViewing("pn_1", false)
	size("nobody looking", agentViewCols, agentViewRows)
	p.resize(mac, 100, 30)
	size("the Mac's terminal again", 100, 30)
	// With no agent view open, nobody showing it leaves it as it is.
	p.resize(mac, 0, 0)
	size("hidden, no agent view", 100, 30)
}

// A client that sized a pane without attaching it (it sizes before
// attaching, and the attach never came) leaves no size behind when it
// closes: the closed connection would otherwise keep deciding the pane's size.
func TestUnattachedSizeGoesWithItsClient(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	a, b := dial(t, dir), dial(t, dir)
	g := client.CreatedID(call(t, a, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "g"}}}))
	tab := client.CreatedID(call(t, a, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g, Pane: &pb.PaneSpec{Command: []string{"/bin/cat"}}}}}))
	d.mu.Lock()
	p := d.panes[d.tabs[tab].FocusedPaneId]
	d.mu.Unlock()
	sizes := func() int {
		p.mu.Lock()
		defer p.mu.Unlock()
		return len(p.sizes)
	}
	call(t, b, &pb.ClientMessage{Msg: &pb.ClientMessage_Resize{Resize: &pb.Resize{PaneId: p.id, Cols: 100, Rows: 30}}})
	if n := sizes(); n != 1 {
		t.Fatalf("%d sizes after the resize, want 1", n)
	}
	b.Close()
	deadline := time.Now().Add(5 * time.Second)
	for sizes() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("a closed client's size is still kept")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
