//go:build ghostty

package tui

import (
	"strings"
	"testing"
)

// rowText is row y of s, x to x+w.
func cellsText(s *Screen, x, y, w int) string {
	var b strings.Builder
	for i := range w {
		c := s.Get(x+i, y)
		if c.Cont {
			continue // a wide character's second half
		}
		if c.Ch == "" {
			b.WriteByte(' ')
		} else {
			b.WriteString(c.Ch)
		}
	}
	return strings.TrimRight(b.String(), " ")
}

// A pane drawn again shows what changed and what didn't, wherever it's
// drawn: rows kept from the last draw are the same as rows read again.
func TestPaneTermDrawKeepsRows(t *testing.T) {
	p, err := newPaneTerm(20, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	p.write([]byte("one\r\ntwo 漢字\r\nthree"))
	draw := func(x, y int) *Screen {
		s := NewScreen(30, 10)
		p.draw(s, x, y, 20, 4)
		return s
	}
	s := draw(0, 0)
	if got := cellsText(s, 0, 1, 20); got != "two 漢字" {
		t.Fatalf("row 1: %q", got)
	}
	p.write([]byte("\r\x1b[2Kthree changed"))
	s = draw(5, 2) // moved, with only the last row changed
	for row, want := range []string{"one", "two 漢字", "three changed", ""} {
		if got := cellsText(s, 5, 2+row, 20); got != want {
			t.Errorf("row %d: %q, want %q", row, got, want)
		}
	}
	// Narrower: every row read again.
	s = NewScreen(30, 10)
	p.draw(s, 0, 0, 3, 4)
	if got := cellsText(s, 0, 2, 3); got != "thr" {
		t.Errorf("narrower: %q", got)
	}
}

// Scrolling back redraws the rows it moves.
func TestPaneTermDrawScrolls(t *testing.T) {
	p, err := newPaneTerm(20, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	p.write([]byte("a\r\nb\r\nc\r\nd\r\ne"))
	s := NewScreen(20, 3)
	p.draw(s, 0, 0, 20, 3)
	if got := cellsText(s, 0, 0, 20); got != "c" {
		t.Fatalf("top row %q", got)
	}
	p.scroll(-2)
	s = NewScreen(20, 3)
	p.draw(s, 0, 0, 20, 3)
	for row, want := range []string{"a", "b", "c"} {
		if got := cellsText(s, 0, row, 20); got != want {
			t.Errorf("scrolled back, row %d: %q, want %q", row, got, want)
		}
	}
}
