//go:build ghostty

package vt

import (
	"fmt"
	"strings"
	"testing"
)

func TestGhosttyAnswersQueriesAndKeepsStyle(t *testing.T) {
	m := New(20, 5)
	defer m.Close()
	var reply []byte
	m.SetResponder(func(b []byte) { reply = append(reply, b...) })
	m.Write([]byte("\x1b[6n")) // cursor position report
	if !strings.HasPrefix(string(reply), "\x1b[1;1R") {
		t.Fatalf("reply %q", reply)
	}
	m.Write([]byte("\x1b[31mred\x1b[0m"))
	// Colours stay palette references (38;5;N), so each client applies its theme.
	if snap := string(m.Snapshot()); !strings.Contains(snap, "red") || !strings.Contains(snap, "38;5;1m") {
		t.Fatalf("snapshot lost style: %q", snap)
	}
}

// Colour queries and the light/dark scheme reflect the client's colours.
func TestGhosttyReportsClientColors(t *testing.T) {
	m := New(20, 5)
	defer m.Close()
	var reply []byte
	m.SetResponder(func(b []byte) { reply = append(reply, b...) })
	m.SetColors(Colors{Foreground: 0x1f1c1a, Background: 0xf8f9fb, Cursor: 0x1f1c1a, Palette: []uint32{0, 0xff2b13}})
	m.Write([]byte("\x1b]11;?\x1b\\\x1b]4;1;?\x1b\\\x1b[?996n"))
	got := string(reply)
	for _, want := range []string{"rgb:f8f8/f9f9/fbfb", "4;1;rgb:ffff/2b2b/1313", "\x1b[?997;2n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("reply %q lacks %q", got, want)
		}
	}
	// A program that enabled mode 2031 hears about the switch to dark.
	reply = nil
	m.Write([]byte("\x1b[?2031h"))
	m.SetColors(Colors{Foreground: 0xfffaf5, Background: 0x06070c, Dark: true})
	if !strings.Contains(string(reply), "\x1b[?997;1n") {
		t.Fatalf("no dark report: %q", reply)
	}
}

// The mirror keeps 10,000 lines of scrollback, not libghostty's default byte
// limit (about one page), so an attach replays the pane's whole history.
func TestGhosttyKeepsScrollbackLines(t *testing.T) {
	m := New(80, 24)
	defer m.Close()
	var b strings.Builder
	for i := range 14000 {
		fmt.Fprintf(&b, "\x1b[32mline %05d\x1b[0m some log output\r\n", i)
	}
	m.Write([]byte(b.String()))
	snap := m.Snapshot()

	// Replay the snapshot into a fresh terminal and count what survived.
	r := New(80, 24)
	defer r.Close()
	r.Write(snap)
	text := r.Text(true)
	first := strings.Index(text, "line ")
	if first < 0 {
		t.Fatalf("no lines replayed (snapshot %d bytes)", len(snap))
	}
	var oldest int
	fmt.Sscanf(text[first:], "line %d", &oldest)
	if kept := 14000 - oldest; kept < 9000 {
		t.Fatalf("replay kept %d lines (snapshot %d bytes), want close to 10,000", kept, len(snap))
	}
}

// A size of 0, or past what a terminal takes, is clamped rather than
// failing: a pane persisted at such a size still starts.
func TestGhosttyClampsSize(t *testing.T) {
	for _, sz := range [][2]int{{0, 0}, {0, 5}, {70000, 70000}} {
		m := New(sz[0], sz[1])
		m.Write([]byte("hi"))
		m.Resize(0, 0)
		m.Resize(1<<20, 3)
		m.Write([]byte("there"))
		if !strings.Contains(m.Text(false), "there") {
			t.Fatalf("%v: text %q", sz, m.Text(false))
		}
		m.Close()
	}
}
