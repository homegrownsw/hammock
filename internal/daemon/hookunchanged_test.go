package daemon

import (
	"testing"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// A hook that changes nothing of its pane (a tool's PostToolUse after its
// PreToolUse) is neither saved nor sent; one that does is.
func TestHookThatChangesNothingIsntSent(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	c := dial(t, dir)
	groupID := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "Hooks"}}}))
	tabID := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{
		GroupId: groupID, Pane: &pb.PaneSpec{Command: []string{"/bin/sh", "-c", "exec cat"}},
	}}}))
	d.mu.Lock()
	paneID := d.tabs[tabID].FocusedPaneId
	d.mu.Unlock()
	version := func() uint64 {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.version
	}
	ls := map[string]any{"session_id": "s1", "tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}}
	hook(d, paneID, "UserPromptSubmit", map[string]any{"session_id": "s1", "prompt": "go"})
	hook(d, paneID, "PreToolUse", ls)
	v := version()
	hook(d, paneID, "PostToolUse", ls)
	if version() != v {
		t.Fatal("a hook that changed nothing was sent")
	}
	hook(d, paneID, "PreToolUse", map[string]any{"session_id": "s1", "tool_name": "Bash", "tool_input": map[string]any{"command": "pwd"}})
	if version() == v {
		t.Fatal("a hook that changed the pane wasn't sent")
	}
	d.mu.Lock()
	s := d.panes[paneID].snapshotInfo().GetAgent().GetSummary()
	d.mu.Unlock()
	if s != "Bash: pwd" {
		t.Fatalf("summary %q", s)
	}
}
