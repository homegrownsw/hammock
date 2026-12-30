package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A turn Claude Code let finish in its grace at the usage limit, told apart
// from any other by its transcript (2.1.358's records).
func TestClaudeWrappedUp(t *testing.T) {
	const (
		prompt  = `{"type":"user","message":{"role":"user","content":"Build it"},"promptSource":"typed"}`
		reply   = `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Done."}],"stop_reason":"end_turn"}}`
		result  = `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"ok"}]}}`
		quoted  = `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"{\"type\":\"user\",\"usageLimitNote\":\"wrap_up\"}"}]}}`
		wrapUp  = `{"type":"user","message":{"role":"user","content":"[Usage limit reached; a short grace allowance remains, then this turn is cut off without warning.]"},"isMeta":true,"turnCompanion":true,"usageLimitNote":"wrap_up"}`
		release = `{"type":"user","message":{"role":"user","content":"[Earlier usage-limit notes no longer apply. Continue working normally.]"},"isMeta":true,"turnCompanion":true,"usageLimitNote":"release"}`
		notice  = `{"type":"system","subtype":"informational","content":"Usage limit reached · set to continue automatically at 7:30pm","isMeta":false}`
		hooks   = `{"type":"system","subtype":"stop_hook_summary"}`
		ended   = `{"type":"system","subtype":"turn_duration","durationMs":5}`
		woken   = `{"type":"user","message":{"role":"user","content":"Another session sent a message"},"isMeta":true}`
	)
	big := `{"type":"assistant","message":{"content":[{"type":"text","text":"` + strings.Repeat("x", wrapUpChunk+100) + `"}]}}`
	for _, c := range []struct {
		name  string
		lines []string
		want  bool
	}{
		{"as its Stop runs", []string{prompt, reply, result, wrapUp, reply, result, reply}, true},
		{"once the turn's over", []string{prompt, wrapUp, reply, hooks, notice, ended}, true},
		{"the notice alone", []string{prompt, reply, hooks, notice, ended}, true},
		{"further back than one read", []string{prompt, wrapUp, big, result, big, reply}, true},
		{"an ordinary turn", []string{prompt, reply, result, reply}, false},
		{"the turn after one", []string{prompt, wrapUp, reply, hooks, notice, ended, prompt, release, reply}, false},
		{"the turn after one, begun by no message", []string{prompt, wrapUp, reply, hooks, notice, ended, woken, reply}, false},
		{"a tool's output that quotes it", []string{prompt, reply, quoted, reply}, false},
		{"empty", nil, false},
	} {
		path := filepath.Join(t.TempDir(), "s.jsonl")
		if err := os.WriteFile(path, []byte(strings.Join(c.lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := claudeWrappedUp(path); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	if claudeWrappedUp(filepath.Join(t.TempDir(), "none.jsonl")) {
		t.Error("no file: wrapped up")
	}
}
