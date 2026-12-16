//go:build ghostty

package vt

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// fill writes n numbered lines of text.
func fill(m Mirror, n int) {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "line %d: the quick brown fox jumps over the lazy dog\r\n", i)
	}
	m.Write([]byte(b.String()))
}

// wholeText is Text(false) as it was: the whole terminal formatted, then its
// last rows lines.
func wholeText(m Mirror, rows int) string {
	s := m.Text(true)
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > rows {
		lines = lines[len(lines)-rows:]
	}
	return strings.Join(lines, "\n")
}

// The screen's text is the same as the last screenful of the whole
// terminal's, whatever is above or below.
func TestTextIsLastScreenful(t *testing.T) {
	const cols, rows = 80, 24
	cases := map[string]func(m Mirror){
		"empty":          func(m Mirror) {},
		"short":          func(m Mirror) { fill(m, 5) },
		"exactly a page": func(m Mirror) { fill(m, rows-1) },
		"scrollback":     func(m Mirror) { fill(m, 3000) },
		// Cleared: the screen is blank, its old lines in scrollback.
		"cleared": func(m Mirror) { fill(m, 100); m.Write([]byte("\x1b[H\x1b[2J")) },
		"cleared then short": func(m Mirror) {
			fill(m, 100)
			m.Write([]byte("\x1b[H\x1b[2J"))
			fill(m, 3)
		},
		"blank lines at the bottom": func(m Mirror) { fill(m, 100); m.Write([]byte("\x1b[5;1H\x1b[J")) },
		// More than a screenful of blank lines, and more than two.
		"blank lines after":      func(m Mirror) { fill(m, 100); m.Write([]byte(strings.Repeat("\r\n", 30))) },
		"many blank lines after": func(m Mirror) { fill(m, 100); m.Write([]byte(strings.Repeat("\r\n", 150))) },
		"only blank lines":       func(m Mirror) { m.Write([]byte(strings.Repeat("\r\n", 200))) },
		"cleared twice": func(m Mirror) {
			fill(m, 100)
			m.Write([]byte("\x1b[H\x1b[2J"))
			m.Write([]byte("\x1b[H\x1b[2J"))
		},
		"wrapped and wide": func(m Mirror) {
			fill(m, 40)
			m.Write([]byte(strings.Repeat("wide 漢字 and emoji 👍 ", 20) + "\r\n"))
		},
		"alternate screen": func(m Mirror) {
			fill(m, 100)
			m.Write([]byte("\x1b[?1049h\x1b[Hmenu\r\n  ❯ 1. Yes\r\n    2. No"))
		},
	}
	for name, setup := range cases {
		m := New(cols, rows)
		setup(m)
		if got, want := m.Text(false), wholeText(m, rows); got != want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, want)
		}
		m.Close()
	}
}

// A screen ending in more blank lines than maxScreens screenfuls shows
// only what's in them: the text above isn't looked for through all of the
// scrollback.
func TestTextLooksBackBounded(t *testing.T) {
	const cols, rows = 80, 24
	m := New(cols, rows)
	defer m.Close()
	fill(m, 3000)
	m.Write([]byte(strings.Repeat("\r\n", (maxScreens+1)*rows)))
	if got := m.Text(false); strings.TrimSpace(got) != "" {
		t.Fatalf("got %q, want the blank lines it ends in", got)
	}
	m.Write([]byte("prompt"))
	if got := m.Text(false); !strings.HasSuffix(got, "prompt") {
		t.Fatalf("got %q, want the screen's text", got)
	}
}

func BenchmarkText(b *testing.B) {
	for _, n := range []int{10, 10000} {
		b.Run(fmt.Sprintf("lines=%d", n), func(b *testing.B) {
			m := New(180, 50)
			defer m.Close()
			fill(m, n)
			b.ReportAllocs()
			for b.Loop() {
				m.Text(false)
			}
		})
	}
}

func BenchmarkBottomText(b *testing.B) {
	m := New(180, 50)
	defer m.Close()
	fill(m, 200)
	b.ReportAllocs()
	for b.Loop() {
		m.BottomText(20)
	}
}

// The screen's text, kept between reads, follows what's written and
// resizes.
func TestTextFollowsChanges(t *testing.T) {
	m := New(40, 5)
	defer m.Close()
	m.Write([]byte("\r\n\r\n\r\n\r\none")) // on the bottom row
	if got := m.Text(false); got != "\n\n\n\none" {
		t.Fatalf("got %q", got)
	}
	if got := m.BottomText(1); got != "one\n" {
		t.Fatalf("bottom: got %q", got)
	}
	m.Write([]byte(" two"))
	if got := m.Text(false); got != "\n\n\n\none two" {
		t.Errorf("after a write: got %q", got)
	}
	if got := m.BottomText(1); got != "one two\n" {
		t.Errorf("bottom after a write: got %q", got)
	}
	if got := m.BottomText(2); got != "\none two\n" {
		t.Errorf("bottom, more rows: got %q", got)
	}
	m.Resize(3, 5)
	if got := m.Text(false); got == "\n\n\n\none two" {
		t.Errorf("after a resize: still %q", got)
	}
}

// Compressed, the scrollback reads the same, and a snapshot restores the
// same terminal.
func TestCompressKeepsContents(t *testing.T) {
	m := New(120, 30)
	defer m.Close()
	fill(m, 5000)
	m.Write([]byte("\x1b[1;32mcolour\x1b[0m and wide 漢字\r\n"))
	text, screen, snap := m.Text(true), m.Text(false), m.Snapshot()
	g := m.(*ghosttyMirror)
	m.Compress()
	if u, _ := g.t.MemoryUsage(); u.CompressionSupported && u.Primary.CompressedPages == 0 {
		t.Fatalf("nothing compressed: %+v", u.Primary)
	}
	if m.Text(false) != screen {
		t.Error("the screen changed")
	}
	if m.Text(true) != text {
		t.Error("the scrollback changed")
	}
	if !bytes.Equal(m.Snapshot(), snap) {
		t.Error("the snapshot changed")
	}
	// Read whole, it's compressed again next time; written to, too.
	if !g.inflated {
		t.Error("a whole read didn't count as inflating it")
	}
	m.Compress()
	if g.inflated || g.compressed != g.gen {
		t.Error("not compressed again")
	}
	m.Write([]byte("more\r\n"))
	if g.compressed == g.gen {
		t.Error("new output counted as compressed")
	}
}

// An agent's placeholder, faint or in grey (Claude Code's light theme), is
// left out of BottomText; typed text and its own colours aren't.
func TestBottomTextLeavesOutPlaceholders(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"faint":       {"❯ \x1b[2mTry \"fix lint errors\"\x1b[22m", "❯\n"},
		"rgb grey":    {"❯ \x1b[38;2;95;95;95mTry \"fix lint errors\"\x1b[39m", "❯\n"},
		"palette":     {"❯ \x1b[90mTry\x1b[39m \x1b[38;5;244mthis\x1b[39m", "❯\n"},
		"typed":       {"❯ fix the \x1b[38;2;95;95;95mbug\x1b[39m", "❯ fix the\n"},
		"coloured":    {"❯ \x1b[38;2;215;119;87m/review\x1b[39m now", "❯ /review now\n"},
		"black/white": {"❯ \x1b[38;2;0;0;0mdark\x1b[39m \x1b[38;2;255;255;255mlight\x1b[39m", "❯ dark light\n"},
	} {
		m := New(60, 3)
		m.Write([]byte("\r\n\r\n" + tc.in))
		if got := m.BottomText(1); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
		m.Close()
	}
}
