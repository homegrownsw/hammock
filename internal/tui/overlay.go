package tui

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/homegrownsw/hammock/internal/acknowledgements"
	"github.com/homegrownsw/hammock/internal/agents"
	"github.com/homegrownsw/hammock/internal/hammockconfig"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

var bgctx = context.Background()

// overlay is something drawn over everything else that takes the keyboard
// and mouse while it's open: a menu, the palette or a dialog.
type overlay interface {
	draw(a *App)
	key(a *App, ks []key)
	mouse(a *App, m mouseEv)
}

func (a *App) closeOverlay() {
	a.overlay, a.under = nil, nil
	a.dirty = true
}

// dimBehind fades everything already drawn toward the background, as a
// sheet's scrim does.
func (a *App) dimBehind(amount float64) {
	a.dimRect(rect{0, 0, a.scr.W, a.scr.H}, amount)
}

// dimRect fades what's already drawn in r toward the background.
func (a *App) dimRect(r rect, amount float64) {
	if amount <= 0 {
		return
	}
	target := mix(a.th.bg, RGB{0, 0, 0}, 0.25)
	if !a.th.dark {
		target = mix(a.th.bg, RGB{0, 0, 0}, 0.12)
	}
	// A screen has few colours, and a blend costs far more than looking one up.
	fades := [2]map[RGB]RGB{{}, {}}
	fade := func(i int, c RGB, t float64) RGB {
		to, ok := fades[i][c]
		if !ok {
			to = mix(c, target, t)
			fades[i][c] = to
		}
		return to
	}
	s := a.scr
	for y := max(r.y, 0); y < min(r.y+r.h, s.H); y++ {
		for x := max(r.x, 0); x < min(r.x+r.w, s.W); x++ {
			c := &s.cells[y*s.W+x]
			fg, bg := a.th.fg, a.th.bg
			if c.HasFG {
				fg = c.FG
			}
			if c.HasBG {
				bg = c.BG
			}
			c.FG, c.HasFG = fade(0, fg, 0.55*amount), true
			c.BG, c.HasBG = fade(1, bg, 0.6*amount), true
		}
	}
}

// box draws a rounded panel and returns its inner rect.
func (a *App) box(r rect, bg, border RGB) rect {
	s := a.scr
	s.Fill(r.x, r.y, r.w, r.h, Cell{BG: bg, HasBG: true})
	bc := Cell{FG: border, HasFG: true, BG: bg, HasBG: true}
	for x := r.x + 1; x < r.x+r.w-1; x++ {
		s.Set(x, r.y, withCh(bc, "─"))
		s.Set(x, r.y+r.h-1, withCh(bc, "─"))
	}
	for y := r.y + 1; y < r.y+r.h-1; y++ {
		s.Set(r.x, y, withCh(bc, "│"))
		s.Set(r.x+r.w-1, y, withCh(bc, "│"))
	}
	s.Set(r.x, r.y, withCh(bc, "╭"))
	s.Set(r.x+r.w-1, r.y, withCh(bc, "╮"))
	s.Set(r.x, r.y+r.h-1, withCh(bc, "╰"))
	s.Set(r.x+r.w-1, r.y+r.h-1, withCh(bc, "╯"))
	// A soft shadow to the right and below.
	sh := mix(a.th.bg, RGB{0, 0, 0}, 0.35)
	for y := r.y + 1; y <= r.y+r.h; y++ {
		if c := s.Get(r.x+r.w, y); true {
			c.BG, c.HasBG = mix(bgOf(c, a.th.bg), sh, 0.5), true
			s.Set(r.x+r.w, y, c)
		}
	}
	for x := r.x + 1; x <= r.x+r.w; x++ {
		c := s.Get(x, r.y+r.h)
		c.BG, c.HasBG = mix(bgOf(c, a.th.bg), sh, 0.5), true
		s.Set(x, r.y+r.h, c)
	}
	return rect{r.x + 1, r.y + 1, r.w - 2, r.h - 2}
}

func withCh(c Cell, ch string) Cell { c.Ch = ch; return c }

func bgOf(c Cell, def RGB) RGB {
	if c.HasBG {
		return c.BG
	}
	return def
}

// ---------- menus ----------

type menuItem struct {
	label, hint string
	sep         bool
	disabled    bool
	danger      bool
	hidden      bool   // left out (an item only some menus have: New Claude Code Tab)
	id          string // in the palette, for an item shared with it
	run         func()
}

type menu struct {
	x, y  int
	items []menuItem
	sel   int
	top   int // the first item shown, when there are more than fit (scrolled)
	open  *spring
	back  func() // on Esc or a click outside: what it came from (nil: nothing)
}

func (a *App) openMenu(x, y int, items []menuItem) { a.openMenuBack(x, y, items, nil) }

// openMenuBack opens a menu that goes back to where it came from (back)
// on Esc or a click outside it, as a submenu or a choice in an editor does.
// The first item that can be chosen starts selected, for the keyboard.
func (a *App) openMenuBack(x, y int, items []menuItem, back func()) {
	items = slices.DeleteFunc(withoutToolsOff(items), func(it menuItem) bool { return it.hidden })
	m := &menu{x: x, y: y, items: items, sel: -1, open: newSpring(gentle), back: back}
	if back != nil {
		m.move(1)
		m.reveal(a)
	}
	m.open.from(0)
	m.open.to(1)
	a.overlay = m
}

// dismiss closes the menu without choosing, going back if it came from somewhere.
func (m *menu) dismiss(a *App) {
	a.closeOverlay()
	if m.back != nil {
		m.back()
	}
}

func (m *menu) size() (int, int) {
	w := 0
	for _, it := range m.items {
		w = max(w, textWidth(it.label)+textWidth(it.hint)+6)
	}
	return max(w, 18), len(m.items) + 2
}

func (m *menu) frame(a *App) rect {
	w, h := m.size()
	h = min(h, max(3, a.h)) // taller than the screen: it scrolls
	x := min(m.x, a.w-w-1)
	y := m.y
	if y+h > a.h {
		y = max(0, m.y-h+1)
	}
	return rect{max(0, x), y, w, h}
}

// rows is how many items show at once.
func (m *menu) rows(a *App) int { return max(1, m.frame(a).h-2) }

// scroll moves the items shown by d, within the list.
func (m *menu) scroll(a *App, d int) {
	m.top = max(0, min(m.top+d, len(m.items)-m.rows(a)))
}

// reveal scrolls so the selected item shows.
func (m *menu) reveal(a *App) {
	if m.sel < 0 {
		return
	}
	if n := m.rows(a); m.sel >= m.top+n {
		m.top = m.sel - n + 1
	} else if m.sel < m.top {
		m.top = m.sel
	}
}

func (m *menu) draw(a *App) {
	moving := m.open.step()
	if moving {
		a.dirty = true
	}
	t := clamp01(m.open.pos)
	r := m.frame(a)
	// Opens downward from the click: the panel unrolls.
	shown := max(2, int(math.Round(float64(r.h)*t)))
	r.h = min(r.h, shown)
	bg := mix(a.th.bg, a.th.menu, t)
	inner := a.box(r, bg, mix(bg, a.th.border, t))
	m.top = max(0, min(m.top, len(m.items)-m.rows(a)))
	for i, it := range m.items {
		if i < m.top {
			continue
		}
		y := inner.y + i - m.top
		if y >= inner.y+inner.h {
			break
		}
		if it.sep {
			for x := inner.x; x < inner.x+inner.w; x++ {
				a.scr.Set(x, y, Cell{Ch: "─", FG: a.th.border, HasFG: true, BG: bg, HasBG: true})
			}
			continue
		}
		rowBG := bg
		if i == m.sel {
			rowBG = a.th.menuSel // highlights follow the pointer at once, as in macOS menus
		}
		a.scr.Paint(inner.x, y, inner.w, 1, rowBG)
		fg := mix(bg, a.th.fg, t)
		switch {
		case it.disabled:
			fg = a.th.faint
		case i == m.sel:
			fg = RGB{255, 255, 255}
		case it.danger:
			fg = a.th.red
		}
		a.scr.Text(inner.x+1, y, inner.w-2, it.label, Cell{FG: fg, HasFG: true, BG: rowBG, HasBG: true})
		if it.hint != "" {
			hc := a.th.dim
			if i == m.sel {
				hc = mix(RGB{255, 255, 255}, rowBG, 0.3)
			}
			a.scr.TextRight(inner.x+1, y, inner.w-2, it.hint, Cell{FG: hc, HasFG: true, BG: rowBG, HasBG: true})
		}
	}
}

func (m *menu) move(d int) {
	n := len(m.items)
	for range n {
		m.sel = (m.sel + d + n) % n
		if !m.items[m.sel].sep && !m.items[m.sel].disabled {
			return
		}
	}
}

func (m *menu) choose(a *App) {
	if m.sel < 0 || m.sel >= len(m.items) || m.items[m.sel].sep || m.items[m.sel].disabled {
		return
	}
	run := m.items[m.sel].run
	a.closeOverlay()
	if run != nil {
		run()
	}
}

func (m *menu) key(a *App, ks []key) {
	for _, k := range ks {
		switch k.name {
		case "esc":
			m.dismiss(a)
			return
		case "left":
			if m.back != nil { // out of a submenu, as ← does in a menu bar's
				m.dismiss(a)
				return
			}
		case "up", "shift-tab":
			m.move(-1)
			m.reveal(a)
		case "down", "tab":
			m.move(1)
			m.reveal(a)
		case "pgup":
			m.scroll(a, -m.rows(a))
		case "pgdown":
			m.scroll(a, m.rows(a))
		case "enter":
			m.choose(a)
			return
		case "right":
			if m.back != nil && m.sel >= 0 && strings.HasSuffix(m.items[m.sel].hint, "›") {
				m.choose(a) // into a submenu
				return
			}
		}
	}
}

func (m *menu) mouse(a *App, ev mouseEv) {
	r := m.frame(a)
	inner := rect{r.x + 1, r.y + 1, r.w - 2, r.h - 2}
	if ev.wheel != 0 && r.contains(ev.x, ev.y) {
		m.scroll(a, ev.wheel)
		return
	}
	if inner.contains(ev.x, ev.y) {
		i := ev.y - inner.y + m.top
		if i >= len(m.items) {
			return
		}
		if !m.items[i].sep && !m.items[i].disabled {
			m.sel = i
		}
		if ev.release && ev.button == 0 || ev.press && ev.button == 2 {
			m.choose(a)
		} else if ev.release && ev.button == 2 && m.sel == i {
			m.choose(a)
		}
		return
	}
	if !r.contains(ev.x, ev.y) {
		m.sel = -1
		if ev.press {
			m.dismiss(a)
		}
	}
}

// The menus themselves.

func (a *App) tabMenu(id string, x, y int) {
	t := a.tabs[id]
	if t == nil {
		return
	}
	items := []menuItem{
		{label: "Rename Tab…", hint: "⌃B ,", run: func() {
			a.openPrompt("Rename Tab", "Name", t.Name, func(v string) { a.renameTab(t.Id, v) })
		}},
		{label: "New Tab", hint: "⌃B c", run: func() { a.newTab(t.GroupId, "") }},
		{label: "New Browser Tab…", hint: "⌃B b", run: func() {
			a.openPrompt("New Browser Tab", "Address", "", func(v string) {
				if v != "" {
					a.newTab(t.GroupId, v)
				}
			})
		}},
		{label: defaultAgentTitle(a.defaultAgentIn(t.GroupId), ""), run: func() { a.startDefaultAgent(t.GroupId) }, hidden: a.defaultAgentIn(t.GroupId) == ""},
		{label: "New Agent Tab…", run: func() { a.openStartAgent(t.GroupId) }},
		{label: "New Log Tab…", run: func() {
			a.openPrompt("New Log Tab", logPromptHint, "", func(v string) { a.openLog(t.GroupId, "", v) })
		}},
		{label: "New Editor Tab", hint: "⌃B E", run: func() { a.openEditor(t.GroupId, "", false) }},
		{label: "Quick Open…", hint: "⌃B e", run: a.openQuickOpen},
	}
	if mark := a.unreadItems(a.markableIn(t)); len(mark) > 0 {
		items = append(append(append(items, menuItem{sep: true}), mark...), menuItem{sep: true})
	}
	if canSchedule(a.group(t.GroupId)) {
		items = append(items, menuItem{label: "Automate This…", run: func() { a.scheduleThis(t) }})
	}
	if sc := a.runSchedule(a.panes[t.FocusedPaneId]); sc != nil {
		items = append(items, menuItem{label: "Edit Automation…", run: func() { a.openScheduleEditor(sc, nil) }})
	}
	if git := a.gitItems(t); len(git) > 0 {
		items = append(items, menuItem{sep: true})
		items = append(items, git...)
	}
	var moves []menuItem
	for _, sp := range a.groups {
		if sp.Id != t.GroupId {
			sp := sp
			moves = append(moves, menuItem{label: "Move to " + iconTitle(sp, a.groupTitle(sp)), run: func() { a.moveTab(t.Id, sp.Id, len(sp.TabIds)) }})
		}
	}
	if len(moves) > 0 {
		items = append(items, menuItem{sep: true})
		items = append(items, moves...)
	}
	var merges []menuItem
	if sp := a.group(t.GroupId); sp != nil {
		for _, oid := range sp.TabIds {
			if o := a.tabs[oid]; o != nil && oid != t.Id {
				merges = append(merges, menuItem{label: "Merge into " + a.tabTitle(o), run: func() { a.mergeTab(t.Id, o) }})
			}
		}
	}
	if len(merges) > 0 {
		items = append(items, menuItem{sep: true})
		items = append(items, merges...)
	}
	items = append(items, menuItem{sep: true})
	if a.canRemoveWorktree(t) {
		items = append(items, menuItem{label: "Remove Worktree…", danger: true, run: func() { a.removeWorktree(t) }})
	}
	items = append(items, menuItem{label: "Close Tab", danger: true, run: func() { a.closeTab(t.Id) }})
	a.openMenu(x, y, items)
}

// gitItems are what a tab's branch and pull request offer.
func (a *App) gitItems(t *pb.Tab) []menuItem {
	var out []menuItem
	if u := t.GetGit().GetPr().GetUrl(); u != "" {
		out = append(out, menuItem{label: "Open Pull Request", run: func() { a.openLink(u) }},
			menuItem{label: "Copy Pull Request Link", run: func() { a.copyText(u) }})
	}
	if b := t.GetGit().GetBranch(); b != "" {
		out = append(out, menuItem{label: "Copy Branch Name", run: func() { a.copyText(b) }})
	}
	return out
}

func iconTitle(sp *pb.Group, title string) string {
	if sp.Icon != "" {
		return sp.Icon + " " + title
	}
	return title
}

func (a *App) groupMenu(id string, x, y int) {
	sp := a.group(id)
	if sp == nil {
		return
	}
	collapse := "Collapse"
	if a.prefs.Collapsed[id] {
		collapse = "Expand"
	}
	items := []menuItem{
		{label: "Configure Group…", hint: "⌃B .", run: func() { a.openConfigureGroup(sp) }},
		{label: "New Tab", run: func() { a.newTab(id, "") }},
		{label: "New Editor Tab", run: func() { a.openEditor(id, "", false) }},
		{label: "Resume Session…", run: func() { a.openSessionFinderIn(id) }},
		{label: defaultAgentTitle(a.defaultAgentIn(id), ""), run: func() { a.startDefaultAgent(id) }, hidden: a.defaultAgentIn(id) == ""},
		{label: "New Agent Tab…", run: func() { a.openStartAgent(id) }},
	}
	if canSchedule(sp) {
		items = append(items, menuItem{label: "New Automation…", run: func() { a.openNewSchedule(id, "", "claude") }})
	}
	if a.canReveal(sp) {
		items = append(items, menuItem{label: "Reveal in Finder", run: func() { a.revealInFinder(a.groupFolder(sp)) }})
	}
	i := slices.Index(a.groups, sp)
	items = append(items, []menuItem{
		{label: a.focusLabel(id), hint: "⌃B g", run: func() {
			if a.prefs.FocusGroup == id {
				a.setGroupFocus("")
			} else {
				a.setGroupFocus(id)
			}
		}},
		{label: collapse, hidden: a.focusedGroup() != nil, run: func() { a.toggleGroup(id) }},
		{label: "Move Up", disabled: i <= 0, run: func() { a.moveGroup(id, i-1) }},
		{label: "Move Down", disabled: i < 0 || i >= len(a.groups)-1, run: func() { a.moveGroup(id, i+1) }},
		{sep: true},
		{label: "New Group", hint: "⌃B S", run: a.newGroup},
		{label: "New Group in Directory…", run: a.openNewGroupInFolder},
	}...)
	if reopen := a.reopenGroupItems(); len(reopen) > 0 {
		items = append(append(items, menuItem{sep: true}), reopen...)
	}
	switch {
	case a.sharedWithMe(sp):
		items = append(items, menuItem{sep: true}, menuItem{label: "Leave Group", danger: true, run: func() { a.leaveGroup(id) }})
	case a.ownGroup(sp):
		items = append(items, menuItem{sep: true}, menuItem{label: "Close Group", danger: true, run: func() { a.closeGroup(id) }})
	}
	a.openMenu(x, y, items)
}

func (a *App) paneMenu(id string, x, y int) {
	p := a.panes[id]
	if p == nil {
		return
	}
	var items []menuItem
	if a.sel != nil && a.sel.pane == id {
		items = append(items, menuItem{label: "Copy", run: func() { a.copyText(a.selectionText()) }}, menuItem{sep: true})
	}
	if p.Agent != nil && p.Agent.Harness != "" {
		if cur := agents.Get(p.Agent.Harness); cur != nil && cur.CanSwitch() {
			// Claude last, as it always was here and is in the apps.
			order := slices.Clone(agents.All)
			slices.SortStableFunc(order, func(x, y *agents.Agent) int {
				switch {
				case x.ID == y.ID || (x.ID != "claude" && y.ID != "claude"):
					return 0
				case x.ID == "claude":
					return 1
				}
				return -1
			})
			for _, ag := range order {
				if ag.CanSwitch() {
					target := ag.ID
					items = append(items, menuItem{label: "Continue in " + ag.Short, disabled: p.Agent.Harness == target, run: func() { a.switchAgent(id, target) }})
				}
			}
		}
		if u := p.Agent.SessionUrl; u != "" {
			items = append(items, menuItem{label: "Copy Session Link", run: func() { a.copyText(u) }})
		}
		if p.Agent.LimitResume != nil {
			items = append(items, menuItem{label: "Don't Continue When Limit Resets", run: func() { a.cancelLimitResume(id) }})
		}
		if p.Asleep {
			items = append(items, menuItem{label: "Wake Agent", run: func() { a.sleepPane(id, true) }})
		} else if canSleep(p) {
			items = append(items, menuItem{label: "Put Agent to Sleep", run: func() { a.sleepPane(id, false) }},
				menuItem{label: "Restart Agent", run: func() { a.restartAgent(id) }})
		}
		items = append(items,
			menuItem{label: "Interrupt Agent", run: func() { a.sendTo(id, []byte{0x1b}) }},
			menuItem{sep: true})
	}
	if mark := a.unreadItems(id); len(mark) > 0 {
		items = append(append(items, mark...), menuItem{sep: true})
	}
	if canRunAgain(p) {
		label := "Run Again"
		if resumesWhenRunAgain(p) {
			label = "Resume Agent"
		}
		items = append(items, menuItem{label: label, hint: "↩", run: func() { a.restartPane(id) }}, menuItem{sep: true})
	}
	if p.Kind == pb.PaneKind_PANE_KIND_BROWSER {
		items = append(items, menuItem{label: "Open in Browser", run: func() { a.openLink(p.Url) }}, menuItem{sep: true})
	}
	if p.Kind == pb.PaneKind_PANE_KIND_SIMULATOR {
		items = append(append(items, a.simItems(id)...), menuItem{sep: true})
	}
	if isEditor(p) {
		items = append(append(items, a.editorItems(id)...), menuItem{sep: true})
	}
	if path := a.pathItems(id); len(path) > 0 {
		items = append(append(items, path...), menuItem{sep: true})
	}
	items = append(items,
		menuItem{label: "Split Right", hint: "⌃B %", run: func() { a.split(id, pb.Split_DIRECTION_HORIZONTAL, "") }},
		menuItem{label: "Split Down", hint: "⌃B \"", run: func() { a.split(id, pb.Split_DIRECTION_VERTICAL, "") }},
		menuItem{label: "Split Right with " + agentName(a.defaultAgentIn(a.groupOfPane(id))), run: func() { a.startAgentBeside(id, pb.Split_DIRECTION_HORIZONTAL, "", "", "") },
			hidden: a.defaultAgentIn(a.groupOfPane(id)) == ""},
		menuItem{label: "Split Right with Agent…", run: func() { a.openStartAgentBeside(id, pb.Split_DIRECTION_HORIZONTAL) }},
		menuItem{label: "Split Left", run: func() { a.splitAt(id, pb.Split_DIRECTION_HORIZONTAL, "", true) }},
		menuItem{label: "Split Up", run: func() { a.splitAt(id, pb.Split_DIRECTION_VERTICAL, "", true) }},
		menuItem{label: "Split Right with Browser…", run: func() {
			a.openPrompt("Split Right with Browser", "Address", "", func(v string) {
				if v != "" {
					a.split(id, pb.Split_DIRECTION_HORIZONTAL, v)
				}
			})
		}},
		menuItem{label: "Split Right with Log…", run: func() {
			a.openPrompt("Split Right with Log", logPromptHint, "", func(v string) { a.openLog("", id, v) })
		}},
		menuItem{label: "Split Right with Editor", run: func() { a.splitEditor(id, pb.Split_DIRECTION_HORIZONTAL) }},
		menuItem{label: "Split Down with Editor", run: func() { a.splitEditor(id, pb.Split_DIRECTION_VERTICAL) }},
		menuItem{sep: true})
	items = append(items, a.floatMenuItems(id)...)
	items = append(items,
		menuItem{sep: true},
		menuItem{label: "Rotate Split", hint: "⌃B r", disabled: !a.canRotateSplit(id), run: func() { a.rotateSplit(id) }},
		menuItem{label: "Move to New Tab", disabled: a.paneCount(p.TabId) < 2, run: func() { a.breakOut(id) }},
		menuItem{label: "Rename Pane…", run: func() { a.promptRenamePane(id) }},
		menuItem{label: "Close Pane", hint: "⌃B x", danger: true, run: func() { a.closePane(id) }},
	)
	a.openMenu(x, y, items)
}

func (a *App) grantMenu(id string, x, y int) {
	for _, g := range a.grants {
		if g.Id == id {
			g := g
			// What's asked, in Hammock's words, then the agent's own.
			var about []menuItem
			if g.Action == "schedule" || g.Person {
				// A schedule: all of what you'd allow, wrapped.
				for _, line := range wrapWords(grantText(g), 60, 1<<20) { // all of it: the menu scrolls
					about = append(about, menuItem{label: line, disabled: true})
				}
				about = append(about, grantDetailItems(g)...)
			} else {
				about = append(about, menuItem{label: truncate(grantText(g), 60), disabled: true})
			}
			if g.Headline != "" && g.Description != "" {
				about = append(about, menuItem{label: truncate("The agent says: “"+g.Description+"”", 60), disabled: true})
			}
			if g.Person {
				// What only you may do: answered in the app or on your
				// phone, never from a terminal (the daemon refuses it).
				about = append(about, menuItem{label: truncate(g.Origin, 60), disabled: true}, menuItem{sep: true},
					menuItem{label: "Allow or deny it in the Hammock app or on your phone", disabled: true})
				a.openMenu(x, y, about)
				return
			}
			if len(g.Minutes) > 0 {
				// A timed one (an agent asking to use a real device): how long.
				items := append(about, menuItem{sep: true})
				for i, m := range g.Minutes {
					m, hint := m, ""
					if i == 0 {
						hint = "⌃B y"
					}
					items = append(items, menuItem{label: "Allow for " + minutesText(m), hint: hint,
						run: func() { a.respondGrantFor(g, pb.RespondGrant_DECISION_ALLOW_ONCE, m) }})
				}
				a.openMenu(x, y, append(items, menuItem{sep: true},
					menuItem{label: "Deny", hint: "⌃B N", danger: true, run: func() { a.respondGrant(g, pb.RespondGrant_DECISION_DENY) }}))
				return
			}
			a.openMenu(x, y, append(append(about, menuItem{sep: true}), []menuItem{
				{label: "Allow Once", hint: "⌃B y", run: func() { a.respondGrant(g, pb.RespondGrant_DECISION_ALLOW_ONCE) }},
				{label: "Always Allow in This Group", hint: "⌃B Y", run: func() { a.respondGrant(g, pb.RespondGrant_DECISION_ALLOW_GROUP) }},
				{sep: true},
				{label: "Deny", hint: "⌃B N", danger: true, run: func() { a.respondGrant(g, pb.RespondGrant_DECISION_DENY) }},
			}...))
		}
	}
}

// ---------- palette ----------

type paletteItem struct {
	id, title, sub, hint string
	glyph                glyph
	keywords             string
	run                  func()
}

type palette struct {
	query string
	sel   int
	open  *spring
	items []paletteItem
	needs bool         // only what needs you (Needs You's "+N more")
	list  *paletteList // a list that follows a command, in place of the palette's
}

// paletteList is a choice that follows a command, shown in the palette
// (New Diff Tab…: what it compares). Esc goes back to back, or to the
// palette when there's none.
type paletteList struct {
	placeholder string
	items       []paletteItem
	back        *paletteList
	cancel      func() // Esc with no back, or a click outside: what it came from (an editor)
}

func (a *App) openPalette() {
	p := &palette{open: newSpring(gentle)}
	p.open.from(0)
	p.open.to(1)
	a.overlay = p
}

// openPaletteList shows l in the palette, already open: it follows a row
// chosen there.
func (a *App) openPaletteList(l *paletteList) {
	p := &palette{open: newSpring(gentle), list: l}
	p.open.from(1)
	p.open.to(1)
	a.overlay = p
	a.dirty = true
}

func (a *App) paletteItems() []paletteItem {
	var out []paletteItem
	tabs := a.paletteOrder(a.orderedTabs())
	for _, id := range tabs {
		t := a.tabs[id]
		if t == nil {
			continue
		}
		g, _ := a.tabGlyph(t)
		sub := ""
		if sp := a.group(t.GroupId); sp != nil {
			sub = iconTitle(sp, a.groupTitle(sp))
		}
		if p := a.panes[t.FocusedPaneId]; p != nil {
			if p.Kind == pb.PaneKind_PANE_KIND_BROWSER {
				sub += " · " + p.Url
			} else if p.Cwd != "" {
				sub += " · " + shortPath(p.Cwd)
			}
		}
		out = append(out, paletteItem{id: "tab:" + id, title: a.tabTitle(t), sub: sub, glyph: g, hint: a.tabDetail(t), run: func() { a.selectTab(id) }})
	}
	for _, sp := range a.groups {
		sp := sp
		out = append(out, paletteItem{id: "group:" + sp.Id, title: iconTitle(sp, a.groupTitle(sp)), sub: "Group", glyph: glyph{"◆", a.th.accent, false}, run: func() {
			a.selectGroup(sp.Id) // its tab you were last on, or the empty Group itself
		}})
	}
	act := func(id, title, hint, kw string, run func()) {
		if k := paletteTool(id); k != "" && toolOff(k) {
			return // turned off in Settings
		}
		out = append(out, paletteItem{id: "action:" + id, title: title, sub: "Command", hint: hint, keywords: kw, glyph: glyph{"›", a.th.dim, false}, run: run})
	}
	act("new-tab", "New Tab", "⌃B c", "create", func() { a.newTab("", "") })
	act("new-browser", "New Browser Tab…", "⌃B b", "web url", func() {
		a.openPrompt("New Browser Tab", "Address", "", func(v string) {
			if v != "" {
				a.newTab("", v)
			}
		})
	})
	if g := a.group(a.currentGroup()); g != nil && g.HostUserId == "" {
		act("clear-browsing-data", "Clear Browsing Data…", "", "history cookies cache site data logins sign out forget privacy reset browser web", func() {
			a.confirmClearBrowsingData(g)
		})
	}
	if h := a.defaultAgentIn(a.currentGroup()); h != "" {
		act("new-default-agent", defaultAgentTitle(h, ""), "", "start agent session launch default quick "+h, func() { a.startDefaultAgent("") })
	}
	act("new-agent", "New Agent Tab…", "", "start claude codex agent session launch", func() { a.openStartAgent("") })
	act("new-log", "New Log Tab…", "", "console logs logcat tail file stream", func() {
		a.openPrompt("New Log Tab", logPromptHint, "", func(v string) { a.openLog("", "", v) })
	})
	act("quick-open", "Quick Open…", "⌃B e", "open file find edit editor text code", a.openQuickOpen)
	act("new-editor", "New Editor Tab", "⌃B E", "edit editor text file untitled create code", func() { a.openEditor("", "", false) })
	act("review-changes", "Review Changes", "", "diff git review pull request branch commit uncommitted", a.reviewChanges)
	act("review-uncommitted", "Review Uncommitted Changes", "", "diff git review working tree staged", func() { a.review(reviewUncommitted) })
	act("review-branch", "Review This Branch", "", "diff git review pull request base main", func() { a.review(reviewBranch) })
	act("review-last-commit", "Review the Last Commit", "", "diff git review head commit", func() { a.review(reviewLastCommit) })
	act("new-diff-tab", "New Diff Tab…", "", "diff git review compare branch commit range uncommitted choose", func() { a.openPaletteList(a.diffChoices("")) })
	act("new-group", "New Group", "⌃B S", "create", a.newGroup)
	act("new-group-in-directory", "New Group in Directory…", "", "create folder project open path", a.openNewGroupInFolder)
	if herdrFound() {
		act("import-herdr", "Import from herdr…", "", "herdr bring workspace move switch migrate", func() { a.openPaletteList(a.herdrChoices()) })
	}
	if g := a.group(a.currentGroup()); g != nil {
		if a.focusedGroup() != nil {
			act("group-unfocus", "Turn Off Focus", "⌃B g", "focus show all every group unfocus exit leave", func() { a.setGroupFocus("") })
		} else {
			act("group-focus", "Focus on “"+truncate(a.groupTitle(g), 40)+"”", "⌃B g", "focus only one group hide other groups distraction concentrate", func() { a.setGroupFocus(g.Id) })
		}
	}
	if len(a.shownGroups()) > 1 {
		act("next-group", "Next Group", "", "switch cycle go", func() { a.cycleGroup(1) })
		act("previous-group", "Previous Group", "", "switch cycle go back", func() { a.cycleGroup(-1) })
	}
	a.computerItems(act)
	act("reopen-closed", "Reopen Closed Tab or Pane", "⌃B T", "undo close restore", a.reopenClosed)
	for _, cg := range a.closedGroups {
		id, g := cg.Group.Id, cg.Group
		act("reopen-group:"+id, "Reopen “"+truncate(closedGroupTitle(g), 40)+"”", "", "closed group reopen restore bring back "+g.Folder, func() { a.reopenGroup(id) })
	}
	if len(a.needsYouPanes()) > 0 {
		act("next-needs-you", "Next Agent That Needs You", "⌃B a", "needs you waiting attention question permission jump go agent queue", func() { a.revealNeedingYou(1) })
		act("previous-needs-you", "Previous Agent That Needs You", "⌃B A", "needs you waiting attention question permission jump go back agent queue", func() { a.revealNeedingYou(-1) })
	}
	act("find-session", "Resume Session…", "⌃B O", "find session resume claude codex agent conversation history search", func() { a.openSessionFinder("") })
	act("schedules", "Automations", "⌃B @", "schedule scheduled tasks cron routine recurring timer automation triggers runs", func() { a.openSchedules("") })
	act("new-schedule", "New Automation…", "", "schedule scheduled task cron routine recurring timer automation trigger claude codex command every day weekdays", func() {
		a.openNewSchedule(a.currentGroup(), "", "claude")
	})
	if len(a.schedules) > 0 {
		act("edit-schedule", "Edit Automation…", "", "schedule scheduled task automation change triggers when only if prompt options", a.openEditAutomation)
	}
	if sc := a.runSchedule(a.panes[a.focus]); sc != nil {
		act("edit-this-schedule", "Edit “"+truncate(sc.Name, 40)+"”", "", "automation schedule run change triggers this", func() { a.openScheduleEditor(sc, nil) })
	}
	// Only the sessions in the folders open in the Group you're in (yours,
	// here or on a linked computer; not one shared with you).
	if g := a.group(a.currentGroup()); g != nil && (g.HostUserId == "" || a.computerOf(g) != nil) {
		id := g.Id
		act("find-session-in-group", "Resume Session from This Group…", "", "find session resume claude codex agent conversation history group folder "+g.Name, func() { a.openSessionFinderIn(id) })
	}
	if a.focus != "" {
		f := a.focus
		act("split-right", "Split Right", "⌃B %", "pane", func() { a.split(f, pb.Split_DIRECTION_HORIZONTAL, "") })
		act("split-down", "Split Down", "⌃B \"", "pane", func() { a.split(f, pb.Split_DIRECTION_VERTICAL, "") })
		for _, s := range []struct {
			word string
			dir  pb.Split_Direction
		}{{"Right", pb.Split_DIRECTION_HORIZONTAL}, {"Down", pb.Split_DIRECTION_VERTICAL}} {
			if h := a.defaultAgentIn(a.groupOfPane(f)); h != "" {
				act("split-default-agent-"+strings.ToLower(s.word), "Split "+s.word+" with "+agentName(h), "", "pane agent default quick "+h, func() { a.startAgentBeside(f, s.dir, "", "", "") })
			}
			act("split-agent-"+strings.ToLower(s.word), "Split "+s.word+" with Agent…", "", "pane agent claude codex start", func() { a.openStartAgentBeside(f, s.dir) })
		}
		act("split-left", "Split Left", "", "pane", func() { a.splitAt(f, pb.Split_DIRECTION_HORIZONTAL, "", true) })
		act("split-up", "Split Up", "", "pane above", func() { a.splitAt(f, pb.Split_DIRECTION_VERTICAL, "", true) })
		act("split-right-editor", "Split Right with Editor", "", "pane edit editor text file untitled", func() { a.splitEditor(f, pb.Split_DIRECTION_HORIZONTAL) })
		act("split-down-editor", "Split Down with Editor", "", "pane edit editor text file untitled below", func() { a.splitEditor(f, pb.Split_DIRECTION_VERTICAL) })
		act("split-diff", "Split Right with Diff…", "", "pane diff git review changes compare branch commit", func() { a.openPaletteList(a.diffChoices(f)) })
		for _, s := range []struct {
			word   string
			dir    pb.Split_Direction
			before bool
		}{{"Right", pb.Split_DIRECTION_HORIZONTAL, false}, {"Down", pb.Split_DIRECTION_VERTICAL, false},
			{"Left", pb.Split_DIRECTION_HORIZONTAL, true}, {"Up", pb.Split_DIRECTION_VERTICAL, true}} {
			act("split-browser-"+strings.ToLower(s.word), "Split "+s.word+" with Browser…", "", "pane web url page", func() {
				a.openPrompt("Split "+s.word+" with Browser", "Address", "", func(v string) {
					if v != "" {
						a.splitAt(f, s.dir, v, s.before)
					}
				})
			})
		}
		if p := a.panes[f]; canRunAgain(p) {
			label := "Run Again"
			if resumesWhenRunAgain(p) {
				label = "Resume Agent"
			}
			act("run-again", label, "", "restart rerun resume exited ended failed command program agent", func() { a.restartPane(f) })
		}
		if a.panes[f].GetAgent().GetLimitResume() != nil {
			act("cancel-limit-resume", "Don't Continue When Limit Resets", "", "usage limit reset rate continue resume cancel stop agent claude codex", func() { a.cancelLimitResume(f) })
		}
		if p := a.panes[f]; p.GetAsleep() {
			act("wake-agent", "Wake Agent", "", "sleep sleeping asleep resume agent claude", func() { a.sleepPane(f, true) })
		} else if canSleep(p) {
			act("sleep-agent", "Put Agent to Sleep", "", "sleep suspend idle memory ram free agent claude", func() { a.sleepPane(f, false) })
			act("restart-agent", "Restart Agent", "", "reload relaunch resume mcp server settings agent claude codex", func() { a.restartAgent(f) })
		}
		if p := a.panes[f]; p.GetAgent().GetHarness() != "" && !p.GetExited() && !p.GetAsleep() {
			act("interrupt-agent", "Interrupt Agent", "", "stop escape esc cancel halt abort turn agent claude codex", func() { a.sendTo(f, []byte{0x1b}) })
			if cur := agents.Get(p.Agent.Harness); cur != nil && cur.CanSwitch() {
				for _, ag := range agents.All {
					if ag.CanSwitch() && ag.ID != p.Agent.Harness {
						target := ag.ID
						act("continue-in:"+target, "Continue in "+ag.Short, "", "switch move convert session conversation agent "+target, func() { a.switchAgent(f, target) })
					}
				}
			}
		}
		for _, it := range a.unreadItems(f) {
			act(it.id, it.label, "", "mark unread read seen unseen finished later snooze remind reminder put off agent", it.run)
		}
		for _, it := range a.pathItems(f) {
			act(strings.ToLower(strings.ReplaceAll(it.label, " ", "-")), it.label, "", "file folder directory cwd repository location clipboard finder", it.run)
		}
		if u := a.panes[f].GetAgent().GetSessionUrl(); u != "" {
			act("copy-session-link", "Copy Session Link", "", "claude code remote control web url share agent conversation", func() { a.copyText(u) })
		}
		if p := a.panes[f]; isEditor(p) {
			for _, it := range a.editorItems(f) {
				if !it.sep && !it.disabled {
					act("editor:"+it.label, it.label, it.hint, "editor file text write disk", it.run)
				}
			}
		}
		act("rename-pane", "Rename Pane…", "", "pane name title label", func() { a.promptRenamePane(f) })
		act("close-pane", "Close Pane", "⌃B x", "", func() { a.closePane(f) })
		act("new-floating-pane", "New Floating Pane", "⌃B f", "float floating popup overlay scratch pane", func() { a.newFloating(f) })
		if a.isFloating(f) {
			act("dock-pane", "Dock Pane", "⌃B F", "float floating dock split", func() { a.arrange(f, pb.FloatPane_ACTION_DOCK) })
			act("zoom-float", "Zoom Floating Pane", "⌃B z", "float floating zoom fill maximize", func() { a.arrange(f, pb.FloatPane_ACTION_ZOOM) })
		} else if a.canFloat(f) {
			act("float-pane", "Float Pane", "⌃B F", "float floating popup overlay", func() { a.arrange(f, pb.FloatPane_ACTION_FLOAT) })
		}
		if a.canMinimise(f) {
			act("minimise-pane", "Minimise Pane", "⌃B m", "float floating split minimize hide shelf", func() { a.arrange(f, pb.FloatPane_ACTION_MINIMISE) })
		}
		if t := a.tabs[a.selTab]; t != nil && hasFloats(t) {
			tid := t.Id
			act("toggle-floats", "Show/Hide Floating Panes", "⌃B j", "float floating minimize restore all shelf", func() { a.toggleFloats(tid) })
		}
		if a.canRotateSplit(f) {
			act("rotate-split", "Rotate Split", "⌃B r", "pane turn flip orientation direction horizontal vertical side by side stacked layout", func() { a.rotateSplit(f) })
		}
		if p := a.panes[f]; p != nil && a.paneCount(p.TabId) > 1 {
			act("break-out", "Move Pane to New Tab", "", "pane tab break out", func() { a.breakOut(f) })
		}
		if p := a.panes[f]; p != nil && p.Kind == pb.PaneKind_PANE_KIND_SIMULATOR {
			words := "simulator button orientation landscape portrait"
			if p.DevicePhysical {
				words = "device iphone ipad agent button"
			}
			for _, it := range a.simItems(f) {
				act("sim:"+it.label, it.label, "", words, it.run)
			}
		}
	}
	if t := a.tabs[a.selTab]; t != nil {
		act("rename-tab", "Rename Tab…", "⌃B ,", "", func() {
			a.openPrompt("Rename Tab", "Name", t.Name, func(v string) { a.renameTab(t.Id, v) })
		})
		act("close-tab", "Close Tab", "", "", func() { a.closeTab(t.Id) })
		for _, it := range a.gitItems(t) {
			act("git:"+it.label, it.label, "", "git github pr url", it.run)
		}
		if a.canRemoveWorktree(t) {
			act("remove-worktree", "Remove Worktree…", "", "git worktree branch merged delete clean up", func() { a.removeWorktree(t) })
		}
		if canSchedule(a.group(t.GroupId)) {
			act("schedule-tab", "Automate This Tab…", "", "schedule scheduled task automation cron routine recurring every day weekdays", func() { a.scheduleThis(t) })
		}
		if sp := a.group(t.GroupId); sp != nil {
			for _, oid := range sp.TabIds {
				if o := a.tabs[oid]; o != nil && oid != t.Id {
					act("merge:"+oid, "Merge Tab into “"+a.tabTitle(o)+"”", "", "combine join split pane", func() { a.mergeTab(t.Id, o) })
				}
			}
		}
	}
	// The Group you're in, with tabs or without.
	if sp := a.group(a.currentGroup()); sp != nil && (a.tabs[a.selTab] != nil || a.selGroup == sp.Id) {
		act("configure-group", "Configure Group…", "⌃B .", "rename icon emoji folder", func() { a.openConfigureGroup(sp) })
		if a.canReveal(sp) {
			act("reveal-group", "Reveal Group in Finder", "", "show folder directory open finder", func() { a.revealInFinder(a.groupFolder(sp)) })
		}
		if len(sp.TabIds) == 0 {
			act("start-agent-here", "Start an Agent…", "", "claude codex new agent tab", func() { a.openStartAgent(sp.Id) })
		}
		name := truncate(a.groupTitle(sp), 40)
		if i := slices.Index(a.groups, sp); i >= 0 {
			if i > 0 {
				act("group-up", "Move “"+name+"” Up", "", "group order reorder sidebar", func() { a.moveGroup(sp.Id, i-1) })
			}
			if i < len(a.groups)-1 {
				act("group-down", "Move “"+name+"” Down", "", "group order reorder sidebar", func() { a.moveGroup(sp.Id, i+1) })
			}
		}
		// Its tabs too, asking first (closeGroup).
		if a.ownGroup(sp) {
			act("close-group", "Close Group", "", "delete remove "+name, func() { a.closeGroup(sp.Id) })
		} else if a.sharedWithMe(sp) {
			act("leave-group", "Leave “"+name+"”", "", "shared group exit", func() { a.leaveGroup(sp.Id) })
		}
	}
	act("pair-device", "Pair a Device…", "", "iphone android phone ios remote qr pairing code", a.showPairing)
	act("remote-networks", "Remote Access Networks…", "", "remote access network wifi lan local vpn wireguard tailscale subnet address", a.openRemoteNetworks)
	act("hmk-key", "Hammock Key…", "", "ssh key public secure enclave github authorized_keys git signing", a.showHammockKey)
	act("settings", "Settings…", "⌃B s", "preferences layout horizontal vertical tabs animations sidebar", a.openSettings)
	agents := "Show Active Agents in Collapsed Groups"
	if a.prefs.CollapsedAgents {
		agents = "Hide Active Agents in Collapsed Groups"
	}
	if !a.horizontal() { // no tab rows in the sidebar to keep
		act("collapsed-agents", agents, "", "sidebar collapse working agent tabs", func() {
			a.prefs.CollapsedAgents = !a.prefs.CollapsedAgents
			a.prefs.save()
		})
	}
	act("keys", "Keyboard Shortcuts", "⌃B ?", "help", a.openHelp)
	act("documentation", "Hammock Documentation", "", "docs help manual guide reference website", func() { a.openLink(hammockconfig.DocsURL) })
	act("acknowledgements", "Acknowledgements", "", "licences licenses third party open source credits notices copyright", a.openAcknowledgements)
	act("quit", "Quit", "⌃B q", "exit detach", func() { a.quit = true })
	return out
}

// paletteOrder puts tabs in the order the palette offers them:
// agents waiting on you, then ones that finished (or failed) since you last
// looked, the newest first in each; then the rest, the ones you opened most
// recently first, and the one you're on last (the top row takes you back to
// the previous tab); then sidebar order. Not stateRank: finished and failed
// rank together, and only until you've looked.
func (a *App) paletteOrder(ids []string) []string {
	type key struct {
		rank int
		when int64
	}
	keys := make(map[string]key, len(ids))
	for _, id := range ids {
		k := key{rank: 2}
		if t := a.tabs[id]; t != nil {
			for _, pid := range tabIDs(t) {
				p := a.panes[pid]
				if p == nil || p.Agent == nil || p.Exited {
					continue
				}
				r := 2
				switch shownState(p.Agent) {
				case pb.AgentState_AGENT_STATE_NEEDS_INPUT:
					r = 0
				case pb.AgentState_AGENT_STATE_IDLE:
					if !p.Agent.Seen {
						r = 1
					}
				case pb.AgentState_AGENT_STATE_ERRORED:
					// The daemon doesn't mark a failure seen: it is, once
					// you've opened its tab since.
					if id != a.selTab && a.opened[id] < p.Agent.StateSinceUnixMs {
						r = 1
					}
				}
				if r < k.rank || r == k.rank && r < 2 && p.Agent.StateSinceUnixMs > k.when {
					k = key{r, p.Agent.StateSinceUnixMs}
				}
			}
		}
		if k.rank == 2 {
			k.when = a.opened[id]
			if id == a.selTab {
				k.when = -1
			}
		}
		keys[id] = k
	}
	out := slices.Clone(ids)
	sort.SliceStable(out, func(i, j int) bool {
		ki, kj := keys[out[i]], keys[out[j]]
		if ki.rank != kj.rank {
			return ki.rank < kj.rank
		}
		return ki.when > kj.when
	})
	return out
}

// score is a fuzzy match: every query character in order; prefix and
// word-start hits score highest, title matches beat the rest.
func score(q, title, extra string) (int, bool) {
	sub := func(text string) (int, bool) {
		sc, idx, last := 0, 0, -1
		for _, ch := range q {
			j := strings.IndexRune(text[idx:], ch)
			if j < 0 {
				return 0, false
			}
			pos := idx + j
			switch {
			case pos == 0 || text[pos-1] == ' ':
				sc += 8
			case pos == last:
				sc += 5
			default:
				sc++
			}
			idx = pos + len(string(ch))
			last = idx
		}
		return sc, true
	}
	if strings.HasPrefix(title, q) {
		return 1000 - len(title), true
	}
	if s, ok := sub(title); ok {
		return 200 + s, true
	}
	return sub(extra)
}

func (p *palette) filtered(a *App) []paletteItem {
	var all []paletteItem
	switch {
	case p.list != nil:
		all = p.list.items
	case p.needs:
		all = a.needsItems()
	default:
		all = a.paletteItems()
	}
	q := strings.ToLower(strings.TrimSpace(p.query))
	if q == "" {
		return all
	}
	type scored struct {
		it paletteItem
		s  int
	}
	var out []scored
	for _, it := range all {
		if s, ok := score(q, strings.ToLower(it.title), strings.ToLower(it.keywords+" "+it.sub)); ok {
			out = append(out, scored{it, s})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].s > out[j].s })
	res := make([]paletteItem, len(out))
	for i, s := range out {
		res[i] = s.it
	}
	// Anything typed can be opened as a page.
	typed := strings.TrimSpace(p.query)
	looksLikeURL := !strings.Contains(typed, " ") && (strings.Contains(typed, ".") || strings.Contains(typed, "://") || strings.HasPrefix(typed, "localhost"))
	open := paletteItem{id: "open", title: "Search the web for “" + typed + "”", sub: "New browser tab", glyph: glyph{"⌕", a.th.accent, false}, run: func() { a.newTab("", typed) }}
	switch {
	case toolOff("browser") || p.needs || p.list != nil:
	case looksLikeURL:
		open.title, open.glyph = "Open "+typed, glyph{"◎", a.th.accent, false}
		res = append([]paletteItem{open}, res...)
	default:
		res = append(res, open)
	}
	return res
}

func (p *palette) frame(a *App) rect {
	w := min(76, a.w-6)
	return rect{(a.w - w) / 2, max(1, a.h/6), w, min(16, a.h-a.h/6-2)}
}

func (p *palette) draw(a *App) {
	moving := p.open.step()
	if moving {
		a.dirty = true
	}
	t := clamp01(p.open.pos)
	a.dimBehind(t)
	r := p.frame(a)
	r.y += int(math.Round((1 - p.open.pos) * -2)) // drops in
	p.items = p.filtered(a)
	visible := r.h - 4
	if p.sel >= len(p.items) {
		p.sel = max(0, len(p.items)-1)
	}
	h := 3
	if len(p.items) > 0 {
		h = 4 + min(visible, len(p.items))
	}
	r.h = max(3, int(math.Round(float64(h)*math.Max(0.4, t))))
	bg := mix(a.th.bg, a.th.menu, t)
	inner := a.box(r, bg, mix(bg, a.th.border, t))
	// The query line.
	prompt := Cell{FG: a.th.accent, HasFG: true, BG: bg, HasBG: true, Bold: true}
	a.scr.Text(inner.x+1, inner.y, 2, "›", prompt)
	if p.query == "" {
		placeholder := "Jump to a tab, or run a command…"
		if p.needs {
			placeholder = "Needs You: pick one…"
		}
		if p.list != nil {
			placeholder = p.list.placeholder
		}
		a.scr.Text(inner.x+3, inner.y, inner.w-4, placeholder, Cell{FG: a.th.dim, HasFG: true, BG: bg, HasBG: true})
		a.scr.Cursor(inner.x+3, inner.y, true)
	} else {
		n := a.scr.Text(inner.x+3, inner.y, inner.w-4, p.query, Cell{FG: a.th.fg, HasFG: true, BG: bg, HasBG: true})
		a.scr.Cursor(inner.x+3+n, inner.y, true)
	}
	if inner.h < 3 || len(p.items) == 0 {
		return
	}
	for x := inner.x; x < inner.x+inner.w; x++ {
		a.scr.Set(x, inner.y+1, Cell{Ch: "─", FG: a.th.border, HasFG: true, BG: bg, HasBG: true})
	}
	top := max(0, p.sel-visible+1)
	for i := 0; i < visible && top+i < len(p.items) && inner.y+2+i < inner.y+inner.h; i++ {
		it := p.items[top+i]
		y := inner.y + 2 + i
		rowBG := bg
		if top+i == p.sel {
			rowBG = mix(bg, a.th.menuSel, 0.85)
		}
		a.scr.Paint(inner.x, y, inner.w, 1, rowBG)
		sel := top+i == p.sel
		fg := mix(bg, a.th.fg, t)
		dim := a.th.dim
		if sel {
			fg, dim = RGB{255, 255, 255}, mix(RGB{255, 255, 255}, rowBG, 0.35)
		}
		a.scr.Text(inner.x+1, y, 1, it.glyph.ch, Cell{FG: it.glyph.col, HasFG: true, BG: rowBG, HasBG: true, Bold: it.glyph.bold})
		hint := it.hint
		if sel {
			hint = "↵"
		}
		hw := 0
		if hint != "" {
			hw = textWidth(hint) + 2
			a.scr.TextRight(inner.x+1, y, inner.w-2, hint, Cell{FG: dim, HasFG: true, BG: rowBG, HasBG: true})
		}
		room := inner.w - 4 - hw
		n := a.scr.Text(inner.x+3, y, room, truncate(it.title, room), Cell{FG: fg, HasFG: true, BG: rowBG, HasBG: true, Bold: sel})
		if it.sub != "" && room-n > 6 {
			a.scr.Text(inner.x+3+n+2, y, room-n-2, truncate(it.sub, room-n-2), Cell{FG: dim, HasFG: true, BG: rowBG, HasBG: true})
		}
	}
}

// rows is how many items show at once.
func (p *palette) rows(a *App) int { return max(1, p.frame(a).h-4) }

func (p *palette) key(a *App, ks []key) {
	for _, k := range ks {
		switch k.name {
		case "esc":
			if p.list != nil && p.list.back == nil && p.list.cancel != nil {
				p.dismiss(a)
				return
			}
			if p.list != nil { // back a step
				p.list, p.query, p.sel = p.list.back, "", 0
				a.dirty = true
				return
			}
			a.closeOverlay()
			return
		case "up", "shift-tab", "ctrl-p":
			p.sel = max(0, p.sel-1)
		case "down", "tab", "ctrl-n":
			p.sel = max(0, min(len(p.items)-1, p.sel+1))
		case "pgup":
			p.sel = max(0, p.sel-p.rows(a))
		case "pgdown":
			p.sel = max(0, min(len(p.items)-1, p.sel+p.rows(a)))
		case "home":
			p.sel = 0
		case "end":
			p.sel = max(0, len(p.items)-1)
		case "enter":
			p.choose(a)
			return
		case "backspace":
			if r := []rune(p.query); len(r) > 0 {
				p.query = string(r[:len(r)-1])
				p.sel = 0
			}
		case "word-delete", "ctrl-w":
			p.query, p.sel = dropWord(p.query), 0
		case "ctrl-u":
			p.query, p.sel = "", 0
		case "":
			p.query += string(k.r)
			p.sel = 0
		}
	}
}

func (p *palette) choose(a *App) {
	if p.sel < 0 || p.sel >= len(p.items) {
		return
	}
	run := p.items[p.sel].run
	a.closeOverlay()
	run()
}

func (p *palette) mouse(a *App, m mouseEv) {
	r := p.frame(a)
	inner := rect{r.x + 1, r.y + 1, r.w - 2, r.h - 2}
	visible := r.h - 4
	top := max(0, p.sel-visible+1)
	if m.wheel != 0 {
		p.sel = max(0, min(len(p.items)-1, p.sel+m.wheel))
		return
	}
	if inner.contains(m.x, m.y) && m.y >= inner.y+2 {
		i := top + m.y - inner.y - 2
		if i < len(p.items) {
			if m.motion || m.press {
				p.sel = i
			}
			if m.press && m.button == 0 {
				p.choose(a)
			}
		}
		return
	}
	if m.press && !r.contains(m.x, m.y) {
		p.dismiss(a)
	}
}

// dismiss closes the palette, going back to what its list came from.
func (p *palette) dismiss(a *App) {
	a.closeOverlay()
	if p.list != nil && p.list.cancel != nil {
		p.list.cancel()
	}
}

// ---------- dialogs ----------

type field struct {
	label, value string
	cursor       int  // in runes
	fresh        bool // prefilled and untouched: shown selected, replaced by typing
	off          int  // first rune shown: a value wider than the field scrolls to keep the cursor in view
}

// window returns the part of the value that fits w cells, scrolled so the
// cursor (and a cell for it at the end) stays in view, and the cursor's
// column in it.
func (f *field) window(w int) (string, int) {
	r := []rune(f.value)
	f.cursor = max(0, min(f.cursor, len(r)))
	f.off = max(0, min(f.off, f.cursor))
	for f.off < f.cursor && textWidth(string(r[f.off:f.cursor])) > w-1 {
		f.off++
	}
	// Scroll back when the text after off no longer fills the field
	// (deleted from the end, or the cursor moved home).
	for f.off > 0 && textWidth(string(r[f.off-1:])) <= w-1 {
		f.off--
	}
	return string(r[f.off:]), textWidth(string(r[f.off:f.cursor]))
}

// runeAt is the rune index under column col of the field as last drawn.
func (f *field) runeAt(col int) int {
	r := []rune(f.value)
	i, x := min(f.off, len(r)), 0
	for i < len(r) {
		cw := textWidth(string(r[i]))
		if x+cw > col {
			break
		}
		x += cw
		i++
	}
	return i
}

type dialog struct {
	title   string
	fields  []*field
	focus   int // field index; len(fields) = Cancel, +1 = OK
	okLabel string
	confirm bool     // no fields, but a Cancel button (focused first)
	lines   []string // read-only text (help)
	top     int      // the first line shown, in a window too short for them all
	errText string   // what went wrong last time, shown above the lines
	submit  func(values []string)
	cancel  func() // on Cancel or Esc
	open    *spring
}

func (a *App) openDialog(d *dialog) {
	d.open = newSpring(gentle)
	d.open.from(0)
	d.open.to(1)
	for _, f := range d.fields {
		f.cursor = len([]rune(f.value))
		f.fresh = f.value != ""
	}
	a.overlay = d
}

func (a *App) openPrompt(title, label, value string, submit func(string)) {
	a.openDialog(&dialog{title: title, okLabel: "OK", fields: []*field{{label: label, value: value}},
		submit: func(v []string) { submit(strings.TrimSpace(v[0])) }})
}

func (a *App) openConfigureGroup(sp *pb.Group) {
	fields := []*field{{label: "Name", value: sp.Name}, {label: "Icon", value: sp.Icon}}
	// Where its new tabs open: your own Groups', on this computer.
	own := sp.HostUserId == ""
	if own {
		fields = append(fields, &field{label: "Folder", value: shortPath(sp.Folder)})
	}
	a.openDialog(&dialog{title: "Configure Group", okLabel: "Save", fields: fields,
		submit: func(v []string) {
			a.configureGroup(sp.Id, strings.TrimSpace(v[0]), strings.TrimSpace(v[1]))
			if own {
				if f := expandTilde(strings.TrimSpace(v[2])); f != "" && f != sp.Folder {
					a.setGroupFolder(sp.Id, f)
				}
			}
		}})
}

func (a *App) openHelp() {
	a.openDialog(&dialog{title: "Keyboard Shortcuts", okLabel: "Done", lines: []string{
		"⌃B k   Command palette            ⌃B ?   This list",
		"⌃B c   New tab                    ⌃B b   New browser tab",
		"⌃B S   New Group                  ⌃B .   Configure Group",
		"⌃B g   Focus on this Group (again: off)",
		"⌃B s   Settings (layout, …)       ⌃B O   Find a session",
		"⌃B ,   Rename tab                 ⌃B x   Close pane",
		"⌃B T   Reopen closed tab or pane  ⌃B M   Next computer (linked)",
		"⌃B @   Automations",
		"⌃B a/A Next / previous agent that needs you",
		"⌃B e   Quick Open (a file)        ⌃B E   New editor tab",
		"⌃B %   Split right                ⌃B \"   Split down",
		"⌃B r   Rotate split",
		"⌃B f   New floating pane          ⌃B F   Float / dock pane",
		"⌃B m   Minimise pane              ⌃B j   Hide / show floats",
		"⌃B z   Zoom floating pane",
		"⌃B n/p Next / previous tab        ⌃B 1-9 Tab in this Group",
		"⌃B o   Next pane                  ⌃B ←→  Move between panes",
		"⌃B [ ] Scroll back / forward      ⌃B y/Y/N  Answer a request",
		"⌃B ⌃B  Send ⌃B to the pane        ⌃B q   Quit",
		"",
		"Mouse: click tabs and Groups, drag tabs to reorder, drag",
		"dividers and the sidebar edge, right-click for menus. In a pane,",
		"drag to select (copied), double-click a word; hold Shift to",
		"select in programs that use the mouse. Right-click a Needs You",
		"row to Allow or Deny. Drag a floating pane by its header or top",
		"border, resize it from its others; hold Alt while dragging to",
		"dock it into the split under the pointer.",
		"",
		"In an editor: ⌃S save, ⌃F find, ⌃G go to line, ⌃Z/⌃Y undo/redo,",
		"⌃C/⌃X copy/cut (paste with your terminal), ⌃A/⌃E line start/end,",
		"⌥←→ by word, Shift to select, Tab/⇧Tab indent.",
	}})
}

// labelWidth is the widest field label, so fields line up after it.
func (d *dialog) labelWidth() int {
	w := 0
	for _, f := range d.fields {
		w = max(w, textWidth(f.label))
	}
	return w
}

// rows is how many of the text's lines fit.
func (d *dialog) rows(a *App) int {
	room := a.h - 7 - 2*len(d.fields)
	if d.errText != "" {
		room--
	}
	return min(len(d.lines), max(1, room))
}

// textLines is how many rows the read-only text and the error take.
func (d *dialog) textLines(a *App) int {
	if d.errText != "" {
		return d.rows(a) + 1
	}
	return d.rows(a)
}

func (d *dialog) scroll(a *App, by int) {
	d.top = max(0, min(d.top+by, len(d.lines)-d.rows(a)))
	a.dirty = true
}

func (d *dialog) frame(a *App) rect {
	w := 46
	for _, l := range d.lines {
		w = max(w, textWidth(l)+6)
	}
	w = min(w, a.w-4)
	h := 4 + d.textLines(a) + 2*len(d.fields) + 1
	return rect{(a.w - w) / 2, max(1, (a.h-h)/3), w, h}
}

func (d *dialog) buttons(a *App) (cancel, ok rect) {
	r := d.frame(a)
	y := r.y + r.h - 2
	okw := textWidth(d.okLabel) + 4
	ok = rect{r.x + r.w - 2 - okw, y, okw, 1}
	cancel = rect{ok.x - 11, y, 10, 1}
	return
}

func (d *dialog) draw(a *App) {
	if d.open.step() {
		a.dirty = true
	}
	t := clamp01(d.open.pos)
	a.dimBehind(t)
	r := d.frame(a)
	r.y += int(math.Round((1 - d.open.pos) * -2))
	full := r.h
	r.h = max(3, int(math.Round(float64(full)*math.Max(0.3, t))))
	bg := mix(a.th.bg, a.th.menu, t)
	inner := a.box(r, bg, mix(bg, a.th.border, t))
	if r.h < full {
		return
	}
	s := a.scr
	s.Text(inner.x+1, inner.y, inner.w-2, d.title, Cell{FG: a.th.fg, HasFG: true, BG: bg, HasBG: true, Bold: true})
	y := inner.y + 2
	if d.errText != "" {
		s.Text(inner.x+1, y, inner.w-2, truncate("⚠ "+d.errText, inner.w-2), Cell{FG: a.th.red, HasFG: true, BG: bg, HasBG: true, Bold: true})
		y++
	}
	rows := d.rows(a)
	d.top = max(0, min(d.top, len(d.lines)-rows))
	if rows < len(d.lines) {
		s.Text(inner.x+1, r.y+r.h-2, inner.w-2, fmt.Sprintf("%d–%d of %d", d.top+1, d.top+rows, len(d.lines)), Cell{FG: a.th.dim, HasFG: true, BG: bg, HasBG: true})
	}
	for _, l := range d.lines[d.top : d.top+rows] {
		s.Text(inner.x+1, y, inner.w-2, l, Cell{FG: a.th.fg, HasFG: true, BG: bg, HasBG: true})
		y++
	}
	for i, f := range d.fields {
		lw := d.labelWidth()
		s.Text(inner.x+1, y, lw, f.label, Cell{FG: a.th.dim, HasFG: true, BG: bg, HasBG: true})
		fx, fw := inner.x+lw+3, inner.w-lw-4
		fbg := mix(bg, a.th.bg, 0.6)
		if i == d.focus {
			fbg = mix(a.th.bg, a.th.accent, 0.12)
		}
		s.Fill(fx, y, fw, 1, Cell{BG: fbg, HasBG: true})
		vc := Cell{FG: a.th.fg, HasFG: true, BG: fbg, HasBG: true}
		if f.fresh && i == d.focus {
			vc.BG = mix(a.th.bg, a.th.accent, 0.45)
		}
		shown, cx := f.window(fw - 2)
		s.Text(fx+1, y, fw-2, shown, vc)
		if i == d.focus {
			s.Cursor(fx+1+cx, y, true)
		}
		y += 2
	}
	cancel, ok := d.buttons(a)
	if len(d.fields) > 0 || d.confirm {
		cb := mix(bg, a.th.hover, 0.5+0.5*b2f(cancel.contains(a.mouseX, a.mouseY) || d.focus == len(d.fields)))
		s.Fill(cancel.x, cancel.y, cancel.w, 1, Cell{BG: cb, HasBG: true})
		s.Text(cancel.x+2, cancel.y, cancel.w-2, "Cancel", Cell{FG: a.th.fg, HasFG: true, BG: cb, HasBG: true})
	}
	ob := mix(a.th.accent, RGB{255, 255, 255}, 0.15*b2f(ok.contains(a.mouseX, a.mouseY)))
	s.Fill(ok.x, ok.y, ok.w, 1, Cell{BG: ob, HasBG: true})
	s.Text(ok.x+2, ok.y, ok.w-2, d.okLabel, Cell{FG: RGB{255, 255, 255}, HasFG: true, BG: ob, HasBG: true, Bold: true})
}

func (d *dialog) finish(a *App, ok bool) {
	a.closeOverlay()
	if !ok && d.cancel != nil {
		d.cancel()
	}
	if ok && d.submit != nil {
		vals := make([]string, len(d.fields))
		for i, f := range d.fields {
			vals[i] = f.value
		}
		d.submit(vals)
	}
}

func (d *dialog) key(a *App, ks []key) {
	for _, k := range ks {
		var f *field
		if d.focus < len(d.fields) {
			f = d.fields[d.focus]
			if f.fresh {
				switch k.name {
				case "", "backspace", "delete", "word-delete", "ctrl-w":
					f.value, f.cursor = "", 0 // typing replaces the selected text
				}
				f.fresh = false
			}
		}
		if len(d.fields) == 0 && !d.confirm { // only text: the arrows scroll it
			switch k.name {
			case "up":
				k.name = "line-up"
			case "down":
				k.name = "line-down"
			}
		}
		switch k.name {
		case "esc":
			d.finish(a, false)
			return
		case "line-up":
			d.scroll(a, -1)
		case "line-down":
			d.scroll(a, 1)
		case "pgup":
			d.scroll(a, -d.rows(a))
		case "pgdown":
			d.scroll(a, d.rows(a))
		case "word-left":
			if f != nil {
				f.cursor = wordLeft([]rune(f.value), f.cursor)
			}
		case "word-right":
			if f != nil {
				f.cursor = wordRight([]rune(f.value), f.cursor)
			}
		case "word-delete", "ctrl-w":
			if f != nil {
				r := []rune(f.value)
				i := wordLeft(r, f.cursor)
				f.value, f.cursor = string(append(r[:i:i], r[f.cursor:]...)), i
			}
		case "ctrl-k":
			if f != nil {
				f.value = string([]rune(f.value)[:f.cursor])
			}
		case "enter":
			d.finish(a, d.focus != len(d.fields) || (len(d.fields) == 0 && !d.confirm))
			return
		case "tab", "down":
			d.focus = (d.focus + 1) % (len(d.fields) + 2)
		case "shift-tab", "up":
			d.focus = (d.focus + len(d.fields) + 1) % (len(d.fields) + 2)
		case "left":
			if f != nil && f.cursor > 0 {
				f.cursor--
			}
		case "right":
			if f != nil && f.cursor < len([]rune(f.value)) {
				f.cursor++
			}
		case "home", "ctrl-a":
			if f != nil {
				f.cursor = 0
			}
		case "end", "ctrl-e":
			if f != nil {
				f.cursor = len([]rune(f.value))
			}
		case "ctrl-u":
			if f != nil {
				f.value, f.cursor = "", 0
			}
		case "backspace":
			if f != nil && f.cursor > 0 {
				r := []rune(f.value)
				f.value = string(append(r[:f.cursor-1], r[f.cursor:]...))
				f.cursor--
			}
		case "delete":
			if f != nil {
				if r := []rune(f.value); f.cursor < len(r) {
					f.value = string(append(r[:f.cursor], r[f.cursor+1:]...))
				}
			}
		case "":
			if f != nil {
				r := []rune(f.value)
				f.value = string(append(r[:f.cursor], append([]rune{k.r}, r[f.cursor:]...)...))
				f.cursor++
			}
		}
	}
}

func (d *dialog) mouse(a *App, m mouseEv) {
	if m.wheel != 0 {
		d.scroll(a, m.wheel*2)
		return
	}
	if !m.press || m.button != 0 {
		return
	}
	r := d.frame(a)
	cancel, ok := d.buttons(a)
	switch {
	case ok.contains(m.x, m.y):
		d.finish(a, true)
	case cancel.contains(m.x, m.y) && (len(d.fields) > 0 || d.confirm):
		d.finish(a, false)
	case !r.contains(m.x, m.y):
		d.finish(a, false)
	default:
		y := r.y + 3 + d.textLines(a)
		for i := range d.fields {
			if m.y == y+2*i {
				d.focus = i
				f := d.fields[i]
				f.cursor = f.runeAt(max(0, m.x-(r.x+d.labelWidth()+5)))
			}
		}
	}
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// openAcknowledgements shows the third-party software in Hammock, by
// licence; `hmk acknowledgements NAME` prints one's licence text.
func (a *App) openAcknowledgements() {
	byLicense := map[string][]string{}
	var licenses []string
	for _, c := range acknowledgements.For(acknowledgements.ThisApp()) {
		if byLicense[c.License] == nil {
			licenses = append(licenses, c.License)
		}
		byLicense[c.License] = append(byLicense[c.License], c.Name)
	}
	sort.Slice(licenses, func(i, j int) bool { return len(byLicense[licenses[i]]) > len(byLicense[licenses[j]]) })
	lines := []string{"Hammock includes this software, under these licences:", ""}
	for _, l := range licenses {
		lines = append(lines, l+":")
		for _, w := range wrapWords(strings.Join(byLicense[l], ", "), 62, 4) {
			lines = append(lines, "  "+w)
		}
	}
	lines = append(lines, "", "Each one's licence: hmk acknowledgements NAME (in a shell).")
	a.openDialog(&dialog{title: "Acknowledgements", okLabel: "Done", lines: lines})
}

// grantDetailItems are a request's parts (an automation's), for its menu:
// each labelled and whole, wrapped, the prompt's lines kept.
func grantDetailItems(g *pb.GrantRequest) []menuItem {
	if g.Title == "" || len(g.Details) == 0 {
		return nil
	}
	out := []menuItem{{sep: true}}
	for _, d := range g.Details {
		text := d.Text
		if d.Code {
			text = strings.ReplaceAll(text, "\n", ", ")
		}
		lines := strings.Split(text, "\n")
		if len(lines) == 1 && len([]rune(d.Label+": "+text)) <= 60 {
			out = append(out, menuItem{label: d.Label + ": " + text, disabled: true})
			continue
		}
		out = append(out, menuItem{label: d.Label + ":", disabled: true})
		for _, l := range lines {
			for _, w := range wrapWords(l, 58, 1<<20) {
				out = append(out, menuItem{label: "  " + w, disabled: true})
			}
		}
	}
	return out
}

// confirmClearBrowsingData asks before clearing a Group's browsing data:
// its history, its cookies and site data, its cached files.
func (a *App) confirmClearBrowsingData(g *pb.Group) {
	lines := []string{"Its browser panes' history, cookies and site data,", "and cached files. Signs you out of websites in it."}
	a.openDialog(&dialog{title: "Clear Browsing Data of " + a.groupTitle(g) + "?", okLabel: "Clear", confirm: true, lines: lines, submit: func([]string) {
		a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_ClearBrowsingData{ClearBrowsingData: &pb.ClearBrowsingData{
			GroupId: g.Id, History: true, Cookies: true, Cache: true,
		}}}, nil)
	}})
}
