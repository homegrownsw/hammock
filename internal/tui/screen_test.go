package tui

import (
	"bytes"
	"testing"
)

// A frame drawn the same as the last writes nothing; a changed cell, a
// moved cursor or pictures written meanwhile write again.
func TestFlushWritesOnlyChanges(t *testing.T) {
	s := NewScreen(4, 2)
	var out bytes.Buffer
	flush := func() string { out.Reset(); s.Flush(&out); return out.String() }

	s.Text(0, 0, 4, "hi", Cell{})
	s.Cursor(2, 0, true)
	if flush() == "" {
		t.Fatal("first frame wrote nothing")
	}
	if got := flush(); got != "" {
		t.Fatalf("unchanged frame wrote %q", got)
	}
	s.Cursor(1, 0, true)
	if flush() == "" {
		t.Fatal("moved cursor wrote nothing")
	}
	s.Text(0, 1, 4, "x", Cell{})
	if flush() == "" {
		t.Fatal("changed cell wrote nothing")
	}
	s.Touched()
	if flush() == "" {
		t.Fatal("frame after pictures wrote nothing")
	}
}
