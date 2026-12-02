package daemon

import (
	"testing"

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
