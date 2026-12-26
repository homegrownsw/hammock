package tui

import (
	"cmp"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/term"
	"google.golang.org/protobuf/proto"

	"github.com/homegrownsw/hammock/internal/agents"
	"github.com/homegrownsw/hammock/internal/client"
	"github.com/homegrownsw/hammock/internal/hammockconfig"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

const prefixKey = 0x02 // Ctrl-B

type rect struct{ x, y, w, h int }

func (r rect) contains(x, y int) bool { return x >= r.x && y >= r.y && x < r.x+r.w && y < r.y+r.h }

// App is a running TUI session: the Mac app's layout (a sidebar of Groups
// and tabs, a toolbar, the selected tab's panes with headers) drawn in the
// terminal, driven by keyboard and mouse.
type App struct {
	c      *link
	redial Dialer          // connects again when the connection drops (reconnect.go)
	stop   context.Context // done when the TUI quits
	// hmkd went away: the panes are dimmed while it's dialled again.
	offline bool
	in      *os.File
	out     io.Writer
	scr     *Screen
	w       int
	h       int
	th      theme

	groups       []*pb.Group
	tabs         map[string]*pb.Tab
	panes        map[string]*pb.Pane
	attention    []*pb.AttentionItem
	grants       []*pb.GrantRequest
	computers    *pb.Computers           // linked computers (computers.go)
	me           string                  // this daemon's user id
	linkReqs     []*pb.LinkRequest       // links showing a code (computers.go)
	linkShown    map[string]bool         // link requests already put in front of you
	linking      bool                    // this TUI asked to link a computer (computers.go)
	schedules    map[string]*pb.Schedule // scheduled tasks, here and on linked computers (schedules.go)
	closedGroups []*pb.ClosedGroup       // Groups closed here that can come back, newest first (closedgroups.go)

	selTab     string
	opened     map[string]int64    // when this TUI last showed each tab (Unix ms; not kept across runs): the palette lists recent ones first
	openedTab  string              // the tab opened was last noted for
	selGroup   string              // a Group without tabs, shown while no tab is selected
	shownKept  map[string][]string // the tabs each collapsed Group kept when its rows last settled (visibleTabs)
	focus      string
	terms      map[string]*paneTerm
	sizes      map[string][2]int
	prefix     bool
	dirty      bool
	actions    chan func()
	ended      chan struct{} // closed as loop returns: nothing takes actions after
	pendingTab string
	focusCarry string // a Group you just made while focused: Focus moves to it (groupfocus.go)
	// openingEmpty: an empty state's New Terminal is on its way (asked, not
	// yet answered), so another Return doesn't open a second.
	openingEmpty bool
	quit         bool

	// UI state
	prefs      prefs
	cfg        *config
	anim       *springs
	frame      int       // frames since started, by the clock: what the glyphs turn by
	started    time.Time // when the loop began
	glyphDrawn int       // the glyph beat (frame/glyphBeat) last drawn
	deviceAt   time.Time // when a Device pane's minutes were last due a redraw
	zones      []zone
	prevZones  []zone
	pointer    string // mouse pointer shape last set (OSC 22)
	mouseX     int
	mouseY     int
	hover      string // key of the zone under the mouse
	drag       *drag
	sel        *selection
	lastClick  time.Time
	clickCount int
	mousePane  string // pane a press was forwarded to, so its release goes there too
	overlay    overlay
	under      overlay // drawn, still, under overlay: the automation editor a menu or prompt of it opened from
	toast      string
	toastAt    time.Time
	toastFor   time.Duration          // how long it shows: longer for an error (flash.go)
	pics       pictures               // Groups' pictures, as Kitty images
	live       map[string]*liveView   // browser and simulator panes drawn as pictures
	editors    map[string]*editorView // editor panes on screen (editor.go)
	// The terminal, for handing it to an external editor and back
	// (external.go): its reader, its fd and its mode before the TUI.
	tty        *ttyReader
	fd         int
	rawOld     *term.State
	suspended  bool        // an external editor has the terminal
	ext        *extSession // the editor pane open in it
	extShown   string      // the pane last sent there (not again until focus leaves it)
	livePress  string      // the live pane a click went to, for its drag and release
	cellW      int         // the terminal's cell size in pixels
	cellH      int
	sideScroll int
	sideShown  string // the selected tab, layout and focused Group the sidebar last scrolled to it in
	dividers   []divider
	paneRects  map[string]rect
	layoutSent time.Time
	// Floating panes (floating.go): each one's card (border included), what
	// to draw in order (the splits, then the floats back to front), a float
	// being moved or resized, and where a drag with Alt held would dock it.
	floatCards map[string]rect
	paneOrder  []string
	floatLive  map[string]rect
	dock       *dockTarget
}

// Run takes over the terminal on in/out until the user quits. When the
// connection to hmkd drops, it stays up and dials it again with redial (nil:
// it waits to be quit).
func Run(c *client.Client, redial Dialer, in *os.File, out io.Writer) error {
	if !Available {
		_, err := newPaneTerm(1, 1)
		return err
	}
	fd := int(in.Fd())
	old, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	io.WriteString(out, ttyEnter)
	hammockconfig.Warn = func(string, ...any) {} // its stderr is this screen
	defer func() {
		io.WriteString(out, ttyLeave)
		term.Restore(fd, old)
	}()

	stdin := make(chan []byte, 64)
	tty, err := newTTYReader(in, stdin)
	if err != nil {
		return err
	}
	bg, fg, _, rest := queryColors(func(s string) { io.WriteString(out, s) }, stdin)

	w, h, _ := term.GetSize(fd)
	a := &App{
		c: newLink(c), redial: redial, in: in, out: out, w: w, h: h, scr: NewScreen(w, h), th: newTheme(bg, fg),
		tabs: map[string]*pb.Tab{}, panes: map[string]*pb.Pane{},
		terms: map[string]*paneTerm{}, sizes: map[string][2]int{},
		actions: make(chan func(), 64), ended: make(chan struct{}), anim: newSprings(), prefs: loadPrefs(), cfg: newConfig(),
		paneRects: map[string]rect{}, floatCards: map[string]rect{}, floatLive: map[string]rect{},
		editors: map[string]*editorView{}, tty: tty, fd: fd, rawOld: old,
	}
	a.live = map[string]*liveView{}
	a.cellW, a.cellH = cellPixels(fd)
	ctx := context.Background()
	r, err := c.Call(ctx, &pb.ClientMessage{Msg: &pb.ClientMessage_Subscribe{Subscribe: &pb.Subscribe{}}})
	if err != nil {
		return err
	}
	a.apply(r.GetState())
	// Clients dialled again are the TUI's to close; c is its caller's.
	defer func() {
		if cur := a.c.client(); cur != c {
			cur.Close()
		}
	}()
	return a.loop(stdin, rest)
}

func (a *App) loop(stdin <-chan []byte, initial []byte) error {
	defer a.dropLive()
	if a.ended != nil {
		defer close(a.ended)
	}
	stop, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.stop = stop
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	defer signal.Stop(winch)
	// Ended from outside: it leaves as ⌃B q does, so the terminal is put
	// back (Run). An interrupt while $EDITOR has the terminal is the editor's.
	end := make(chan os.Signal, 1)
	signal.Notify(end, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	defer signal.Stop(end)

	var parser inputParser
	if len(initial) > 0 {
		a.input(parser.parse(initial))
	}
	// It ticks at frame rate while there's anything to draw, and otherwise
	// only when the next periodic duty is due (nextTick).
	a.started = time.Now()
	tick := time.NewTicker(frameTime)
	defer tick.Stop()
	period := frameTime
	a.syncPanes()
	a.dirty = true
	for !a.quit {
		var events <-chan *pb.ServerMessage // none while it's away
		if !a.offline {
			events = a.c.client().Events
		}
		ticked := false
		select {
		case ev, ok := <-events:
			if !ok {
				a.lost()
			} else {
				a.handle(ev)
			}
		case b, ok := <-stdin:
			if !ok {
				return nil
			}
			a.input(parser.parse(b))
		case f := <-a.actions:
			f()
			a.dirty = true
		case sig := <-end:
			a.quit = a.quit || sig != syscall.SIGINT || !a.suspended
		case <-winch:
			if !a.suspended { // else resumeTTY measures it again
				if w, h, err := term.GetSize(int(a.in.Fd())); err == nil {
					a.w, a.h = w, h
				}
				a.cellW, a.cellH = cellPixels(int(a.in.Fd()))
				a.scr = NewScreen(a.w, a.h)
				a.syncPanes()
				a.dirty = true
			}
		case <-tick.C:
			ticked = true
			now := time.Now()
			// By the clock, not the ticks: while only a working agent's
			// glyph moves, it ticks once a glyph beat, not every frame.
			a.frame = int(now.Sub(a.started) / frameTime)
			// Not while a read waits in stdin (a slow frame let the tick
			// win the select): it may be the rest of what's held.
			if len(stdin) == 0 {
				if ev := parser.stale(now); ev != nil {
					a.input(ev)
				}
			}
			a.pollLive()
			a.editorTick()
			a.checkExternal()
			if a.cfg.poll() {
				a.dirty = true
			}
			if now.Sub(a.deviceAt) >= deviceRedraw {
				a.deviceAt = now
				if a.deviceDriven() {
					a.dirty = true // a Device pane's minutes left
				}
			}
			moving := a.anim.step()
			// Spinners and the working arc keep a slow beat; springs run at frame rate.
			if moving || a.dirty || (a.hasLiveGlyphs() && a.frame/glyphBeat != a.glyphDrawn) || a.toastVisible() {
				a.dirty = false
				a.glyphDrawn = a.frame / glyphBeat
				a.render()
			}
		}
		// Anything that happened is seen to on the next frame; after a tick,
		// it sleeps until the next one is due.
		if d := frameTime; ticked {
			d = a.nextTick(&parser, time.Now())
			if d != period || period != frameTime {
				tick.Reset(d) // idle: again from now, to its next deadline
				period = d
			}
		} else if period != frameTime {
			tick.Reset(d)
			period = d
		}
	}
	return nil
}

// frameTime is a frame at fps; deviceRedraw, how often a Device pane's
// minutes left are drawn again while an agent drives it.
const (
	frameTime    = time.Second / fps
	deviceRedraw = 15 * time.Second
	glyphBeat    = 6 // how many frames apart a working agent's glyph is drawn
)

// nextTick is how long the loop may wait before its next tick: a frame while
// something draws (a spring moving, the screen to redraw, a toast), else
// until the soonest periodic duty is due (a working agent's next glyph beat,
// a held input sequence, a settled editor selection, a live pane's next
// picture, a Device pane's minutes, the config file's check), never less
// than a frame. Everything else that needs a tick (a daemon event, a key, an
// action from another goroutine) wakes the loop, which then ticks within a
// frame.
func (a *App) nextTick(p *inputParser, now time.Time) time.Duration {
	if a.dirty || a.anim.moving() || a.toastVisible() {
		return frameTime
	}
	next := a.cfg.checked.Add(configPoll)
	soon := func(t time.Time) {
		if t.Before(next) {
			next = t
		}
	}
	if a.hasLiveGlyphs() {
		beat := glyphBeat * frameTime
		soon(now.Add(beat - now.Sub(a.started)%beat))
	}
	if at, ok := p.staleAt(); ok {
		soon(at)
	}
	for _, v := range a.editors {
		// Unconfirmed, its confirmation (an event) wakes the loop.
		if !v.selAt.IsZero() && v.doc.confirmed() {
			soon(v.selAt.Add(selSettle))
		}
	}
	for id, lv := range a.live {
		if _, on := a.paneRects[id]; on && !lv.busy && liveWanted(a.panes[id]) {
			soon(lv.at.Add(liveInterval(a.panes[id], lv.fails, lv.still)))
		}
	}
	if a.deviceDriven() {
		soon(a.deviceAt.Add(deviceRedraw))
	}
	return max(next.Sub(now), frameTime)
}

// ---------- state ----------

func (a *App) apply(u *pb.StateUpdate) {
	if u == nil {
		return
	}
	// The selected tab's Group: shown, empty, if that tab was its last.
	selGroupBefore := a.currentGroup()
	if u.Full {
		a.groups, a.tabs, a.panes, a.attention = nil, map[string]*pb.Tab{}, map[string]*pb.Pane{}, nil
		a.grants = nil
	}
	for _, s := range u.Groups {
		if i := slices.IndexFunc(a.groups, func(x *pb.Group) bool { return x.Id == s.Id }); i >= 0 {
			a.groups[i] = s
		} else {
			a.groups = append(a.groups, s)
		}
	}
	a.groups = slices.DeleteFunc(a.groups, func(s *pb.Group) bool { return slices.Contains(u.DeletedGroupIds, s.Id) })
	slices.SortFunc(a.groups, func(x, y *pb.Group) int { return int(x.Order - y.Order) })
	for _, t := range u.Tabs {
		a.tabs[t.Id] = t
	}
	for _, id := range u.DeletedTabIds {
		delete(a.tabs, id)
	}
	for _, p := range u.Panes {
		a.panes[p.Id] = p
	}
	for _, id := range u.DeletedPaneIds {
		delete(a.panes, id)
	}
	for _, at := range u.Attention {
		if !u.Full && !slices.ContainsFunc(a.attention, func(x *pb.AttentionItem) bool { return x.Id == at.Id }) {
			a.pulse("needs:" + at.Id) // new to Needs You
		}
		a.attention = slices.DeleteFunc(a.attention, func(x *pb.AttentionItem) bool { return x.Id == at.Id })
		a.attention = append([]*pb.AttentionItem{at}, a.attention...)
	}
	a.attention = slices.DeleteFunc(a.attention, func(x *pb.AttentionItem) bool { return slices.Contains(u.ClearedAttentionIds, x.Id) })
	for _, g := range u.Grants {
		if !slices.ContainsFunc(a.grants, func(x *pb.GrantRequest) bool { return x.Id == g.Id }) {
			if !u.Full {
				a.pulse("grant:" + g.Id)
			}
			a.grants = append([]*pb.GrantRequest{g}, a.grants...)
		}
	}
	a.grants = slices.DeleteFunc(a.grants, func(x *pb.GrantRequest) bool { return slices.Contains(u.ResolvedGrantIds, x.Id) })
	if u.Computers != nil {
		a.setComputers(u.Computers)
	}
	a.applyLinkRequests(u)
	a.applySchedules(u)
	a.applyClosedGroups(u)

	if a.pendingTab != "" {
		if t := a.tabs[a.pendingTab]; t != nil {
			a.selTab, a.focus, a.pendingTab = t.Id, t.FocusedPaneId, ""
		}
	}
	if _, ok := a.tabs[a.selTab]; !ok {
		if a.selTab != "" && selGroupBefore != "" {
			a.selGroup = selGroupBefore
		}
		a.selTab = ""
		if g := a.group(a.selGroup); g != nil && len(g.TabIds) > 0 {
			// A tab arrived in the empty Group you're on: show it.
			if _, ok := a.tabs[g.TabIds[0]]; ok {
				a.selTab, a.selGroup = g.TabIds[0], ""
			}
		} else if g == nil {
			a.selGroup = ""
		}
		if a.selGroup == "" && a.selTab == "" {
			for _, s := range a.groups {
				if len(s.TabIds) > 0 {
					a.selTab = s.TabIds[0]
					break
				}
			}
		}
	}
	a.keepGroupFocus()
	a.noteOpened()
	if t := a.tabs[a.selTab]; t != nil && !slices.Contains(shownIDs(t), a.focus) {
		a.focus = t.FocusedPaneId
	}
	a.syncPanes()
	a.dirty = true
}

func (a *App) handle(ev *pb.ServerMessage) {
	switch m := ev.Msg.(type) {
	case *pb.ServerMessage_State:
		a.apply(m.State)
	case *pb.ServerMessage_PaneSnapshot:
		if t := a.terms[m.PaneSnapshot.PaneId]; t != nil {
			t.reset(int(m.PaneSnapshot.Cols), int(m.PaneSnapshot.Rows))
			t.write(m.PaneSnapshot.Data)
			a.dirty = true
		}
	case *pb.ServerMessage_PaneOutput:
		if t := a.terms[m.PaneOutput.PaneId]; t != nil {
			t.write(m.PaneOutput.Data)
			a.dirty = true
		}
	case *pb.ServerMessage_EditorUpdate:
		a.editorUpdate(m.EditorUpdate)
	case *pb.ServerMessage_DevicePaired:
		a.flash(m.DevicePaired.Name + " paired")
	}
}

// showPairing asks the Mac app to show its pairing code (the secret stays
// on the Mac's screen).
func (a *App) showPairing() {
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_ShowPairing{ShowPairing: &pb.ShowPairing{}}}, func(r *pb.ServerMessage) {
		a.flash("Showing the pairing code on " + r.GetShowPairing().GetHostName())
	})
}

// showHammockKey says what this Mac's Hammock Key is: its fingerprint, who
// approves it, and where its public key is. Creating and deleting it, with
// Touch ID, are the Mac app's and hmk key's.
func (a *App) showHammockKey() {
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_HammockKeyCommand{HammockKeyCommand: &pb.HammockKeyCommand{Op: pb.HammockKeyCommand_OP_STATUS}}}, func(r *pb.ServerMessage) {
		st := r.GetHammockKeyStatus()
		var lines []string
		switch {
		case st.GetExists():
			approve := "Touch ID on the Mac"
			for _, ap := range st.Approvers {
				approve += ", " + ap.Name
			}
			lines = []string{
				"An SSH key in the Mac's Secure Enclave that signs only when you approve.",
				"",
				"Fingerprint  " + st.Fingerprint,
				"Public key   " + st.PublicKeyPath,
				"Approve with " + approve,
				"",
				"hmk key pub prints it; hmk key copy-id HOST adds it to a server.",
			}
		case st.GetError() != "":
			lines = []string{st.Error}
		default:
			lines = []string{"No Hammock Key on this Mac yet.", "", "Create one in Settings ▸ SSH on the Mac, or with hmk key create."}
		}
		a.openDialog(&dialog{title: "Hammock Key", okLabel: "Done", lines: lines})
	})
}

func layoutIDs(l *pb.Layout) []string {
	if l == nil {
		return nil
	}
	if id := l.GetPaneId(); id != "" {
		return []string{id}
	}
	var out []string
	for _, c := range l.GetSplit().GetChildren() {
		out = append(out, layoutIDs(c)...)
	}
	return out
}

// syncPanes attaches the selected tab's panes and keeps their sizes in step
// with the layout.
func (a *App) syncPanes() {
	rects := map[string]rect{}
	a.floatCards, a.paneOrder = map[string]rect{}, nil
	if t := a.tabs[a.selTab]; t != nil {
		a.dividers = a.dividers[:0]
		area := a.splitArea(t)
		a.layoutPanes(t.Layout, area, rects, nil)
		a.paneOrder = layoutIDs(t.Layout)
		a.placeFloats(t, area, rects)
	}
	a.paneRects = rects
	defer a.syncEditors(rects)
	ctx := context.Background()
	for id, t := range a.terms {
		if _, ok := rects[id]; !ok {
			t.close()
			delete(a.terms, id)
			delete(a.sizes, id)
			_ = a.c.Send(ctx, &pb.ClientMessage{Msg: &pb.ClientMessage_DetachPane{DetachPane: &pb.DetachPane{PaneId: id}}})
		}
	}
	for id, r := range rects {
		if p := a.panes[id]; p != nil && !isTerm(p) {
			continue
		}
		cols, rows := r.w, max(r.h-1, 1) // the header takes a row
		if _, ok := a.terms[id]; !ok {
			pt, err := newPaneTerm(cols, rows)
			if err != nil {
				a.flash(err.Error())
				continue
			}
			a.terms[id] = pt
			_ = a.c.Send(ctx, &pb.ClientMessage{Msg: &pb.ClientMessage_Resize{Resize: &pb.Resize{PaneId: id, Cols: uint32(cols), Rows: uint32(rows)}}})
			_ = a.c.Send(ctx, &pb.ClientMessage{Msg: &pb.ClientMessage_AttachPane{AttachPane: &pb.AttachPane{PaneId: id}}})
			a.sizes[id] = [2]int{cols, rows}
			continue
		}
		if a.sizes[id] != [2]int{cols, rows} {
			a.sizes[id] = [2]int{cols, rows}
			_ = a.c.Send(ctx, &pb.ClientMessage{Msg: &pb.ClientMessage_Resize{Resize: &pb.Resize{PaneId: id, Cols: uint32(cols), Rows: uint32(rows)}}})
		}
		if p := a.panes[id]; p != nil {
			a.terms[id].resize(int(p.Cols), int(p.Rows))
		}
	}
}

// ---------- names ----------

// tabTitle is the tab's name, else what its work looks like (an agent's
// session title, the branch); failing those, a browser tab is named after its
// page and a simulator after its device.
func (a *App) tabTitle(t *pb.Tab) string {
	if t.Name == "" {
		// A tab of one named pane goes by its name.
		if p := a.panes[t.FocusedPaneId]; p != nil && p.Name != "" && len(layoutIDs(t.Layout)) == 1 {
			return p.Name
		}
	}
	if t.Name == "" && t.AutoName == "" {
		if p := a.panes[t.FocusedPaneId]; p != nil && !isTerm(p) {
			if p.Title != "" {
				return p.Title
			}
			return "New Tab"
		}
	}
	return client.TabTitle(t, a.group(t.GroupId))
}

func (a *App) groupTitle(s *pb.Group) string { return client.GroupTitle(s, a.groups, a.panes) }

func (a *App) group(id string) *pb.Group {
	for _, s := range a.groups {
		if s.Id == id {
			return s
		}
	}
	return nil
}

func shortPath(p string) string {
	if home, _ := os.UserHomeDir(); home != "" && (p == home || strings.HasPrefix(p, home+"/")) {
		return "~" + p[len(home):]
	}
	return p
}

// ---------- actions ----------

func (a *App) flash(msg string) {
	msg, isErr := readableFlash(msg)
	a.toast, a.toastAt, a.dirty = msg, time.Now(), true
	a.toastFor = flashFor
	if isErr {
		a.toastFor = errorFlashFor
	}
	a.anim.get("toast", gentle).from(0)
}

func (a *App) toastVisible() bool { return a.toast != "" && time.Since(a.toastAt) < a.toastFor }

// do has f run on the loop, from another goroutine: false, and f never
// runs, once the loop has ended (the TUI quit), rather than waiting for
// it for good.
func (a *App) do(f func()) bool {
	select {
	case a.actions <- f:
		return true
	case <-a.ended:
		return false
	}
}

// hasGroup says, from another goroutine, whether Group id has come, and
// whether the loop still runs to say (on).
func (a *App) hasGroup(id string) (found, on bool) {
	ch := make(chan bool, 1)
	if !a.do(func() { ch <- a.group(id) != nil }) {
		return false, false
	}
	select {
	case found = <-ch:
		return found, true
	case <-a.ended:
		return false, false
	}
}

func (a *App) call(m *pb.ClientMessage, then func(*pb.ServerMessage)) { a.callDone(m, then, nil) }

// callDone is call, with done run once it's answered, either way (after
// then, or the error's flash).
func (a *App) callDone(m *pb.ClientMessage, then func(*pb.ServerMessage), done func()) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		r, err := a.c.Call(ctx, m)
		a.do(func() {
			if done != nil {
				defer done()
			}
			if err != nil {
				a.flash("⚠ " + err.Error())
				return
			}
			if then != nil {
				then(r)
			}
		})
	}()
}

func (a *App) send(b []byte) {
	if a.focus == "" || len(b) == 0 {
		return
	}
	if v := a.focusedEditor(); v != nil {
		a.editorInput(v, b)
		return
	}
	if p := a.panes[a.focus]; isTVPane(p) {
		a.tvInput(a.focus, b)
		return
	}
	if p := a.panes[a.focus]; p != nil && !isTerm(p) {
		return
	}
	if a.runAgainOnReturn(b) {
		return
	}
	if t := a.terms[a.focus]; t != nil {
		t.scrollToBottom() // typing returns to the live screen
	}
	a.sel = nil
	_ = a.c.Send(context.Background(), &pb.ClientMessage{Msg: &pb.ClientMessage_Input{Input: &pb.Input{PaneId: a.focus, Data: append([]byte(nil), b...)}}})
}

func (a *App) setFocus(id string) {
	if id == "" {
		return
	}
	a.focus = id
	a.dirty = true
	_ = a.c.Send(context.Background(), &pb.ClientMessage{Msg: &pb.ClientMessage_Focus{Focus: &pb.Focus{PaneId: id}}})
}

func (a *App) currentGroup() string {
	if t := a.tabs[a.selTab]; t != nil {
		return t.GroupId
	}
	if a.group(a.selGroup) != nil {
		return a.selGroup
	}
	if len(a.groups) > 0 {
		return a.groups[0].Id
	}
	return ""
}

// newTab opens a tab in group (a browser tab when url is set).
func (a *App) newTab(group, url string) { a.newTabDone(group, url, nil) }

// newTabDone is newTab, with done run once the tab's made, or making it
// failed.
func (a *App) newTabDone(group, url string, done func()) {
	create := func(group string) {
		spec := &pb.PaneSpec{}
		if url != "" {
			spec.Url = url
		}
		a.callDone(&pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: group, Pane: spec}}}, func(r *pb.ServerMessage) {
			a.selectTab(client.CreatedID(r))
		}, done)
	}
	if group == "" {
		group = a.currentGroup()
	}
	if group == "" {
		ok := false
		a.callDone(&pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "Home"}}}, func(r *pb.ServerMessage) {
			ok = true
			create(client.CreatedID(r))
		}, func() {
			if !ok && done != nil {
				done() // (else the tab's call does)
			}
		})
		return
	}
	create(group)
}

func (a *App) newGroup() { a.newGroupOn(a.filterComputer()) }

// openNewGroupInFolder asks for a folder, then makes an empty Group there,
// named after it, and shows it (New Group in Directory…).
func (a *App) openNewGroupInFolder() {
	a.openPrompt("New Group in Directory", "Folder", "~", func(v string) {
		if v == "" {
			return
		}
		dir := filepath.Clean(expandTilde(v))
		a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: filepath.Base(dir)}}}, func(r *pb.ServerMessage) {
			id := client.CreatedID(r)
			a.carryGroupFocus(id)
			a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_SetGroupFolder{SetGroupFolder: &pb.SetGroupFolder{GroupId: id, Folder: dir}}}, func(r *pb.ServerMessage) {
				if back := client.CreatedID(r); back != "" {
					// A closed Group of that folder came back in its place.
					a.carryGroupFocus(back)
					a.selectGroup(back)
				}
			})
			go func() {
				for range 50 {
					if found, on := a.hasGroup(id); !on {
						return // the TUI has quit
					} else if found {
						a.do(func() { a.selectGroup(id) })
						return
					}
					time.Sleep(40 * time.Millisecond)
				}
			}()
		})
	})
}

// newGroupOn makes a Group with a tab on a computer ("": this one).
func (a *App) newGroupOn(computer string) {
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{ComputerId: computer}}}, func(r *pb.ServerMessage) {
		id := client.CreatedID(r)
		a.carryGroupFocus(id)
		if computer == "" {
			a.newTab(id, "")
			return
		}
		// Its copy comes back from the other computer a moment later.
		go func() {
			for range 50 {
				if found, on := a.hasGroup(id); !on {
					return // the TUI has quit
				} else if found {
					a.do(func() { a.newTab(id, "") })
					return
				}
				time.Sleep(40 * time.Millisecond)
			}
		}()
	})
}

func (a *App) split(paneID string, dir pb.Split_Direction, url string) {
	a.splitAt(paneID, dir, url, false)
}

// splitAt is split with the new pane before paneID (left of it, or above)
// when before is set.
func (a *App) splitAt(paneID string, dir pb.Split_Direction, url string, before bool) {
	if paneID == "" {
		return
	}
	spec := &pb.PaneSpec{Url: url}
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_CreatePane{CreatePane: &pb.CreatePane{SplitPaneId: paneID, Direction: dir, Before: before, Spec: spec}}}, func(r *pb.ServerMessage) {
		a.setFocus(client.CreatedID(r))
	})
}

func (a *App) closePane(id string) {
	a.confirmClose([]string{id}, "Close Pane", func() { a.closePaneNow(id) })
}

func (a *App) closePaneNow(id string) {
	name := a.paneName(a.panes[id])
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_ClosePane{ClosePane: &pb.ClosePane{PaneId: id}}}, func(*pb.ServerMessage) { a.closed(name) })
}

func (a *App) closeTab(id string) {
	var ids []string
	if t := a.tabs[id]; t != nil {
		ids = tabIDs(t)
	}
	a.confirmClose(ids, "Close Tab", func() { a.closeTabNow(id) })
}

func (a *App) closeTabNow(id string) {
	name := "Tab"
	if t := a.tabs[id]; t != nil {
		name = a.tabTitle(t)
	}
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_CloseTab{CloseTab: &pb.CloseTab{TabId: id}}}, func(*pb.ServerMessage) { a.closed(name) })
}

// reopenClosed opens the last closed tab or pane again, and shows it.
func (a *App) reopenClosed() {
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_ReopenClosed{ReopenClosed: &pb.ReopenClosed{}}}, func(r *pb.ServerMessage) {
		if id := client.CreatedID(r); id != "" {
			a.selectTab(id)
		}
	})
}

// closeGroup closes a Group and its tabs, first asking if it has several
// (what runs in them stops) and about unsaved edits.
func (a *App) closeGroup(id string) {
	var ids []string
	g := a.group(id)
	if g != nil {
		for _, tid := range g.TabIds {
			if t := a.tabs[tid]; t != nil {
				ids = append(ids, tabIDs(t)...)
			}
		}
	}
	if g == nil || len(g.TabIds) < 2 {
		a.confirmClose(ids, "Close Group", func() { a.closeGroupNow(id) })
		return
	}
	lines := []string{fmt.Sprintf("Its %d tabs will be closed, and what's running in them stopped.", len(g.TabIds))}
	if busy, _ := a.busyWarning(ids); busy != "" {
		lines = append(lines, busy+".")
	}
	a.openDialog(&dialog{title: "Close “" + truncate(a.groupTitle(g), 40) + "”?", okLabel: "Close Group", confirm: true,
		lines: lines, submit: func([]string) { a.confirmUnsaved(ids, func() { a.closeGroupNow(id) }) }})
}

func (a *App) closeGroupNow(id string) {
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_CloseGroup{CloseGroup: &pb.CloseGroup{GroupId: id}}}, nil)
}

// moveGroup puts a Group at index among them (the sidebar's order).
func (a *App) moveGroup(id string, index int) {
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_MoveGroup{MoveGroup: &pb.MoveGroup{GroupId: id, Index: int32(index)}}}, nil)
}

// leaveGroup leaves a Group someone else shares with you, after asking.
func (a *App) leaveGroup(id string) {
	name := "the Group"
	if g := a.group(id); g != nil {
		name = "“" + truncate(a.groupTitle(g), 40) + "”"
	}
	a.openDialog(&dialog{title: "Leave " + name + "?", okLabel: "Leave Group", confirm: true,
		lines: []string{"To come back, join it again from its invite link."}, submit: func([]string) {
			a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_LeaveShared{LeaveShared: &pb.LeaveShared{GroupId: id}}}, func(*pb.ServerMessage) { a.flash("Left " + name) })
		}})
}

// ownGroup: a Group you can close (yours, or on a linked computer that's
// there); otherwise it's shared with you, and you can only leave it.
func (a *App) ownGroup(g *pb.Group) bool {
	if c := a.computerOf(g); c != nil {
		return !g.Offline
	}
	return g.HostUserId == ""
}

// sharedWithMe: someone else's Group, shared with you (not your own
// linked computer's).
func (a *App) sharedWithMe(g *pb.Group) bool { return g.HostUserId != "" && a.computerOf(g) == nil }

func (a *App) renameTab(id, name string) {
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_RenameTab{RenameTab: &pb.RenameTab{TabId: id, Name: name}}}, nil)
}

// renamePane names a pane ("": unnamed, going by its title again).
func (a *App) renamePane(id, name string) {
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_RenamePane{RenamePane: &pb.RenamePane{PaneId: id, Name: name}}}, nil)
}

// promptRenamePane asks for a pane's name.
func (a *App) promptRenamePane(id string) {
	cur := ""
	if p := a.panes[id]; p != nil {
		cur = p.Name
	}
	a.openPrompt("Rename Pane", "Name", cur, func(v string) { a.renamePane(id, v) })
}

func (a *App) configureGroup(id, name, icon string) {
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_RenameGroup{RenameGroup: &pb.RenameGroup{GroupId: id, Name: name}}}, nil)
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_SetGroupIcon{SetGroupIcon: &pb.SetGroupIcon{GroupId: id, Icon: icon}}}, nil)
}

func (a *App) moveTab(id, group string, index int) {
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_MoveTab{MoveTab: &pb.MoveTab{TabId: id, GroupId: group, Index: int32(index)}}}, nil)
}

func (a *App) switchAgent(pane, harness string) {
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_SwitchAgent{SwitchAgent: &pb.SwitchAgent{PaneId: pane, TargetHarness: harness}}}, func(*pb.ServerMessage) {
		a.flash("Continuing in " + harness)
	})
}

// sleepPane puts a pane's idle agent to sleep (its process ended, to free
// memory, until it's woken), or with wake, wakes it.
func (a *App) sleepPane(pane string, wake bool) {
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_SleepPane{SleepPane: &pb.SleepPane{PaneId: pane, Wake: wake}}}, func(*pb.ServerMessage) {
		if !wake {
			a.flash("☾ Asleep: Wake Agent, or type in it, brings it back")
		}
	})
}

// restartAgent restarts a pane's agent at rest: a new process resumes its
// session in the same pane (the daemon's restartagent.go).
func (a *App) restartAgent(pane string) {
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_RestartAgent{RestartAgent: &pb.RestartAgent{PaneId: pane}}}, func(*pb.ServerMessage) {
		a.flash("Restarting the agent")
	})
}

// cancelLimitResume: the pane's agent isn't sent "continue" when its
// usage limit resets (the daemon's limitresume.go).
func (a *App) cancelLimitResume(pane string) {
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_CancelLimitResume{CancelLimitResume: &pb.CancelLimitResume{PaneId: pane}}}, func(*pb.ServerMessage) {
		a.flash("It won't continue by itself: type in it when you're ready")
	})
}

// canSleep: the pane's agent is at rest, so it may be put to sleep (the
// daemon says if it can't, and why).
func canSleep(p *pb.Pane) bool {
	if p == nil || p.Asleep || p.Exited || p.Agent == nil || p.Agent.SessionId == "" {
		return false
	}
	s := p.Agent.State
	return (s == pb.AgentState_AGENT_STATE_IDLE || s == pb.AgentState_AGENT_STATE_ERRORED) && !p.Agent.RunningCommand
}

func (a *App) respondGrant(g *pb.GrantRequest, d pb.RespondGrant_Decision) {
	a.respondGrantFor(g, d, 0)
}

// respondGrantFor answers a grant, a timed one (an agent asking to use a
// real device) allowed for minutes.
func (a *App) respondGrantFor(g *pb.GrantRequest, d pb.RespondGrant_Decision, minutes int32) {
	a.grants = slices.DeleteFunc(a.grants, func(x *pb.GrantRequest) bool { return x.Id == g.Id })
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_RespondGrant{RespondGrant: &pb.RespondGrant{Id: g.Id, Decision: d, Minutes: minutes}}}, nil)
}

// sendLayout pushes a tab's edited layout (divider drags), at most every
// 80ms while dragging.
func (a *App) sendLayout(t *pb.Tab, force bool) {
	if !force && time.Since(a.layoutSent) < 80*time.Millisecond {
		return
	}
	a.layoutSent = time.Now()
	l := proto.CloneOf(t.Layout)
	_ = a.c.Send(context.Background(), &pb.ClientMessage{Msg: &pb.ClientMessage_SetLayout{SetLayout: &pb.SetLayout{TabId: t.Id, Layout: l}}})
}

// copyText puts text on the host terminal's clipboard (OSC 52).
func (a *App) copyText(s string) {
	if s == "" {
		return
	}
	io.WriteString(a.out, "\x1b]52;c;"+base64.StdEncoding.EncodeToString([]byte(s))+"\x07")
	lines := strings.Count(s, "\n") + 1
	if lines == 1 {
		a.flash("✓ Copied")
	} else {
		a.flash(fmt.Sprintf("✓ Copied %d lines", lines))
	}
}

func (a *App) selectTab(id string) {
	a.pendingTab = ""
	if t := a.tabs[id]; t == nil {
		a.pendingTab = id // its state update hasn't arrived yet
	} else {
		a.selTab, a.selGroup = id, ""
		a.noteOpened()
		a.keepGroupFocus()
		a.sel = nil
		a.setFocus(t.FocusedPaneId)
		a.syncPanes()
	}
	a.dirty = true
}

// noteOpened notes when the tab you're on was opened, however it came to
// be selected (picked, or arriving after you asked for it).
func (a *App) noteOpened() {
	if a.selTab == "" || a.selTab == a.openedTab {
		return
	}
	if a.opened == nil {
		a.opened = map[string]int64{}
	}
	a.opened[a.selTab], a.openedTab = time.Now().UnixMilli(), a.selTab
	for id := range a.opened {
		if a.tabs[id] == nil {
			delete(a.opened, id) // closed
		}
	}
}

// selectGroup shows a Group: the tab you were last on there, or, with no
// tabs, the Group itself (what to open in it next).
func (a *App) selectGroup(id string) {
	g := a.group(id)
	if g == nil {
		return
	}
	if len(g.TabIds) > 0 {
		a.openGroup(id)
		return
	}
	a.pendingTab, a.selTab, a.selGroup, a.sel = "", "", id, nil
	a.keepGroupFocus()
	a.syncPanes()
	a.dirty = true
}

func (a *App) orderedTabs() []string {
	var all []string
	for _, sp := range a.groups {
		all = append(all, sp.TabIds...)
	}
	return all
}

// cycleTab moves through the tabs the sidebar shows (one computer's, when
// it shows one), wrapping.
func (a *App) cycleTab(d int) {
	var all []string
	for _, sp := range a.shownGroups() {
		if f := a.focusedGroup(); f != nil && sp.Id != f.Id {
			continue // focused: its tabs only
		}
		all = append(all, sp.TabIds...)
	}
	if len(all) == 0 {
		return
	}
	i := slices.Index(all, a.selTab)
	if i < 0 {
		// None of these is selected (it's on a computer not shown): the
		// first, going on; the last, going back.
		if d > 0 {
			a.selectTab(all[0])
		} else {
			a.selectTab(all[len(all)-1])
		}
		return
	}
	a.selectTab(all[(i+d+len(all))%len(all)])
}

// cycleGroup shows the next Group the sidebar shows (d 1) or the one before
// (-1), wrapping (Next and Previous Group).
func (a *App) cycleGroup(d int) {
	all := a.shownGroups()
	if len(all) == 0 {
		return
	}
	i := slices.IndexFunc(all, func(g *pb.Group) bool { return g.Id == a.currentGroup() })
	switch {
	case i >= 0:
		i = (i + d + len(all)) % len(all)
	case d > 0:
		i = 0
	default:
		i = len(all) - 1
	}
	if a.focusedGroup() != nil {
		a.prefs.FocusGroup = all[i].Id // focused: Focus moves on with you
		a.prefs.save()
	}
	a.selectGroup(all[i].Id)
}

func (a *App) cyclePane(d int) {
	t := a.tabs[a.selTab]
	if t == nil {
		return
	}
	ids := shownIDs(t) // the splits, then the floats showing
	if len(ids) == 0 {
		return
	}
	i := max(slices.Index(ids, a.focus), 0)
	a.setFocus(ids[(i+d+len(ids))%len(ids)])
}

// focusToward goes to the pane that way (dx, dy: one of them -1 or 1) from
// the focused one; at the edge, on to the next or previous pane.
func (a *App) focusToward(dx, dy int) {
	if id := paneToward(a.paneRects, a.focus, dx, dy); id != "" {
		a.setFocus(id)
		return
	}
	a.cyclePane(dx + dy)
}

// paneToward is the nearest pane beside from on that side (sharing some of
// its rows, or its columns for up and down): by the gap between them, then
// by how far its middle is from from's. "" when there's none.
func paneToward(rects map[string]rect, from string, dx, dy int) string {
	f, ok := rects[from]
	if !ok {
		return ""
	}
	best, bestScore := "", [2]int{}
	for _, id := range slices.Sorted(maps.Keys(rects)) {
		r := rects[id]
		// Along the way it's going, then across it; in halves of a cell.
		along := dx*(2*r.x+r.w-2*f.x-f.w) + dy*(2*r.y+r.h-2*f.y-f.h)
		if id == from || along <= 0 {
			continue
		}
		var gap, across int
		var beside bool
		if dx != 0 {
			gap, across = along-r.w-f.w, 2*r.y+r.h-2*f.y-f.h
			beside = r.y < f.y+f.h && f.y < r.y+r.h
		} else {
			gap, across = along-r.h-f.h, 2*r.x+r.w-2*f.x-f.w
			beside = r.x < f.x+f.w && f.x < r.x+r.w
		}
		score := [2]int{max(gap, 0), max(across, -across)}
		if !beside {
			continue
		}
		if best == "" || slices.Compare(score[:], bestScore[:]) < 0 {
			best, bestScore = id, score
		}
	}
	return best
}

// reveal shows a pane: its tab selected, the pane focused, its Group open.
func (a *App) reveal(paneID string) {
	p := a.panes[paneID]
	if p == nil {
		return
	}
	if t := a.tabs[p.TabId]; t != nil {
		a.selectTab(t.Id)
	}
	a.setFocus(paneID)
}

func (a *App) toggleGroup(id string) {
	a.prefs.Collapsed[id] = !a.prefs.Collapsed[id]
	if !a.prefs.Collapsed[id] {
		delete(a.prefs.Collapsed, id)
	}
	a.prefs.save()
	a.dirty = true
}

// ---------- keyboard ----------

func (a *App) input(evs []event) {
	for _, ev := range evs {
		switch ev.kind {
		case evMouse:
			a.mouse(ev.mouse)
		case evPaste:
			if a.overlay != nil {
				// Letters are commands in the others.
				switch a.overlay.(type) {
				case *palette, *dialog, *sessionFinder, *quickOpen:
					a.overlay.key(a, pastedKeys(ev.data))
				}
				continue
			}
			if v := a.focusedEditor(); v != nil {
				a.editorPaste(v, ev.data)
				continue
			}
			if p := a.panes[a.focus]; p != nil && p.Kind == pb.PaneKind_PANE_KIND_SIMULATOR && !isTVPane(p) {
				// Onto the device's clipboard, to paste there (a TV's is typed, as its remote does).
				a.simClipboardSet(a.focus, string(ev.data))
				continue
			}
			data := ev.data
			if t := a.terms[a.focus]; t != nil && t.bracketedPaste() {
				data = append(append([]byte("\x1b[200~"), data...), "\x1b[201~"...)
			}
			a.send(data)
		case evColour:
			if bg, fg := a.th.bg, a.th.fg; ev.fg {
				a.th = newTheme(bg, ev.rgb)
			} else {
				a.th = newTheme(ev.rgb, fg)
			}
		case evFocus:
			// Nothing yet: the daemon tracks presence from the Mac app.
		case evBytes:
			a.keys(ev.data)
		}
	}
	a.dirty = true
}

func (a *App) keys(b []byte) {
	for len(b) > 0 {
		if a.overlay != nil {
			a.overlay.key(a, keysOf(b))
			return
		}
		if a.prefix {
			a.prefix = false
			n := a.command(b)
			b = b[n:]
			continue
		}
		if a.emptyKey(b[0]) {
			b = b[1:]
			continue
		}
		i := slices.Index(b, prefixKey)
		if i < 0 {
			a.send(b)
			return
		}
		if i > 0 {
			a.send(b[:i])
		}
		a.prefix = true
		b = b[i+1:]
	}
}

// command handles the key(s) after the prefix; returns bytes consumed.
func (a *App) command(b []byte) int {
	t := a.tabs[a.selTab]
	switch b[0] {
	case prefixKey:
		a.send([]byte{prefixKey})
	case 'q', 'd':
		a.quit = true
	case 'c', 't':
		a.newTab("", "")
	case 'b':
		if toolOff("browser") {
			break
		}
		a.openPrompt("New Browser Tab", "Address", "", func(v string) {
			if v != "" {
				a.newTab("", v)
			}
		})
	case 'S':
		a.newGroup()
	case 'g':
		a.toggleGroupFocus()
	case 'e':
		if !toolOff("editor") {
			a.openQuickOpen()
		}
	case 'E':
		if !toolOff("editor") {
			a.openEditor("", "", false)
		}
	case 'M':
		a.cycleComputer()
	case 'T':
		a.reopenClosed()
	case 's':
		a.openSettings()
	case 'k', ' ':
		a.openPalette()
	case 'O':
		a.openSessionFinder("")
	case '@':
		if !toolOff("schedules") {
			a.openSchedules("")
		}
	case ',':
		if t != nil {
			a.openPrompt("Rename Tab", "Name", t.Name, func(v string) { a.renameTab(t.Id, v) })
		}
	case '.':
		if s := a.group(a.currentGroup()); s != nil {
			a.openConfigureGroup(s)
		}
	case '?':
		a.openHelp()
	case '%', '|':
		a.split(a.focus, pb.Split_DIRECTION_HORIZONTAL, "")
	case '"', '-':
		a.split(a.focus, pb.Split_DIRECTION_VERTICAL, "")
	case 'y', 'Y', 'N':
		// Answer the newest permission request: allow once, always in Group, deny.
		// A timed one (a real device): y allows it for the shortest time;
		// there's no always.
		if len(a.grants) > 0 {
			g := a.grants[0]
			dec := map[byte]pb.RespondGrant_Decision{'y': pb.RespondGrant_DECISION_ALLOW_ONCE, 'Y': pb.RespondGrant_DECISION_ALLOW_GROUP, 'N': pb.RespondGrant_DECISION_DENY}[b[0]]
			switch {
			case len(g.Minutes) == 0 || dec == pb.RespondGrant_DECISION_DENY:
				a.respondGrant(g, dec)
			case dec == pb.RespondGrant_DECISION_ALLOW_ONCE:
				a.respondGrantFor(g, dec, g.Minutes[0])
			default:
				a.flash("Choose how long in its menu: it can't be allowed always")
			}
		}
	case 'o':
		a.cyclePane(1)
	case 'x':
		if a.focus != "" {
			a.closePane(a.focus)
		}
	case 'n':
		a.cycleTab(1)
	case 'p':
		a.cycleTab(-1)
	case '[':
		if tm := a.terms[a.focus]; tm != nil {
			tm.scroll(-max(a.paneRects[a.focus].h-2, 1))
		}
	case ']':
		if tm := a.terms[a.focus]; tm != nil {
			tm.scroll(max(a.paneRects[a.focus].h-2, 1))
		}
	case '{':
		a.scrollToPrompt(-1)
	case '}':
		a.scrollToPrompt(1)
	case 'f':
		a.newFloating(a.focus)
	case 'F':
		a.toggleFloating(a.focus)
	case 'a', 'A':
		a.revealNeedingYou(map[byte]int{'a': 1, 'A': -1}[b[0]])
	case 'm':
		a.arrange(a.focus, pb.FloatPane_ACTION_MINIMISE)
	case 'j':
		if t != nil {
			a.toggleFloats(t.Id)
		}
	case 'z':
		a.arrange(a.focus, pb.FloatPane_ACTION_ZOOM)
	case 'r':
		a.rotateSplit(a.focus)
	case '1', '2', '3', '4', '5', '6', '7', '8', '9':
		if t != nil {
			if sp := a.group(t.GroupId); sp != nil {
				if i := int(b[0] - '1'); i < len(sp.TabIds) {
					a.selectTab(sp.TabIds[i])
				}
			}
		}
	case 0x1b:
		// Prefix + arrow keys move between panes.
		if len(b) >= 3 && b[1] == '[' {
			switch b[2] {
			case 'A':
				a.focusToward(0, -1)
			case 'B':
				a.focusToward(0, 1)
			case 'C':
				a.focusToward(1, 0)
			case 'D':
				a.focusToward(-1, 0)
			}
			return 3
		}
		// Escape alone: a change of mind, not a mistake.
	default:
		r, n := utf8.DecodeRune(b)
		a.flash(keyName(r) + " isn't a shortcut · ⌃B ? lists them")
		return n
	}
	return 1
}

// scrollToPrompt scrolls the focused pane's terminal to the command before
// or after (paneTerm.scrollToPrompt).
func (a *App) scrollToPrompt(d int) {
	if tm := a.terms[a.focus]; tm != nil && !tm.scrollToPrompt(d) {
		a.flash("This pane's shell doesn't mark its prompts")
	}
}

// keyName is how the flash for an unknown ⌃B key writes it.
func keyName(r rune) string {
	switch {
	case r == '\r' || r == '\n':
		return "Return"
	case r == '\t':
		return "Tab"
	case r == 0x7f || r == 0x08:
		return "Delete"
	case r < 0x20:
		return "⌃" + string('@'+r)
	case r == utf8.RuneError:
		return "That key"
	}
	return string(r)
}

// mergeTab puts a tab's panes beside the focused pane of another, and shows it.
func (a *App) mergeTab(id string, into *pb.Tab) {
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_MergeTab{MergeTab: &pb.MergeTab{TabId: id, IntoPaneId: into.FocusedPaneId, Direction: pb.Split_DIRECTION_HORIZONTAL}}}, func(*pb.ServerMessage) {
		a.selectTab(into.Id)
	})
}

// canRotateSplit says whether a pane is in a split, for Rotate Split.
func (a *App) canRotateSplit(paneID string) bool {
	if p := a.panes[paneID]; p != nil {
		return client.RotateSplit(a.tabs[p.TabId].GetLayout(), paneID) != nil
	}
	return false
}

// rotateSplit turns the split a pane is in from side by side to stacked,
// or back.
func (a *App) rotateSplit(paneID string) {
	p := a.panes[paneID]
	if p == nil {
		return
	}
	t := a.tabs[p.TabId]
	if l := client.RotateSplit(t.GetLayout(), paneID); l != nil {
		t.Layout = l // ahead of the daemon's update
		a.sendLayout(t, true)
	}
}

// breakOut moves a pane into a new tab of its own, and shows it.
func (a *App) breakOut(paneID string) {
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_BreakOutPane{BreakOutPane: &pb.BreakOutPane{PaneId: paneID}}}, func(r *pb.ServerMessage) {
		a.selectTab(client.CreatedID(r))
	})
}

func (a *App) paneCount(tabID string) int {
	if t := a.tabs[tabID]; t != nil {
		return len(tabIDs(t))
	}
	return 0
}

// grantText is what a permission request asks, in Hammock's words (an older
// daemon's: the agent's): an automation's short, its parts in grantDetails.
func grantText(g *pb.GrantRequest) string {
	if g.Title != "" && len(g.Details) > 0 {
		return g.Title
	}
	if g.Headline != "" {
		return g.Headline
	}
	return "An agent wants to " + g.Description
}

// logSource reads what the log prompt was given, as hmk log takes it:
// "file PATH", "macos [PROCESS]", "sim [UDID]", "logcat [SERIAL]", or else
// a command whose output is the log.
func logSource(v string) *pb.LogSource {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	word, rest, _ := strings.Cut(v, " ")
	rest = strings.TrimSpace(rest)
	switch word {
	case "file":
		if rest == "" {
			return nil
		}
		if strings.HasPrefix(rest, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				rest = filepath.Join(home, rest[2:])
			}
		}
		return &pb.LogSource{Kind: "file", Path: rest}
	case "macos":
		return &pb.LogSource{Kind: "macos", Process: rest}
	case "sim", "simulator":
		return &pb.LogSource{Kind: "simulator", Device: rest}
	case "logcat":
		return &pb.LogSource{Kind: "logcat", Device: rest}
	}
	return &pb.LogSource{Kind: "command", Command: []string{v}}
}

// openLog opens a log pane: split beside paneID, or a new tab in group.
func (a *App) openLog(group, paneID string, v string) {
	src := logSource(v)
	if src == nil {
		return
	}
	spec := &pb.PaneSpec{Log: src}
	if paneID != "" {
		a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_CreatePane{CreatePane: &pb.CreatePane{SplitPaneId: paneID, Direction: pb.Split_DIRECTION_HORIZONTAL, Spec: spec}}}, func(r *pb.ServerMessage) {
			a.setFocus(client.CreatedID(r))
		})
		return
	}
	if group == "" {
		group = a.currentGroup()
	}
	if group == "" {
		return
	}
	a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: group, Pane: spec}}}, func(r *pb.ServerMessage) {
		a.selectTab(client.CreatedID(r))
	})
}

// logPromptHint is what the log prompt takes.
const logPromptHint = "file PATH · macos [PROCESS] · sim · logcat · or a command"

// openStartAgent asks which agent, where, and what first, then starts it in
// a new tab.
func (a *App) openStartAgent(group string) {
	if group == "" {
		group = a.currentGroup()
	}
	dir := ""
	if p := a.panes[a.focus]; p != nil {
		dir = tildeHome(p.Cwd)
	}
	harness := cmp.Or(a.defaultAgentIn(group), "claude")
	d := &dialog{title: "Start an Agent", okLabel: "Start",
		fields: []*field{{label: "Agent (" + strings.Join(agents.IDs(), ", ") + ")", value: harness}, {label: "Folder", value: dir}, {label: "First message (optional)"}},
		submit: func(v []string) {
			worktree := ""
			if len(v) > 3 {
				worktree = strings.TrimSpace(v[3])
			}
			m := &pb.ClientMessage{Msg: &pb.ClientMessage_StartAgent{StartAgent: &pb.StartAgent{
				Harness: parseHarness(v[0]), Cwd: strings.TrimSpace(v[1]), GroupId: group, Prompt: strings.TrimSpace(v[2]), Worktree: worktree,
			}}}
			if worktree != "" {
				a.startInWorktree(m)
				return
			}
			a.call(m, func(r *pb.ServerMessage) { a.selectTab(client.CreatedID(r)) })
		}}
	a.openDialog(d)
	// In a git repository, a worktree can be made: offered, with how.
	a.worktreeCommandFor(group, dir, harness, func(how string, jj bool) {
		if how == "" || a.overlay != d || len(d.fields) > 3 {
			return
		}
		what := "worktree"
		if jj {
			what = "workspace"
		}
		d.fields = append(d.fields, &field{label: "In a new " + what + " (optional: its name)"})
		d.lines = []string{"A new " + what + " is made with: " + how}
	})
}

// openStartAgentOn starts an agent on linked computer (in a folder there:
// its Group, or a new one), as openStartAgent does here.
func (a *App) openStartAgentOn(computer, name string) {
	a.openDialog(&dialog{title: "Start an Agent on " + name, okLabel: "Start",
		fields: []*field{{label: "Agent (" + strings.Join(agents.IDs(), ", ") + ")", value: cmp.Or(a.computer(computer).GetDefaultAgent(), "claude")}, {label: "Folder on " + name, value: "~"}, {label: "First message (optional)"}},
		submit: func(v []string) {
			harness := strings.ToLower(strings.TrimSpace(v[0]))
			if ag := agents.Parse(harness); ag != nil {
				harness = ag.ID
			}
			a.call(&pb.ClientMessage{Msg: &pb.ClientMessage_StartAgent{StartAgent: &pb.StartAgent{
				Harness: harness, Cwd: strings.TrimSpace(v[1]), Prompt: strings.TrimSpace(v[2]), ComputerId: computer,
			}}}, func(r *pb.ServerMessage) {
				a.selectTab(client.CreatedID(r)) // its tab shows once it comes back from there
			})
		}})
}
