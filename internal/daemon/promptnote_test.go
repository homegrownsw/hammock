//go:build ghostty

package daemon

import (
	"strings"
	"testing"

	"github.com/homegrownsw/hammock/internal/vt"
)

// Hammock's note under a saved screen that ended at a prompt is part of the
// prompt, not the output of the command typed there, and what comes after
// it isn't the prompt's.
func TestNoteUnderAPromptIsNotOutput(t *testing.T) {
	const output = "\x1b]133;C\x1b\\"
	p := &pane{mirror: vt.New(40, 10)}
	defer p.mirror.Close()
	p.mirror.Write([]byte("\x1b]133;A\x07$ \x1b]133;B\x07make\r\n\x1b]133;C\x07built\r\n\x1b]133;D\x07\x1b]133;A\x07$ \x1b]133;B\x07"))
	p.writeNoteLocked("restored after restart")
	p.mirror.Write([]byte("hello\r\n"))
	_, after, ok := strings.Cut(string(p.mirror.Snapshot()), "built")
	before, after, found := strings.Cut(after, "restored after restart")
	if !ok || !found {
		t.Fatal("the screen or the note is missing")
	}
	if strings.Contains(before, output) {
		t.Errorf("the note is marked as output: %q", before)
	}
	if between, _, _ := strings.Cut(after, "hello"); !strings.Contains(between, output) {
		t.Errorf("what comes after the note isn't marked as output: %q", between)
	}
}
