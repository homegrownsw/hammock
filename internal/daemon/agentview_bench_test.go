package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
	"github.com/homegrownsw/hammock/internal/vt"
)

// benchSession writes a Claude session of lines turns, with subs finished
// subagents beside it, and returns its transcript's path.
func benchSession(b *testing.B, lines, subs int) string {
	b.Helper()
	cfg := b.TempDir()
	b.Setenv("CLAUDE_CONFIG_DIR", cfg)
	dir := filepath.Join(cfg, "projects", "-Users-me-Developer-app")
	session := filepath.Join(dir, "0b5c7a52-5a6b-4c35-9d1e-6f0a8d2c1e11.jsonl")
	if err := os.MkdirAll(filepath.Join(strings.TrimSuffix(session, ".jsonl"), "subagents"), 0o700); err != nil {
		b.Fatal(err)
	}
	var sb strings.Builder
	ts := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	for i := range lines {
		ts = ts.Add(time.Second)
		fmt.Fprintf(&sb, `{"type":"user","uuid":"u%d","timestamp":%q,"message":{"role":"user","content":"Step %d: look at the code and say what it does, in some detail please."}}`+"\n", i, ts.Format(time.RFC3339Nano), i)
		fmt.Fprintf(&sb, `{"type":"assistant","uuid":"a%d","parentUuid":"u%d","timestamp":%q,"message":{"id":"m%d","role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"It reads the file, parses each line and keeps a running total of what it saw, which it prints at the end."}],"usage":{"input_tokens":1200,"output_tokens":300}}}`+"\n", i, i, ts.Format(time.RFC3339Nano), i)
	}
	if err := os.WriteFile(session, []byte(sb.String()), 0o600); err != nil {
		b.Fatal(err)
	}
	sd := filepath.Join(strings.TrimSuffix(session, ".jsonl"), "subagents")
	for i := range subs {
		id := fmt.Sprintf("a%015x", i)
		meta := fmt.Sprintf(`{"agentType":"Explore","description":"Look for thing %d","finished":true}`, i)
		if err := os.WriteFile(filepath.Join(sd, "agent-"+id+".meta.json"), []byte(meta), 0o600); err != nil {
			b.Fatal(err)
		}
		line := fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":"go"}}`+"\n", ts.Format(time.RFC3339Nano))
		if err := os.WriteFile(filepath.Join(sd, "agent-"+id+".jsonl"), []byte(line), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	// Written a while ago, as a session's files mostly are (kept records
	// aren't trusted in the second after a change).
	old := time.Now().Add(-time.Hour)
	_ = filepath.WalkDir(dir, func(path string, _ os.DirEntry, err error) error {
		if err == nil {
			_ = os.Chtimes(path, old, old)
		}
		return nil
	})
	return session
}

// BenchmarkAgentWatchRefresh is one poll of an agent view whose session
// hasn't changed: what each watched pane costs, four times a second.
func BenchmarkAgentWatchRefresh(b *testing.B) {
	for _, subs := range []int{0, 40} {
		b.Run(fmt.Sprintf("subagents=%d", subs), func(b *testing.B) {
			session := benchSession(b, 2000, subs)
			d := &Daemon{panes: map[string]*pane{}}
			p := newPane(d, &pb.Pane{Id: "pn_bench", Cwd: b.TempDir(), Agent: &pb.Agent{
				Harness: "claude", SessionId: "0b5c7a52-5a6b-4c35-9d1e-6f0a8d2c1e11", TranscriptPath: session,
				State: pb.AgentState_AGENT_STATE_IDLE,
			}})
			d.panes[p.id] = p
			// A screen like Claude Code's waiting for you, under a long
			// scrollback.
			p.mirror = vt.New(180, 50)
			b.Cleanup(p.mirror.Close)
			var sb strings.Builder
			for i := range 10000 {
				fmt.Fprintf(&sb, "⏺ line %d of what the agent said, with some detail about the change\r\n", i)
			}
			sb.WriteString("\r\n" + strings.Repeat("─", 180) + "\r\n❯ \r\n" + strings.Repeat("─", 180) + "\r\n  ⏵⏵ auto mode on (shift+tab to cycle)")
			p.mirror.Write([]byte(sb.String()))
			w := &agentWatch{d: d, p: p, key: p.id, conns: map[*conn]bool{}}
			if u := w.refresh(); u == nil || u.Error != "" {
				b.Fatalf("first read: %v", u)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				w.refresh()
			}
		})
	}
}
