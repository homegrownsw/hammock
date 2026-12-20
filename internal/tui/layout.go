package tui

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// ---------- prefs ----------

// prefs are the TUI's own UI settings, kept across runs (as the Mac app
// keeps collapsed Groups in its defaults).
type prefs struct {
	Collapsed  map[string]bool `json:"collapsed"`
	Sidebar    int             `json:"sidebar"`              // width in cells; 0 = automatic
	Layout     string          `json:"layout,omitempty"`     // "" (vertical tabs) or "horizontal"
	Animations *bool           `json:"animations,omitempty"` // overrides tui-animations
	NerdFont   *bool           `json:"nerd_font,omitempty"`  // overrides tui-nerd-font
	Computer   string          `json:"computer,omitempty"`   // the linked computer the sidebar shows ("": all)
	// CollapsedAgents: a collapsed Group also shows its tabs whose agent is
	// active (agentActive), as the Mac's setting of the same name does.
	CollapsedAgents bool `json:"collapsedAgents,omitempty"`
	// FocusGroup: the Group Focus shows alone ("": off; groupfocus.go).
	FocusGroup string `json:"focusGroup,omitempty"`
	path       string
}

func loadPrefs() prefs {
	p := prefs{Collapsed: map[string]bool{}}
	if home, err := os.UserHomeDir(); err == nil {
		p.path = filepath.Join(home, ".config", "hammock", "tui.json")
		if b, err := os.ReadFile(p.path); err == nil {
			_ = json.Unmarshal(b, &p)
		}
	}
	if p.Collapsed == nil {
		p.Collapsed = map[string]bool{}
	}
	animationsPref = p.Animations
	if p.Animations != nil {
		animations = *p.Animations
	}
	nerdFontPref = p.NerdFont
	if p.NerdFont != nil {
		nerdFont = *p.NerdFont
	}
	return p
}

func (p prefs) save() {
	if p.path == "" {
		return
	}
	b, _ := json.MarshalIndent(p, "", "  ")
	_ = os.MkdirAll(filepath.Dir(p.path), 0o755)
	_ = os.WriteFile(p.path, b, 0o644)
}

// ---------- layout ----------

// horizontal is the Horizontal Tabs layout: Groups in the sidebar, the
// selected Group's tabs in a bar under the toolbar.
func (a *App) horizontal() bool { return a.prefs.Layout == "horizontal" }

// toolbarRows: the toolbar, and the tab bar with Horizontal Tabs.
func (a *App) toolbarRows() int {
	if a.horizontal() {
		return 2
	}
	return 1
}

func (a *App) sidebarWidth() int {
	if a.w < 60 || a.focusHidesSidebar() {
		return 0
	}
	if a.prefs.Sidebar > 0 {
		return max(18, min(a.prefs.Sidebar, a.w/2))
	}
	return max(22, min(32, a.w/4))
}

// mainRect is everything right of the sidebar.
func (a *App) mainRect() rect {
	sw := a.sidebarWidth()
	return rect{sw, 0, a.w - sw, a.h}
}

// paneArea is the main area below the toolbar.
func (a *App) paneArea() rect {
	m := a.mainRect()
	tr := a.toolbarRows()
	return rect{m.x, m.y + tr, m.w, m.h - tr}
}

// divider is the one-cell gap between two children of a split, which can be
// dragged to resize them.
type divider struct {
	r          rect
	split      *pb.Split
	index      int // between children index and index+1
	horizontal bool
	start      int      // the split's first cell along its axis
	sizes      []int    // children's sizes along the axis
	intents    []intent // what each child wants (splitLengths)
}

// layoutPanes splits r according to l, leaving one cell between children,
// each child sized by what it wants (splitLengths), and records the dividers.
func (a *App) layoutPanes(l *pb.Layout, r rect, out map[string]rect, _ []int) {
	if l == nil {
		return
	}
	if id := l.GetPaneId(); id != "" {
		out[id] = r
		return
	}
	s := l.GetSplit()
	n := len(s.Children)
	if n == 0 {
		return
	}
	horizontal := s.Direction != pb.Split_DIRECTION_VERTICAL
	total, start := r.h, r.y
	if horizontal {
		total, start = r.w, r.x
	}
	avail := total - (n - 1)
	intents := make([]intent, n)
	for i, c := range s.Children {
		intents[i] = a.layoutIntent(c, horizontal)
	}
	weights := make([]float64, len(s.Weights))
	for i, w := range s.Weights {
		weights[i] = float64(w)
	}
	sizes := cellsOf(splitLengths(intents, weights, cellSizes(s, horizontal), float64(avail)), avail)
	pos := 0
	for i, c := range s.Children {
		size := sizes[i]
		if horizontal {
			a.layoutPanes(c, rect{r.x + pos, r.y, size, r.h}, out, nil)
		} else {
			a.layoutPanes(c, rect{r.x, r.y + pos, r.w, size}, out, nil)
		}
		if i < n-1 {
			d := divider{split: s, index: i, horizontal: horizontal, start: start, sizes: sizes, intents: intents}
			if horizontal {
				d.r = rect{r.x + pos + size, r.y, 1, r.h}
			} else {
				d.r = rect{r.x, r.y + pos + size, r.w, 1}
			}
			a.dividers = append(a.dividers, d)
		}
		pos += size + 1
	}
}

// dragDivider moves divider d so its gap sits at cell p, resizing the two
// children either side of it, as the Mac's PanePlan.Divider.dragged does:
// between two that grow, every grower's share is set to its size; a side
// that doesn't grow is dragged to its new size.
func (a *App) dragDivider(d divider, p int) {
	lens := append([]int(nil), d.sizes...)
	i, j := d.index, d.index+1
	off := d.start
	for k := 0; k < i; k++ {
		off += lens[k] + 1
	}
	pair := lens[i] + lens[j]
	lo, hi := max(2, d.intents[i].min), float64(pair)-max(2, d.intents[j].min)
	if m := d.intents[j].max; m != nil {
		lo = max(lo, float64(pair)-*m)
	}
	if m := d.intents[i].max; m != nil {
		hi = min(hi, *m)
	}
	if lo > hi { // can't keep both: as before, two cells each at least
		lo, hi = 2, float64(pair-2)
	}
	lens[i] = int(math.Round(min(max(float64(p-off), lo), hi)))
	lens[j] = pair - lens[i]
	s := d.split
	n := len(s.Children)
	per := pointsPerCol
	if !d.horizontal {
		per = pointsPerRow
	}
	sizes := make([]float32, n)
	if len(s.Sizes) == n {
		copy(sizes, s.Sizes)
	}
	grows := func(k int) bool { return d.intents[k].grows && sizes[k] <= 0 }
	if grows(i) && grows(j) {
		w := make([]float32, n)
		for k := range w {
			w[k] = 1 / float32(n)
			if len(s.Weights) == n {
				w[k] = s.Weights[k]
			}
		}
		var had float32
		long := 0
		for k := range n {
			if grows(k) {
				had += w[k]
				long += lens[k]
			}
		}
		for k := range n {
			if grows(k) && long > 0 {
				w[k] = had * float32(lens[k]) / float32(long)
			}
		}
		s.Weights = w
		return
	}
	for _, k := range []int{i, j} {
		if !grows(k) {
			sizes[k] = float32(math.Round(float64(lens[k]) * per))
		}
	}
	s.Sizes = sizes
}
