package tui

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"github.com/homegrownsw/hammock/internal/hammockconfig"
)

// The TUI's Settings screen (⌃B s, or Settings… in the palette): its own
// preferences, kept in tui.json, beside the config file, with the rest of its
// state, and editor panes', which are the config file's (shared with the
// Mac and iPhone).

type setting struct {
	label  string
	value  func(a *App) string
	change func(a *App, d int) // d: +1/-1 from arrows; 0 from Enter or a click
	note   string              // said under the list while it's chosen
}

func onOff(b bool) string {
	if b {
		return "On"
	}
	return "Off"
}

// setEditorKey writes an editor-* key to the config file, and takes it at once.
func (a *App) setEditorKey(key, value string) {
	if err := hammockconfig.Set(key, value); err != nil {
		a.flash("⚠ " + err.Error())
		return
	}
	editorPrefs = hammockconfig.EditorSettings(hammockconfig.Values())
	for _, v := range a.editors {
		v.reveal = 1
	}
}

func editorSettings() []setting {
	toggle := func(label, key string, get func() bool, note string) setting {
		return setting{label, func(*App) string { return onOff(get()) }, func(a *App, _ int) {
			a.setEditorKey(key, strconv.FormatBool(!get()))
		}, note}
	}
	return []setting{
		toggle("Editor: wrap lines", "editor-wrap", func() bool { return editorPrefs.Wrap }, ""),
		toggle("Editor: line numbers", "editor-line-numbers", func() bool { return editorPrefs.LineNumbers }, ""),
		{"Editor: tab width", func(*App) string { return strconv.Itoa(editorPrefs.TabWidth) }, func(a *App, d int) {
			w := editorPrefs.TabWidth + d
			if d == 0 {
				w = map[int]int{2: 4, 4: 8}[editorPrefs.TabWidth]
				if w == 0 {
					w = 2
				}
			}
			a.setEditorKey("editor-tab-width", strconv.Itoa(min(max(w, 1), 16)))
		}, "A file's .editorconfig, or the way it already indents, comes first."},
		{"Editor: indent with", func(*App) string {
			if editorPrefs.Indent == "tabs" {
				return "Tabs"
			}
			return "Spaces"
		}, func(a *App, _ int) {
			if editorPrefs.Indent == "tabs" {
				a.setEditorKey("editor-indent", "spaces")
			} else {
				a.setEditorKey("editor-indent", "tabs")
			}
		}, "A file's .editorconfig, or the way it already indents, comes first."},
		toggle("Editor: open in $EDITOR", "editor-tui-external", func() bool { return editorPrefs.TUIExternal },
			"Edits from your other devices show in $EDITOR only when it reloads the file."),
	}
}

// agentSleepChoices are agent-sleep's values the Settings offer.
var agentSleepChoices = []string{"off", "3h", "6h", "12h", "24h", "48h"}

// agentSleepSetting is the config file's agent-sleep (shared with the
// Mac's Settings): how long an agent rests before it's put to sleep.
func agentSleepSetting() setting {
	cur := func() int {
		v, _ := hammockconfig.Value("agent-sleep")
		for i, c := range agentSleepChoices {
			if c == strings.ToLower(strings.TrimSpace(v)) {
				return i
			}
		}
		return 0
	}
	return setting{"Put idle agents to sleep", func(*App) string {
		if i := cur(); i > 0 {
			return "After " + strings.TrimSuffix(agentSleepChoices[i], "h") + " hours"
		}
		return "Off"
	}, func(a *App, d int) {
		if d == 0 {
			d = 1
		}
		n := len(agentSleepChoices)
		v := agentSleepChoices[((cur()+d)%n+n)%n]
		if v == "off" {
			v = "" // off is the default
		}
		if err := hammockconfig.Set("agent-sleep", v); err != nil {
			a.flash("⚠ " + err.Error())
		}
	}, "Ends an idle agent's process to free memory; focusing its pane resumes it."}
}

// keepAwakeSetting is the config file's agent-keep-awake (shared with the
// Mac's Settings): the Mac doesn't sleep while an agent works.
func keepAwakeSetting() setting {
	on := func() bool { return hammockconfig.Bool("agent-keep-awake", false) }
	return setting{"Keep the Mac awake while agents work", func(*App) string { return onOff(on()) }, func(a *App, _ int) {
		v := "true"
		if on() {
			v = "" // off is the default
		}
		if err := hammockconfig.Set("agent-keep-awake", v); err != nil {
			a.flash("⚠ " + err.Error())
		}
	}, "The display can still sleep, and closing the lid still sleeps it."}
}

// toolSettings turn Hammock's tools on and off (the <kind>-enabled keys,
// shared with the Mac's Settings ▸ Tools).
func toolSettings() []setting {
	names := map[string]string{"browser": "Browser", "simulator": "Simulator", "editor": "Editor", "diff": "Diff viewer", "files": "Files", "log": "Log viewer",
		"schedules": "Automations", "sessions": "Session search"}
	help := map[string]string{"schedules": "Off: not offered in Hammock's menus, agents don't get its tools, and automations don't run.",
		"sessions": "Off: agents can't search or read past sessions. You still can."}
	var out []setting
	for _, k := range hammockconfig.Tools {
		out = append(out, setting{"Tools: " + names[k], func(*App) string { return onOff(!toolOff(k)) }, func(a *App, _ int) {
			v := "false"
			if toolOff(k) {
				v = "" // on is the default
			}
			if err := hammockconfig.Set(hammockconfig.ToolKey(k), v); err != nil {
				a.flash("⚠ " + err.Error())
				return
			}
			toolsOff = hammockconfig.ToolsOff(hammockconfig.Values())
		}, cmp.Or(help[k], "Off: not offered in Hammock's menus, and agents don't get its tools.")})
	}
	return out
}

type settingsView struct {
	sel   int
	top   int // the first row shown, in a window too short for them all
	open  *spring
	items []setting
}

func (a *App) openSettings() {
	v := &settingsView{open: newSpring(gentle), items: []setting{
		{"Tabs", func(a *App) string {
			if a.horizontal() {
				return "Horizontal"
			}
			return "Vertical"
		}, func(a *App, _ int) {
			if a.horizontal() {
				a.prefs.Layout = ""
			} else {
				a.prefs.Layout = "horizontal"
			}
			a.sizes = map[string][2]int{} // panes get a row more or less
		}, ""},
		{"Animations", func(a *App) string {
			if animations {
				return "On"
			}
			return "Off"
		}, func(a *App, _ int) {
			on := !animations
			animations, animationsPref, a.prefs.Animations = on, &on, &on
		}, ""},
		{"Agents in collapsed Groups", func(a *App) string {
			if a.prefs.CollapsedAgents {
				return "Shown"
			}
			return "Hidden"
		}, func(a *App, _ int) {
			a.prefs.CollapsedAgents = !a.prefs.CollapsedAgents
		}, ""},
		{"Program icons", func(a *App) string {
			if nerdFont {
				return "Nerd Font"
			}
			return "Off"
		}, func(a *App, _ int) {
			on := !nerdFont
			nerdFont, nerdFontPref, a.prefs.NerdFont = on, &on, &on
		}, ""},
		{"Sidebar width", func(a *App) string {
			if a.prefs.Sidebar == 0 {
				return fmt.Sprintf("Automatic (%d)", a.sidebarWidth())
			}
			return fmt.Sprint(a.sidebarWidth())
		}, func(a *App, d int) {
			if d == 0 {
				a.prefs.Sidebar = 0 // back to automatic
				return
			}
			a.prefs.Sidebar = max(18, min(a.sidebarWidth()+2*d, a.w/2))
			a.sizes = map[string][2]int{}
		}, ""},
	}}
	v.items = append(v.items, agentSleepSetting())
	v.items = append(v.items, keepAwakeSetting())
	v.items = append(v.items, editorSettings()...)
	v.items = append(v.items, toolSettings()...)
	v.open.from(0)
	v.open.to(1)
	a.overlay = v
}

// rows is how many of the settings fit.
func (v *settingsView) rows(a *App) int { return max(1, min(len(v.items), a.h-10)) }

func (v *settingsView) frame(a *App) rect {
	w, h := min(64, a.w-4), v.rows(a)+8
	return rect{(a.w - w) / 2, max(1, (a.h-h)/3), w, h}
}

func (v *settingsView) draw(a *App) {
	if v.open.step() {
		a.dirty = true
	}
	t := clamp01(v.open.pos)
	a.dimBehind(t)
	th, s := a.th, a.scr
	r := v.frame(a)
	inner := a.box(r, th.menu, th.border)
	s.Text(inner.x+2, inner.y, inner.w-4, "Settings", Cell{FG: th.fg, HasFG: true, BG: th.menu, HasBG: true, Bold: true})
	rows := v.rows(a)
	v.top = max(0, min(max(v.top, v.sel-rows+1), v.sel, len(v.items)-rows))
	for i := v.top; i < v.top+rows; i++ {
		it := v.items[i]
		y := inner.y + 2 + i - v.top
		bg := th.menu
		fg := th.fg
		if i == v.sel {
			bg, fg = th.menuSel, RGB{255, 255, 255}
		}
		s.Paint(inner.x+1, y, inner.w-2, 1, bg)
		s.Text(inner.x+2, y, inner.w-4, it.label, Cell{FG: fg, HasFG: true, BG: bg, HasBG: true})
		val := "‹ " + it.value(a) + " ›"
		s.TextRight(inner.x+2, y, inner.w-4, val, Cell{FG: fg, HasFG: true, BG: bg, HasBG: true})
	}
	if note := v.items[v.sel].note; note != "" {
		for i, l := range wrapWords(note, inner.w-4, 2) {
			s.Text(inner.x+2, inner.y+inner.h-3+i, inner.w-4, l, Cell{FG: th.dim, HasFG: true, BG: th.menu, HasBG: true, Italic: true})
		}
	}
	if rows < len(v.items) {
		s.TextRight(inner.x+2, inner.y, inner.w-4, fmt.Sprintf("%d–%d of %d", v.top+1, v.top+rows, len(v.items)), Cell{FG: th.dim, HasFG: true, BG: th.menu, HasBG: true})
	}
	hint := "↑↓ choose   ←→ or Enter change   Esc done"
	s.Text(inner.x+2, inner.y+inner.h-1, inner.w-4, truncate(hint, inner.w-4), Cell{FG: th.dim, HasFG: true, BG: th.menu, HasBG: true})
}

func (v *settingsView) change(a *App, d int) {
	v.items[v.sel].change(a, d)
	a.prefs.save()
	a.dirty = true
}

func (v *settingsView) key(a *App, ks []key) {
	for _, k := range ks {
		switch k.name {
		case "esc", "ctrl-c":
			a.closeOverlay()
			return
		case "up", "shift-tab":
			v.sel = (v.sel + len(v.items) - 1) % len(v.items)
		case "down", "tab":
			v.sel = (v.sel + 1) % len(v.items)
		case "left":
			v.change(a, -1)
		case "right":
			v.change(a, 1)
		case "enter":
			v.change(a, 0)
		case "":
			if k.r == ' ' {
				v.change(a, 0)
			} else if k.r == 'q' {
				a.closeOverlay()
				return
			}
		}
	}
	a.dirty = true
}

func (v *settingsView) mouse(a *App, m mouseEv) {
	r := v.frame(a)
	inner := rect{r.x + 1, r.y + 1, r.w - 2, r.h - 2}
	if m.wheel != 0 {
		v.top = max(0, min(v.top+m.wheel, len(v.items)-v.rows(a)))
		v.sel = max(v.top, min(v.sel, v.top+v.rows(a)-1))
		a.dirty = true
		return
	}
	if i := m.y - inner.y - 2; inner.contains(m.x, m.y) && i >= 0 && i < v.rows(a) {
		v.sel = v.top + i
		if m.press && m.button == 0 {
			v.change(a, 0)
		}
		a.dirty = true
		return
	}
	if m.press && !r.contains(m.x, m.y) {
		a.closeOverlay()
	}
}
