package tui

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// Opening links, as the Mac app does: web and mail links open; a file
// opens unless it's a program or an app (shown in Finder instead); any
// other scheme (another app's, which could do anything) asks first.

type linkAction int

const (
	linkOpen   linkAction = iota // hand it to `open`
	linkReveal                   // show the file in Finder
	linkAsk                      // ask before opening
)

// launchable are kinds of file that run something when opened.
var launchable = map[string]bool{
	".app": true, ".command": true, ".tool": true, ".terminal": true, ".workflow": true, ".action": true,
	".pkg": true, ".mpkg": true, ".scpt": true, ".scptd": true, ".applescript": true, ".jar": true,
	".fileloc": true, ".inetloc": true, ".webloc": true,
}

// classifyLink says what opening u does, and for a file its path.
func classifyLink(u string) (linkAction, string) {
	pu, err := url.Parse(u)
	if err != nil {
		return linkAsk, ""
	}
	switch strings.ToLower(pu.Scheme) {
	case "http", "https", "mailto":
		return linkOpen, ""
	case "file":
		path := filepath.Clean(pu.Path)
		if pu.Path == "" || (pu.Host != "" && pu.Host != "localhost") {
			return linkAsk, ""
		}
		if launchable[strings.ToLower(filepath.Ext(path))] {
			return linkReveal, path
		}
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
			return linkReveal, path
		}
		return linkOpen, path
	}
	return linkAsk, ""
}

// openLink opens u by the rules above. Where nothing can open it (a
// server reached over SSH, with no desktop), it's copied instead: your own
// terminal's clipboard is where it's useful.
func (a *App) openLink(u string) {
	action, path := classifyLink(u)
	opener := linkOpener()
	if opener == "" {
		if path != "" && action != linkAsk {
			u = path
		}
		a.copyText(u)
		a.flash("Copied: " + u)
		return
	}
	switch action {
	case linkOpen:
		if path != "" {
			_ = launch(opener, path)
		} else {
			_ = launch(opener, u)
		}
	case linkReveal:
		if runtime.GOOS == "darwin" {
			_ = launch(opener, "-R", path)
			a.flash("Shown in Finder: " + filepath.Base(path))
		} else {
			_ = launch(opener, filepath.Dir(path))
			a.flash("Opened: " + filepath.Dir(path))
		}
	case linkAsk:
		lines := []string{"This link opens another app:", ""}
		for r := []rune(u); len(r) > 0; {
			n := min(len(r), 60)
			lines = append(lines, string(r[:n]))
			r = r[n:]
		}
		a.openDialog(&dialog{title: "Open Link?", okLabel: "Open", confirm: true, lines: lines,
			submit: func([]string) { _ = launch(opener, u) }})
	}
}

// launch starts a program and lets it be, collecting it when it ends.
func launch(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// linkOpener is what opens links here: open on a Mac; xdg-open on a Linux
// desktop; nothing over SSH or without a display.
func linkOpener() string {
	if runtime.GOOS == "darwin" {
		return "open"
	}
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return ""
	}
	if p, err := exec.LookPath("xdg-open"); err == nil {
		return p
	}
	return ""
}

// canReveal says whether Reveal in Finder works here: on the Mac at hand,
// not one reached over SSH, for a Group of this computer's.
func (a *App) canReveal(g *pb.Group) bool {
	return runtime.GOOS == "darwin" && os.Getenv("SSH_CONNECTION") == "" && g != nil && g.HostUserId == ""
}

// revealInFinder shows paths in the Finder, selected.
func (a *App) revealInFinder(paths ...string) {
	if err := launch("open", append([]string{"-R"}, paths...)...); err != nil {
		a.flash("Couldn't show it in Finder: " + err.Error())
	}
}

// panePaths is what Copy Path and Reveal in Finder use, as in the apps
// (Pane.paths): an editor's file, a files pane's selection (or its folder),
// a diff's repository, a terminal's current folder. None for the rest (a
// browser, a simulator, a log).
func panePaths(p *pb.Pane) []string {
	var all []string
	switch p.GetKind() {
	case pb.PaneKind_PANE_KIND_EDITOR:
		all = []string{p.GetEditor().GetPath()}
	case pb.PaneKind_PANE_KIND_FILES:
		if all = p.GetFiles().GetSelected(); len(all) == 0 {
			all = []string{p.GetFiles().GetRoot()}
		}
	case pb.PaneKind_PANE_KIND_DIFF:
		all = []string{p.GetDiff().GetRepo()}
	case pb.PaneKind_PANE_KIND_TERMINAL, pb.PaneKind_PANE_KIND_UNSPECIFIED:
		if p.GetLog() == nil {
			all = []string{p.GetCwd()}
		}
	}
	var out []string
	for _, s := range all {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// pathItems are a pane's Copy Path and Reveal in Finder, for its menu and
// the palette.
func (a *App) pathItems(id string) []menuItem {
	paths := panePaths(a.panes[id])
	if len(paths) == 0 {
		return nil
	}
	items := []menuItem{{label: "Copy Path", run: func() { a.copyText(strings.Join(paths, "\n")) }}}
	if a.canReveal(a.paneGroup(id)) {
		items = append(items, menuItem{label: "Reveal in Finder", run: func() { a.revealInFinder(paths...) }})
	}
	return items
}

// groupFolder is where a Group works: its folder, else its last focused
// pane's, else home.
func (a *App) groupFolder(g *pb.Group) string {
	if g.Folder != "" {
		return g.Folder
	}
	if p := a.panes[g.LastFocusedPaneId]; p != nil && p.Cwd != "" {
		return p.Cwd
	}
	home, _ := os.UserHomeDir()
	return home
}
