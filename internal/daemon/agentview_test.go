package daemon

import (
	"image"
	"image/color"
	"image/png"

	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/homegrownsw/hammock/internal/agents"
	"github.com/homegrownsw/hammock/internal/agentview"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
	"github.com/homegrownsw/hammock/internal/vt"
)

func TestWindowStartCaps(t *testing.T) {
	turn := func(tools int, out string) []*pb.AgentBlock {
		bs := []*pb.AgentBlock{{Kind: pb.AgentBlock_KIND_USER}}
		for range tools {
			bs = append(bs, &pb.AgentBlock{Kind: pb.AgentBlock_KIND_TOOL, Output: out})
		}
		return bs
	}
	// Short turns: 40 of them.
	var blocks []*pb.AgentBlock
	for range 60 {
		blocks = append(blocks, turn(1, "ok")...)
	}
	if got := len(blocks) - windowStart(blocks, len(blocks)); got != 80 {
		t.Fatalf("short turns: page of %d blocks, want 80", got)
	}
	// One huge turn: capped by blocks.
	blocks = turn(1000, "ok")
	if got := len(blocks) - windowStart(blocks, len(blocks)); got != agentBlocks {
		t.Fatalf("long turn: page of %d blocks, want %d", got, agentBlocks)
	}
	// Big outputs: capped by bytes.
	blocks = turn(100, strings.Repeat("x", 16<<10))
	if got := len(blocks) - windowStart(blocks, len(blocks)); got > 17 {
		t.Fatalf("big outputs: page of %d blocks", got)
	}
}

func TestEscInterruptMarksClaudeIdle(t *testing.T) {
	// Claude's question, waiting on you.
	const question = `Do you prefer tea or coffee?\n\n❯ 1. Tea\n     A cup of tea\n  2. Coffee\n     A cup of coffee\n\nEnter to select · ↑/↓ to navigate · Esc to cancel\n`
	for name, tc := range map[string]struct {
		script string
		asks   bool // it's waiting on its question when Esc goes in
		stops  bool
	}{
		// Like Claude: a keystroke (Esc) stops it, and it says so, in
		// fullscreen mode far above its prompt, with blank lines between.
		"interrupted": {script: `stty -icanon -echo min 1; printf "❯ go\n\n✻ Tomfoolering… (2s)\n─────\n❯ \n─────\n"; dd bs=1 count=1 >/dev/null 2>&1; printf "\033[2J\033[H❯ go\n  ⎿  Interrupted · What should Claude do instead?\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n─────\n❯ \n─────\n"; exec cat`, stops: true},
		// Stopped before it replied, it prints nothing: its spinner goes,
		// and the message is back in its prompt.
		"early": {script: `stty -icanon -echo min 1; printf "❯ go\n\n✻ Tomfoolering… (2s)\n─────\n❯ \n─────\n"; dd bs=1 count=1 >/dev/null 2>&1; printf "\033[2J\033[H─────\n❯ go\n─────\n"; exec cat`, stops: true},
		// Esc only closed something (a completion menu): its spinner stays,
		// and the last turn's "Interrupted" above doesn't count.
		"not stopped": {script: `stty -icanon -echo min 1; printf "  ⎿  Interrupted · What should Claude do instead?\n\n❯ go\n\n✻ Tomfoolering… (2s)\n─────\n❯ /\n─────\n"; dd bs=1 count=1 >/dev/null 2>&1; printf "\033[2J\033[H  ⎿  Interrupted · What should Claude do instead?\n\n❯ go\n\n✻ Tomfoolering… (3s)\n─────\n❯ \n─────\n"; exec cat`},
		// Esc declines its question, which ends the turn: the menu goes,
		// and it says only that you declined.
		"question declined": {script: `stty -icanon -echo min 1; printf "` + question + `"; dd bs=1 count=1 >/dev/null 2>&1; printf "\033[2J\033[H⏺ User declined to answer questions\n  ⎿  · Do you prefer tea or coffee? (Tea / Coffee)\n\n─────\n❯ \n─────\n"; exec cat`, asks: true, stops: true},
		// Esc only closed something (its notes field): the question stays.
		"question kept": {script: `stty -icanon -echo min 1; printf "` + question + `"; dd bs=1 count=1 >/dev/null 2>&1; printf "\033[2J\033[H` + question + `"; exec cat`, asks: true},
	} {
		t.Run(name, func(t *testing.T) { testEscInterrupt(t, tc.script, tc.asks, tc.stops) })
	}
}

func testEscInterrupt(t *testing.T, script string, asks, stops bool) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Subscribe{Subscribe: &pb.Subscribe{}}})
	g := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "g"}}}))
	tab := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g,
		Pane: &pb.PaneSpec{Command: []string{"/bin/sh", "-c", script}}}}}))
	d.mu.Lock()
	paneID := d.tabs[tab].FocusedPaneId
	d.mu.Unlock()
	sendHook(t, dir, HookEvent{PaneID: paneID, Harness: "claude", Payload: json.RawMessage(`{"hook_event_name":"UserPromptSubmit","session_id":"s","prompt":"go"}`)})
	waitEvent(t, c, func(ev *pb.ServerMessage) bool {
		for _, p := range ev.GetState().GetPanes() {
			if p.Id == paneID && p.GetAgent().GetState() == pb.AgentState_AGENT_STATE_WORKING {
				return true
			}
		}
		return false
	})
	if asks {
		sendHook(t, dir, HookEvent{PaneID: paneID, Harness: "claude", Payload: json.RawMessage(`{"hook_event_name":"PreToolUse","session_id":"s","tool_name":"AskUserQuestion","tool_input":{}}`)})
		waitEvent(t, c, func(ev *pb.ServerMessage) bool {
			for _, p := range ev.GetState().GetPanes() {
				if p.Id == paneID && p.GetAgent().GetState() == pb.AgentState_AGENT_STATE_NEEDS_INPUT {
					return true
				}
			}
			return false
		})
	}
	d.mu.Lock()
	p := d.panes[paneID]
	d.mu.Unlock()
	// Its spinner, or question, is drawn before Esc goes in.
	shown := "✻"
	if asks {
		shown = "Esc to cancel"
	}
	for deadline := time.Now().Add(5 * time.Second); strings.Contains(script, shown) && !strings.Contains(p.text(false), shown); {
		if time.Now().After(deadline) {
			t.Fatalf("no %q on screen", shown)
		}
		time.Sleep(20 * time.Millisecond)
	}
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Input{Input: &pb.Input{PaneId: paneID, Data: []byte("\x1b")}}})
	if !stops {
		time.Sleep(time.Second) // several of the watcher's reads
		want := pb.AgentState_AGENT_STATE_WORKING
		if asks {
			want = pb.AgentState_AGENT_STATE_NEEDS_INPUT
		}
		if a := p.snapshotInfo().Agent; a.GetState() != want {
			t.Fatalf("state %v (%q), want %v", a.GetState(), a.GetSummary(), want)
		}
		return
	}
	waitEvent(t, c, func(ev *pb.ServerMessage) bool {
		for _, p := range ev.GetState().GetPanes() {
			if a := p.GetAgent(); p.Id == paneID && a.GetState() == pb.AgentState_AGENT_STATE_IDLE && a.GetSeen() && a.GetSummary() == "Interrupted" {
				return true
			}
		}
		return false
	})
}

func TestClaudeStopSummaryIsItsReply(t *testing.T) {
	// The start of it, on one line, without its markdown (replyPreview).
	_, summary, _ := classify(agents.Hook{Event: "Stop", LastMessage: "**Fixed** the map judder.\n\n- More detail."})
	if summary != "Fixed the map judder. More detail." {
		t.Fatalf("summary %q", summary)
	}
}

// TestSubagents: the main view lists the session's subagents, and watching
// one shows its own transcript.
func TestSubagents(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	g := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "g"}}}))
	tab := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g, Pane: &pb.PaneSpec{Command: []string{"/bin/cat"}}}}}))
	d.mu.Lock()
	paneID := d.tabs[tab].FocusedPaneId
	d.mu.Unlock()

	// A session file, and one subagent beside it.
	sess := allowTranscripts(t)
	main := filepath.Join(sess, "s.jsonl")
	write := func(path, s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(main, `{"type":"user","uuid":"u1","timestamp":"2026-10-31T10:00:00Z","message":{"role":"user","content":"review it"}}`+"\n")
	subs := filepath.Join(sess, "s", "subagents")
	if err := os.MkdirAll(subs, 0o700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(subs, "agent-abc123.meta.json"), `{"agentType":"general-purpose","description":"Review the diff","finished":false}`)
	write(filepath.Join(subs, "agent-abc123.jsonl"),
		`{"type":"user","isSidechain":true,"uuid":"s1","timestamp":"2026-10-31T10:00:01Z","message":{"role":"user","content":"Look at the diff"}}`+"\n"+
			`{"type":"assistant","isSidechain":true,"uuid":"s2","timestamp":"2026-10-31T10:00:02Z","message":{"role":"assistant","content":[{"type":"text","text":"It looks fine."}]}}`+"\n"+
			// A screenshot it read: the picture is in its view, not the main one.
			`{"type":"assistant","isSidechain":true,"uuid":"s3","timestamp":"2026-10-31T10:00:03Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"r1","name":"Read","input":{"file_path":"/tmp/shot.png"}}]}}`+"\n"+
			`{"type":"user","isSidechain":true,"uuid":"s4","timestamp":"2026-10-31T10:00:04Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"r1","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]}]}}`+"\n")
	sendHook(t, dir, HookEvent{PaneID: paneID, Harness: "claude", Payload: json.RawMessage(`{"hook_event_name":"UserPromptSubmit","session_id":"s","prompt":"go","transcript_path":"` + main + `"}`)})

	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_WatchAgent{WatchAgent: &pb.WatchAgent{PaneId: paneID, Watch: true}}})
	waitEvent(t, c, func(ev *pb.ServerMessage) bool {
		v := ev.GetAgentView()
		return v != nil && v.SubagentId == "" && len(v.Subagents) == 1 && v.Subagents[0].Id == "abc123" &&
			v.Subagents[0].Description == "Review the diff" && !v.Subagents[0].Finished
	})
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_WatchAgent{WatchAgent: &pb.WatchAgent{PaneId: paneID, Watch: true, SubagentId: "abc123"}}})
	var shot string
	waitEvent(t, c, func(ev *pb.ServerMessage) bool {
		v := ev.GetAgentView()
		if v == nil || v.SubagentId != "abc123" || !v.Working {
			return false
		}
		said := false
		for _, b := range v.Blocks {
			said = said || b.Kind == pb.AgentBlock_KIND_TEXT && b.Text == "It looks fine."
			if len(b.Images) > 0 {
				shot = b.Images[0].Ref
			}
		}
		return said && shot != ""
	})
	// Its screenshot is read from its own view; the main one hasn't it.
	read := func(sub string) (*pb.ServerMessage, error) {
		return c.Call(context.Background(), &pb.ClientMessage{Msg: &pb.ClientMessage_ReadAgentFile{ReadAgentFile: &pb.ReadAgentFile{PaneId: paneID, SubagentId: sub, Ref: shot}}})
	}
	if r, err := read("abc123"); err != nil || r.GetError() != nil || string(r.GetAgentFile().GetData()) != "\x89PNG\r\n\x1a\n" {
		t.Fatalf("subagent's picture: %v %v", r, err)
	}
	if r, err := read(""); err == nil && r.GetError() == nil {
		t.Fatal("the main view served a subagent's picture")
	}
	// A path out of the folder isn't a subagent.
	if r, err := c.Call(context.Background(), &pb.ClientMessage{Msg: &pb.ClientMessage_WatchAgent{WatchAgent: &pb.WatchAgent{PaneId: paneID, Watch: true, SubagentId: "../x"}}}); err == nil && r.GetError() == nil {
		t.Fatal("../x accepted as a subagent id")
	}
}

// readNew reads a line at a time: a line longer than its buffer, and one
// not yet finished when it reads (held, and finished next time), are read
// whole, and a picture is read back from where its line is.
func TestReadNewLineByLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	long := strings.Repeat("word ", 120_000) // 600 KB: longer than the reader's buffer
	first := `{"type":"user","uuid":"u1","timestamp":"2026-10-31T10:00:00Z","message":{"role":"user","content":"` + long + `"}}` + "\n"
	pic := `{"type":"user","uuid":"u2","timestamp":"2026-10-31T10:00:01Z","message":{"role":"user","content":[{"type":"text","text":"this"},` +
		`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]}}` + "\n"
	cut := len(pic) / 2
	if err := os.WriteFile(path, []byte(first+pic[:cut]), 0o600); err != nil {
		t.Fatal(err)
	}
	w := &agentWatch{path: path, harness: "claude", parser: agentview.NewClaude("/tmp")}
	if bs := w.readNew(); len(bs) != 1 || bs[0].Text != strings.TrimSpace(long) {
		t.Fatalf("first read: %d blocks", len(bs))
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(pic[cut:])
	f.Close()
	bs := w.readNew()
	if len(bs) != 1 || bs[0].Text != "this" || len(bs[0].Images) != 1 || w.off != int64(len(first+pic)) || w.partial != nil {
		t.Fatalf("second read: %v (off %d, partial %q)", bs, w.off, w.partial)
	}
	if img, ok := w.parser.Image(bs[0].Images[0].Ref); !ok || string(img.Data) != "\x89PNG\r\n\x1a\n" {
		t.Fatalf("picture: %q %v", img.Data, ok)
	}
}

// Needs You's Allow types only while the pane shows a prompt: with the
// prompt gone, nothing is typed and the reply says so.
func TestDecisionNeedsAPromptOnScreen(t *testing.T) {
	if !vt.Emulated {
		t.Skip("needs libghostty-vt (-tags ghostty): the fallback mirror doesn't see the screen cleared")
	}
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Subscribe{Subscribe: &pb.Subscribe{}}})
	g := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "g"}}}))
	prompt, _ := os.ReadFile(filepath.Join("..", "agentview", "testdata", "permission.txt"))
	script := filepath.Join(t.TempDir(), "prompt.txt")
	os.WriteFile(script, prompt, 0o600)
	// Shows the prompt, reports the first key it gets, clears the screen,
	// then reports anything typed after.
	tab := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g,
		Pane: &pb.PaneSpec{Command: []string{"/bin/sh", "-c", `stty -icanon -icrnl -echo min 1; cat "$0"; k=$(dd bs=1 count=1 2>/dev/null | od -An -c | tr -d ' '); printf '\033[2J\033[Hgot[%s]\n' "$k"; exec cat -v`, script}}}}}))
	d.mu.Lock()
	paneID := d.tabs[tab].FocusedPaneId
	d.mu.Unlock()
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_AttachPane{AttachPane: &pb.AttachPane{PaneId: paneID}}})
	waitOutput(t, c, paneID, "Esc to cancel")
	allow := &pb.ClientMessage{Msg: &pb.ClientMessage_AgentAnswer{AgentAnswer: &pb.AgentAnswer{PaneId: paneID, Decision: pb.AgentAnswer_DECISION_ALLOW}}}
	call(t, c, allow)
	if out := waitOutput(t, c, paneID, "got["); !strings.Contains(out, `got[\r]`) {
		t.Fatalf("allow typed: %q", out)
	}
	// The prompt's gone: refused, and nothing reaches the pane.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := c.Call(ctx, allow); err == nil || !strings.Contains(err.Error(), "isn't asking") {
		t.Fatalf("allow with no prompt: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Input{Input: &pb.Input{PaneId: paneID, Data: []byte("z")}}})
	out := waitOutput(t, c, paneID, "z")
	if strings.Contains(out, "^M") || strings.Contains(out, "^[") {
		t.Fatalf("typed into the pane: %q", out)
	}
}

// TestRunningSubagents: a subagent counts while its record isn't finished
// and its transcript is being written; a finished or long-quiet one doesn't.
func TestRunningSubagents(t *testing.T) {
	session := filepath.Join(t.TempDir(), "s.jsonl")
	dir := filepath.Join(strings.TrimSuffix(session, ".jsonl"), "subagents")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name, s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("agent-a.meta.json", `{"finished":false}`)
	write("agent-a.jsonl", "{}\n")
	write("agent-b.meta.json", `{"finished":true}`)
	write("agent-b.jsonl", "{}\n")
	write("agent-c.meta.json", `{"finished":false}`) // a killed session's
	write("agent-c.jsonl", "{}\n")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "agent-c.jsonl"), old, old); err != nil {
		t.Fatal(err)
	}
	if n := runningSubagents(session, nil, time.Time{}); n != 1 {
		t.Fatalf("running %d, want 1", n)
	}
}

// A Codex pane has an agent view too: its rollout (as its hooks name it)
// read into blocks, and what's appended to it sent as it comes.
func TestCodexAgentView(t *testing.T) {
	roots := allowTranscripts(t)
	fixture, err := os.ReadFile("../thread/testdata/golden/codex-0.166.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(roots, "rollout-2026-11-01T08-04-22-019c0000-0000-7000-8000-00000000c0de.jsonl")
	lines := strings.SplitAfter(string(fixture), "\n")
	os.WriteFile(path, []byte(strings.Join(lines[:10], "")), 0o600) // up to the reasoning

	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Subscribe{Subscribe: &pb.Subscribe{}}})
	g := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "g"}}}))
	tab := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g, Pane: &pb.PaneSpec{Command: []string{"/bin/cat"}}}}}))
	d.mu.Lock()
	paneID := d.tabs[tab].FocusedPaneId
	d.mu.Unlock()
	sendHook(t, dir, HookEvent{PaneID: paneID, Harness: "codex", Payload: json.RawMessage(
		fmt.Sprintf(`{"hook_event_name":"UserPromptSubmit","session_id":"019c0000-0000-7000-8000-00000000c0de","transcript_path":%q,"prompt":"Add a --top N flag"}`, path))})

	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_WatchAgent{WatchAgent: &pb.WatchAgent{PaneId: paneID, Watch: true}}})
	first := waitEvent(t, c, func(ev *pb.ServerMessage) bool { return ev.GetAgentView() != nil && len(ev.GetAgentView().Blocks) > 0 }).GetAgentView()
	if len(first.Blocks) != 1 || first.Blocks[0].Text != "Add a --top N flag to tally.sh." {
		t.Fatalf("first view: %v", first.Blocks)
	}
	// Codex's own slash commands, not Claude's.
	if !slices.Contains(first.Commands, "/model") || !slices.Contains(first.Commands, "/review") || slices.Contains(first.Commands, "/rewind") {
		t.Fatalf("commands: %v", first.Commands)
	}
	// Its built-ins only run at a message's start; its saved prompts aren't among them.
	if !slices.Contains(first.StartCommands, "/model") || slices.ContainsFunc(first.StartCommands, func(c string) bool {
		return !slices.Contains(first.Commands, c) || strings.HasPrefix(c, "/prompts:")
	}) {
		t.Fatalf("start commands: %v", first.StartCommands)
	}
	// Codex carries on: its command, edit and reply arrive.
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(strings.Join(lines[10:], ""))
	f.Close()
	var titles []string
	waitEvent(t, c, func(ev *pb.ServerMessage) bool {
		for _, b := range ev.GetAgentView().GetBlocks() {
			titles = append(titles, b.Title+b.Text)
		}
		return slices.Contains(titles, "Added --top N: it prints the N biggest files, then the total.")
	})
	if !slices.Contains(titles, "Ran `cat tally.sh && ls *.md`") || !slices.Contains(titles, "Edited /work/tally/tally.sh") && !slices.Contains(titles, "Edited tally.sh") {
		t.Fatalf("blocks: %q", titles)
	}
}

// A pasted image's original PNG is served only while it's the same paste
// (paste numbers are reused, overwriting it) and has transparency.
func TestPastedOriginal(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, model color.Model) string {
		p := filepath.Join(dir, name)
		var img image.Image
		if model == color.RGBAModel {
			img = image.NewNRGBA(image.Rect(0, 0, 4, 4))
		} else {
			img = image.NewGray(image.Rect(0, 0, 4, 4))
		}
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
		f.Close()
		return p
	}
	clear := write("1.png", color.RGBAModel)
	opaque := write("2.png", color.GrayModel)
	now := time.Now()
	if pastedOriginal(agentview.Image{Original: clear, Sent: now}) == nil {
		t.Fatal("transparent PNG not served")
	}
	if pastedOriginal(agentview.Image{Original: opaque, Sent: now}) != nil {
		t.Fatal("opaque PNG served (the JPEG is smaller)")
	}
	if pastedOriginal(agentview.Image{Original: clear, Sent: now.Add(-time.Hour)}) != nil {
		t.Fatal("PNG written after the message served: a later paste")
	}
	link := filepath.Join(dir, "3.png")
	if err := os.Symlink(clear, link); err != nil {
		t.Fatal(err)
	}
	if pastedOriginal(agentview.Image{Original: link, Sent: now}) != nil {
		t.Fatal("symlink followed")
	}
	if pastedOriginal(agentview.Image{Original: filepath.Join(dir, "gone.png"), Sent: now}) != nil {
		t.Fatal("missing file served")
	}
}

// An agent whose hooks never say it's asking (Cursor's) waits for you once
// its screen shows an approval prompt, though its hooks last said working.
func TestScreenAsksWhileHooksFlow(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Subscribe{Subscribe: &pb.Subscribe{}}})
	g := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "g"}}}))
	tab := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g,
		Pane: &pb.PaneSpec{Command: []string{"/bin/sh", "-c", `sleep 1; echo "  Run this command?"; echo "  ls -la"; exec cat`}}}}}))
	d.mu.Lock()
	paneID := d.tabs[tab].FocusedPaneId
	d.mu.Unlock()
	sendHook(t, dir, HookEvent{PaneID: paneID, Harness: "cursor", Payload: json.RawMessage(`{"hook_event_name":"beforeSubmitPrompt","conversation_id":"c1","prompt":"go"}`)})
	waitEvent(t, c, func(ev *pb.ServerMessage) bool {
		for _, p := range ev.GetState().GetPanes() {
			if p.Id == paneID && p.GetAgent().GetState() == pb.AgentState_AGENT_STATE_NEEDS_INPUT {
				return true
			}
		}
		return false
	})
}

func TestSendParts(t *testing.T) {
	show := func(ps []sendPart) string {
		var s []string
		for _, p := range ps {
			if p.path != "" {
				s = append(s, "<"+p.path+">")
			} else {
				s = append(s, p.text)
			}
		}
		return strings.Join(s, "|")
	}
	for _, tc := range []struct {
		name, text string
		paths      []string
		inline     bool
		want       string
	}{
		{"paths first", "  hello ", []string{"a", "b"}, false, "<a>|<b>|hello"},
		{"inline", "compare ￼ with ￼ please", []string{"a", "b"}, true, "compare |<a>| with |<b>| please"},
		{"inline at start", "￼ what's this?", []string{"a"}, true, "<a>| what's this?"},
		{"inline, only attachments", " ￼ ￼ ", []string{"a", "b"}, true, "<a>| |<b>"},
		{"more paths than marks", "see ￼", []string{"a", "b"}, true, "see |<a>|<b>"},
		{"more marks than paths", "￼ and ￼", []string{"a"}, true, "<a>| and "},
		{"nothing", "  ￼ ", nil, true, ""},
	} {
		if got := show(sendParts(tc.text, tc.paths, tc.inline)); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSaveAttachmentByPath(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	src := filepath.Join(t.TempDir(), "clip.mov")
	if err := os.WriteFile(src, []byte("not really a video"), 0o600); err != nil {
		t.Fatal(err)
	}
	path, err := saveAttachment(&pb.AgentAttachment{Name: "clip.mov", Path: src})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "not really a video" || filepath.Ext(path) != ".mov" {
		t.Fatalf("saved %q as %q", got, path)
	}
	if _, err := saveAttachment(&pb.AgentAttachment{Name: "x.png", Path: filepath.Dir(src)}); err == nil {
		t.Fatal("a folder was attached")
	}
}

func TestPruneAttachments(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	old := now.Add(-attachmentKeep-time.Hour).Format(attachmentStamp) + "-aaaaaaaaaaaa.png"
	recent := now.Add(-time.Hour).Format(attachmentStamp) + "-bbbbbbbbbbbb.png"
	for _, n := range []string{old, recent, "other.txt"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	attachmentsPruned.at = time.Time{}
	pruneAttachments(dir, now)
	for n, want := range map[string]bool{old: false, recent: true, "other.txt": true} {
		if _, err := os.Stat(filepath.Join(dir, n)); (err == nil) != want {
			t.Errorf("%s kept: %v, want %v", n, err == nil, want)
		}
	}
}
