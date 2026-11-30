package daemon

import (
	"os"
	"path/filepath"
	"slices"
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
// folder is the same thing); the newest maxClosedGroups are, older ones
// forgotten with their pictures.
func TestClosedGroupsKept(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	clock := time.Unix(1_800_000_000, 0)
	closedGroupNow = func() time.Time { clock = clock.Add(time.Second); return clock }
	defer func() { closedGroupNow = time.Now }()

	closeGroupT(t, c, newGroupT(t, c, ""))
	d.mu.Lock()
	n := len(d.closedGroups)
	d.mu.Unlock()
	if n != 0 {
		t.Fatal("remembered an unnamed Group")
	}

	var ids []string
	for i := range maxClosedGroups + 1 {
		g := newGroupT(t, c, "g")
		ids = append(ids, g)
		if i == 0 {
			pic := d.storedPicture(g)
			if err := os.MkdirAll(filepath.Dir(pic), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(pic, []byte("png"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		closeGroupT(t, c, g)
		if i == 0 && !fileIsRegular(d.storedPicture(g)) {
			t.Fatal("a remembered Group's picture went when it closed")
		}
	}
	d.mu.Lock()
	n, oldest, newest := len(d.closedGroups), d.closedGroups[ids[0]], d.closedGroups[ids[len(ids)-1]]
	d.mu.Unlock()
	if n != maxClosedGroups || oldest != nil || newest == nil {
		t.Fatalf("%d remembered (oldest kept: %v, newest: %v), want %d, the oldest forgotten", n, oldest != nil, newest != nil, maxClosedGroups)
	}
	if fileIsRegular(d.storedPicture(ids[0])) {
		t.Fatal("a forgotten Group's picture is still kept")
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

	// Named: kept as it is.
	named := newGroupT(t, c, "mine")
	newTabT(t, c, named, "", work, "/bin/cat")
	d.mu.Lock()
	back, kept = d.groups[g] != nil, d.groups[named] != nil
	d.mu.Unlock()
	if back || !kept {
		t.Fatalf("a named Group in the folder: closed one back %v, named kept %v; want false, true", back, kept)
	}

	// Opened in its folder.
	fresh := newGroupT(t, c, "")
	d.mu.Lock()
	freshOrder := d.groups[fresh].Order
	d.mu.Unlock()
	tab := newTabT(t, c, fresh, "", work, "/bin/cat")
	d.mu.Lock()
	sg, gone := d.groups[g], d.groups[fresh] == nil
	in := d.tabs[tab].GetGroupId()
	order, remembered := sg.GetOrder(), d.closedGroups[g] != nil
	d.mu.Unlock()
	if sg == nil || !gone || in != g || order != freshOrder || remembered {
		t.Fatalf("opened in its folder: back %v, new one gone %v, tab in %q, order %d (want %d), still remembered %v",
			sg != nil, gone, in, order, freshOrder, remembered)
	}

	// cd'd there.
	closeGroupT(t, c, g)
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
