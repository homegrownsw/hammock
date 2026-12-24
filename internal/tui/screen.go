// Package tui is hammock's terminal UI: a sidebar of Groups and tabs plus the
// selected tab's panes, each rendered from its own libghostty-vt terminal and
// composited into the host terminal.
package tui

import (
	"bytes"
	"io"
	"strconv"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/clipperhouse/uax29/v2/graphemes"
)

// RGB is a 24-bit colour.
type RGB struct{ R, G, B uint8 }

// Cell is one character cell of the composed screen.
type Cell struct {
	Ch                       string // "" renders as a space; wide chars occupy two cells, the second has Cont=true
	Cont                     bool
	Wide                     bool // it takes two cells, as whoever set it measured it (the pane's terminal, or Text)
	FG, BG                   RGB
	HasFG, HasBG             bool
	Bold, Faint, Italic      bool
	Underline, Inverse, Strk bool
}

func (c Cell) sameStyle(o Cell) bool {
	return c.FG == o.FG && c.BG == o.BG && c.HasFG == o.HasFG && c.HasBG == o.HasBG && c.sameAttrs(o)
}

// sameAttrs: the same but for the colours.
func (c Cell) sameAttrs(o Cell) bool {
	return c.Bold == o.Bold && c.Faint == o.Faint && c.Italic == o.Italic && c.Underline == o.Underline &&
		c.Inverse == o.Inverse && c.Strk == o.Strk
}

// Screen is a grid of cells that renders itself as a minimal diff against
// what it last drew.
type Screen struct {
	W, H    int
	cells   []Cell
	prev    []Cell
	cursorX int
	cursorY int
	showCur bool
	full    bool

	buf     bytes.Buffer // what Flush writes, kept for the next
	flushed bool         // something has been written, and lastCur is where it left the cursor
	lastCur [3]int       // the cursor as the last write left it: x, y, shown
	touched bool         // something else was written to the terminal since (Touched)
}

// Touched says something else was just written to the terminal (pictures),
// so the next Flush writes even with no cell changed, putting the cursor back.
func (s *Screen) Touched() { s.touched = true }

// NewScreen returns a w×h screen that will fully redraw on first Flush.
func NewScreen(w, h int) *Screen {
	return &Screen{W: w, H: h, cells: make([]Cell, w*h), full: true}
}

// Clear blanks every cell.
func (s *Screen) Clear() {
	for i := range s.cells {
		s.cells[i] = Cell{}
	}
	s.showCur = false
}

// Set places c at (x, y) if in bounds.
func (s *Screen) Set(x, y int, c Cell) {
	if x >= 0 && y >= 0 && x < s.W && y < s.H {
		s.cells[y*s.W+x] = c
	}
}

// Text writes a string starting at (x, y), clipped to maxW cells, a
// grapheme at a time (emoji and CJK take two cells). Returns the number of
// cells written.
func (s *Screen) Text(x, y, maxW int, str string, style Cell) int {
	n := 0
	g := graphemes.FromString(str)
	for g.Next() {
		ch := g.Value()
		w := ansi.StringWidth(ch)
		if w == 0 {
			continue
		}
		if n+w > maxW {
			break
		}
		c := style
		c.Ch, c.Wide = ch, w == 2
		s.Set(x+n, y, c)
		if w == 2 {
			c.Ch, c.Wide, c.Cont = "", false, true
			s.Set(x+n+1, y, c)
		}
		n += w
	}
	return n
}

// TextRight writes str right-aligned to end at x+w.
func (s *Screen) TextRight(x, y, w int, str string, style Cell) int {
	sw := min(textWidth(str), w)
	return s.Text(x+w-sw, y, sw, str, style)
}

// Get returns the cell at (x, y).
func (s *Screen) Get(x, y int) Cell {
	if x >= 0 && y >= 0 && x < s.W && y < s.H {
		return s.cells[y*s.W+x]
	}
	return Cell{}
}

// Paint sets the background of a rectangle, keeping what's drawn there.
func (s *Screen) Paint(x, y, w, h int, bg RGB) {
	for j := max(y, 0); j < min(y+h, s.H); j++ {
		for i := max(x, 0); i < min(x+w, s.W); i++ {
			c := &s.cells[j*s.W+i]
			c.BG, c.HasBG = bg, true
		}
	}
}

func textWidth(s string) int { return ansi.StringWidth(s) }

// truncate shortens s to w cells with an ellipsis.
func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if textWidth(s) <= w {
		return s
	}
	return ansi.Truncate(s, w, "…")
}

// Fill fills a rectangle with c.
func (s *Screen) Fill(x, y, w, h int, c Cell) {
	for j := y; j < y+h; j++ {
		for i := x; i < x+w; i++ {
			s.Set(i, j, c)
		}
	}
}

// Cursor positions the hardware cursor (hidden when show is false).
func (s *Screen) Cursor(x, y int, show bool) { s.cursorX, s.cursorY, s.showCur = x, y, show }

// Flush writes the changes since the last Flush to w: nothing at all when no
// cell changed and the cursor stays as it was.
func (s *Screen) Flush(w io.Writer) error {
	b := &s.buf
	b.Reset()
	b.WriteString("\x1b[?25l\x1b[?2026h") // hide cursor, begin synchronized update
	changed := s.touched
	s.touched = false
	if s.full || len(s.prev) != len(s.cells) {
		changed = true
		b.WriteString("\x1b[0m\x1b[2J")
		s.prev = make([]Cell, len(s.cells))
		for i := range s.prev {
			s.prev[i] = Cell{Ch: "\x00"} // force every cell to draw
		}
		s.full = false
	}
	var cur Cell
	curValid := false
	lastX, lastY := -1, -1
	for y := 0; y < s.H; y++ {
		for x := 0; x < s.W; x++ {
			i := y*s.W + x
			c := s.cells[i]
			// A wide character and its second half are drawn together: again
			// when something stops covering either, and as blanks when only
			// one of them is left.
			tail := x+1 < s.W && s.cells[i+1].Cont
			if c.Cont {
				same := c == s.prev[i]
				if x > 0 {
					same = same && s.cells[i-1] == s.prev[i-1] || s.cells[i-1].Wide
				}
				if same {
					continue
				}
				c.Ch = ""
			} else if c == s.prev[i] && (x+1 >= s.W || tail == s.prev[i+1].Cont) {
				continue
			}
			changed = true
			if x != lastX || y != lastY {
				writeMove(b, x, y)
			}
			switch {
			case !curValid || !c.sameAttrs(cur):
				writeSGR(b, c)
			case !c.sameStyle(cur):
				writeColours(b, cur, c)
			}
			cur, curValid = c, true
			ch := c.Ch
			w := 1
			if c.Wide {
				if w = 2; !tail {
					ch, w = "", 1 // its second half is covered, or off the edge
				}
			}
			cluster := len(ch) > 1 && utf8.RuneCountInString(ch) > 1
			if cluster && w == 2 {
				b.WriteString("  ") // in case this terminal draws it narrow
				writeMove(b, x, y)
			}
			if ch == "" || !utf8.ValidString(ch) {
				ch = " "
			}
			b.WriteString(ch)
			lastX, lastY = x+w, y
			if cluster {
				lastX = -1 // terminals disagree on how far a cluster moves the cursor
			}
		}
	}
	copy(s.prev, s.cells)
	cursor := [3]int{}
	if s.showCur {
		cursor = [3]int{s.cursorX, s.cursorY, 1}
	}
	if !changed && s.flushed && cursor == s.lastCur {
		return nil // the terminal shows this already
	}
	s.flushed, s.lastCur = true, cursor
	b.WriteString("\x1b[0m\x1b[?2026l")
	if s.showCur {
		writeMove(b, s.cursorX, s.cursorY)
		b.WriteString("\x1b[?25h")
	}
	_, err := w.Write(b.Bytes())
	return err
}

// Invalidate forces a full redraw on the next Flush.
func (s *Screen) Invalidate() { s.full = true }

func writeSGR(b *bytes.Buffer, c Cell) {
	b.WriteString("\x1b[0")
	if c.Bold {
		b.WriteString(";1")
	}
	if c.Faint {
		b.WriteString(";2")
	}
	if c.Italic {
		b.WriteString(";3")
	}
	if c.Underline {
		b.WriteString(";4")
	}
	if c.Inverse {
		b.WriteString(";7")
	}
	if c.Strk {
		b.WriteString(";9")
	}
	if c.HasFG {
		writeRGB(b, ";38;2", c.FG)
	}
	if c.HasBG {
		writeRGB(b, ";48;2", c.BG)
	}
	b.WriteString("m")
}

// writeColours changes from's colours to c's, whichever differ.
func writeColours(b *bytes.Buffer, from, c Cell) {
	b.WriteString("\x1b[")
	fg := c.HasFG != from.HasFG || c.FG != from.FG
	if fg {
		if c.HasFG {
			writeRGB(b, "38;2", c.FG)
		} else {
			b.WriteString("39")
		}
	}
	if c.HasBG != from.HasBG || c.BG != from.BG {
		if fg {
			b.WriteByte(';')
		}
		if c.HasBG {
			writeRGB(b, "48;2", c.BG)
		} else {
			b.WriteString("49")
		}
	}
	b.WriteByte('m')
}

func writeRGB(b *bytes.Buffer, code string, c RGB) {
	b.WriteString(code)
	for _, v := range [3]uint8{c.R, c.G, c.B} {
		b.WriteByte(';')
		b.Write(strconv.AppendUint(b.AvailableBuffer(), uint64(v), 10))
	}
}

// writeMove puts the cursor at (x, y), counted from 0.
func writeMove(b *bytes.Buffer, x, y int) {
	b.WriteString("\x1b[")
	b.Write(strconv.AppendInt(b.AvailableBuffer(), int64(y+1), 10))
	b.WriteByte(';')
	b.Write(strconv.AppendInt(b.AvailableBuffer(), int64(x+1), 10))
	b.WriteByte('H')
}
