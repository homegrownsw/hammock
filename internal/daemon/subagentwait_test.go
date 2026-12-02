package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// notice is a transcript line carrying a task notification for a subagent,
// as Claude Code writes it: a user prompt, one queued while busy, or (in a
// subagent's transcript) a queued command attached to its turn.
func notice(t *testing.T, kind, id, summary string, at time.Time) string {
	t.Helper()
	text := "<task-notification>\n<task-id>" + id + "</task-id>\n<output-file>/tmp/claude-501/x/tasks/" + id + ".output</output-file>\n<status>completed</status>\n<summary>" + summary + "</summary>\n</task-notification>"
	l := map[string]any{"type": kind, "timestamp": at.UTC().Format(time.RFC3339Nano)}
	switch kind {
	case "user":
		l["message"] = map[string]any{"role": "user", "content": text}
	case "attachment":
		l["attachment"] = map[string]any{"type": "queued_command", "prompt": text}
	default:
		l["operation"], l["content"] = "enqueue", text
	}
	// As Claude Code writes it: < and > as they are.
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(l); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func appendTo(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

// TestSubagentWaiting: a subagent recorded as finished still runs while its
// parent's latest notice says it's waiting on its own background work,
// whether its parent is the agent or another subagent, and only while the
// agent that got that notice runs; a later notice ends it.
func TestSubagentWaiting(t *testing.T) {
	session := filepath.Join(t.TempDir(), "s.jsonl")
	subs := filepath.Join(strings.TrimSuffix(session, ".jsonl"), "subagents")
	if err := os.MkdirAll(subs, 0o700); err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(-time.Hour)
	at := start.Add(time.Minute)
	waits := &subagentWaits{}
	finished := subagentMeta{Finished: true}
	running := func(id string, m subagentMeta, alive time.Time) bool {
		t.Helper()
		return subagentRunning(waits, session, id, m, alive)
	}

	appendTo(t, session, `{"type":"user","message":{"role":"user","content":"go"}}`+"\n")
	if running("a1", finished, start) {
		t.Fatal("finished with no notice: running")
	}
	// Quoted in a tool's output, it's not a notice.
	appendTo(t, session, `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"<task-notification><task-id>a1</task-id> is waiting on its own background work"}]}}`+"\n")
	if running("a1", finished, start) {
		t.Fatal("a quoted notice counted")
	}
	appendTo(t, session, notice(t, "queue-operation", "a1", `Agent "Biomes" is waiting on its own background work`, at))
	if !running("a1", finished, start) {
		t.Fatal("waiting on its own work: not running")
	}
	if running("a1", finished, time.Time{}) {
		t.Fatal("waiting, with the agent gone: running")
	}
	if running("a1", finished, at.Add(time.Second)) {
		t.Fatal("waiting, as told an agent since restarted: running")
	}
	// A line still being written isn't read yet.
	appendTo(t, session, `{"type":"user","message":{"role":"user","content":"<task-notification><task-id>a1</task-id>`)
	if !running("a1", finished, start) {
		t.Fatal("a half-written line counted")
	}
	appendTo(t, session, `<summary>Agent \"Biomes\" completed</summary></task-notification>"}}`+"\n")
	if running("a1", finished, start) {
		t.Fatal("done after waiting: still running")
	}
	if !running("a1", subagentMeta{}, time.Time{}) {
		t.Fatal("unfinished record: not running")
	}

	// A fork's parent is a subagent: its notices are in that one's transcript.
	if err := os.WriteFile(filepath.Join(subs, "agent-p1.meta.json"), []byte(`{"finished":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	appendTo(t, filepath.Join(subs, "agent-p1.jsonl"), notice(t, "attachment", "f1", `Agent "Kit models" is waiting on its own background work`, at))
	if running("f1", finished, start) {
		t.Fatal("looked for a nested subagent's notice in the main transcript")
	}
	if !running("f1", subagentMeta{Finished: true, ParentAgentID: "p1"}, start) {
		t.Fatal("nested subagent waiting: not running")
	}
	if running("f1", subagentMeta{Finished: true, ParentAgentID: "../p1"}, start) {
		t.Fatal("followed a parent id out of the subagents folder")
	}

	// Counted for the pane, with no recent writes of its own.
	if err := os.WriteFile(filepath.Join(subs, "agent-f1.meta.json"), []byte(`{"finished":true,"parentAgentId":"p1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subs, "agent-a1.meta.json"), []byte(`{"finished":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if n := runningSubagents(session, waits, start); n != 2 {
		t.Fatalf("running %d, want 2 (f1 and its parent)", n)
	}
}

// TestStoppedSubagent: one stopped (TaskStop) keeps an unfinished record;
// its parent's notice says it ended, and it isn't running unless it wrote
// after that (resumed). A nested subagent's wait ends with its parent: a
// parent that finished with nothing of its own left isn't waiting on it.
func TestStoppedSubagent(t *testing.T) {
	session := filepath.Join(t.TempDir(), "s.jsonl")
	subs := filepath.Join(strings.TrimSuffix(session, ".jsonl"), "subagents")
	if err := os.MkdirAll(subs, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name, s string, mod time.Time) {
		t.Helper()
		p := filepath.Join(subs, name)
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now().Add(-time.Hour)
	stopped := time.Now().Add(-10 * time.Minute)
	waits := &subagentWaits{}

	// Stopped: its last line written just before the notice.
	write("agent-s1.meta.json", `{"description":"Board view"}`, stopped)
	write("agent-s1.jsonl", "{}\n", stopped.Add(-time.Second))
	if !subagentRunning(waits, session, "s1", subagentMeta{}, start) {
		t.Fatal("unfinished, with no notice: not running")
	}
	appendTo(t, session, notice(t, "queue-operation", "s1", `Agent "Board view" was stopped`, stopped))
	if subagentRunning(waits, session, "s1", subagentMeta{}, start) {
		t.Fatal("stopped: still running")
	}
	// Resumed (SendMessage) since: running again.
	write("agent-s1.jsonl", "{}\n{}\n", time.Now())
	if !subagentRunning(waits, session, "s1", subagentMeta{}, start) {
		t.Fatal("resumed after it stopped: not running")
	}
	write("agent-s1.jsonl", "{}\n", stopped.Add(-time.Second))

	// A nested one, waiting, whose parent has since finished for good.
	write("agent-p1.meta.json", `{"finished":true}`, start)
	write("agent-k1.meta.json", `{"finished":true,"parentAgentId":"p1"}`, start)
	appendTo(t, filepath.Join(subs, "agent-p1.jsonl"), notice(t, "attachment", "k1", `Agent "Kit models" is waiting on its own background work`, start.Add(time.Minute)))
	kit := subagentMeta{Finished: true, ParentAgentID: "p1"}
	if subagentRunning(waits, session, "k1", kit, start) {
		t.Fatal("waiting under a parent that finished: running")
	}
	// While its parent is itself waiting, it is too.
	appendTo(t, session, notice(t, "queue-operation", "p1", `Agent "Planes" is waiting on its own background work`, start.Add(2*time.Minute)))
	if !subagentRunning(waits, session, "k1", kit, start) {
		t.Fatal("waiting under a waiting parent: not running")
	}
	appendTo(t, session, notice(t, "queue-operation", "p1", `Agent "Planes" completed`, start.Add(3*time.Minute)))

	if n := runningSubagents(session, waits, start); n != 0 {
		t.Fatalf("running %d, want 0", n)
	}
}
