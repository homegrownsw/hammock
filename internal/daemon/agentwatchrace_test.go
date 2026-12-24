package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// agentPane is a pane whose Claude session has one message in it.
func agentPane(t *testing.T, dir string, d *Daemon, c *client.Client) string {
	t.Helper()
	g := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "g"}}}))
	tab := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g, Pane: &pb.PaneSpec{Command: []string{"/bin/cat"}}}}}))
	d.mu.Lock()
	paneID := d.tabs[tab].FocusedPaneId
	d.mu.Unlock()
	main := filepath.Join(allowTranscripts(t), "s.jsonl")
	line := `{"type":"user","uuid":"u1","timestamp":"2026-10-31T10:00:00Z","message":{"role":"user","content":"review it"}}` + "\n"
	if err := os.WriteFile(main, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	sendHook(t, dir, HookEvent{PaneID: paneID, Harness: "claude", Payload: json.RawMessage(`{"hook_event_name":"UserPromptSubmit","session_id":"s","prompt":"go","transcript_path":"` + main + `"}`)})
	return paneID
}

func saysReviewIt(v *pb.AgentView) bool {
	for _, b := range v.Blocks {
		if b.Text == "review it" {
			return true
		}
	}
	return false
}

// Two clients opening the same agent view at once (the Mac and the phone
// reconnecting): the second, arriving while the first read is under way,
// still gets the conversation, not an empty view and nothing after.
func TestSecondViewerDuringFirstRead(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	a, b := dial(t, dir), dial(t, dir)
	paneID := agentPane(t, dir, d, a)

	reading, carryOn := make(chan struct{}), make(chan struct{})
	agentFirstRead = func() { close(reading); <-carryOn }
	t.Cleanup(func() { agentFirstRead = nil })
	watch := &pb.ClientMessage{Msg: &pb.ClientMessage_WatchAgent{WatchAgent: &pb.WatchAgent{PaneId: paneID, Watch: true}}}
	go a.Call(context.Background(), watch)
	<-reading
	go func() {
		time.Sleep(200 * time.Millisecond) // b's watch is in by now
		close(carryOn)
	}()
	call(t, b, watch)
	ev := waitEvent(t, b, func(ev *pb.ServerMessage) bool { v := ev.GetAgentView(); return v != nil && v.Replace })
	if !saysReviewIt(ev.GetAgentView()) {
		t.Fatalf("the second viewer's view is missing the conversation: %v", ev.GetAgentView().GetBlocks())
	}
}

// Paging back through a view no longer watched starts a watch for the
// read, which ends after the usual linger rather than polling forever.
func TestPagingWithoutAWatchEnds(t *testing.T) {
	agentLinger = 50 * time.Millisecond
	t.Cleanup(func() { agentLinger = 2 * time.Minute })
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	paneID := agentPane(t, dir, d, c)
	_, _ = c.Call(context.Background(), &pb.ClientMessage{Msg: &pb.ClientMessage_WatchAgent{WatchAgent: &pb.WatchAgent{PaneId: paneID, Watch: true, BeforeBlockId: "b9"}}})
	deadline := time.Now().Add(5 * time.Second)
	for {
		d.mu.Lock()
		n := len(d.agentWatches)
		d.mu.Unlock()
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("a watch started only to page is still running")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A pane closed while its agent view is open ends the view, though the
// client watching it stays connected.
func TestClosingPaneEndsItsAgentView(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	paneID := agentPane(t, dir, d, c)
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_WatchAgent{WatchAgent: &pb.WatchAgent{PaneId: paneID, Watch: true}}})
	d.mu.Lock()
	w := d.agentWatches[paneID]
	d.mu.Unlock()
	if w == nil {
		t.Fatal("no view to close")
	}
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_ClosePane{ClosePane: &pb.ClosePane{PaneId: paneID}}})
	select {
	case <-w.stop:
	default:
		t.Fatal("the closed pane's agent view is still being read")
	}
}
