package daemon

import (
	"slices"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// The Mac app's web views (agent views, editor, diff and files pages) each
// run in a WebKit process of their own, which Activity Monitor lists by kind
// ("Hammock Agent View"). The app says which process draws which pane
// (WebProcesses), and the pane carries the IDs (Pane.web_processes), so
// hmk ls and list_panes lead from a busy one to its pane.

// maxWebProcesses bounds what one connection may say.
const maxWebProcesses = 500

// webProcesses takes the app's processes, all of them, and republishes the
// panes whose list changed. Callers hold d.mu.
func (d *Daemon) webProcesses(c *conn, m *pb.WebProcesses) {
	procs := m.GetProcesses()
	if len(procs) > maxWebProcesses {
		procs = procs[:maxWebProcesses]
	}
	byPane := map[string][]int32{}
	for _, p := range procs {
		if p.GetPid() > 0 && p.GetPaneId() != "" {
			byPane[p.GetPaneId()] = append(byPane[p.GetPaneId()], p.GetPid())
		}
	}
	if len(byPane) == 0 {
		delete(d.webProcs, c)
	} else {
		d.webProcs[c] = byPane
	}
	d.publishWebProcesses()
}

// webProcsClosed forgets a connection's processes. Callers hold d.mu.
func (d *Daemon) webProcsClosed(c *conn) {
	if _, ok := d.webProcs[c]; !ok {
		return
	}
	delete(d.webProcs, c)
	d.publishWebProcesses()
}

// publishWebProcesses sets each pane's processes from what every
// connection said, publishing those that changed. Callers hold d.mu.
func (d *Daemon) publishWebProcesses() {
	u := &pb.StateUpdate{}
	for id, p := range d.panes {
		var pids []int32
		for _, byPane := range d.webProcs {
			pids = append(pids, byPane[id]...)
		}
		slices.Sort(pids)
		pids = slices.Compact(pids)
		p.mu.Lock()
		changed := !slices.Equal(pids, p.info.WebProcesses)
		if changed {
			p.info.WebProcesses = pids
		}
		p.mu.Unlock()
		if changed {
			u.Panes = append(u.Panes, p.snapshotInfo())
		}
	}
	if len(u.Panes) > 0 {
		d.publish(u)
	}
}
