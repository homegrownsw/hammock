package tui

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// Closed Groups (the daemon's closedgroups.go): Groups closed on this
// computer that can come back as they were, listed newest first in the
// palette and the Groups' menu.

// applyClosedGroups takes a state update's closed Groups.
func (a *App) applyClosedGroups(u *pb.StateUpdate) {
	if !u.Full && len(u.ClosedGroups)+len(u.ForgottenClosedGroupIds) == 0 {
		return
	}
	if u.Full {
		a.closedGroups = nil
	}
	changed := map[string]bool{}
	for _, cg := range u.ClosedGroups {
		changed[cg.Group.GetId()] = true
	}
	for _, id := range u.ForgottenClosedGroupIds {
		changed[id] = true
	}
	a.closedGroups = slices.DeleteFunc(a.closedGroups, func(cg *pb.ClosedGroup) bool { return changed[cg.Group.GetId()] })
	for _, cg := range u.ClosedGroups {
		if cg.Group != nil {
			a.closedGroups = append(a.closedGroups, cg)
		}
	}
	slices.SortFunc(a.closedGroups, func(x, y *pb.ClosedGroup) int {
		return cmp.Or(cmp.Compare(y.ClosedUnixMs, x.ClosedUnixMs), cmp.Compare(x.Group.Id, y.Group.Id))
	})
}

// closedGroupTitle is how a closed Group is listed: its emoji and name,
// else its folder's name.
func closedGroupTitle(g *pb.Group) string {
	name := g.Name
	if name == "" && g.Folder != "" {
		name = filepath.Base(g.Folder)
	}
	return strings.TrimSpace(g.Icon + " " + cmp.Or(name, "Group"))
}

// reopenGroup brings closed Group id back and shows it.
func (a *App) reopenGroup(id string) {
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_ReopenGroup{ReopenGroup: &pb.ReopenGroup{GroupId: id}}}, func(r *pb.ServerMessage) {
		if g := client.CreatedID(r); g != "" {
			a.selectGroup(g)
		}
	})
}

// reopenGroupsShown is how many closed Groups the Groups' menu lists; the
// palette has them all.
const reopenGroupsShown = 15

// reopenGroupItems is a menu item per closed Group, the newest
// reopenGroupsShown.
func (a *App) reopenGroupItems() []menuItem {
	var items []menuItem
	for _, cg := range a.closedGroups[:min(len(a.closedGroups), reopenGroupsShown)] {
		id := cg.Group.Id
		items = append(items, menuItem{label: "Reopen “" + truncate(closedGroupTitle(cg.Group), 40) + "”", run: func() { a.reopenGroup(id) }})
	}
	return items
}
