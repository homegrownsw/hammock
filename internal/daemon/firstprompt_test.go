package daemon

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// An agent that takes no first message on its command line gets it typed
// in, once it's at its prompt and not before.
func TestFirstPromptTypedOnceIdle(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Subscribe{Subscribe: &pb.Subscribe{}}})
	g := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "g"}}}))
	tab := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g,
		Pane: &pb.PaneSpec{Command: []string{"/bin/cat"}}}}}))
	d.mu.Lock()
	p := d.panes[d.tabs[tab].FocusedPaneId]
	d.mu.Unlock()
	p.mu.Lock()
	p.info.Agent = &pb.Agent{Harness: "kimi", State: pb.AgentState_AGENT_STATE_STARTING, Heuristic: true}
	// As if its hooks had just reported, so agent detection (every 2s) leaves
	// the pane alone: it would see /bin/cat, not kimi, and clear the agent.
	p.hookAt = time.Now()
	p.mu.Unlock()

	d.typeFirstPrompt(p, "tidy the hangar", nil)
	time.Sleep(1500 * time.Millisecond)
	if strings.Contains(p.text(false), "tidy the hangar") {
		t.Fatal("typed before the agent was at its prompt")
	}
	p.mu.Lock()
	p.info.Agent.State = pb.AgentState_AGENT_STATE_IDLE
	p.mu.Unlock()
	// Generous: typing waits for its next look (every 500ms) and the input box (700ms), each of which a
	// loaded runner stretches; it only takes this long when something's wrong.
	deadline := time.Now().Add(slow(15 * time.Second))
	for !strings.Contains(p.text(false), "tidy the hangar") {
		if time.Now().After(deadline) {
			t.Fatalf("never typed; screen:\n%s", p.text(false))
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// A message sent from the agent view to an agent still starting (a new
// agent tab) is typed once it's at its prompt: typed sooner, its Enter is
// lost and the message sits in the input box unsent.
func TestAgentSendWaitsForStart(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	g := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "g"}}}))
	tab := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g,
		Pane: &pb.PaneSpec{Command: []string{"/bin/cat"}}}}}))
	d.mu.Lock()
	p := d.panes[d.tabs[tab].FocusedPaneId]
	d.mu.Unlock()
	p.mu.Lock()
	p.info.Agent = &pb.Agent{Harness: "claude", State: pb.AgentState_AGENT_STATE_STARTING, Heuristic: true}
	p.hookAt = time.Now() // agent detection would see /bin/cat and clear the agent
	p.mu.Unlock()

	sent := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), slow(20*time.Second))
		defer cancel()
		_, err := c.Call(ctx, &pb.ClientMessage{Msg: &pb.ClientMessage_AgentSend{AgentSend: &pb.AgentSend{PaneId: p.id, Text: "tidy the hangar"}}})
		sent <- err
	}()
	time.Sleep(1500 * time.Millisecond)
	if strings.Contains(p.text(false), "tidy the hangar") {
		t.Fatal("typed while the agent was starting")
	}
	p.mu.Lock()
	p.info.Agent.State = pb.AgentState_AGENT_STATE_IDLE
	p.mu.Unlock()
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.text(false), "tidy the hangar") {
		t.Fatalf("never typed; screen:\n%s", p.text(false))
	}
}

func TestStartCommandTypesLater(t *testing.T) {
	kimi, later := startCommand(mustAgent(t, "kimi"), "go", nil)
	if kimi != "kimi" || later != "go" {
		t.Errorf("kimi: %q, %q", kimi, later)
	}
	claude, later := startCommand(mustAgent(t, "claude"), "go", nil)
	if claude != "claude 'go'" || later != "" {
		t.Errorf("claude: %q, %q", claude, later)
	}
	sched, later := startCommand(mustAgent(t, "claude"), "go", &pb.Schedule{Prompt: "go", AllowedTools: []string{"Bash"}})
	if sched != "claude 'go' --allowedTools 'Bash'" || later != "" {
		t.Errorf("scheduled claude: %q, %q", sched, later)
	}
}

// A first message can't end its own bracketed paste and type the rest as
// keys: ESC and the other controls are gone before it's pasted.
func TestFirstPromptPasteStaysPasted(t *testing.T) {
	got := string(firstPromptPaste("hi\x1b[201~\x15hmk pair\r", true))
	if got != "\x1b[200~hi[201~hmk pair\n\x1b[201~" {
		t.Errorf("bracketed: %q", got)
	}
	if strings.Count(got, "\x1b") != 2 {
		t.Errorf("an ESC of its own: %q", got)
	}
	if got := string(firstPromptPaste("a\x03b", false)); got != "ab" {
		t.Errorf("plain: %q", got)
	}
}
