package tui

import pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"

// Focus on a Group, as the Mac's: the sidebar shows only its tabs, under
// a banner (with Horizontal Tabs, the sidebar goes and the tab bar starts
// with it). Next and Previous Tab stay in the Group; Next and Previous
// Group, and a Group you make, move Focus there; going anywhere else (Needs
// You, the palette, a click) turns it off. Kept in tui.json.

// focusedGroup is the Group Focus shows, while it's on and the Group is here.
func (a *App) focusedGroup() *pb.Group {
	if a.prefs.FocusGroup == "" {
		return nil
	}
	return a.group(a.prefs.FocusGroup)
}

// setGroupFocus focuses a Group (selecting it, if you're elsewhere), or
// turns Focus off ("").
func (a *App) setGroupFocus(id string) {
	if id != "" && a.group(id) == nil {
		return
	}
	a.prefs.FocusGroup = id
	a.prefs.save()
	a.dirty = true
	if id != "" && a.currentGroup() != id {
		a.selectGroup(id)
	}
}

// toggleGroupFocus focuses the current Group, or turns Focus off.
func (a *App) toggleGroupFocus() {
	if a.focusedGroup() != nil {
		a.setGroupFocus("")
		return
	}
	a.setGroupFocus(a.currentGroup())
}

// focusLabel is the Group menu's and the palette's name for toggling it.
func (a *App) focusLabel(id string) string {
	if a.prefs.FocusGroup == id && a.focusedGroup() != nil {
		return "Turn Off Focus"
	}
	return "Focus on Group"
}

// carryGroupFocus: a Group you're about to make takes Focus once it's
// selected, if you're focused.
func (a *App) carryGroupFocus(id string) {
	if a.focusedGroup() != nil {
		a.focusCarry = id
	}
}

// keepGroupFocus follows the selection: to a Group you just made, Focus
// moves with it; anywhere else outside the focused Group, it turns off. A
// focused Group that's gone turns it off too.
func (a *App) keepGroupFocus() {
	f := a.prefs.FocusGroup
	if f == "" {
		return
	}
	if a.group(f) == nil {
		if len(a.groups) > 0 { // (not before the first state arrives)
			a.prefs.FocusGroup, a.focusCarry = "", ""
			a.prefs.save()
		}
		return
	}
	here := a.selGroup
	if t := a.tabs[a.selTab]; t != nil {
		here = t.GroupId
	}
	if here == "" || here == f {
		return
	}
	if here == a.focusCarry {
		a.prefs.FocusGroup = here
	} else {
		a.prefs.FocusGroup = ""
	}
	a.focusCarry = ""
	a.prefs.save()
	a.dirty = true
}

// dropHiddenGroupFocus: the computer filter hid the focused Group, so
// Focus turns off.
func (a *App) dropHiddenGroupFocus() {
	f := a.focusedGroup()
	if f == nil {
		return
	}
	for _, g := range a.shownGroups() {
		if g.Id == f.Id {
			return
		}
	}
	a.prefs.FocusGroup = ""
	a.prefs.save()
}

// focusHidesSidebar: Focus with Horizontal Tabs hides the sidebar (its
// Group headers are all it would show).
func (a *App) focusHidesSidebar() bool { return a.horizontal() && a.focusedGroup() != nil }

// drawFocusBanner draws the sidebar's top row while focused, in place of
// the Group's header: which Group, and × to turn Focus off.
func (a *App) drawFocusBanner(g *pb.Group, y, sw int) {
	th, s := a.th, a.scr
	bg := mix(th.sidebar, th.accent, 0.2)
	s.Paint(2, y, sw-4, 1, bg)
	s.Set(1, y, Cell{Ch: "▐", FG: bg, HasFG: true, BG: th.sidebar, HasBG: true})
	s.Set(sw-2, y, Cell{Ch: "▌", FG: bg, HasFG: true, BG: th.sidebar, HasBG: true})
	a.addZone(zone{r: rect{1, y, sw - 2, 1}, kind: zFocusBanner, id: g.Id, group: g.Id})
	x := 2
	x += s.Text(x, y, 2, "◉", Cell{FG: th.accent, HasFG: true, BG: bg, HasBG: true, Bold: true}) + 1
	label := truncate("Focused on "+a.groupTitle(g), sw-x-5)
	s.Text(x, y, sw-x-5, label, Cell{FG: th.fg, HasFG: true, BG: bg, HasBG: true, Bold: true})
	a.drawFocusOff(g, sw-4, y, bg)
}

// drawFocusPill draws Focus's start of the Horizontal Tabs bar (the
// sidebar's hidden): the Group's name and ×. Returns its width.
func (a *App) drawFocusPill(g *pb.Group, x, y, maxW int) int {
	th, s := a.th, a.scr
	bg := mix(th.sidebar, th.accent, 0.2)
	name := truncate(a.groupTitle(g), max(4, min(24, maxW/3)))
	w := textWidth(name) + 7 // " ◉ name × "
	s.Fill(x, y, w, 1, Cell{BG: bg, HasBG: true})
	a.addZone(zone{r: rect{x, y, w, 1}, kind: zFocusBanner, id: g.Id, group: g.Id})
	s.Text(x+1, y, 1, "◉", Cell{FG: th.accent, HasFG: true, BG: bg, HasBG: true, Bold: true})
	s.Text(x+3, y, textWidth(name), name, Cell{FG: th.fg, HasFG: true, BG: bg, HasBG: true, Bold: true})
	a.drawFocusOff(g, x+w-3, y, bg)
	return w
}

// drawFocusOff draws the × that turns Focus off.
func (a *App) drawFocusOff(g *pb.Group, x, y int, bg RGB) {
	th := a.th
	if a.hovered(zFocusOff, g.Id) {
		bg = mix(bg, th.hover, 1)
	}
	a.scr.Text(x, y, 2, " ×", Cell{FG: th.dim, HasFG: true, BG: bg, HasBG: true})
	a.addZone(zone{r: rect{x, y, 2, 1}, kind: zFocusOff, id: g.Id})
}
