//go:build ghostty

package tui

import (
	"bytes"
	"math/rand"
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

// What a terminal shows after any run of frames is what the last frame says,
// with wide characters covered, uncovered and cut off on the way.
func TestFlushLeavesTheTerminalAsDrawn(t *testing.T) {
	const w, h = 12, 3
	rng := rand.New(rand.NewSource(1))
	words := []string{"漢字", "a漢b", "👩‍👩‍👧x", "é│", "plain", "─", "❤️!", " "}
	show := func(p *paneTerm) *Screen {
		s := NewScreen(w, h)
		p.draw(s, 0, 0, w, h)
		return s
	}
	term := func() *paneTerm {
		p, err := newPaneTerm(w, h)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.close)
		return p
	}
	host, s := term(), NewScreen(w, h)
	for frame := range 300 {
		if rng.Intn(4) == 0 {
			s.Clear()
		}
		for range 1 + rng.Intn(3) {
			c := Cell{Bold: rng.Intn(4) == 0}
			if rng.Intn(2) == 0 {
				c.FG, c.HasFG = RGB{uint8(rng.Intn(3) * 90), 10, 20}, true
			}
			if rng.Intn(2) == 0 {
				c.BG, c.HasBG = RGB{1, uint8(rng.Intn(3) * 90), 2}, true
			}
			s.Text(rng.Intn(w), rng.Intn(h), w, words[rng.Intn(len(words))], c)
		}
		var out bytes.Buffer
		s.Flush(&out)
		host.write(out.Bytes())

		fresh, again := term(), NewScreen(w, h)
		copy(again.cells, s.cells)
		out.Reset()
		again.Flush(&out)
		fresh.write(out.Bytes())
		got, want := show(host), show(fresh)
		for i := range got.cells {
			g, w := got.cells[i], want.cells[i]
			if g.Ch == "" && !g.Cont {
				g.Ch = " "
			}
			if w.Ch == "" && !w.Cont {
				w.Ch = " "
			}
			if g != w {
				t.Fatalf("frame %d, cell %d,%d: %+v, want %+v", frame, i%s.W, i/s.W, g, w)
			}
		}
	}
}

// What a program prints in a pane is what the terminal shows, however wide
// each character is: as the pane's own terminal measured it.
func TestPaneReachesTheTerminalWhole(t *testing.T) {
	const w = 24
	for _, text := range []string{"का क्ष राम", "⌚\ufe0e x", "❤️ ok", "1️⃣ 漢字 é", "👩‍👩‍👧 family"} {
		pane, err := newPaneTerm(w, 1)
		if err != nil {
			t.Fatal(err)
		}
		defer pane.close()
		host, err := newPaneTerm(w, 1)
		if err != nil {
			t.Fatal(err)
		}
		defer host.close()
		pane.write([]byte(text))
		s := NewScreen(w, 1)
		pane.draw(s, 0, 0, w, 1)
		var out bytes.Buffer
		s.Flush(&out)
		host.write(out.Bytes())
		got := NewScreen(w, 1)
		host.draw(got, 0, 0, w, 1)
		if g, want := cellsText(got, 0, 0, w), cellsText(s, 0, 0, w); g != want || want != text {
			t.Errorf("%q in the pane, %q in the terminal, want %q", want, g, text)
		}
	}
}

// ⌃B { and } go from command to command, in a pane whose shell marks its
// prompts.
func TestPaneTermScrollsToPrompts(t *testing.T) {
	p, err := newPaneTerm(20, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	p.write([]byte("$ ls\r\na\r\nb\r\n"))
	if p.scrollToPrompt(-1) {
		t.Fatal("no prompts marked, but it went to one")
	}
	for _, cmd := range []string{"one", "two"} {
		p.write([]byte("\x1b]133;A\x07$ \x1b]133;B\x07" + cmd + "\r\n\x1b]133;C\x07" + strings.Repeat("output\r\n", 6)))
	}
	top := func() string {
		s := NewScreen(20, 4)
		p.draw(s, 0, 0, 20, 4)
		return cellsText(s, 0, 0, 20)
	}
	for _, step := range []struct {
		d    int
		want string
	}{{-1, "$ two"}, {-1, "$ one"}, {-1, "$ one"}, {1, "$ two"}, {1, "output"}} {
		if !p.scrollToPrompt(step.d) {
			t.Fatal("prompts marked, but it says there are none")
		}
		if got := top(); got != step.want {
			t.Fatalf("%+d: top row %q, want %q", step.d, got, step.want)
		}
	}
	if back, _, _ := p.scrollback(); back != 0 {
		t.Fatalf("after the last prompt: %d rows back, want the bottom", back)
	}
}
