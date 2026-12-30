package agentview

import (
	"bufio"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

func feedFile(t *testing.T, path string) *Claude {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c := NewClaude("/private/tmp/agentview-spike")
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 64<<20)
	for sc.Scan() {
		c.Feed(sc.Bytes())
	}
	return c
}

// The spike session: a two-question AskUserQuestion, a Bash permission, a
// plan rejected with feedback, and a free-text answer.
func TestClaudeSpikeSession(t *testing.T) {
	c := feedFile(t, "testdata/spike.jsonl")
	var kinds []string
	for _, b := range c.Blocks() {
		kinds = append(kinds, strings.TrimPrefix(b.Kind.String(), "KIND_"))
	}
	t.Log(strings.Join(kinds, " "))
	var q, bash, plan *pb.AgentBlock
	users := 0
	for _, b := range c.Blocks() {
		switch {
		case b.Kind == pb.AgentBlock_KIND_QUESTION && q == nil:
			q = b
		case b.Kind == pb.AgentBlock_KIND_TOOL && b.Tool == "Bash":
			bash = b
		case b.Kind == pb.AgentBlock_KIND_PLAN:
			plan = b
		case b.Kind == pb.AgentBlock_KIND_USER:
			users++
		}
	}
	if users != 4 {
		t.Errorf("%d user messages, want 4", users)
	}
	if q == nil || len(q.Questions) != 2 || !q.Questions[1].MultiSelect || q.Questions[0].Answer != "Green" || q.Questions[1].Answer != "Apple, Plum" {
		t.Errorf("question block: %v", q)
	}
	if bash == nil || bash.Pending || bash.Input != "touch /tmp/agentview-spike/hello.txt" {
		t.Errorf("bash block: %v", bash)
	}
	if plan == nil || !strings.Contains(plan.Text, "README") || !plan.Error {
		t.Errorf("plan block (rejected with feedback): %v", plan)
	}
	if c.Pending() != nil {
		t.Errorf("nothing should be pending at the end")
	}
	if !c.Referenced("/private/tmp/agentview-spike/README.md") && !c.Referenced("/tmp/agentview-spike/hello.txt") {
		t.Log("note: no referenced paths recorded")
	}
}

func TestReadScreen(t *testing.T) {
	for _, tc := range []struct {
		file     string
		options  int
		first    string
		selected int
		title    string
	}{
		{"permission.txt", 4, "Yes", 1, "Do you want to proceed?"},
		{"questions.txt", 5, "Red", 1, "What is your favourite colour?"},
		{"submit.txt", 2, "Submit answers", 1, "Ready to submit your answers?"},
		{"plan.txt", 3, "Yes, and use auto mode", 1, "Claude has written up a plan and is ready to execute. Would you like to proceed?"},
		{"codex-permission.txt", 3, "Yes, proceed (y)", 1, "$ touch hello.txt"},
	} {
		b, err := os.ReadFile("testdata/" + tc.file)
		if err != nil {
			t.Fatal(err)
		}
		sc := ReadScreen(string(b))
		if len(sc.Options) != tc.options || sc.Options[0] != tc.first || sc.Selected != tc.selected || sc.Title != tc.title {
			t.Errorf("%s: %+v", tc.file, sc)
		}
	}
	if sc := ReadScreen("❯ hello\n"); len(sc.Options) != 0 {
		t.Errorf("no menu expected: %+v", sc)
	}
}

// The working row shows the word Claude Code picked ("Hatching…"), or nothing
// (the app's "Working…") when there's no spinner line to read it from.
func TestSpinnerStatus(t *testing.T) {
	bar := strings.Repeat("─", 40)
	for _, c := range []struct{ screen, want string }{
		{"⏺ Reading files\n\n✽ Hatching… (23s · ↓ 1.9k tokens · thought for 2s)\n\n" + bar + "\n❯ \n" + bar + "\n  ⏵⏵ auto mode on\n", "Hatching…"},
		{"✻ Percolating… (12s · esc to interrupt)\n> ", "Percolating…"},
		{"· Running the tests… (1m 4s · ↑ 312 tokens)\n" + bar + "\n❯ \n", "Running the tests…"},
		{"✶ Clauding…\n" + bar + "\n❯ \n", "Clauding…"},
		{"⏺ Done.\n\n✻ Worked for 23s\n\n" + bar + "\n❯ \n", ""},
		{"⏺ Writing files…\n" + bar + "\n❯ \n", ""},
		{"❯ hello\n", ""},
		{"• Working (12s • esc to interrupt)\n› ", "Working (12s • esc to interrupt)"},
		// Words from the conversation aren't the spinner, even quoting it.
		{"⏺ It only read the line when it contained \"esc to interrupt\". Current\n  status line when it contained \"esc to interrupt\" (it's now `✽ Hatching… (23s)`)\n\n" + bar + "\n❯ \n", ""},
	} {
		if got := ReadScreen(c.screen).Status; got != c.want {
			t.Errorf("status of %q = %q, want %q", c.screen, got, c.want)
		}
	}
	if sc := ReadScreen("  the status line when it contained \"esc to interrupt\"\n❯ \n"); sc.Working {
		t.Error("quoted words read as working")
	}
}

// /compact fires no hook: only the screen says it's working, with its
// spinner and "esc to interrupt" in the footer under the input box.
func TestCompactingIsWorking(t *testing.T) {
	bar := strings.Repeat("─", 40)
	screen := "❯ /compact\n\n✶ Compacting conversation… (0s)\n  ⎿  Tip: Send a message mid-task to steer Claude\n\n" + bar + "\n❯ \n" + bar +
		"\n   ~/Developer/app\n  ◆ Haiku 5.5 medium  ·  $0.01\n  ⏵⏵ auto mode on (shift+tab to cycle) · esc to interrupt\n"
	if sc := ReadScreen(screen); !sc.Working || sc.Status != "Compacting conversation…" {
		t.Errorf("compacting: working %v, status %q", sc.Working, sc.Status)
	}
	// Done: the footer no longer offers to interrupt.
	done := "❯ /compact\n  ⎿  Compacted (ctrl+o to see full summary)\n\n" + bar + "\n❯ \n" + bar + "\n  ⏵⏵ auto mode on (shift+tab to cycle)\n"
	if ReadScreen(done).Working {
		t.Error("compacted read as working")
	}
	// The footer alone, with no spinner over it, isn't read as working.
	if ReadScreen("⏺ Done.\n" + bar + "\n❯ \n" + bar + "\n  ⏵⏵ auto mode on · esc to interrupt\n").Working {
		t.Error("footer without a spinner read as working")
	}
}

func TestAnswerSteps(t *testing.T) {
	b, _ := os.ReadFile("testdata/questions.txt")
	sc := ReadScreen(string(b))
	cur := Prompt(sc, nil)
	if cur.Kind != pb.AgentPrompt_KIND_QUESTION || cur.Other != 4 || cur.Descriptions[0] != "Red" || cur.Tabs == "" {
		t.Fatalf("prompt %+v", cur)
	}
	steps, err := AnswerSteps(cur, &pb.AgentAnswer{OptionsSeen: cur.Options, Option: 2}, false, true)
	if err != nil || len(steps) != 1 || string(steps[0].Keys) != "2" || !steps[0].Ready(sc) {
		t.Fatalf("steps %v, %v", steps, err)
	}
	steps, _ = AnswerSteps(cur, &pb.AgentAnswer{OptionsSeen: cur.Options, Option: 4, Text: "hot chocolate"}, false, true)
	if len(steps) != 3 || string(steps[1].Keys) != "hot chocolate" || string(steps[2].Keys) != "\x1b[13u" {
		t.Errorf("typed answer: %v", steps)
	}
	// Multi-select: tick 1 and 3 when 1 is already ticked.
	multi := &pb.AgentPrompt{Options: []string{"Apple", "Pear", "Plum", "Type something"}, MultiSelect: true, Checked: []bool{true, false, false, false}}
	steps, _ = AnswerSteps(multi, &pb.AgentAnswer{OptionsSeen: multi.Options, Toggles: []int32{1, 3}}, false, true)
	var keys []string
	for _, s := range steps {
		keys = append(keys, string(s.Keys))
	}
	if strings.Join(keys, " ") != "3 \x1b[C \x1b[13u" {
		t.Errorf("multi keys %q", keys)
	}
	// A prompt that changed since the client saw it is refused.
	if _, err := AnswerSteps(cur, &pb.AgentAnswer{OptionsSeen: []string{"Yes", "No"}, Option: 1}, false, true); err != ErrMismatch {
		t.Errorf("want ErrMismatch, got %v", err)
	}
}

// Claude Code's multi-select question, as it shows it: a number toggles a
// box without moving the selection, and "Type something" takes text only
// while selected (typing ticks it).
func TestMultiSelectSteps(t *testing.T) {
	b, err := os.ReadFile("testdata/multi-select.txt")
	if err != nil {
		t.Fatal(err)
	}
	sc := ReadScreen(string(b))
	cur := Prompt(sc, nil)
	if !cur.MultiSelect || cur.Checkboxes != 4 || cur.Other != 4 || cur.Selected != 3 || len(cur.Options) != 5 ||
		cur.Descriptions[3] != "" || !cur.Checked[1] || cur.Checked[0] {
		t.Fatalf("prompt %+v", cur)
	}
	keys := func(steps []Step) string {
		var k []string
		for _, s := range steps {
			k = append(k, strings.NewReplacer("\x1b[A", "↑", "\x1b[B", "↓", "\x1b[C", "→").Replace(string(s.Keys)))
		}
		return strings.Join(k, " ")
	}
	// Ticks only.
	steps, err := AnswerSteps(cur, &pb.AgentAnswer{OptionsSeen: cur.Options, Toggles: []int32{1, 3}}, false, true)
	if err != nil || keys(steps) != "1 2 3 →" || !steps[0].Ready(sc) {
		t.Fatalf("ticks: %q, %v", keys(steps), err)
	}
	// Ticks and typed text: down to "Type something", the text, up out of it, →.
	steps, err = AnswerSteps(cur, &pb.AgentAnswer{OptionsSeen: cur.Options, Toggles: []int32{2}, Text: "Mango"}, false, true)
	if err != nil || keys(steps) != "↓ Mango ↑ →" || !steps[0].Ready(sc) {
		t.Fatalf("typed: %q, %v", keys(steps), err)
	}
	typing := sc
	typing.Selected = 4
	if steps[0].Ready(typing) || !steps[1].Ready(typing) {
		t.Error("text typed before the selection reached it")
	}
	// An older client's typed answer: the text alone.
	steps, _ = AnswerSteps(cur, &pb.AgentAnswer{OptionsSeen: cur.Options, Option: 4, Text: "Mango"}, false, true)
	if keys(steps) != "2 ↓ Mango ↑ →" {
		t.Errorf("text alone: %q", keys(steps))
	}
	// Chat about this is picked, not ticked.
	steps, _ = AnswerSteps(cur, &pb.AgentAnswer{OptionsSeen: cur.Options, Option: 5}, false, true)
	if keys(steps) != "5" {
		t.Errorf("chat: %q", keys(steps))
	}
}

// Newer Claude Code's one multi-select question has no tab bar: → moves the
// selection to the Submit row under its options, and Enter there submits.
func TestOneMultiSelectSteps(t *testing.T) {
	read := func(f string) Screen {
		b, err := os.ReadFile("testdata/" + f)
		if err != nil {
			t.Fatal(err)
		}
		return ReadScreen(string(b))
	}
	sc, submit := read("cc-multi-one.txt"), read("cc-multi-one-submit.txt")
	cur := Prompt(sc, nil)
	if !cur.MultiSelect || cur.Tabs != "" || cur.Other != 4 || cur.Selected != 1 || sc.OnSubmit {
		t.Fatalf("prompt %+v", cur)
	}
	keys := func(steps []Step) string {
		var k []string
		for _, s := range steps {
			k = append(k, strings.NewReplacer("\x1b[A", "↑", "\x1b[B", "↓", "\x1b[C", "→", "\x1b[13u", "⏎").Replace(string(s.Keys)))
		}
		return strings.Join(k, " ")
	}
	steps, err := AnswerSteps(cur, &pb.AgentAnswer{OptionsSeen: cur.Options, PromptId: cur.PromptId, Toggles: []int32{2}}, false, true)
	if err != nil || keys(steps) != "2 → ⏎" || !steps[0].Ready(sc) {
		t.Fatalf("ticks: %q, %v", keys(steps), err)
	}
	if last := steps[len(steps)-1]; last.Ready(sc) || !last.Ready(submit) {
		t.Error("Enter typed before the selection reached Submit")
	}
	steps, err = AnswerSteps(cur, &pb.AgentAnswer{OptionsSeen: cur.Options, PromptId: cur.PromptId, Toggles: []int32{2}, Text: "Mango"}, false, true)
	if err != nil || keys(steps) != "2 ↓ ↓ ↓ Mango ↑ → ⏎" {
		t.Errorf("typed: %q, %v", keys(steps), err)
	}
}

// Needs You's Allow / Deny: only while a prompt shows, and only into that one.
func TestDecisionSteps(t *testing.T) {
	for _, f := range []string{"permission.txt", "codex-permission.txt"} {
		b, _ := os.ReadFile("testdata/" + f)
		sc := ReadScreen(string(b))
		allow, err := DecisionSteps(sc, "", true, true)
		if err != nil || len(allow) != 1 || string(allow[0].Keys) != "\x1b[13u" || !allow[0].Ready(sc) {
			t.Errorf("%s allow: %v, %v", f, allow, err)
		}
		deny, _ := DecisionSteps(sc, "", false, false)
		if len(deny) != 1 || string(deny[0].Keys) != "\x1b" || !deny[0].Ready(sc) || deny[0].Ready(Screen{}) {
			t.Errorf("%s deny: %v", f, deny)
		}
	}
	// Moved off the first option: its number instead of Enter.
	if s, _ := DecisionSteps(Screen{Options: []string{"Yes", "No"}, Selected: 2}, "", true, false); string(s[0].Keys) != "1" {
		t.Errorf("allow with No selected: %q", s[0].Keys)
	}
	if _, err := DecisionSteps(ReadScreen("$ ls\nfoo bar\n$ "), "", true, false); err != ErrNotAsking {
		t.Errorf("want ErrNotAsking, got %v", err)
	}
}

// Claude Code's workspace trust dialog: a menu without numbers (#47).
func TestTrustDialog(t *testing.T) {
	b, err := os.ReadFile("testdata/trust.txt")
	if err != nil {
		t.Fatal(err)
	}
	sc := ReadScreen(string(b))
	if !sc.Arrows || len(sc.Options) != 2 || sc.Options[0] != "No, exit" || sc.Options[1] != "Yes, I trust this folder" || sc.Selected != 1 {
		t.Fatalf("screen %+v", sc)
	}
	if !strings.HasPrefix(sc.Title, "Accessing workspace:\n\n/Users/me\n\nQuick safety check: Is this a project you created or one you trust? (Like your own code, a well-known open source project, or work") {
		t.Errorf("title %q", sc.Title)
	}
	cur := Prompt(sc, nil)
	if cur.Kind != pb.AgentPrompt_KIND_QUESTION || len(cur.Options) != 2 {
		t.Fatalf("prompt %+v", cur)
	}
	// Picking "Yes": ↓, then Enter once the screen shows it selected.
	steps, err := AnswerSteps(cur, &pb.AgentAnswer{OptionsSeen: cur.Options, Option: 2}, sc.Arrows, true)
	if err != nil || len(steps) != 2 || string(steps[0].Keys) != "\x1b[B" || string(steps[1].Keys) != "\x1b[13u" || !steps[0].Ready(sc) || steps[1].Ready(sc) {
		t.Fatalf("steps %v, %v", steps, err)
	}
	moved := sc
	moved.Selected = 2
	if !steps[1].Ready(moved) {
		t.Error("Enter not ready with Yes selected")
	}
	// Picking the selected one is just Enter.
	if steps, _ := AnswerSteps(cur, &pb.AgentAnswer{OptionsSeen: cur.Options, Option: 1}, sc.Arrows, false); len(steps) != 1 || string(steps[0].Keys) != "\r" {
		t.Errorf("enter only: %v", steps)
	}
	// Needs You's Allow trusts the folder, not option 1 ("No, exit").
	if allow, err := DecisionSteps(sc, "", true, true); err != nil || len(allow) != 2 || string(allow[0].Keys) != "\x1b[B" {
		t.Errorf("allow %v, %v", allow, err)
	}
	// Typed text has nowhere to go.
	if _, err := AnswerSteps(cur, &pb.AgentAnswer{OptionsSeen: cur.Options, Option: 1, Text: "hi"}, sc.Arrows, false); err == nil {
		t.Error("typed text accepted")
	}
	// ↑ from the third of three, a line at a time, each gated on the last.
	up := arrowSteps(3, 1, []string{"a", "b", "c"}, false)
	if len(up) != 3 || string(up[0].Keys) != "\x1b[A" || string(up[1].Keys) != "\x1b[A" ||
		!up[1].Ready(Screen{Options: []string{"a", "b", "c"}, Selected: 2}) || up[1].Ready(Screen{Options: []string{"a", "b", "c"}, Selected: 3}) {
		t.Errorf("up steps %v", up)
	}
	// The input box, and the dialog quoted in a reply above it, aren't menus.
	quoted := "⏺ It shows:\n\n  Security guide\n\n  ❯ No, exit\n    Yes, I trust this folder\n\n  Enter to confirm · Esc to cancel\n\n───\n❯ \n───\n  ? for shortcuts\n"
	for _, s := range []string{"❯ hello\n", "❯ hello\n  world\n\n Esc to cancel\n", "text\n\n› hello\n  world\n\n Esc to cancel\n", "\n ❯ one\n ❯ two\n\n Enter to confirm\n", quoted} {
		if sc := ReadScreen(s); len(sc.Options) != 0 {
			t.Errorf("%q: no menu expected: %+v", s, sc)
		}
	}
}

func TestClaudeMidTurnMessage(t *testing.T) {
	c := NewClaude("/tmp")
	c.Feed([]byte(`{"type":"user","uuid":"u1","timestamp":"2026-10-30T17:00:00Z","message":{"role":"user","content":"Build the devices screen"}}`))
	c.Feed([]byte(`{"type":"attachment","uuid":"a1","timestamp":"2026-10-30T17:01:00Z","attachment":{"type":"queued_command","prompt":"Make it a tab instead"}}`))
	c.Feed([]byte(`{"type":"attachment","uuid":"a2","timestamp":"2026-10-30T17:01:00Z","attachment":{"type":"file","filename":"x.go"}}`))
	bs := c.Blocks()
	if len(bs) != 2 || bs[1].Kind != pb.AgentBlock_KIND_USER || bs[1].Text != "Make it a tab instead" {
		t.Fatalf("blocks %v", bs)
	}
}

// Claude Code copies the main conversation's messages into a subagent's
// transcript as background; what's sent to the subagent itself still shows.
func TestClaudeSubagentWithoutTheMainChatsMessages(t *testing.T) {
	c := NewClaude("/tmp")
	c.Sidechain = true
	c.Feed([]byte(`{"type":"attachment","isSidechain":true,"uuid":"a1","timestamp":"2026-10-30T17:00:00Z","attachment":{"type":"queued_command","prompt":"Run the app for me","isMeta":true,"origin":{"kind":"unclassified"},"forwardedIntent":{"lineage":"l1","source":"typed"}}}`))
	c.Feed([]byte(`{"type":"user","isSidechain":true,"uuid":"u1","timestamp":"2026-10-30T17:00:01Z","message":{"role":"user","content":"Build the timetables"}}`))
	c.Feed([]byte(`{"type":"attachment","isSidechain":true,"uuid":"a2","timestamp":"2026-10-30T17:01:00Z","attachment":{"type":"queued_command","prompt":"Disk space is cleared","isMeta":true,"origin":{"kind":"unclassified"},"forwardedIntent":{"lineage":"l1","source":"unattributed"}}}`))
	c.Feed([]byte(`{"type":"attachment","isSidechain":true,"uuid":"a3","timestamp":"2026-10-30T17:02:00Z","attachment":{"type":"queued_command","prompt":"Add tests too","isMeta":true,"origin":{"kind":"coordinator"}}}`))
	bs := c.Blocks()
	if len(bs) != 2 || bs[0].Text != "Build the timetables" || bs[1].Text != "Add tests too" {
		t.Fatalf("blocks %v", bs)
	}
}

func TestClaudeMidTurnMessageWithAPicture(t *testing.T) {
	c := NewClaude("/tmp")
	c.Feed([]byte(`{"type":"user","uuid":"u1","timestamp":"2026-10-30T17:00:00Z","message":{"role":"user","content":"Build the devices screen"}}`))
	// With pictures, the prompt is content blocks, as a message's are.
	c.Feed([]byte(`{"type":"attachment","uuid":"a1","timestamp":"2026-10-30T17:01:00Z","attachment":{"type":"queued_command","prompt":[` +
		`{"type":"text","text":"Like this one"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]}}`))
	bs := c.Blocks()
	if len(bs) != 2 || bs[1].Kind != pb.AgentBlock_KIND_USER || bs[1].Text != "Like this one" || len(bs[1].Images) != 1 {
		t.Fatalf("blocks %v", bs)
	}
}

// A picture fed with where its line is stays in the file, read again when
// it's asked for, unless it's escaped there; a file that changed under it
// isn't served.
func TestClaudePicturesLeftInTheFile(t *testing.T) {
	png := base64.StdEncoding.EncodeToString([]byte("\xff\xfe a picture"))
	lines := []string{
		`{"type":"user","uuid":"u0","timestamp":"2026-10-30T17:00:00Z","message":{"role":"user","content":"Hello"}}`,
		`{"type":"user","uuid":"u1","timestamp":"2026-10-30T17:01:00Z","message":{"role":"user","content":[{"type":"text","text":"This one"},` +
			`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + png + `"}}]}}`,
		// Escaped (as no Claude Code writes, but JSON allows): kept.
		`{"type":"user","uuid":"u2","timestamp":"2026-10-30T17:02:00Z","message":{"role":"user","content":[{"type":"text","text":"And this"},` +
			`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + strings.ReplaceAll(png, "/", `\/`) + `"}}]}}`,
	}
	if !strings.Contains(png, "/") {
		t.Fatal("the picture's base64 needs a / to escape")
	}
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := NewClaude("/tmp")
	var at int64
	for _, l := range lines {
		c.FeedAt([]byte(l), path, at)
		at += int64(len(l)) + 1
	}
	bs := c.Blocks()
	if len(bs) != 3 || len(bs[1].Images) != 1 || len(bs[2].Images) != 1 {
		t.Fatalf("blocks %v", bs)
	}
	left, kept := bs[1].Images[0].Ref, bs[2].Images[0].Ref
	if c.images[left].Data != nil || c.images[kept].Data == nil {
		t.Fatalf("left in the file: %v; kept: %v", c.images[left].Data == nil, c.images[kept].Data != nil)
	}
	for _, ref := range []string{left, kept} {
		if img, ok := c.Image(ref); !ok || string(img.Data) != "\xff\xfe a picture" || img.MediaType != "image/png" {
			t.Fatalf("%s: %q %v", ref, img.Data, ok)
		}
	}
	// Rewritten: the bytes where it was aren't it any more.
	if err := os.WriteFile(path, []byte(strings.Repeat("x", int(at))), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Image(left); ok {
		t.Fatal("served a picture from a file that changed")
	}
}

func TestClaudeInterruptedMessageIsReplaced(t *testing.T) {
	c := NewClaude("/tmp")
	c.Feed([]byte(`{"type":"user","uuid":"u0","parentUuid":"p","timestamp":"2026-10-30T17:00:00Z","message":{"role":"user","content":"First"}}`))
	c.Feed([]byte(`{"type":"assistant","uuid":"a0","parentUuid":"u0","timestamp":"2026-10-30T17:00:01Z","message":{"role":"assistant","content":[{"type":"text","text":"Done"}]}}`))
	// Sent, then interrupted before Claude answered: the next message
	// branches from the same point and Claude Code shows only it.
	c.Feed([]byte(`{"type":"user","uuid":"u1","parentUuid":"a0","timestamp":"2026-10-30T17:01:00Z","message":{"role":"user","content":"Some iOS notes:"}}`))
	c.Feed([]byte(`{"type":"user","uuid":"u2","parentUuid":"a0","timestamp":"2026-10-30T17:01:05Z","message":{"role":"user","content":"Some iOS notes: the whole list"}}`))
	if !c.Rewound() {
		t.Fatal("not marked rewound")
	}
	var texts []string
	for _, b := range c.Blocks() {
		texts = append(texts, b.Text)
	}
	if strings.Join(texts, "|") != "First|Done|Some iOS notes: the whole list" {
		t.Fatalf("blocks %q", texts)
	}
	if c.Rewound() {
		t.Fatal("rewound reported twice")
	}
}

// A tool call's result that comes after its branch was dropped changes
// nothing (it used to land on the first block).
func TestClaudeResultForADroppedBranch(t *testing.T) {
	c := NewClaude("/tmp")
	c.Feed([]byte(`{"type":"user","uuid":"u0","parentUuid":"p","timestamp":"2026-10-30T17:00:00Z","message":{"role":"user","content":"First"}}`))
	c.Feed([]byte(`{"type":"assistant","uuid":"a0","parentUuid":"u0","timestamp":"2026-10-30T17:00:01Z","message":{"role":"assistant","content":[{"type":"text","text":"Done"}]}}`))
	c.Feed([]byte(`{"type":"user","uuid":"u1","parentUuid":"a0","timestamp":"2026-10-30T17:01:00Z","message":{"role":"user","content":"List the files"}}`))
	c.Feed([]byte(`{"type":"assistant","uuid":"a1","parentUuid":"u1","timestamp":"2026-10-30T17:01:01Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"ls"}}]}}`))
	c.Feed([]byte(`{"type":"user","uuid":"u2","parentUuid":"a0","timestamp":"2026-10-30T17:01:05Z","message":{"role":"user","content":"List the Go files"}}`))
	if out := c.Feed([]byte(`{"type":"user","uuid":"r1","parentUuid":"a1","timestamp":"2026-10-30T17:01:06Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"a.go\nb.txt"}]}}`)); len(out) != 0 {
		t.Fatalf("result changed %v", out)
	}
	var texts []string
	for _, b := range c.Blocks() {
		texts = append(texts, b.Text+b.Output)
	}
	if strings.Join(texts, "|") != "First|Done|List the Go files" {
		t.Fatalf("blocks %q", texts)
	}
}

func TestPromptTakesFullTextFromTheCall(t *testing.T) {
	screen := "│ How does a guest's Mac reach yours? A shared Group runs on your\n│ Mac, so it needs a path.\n\n❯ 1. Tailscale only\n     Ships now. Colleagues on your tailnet just work; others ne…\n  2. Build a relay now\n     Works with anyone, anywhere, but means building and ho…\n  3. Type something.\n\nEnter to select · Esc to cancel\n"
	sc := ReadScreen(screen)
	if !strings.HasPrefix(sc.Title, "How does a guest's Mac") || strings.Contains(sc.Title, "│") {
		t.Fatalf("title %q", sc.Title)
	}
	call := &pb.AgentBlock{Id: "q", Kind: pb.AgentBlock_KIND_QUESTION, Questions: []*pb.AgentQuestion{{
		Question: "How does a guest's Mac reach yours? (the whole question)",
		Options: []*pb.AgentOption{
			{Label: "Tailscale only", Description: "Ships now. Colleagues on your tailnet just work; others need you to share the Mac."},
			{Label: "Build a relay now", Description: "Works with anyone, anywhere, but means building and hosting a server."},
		},
	}}}
	p := Prompt(sc, call)
	if p.Title != "How does a guest's Mac reach yours? (the whole question)" || !strings.HasSuffix(p.Descriptions[0], "share the Mac.") || !strings.HasSuffix(p.Descriptions[1], "a server.") {
		t.Fatalf("prompt %+v", p)
	}
}

func TestClaudeTaskNotificationIsANote(t *testing.T) {
	c := NewClaude("/tmp")
	// As Claude Code writes it: a user message, from a background subagent.
	msg := "<task-notification>\n<task-id>a1</task-id>\n<status>completed</status>\n<summary>Agent \"Review the diff\" finished</summary>\n<note>It may notify again.</note>\n<result>I found 2 issues.\n\n- One\n- Two</result>\n</task-notification>"
	line, _ := json.Marshal(map[string]any{"type": "user", "uuid": "n1", "timestamp": "2026-11-02T17:00:00Z",
		"origin":  map[string]any{"kind": "task-notification"},
		"message": map[string]any{"role": "user", "content": msg}})
	c.Feed(line)
	bs := c.Blocks()
	if len(bs) != 1 || bs[0].Kind != pb.AgentBlock_KIND_NOTE || bs[0].Text != `Agent "Review the diff" finished` || bs[0].Output != "I found 2 issues.\n\n- One\n- Two" {
		t.Fatalf("got %v", bs)
	}
}

func TestClaudeTaskNotificationSummaryIsUnescaped(t *testing.T) {
	n, ok := ReadTaskNotice("<task-notification>\n<task-id>b1</task-id>\n<status>completed</status>\n<summary>Background command \"just deps &gt; deps.log 2&gt;&amp;1\" completed (exit code 0)</summary>\n</task-notification>")
	if !ok || n.Summary != `Background command "just deps > deps.log 2>&1" completed (exit code 0)` {
		t.Fatalf("got %+v", n)
	}
}

func TestClaudeCompactionSummaryIsTuckedUnderTheNote(t *testing.T) {
	c := NewClaude("/tmp")
	c.Feed([]byte(`{"type":"system","subtype":"compact_boundary","uuid":"b1","content":"Conversation compacted","timestamp":"2026-10-30T01:00:00Z"}`))
	c.Feed([]byte(`{"type":"user","uuid":"s1","parentUuid":"b1","isCompactSummary":true,"timestamp":"2026-10-30T01:00:01Z","message":{"role":"user","content":"This session is being continued…"}}`))
	bs := c.Blocks()
	if len(bs) != 1 || bs[0].Kind != pb.AgentBlock_KIND_NOTE || bs[0].Output != "This session is being continued…" {
		t.Fatalf("got %v", bs)
	}
}

func TestClaudeSentFilesShowTheirImages(t *testing.T) {
	c := NewClaude("/work")
	c.Feed([]byte(`{"type":"assistant","uuid":"a1","timestamp":"2026-10-31T09:00:00Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"SendUserFile","input":{"files":["/tmp/shot.png","notes.md"],"caption":"Before and after"}}]}}`))
	bs := c.Blocks()
	if len(bs) != 1 || bs[0].Title != "Sent you 2 files" || bs[0].Text != "Before and after" {
		t.Fatalf("block %v", bs)
	}
	if len(bs[0].Images) != 1 || bs[0].Images[0].Ref != "file:/tmp/shot.png" || bs[0].Images[0].MediaType != "image/png" {
		t.Fatalf("images %v", bs[0].Images)
	}
	if !c.Referenced("/tmp/shot.png") || !c.Referenced("/work/notes.md") {
		t.Fatal("sent files should be servable")
	}
}

// A pasted screenshot reaches Claude as a JPEG (its transparency black); the
// hidden line after it names the original PNG, served instead.
func TestClaudePastedImageKeepsItsOriginal(t *testing.T) {
	c := NewClaude("/tmp")
	jpeg := `{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"/9j/"}}`
	meta := func(path string) []byte {
		return []byte(`{"type":"user","uuid":"m","isMeta":true,"sessionId":"s1","timestamp":"2026-11-04T09:00:00Z","message":{"role":"user","content":[{"type":"text","text":"[Image: source: ` + path + `]"}]}}`)
	}
	dir := "/private/tmp/claude-501/proj/s1/images/"
	// Two in one message, each named on its own line.
	c.Feed([]byte(`{"type":"user","uuid":"u1","sessionId":"s1","timestamp":"2026-11-04T09:00:00Z","imagePasteIds":[2,3],"message":{"role":"user","content":[{"type":"text","text":"Look [Image #2] [Image #3]"},` + jpeg + `,` + jpeg + `]}}`))
	c.Feed(meta(dir + "2.png"))
	c.Feed(meta(dir + "3.png"))
	// Not this session's paste folder, or not a clean path: ignored.
	c.Feed([]byte(`{"type":"user","uuid":"u2","parentUuid":"x","sessionId":"s1","timestamp":"2026-11-04T09:05:00Z","message":{"role":"user","content":[{"type":"text","text":"Again [Image #4] [Image #5]"},` + jpeg + `,` + jpeg + `]}}`))
	c.Feed(meta("/private/tmp/claude-501/proj/other/images/4.png"))
	c.Feed(meta(dir + "../images/5.png"))
	bs := c.Blocks()
	if len(bs) != 2 || len(bs[0].Images) != 2 || len(bs[1].Images) != 2 {
		t.Fatalf("blocks %v", bs)
	}
	for i, want := range []string{dir + "2.png", dir + "3.png"} {
		img, ok := c.Image(bs[0].Images[i].Ref)
		if !ok || img.Original != want || img.MediaType != "image/jpeg" || !img.Sent.Equal(time.Date(2026, 11, 4, 9, 0, 0, 0, time.UTC)) {
			t.Fatalf("image %d %+v", i, img)
		}
	}
	for i := range 2 {
		if img, _ := c.Image(bs[1].Images[i].Ref); img.Original != "" {
			t.Fatalf("foreign path kept: %q", img.Original)
		}
	}
}

// A command that changed files (a script, sed) shows their diff, as an edit
// does, each under its file's name.
func TestClaudeBashEditShowsItsDiff(t *testing.T) {
	c := NewClaude("/work")
	c.Feed([]byte(`{"type":"assistant","uuid":"a1","timestamp":"2026-10-31T09:00:00Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"python3 fix.py","description":"Fix the thing"}}]}}`))
	c.Feed([]byte(`{"type":"user","uuid":"u1","timestamp":"2026-10-31T09:00:01Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]},` +
		`"toolUseResult":{"stdout":"ok","bashEditDiff":{"files":[{"filePath":"/work/a.go","hunks":[{"oldStart":3,"oldLines":2,"newStart":3,"newLines":2,"lines":[" keep","-old","+new"]}]}],"moreFiles":0}}}`))
	bs := c.Blocks()
	if len(bs) != 1 {
		t.Fatalf("blocks %v", bs)
	}
	if want := "@@ a.go\n@@ -3 +3 @@\n keep\n-old\n+new\n"; bs[0].Diff != want || bs[0].Added != 1 || bs[0].Removed != 1 {
		t.Fatalf("diff %q +%d -%d", bs[0].Diff, bs[0].Added, bs[0].Removed)
	}
	if !c.Referenced("/work/a.go") {
		t.Fatal("the changed file should be servable")
	}
}

// Only what Claude Code (or a hook, or an IDE) injects is left out of the
// conversation, not a message of yours that starts with a tag.
func TestClaudeInjectedTextIsLeftOut(t *testing.T) {
	typed := func(s string) []*pb.AgentBlock {
		c := NewClaude("/tmp")
		line, _ := json.Marshal(map[string]any{"type": "user", "uuid": "u1", "timestamp": "2026-11-12T09:00:00Z",
			"message": map[string]any{"role": "user", "content": s}})
		c.Feed(line)
		return c.Blocks()
	}
	for _, s := range []string{
		"<system-reminder>\nThe date changed.\n</system-reminder>",
		"<system-reminder>\nOne thing.\n\nAnd another.\n</system-reminder>",
		"<local-command-caveat>Caveat: the messages below were generated by the user.</local-command-caveat>",
		"<ide_opened_file>The user opened App.tsx in the IDE.</ide_opened_file>\n<ide_selection lines=\"3-4\">x</ide_selection>",
	} {
		if bs := typed(s); len(bs) != 0 {
			t.Errorf("%q shown: %v", s, bs)
		}
	}
	for _, s := range []string{
		"<Button> renders twice, see </Button> in App.tsx",
		"<div>hello</div> doesn't render",
		"<system-reminder> is what Claude Code adds, isn't it? Why do I see </system-reminder> in the log",
		"<my-tag>never closed",
	} {
		if bs := typed(s); len(bs) != 1 || bs[0].Kind != pb.AgentBlock_KIND_USER || bs[0].Text != s {
			t.Errorf("%q: %v", s, bs)
		}
	}
}

// A file written with its last line ended (as files are) is that many
// lines, with no blank one added after them.
func TestClaudeWriteCountsLines(t *testing.T) {
	c := NewClaude("/work")
	var content strings.Builder
	for i := range 10 {
		fmt.Fprintf(&content, "line %d\n", i+1)
	}
	in, _ := json.Marshal(map[string]any{"file_path": "/work/ten.txt", "content": content.String()})
	c.Feed([]byte(`{"type":"assistant","uuid":"a1","timestamp":"2026-10-31T09:00:00Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Write","input":` + string(in) + `}]}}`))
	bs := c.Blocks()
	if len(bs) != 1 || bs[0].Added != 10 || strings.Count(bs[0].Diff, "\n") != 10 || !strings.HasSuffix(bs[0].Diff, "+line 10\n") {
		t.Fatalf("blocks %v", bs)
	}
	for s, want := range map[string]int{"": 0, "\n": 1, "one": 1, "one\ntwo": 2, "one\ntwo\n": 2, "one\n\n": 2} {
		if got := lines(s); got != want {
			t.Errorf("lines(%q) = %d, want %d", s, got, want)
		}
	}
}

// The model and context come from the latest reply's usage; Claude 5's
// Opus, Sonnet and Fable are on a 1M window, as is a session past 200k, and
// Claude Code's stand-in replies don't count.
func TestClaudeContext(t *testing.T) {
	c := NewClaude("/work")
	reply := func(id, model string, in, created, read int) {
		c.Feed([]byte(fmt.Sprintf(`{"type":"assistant","uuid":"%s","timestamp":"2026-10-31T09:00:00Z","message":{"role":"assistant","model":"%s","content":[{"type":"text","text":"hi"}],"usage":{"input_tokens":%d,"cache_creation_input_tokens":%d,"cache_read_input_tokens":%d,"output_tokens":5}}}`, id, model, in, created, read)))
	}
	reply("a1", "claude-haiku-5-5", 10, 1000, 49000)
	if m, n, w := c.Context(); m != "claude-haiku-5-5" || n != 50010 || w != 200_000 {
		t.Fatalf("%s %d %d", m, n, w)
	}
	reply("a2", "claude-opus-5-5", 10, 1000, 153000)
	if m, n, w := c.Context(); m != "claude-opus-5-5" || n != 154010 || w != 1_000_000 {
		t.Fatalf("%s %d %d", m, n, w)
	}
	reply("a3", "<synthetic>", 0, 0, 0)
	reply("a4", "claude-sonnet-4-5", 2, 500, 250000)
	if m, n, w := c.Context(); m != "claude-sonnet-4-5" || n != 250502 || w != 1_000_000 {
		t.Fatalf("%s %d %d", m, n, w)
	}
	for model, want := range map[string]bool{
		"claude-opus-5-5": true, "claude-opus-5": true, "claude-fable-5-1": true, "claude-sonnet-5-5": true,
		"claude-sonnet-4-5[1m]": true, "claude-opus-4-1": false, "claude-sonnet-4-5": false,
		"claude-haiku-5-5": false, "claude-3-7-sonnet-20250219": false, "": false,
		"Fable 5.2": true, "Opus 5": true, "Haiku 5.5": false, "Sonnet 4.5": false, "Sonnet 4.5 (1M context)": true,
	} {
		if oneMillionWindow(model) != want {
			t.Errorf("oneMillionWindow(%q) = %v", model, !want)
		}
	}
}

// Before its first reply, the model and effort come from the start screen.
func TestClaudeScreenModel(t *testing.T) {
	screen := " ▐▛███▜▌   Claude Code v2.1.323\n▝▜█████▛▘  Opus 5.5 (1M context) · Claude Max\n  ▘▘ ▝▝    ~/Developer/app\n\n◐ medium · /effort\n────\n❯ \n────\n"
	if m, e := ClaudeScreenModel(screen); m != "Opus 5.5 (1M context)" || e != "medium" {
		t.Fatalf("%q %q", m, e)
	}
	// Since 2.1.348 the effort level is on the model's line.
	screen = " ▐▛███▛█   Claude Code v2.1.348\n▝▜██████▀  Opus 5.5 with xhigh effort · Claude Team\n ▝▝   ▝▝   ~/Developer/app\n\n────\n❯ \n────\n"
	if m, e := ClaudeScreenModel(screen); m != "Opus 5.5" || e != "xhigh" {
		t.Fatalf("%q %q", m, e)
	}
	if m, e := ClaudeScreenModel("> run the tests\n\n⏺ Ran 3 tests · /effort\n❯ \n"); m != "" || e != "" {
		t.Fatalf("read %q %q off a conversation", m, e)
	}
}

// /model's reply switches the model straight away, before the next reply
// says it; that reply then has the last word.
func TestClaudeModelCommand(t *testing.T) {
	c := NewClaude("/work")
	user := func(id, text string) {
		b, _ := json.Marshal(text)
		c.Feed([]byte(fmt.Sprintf(`{"type":"user","uuid":"%s","timestamp":"2026-12-01T09:00:00Z","message":{"role":"user","content":%s}}`, id, b)))
	}
	c.Feed([]byte(`{"type":"assistant","uuid":"a1","timestamp":"2026-12-01T09:00:00Z","message":{"role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"hi"}]}}`))
	user("u1", "<local-command-stdout>Set model to `Fable 5.2` and saved as your default for new sessions\x1b[2m\x1b[22m\n\x1b[2m     Managed settings pins \x1b[22m`Opus 5.5`</local-command-stdout>")
	if m, _, w := c.Context(); m != "Fable 5.2" || w != 1_000_000 {
		t.Fatalf("after /model fable: %q %d", m, w)
	}
	user("u2", "<local-command-stdout>Set model to `Haiku 5.5 (default)` and saved as your default for new sessions</local-command-stdout>")
	if m, _, w := c.Context(); m != "Haiku 5.5" || w != 200_000 {
		t.Fatalf("after /model haiku: %q %d", m, w)
	}
	user("u3", "<local-command-stdout>Kept model as `Opus 5.5`</local-command-stdout>")
	if m, _, _ := c.Context(); m != "Haiku 5.5" {
		t.Fatalf("a kept model changed it: %q", m)
	}
}

// The effort level is the latest reply's that says one (/effort changes it
// from the next reply); stand-in replies and ones without it leave it be.
func TestClaudeEffort(t *testing.T) {
	c := NewClaude("/work")
	reply := func(id, model, extra string) {
		c.Feed([]byte(fmt.Sprintf(`{"type":"assistant","uuid":"%s","timestamp":"2026-10-31T09:00:00Z"%s,"message":{"role":"assistant","model":"%s","content":[{"type":"text","text":"hi"}]}}`, id, extra, model)))
	}
	reply("a1", "claude-opus-5-5", "")
	if e := c.Effort(); e != "" {
		t.Fatalf("effort %q before any reply said", e)
	}
	reply("a2", "claude-opus-5-5", `,"effort":"medium","perTurnEffort":"medium"`)
	reply("a3", "<synthetic>", `,"effort":"low"`)
	if e := c.Effort(); e != "medium" {
		t.Fatalf("effort %q, want medium", e)
	}
	reply("a4", "claude-opus-5-5", `,"effort":"xhigh"`)
	reply("a5", "claude-opus-5-5", "")
	if e := c.Effort(); e != "xhigh" {
		t.Fatalf("effort %q, want xhigh", e)
	}
}

// TestClaudeBackgroundShells: a Bash call run in the background is listed
// with where its output goes, until its task notification says it ended.
func TestClaudeBackgroundShells(t *testing.T) {
	c := NewClaude("/work")
	c.Feed([]byte(`{"type":"assistant","uuid":"a1","timestamp":"2026-11-03T10:00:00Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"npm run dev","description":"Start the dev server","run_in_background":true}}]}}`))
	c.Feed([]byte(`{"type":"user","uuid":"u1","timestamp":"2026-11-03T10:00:01Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"Command running in background with ID: b12ab. Output is being written to: /tmp/claude-501/p/s/tasks/b12ab.output. You will be notified."}]},"toolUseResult":{"stdout":"","backgroundTaskId":"b12ab"}}`))
	sh := c.Shells()
	if len(sh) != 1 || sh[0].Id != "b12ab" || sh[0].Command != "npm run dev" || sh[0].Description != "Start the dev server" ||
		sh[0].Output != "/tmp/claude-501/p/s/tasks/b12ab.output" || sh[0].Finished || sh[0].StartedUnixMs == 0 {
		t.Fatalf("shells %+v", sh)
	}
	c.Feed([]byte(`{"type":"user","uuid":"u2","timestamp":"2026-11-03T10:05:00Z","message":{"role":"user","content":"<task-notification>\n<task-id>b12ab</task-id>\n<status>failed</status>\n<summary>Background command \"Start the dev server\" failed with exit code 1</summary>\n</task-notification>"}}`))
	sh = c.Shells()
	if !sh[0].Finished || !sh[0].Failed || !strings.Contains(sh[0].Summary, "exit code 1") {
		t.Fatalf("ended %+v", sh[0])
	}
	// A foreground command isn't one.
	c.Feed([]byte(`{"type":"assistant","uuid":"a2","timestamp":"2026-11-03T10:06:00Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"ls"}}]}}`))
	c.Feed([]byte(`{"type":"user","uuid":"u3","timestamp":"2026-11-03T10:06:01Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t2","content":"a\nb"}]},"toolUseResult":{"stdout":"a\nb"}}`))
	if len(c.Shells()) != 1 {
		t.Fatalf("foreground listed: %+v", c.Shells())
	}
}

// A question with previews (the preview boxed beside the list, notes under
// it): options read without the box, labels joined across their wrapped
// lines, the answered ✔ dropped.
func TestPreviewQuestion(t *testing.T) {
	for _, f := range []string{"preview.txt", "preview-tabs.txt", "preview-answered.txt"} {
		b, err := os.ReadFile("testdata/" + f)
		if err != nil {
			t.Fatal(err)
		}
		sc := ReadScreen(string(b))
		if !sc.Previews || sc.NotesEditing || !slices.Equal(sc.Options, []string{"Cmd-P quick open (Recommended)", "Cmd-O quick open", "Chat about this"}) ||
			sc.Selected != 1 || sc.Title != "Which shortcut set?" || sc.Descriptions[0] != "" || sc.Descriptions[1] != "" {
			t.Errorf("%s: %+v", f, sc)
		}
		if f == "preview-tabs.txt" && sc.Tabs == "" {
			t.Errorf("%s: no tabs", f)
		}
	}
	// A terminal narrower than its footer wraps it, "n to add notes" on the
	// line above the last.
	for _, f := range []string{"preview-narrow70.txt", "preview-narrow60.txt"} {
		b, err := os.ReadFile("testdata/" + f)
		if err != nil {
			t.Fatal(err)
		}
		sc := ReadScreen(string(b))
		if !sc.Previews || sc.NotesEditing || sc.Selected != 1 || !slices.Equal(sc.Options, []string{"Real geography, board styling (Recommended)",
			"Schematic, like a control board", "Both: geographic, with a schematic toggle", "Chat about this"}) || sc.Tabs == "" {
			t.Errorf("%s: %q %+v", f, sc.Options, sc)
		}
	}
	b, _ := os.ReadFile("testdata/preview.txt")
	sc := ReadScreen(string(b))
	pending := &pb.AgentBlock{Id: "toolu_1", Kind: pb.AgentBlock_KIND_QUESTION, Questions: []*pb.AgentQuestion{{
		Question: "Which shortcut set?",
		Options: []*pb.AgentOption{
			{Label: "Cmd-P quick open (Recommended)", Description: "Cmd-P opens files", Preview: "┌──┐\n│⌘P│\n└──┘"},
			{Label: "Cmd-O quick open", Description: "Cmd-O opens files", Preview: "⌘O"},
		},
	}}}
	cur := Prompt(sc, pending)
	if !cur.Notes || len(cur.Previews) != 3 || cur.Previews[2] != "" || cur.Previews[1] != "⌘O" || cur.Descriptions[0] != "Cmd-P opens files" || cur.Other != 0 {
		t.Fatalf("prompt %+v", cur)
	}
	// A number only selects here: then Enter, once it shows selected.
	steps, err := AnswerSteps(cur, &pb.AgentAnswer{OptionsSeen: cur.Options, Option: 2}, sc.Arrows, true)
	if err != nil || len(steps) != 2 || string(steps[0].Keys) != "2" || !steps[0].Ready(sc) ||
		string(steps[1].Keys) != "\x1b[13u" || steps[1].Ready(sc) {
		t.Fatalf("steps %v, %v", steps, err)
	}
	moved := sc
	moved.Selected = 2
	if !steps[1].Ready(moved) {
		t.Error("Enter not ready once 2 is selected")
	}
	// With notes: n, the text once the notes field is open, Esc to close
	// it (Enter there leaves the option unpicked), then Enter once closed.
	steps, err = AnswerSteps(cur, &pb.AgentAnswer{OptionsSeen: cur.Options, Option: 2, Notes: "prefer\nvim keys"}, sc.Arrows, true)
	if err != nil || len(steps) != 5 || string(steps[1].Keys) != "n" || !steps[1].Ready(moved) || string(steps[2].Keys) != "prefer vim keys" ||
		string(steps[3].Keys) != "\x1b" || string(steps[4].Keys) != "\x1b[13u" || !steps[4].Ready(moved) {
		t.Fatalf("notes steps %v, %v", steps, err)
	}
	if steps[2].Ready(moved) {
		t.Error("typed before the notes field opened")
	}
	open := ReadScreen(strings.Replace(strings.Replace(string(b), "Notes: press n to add notes", "Notes: Add notes on this design…", 1), "❯ 1.", "  1.", 1))
	// Open with text typed (the footer offers ctrl+g), then closed with the
	// notes still shown.
	typed := strings.Replace(strings.Replace(strings.Replace(string(b), "Notes: press n to add notes", "Notes: prefer", 1), "❯ 1.", "  1.", 1), "  2. Cmd-O", "❯ 2. Cmd-O", 1)
	open2 := ReadScreen(strings.Replace(typed, "n to add notes · Esc", "n to add notes · ctrl+g to edit in VS Code · Esc", 1))
	closed := ReadScreen(typed)
	if !open.NotesEditing || !open2.NotesEditing || closed.NotesEditing || !steps[2].Ready(open2) || steps[3].Ready != nil || steps[4].Ready(open2) || !steps[4].Ready(closed) {
		t.Errorf("notes field open: %+v / %+v / %+v", open, open2, closed)
	}
	// Notes for a prompt that doesn't take them are refused.
	q, _ := os.ReadFile("testdata/questions.txt")
	plain := Prompt(ReadScreen(string(q)), nil)
	if _, err := AnswerSteps(plain, &pb.AgentAnswer{OptionsSeen: plain.Options, Option: 1, Notes: "x"}, false, true); err == nil {
		t.Error("notes typed into a prompt without them")
	}
}

// A question with previews puts "Chat about this" under its list, without
// a number: it's an option, answered at once, reached with ↓ from the last
// numbered one (and ↑ back from it, as a number does nothing there).
func TestPreviewChatAboutThis(t *testing.T) {
	b, _ := os.ReadFile("testdata/preview.txt")
	sc := ReadScreen(string(b))
	if !slices.Equal(sc.Options, []string{"Cmd-P quick open (Recommended)", "Cmd-O quick open", "Chat about this"}) || sc.Numbered != 2 || sc.Selected != 1 {
		t.Fatalf("options %q, numbered %d, selected %d", sc.Options, sc.Numbered, sc.Selected)
	}
	cur := Prompt(sc, nil)
	if cur.Previewed != 2 || !cur.Notes {
		t.Fatalf("prompt %+v", cur)
	}
	steps, err := AnswerSteps(cur, &pb.AgentAnswer{OptionsSeen: cur.Options, Option: 3}, false, true)
	if err != nil || len(steps) != 3 || string(steps[0].Keys) != "2" || string(steps[1].Keys) != "\x1b[B" || string(steps[2].Keys) != "\x1b[13u" {
		t.Fatalf("steps %v, %v", steps, err)
	}
	if _, err := AnswerSteps(cur, &pb.AgentAnswer{OptionsSeen: cur.Options, Option: 3, Notes: "x"}, false, true); err == nil {
		t.Error("notes typed with Chat about this")
	}

	// Selected (the list's ❯ stays on its last option).
	b, _ = os.ReadFile("testdata/preview-chat-selected.txt")
	on := ReadScreen(string(b))
	if !slices.Equal(on.Options, []string{"Cmd-P quick open", "Cmd-O quick open", "Chat about this"}) || on.Selected != 3 {
		t.Fatalf("selected: options %q, selected %d", on.Options, on.Selected)
	}
	cur = Prompt(on, nil)
	steps, err = AnswerSteps(cur, &pb.AgentAnswer{OptionsSeen: cur.Options, Option: 3}, false, true)
	if err != nil || len(steps) != 1 || string(steps[0].Keys) != "\x1b[13u" || !steps[0].Ready(on) {
		t.Fatalf("already selected: %v, %v", steps, err)
	}
	steps, err = AnswerSteps(cur, &pb.AgentAnswer{OptionsSeen: cur.Options, Option: 1}, false, true)
	if err != nil || len(steps) != 3 || string(steps[0].Keys) != "\x1b[A" || !steps[0].Ready(on) || string(steps[1].Keys) != "1" || steps[1].Ready(on) {
		t.Fatalf("back up: %v, %v", steps, err)
	}

	// The narrow screen's footer wraps under it.
	b, _ = os.ReadFile("testdata/preview-narrow60.txt")
	if n := ReadScreen(string(b)); n.Numbered != 3 || n.Options[3] != "Chat about this" {
		t.Errorf("narrow: %q", n.Options)
	}
}

// A "!" command typed at Claude Code's prompt: the command and its output
// are user lines, shown as the Bash tool it ran, not as messages.
func TestClaudeBangCommandIsATool(t *testing.T) {
	c := NewClaude("/tmp")
	feed := func(uuid, parent, content string) {
		line, _ := json.Marshal(map[string]any{"type": "user", "uuid": uuid, "parentUuid": parent, "timestamp": "2026-11-09T12:00:00Z",
			"message": map[string]any{"role": "user", "content": content}})
		c.Feed(line)
	}
	feed("i1", "p0", "<bash-input>git status</bash-input>")
	if bs := c.Blocks(); len(bs) != 1 || bs[0].Kind != pb.AgentBlock_KIND_TOOL || bs[0].Title != "Ran `git status`" || !bs[0].Pending {
		t.Fatalf("input: %v", bs)
	}
	feed("o1", "i1", "<bash-stdout>On branch main\n\nnothing to commit</bash-stdout><bash-stderr></bash-stderr>")
	bs := c.Blocks()
	if len(bs) != 1 || bs[0].Pending || bs[0].Error || bs[0].Output != "On branch main\n\nnothing to commit" {
		t.Fatalf("output: %v", bs)
	}

	feed("i2", "o1", "<bash-input>sleep</bash-input>")
	feed("o2", "i2", "<bash-stdout></bash-stdout><bash-stderr>usage: sleep number[unit] [...]\n</bash-stderr>")
	feed("i3", "o2", "<bash-input>true</bash-input>")
	feed("o3", "i3", "<bash-stdout>(Bash completed with no output)</bash-stdout><bash-stderr></bash-stderr>")
	bs = c.Blocks()
	// No exit status recorded, and stderr alone isn't failure.
	if len(bs) != 3 || bs[1].Error || bs[1].Output != "usage: sleep number[unit] [...]" || bs[2].Output != "" || bs[2].Pending {
		t.Fatalf("blocks: %v", bs)
	}
	for _, b := range bs {
		if b.Kind == pb.AgentBlock_KIND_USER || b.Kind == pb.AgentBlock_KIND_TEXT {
			t.Fatalf("a message: %v", b)
		}
	}

	// Output holding the very tags (a diff of this parser): still output.
	diff := "+\t<bash-input>x</bash-input>\n+\t<command-name>/x</command-name><local-command-stdout>y</local-command-stdout>\n+</bash-stdout><bash-stderr>"
	feed("i4", "o3", "<bash-input>git diff</bash-input>")
	feed("o4", "i4", "<bash-stdout>"+diff+"</bash-stdout><bash-stderr>warn</bash-stderr>")
	bs = c.Blocks()
	if len(bs) != 4 || bs[3].Title != "Ran `git diff`" || bs[3].Pending || bs[3].Output != diff+"\nwarn" {
		t.Fatalf("tags in output: %v", bs)
	}

	// The command and its output in one line.
	feed("i5", "o4", "<bash-input>pwd</bash-input>\n\n<bash-stdout>/tmp</bash-stdout><bash-stderr></bash-stderr>")
	// Interrupted, no output: settled once something else is typed.
	feed("i6", "i5", "<bash-input>sleep 100</bash-input>")
	feed("u7", "i6", "Never mind")
	bs = c.Blocks()
	if len(bs) != 7 || bs[4].Output != "/tmp" || bs[4].Pending || bs[5].Title != "Ran `sleep 100`" || bs[5].Pending || bs[6].Text != "Never mind" {
		t.Fatalf("one line, interrupted: %v", bs)
	}
}

// A turn's end, with how long it worked: Claude Code's "Worked for 30m 31s".
func TestClaudeTurnDurationEndsTheTurn(t *testing.T) {
	c := NewClaude("/tmp")
	c.Feed([]byte(`{"type":"user","uuid":"u1","timestamp":"2026-11-13T09:16:00Z","message":{"role":"user","content":"Fix it"}}`))
	c.Feed([]byte(`{"type":"system","subtype":"turn_duration","uuid":"d1","durationMs":1831000,"messageCount":32,"timestamp":"2026-11-13T09:47:00Z"}`))
	c.Feed([]byte(`{"type":"system","subtype":"turn_duration","uuid":"d2","timestamp":"2026-11-13T09:48:00Z"}`)) // no duration: nothing
	bs := c.Blocks()
	if len(bs) != 2 {
		t.Fatalf("got %d blocks: %v", len(bs), bs)
	}
	d := bs[1]
	if d.Kind != pb.AgentBlock_KIND_DONE || d.DurationMs != 1831000 || d.TurnId != "u1" ||
		d.TimeUnixMs != time.Date(2026, 11, 13, 9, 47, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("got %v", d)
	}
}

// The question tool's Submit step: its questions and answers, read apart
// (each wraps under itself), and what it asks besides as the title.
func TestReadReview(t *testing.T) {
	for _, tc := range []struct {
		file  string
		title string
		tabs  string
		want  [][2]string
	}{
		{"submit.txt", "Ready to submit your answers?", "←  ☒ Number  ☒ Seasons  ✔ Submit  →", [][2]string{{"Pick a number.", "2"}, {"Pick seasons.", "Spring, Autumn"}}},
		{"submit-wrapped.txt", "⚠ Some questions are unanswered", "←  ☒ Tick  ☒ Scroll  ☒ Apps  ☐ Skip me  ✔ Submit  →", [][2]string{
			{"Test 1 (short): Which colour should the review card's tick be?", "Green"},
			{"Test 2 (long, to check wrapping): When an agent asks several questions in a row and you're on the phone with the keyboard down and the pane scrolled halfway up the conversation, should the card jump back to the bottom of the conversation so you can see the agent's last message above the questions, or leave the scroll position where you put it?",
				"Leave the scroll alone, and add a small 'Jump to latest' button above the card that appears only when you're scrolled up (Recommended)"},
			{"Test 3 (multi-select): Which apps should get the review card?", "Mac, Android"},
		}},
	} {
		b, err := os.ReadFile("testdata/" + tc.file)
		if err != nil {
			t.Fatal(err)
		}
		sc := ReadScreen(string(b))
		var got [][2]string
		for _, r := range sc.Review {
			got = append(got, [2]string{r.Question, r.Answer})
		}
		// The tab bar too, above the review: the card goes back to a question with it.
		if sc.Title != tc.title || sc.Tabs != tc.tabs || !slices.Equal(got, tc.want) {
			t.Errorf("%s: title %q, tabs %q, review %q", tc.file, sc.Title, sc.Tabs, got)
		}
	}
	if sc := ReadScreen("Review your answers\n\n● Q?\n  → A\n\nSubmit?\n\n❯ 1. Submit answers\n  2. Cancel\n"); sc.Title != "Submit?" || len(sc.Review) != 1 {
		t.Errorf("unindented: %+v", sc)
	}
}

// Newer Claude Code's question tool: a lower-case footer, and a tab bar
// that says "Ask" and ticks what's answered, given in the older one's words.
func TestQuestionAskTabs(t *testing.T) {
	b, err := os.ReadFile("testdata/questions-ask.txt")
	if err != nil {
		t.Fatal(err)
	}
	sc := ReadScreen(string(b))
	if !slices.Equal(sc.Options, []string{"Apples (Recommended)", "Pears", "Type something else"}) || sc.Selected != 1 ||
		sc.Descriptions[0] != "Crisp, and they keep." || sc.Title != "Which fruits do you like? This decides what goes in the bowl." ||
		sc.Tabs != "←  ☒ Colour  ☐ Fruits  ✔ Submit  →" {
		t.Errorf("%+v", sc)
	}
	// Back on an answered question, its answer says ✔.
	if sc := ReadScreen(strings.Replace(string(b), "2. Pears", "2. Pears ✔", 1)); sc.Options[1] != "Pears" {
		t.Errorf("answered: %q", sc.Options)
	}
	// Its Submit step lists each answer under its question's header, which
	// the pending call turns back into the question.
	b, err = os.ReadFile("testdata/submit-ask.txt")
	if err != nil {
		t.Fatal(err)
	}
	sc = ReadScreen(string(b))
	var got [][2]string
	for _, r := range sc.Review {
		got = append(got, [2]string{r.Question, r.Answer})
	}
	want := [][2]string{{"Colour", "Red (Recommended)"}, {"Fruits", "Apples, Pears, and whatever else is in season at the market that week"}}
	if !slices.Equal(got, want) || sc.Title != "Review your answers" || sc.Tabs != "←  ☒ Colour  ☒ Fruits  ✔ Submit  →" ||
		!slices.Equal(sc.Options, []string{"Submit answers", "Cancel"}) {
		t.Errorf("submit: %q %+v", got, sc)
	}
	p := Prompt(sc, &pb.AgentBlock{Kind: pb.AgentBlock_KIND_QUESTION, Questions: []*pb.AgentQuestion{
		{Header: "Colour", Question: "Which colour?"}, {Header: "Fruits", Question: "Which fruits?"}}})
	if p.Review[0].Question != "Which colour?" || p.Review[1].Question != "Which fruits?" {
		t.Errorf("questions: %v", p.Review)
	}
	// A "Key: value" list in the conversation, with no tab bar over it, isn't one.
	if sc := ReadScreen("⏺ Plan:\n\nColour:  Red\n\n❯ 1. Yes\n  2. No\n\nEsc to cancel\n"); len(sc.Review) != 0 {
		t.Errorf("no tab bar: %v", sc.Review)
	}
}

// Screens from a real Claude Code session: every prompt it shows is read.
// scripts/claude-screens (just claude-screens) captures them from the Claude
// Code installed now and runs this on them, in CLAUDE_SCREENS; without it,
// the fixtures it last captured.
func TestClaudeCodeScreens(t *testing.T) {
	dir := cmp.Or(os.Getenv("CLAUDE_SCREENS"), "testdata")
	text := func(f string) string {
		b, err := os.ReadFile(filepath.Join(dir, "cc-"+f+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	read := func(f string) Screen { return ReadScreen(text(f)) }
	seasons := []string{"Spring", "Summer", "Autumn", "Type something else"}
	// Multi-select: its footer offers space to toggle, and "Next" under
	// its options isn't the last one's description.
	if sc := read("multi-ticked"); !sc.Multi || !slices.Equal(sc.Options, seasons) || sc.Selected != 2 ||
		!slices.Equal(sc.Checked, []bool{false, true, false, false}) || sc.Descriptions[3] != "" ||
		sc.Tabs != "←  ☒ Seasons  ☐ Layout  ☐ Colour  ✔ Submit  →" {
		t.Errorf("multi-select: %+v", sc)
	}
	// One multi-select question: the selected Submit row under its options
	// is the form's, not the last option's description.
	if sc := read("multi-one-submit"); !sc.Multi || !sc.OnSubmit || sc.Selected != 0 || sc.Tabs != "" ||
		!slices.Equal(sc.Checked, []bool{false, true, false, false}) || sc.Descriptions[3] != "" {
		t.Errorf("one multi-select, on Submit: %+v", sc)
	}
	if sc := read("colour"); !slices.Equal(sc.Options, []string{"Red", "Green", "Type something else"}) ||
		sc.Descriptions[0] != "Bold and warm" || sc.Title != "Pick a colour" {
		t.Errorf("question: %+v", sc)
	}
	// The Submit step: a skipped question is unanswered.
	sc := read("submit-unanswered")
	var got [][2]string
	for _, r := range sc.Review {
		got = append(got, [2]string{r.Question, r.Answer})
	}
	if !slices.Equal(got, [][2]string{{"Seasons", "Summer"}, {"Layout", "Sidebar"}, {"Colour", ""}}) {
		t.Errorf("submit: %q", got)
	}
	if sc := read("permission"); sc.Title != "Do you want to proceed?" || len(sc.Options) != 4 || sc.Options[3] != "No" {
		t.Errorf("permission: %+v", sc)
	}
	if sc := read("plan"); sc.Title != "Would you like to proceed?" || len(sc.Options) != 3 {
		t.Errorf("plan: %+v", sc)
	}
	if sc := read("trust"); !sc.Arrows || !slices.Equal(sc.Options, []string{"No, exit", "Yes, I trust this folder"}) {
		t.Errorf("trust: %+v", sc)
	}
	for _, name := range []string{"setup-theme", "setup-login", "setup-code"} {
		if !ClaudeSetup(text(name), false) {
			t.Errorf("%s: not read as its setup", name)
		}
	}
	// Were the screen not read, the question its hook gave would still be
	// found on it.
	qs := hookQuestions()
	if p := HookPrompt(qs, text("colour")); p == nil || p.Title != "Pick a colour" {
		t.Errorf("hook, colour: %+v", p)
	}
	if p := HookPrompt(qs, text("multi")); p == nil || p.Title != "Which seasons do you like?" {
		t.Errorf("hook, multi-select: %+v", p)
	}
	if p := HookPrompt(qs, text("submit-unanswered")); p == nil || p.Options[0] != "Submit answers" {
		t.Errorf("hook, submit: %+v", p)
	}
}
