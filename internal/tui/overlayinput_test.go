package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/homegrownsw/hammock/internal/hammockconfig"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

func keyNames(ks []key) string {
	var out []string
	for _, k := range ks {
		if k.name == "" {
			out = append(out, string(k.r))
		} else {
			out = append(out, k.name)
		}
	}
	return strings.Join(out, " ")
}

// The terminal's answers about its colours are never typed into a pane,
// whole or split across reads.
func TestLateColourReplies(t *testing.T) {
	const replies = "\x1b]11;rgb:ffff/ffff/ffff\x1b\\\x1b]10;rgb:0000/0000/0000\x07\x1b[?62;22c"
	for cut := range len(replies) {
		var p inputParser
		evs := append(p.parse([]byte("a"+replies[:cut])), p.parse([]byte(replies[cut:]+"b"))...)
		var typed string
		var colours []string
		for _, e := range evs {
			switch e.kind {
			case evBytes:
				typed += string(e.data)
			case evColour:
				colours = append(colours, fmt.Sprint(e.fg, e.rgb))
			}
		}
		// Cut right after a reply's own ESC, or ESC ], it's what Escape and
		// Option-] send.
		if b := replies[:cut]; strings.HasSuffix(b, "\x1b]") || strings.HasSuffix(b, "\x1b") && replies[cut] != '\\' {
			continue
		}
		if typed != "ab" || strings.Join(colours, " ") != "false #ffffff true #000000" {
			t.Fatalf("cut at %d: typed %q, colours %v", cut, typed, colours)
		}
	}
}

func TestKeysByWord(t *testing.T) {
	if got := keyNames(keysOf([]byte("\x1bb\x1b[1;3C\x1b\x7f\x17\x1b"))); got != "word-left word-right word-delete ctrl-w esc" {
		t.Fatal(got)
	}
	a := &App{w: 80, h: 24, scr: NewScreen(80, 24)}
	d := &dialog{fields: []*field{{label: "Name", value: "one two-three four"}}}
	a.openDialog(d)
	f := d.fields[0]
	d.key(a, []key{{name: "word-left"}, {name: "word-left"}, {name: "word-delete"}})
	if f.value != "one three four" || f.cursor != 4 {
		t.Fatalf("%q, cursor %d", f.value, f.cursor)
	}
	d.key(a, []key{{name: "word-right"}, {name: "ctrl-k"}})
	if f.value != "one three" || f.cursor != 9 {
		t.Fatalf("%q, cursor %d", f.value, f.cursor)
	}
}

// Text pasted into a field is one line of it; where letters are commands,
// a paste does nothing.
func TestPasteIntoOverlays(t *testing.T) {
	a := &App{w: 80, h: 24, scr: NewScreen(80, 24)}
	a.openPrompt("Rename Tab", "Name", "", func(string) { t.Error("submitted") })
	d := a.overlay.(*dialog)
	a.input([]event{{kind: evPaste, data: []byte("two\r\nlines\there\n")}})
	if d.fields[0].value != "two lines here" || a.overlay != overlay(d) {
		t.Fatalf("%q, %T", d.fields[0].value, a.overlay)
	}
	a.openSettings()
	a.input([]event{{kind: evPaste, data: []byte("q")}})
	if a.overlay == nil {
		t.Error("a pasted q closed Settings")
	}
}

// Every size of window draws, and in a short one all the help and every
// setting can be reached, with the buttons on screen.
func TestOverlaysFitShortWindows(t *testing.T) {
	a := needsApp(nil)
	a.selTab, a.focus = "t1", "p1"
	for _, h := range []int{1, 5, 12, 24, 60} {
		for _, w := range []int{1, 10, 40, 80, 300} {
			a.w, a.h, a.scr = w, h, NewScreen(w, h)
			a.flash(strings.Repeat("a long message ", 20))
			for _, open := range []func(){a.openHelp, a.openSettings, a.openPalette} {
				open()
				a.overlay.draw(a)
				a.drawToast()
			}
		}
	}
	a.w, a.h, a.scr = 80, 24, NewScreen(80, 24)
	a.openHelp()
	d := a.overlay.(*dialog)
	if _, ok := d.buttons(a); ok.y >= a.h {
		t.Fatalf("Done is on row %d of %d", ok.y, a.h)
	}
	for range d.lines {
		d.key(a, []key{{name: "down"}})
	}
	if d.top+d.rows(a) != len(d.lines) {
		t.Fatalf("scrolled to %d of %d lines", d.top+d.rows(a), len(d.lines))
	}
	a.openSettings()
	v := a.overlay.(*settingsView)
	if r := v.frame(a); r.y+r.h > a.h {
		t.Fatalf("Settings ends on row %d of %d", r.y+r.h, a.h)
	}
	v.key(a, []key{{name: "up"}}) // round to the last
	v.draw(a)
	if v.sel != len(v.items)-1 || v.sel >= v.top+v.rows(a) {
		t.Fatalf("row %d selected, showing %d–%d", v.sel, v.top, v.top+v.rows(a))
	}
}

func TestToolSettingsAreNamed(t *testing.T) {
	for i, s := range toolSettings() {
		if s.label == "Tools: " {
			t.Errorf("%s has no name in Settings", hammockconfig.Tools[i])
		}
	}
}

// A message wider than the window keeps its beginning.
func TestLongToastIsCutAtItsEnd(t *testing.T) {
	a := needsApp(nil)
	a.w, a.h, a.scr = 40, 10, NewScreen(40, 10)
	a.flash("Couldn't start it: " + strings.Repeat("x", 80))
	a.anim.get("toast", gentle).from(1)
	a.toastAt = time.Now()
	a.drawToast()
	var row string
	for x := range a.w {
		row += a.scr.Get(x, a.h-2).Ch
	}
	if !strings.Contains(row, "Couldn't start it: x") || !strings.Contains(row, "…") {
		t.Fatalf("%q", row)
	}
}

// The sidebar scrolls to the tab you go to, and no further than its end.
func TestSidebarScroll(t *testing.T) {
	a := needsApp(nil)
	a.w, a.h, a.scr = 100, 8, NewScreen(100, 8)
	shows := func(id string) bool {
		a.zones = nil
		a.drawSidebar()
		return slices.ContainsFunc(a.zones, func(z zone) bool { return z.kind == zTab && z.id == id })
	}
	a.selTab = "t6"
	if !shows("t6") {
		t.Fatal("the selected tab is out of sight")
	}
	a.sideScroll = 500
	if a.selTab = "t5"; !shows("t5") || a.sideScroll > 5 {
		t.Fatalf("scrolled %d past the end", a.sideScroll)
	}
	a.selTab = "t1"
	if !shows("t1") {
		t.Fatal("didn't scroll back up")
	}
	// Out of sight in one layout, and back.
	a.selTab = "t6"
	shows("t6")
	a.prefs.Layout = "horizontal"
	shows("t6")
	a.sideScroll = 0
	a.prefs.Layout = ""
	if !shows("t6") {
		t.Fatal("the selected tab is out of sight after changing layout")
	}
}

func menuLabels(items []menuItem) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.label)
	}
	return out
}

// Needs You offers Dismiss for an agent that's finished, not one asking.
func TestNeedsMenuDismiss(t *testing.T) {
	a := needsApp(map[string]pb.AgentState{"p1": waiting, "p2": finished}, "p1", "p2")
	for id, want := range map[string]bool{"at_p1": false, "at_p2": true} {
		a.needsMenu(id, 1, 1)
		if got := slices.Contains(menuLabels(a.overlay.(*menu).items), "Dismiss"); got != want {
			t.Errorf("%s: Dismiss offered %v, want %v", id, got, want)
		}
	}
}

func TestTabGitItems(t *testing.T) {
	a := &App{}
	for _, c := range []struct {
		git  *pb.TabGit
		want string
	}{
		{nil, ""},
		{&pb.TabGit{Branch: "pricing"}, "Copy Branch Name"},
		{&pb.TabGit{Branch: "pricing", Pr: &pb.PullRequest{Number: 42, Url: "https://github.com/acme/widgets/pull/42"}},
			"Open Pull Request,Copy Pull Request Link,Copy Branch Name"},
	} {
		if got := strings.Join(menuLabels(a.gitItems(&pb.Tab{Git: c.git})), ","); got != c.want {
			t.Errorf("%v: %q, want %q", c.git, got, c.want)
		}
	}
}

// Send Failures to Agent is offered while checks fail, for the agent the
// tab's row stands for, else its focused one, else its first.
func TestFailuresAgent(t *testing.T) {
	agent := func(id, harness string) *pb.Pane {
		return &pb.Pane{Id: id, Agent: &pb.Agent{Harness: harness, State: pb.AgentState_AGENT_STATE_IDLE, Seen: true}}
	}
	working := agent("w", "codex")
	working.Agent.State = pb.AgentState_AGENT_STATE_WORKING
	a := &App{groups: []*pb.Group{{Id: "g"}}, panes: map[string]*pb.Pane{"sh": {Id: "sh"}, "prog": agent("prog", ""), "a": agent("a", "claude"), "b": agent("b", "codex"), "w": working}}
	tab := func(state pb.PullRequestChecks_State, focused string, ids ...string) *pb.Tab {
		split := &pb.Split{}
		for _, id := range ids {
			split.Children = append(split.Children, &pb.Layout{Node: &pb.Layout_PaneId{PaneId: id}})
		}
		return &pb.Tab{GroupId: "g", FocusedPaneId: focused, Layout: &pb.Layout{Node: &pb.Layout_Split{Split: split}},
			Git: &pb.TabGit{Pr: &pb.PullRequest{Number: 42, Checks: &pb.PullRequestChecks{State: state}}}}
	}
	const failing = pb.PullRequestChecks_STATE_FAILING
	for _, c := range []struct {
		tab  *pb.Tab
		want string
	}{
		{tab(failing, "b", "a", "b"), "b"},
		{tab(failing, "a", "a", "w"), "w"},
		{tab(failing, "sh", "sh", "prog", "a", "b"), "a"},
		{tab(failing, "sh", "sh", "prog"), ""},
		{tab(pb.PullRequestChecks_STATE_RUNNING, "a", "a"), ""},
	} {
		if got := a.failuresAgent(c.tab).GetId(); got != c.want {
			t.Errorf("%v: %q, want %q", c.tab, got, c.want)
		}
		if offered := slices.Contains(menuLabels(a.gitItems(c.tab)), "Send Failures to Agent"); offered != (c.want != "") {
			t.Errorf("%v: offered %v", c.tab, offered)
		}
	}
}

func TestPalettePages(t *testing.T) {
	a := needsApp(nil)
	a.openPalette()
	p := a.overlay.(*palette)
	p.draw(a)
	p.key(a, []key{{name: "pgdown"}})
	if p.sel != min(p.rows(a), len(p.items)-1) {
		t.Errorf("Page Down: %d", p.sel)
	}
	if p.key(a, []key{{name: "end"}}); p.sel != len(p.items)-1 {
		t.Errorf("End: %d of %d", p.sel, len(p.items))
	}
	if p.key(a, []key{{name: "home"}}); p.sel != 0 {
		t.Errorf("Home: %d", p.sel)
	}
}
