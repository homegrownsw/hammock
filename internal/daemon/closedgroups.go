package daemon

// Closed Groups: a Group you close is remembered (its name, emoji, folder
// and place, and the picture and browser logins it had here), so it can
// come back as it was, with the same id: its schedules and triggers still
// name it. Kept in the store, the newest maxClosedGroups; older ones are
// forgotten, their picture and logins with them.
//
// It comes back three ways:
//   - Reopen Group (ReopenGroup): with the tabs Reopen Closed still keeps
//     of it, else one shell in its folder.
//   - Starting an agent in its folder, when no open Group uses it.
//   - A new Group you haven't named, given an emoji or picture, whose
//     folder becomes exactly the closed one's (⌘N, then cd there): that
//     Group takes its place, its tabs moved into it (adoptClosedGroup).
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
	maxClosedGroups = 20
	closedGroupKind = "closedgroup"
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

// pruneClosedGroups forgets the oldest beyond maxClosedGroups, with their
// pictures and browser logins. Callers hold d.mu.
func (d *Daemon) pruneClosedGroups(u *pb.StateUpdate) {
	all := d.closedGroupsNewest()
	if len(all) <= maxClosedGroups {
		return
	}
	for _, cg := range all[maxClosedGroups:] {
		d.forgetClosedGroup(cg.Group.Id, u)
		_ = os.Remove(d.storedPicture(cg.Group.Id))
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

// reopenGroup is Reopen Group: closed Group id comes back with the tabs
// Reopen Closed still keeps of it, in their order, else one shell in its
// folder. Callers hold d.mu.
func (d *Daemon) reopenGroup(id string) (*pb.Group, error) {
	cg := d.closedGroups[id]
	if cg == nil {
		if g := d.groups[id]; g != nil {
			return g, nil // reopened already (twice clicked, or from another client)
		}
		return nil, errors.New("that Group isn't remembered any more")
	}
	// Its tabs as closeGroup remembered them (last tab first): reopened
	// first to last.
	var tabs []*closedTab
	for _, ct := range slices.Backward(d.closedTabs) {
		if ct.groupID == id && ct.by == "" && ct.on == "" && ct.pane == "" {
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
			return g, err // back, if empty
		}
	}
	return g, nil
}

// untouchedGroup reports whether g is one you've made but not made your
// own yet: no name, emoji or picture set here, not shared. Callers hold d.mu.
func (d *Daemon) untouchedGroup(g *pb.Group) bool {
	return g.Name == "" && g.Icon == "" && len(g.Members) == 0 && !fileIsRegular(d.storedPicture(g.Id))
}

// adoptClosedGroup brings back the closed Group whose folder untouched
// Group id now has (⌘N, then cd there), in id's place: id's tabs move into
// it and id goes. Called once id's folder is published. Callers hold d.mu.
func (d *Daemon) adoptClosedGroup(id string) {
	g := d.groups[id]
	if g == nil || !d.untouchedGroup(g) {
		return
	}
	// Not the home folder: where every new Group starts, before you cd.
	if home, _ := os.UserHomeDir(); g.Folder == "" || filepath.Clean(g.Folder) == filepath.Clean(home) {
		return
	}
	cg := d.closedGroupInFolder(g.Folder)
	if cg == nil {
		return
	}
	d.log.Info("closed group adopted", "group", cg.Group.Id, "by", id)
	// It takes the new Group's place, and where it was working.
	order, last, folder := g.Order, g.LastFocusedPaneId, g.Folder
	back := d.restoreGroup(cg.Group)
	for i, tid := range slices.Clone(g.TabIds) {
		if err := d.moveTab(tid, back.Id, i); err != nil {
			d.log.Warn("adopt closed group: move tab", "tab", tid, "err", err)
		}
	}
	delete(d.groups, id)
	d.persist(d.store.DeleteGroup(id))
	back.Order, back.LastFocusedPaneId, back.Folder = order, last, folder
	d.persist(d.store.PutGroup(back))
	d.publish(&pb.StateUpdate{Groups: []*pb.Group{proto.CloneOf(back)}, DeletedGroupIds: []string{id}})
	d.dropGoneProfiles()
}

// closedGroupsState adds what closed Groups are remembered to a full
// update. Callers hold d.mu.
func (d *Daemon) closedGroupsState(u *pb.StateUpdate) {
	for _, cg := range d.closedGroupsNewest() {
		u.ClosedGroups = append(u.ClosedGroups, proto.CloneOf(cg))
	}
}
