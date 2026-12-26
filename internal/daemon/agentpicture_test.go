package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// A picture in a message is served to whoever watches the agent, from where
// the agent was when it wrote it, only if it's a picture by its content; and
// nobody's told why one can't be.
func TestReadMessagePicture(t *testing.T) {
	host, h, peer, _, _, _, paneID := sharedSetup(t, pb.Role_ROLE_VIEWER)
	dir := t.TempDir()
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const png = "\x89PNG\r\n\x1a\n0000"
	const svg = "<svg xmlns='http://www.w3.org/2000/svg'/>"
	write("shot.png", png)
	write("My Shot.PNG", png)
	write("logo.svg", svg)
	write("key.png", "not a picture")
	write("page.svg", "<html><svg/></html>")
	write("unsaid.png", png)
	write("big.png", png)
	if err := os.Truncate(filepath.Join(dir, "big.png"), agentFileLimit+1); err != nil { // sparse
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe.png"), 0o600); err != nil {
		t.Fatal(err)
	}
	text := "![a](shot.png) ![b](My Shot.PNG) ![c](" + dir + "/logo.svg) ![d](key.png) ![e](page.svg) ![f](big.png) ![g](pipe.png) ![h](missing.png)"
	line, _ := json.Marshal(map[string]any{"type": "assistant", "uuid": "a1", "cwd": dir, "timestamp": "2026-10-31T10:00:00Z",
		"message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "text", "text": text}}}})
	transcript := filepath.Join(allowTranscripts(t), "s.jsonl")
	if err := os.WriteFile(transcript, append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	sendHook(t, host.cfg.Dir, HookEvent{PaneID: paneID, Harness: "claude", Payload: json.RawMessage(`{"hook_event_name":"UserPromptSubmit","session_id":"s","prompt":"go","transcript_path":"` + transcript + `"}`)})

	for who, c := range map[string]*client.Client{"owner": h, "viewer": peer} {
		call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_WatchAgent{WatchAgent: &pb.WatchAgent{PaneId: paneID, Watch: true}}})
		waitEvent(t, c, func(ev *pb.ServerMessage) bool { return len(ev.GetAgentView().GetBlocks()) == 1 })
		for ref, want := range map[string][2]string{
			"pic:a1:shot.png":             {"image/png", png},
			"pic:a1:My%20Shot.PNG":        {"image/png", png},
			"pic:a1:" + dir + "/logo.svg": {"image/svg+xml", svg},
			"pic:a1:key.png":              {},
			"pic:a1:page.svg":             {},
			"pic:a1:big.png":              {},
			"pic:a1:pipe.png":             {},
			"pic:a1:missing.png":          {},
			"pic:a1:unsaid.png":           {},
			"pic:a2:shot.png":             {},
		} {
			r, err := c.Call(context.Background(), &pb.ClientMessage{Msg: &pb.ClientMessage_ReadAgentFile{ReadAgentFile: &pb.ReadAgentFile{PaneId: paneID, Ref: ref}}})
			if want[0] == "" {
				if err == nil || !strings.Contains(err.Error(), errNoPicture.Error()) {
					t.Errorf("%s, %s: %v, %v", who, ref, r, err)
				}
				continue
			}
			if f := r.GetAgentFile(); err != nil || f.GetMediaType() != want[0] || string(f.GetData()) != want[1] {
				t.Errorf("%s, %s: %v, %v", who, ref, f, err)
			}
		}
	}
}
