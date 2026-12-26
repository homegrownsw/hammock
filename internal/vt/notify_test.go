//go:build ghostty

package vt

import (
	"slices"
	"testing"
)

// What a terminal takes for a notification or a bell, and what looks like
// one but isn't.
func TestNotifyHandler(t *testing.T) {
	for _, c := range []struct {
		name, out string
		notes     []Notification
		bells     int
	}{
		{"OSC 9", "\x1b]9;Build done\x07", []Notification{{Body: "Build done"}}, 0},
		{"OSC 9 ended by ST", "\x1b]9;Build; done\x1b\\", []Notification{{Body: "Build; done"}}, 0},
		{"OSC 777", "\x1b]777;notify;Tests;2 failed\x07", []Notification{{"Tests", "2 failed"}}, 0},
		{"progress", "\x1b]9;4;1;40\x07\x1b]9;4;3\x07\x1b]9;4;0\x07", nil, 0},
		{"progress that doesn't parse", "\x1b]9;4;\x07\x1b]9;4;9;50\x07", nil, 0},
		{"another ConEmu command", "\x1b]9;9;/tmp\x07", nil, 0},
		{"words that begin with a number", "\x1b]9;42 tests passed\x07", []Notification{{Body: "42 tests passed"}}, 0},
		{"another OSC 777", "\x1b]777;preexec\x07", nil, 0},
		{"the bell", "a\ab", nil, 1},
		{"a title's end", "\x1b]0;vim\x07", nil, 0},
	} {
		m := New(80, 24)
		var notes []Notification
		bells := 0
		m.SetNotifyHandler(func(n Notification) { notes = append(notes, n) }, func() { bells++ })
		// As a PTY may hand it over, split anywhere.
		for _, b := range []byte(c.out) {
			m.Write([]byte{b})
		}
		if !slices.Equal(notes, c.notes) || bells != c.bells {
			t.Errorf("%s: notified %q and rang %d, want %q and %d", c.name, notes, bells, c.notes, c.bells)
		}
		// Drawing it again, as a client attaching or a restarted daemon does, says nothing.
		s := m.Snapshot()
		again := New(80, 24)
		again.SetNotifyHandler(func(n Notification) { t.Errorf("%s: its snapshot notified %q", c.name, n) }, func() { t.Errorf("%s: its snapshot rang", c.name) })
		again.Write(s)
		again.Close()
		m.Close()
	}
}
