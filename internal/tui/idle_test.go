package tui

import (
	"testing"
	"time"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// An idle TUI sleeps until its next periodic duty, and goes back to frame
// rate as soon as something moves.
func TestIdleTicksOnlyWhenDue(t *testing.T) {
	now := time.Now()
	a := &App{anim: newSprings(), cfg: &config{checked: now}, panes: map[string]*pb.Pane{},
		live: map[string]*liveView{}, paneRects: map[string]rect{}, deviceAt: now}
	var p inputParser
	if d := a.nextTick(&p, now); d != configPoll {
		t.Fatalf("idle: %v, want the config file's next check (%v)", d, configPoll)
	}

	a.pulse("needs:x")
	a.dirty = false // drawn
	if d := a.nextTick(&p, now); d != frameTime {
		t.Fatalf("a pulse fading: %v, want a frame", d)
	}
	for a.anim.step() {
	}
	if d := a.nextTick(&p, now); d != configPoll {
		t.Fatalf("settled: %v, want idle again", d)
	}

	a.flash("Copied")
	a.dirty = false
	for a.anim.step() {
	}
	if d := a.nextTick(&p, now); d != frameTime {
		t.Fatalf("a toast showing: %v, want a frame", d)
	}
	a.toastAt = now.Add(-flashFor)
	if d := a.nextTick(&p, now); d != configPoll {
		t.Fatalf("toast gone: %v, want idle", d)
	}

	// A sequence cut off mid-read: woken when it's passed on as typed.
	p.parse([]byte("\x1b["))
	if d := a.nextTick(&p, p.held); d != holdFor {
		t.Fatalf("held input: %v, want %v", d, holdFor)
	}
	p = inputParser{}

	// A working agent: woken for its glyph's next beat, not every frame.
	a.started = now
	a.panes["w"] = &pb.Pane{Id: "w", Agent: &pb.Agent{Harness: "claude", State: pb.AgentState_AGENT_STATE_WORKING}}
	if d := a.nextTick(&p, now.Add(frameTime)); d != (glyphBeat-1)*frameTime {
		t.Fatalf("working agent, a frame into its beat: %v, want %v", d, (glyphBeat-1)*frameTime)
	}
	delete(a.panes, "w")

	// A browser pane on screen: woken for its next picture.
	a.panes["b"] = &pb.Pane{Id: "b", Kind: pb.PaneKind_PANE_KIND_BROWSER}
	a.paneRects["b"] = rect{0, 0, 40, 20}
	a.live["b"] = &liveView{at: now}
	if d, want := a.nextTick(&p, now), liveInterval(a.panes["b"], 0, 0); d != want {
		t.Fatalf("live pane: %v, want %v", d, want)
	}
	a.live["b"].at = now.Add(-time.Minute) // overdue: never sooner than a frame
	if d := a.nextTick(&p, now); d != frameTime {
		t.Fatalf("overdue: %v, want a frame", d)
	}
}
