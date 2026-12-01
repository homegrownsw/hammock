package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// Answering a run's agent (Return at its permission prompt or question, or
// a message sent while it asks) doesn't keep the run's tab; a message of
// your own, once it's done, does.
func TestScheduledRunKeptOnlyByYourMessages(t *testing.T) {
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nsleep 600\n"), 0o755)
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	plainShell(t)
	t.Setenv("ENV", "")
	work := t.TempDir()
	start := time.Date(2026, 11, 4, 7, 0, 0, 0, time.Local)
	useSchedClock(t, start)
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	s := call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_SaveSchedule{SaveSchedule: &pb.SaveSchedule{Schedule: &pb.Schedule{
		Name: "Daily", Kind: "claude", Prompt: "/daily", Cwd: work, MinuteOfDay: 8 * 60, KeepRuns: 1,
	}}}}).GetScheduleReply().GetSchedule()
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_RunSchedule{RunSchedule: &pb.RunSchedule{ScheduleId: s.Id}}})
	run := schedOf(d, s.Id).Runs[0]
	kept := func() bool { return schedOf(d, s.Id).Runs[0].Kept }
	enter := func() {
		call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Input{Input: &pb.Input{PaneId: run.PaneId, Data: []byte("\r")}}})
	}

	hook(d, run.PaneId, "UserPromptSubmit", map[string]any{"prompt": "/daily"})
	hook(d, run.PaneId, "PreToolUse", map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}})
	hook(d, run.PaneId, "Notification", map[string]any{"notification_type": "permission_prompt", "message": "Claude needs your permission to use Bash"})
	enter()
	if kept() {
		t.Fatal("answering its permission prompt kept the run")
	}
	hook(d, run.PaneId, "PostToolUse", nil)
	hook(d, run.PaneId, "Notification", map[string]any{"notification_type": "permission_prompt", "message": "Claude needs your permission to use Bash"})
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_AgentSend{AgentSend: &pb.AgentSend{PaneId: run.PaneId, Text: "the second one"}}})
	if kept() {
		t.Fatal("answering it from the composer kept the run")
	}

	hook(d, run.PaneId, "PostToolUse", nil)
	hook(d, run.PaneId, "Stop", map[string]any{"last_assistant_message": "Done."})
	enter()
	if !kept() {
		t.Fatal("a message of yours didn't keep the run")
	}
}
