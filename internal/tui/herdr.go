package tui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/homegrownsw/hammock/internal/herdr"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// herdrFound says herdr has saved a workspace here, for the palette's
// Import from herdr….
func herdrFound() bool {
	_, err := os.Stat(herdr.SessionPath(herdr.Dir()))
	return err == nil
}

// herdrChoices lists herdr's saved workspaces to import, each as a Group
// (as hmk import herdr does), and all of them at once when there are several.
func (a *App) herdrChoices() *paletteList {
	l := &paletteList{placeholder: "Import from herdr: choose a workspace…"}
	plan, err := herdr.Load(herdr.Dir())
	if err != nil {
		l.placeholder = "⚠ " + err.Error()
		return l
	}
	if len(plan.Groups) == 0 {
		l.placeholder = "herdr has no saved workspaces to bring over"
		return l
	}
	if plan.Running {
		l.placeholder = "herdr is still running: quit it first, so the same agents aren't working in both"
	}
	have := map[string]bool{}
	for _, g := range a.groups {
		have[strings.ToLower(a.groupTitle(g))] = true
	}
	gl := glyph{"↓", a.th.accent, false}
	if len(plan.Groups) > 1 {
		all := plan.Groups
		l.items = append(l.items, paletteItem{id: "herdr:all", title: fmt.Sprintf("All %d Workspaces", len(all)), glyph: gl, keywords: "every",
			run: func() { a.importHerdr(all) }})
	}
	for _, g := range plan.Groups {
		g := g
		sub := []string{shortPath(g.Folder), plural(len(g.Tabs), "tab")}
		if have[strings.ToLower(g.Name)] {
			sub = append(sub, "already in Hammock")
		}
		l.items = append(l.items, paletteItem{id: "herdr:" + g.ID, title: g.Name, sub: strings.Join(sub, " · "), glyph: gl, keywords: g.Folder,
			run: func() { a.importHerdr([]herdr.Group{g}) }})
	}
	return l
}

// importHerdr makes groups as Groups, saying when it's done.
func (a *App) importHerdr(groups []herdr.Group) {
	a.flash("Importing from herdr…")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		call := func(m *pb.ClientMessage) (*pb.ServerMessage, error) { return a.c.Call(ctx, m) }
		tabs := 0
		var err error
		for _, g := range groups {
			t, _, e := herdr.Import(call, g)
			tabs += t
			if e != nil {
				err = fmt.Errorf("importing %s: %w", g.Name, e)
				break
			}
		}
		a.do(func() {
			if err != nil {
				a.flash("⚠ " + err.Error())
				return
			}
			a.flash("Imported " + plural(len(groups), "Group") + " and " + plural(tabs, "tab") + " from herdr")
		})
	}()
}
