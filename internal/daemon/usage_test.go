package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/homegrownsw/hammock/internal/agents"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

func TestLiveUsage(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("HMK_CONFIG_DIR", cfg)
	calls := 0
	var answer *pb.AgentUsage
	var fail error
	u := agentUsage{id: "claude", fetch: func(context.Context) (*pb.AgentUsage, time.Duration, error) {
		calls++
		return answer, 0, fail
	}}
	r := usageReader{readers: []agentUsage{u}}
	now := time.Now()

	// Off unless turned on: nothing is asked.
	if a := r.read(); len(a.Agents) != 0 || calls != 0 {
		t.Fatal("asked while off")
	}
	// usage-live turns it on for the agents in usage-live-agents (every one
	// while that's unset); its old name, for Claude's alone, only for Claude.
	for _, c := range []struct {
		config      string
		claude, cdx bool
	}{
		{"", false, false},
		{"usage-live = true\n", true, true},
		{"usage-live = true\nusage-live-agents = codex, cursor\n", false, true},
		{"usage-live = true\nusage-live-agents =\n", false, false},
		{"claude-usage-live = true\n", true, false},
		{"claude-usage-live = true\nusage-live-agents = codex\n", true, false},
		{"usage-live = false\nclaude-usage-live = true\n", true, false},
	} {
		if err := os.WriteFile(filepath.Join(cfg, "config"), []byte(c.config), 0o644); err != nil {
			t.Fatal(err)
		}
		if usageLive("claude") != c.claude || usageLive("codex") != c.cdx {
			t.Errorf("%q: claude %v codex %v", c.config, usageLive("claude"), usageLive("codex"))
		}
	}
	answer = agents.ParseClaudeWindows([]byte(`{"five_hour":{"utilization":67,"resets_at":"2026-11-07T12:09:59+00:00"},
		"seven_day":{"utilization":22,"resets_at":"2026-11-12T11:59:59+00:00"}}`), now.UnixMilli())
	x := &r.readers[0]
	ask := func(at time.Time) *pb.AgentUsage {
		if x.due(true, at) {
			x.askLive(at, nil)
		}
		return x.live
	}
	if a := ask(now); a == nil || a.Windows[1].UsedPercent != 22 || calls != 1 {
		t.Fatalf("%v (%d calls)", a, calls)
	}
	// Not asked again until liveEvery has passed; a failure keeps the last answer.
	ask(now.Add(time.Minute))
	fail = errors.New("429")
	if a := ask(now.Add(liveEvery)); a == nil || a.Windows[1].UsedPercent != 22 || calls != 2 {
		t.Fatalf("%v (%d calls)", a, calls)
	}
	if got := r.read(); len(got.Agents) != 1 || got.Agents[0].Harness != "claude" {
		t.Fatalf("read: %v", got)
	}
	// Turned off, it's forgotten.
	if x.due(false, now); x.live != nil {
		t.Error("kept while off")
	}

	// Failing (signed out), the last answer goes once it's liveStale old;
	// throttled, it stays.
	fail, answer = nil, &pb.AgentUsage{FetchedUnixMs: now.UnixMilli(), Windows: answer.Windows}
	ask(now)
	fail = errors.New("401")
	if a := ask(now.Add(liveEvery)); a == nil {
		t.Fatal("dropped while fresh")
	}
	if a := ask(now.Add(liveStale)); a != nil {
		t.Fatal("stale answer kept")
	}
	fail = nil
	ask(now.Add(liveStale + liveEvery))
	throttled := func(context.Context) (*pb.AgentUsage, time.Duration, error) { return nil, time.Hour, errors.New("429") }
	x.fetch = throttled
	if a := ask(now.Add(liveStale + 4*liveEvery)); a == nil {
		t.Fatal("dropped while throttled")
	}

	// A 429 that doesn't say how long to wait is asked again after
	// liveRetry, doubling up to liveEvery; an answer starts it over.
	// Failures are logged when they start or change, and the answer after.
	var logged bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logged, nil))
	var result error
	y := agentUsage{id: "claude", fetch: func(context.Context) (*pb.AgentUsage, time.Duration, error) {
		if result != nil {
			return nil, 0, result
		}
		return answer, 0, nil
	}}
	result = fmt.Errorf("usage: 429: %w", agents.ErrThrottled)
	at := now
	for _, want := range []time.Duration{liveRetry, 2 * liveRetry, 4 * liveRetry, liveEvery, liveEvery} {
		y.askLive(at, log)
		if got := y.liveNext.Sub(at); got != want {
			t.Fatalf("retried after %v, want %v", got, want)
		}
		at = y.liveNext
	}
	result = nil
	y.askLive(at, log)
	result = fmt.Errorf("usage: 429: %w", agents.ErrThrottled)
	if y.askLive(at, log); y.liveNext.Sub(at) != liveRetry {
		t.Errorf("retry not started over: %v", y.liveNext.Sub(at))
	}
	if n := strings.Count(logged.String(), "failed"); n != 2 || !strings.Contains(logged.String(), "answers again") {
		t.Errorf("logged:\n%s", logged.String())
	}

	// Only the agents asked for are asked.
	asked := 0
	r2 := usageReader{readers: []agentUsage{
		{id: "claude", fetch: func(context.Context) (*pb.AgentUsage, time.Duration, error) { asked++; return answer, 0, nil }},
		{id: "codex", fetch: func(context.Context) (*pb.AgentUsage, time.Duration, error) {
			t.Error("codex asked")
			return nil, 0, nil
		}},
	}, liveFor: func(id string) bool { return id == "claude" }}
	if got := r2.read(); asked != 1 || len(got.Agents) != 1 || got.Agents[0].Harness != "claude" {
		t.Fatalf("asked %d: %v", asked, got)
	}

	// What's on disk wins only when it's newer.
	cached := &pb.AgentUsage{Harness: "claude", FetchedUnixMs: now.Add(-2 * time.Hour).UnixMilli()}
	if newerUsage(cached, answer) != answer || newerUsage(cached, nil) != cached || newerUsage(nil, answer) != answer {
		t.Error("older cache shown")
	}
	cached.FetchedUnixMs = now.Add(time.Minute).UnixMilli()
	if newerUsage(cached, answer) != cached {
		t.Error("newer cache not shown")
	}
}
