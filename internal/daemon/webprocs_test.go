package daemon

import (
	"io"
	"log/slog"
	"slices"
	"testing"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// The Mac app's web views' processes go on the panes they draw, from every
// connection that says, and go when the connection does; a restored pane
// starts with none.
func TestWebProcesses(t *testing.T) {
	d := newDaemon(t, Config{Dir: shortDir(t), HolderPath: holderBin, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, id := range []string{"p1", "p2"} {
		d.panes[id] = newPane(d, &pb.Pane{Id: id, WebProcesses: []int32{999}})
	}
	pids := func(id string) []int32 { return d.panes[id].snapshotInfo().WebProcesses }
	if got := pids("p1"); got != nil {
		t.Fatalf("restored with %v", got)
	}

	app, window := &conn{}, &conn{}
	d.webProcesses(app, &pb.WebProcesses{Processes: []*pb.WebProcess{
		{Pid: 30, PaneId: "p1"}, {Pid: 10, PaneId: "p1"}, {Pid: 20, PaneId: "p2"},
		{Pid: 40}, {Pid: 0, PaneId: "p2"}, {Pid: 50, PaneId: "gone"}, // no pane, no process yet, no such pane
	}})
	d.webProcesses(window, &pb.WebProcesses{Processes: []*pb.WebProcess{{Pid: 10, PaneId: "p1"}, {Pid: 60, PaneId: "p2"}}})
	if got := pids("p1"); !slices.Equal(got, []int32{10, 30}) {
		t.Fatalf("p1: %v", got)
	}
	if got := pids("p2"); !slices.Equal(got, []int32{20, 60}) {
		t.Fatalf("p2: %v", got)
	}

	d.webProcesses(app, &pb.WebProcesses{}) // its pages all went
	if got := pids("p1"); !slices.Equal(got, []int32{10}) {
		t.Fatalf("p1 after the app's went: %v", got)
	}
	d.webProcsClosed(window)
	if got := pids("p2"); got != nil {
		t.Fatalf("p2 after its connection closed: %v", got)
	}
	if len(d.webProcs) != 0 {
		t.Fatalf("still kept: %v", d.webProcs)
	}
}
