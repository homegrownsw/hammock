package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

func newGroupT(t *testing.T, c *client.Client, name string) string {
	t.Helper()
	return client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: name}}}))
}

func newTabT(t *testing.T, c *client.Client, g, name, cwd string, cmd ...string) string {
	t.Helper()
	return client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g, Name: name, Pane: &pb.PaneSpec{Command: cmd, Cwd: cwd}}}}))
}

func closeGroupT(t *testing.T, c *client.Client, g string) {
	t.Helper()
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CloseGroup{CloseGroup: &pb.CloseGroup{GroupId: g}}})
}

func reopenGroupT(t *testing.T, c *client.Client, g string) string {
	t.Helper()
	return client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_ReopenGroup{ReopenGroup: &pb.ReopenGroup{GroupId: g}}}))
}

func closedIDs(u *pb.StateUpdate) []string {
	var ids []string
	for _, cg := range u.ClosedGroups {
		ids = append(ids, cg.Group.Id)
	}
	return ids
}

// TestClosedGroupComesBack: a closed Group is remembered across a restart
// and Reopen Group brings it back as it was, with its id; while Reopen
// Closed still has its tabs they come back, else one shell in its folder.
func TestClosedGroupComesBack(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	c := dial(t, dir)
	work, _ := filepath.EvalSymlinks(t.TempDir())

	g := newGroupT(t, c, "proj")
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_SetGroupIcon{SetGroupIcon: &pb.SetGroupIcon{GroupId: g, Icon: "🚀"}}})
	newTabT(t, c, g, "one", work, "/bin/cat")
	newTabT(t, c, g, "two", work, "/bin/cat")
	d.mu.Lock()
	order := d.groups[g].Order
	d.mu.Unlock()
	closeGroupT(t, c, g)

	// With its tabs, while Reopen Closed has them.
	if got := reopenGroupT(t, c, g); got != g {
		t.Fatalf("Reopen Group gave %q, want %q", got, g)
	}
	d.mu.Lock()
	sg := d.groups[g]
	var names []string
	for _, id := range sg.GetTabIds() {
		names = append(names, d.tabs[id].Name)
	}
	name, icon, folder, gotOrder, remembered := sg.GetName(), sg.GetIcon(), sg.GetFolder(), sg.GetOrder(), d.closedGroups[g] != nil
	d.mu.Unlock()
	if name != "proj" || icon != "🚀" || folder != work || gotOrder != order {
		t.Fatalf("back as %q %q %q order %d, want proj 🚀 %q order %d", name, icon, folder, gotOrder, work, order)
	}
	if !slices.Equal(names, []string{"one", "two"}) {
		t.Fatalf("tabs %v, want one, two", names)
	}
	if remembered {
		t.Fatal("still remembered once reopened")
	}

	// Across a restart: remembered, sent to clients, and back with a shell.
	closeGroupT(t, c, g)
	c.Close()
	d.Shutdown()
	waitUnlocked(t, dir)
	d = startDaemon(t, dir)
	defer d.Shutdown()
	c = dial(t, dir)
	full := call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Subscribe{Subscribe: &pb.Subscribe{}}}).GetState()
	if ids := closedIDs(full); !slices.Equal(ids, []string{g}) {
		t.Fatalf("closed Groups after a restart: %v, want [%s]", ids, g)
	}
	reopenGroupT(t, c, g)
	d.mu.Lock()
	sg = d.groups[g]
	tabs := slices.Clone(sg.GetTabIds())
	d.mu.Unlock()
	if sg == nil || sg.Name != "proj" || len(tabs) != 1 {
		t.Fatalf("after a restart: %v with tabs %v, want proj with one shell", sg, tabs)
	}
	waitFor(t, "the shell in its folder", func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		p := d.panes[d.tabs[tabs[0]].GetFocusedPaneId()]
		return p != nil && p.cwd() == work
	})
	if _, err := c.Call(t.Context(), &pb.ClientMessage{Msg: &pb.ClientMessage_ReopenGroup{ReopenGroup: &pb.ReopenGroup{GroupId: "gp_nothere"}}}); err == nil {
		t.Fatal("reopened a Group that was never closed")
	}
}

// TestClosedGroupsKept: an unnamed Group isn't remembered (opening its
// folder is the same thing); a named one is, with its picture, for
// closedGroupKeep, its browser logins for closedLoginsKeep; and never more
// than maxClosedGroups, the oldest forgotten first.
func TestClosedGroupsKept(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	var mu sync.Mutex
	clock := time.Unix(1_800_000_000, 0)
	closedGroupNow = func() time.Time { mu.Lock(); defer mu.Unlock(); return clock }
	defer func() { closedGroupNow = time.Now }()
	advance := func(by time.Duration) {
		mu.Lock()
		clock = clock.Add(by)
		mu.Unlock()
		d.mu.Lock()
		d.pruneClosedGroups(&pb.StateUpdate{})
		d.mu.Unlock()
	}
	state := func(id string) (remembered, logins bool) {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.closedGroups[id] != nil, d.reopenableGroups()[id]
	}

	closeGroupT(t, c, newGroupT(t, c, ""))
	d.mu.Lock()
	n := len(d.closedGroups)
	d.mu.Unlock()
	if n != 0 {
		t.Fatal("remembered an unnamed Group")
	}

	g := newGroupT(t, c, "g")
	pic := d.storedPicture(g)
	if err := os.MkdirAll(filepath.Dir(pic), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pic, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	closeGroupT(t, c, g)
	if !fileIsRegular(pic) {
		t.Fatal("a remembered Group's picture went when it closed")
	}
	if r, l := state(g); !r || !l {
		t.Fatalf("just closed: remembered %v, logins kept %v; want both", r, l)
	}
	advance(closedLoginsKeep + time.Hour)
	if r, l := state(g); !r || l {
		t.Fatalf("after %v: remembered %v, logins kept %v; want remembered, logins gone", closedLoginsKeep, r, l)
	}
	advance(closedGroupKeep)
	if r, _ := state(g); r {
		t.Fatalf("still remembered after %v", closedGroupKeep)
	}
	if fileIsRegular(pic) {
		t.Fatal("a forgotten Group's picture is still kept")
	}

	// At most maxClosedGroups: the oldest go first.
	d.mu.Lock()
	for i := range maxClosedGroups + 1 {
		id := fmt.Sprintf("gp_cap%04d", i)
		d.closedGroups[id] = &pb.ClosedGroup{Group: &pb.Group{Id: id, Name: "g"}, ClosedUnixMs: clock.UnixMilli() - int64(maxClosedGroups-i)}
	}
	d.pruneClosedGroups(&pb.StateUpdate{})
	n, oldest := len(d.closedGroups), d.closedGroups["gp_cap0000"]
	d.mu.Unlock()
	if n != maxClosedGroups || oldest != nil {
		t.Fatalf("%d remembered (the oldest kept: %v), want %d, the oldest forgotten", n, oldest != nil, maxClosedGroups)
	}
}

// TestNewGroupInClosedFolder: a new, untouched Group whose folder becomes
// a closed Group's (opened there, or cd'd there) is replaced by it, its
// tabs moved in; a Group you've named isn't.
func TestNewGroupInClosedFolder(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	work, _ := filepath.EvalSymlinks(t.TempDir())
	elsewhere, _ := filepath.EvalSymlinks(t.TempDir())

	g := newGroupT(t, c, "proj")
	newTabT(t, c, g, "", work, "/bin/cat")
	older := newGroupT(t, c, "")
	newTabT(t, c, older, "", work, "/bin/cat")
	closeGroupT(t, c, g)

	// An unnamed Group already working there: a new tab in it isn't it
	// arriving there.
	newTabT(t, c, older, "", work, "/bin/cat")
	d.mu.Lock()
	back, kept := d.groups[g] != nil, d.groups[older] != nil
	d.mu.Unlock()
	if back || !kept {
		t.Fatalf("a new tab in an unnamed Group already in the folder: closed one back %v, it kept %v; want false, true", back, kept)
	}
	closeGroupT(t, c, older) // (unnamed: not remembered)

	setFolder := func(id, folder string) string {
		return client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_SetGroupFolder{SetGroupFolder: &pb.SetGroupFolder{GroupId: id, Folder: folder}}}))
	}

	// Named (not after the folder) and given the folder: kept as it is.
	named := newGroupT(t, c, "mine")
	if got := setFolder(named, work); got != "" {
		t.Fatalf("a named Group given the folder became %q", got)
	}
	d.mu.Lock()
	back, kept = d.groups[g] != nil, d.groups[named] != nil
	d.mu.Unlock()
	if back || !kept {
		t.Fatalf("a named Group in the folder: closed one back %v, named kept %v; want false, true", back, kept)
	}

	// New Group in Directory, as the apps do it: named after the folder,
	// then given it. The reply names the Group that came back.
	fresh := newGroupT(t, c, filepath.Base(work))
	d.mu.Lock()
	freshOrder := d.groups[fresh].Order
	d.mu.Unlock()
	if got := setFolder(fresh, work); got != g {
		t.Fatalf("New Group in Directory replied %q, want the closed Group %q", got, g)
	}
	d.mu.Lock()
	sg, gone := d.groups[g], d.groups[fresh] == nil
	order, name, remembered := sg.GetOrder(), sg.GetName(), d.closedGroups[g] != nil
	d.mu.Unlock()
	if sg == nil || !gone || order != freshOrder || name != "proj" || remembered {
		t.Fatalf("New Group in Directory: back %v (%q), new one gone %v, order %d (want %d), still remembered %v",
			sg != nil, name, gone, order, freshOrder, remembered)
	}

	// Opened in its folder (a new, unnamed Group's first tab there).
	closeGroupT(t, c, g)
	fresh = newGroupT(t, c, "")
	tab := newTabT(t, c, fresh, "", work, "/bin/cat")
	d.mu.Lock()
	in, gone := d.tabs[tab].GetGroupId(), d.groups[fresh] == nil
	d.mu.Unlock()
	if in != g || !gone {
		t.Fatalf("a new Group's tab opened in its folder: tab in %q (want %q), new one gone %v", in, g, gone)
	}

	// Not a Group from before the daemon started: cd'ing there leaves it.
	closeGroupT(t, c, g)
	old := newGroupT(t, c, "")
	oldTab := newTabT(t, c, old, "", elsewhere, "/bin/sh")
	d.mu.Lock()
	delete(d.freshGroups, old) // as after a restart
	oldPane := d.tabs[oldTab].FocusedPaneId
	d.mu.Unlock()
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Input{Input: &pb.Input{PaneId: oldPane, Data: []byte("cd '" + work + "'\n")}}})
	waitFor(t, "the old Group's terminal in the folder", func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.groups[old].GetFolder() == work // noted (and adoption tried) under the same lock
	})
	d.mu.Lock()
	back = d.groups[g] != nil
	d.mu.Unlock()
	if back {
		t.Fatal("an old unnamed Group cd'ing there was taken over")
	}
	closeGroupT(t, c, old)

	// cd'd there.
	fresh = newGroupT(t, c, "")
	tab = newTabT(t, c, fresh, "", elsewhere, "/bin/sh")
	d.mu.Lock()
	early := d.groups[g] != nil
	pane := d.tabs[tab].FocusedPaneId
	d.mu.Unlock()
	if early {
		t.Fatal("came back for a Group in another folder")
	}
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Input{Input: &pb.Input{PaneId: pane, Data: []byte("cd '" + work + "'\n")}}})
	waitFor(t, "the closed Group to come back for the cd", func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.groups[g] != nil && d.groups[fresh] == nil && d.tabs[tab].GetGroupId() == g
	})
}

// TestClosedGroupScheduledRun: a scheduled run in a closed Group brings
// that Group back, with its id, rather than making another of it.
func TestClosedGroupScheduledRun(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	work, _ := filepath.EvalSymlinks(t.TempDir())
	g := newGroupT(t, c, "proj")
	closeGroupT(t, c, g)

	d.mu.Lock()
	s := &pb.Schedule{Id: "sc_test", Name: "nightly", GroupId: g, GroupName: "proj", Kind: "command"}
	_, err := d.openRunTab(s, &pb.ScheduleRun{Id: "rn_test"}, time.Now(), &pb.PaneSpec{Command: []string{"/bin/cat"}, Cwd: work}, "")
	sg, remembered, n := d.groups[g], d.closedGroups[g] != nil, len(d.groups)
	d.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if s.GroupId != g || sg == nil || len(sg.TabIds) != 1 || remembered || n != 1 {
		t.Fatalf("the run: schedule's Group %q (want %q), back %v, still remembered %v, %d Groups (want 1)", s.GroupId, g, sg != nil, remembered, n)
	}

	// Closed and forgotten since: made again, as it was named.
	closeGroupT(t, c, g)
	d.mu.Lock()
	d.forgetClosedGroup(g, &pb.StateUpdate{})
	_, err = d.openRunTab(s, &pb.ScheduleRun{Id: "rn_test2"}, time.Now(), &pb.PaneSpec{Command: []string{"/bin/cat"}, Cwd: work}, "")
	made := d.groups[s.GroupId]
	d.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if s.GroupId == g || made.GetName() != "proj" {
		t.Fatalf("a forgotten Group's run: in %q (%v), want a new Group named proj", s.GroupId, made)
	}
}

// TestAgentClosesNotRemembered: a Group an agent closes isn't remembered,
// so an agent can't push yours out (with their pictures and logins).
func TestAgentClosesNotRemembered(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	g := newGroupT(t, c, "made by an agent")
	d.mu.Lock()
	err := d.closeGroup(g, false, false) // as conn.go does for an agent's CloseGroup
	remembered := d.closedGroups[g] != nil
	d.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if remembered {
		t.Fatal("remembered a Group an agent closed")
	}
}
