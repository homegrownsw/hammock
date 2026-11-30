package daemon

// Closed Groups: a Group you close (not an agent) is remembered (its name,
// emoji, folder and place, and the picture and browser logins it had
// here), so it can come back as it was, with the same id: its schedules
// and triggers still name it. Kept in the store for closedGroupKeep
// after it closed (and at most maxClosedGroups, a bound rather than a
// policy), then forgotten with its picture. Its browser logins go sooner,
// after closedLoginsKeep: they're what takes room on disk.
//
// It comes back:
//   - Reopen Group (ReopenGroup): with the tabs that closed with it, while
//     Reopen Closed still keeps them, else one shell in its folder.
//   - Starting an agent in its folder, when no open Group uses it.
//   - A scheduled run in it.
//   - A new Group (adoptable) whose folder has just become exactly the
//     closed one's (New Group in Directory, or ⌘N then cd there): the
//     closed one takes its place, its tabs moved in (adoptClosedGroup).
//
// Only a Group with something of its own to bring back (a name, an emoji
// or a picture set here) is remembered: an unnamed one is named after its
// folder anyway, so opening the folder again is the same thing.

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

const (
	closedGroupKeep  = 180 * 24 * time.Hour // remembered for about six months
	closedLoginsKeep = 30 * 24 * time.Hour  // its browser profile, for a month
	maxClosedGroups  = 500
	closedGroupKind  = "closedgroup"
)

var closedGroupNow = time.Now // tests set the clock

// loadClosedGroups restores what closed Groups are remembered. Their
// browser profiles stay until they're forgotten. Callers hold d.mu.
func (d *Daemon) loadClosedGroups() {
	d.closedGroups = map[string]*pb.ClosedGroup{}
	recs, err := d.store.Records(closedGroupKind)
	if err != nil {
		d.log.Error("load closed groups", "err", err)
		return
	}
	if d.closedProfs == nil {
		d.closedProfs = map[string]bool{}
	}
	for id, b := range recs {
		cg := &pb.ClosedGroup{}
		if err := proto.Unmarshal(b, cg); err != nil || cg.Group == nil || cg.Group.Id != id {
			d.persist(d.store.DeleteRecord(closedGroupKind, id))
			continue
		}
		d.closedGroups[id] = cg
		d.closedProfs[id] = true
	}
	d.pruneClosedGroups(&pb.StateUpdate{}) // (no client yet to tell)
}

// closedKeepsLogins reports whether closed Group id's browser profile is
// still kept: closed less than closedLoginsKeep ago. Callers hold d.mu.
func (d *Daemon) closedKeepsLogins(id string) bool {
	cg := d.closedGroups[id]
	return cg != nil && closedGroupNow().Sub(time.UnixMilli(cg.ClosedUnixMs)) < closedLoginsKeep
}

// rememberGroup keeps g as it is now, before it closes, adding it to u.
// Callers hold d.mu.
func (d *Daemon) rememberGroup(g *pb.Group, u *pb.StateUpdate) {
	if g.Name == "" && g.Icon == "" && !fileIsRegular(d.storedPicture(g.Id)) {
		return
	}
	if d.closedGroups == nil {
		d.closedGroups = map[string]*pb.ClosedGroup{}
	}
	cg := &pb.ClosedGroup{
		Group:        &pb.Group{Id: g.Id, Name: g.Name, Icon: g.Icon, Folder: g.Folder, Order: g.Order, IconImage: g.IconImage},
		ClosedUnixMs: closedGroupNow().UnixMilli(),
	}
	d.closedGroups[g.Id] = cg
	d.persist(d.store.PutRecord(closedGroupKind, g.Id, cg))
	u.ClosedGroups = append(u.ClosedGroups, proto.CloneOf(cg))
	d.pruneClosedGroups(u)
}

// closedGroupsNewest is every remembered Group, newest first. Callers hold d.mu.
func (d *Daemon) closedGroupsNewest() []*pb.ClosedGroup {
	out := make([]*pb.ClosedGroup, 0, len(d.closedGroups))
	for _, cg := range d.closedGroups {
		out = append(out, cg)
	}
	slices.SortFunc(out, func(a, b *pb.ClosedGroup) int {
		return cmp.Or(cmp.Compare(b.ClosedUnixMs, a.ClosedUnixMs), cmp.Compare(a.Group.Id, b.Group.Id))
	})
	return out
}

// pruneClosedGroups forgets those closed more than closedGroupKeep ago,
// and the oldest beyond maxClosedGroups, with their pictures, adding that
// to u; and drops the browser logins of those past closedLoginsKeep.
// Callers hold d.mu.
func (d *Daemon) pruneClosedGroups(u *pb.StateUpdate) {
	now := closedGroupNow()
	for i, cg := range d.closedGroupsNewest() {
		if i >= maxClosedGroups || now.Sub(time.UnixMilli(cg.ClosedUnixMs)) >= closedGroupKeep {
			d.forgetClosedGroup(cg.Group.Id, u)
			_ = os.Remove(d.storedPicture(cg.Group.Id))
		}
	}
	d.dropGoneProfiles()
}

// forgetClosedGroup drops id's record (reopened, or pushed out), adding
// that to u. Its picture and profile are the caller's. Callers hold d.mu.
func (d *Daemon) forgetClosedGroup(id string, u *pb.StateUpdate) {
	if _, ok := d.closedGroups[id]; !ok {
		return
	}
	delete(d.closedGroups, id)
	d.persist(d.store.DeleteRecord(closedGroupKind, id))
	u.ClosedGroups = slices.DeleteFunc(u.ClosedGroups, func(cg *pb.ClosedGroup) bool { return cg.Group.GetId() == id })
	u.ForgottenClosedGroupIds = append(u.ForgottenClosedGroupIds, id)
}

// closedGroupInFolder is the newest remembered Group whose folder is
// exactly dir, else nil. Callers hold d.mu.
func (d *Daemon) closedGroupInFolder(dir string) *pb.ClosedGroup {
	if dir == "" {
		return nil
	}
	clean := filepath.Clean(dir)
	for _, cg := range d.closedGroupsNewest() {
		if f := cg.Group.Folder; f != "" && filepath.Clean(f) == clean && d.groups[cg.Group.Id] == nil {
			return cg
		}
	}
	return nil
}

// bringBackGroup makes remembered Group cg again, empty, in its place in
// the sidebar if that's free (else at the end), and publishes it. Callers
// hold d.mu.
func (d *Daemon) bringBackGroup(cg *pb.ClosedGroup) *pb.Group {
	g := d.restoreGroup(cg.Group) // forgets the record
	d.publish(&pb.StateUpdate{Groups: []*pb.Group{proto.CloneOf(g)}})
	d.dropGoneProfiles() // back: its profile is its own again
	return g
}

// putBackClosedGroup undoes bringBackGroup when what it came back for
// failed: the Group, still empty, goes again, remembered as it was.
// Callers hold d.mu.
func (d *Daemon) putBackClosedGroup(cg *pb.ClosedGroup) {
	id := cg.Group.Id
	u := &pb.StateUpdate{}
	if g := d.groups[id]; g != nil {
		if len(g.TabIds) > 0 {
			return // something did open in it: it's back
		}
		delete(d.groups, id)
		d.persist(d.store.DeleteGroup(id))
		u.DeletedGroupIds = []string{id}
	}
	if d.closedGroups == nil {
		d.closedGroups = map[string]*pb.ClosedGroup{}
	}
	d.closedGroups[id] = cg
	d.persist(d.store.PutRecord(closedGroupKind, id, cg))
	if d.closedProfs == nil {
		d.closedProfs = map[string]bool{}
	}
	d.closedProfs[id] = true
	u.ClosedGroups = []*pb.ClosedGroup{proto.CloneOf(cg)}
	d.publish(u)
}

// reopenGroup is Reopen Group: closed Group id comes back with the tabs
// that closed with it, while Reopen Closed still keeps them, in their
// order, else one shell in its folder. Callers hold d.mu.
func (d *Daemon) reopenGroup(id string) (*pb.Group, error) {
	cg := d.closedGroups[id]
	if cg == nil {
		if g := d.groups[id]; g != nil {
			return g, nil // reopened already (twice clicked, or from another client)
		}
		return nil, errors.New("that Group isn't remembered any more")
	}
	// Its tabs as closeGroup remembered them (last tab first): reopened
	// first to last. Not tabs closed on their own before it.
	var tabs []*closedTab
	for _, ct := range slices.Backward(d.closedTabs) {
		if ct.groupID == id && ct.withGroup && ct.by == "" && ct.on == "" && ct.pane == "" {
			tabs = append(tabs, ct)
		}
	}
	g := d.bringBackGroup(cg)
	opened := 0
	for _, ct := range tabs {
		if _, err := d.reopenEntry(ct); err != nil {
			d.log.Warn("reopen group: a tab", "err", err)
			continue
		}
		opened++
	}
	if opened == 0 {
		if _, err := d.createTab(g.Id, "", &pb.PaneSpec{}, "", ""); err != nil {
			d.putBackClosedGroup(cg)
			return nil, err
		}
	}
	return g, nil
}

// adoptable reports whether g is a new Group you haven't made your own
// yet: made since the daemon started, with at most one tab, no emoji or
// picture, not shared, and unnamed or named only after its folder (as
// New Group in Directory names it). Callers hold d.mu.
func (d *Daemon) adoptable(g *pb.Group) bool {
	if !d.freshGroups[g.Id] || len(g.TabIds) > 1 || g.Icon != "" || len(g.Members) > 0 || fileIsRegular(d.storedPicture(g.Id)) {
		return false
	}
	return g.Name == "" || g.Name == filepath.Base(g.Folder)
}

// adoptClosedGroup brings back the closed Group whose folder new Group id
// has just arrived in (New Group in Directory, or ⌘N then cd there), in
// id's place: id's tabs move into it and id goes. It returns the Group
// brought back, "" if none. Called once id's folder is published. Callers
// hold d.mu.
func (d *Daemon) adoptClosedGroup(id string) string {
	g := d.groups[id]
	if g == nil || !d.adoptable(g) {
		return ""
	}
	// Not the home folder: where every new Group starts, before you cd.
	if home, _ := os.UserHomeDir(); g.Folder == "" || filepath.Clean(g.Folder) == filepath.Clean(home) {
		return ""
	}
	cg := d.closedGroupInFolder(g.Folder)
	if cg == nil {
		return ""
	}
	d.log.Info("closed group adopted", "group", cg.Group.Id, "by", id)
	// It takes the new Group's place, and where it was working, shown
	// there before its tabs move in.
	back := d.restoreGroup(cg.Group)
	back.Order, back.LastFocusedPaneId, back.Folder = g.Order, g.LastFocusedPaneId, g.Folder
	d.persist(d.store.PutGroup(back))
	d.files.groupMoved(back)
	d.publish(&pb.StateUpdate{Groups: []*pb.Group{proto.CloneOf(back)}})
	for i, tid := range slices.Clone(g.TabIds) {
		if err := d.moveTab(tid, back.Id, i); err != nil {
			d.log.Warn("adopt closed group: move tab", "tab", tid, "err", err)
		}
	}
	delete(d.groups, id)
	delete(d.freshGroups, id)
	d.persist(d.store.DeleteGroup(id))
	d.publish(&pb.StateUpdate{DeletedGroupIds: []string{id}})
	d.dropGoneProfiles()
	return back.Id
}

// closedGroupsState adds what closed Groups are remembered to a full
// update. Callers hold d.mu.
func (d *Daemon) closedGroupsState(u *pb.StateUpdate) {
	for _, cg := range d.closedGroupsNewest() {
		u.ClosedGroups = append(u.ClosedGroups, proto.CloneOf(cg))
	}
}
