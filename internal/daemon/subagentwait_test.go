package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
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

// TestStoppedWhileWaiting: newer Claude Codes record a stopped subagent as
// finished and stoppedByUser, with no notice. One stopped while waiting on
// its own background work (its parent's last word) isn't running, though
// that work never said it ended, unless it wrote after the record (resumed).
func TestStoppedWhileWaiting(t *testing.T) {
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
	waited := start.Add(time.Minute)
	waits := &subagentWaits{}

	// It handed back with a shell still running, which never reported.
	write("agent-w1.jsonl", `{"type":"user","toolUseResult":{"stdout":"","backgroundTaskId":"bsh1"}}`+"\n", waited)
	appendTo(t, session, notice(t, "queue-operation", "w1", `Agent "Shop" is waiting on its own background work`, waited))
	write("agent-w1.meta.json", `{"description":"Shop","finished":true}`, waited)
	if !subagentRunning(waits, session, "w1", subagentMeta{Finished: true}, start) {
		t.Fatal("waiting, before it was stopped: not running")
	}

	stopped := time.Now().Add(-10 * time.Minute)
	write("agent-w1.meta.json", `{"description":"Shop","finished":true,"stoppedByUser":true}`, stopped)
	m := subagentMeta{Finished: true, StoppedByUser: true}
	if subagentRunning(waits, session, "w1", m, start) {
		t.Fatal("stopped while waiting: still running")
	}
	if n := runningSubagents(session, waits, start); n != 0 {
		t.Fatalf("running %d, want 0", n)
	}
	// Resumed (SendMessage) since: running again.
	write("agent-w1.jsonl", "{}\n{}\n", time.Now())
	if !subagentRunning(waits, session, "w1", m, start) {
		t.Fatal("resumed after it was stopped: not running")
	}
}

// TestSubagentWorkEnded: a subagent waiting on its own background work
// stops running once each task it started has said it ended (a shell's
// exit, a Monitor's expiry, a subagent of its own done), though no notice
// of its own says so: the late ones go to the agent's transcript.
func TestSubagentWorkEnded(t *testing.T) {
	session := filepath.Join(t.TempDir(), "s.jsonl")
	subs := filepath.Join(strings.TrimSuffix(session, ".jsonl"), "subagents")
	if err := os.MkdirAll(subs, 0o700); err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(-time.Hour)
	own := filepath.Join(subs, "agent-a1.jsonl")
	waits := &subagentWaits{}
	finished := subagentMeta{Finished: true}
	running := func() bool { t.Helper(); return subagentRunning(waits, session, "a1", finished, start) }
	result := func(r string) string {
		return `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"ok"}]},"toolUseResult":` + r + "}\n"
	}
	monitor := func(id, event string, at time.Time) string {
		return `{"type":"queue-operation","operation":"enqueue","timestamp":"` + at.UTC().Format(time.RFC3339Nano) +
			`","content":"<task-notification>\n<task-id>` + id + `</task-id>\n<summary>Monitor event: \"tests\"</summary>\n<event>` + event + `</event>\n</task-notification>"}` + "\n"
	}

	// It started two shells, a Monitor and a subagent; one shell ended
	// before it handed back.
	appendTo(t, own, result(`{"stdout":"","backgroundTaskId":"sh1"}`)+result(`{"stdout":"","backgroundTaskId":"sh2"}`)+
		result(`{"taskId":"mo1","timeoutMs":1800000,"persistent":false}`)+
		result(`{"isAsync":true,"status":"async_launched","agentId":"k1","description":"Kit"}`)+
		notice(t, "user", "sh1", "Background command \"make\" completed (exit code 0)", start.Add(time.Minute)))
	appendTo(t, session, notice(t, "queue-operation", "a1", `Agent "Tidy" is waiting on its own background work`, start.Add(2*time.Minute)))
	if !running() {
		t.Fatal("waiting on its work: not running")
	}
	// A Monitor's event isn't its end, nor is its subagent's waiting.
	appendTo(t, session, monitor("mo1", "Test run passed", start.Add(3*time.Minute))+
		notice(t, "queue-operation", "k1", `Agent "Kit" is waiting on its own background work`, start.Add(3*time.Minute))+
		notice(t, "queue-operation", "sh2", `Background command "loop" failed with exit code 144`, start.Add(4*time.Minute)))
	if !running() {
		t.Fatal("a Monitor's event or a waiting subagent counted as ended")
	}
	appendTo(t, session, monitor("mo1", "[Monitor expired after 30m with 1 event delivered. Re-arm it if you still need the watch.]", start.Add(5*time.Minute)))
	if !running() {
		t.Fatal("its subagent still waits: not running")
	}
	appendTo(t, session, notice(t, "queue-operation", "k1", `Agent "Kit" completed`, start.Add(6*time.Minute)))
	if running() {
		t.Fatal("all its work ended: still running")
	}
	// Resumed and started more: running again.
	appendTo(t, own, result(`{"stdout":"","backgroundTaskId":"sh3"}`))
	if !running() {
		t.Fatal("started more work: not running")
	}
}

// A subagents folder's listing is kept while the folder's time stays as it
// was, but not if that time was too recent to tell a change in the same
// clock tick by (some filesystems' tick every few milliseconds).
func TestSubagentNamesCache(t *testing.T) {
	var w subagentWaits
	dir := t.TempDir()
	write := func(name string) {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	list := func() string {
		names, err := w.names(dir)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(names, ",")
	}
	write("a")
	st, _ := os.Stat(dir)
	if got := list(); got != "a" {
		t.Fatalf("got %q", got)
	}
	// Changed just now, a file added in the same tick (the folder's time
	// as it was) is still seen.
	write("b")
	_ = os.Chtimes(dir, st.ModTime(), st.ModTime())
	if got := list(); got != "a,b" {
		t.Errorf("added in the same tick: got %q", got)
	}
	// Changed long ago, it's kept: an unseen change is one that leaves
	// the folder's time as it was.
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(dir, old, old)
	list()
	write("c")
	_ = os.Chtimes(dir, old, old)
	if got := list(); got != "a,b" {
		t.Errorf("not kept: got %q", got)
	}
	// Any change of the folder's time lists it again.
	write("d")
	if got := list(); got != "a,b,c,d" {
		t.Errorf("after a change: got %q", got)
	}
}

// A subagent's record is read again when it changes, and when it changed
// too recently to tell by its time.
func TestSubagentMetaCache(t *testing.T) {
	var w subagentWaits
	path := filepath.Join(t.TempDir(), "agent-a1.meta.json")
	put := func(s string, at time.Time) {
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(path, at, at)
	}
	desc := func() string {
		m, ok := w.meta(path)
		if !ok {
			t.Fatal("unread")
		}
		return m.Description
	}
	now := time.Now()
	put(`{"description":"one"}`, now)
	desc()
	put(`{"description":"two"}`, now) // same size, same time
	if got := desc(); got != "two" {
		t.Errorf("rewritten in the same tick: got %q", got)
	}
	old := now.Add(-time.Hour)
	put(`{"description":"two"}`, old)
	desc()
	put(`{"description":"three"}`, old.Add(time.Millisecond))
	if got := desc(); got != "three" {
		t.Errorf("rewritten: got %q", got)
	}
}

// Within a pass, a transcript is read for notices once; passes that keep
// overlapping still read it again before long.
func TestSubagentPassReadsOnce(t *testing.T) {
	var w subagentWaits
	session := filepath.Join(t.TempDir(), "s.jsonl")
	at := time.Now()
	appendTo(t, session, notice(t, "user", "a1", `Agent "One" is waiting on its own background work`, at))
	first := w.pass()
	if !w.lastNotice(session, "a1").waiting {
		t.Fatal("no notice")
	}
	appendTo(t, session, notice(t, "user", "a1", `Agent "One" completed`, at.Add(time.Second)))
	if !w.lastNotice(session, "a1").waiting {
		t.Error("read twice in a pass")
	}
	// Another pass begins before the first ends, and so on.
	second := w.pass()
	first()
	time.Sleep(freshFor + 20*time.Millisecond)
	if w.lastNotice(session, "a1").waiting {
		t.Error("overlapping passes never read it again")
	}
	second()
	// Outside a pass, it's always read.
	appendTo(t, session, notice(t, "user", "a1", `Agent "One" is waiting on its own background work`, at.Add(2*time.Second)))
	if !w.lastNotice(session, "a1").waiting {
		t.Error("outside a pass: not read")
	}
}

// TestNoticeFollowLines: a transcript is read a line at a time, lines longer
// than the reader's buffer included, and a line still being written is left
// for the next read.
func TestNoticeFollowLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	at := time.Now().Add(-time.Minute)
	long := `{"type":"assistant","message":{"content":"` + strings.Repeat("x", 200<<10) + `"}}` + "\n"
	waiting := notice(t, "user", "a1", "Agent is waiting on its own background work", at)
	appendTo(t, path, long+waiting[:len(waiting)/2])
	var f noticeFollow
	f.last = map[string]subNotice{}
	f.read(path)
	if f.off != int64(len(long)) || len(f.last) != 0 {
		t.Fatalf("after a partial line: off %d (want %d), %d notices", f.off, len(long), len(f.last))
	}
	appendTo(t, path, waiting[len(waiting)/2:]+long)
	f.read(path)
	if n := f.last["a1"]; !n.waiting || f.off != int64(2*len(long)+len(waiting)) {
		t.Fatalf("after the rest: %+v, off %d", n, f.off)
	}
}

// TestSubagentWaitsFilesBounded: the transcripts followed are bounded.
func TestSubagentWaitsFilesBounded(t *testing.T) {
	var w subagentWaits
	dir := t.TempDir()
	for i := range maxFollowed + 10 {
		w.lastNotice(filepath.Join(dir, strconv.Itoa(i)+".jsonl"), "x")
	}
	if len(w.files) > maxFollowed {
		t.Fatalf("%d transcripts followed, want at most %d", len(w.files), maxFollowed)
	}
}
