//go:build ghostty

package vt

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.mitchellh.com/libghostty"
)

// shellSession is a shell that marks its prompts, as it writes them: two
// commands with output, then n more, and a prompt being typed at.
func shellSession(n int) string {
	var b strings.Builder
	command := func(cmd, output string) {
		b.WriteString("\x1b]133;A\x1b\\~/app\r\n\x1b[32m$ \x1b[0m\x1b]133;B\x1b\\" + cmd + "\r\n\x1b]133;C\x1b\\" + output + "\x1b]133;D;0\x1b\\")
	}
	b.WriteString("welcome\r\n")
	command("make", "one\r\n\r\ntwo\r\n")
	command("true", "")
	for i := range n {
		command(fmt.Sprintf("echo %d", i), fmt.Sprintf("%d\r\n", i))
	}
	b.WriteString("\x1b]133;A\x1b\\~/app\r\n\x1b[32m$ \x1b[0m\x1b]133;B\x1b\\typing")
	return b.String()
}

// rowMarks is each row's place in a prompt, from the top of the scrollback.
func rowMarks(t *testing.T, m *ghosttyMirror) []libghostty.RowSemanticPrompt {
	t.Helper()
	history, err := m.t.ScrollbackRows()
	if err != nil {
		t.Fatal(err)
	}
	var out []libghostty.RowSemanticPrompt
	for y := range int(history) + m.rows {
		ref, err := m.t.GridRef(libghostty.Point{Tag: libghostty.PointTagScreen, Y: uint32(y)})
		if err != nil {
			t.Fatal(err)
		}
		row, err := ref.Row()
		if err != nil {
			t.Fatal(err)
		}
		s, err := row.Semantic()
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

// A client fed a snapshot can go to the prompts that were there before it
// attached, and what's written next goes on from the prompt, or the
// output, it was at.
func TestSnapshotKeepsPrompts(t *testing.T) {
	for name, session := range map[string]string{
		"at a prompt":                     shellSession(3),
		"in scrollback":                   shellSession(40),
		"a command running":               shellSession(0) + "\r\n\x1b]133;C\x1b\\",
		"a command running, with output":  shellSession(0) + "\r\n\x1b]133;C\x1b\\building\r\nmore",
		"back to back prompts":            "\x1b]133;A\x07$ \x1b]133;B\x07\r\n\x1b]133;A\x07$ \x1b]133;B\x07",
		"typing marked to its line's end": "\x1b]133;A\x07$ \x1b]133;I\x07make\r\nbuilding\r\n",
		"reset":                           shellSession(2) + "\x1bcafter\r\n",
		"no prompts":                      "one\r\ntwo\r\n",
		"a prompt under coloured output":  "\x1b[41mred\x1b[K\x1b[0m\r\n" + shellSession(1),
		"a command longer than the width": "\x1b]133;A\x07$ \x1b]133;B\x07" + strings.Repeat("x", 70) + "\r\n\x1b]133;C\x07done\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			m := New(30, 8).(*ghosttyMirror)
			defer m.Close()
			m.Write([]byte(session))
			m2 := New(30, 8).(*ghosttyMirror)
			defer m2.Close()
			m2.Write(m.Snapshot())
			if got, want := m2.Text(true), m.Text(true); got != want {
				t.Errorf("text %q, want %q", got, want)
			}
			if got, want := rowMarks(t, m2), rowMarks(t, m); !slices.Equal(got, want) {
				t.Errorf("rows %v, want %v", got, want)
			}
			for _, m := range []*ghosttyMirror{m, m2} {
				m.Write([]byte("\r\nnext\r\n"))
			}
			if got, want := rowMarks(t, m2), rowMarks(t, m); !slices.Equal(got, want) {
				t.Errorf("then rows %v, want %v", got, want)
			}
		})
	}
}

// A shell that redraws only some of its prompt when it's resized keeps the
// rest of it, in a client that attached since too.
func TestSnapshotKeepsWhatTheShellRedraws(t *testing.T) {
	for _, redraw := range []string{"", ";redraw=0", ";redraw=1", ";redraw=last"} {
		m := New(30, 8).(*ghosttyMirror)
		defer m.Close()
		// (Every client starts with a reset, a snapshot's first bytes, after
		// which a shell that doesn't say redraws all of its prompt.)
		m.Write([]byte("\x1bcout\r\n\x1b]133;A" + redraw + "\x1b\\~/app\r\n$ \x1b]133;B\x1b\\typing"))
		m2 := New(30, 8).(*ghosttyMirror)
		defer m2.Close()
		m2.Write(m.Snapshot())
		m.Resize(20, 8)
		m2.Resize(20, 8)
		if got, want := m2.Text(false), m.Text(false); got != want {
			t.Errorf("%q: %q, want %q", redraw, got, want)
		}
	}
}

// Only a prompt's mark says what the shell redraws, wherever it's cut.
func TestRedrawIsReadFromTheMarkAlone(t *testing.T) {
	mark := "\x1b]133;A;redraw=last;aid=1\x1b\\"
	for i := range len(mark) + 1 {
		m := New(30, 8).(*ghosttyMirror)
		m.Write([]byte("\x1b]133;A\x07$ \x1b]133;B\x07grep\r\n\x1b]133;C\x07redraw=0;redraw=1\r\n"))
		if m.redraw != "" {
			t.Fatalf("from output: %q", m.redraw)
		}
		m.Write([]byte(mark[:i]))
		m.Write([]byte(mark[i:] + "redraw=0 "))
		if m.redraw != ";redraw=last" {
			t.Errorf("cut at %d: %q", i, m.redraw)
		}
		m.Close()
	}
}

// A command over several lines the shell placed itself, their rows
// unmarked, is still no output in a client fed a snapshot.
func TestSnapshotKeepsTypedLines(t *testing.T) {
	m := New(30, 8).(*ghosttyMirror)
	defer m.Close()
	m.Write([]byte("\x1b]133;A\x07$ \x1b]133;B\x07for {\x1b[2;1H  print\x1b[3;1H}\r\n\x1b]133;C\x071\r\n2\r\n\x1b]133;D\x07\x1b]133;A\x07$ \x1b]133;B\x07"))
	m2 := New(30, 8).(*ghosttyMirror)
	defer m2.Close()
	m2.Write(m.Snapshot())
	for _, m := range []*ghosttyMirror{m, m2} {
		var got string
		for y := range 5 {
			ref, err := m.t.GridRef(libghostty.Point{Tag: libghostty.PointTagScreen, Y: uint32(y)})
			if err != nil {
				t.Fatal(err)
			}
			c, err := ref.Cell()
			if err != nil {
				t.Fatal(err)
			}
			s, _ := c.Semantic()
			got += map[libghostty.CellSemanticContent]string{libghostty.CellSemanticOutput: "o", libghostty.CellSemanticInput: "i", libghostty.CellSemanticPrompt: "p"}[s]
		}
		if got != "piioo" {
			t.Errorf("rows start with %q, want %q", got, "piioo")
		}
	}
	if got, want := rowMarks(t, m2), rowMarks(t, m); !slices.Equal(got, want) {
		t.Errorf("rows %v, want %v", got, want)
	}
}

func BenchmarkSnapshotPrompts(b *testing.B) {
	for _, marked := range []bool{false, true} {
		b.Run(fmt.Sprintf("marked=%v", marked), func(b *testing.B) {
			m := New(120, 40).(*ghosttyMirror)
			defer m.Close()
			s := shellSession(3500)
			if !marked {
				s = strings.ReplaceAll(s, "\x1b]133;", "\x1b]1337;")
			}
			m.Write([]byte(s))
			for b.Loop() {
				m.Snapshot()
			}
		})
	}
}
