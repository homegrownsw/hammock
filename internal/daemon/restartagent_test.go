package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/homegrownsw/hammock/internal/client"
	"github.com/homegrownsw/hammock/internal/holder"
	"github.com/homegrownsw/hammock/internal/procinfo"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// Restarting an idle agent resumes its session in a new process, with the
// options it was started with, never showing it asleep, and sends it the
// message once it's up. One asked for at the end of its turn waits for it.
func TestRestartAgent(t *testing.T) {
	bin := shortDir(t)
	// An agent by its name: this test, copied as claude, idles (TestMain).
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "claude"), b, 0o755); err != nil {
		t.Fatal(err)
	}
	transcript := claudeSession(t, "s1")
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	old := wakeWait
	wakeWait = 2 * time.Second // no hooks here to say it's at its prompt
	defer func() { wakeWait = old }()

	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Subscribe{Subscribe: &pb.Subscribe{}}})
	g := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "g"}}}))
	tab := client.CreatedID(call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g,
		Pane: &pb.PaneSpec{Command: []string{"/bin/sh"}}}}}))
	d.mu.Lock()
	p := d.panes[d.tabs[tab].FocusedPaneId]
	d.mu.Unlock()
	pid := p.id
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Resize{Resize: &pb.Resize{PaneId: pid, Cols: 100, Rows: 30}}})
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Input{Input: &pb.Input{PaneId: pid,
		Data: []byte("echo before-restart; " + filepath.Join(bin, "claude") + " --model opus 'say hi'\r")}}})

	agent := func() (int, []string) {
		p.mu.Lock()
		shell := p.pid
		p.mu.Unlock()
		if shell == 0 {
			return 0, nil
		}
		h, apid := findAgentProc(shell)
		if h != "claude" {
			return 0, nil
		}
		return apid, procinfo.Args(apid)
	}
	var first int
	waitFor(t, "the agent to start", func() bool { first, _ = agent(); return first != 0 })
	idle := func(state pb.AgentState) {
		waitFor(t, "its processes to be seen", func() bool {
			p.refreshProcesses()
			p.mu.Lock()
			defer p.mu.Unlock()
			return len(p.info.Processes) == 1 && p.info.Processes[0] == "claude"
		})
		p.mu.Lock()
		p.info.Agent = &pb.Agent{Harness: "claude", SessionId: "s1", TranscriptPath: transcript, State: state}
		p.hookAt = time.Now() // agent detection leaves it be
		p.mu.Unlock()
	}
	idle(pb.AgentState_AGENT_STATE_IDLE)

	// Seen asleep by the apps, it would dim and show Wake.
	sub := dial(t, dir)
	call(t, sub, &pb.ClientMessage{Msg: &pb.ClientMessage_Subscribe{Subscribe: &pb.Subscribe{}}})
	sawAsleep := make(chan bool, 1)
	go func() {
		for m := range sub.Events {
			for _, pn := range m.GetState().GetPanes() {
				if pn.GetId() == pid && pn.GetAsleep() {
					sawAsleep <- true
					return
				}
			}
		}
	}()

	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_RestartAgent{RestartAgent: &pb.RestartAgent{PaneId: pid, Message: "carry on please"}}})
	var second int
	var args []string
	waitFor(t, "a new agent process", func() bool { second, args = agent(); return second != 0 && second != first })
	if got := strings.Join(args[1:], " "); got != "--resume s1 --model opus" {
		t.Errorf("resumed with %q", got)
	}
	waitFor(t, "its message to be sent", func() bool { return strings.Contains(p.text(true), "carry on please") })
	screen := p.text(true)
	if !strings.Contains(screen, "before-restart") || !strings.Contains(screen, "restarted") {
		t.Errorf("restarted screen: %q", screen)
	}
	select {
	case <-sawAsleep:
		t.Error("the apps were told it was asleep")
	default:
	}
	if info := p.snapshotInfo(); info.Asleep {
		t.Error("left asleep")
	}

	waitFor(t, "the restart to finish", func() bool { p.mu.Lock(); defer p.mu.Unlock(); return !p.restarting })

	// At the end of its turn: it waits while the agent works.
	idle(pb.AgentState_AGENT_STATE_WORKING)
	call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_RestartAgent{RestartAgent: &pb.RestartAgent{PaneId: pid, AfterTurn: true}}})
	_, err = c.Call(context.Background(), &pb.ClientMessage{Msg: &pb.ClientMessage_RestartAgent{RestartAgent: &pb.RestartAgent{PaneId: pid, AfterTurn: true}}})
	if err == nil || !strings.Contains(err.Error(), "restarting already") {
		t.Errorf("restarted twice at once: %v", err)
	}
	d.mu.Lock()
	d.restartDueAgents() // a tick, mid-turn
	d.mu.Unlock()
	if now, _ := agent(); now != second {
		t.Fatal("restarted mid-turn")
	}
	p.mu.Lock()
	p.info.Agent.State = pb.AgentState_AGENT_STATE_IDLE
	p.mu.Unlock()
	waitFor(t, "a restart once its turn ended", func() bool { now, _ := agent(); return now != 0 && now != second })
	p.mu.Lock()
	due := p.restartDue
	p.mu.Unlock()
	if due != nil {
		t.Error("its restart still waits")
	}
	waitFor(t, "that restart to finish", func() bool { p.mu.Lock(); defer p.mu.Unlock(); return !p.restarting })
}

// An agent restarts only itself, and only once until someone types in its
// pane.
func TestRestartAgentSelfOnce(t *testing.T) {
	transcript := claudeSession(t, "s")
	d := startDaemon(t, shortDir(t))
	defer d.Shutdown()
	p := &pane{id: "pn_a", d: d, pid: 1, info: &pb.Pane{Id: "pn_a", Kind: pb.PaneKind_PANE_KIND_TERMINAL, Processes: []string{"claude"},
		Agent: &pb.Agent{Harness: "claude", SessionId: "s", TranscriptPath: transcript, State: pb.AgentState_AGENT_STATE_WORKING}}}
	p.ops = nil
	d.mu.Lock()
	d.panes[p.id] = p
	d.mu.Unlock()
	agent := &conn{d: d, kind: "mcp", fromPane: p.id}
	ask := func() error {
		return d.restartAgent(agent, &pb.RestartAgent{PaneId: p.id, AfterTurn: true})
	}
	// Its terminal isn't running here (no ops): so it's refused for that,
	// before anything about turns.
	if err := ask(); err == nil {
		t.Fatal("restarted a pane whose terminal isn't running")
	}
	p.mu.Lock()
	p.ops = make(chan func(*holder.Client), 8)
	p.mu.Unlock()
	if err := ask(); err != nil {
		t.Fatalf("an agent couldn't restart itself: %v", err)
	}
	p.mu.Lock()
	p.restartDue = nil // as if it had
	p.mu.Unlock()
	if err := ask(); err == nil || !strings.Contains(err.Error(), "restarted itself already") {
		t.Fatalf("restarted itself twice: %v", err)
	}
	// A person isn't held to it, running hmk in a shell included.
	person := &conn{d: d, kind: "cli", fromPane: "pn_shell"}
	if err := d.restartAgent(person, &pb.RestartAgent{PaneId: p.id, AfterTurn: true}); err != nil {
		t.Errorf("a person's restart, after the agent's: %v", err)
	}
	p.mu.Lock()
	p.restartDue = nil
	p.mu.Unlock()
	// Its own input doesn't count as someone typing.
	if _, err := p.input(agent, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := ask(); err == nil {
		t.Error("its own typing let it restart itself again")
	}
	if _, err := p.input(&conn{d: d, kind: "mac"}, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := ask(); err != nil {
		t.Errorf("not again after someone typed: %v", err)
	}
	// One that's waited too long is dropped, and it may ask again.
	p.mu.Lock()
	p.restartDue.at = time.Now().Add(-restartDueWait - time.Minute)
	p.mu.Unlock()
	d.mu.Lock()
	d.restartDueAgents()
	d.mu.Unlock()
	p.mu.Lock()
	due, again := p.restartDue, !p.selfRestart
	p.mu.Unlock()
	if due != nil || !again {
		t.Errorf("after waiting too long: due %v, may ask again %v", due, again)
	}
}

// An agent restarts only its own pane, and always at the end of its turn.
func TestAgentRestartsOnlyItself(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	ui := dial(t, dir)
	cat := &pb.PaneSpec{Command: []string{"/bin/cat"}}
	g := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "a"}}}))
	t1 := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g, Pane: cat}}}))
	t2 := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g, Pane: cat}}}))
	d.mu.Lock()
	mine, other := d.tabs[t1].FocusedPaneId, d.tabs[t2].FocusedPaneId
	d.mu.Unlock()
	c := &conn{d: d, caller: &caller{pane: mine, agent: true, direct: true}}
	own := &pb.ClientMessage{Msg: &pb.ClientMessage_RestartAgent{RestartAgent: &pb.RestartAgent{PaneId: mine}}}
	if err := c.agentCheck(own); err != nil || !own.GetRestartAgent().AfterTurn {
		t.Errorf("itself: %v, after its turn %v", err, own.GetRestartAgent().AfterTurn)
	}
	if err := c.agentCheck(&pb.ClientMessage{Msg: &pb.ClientMessage_RestartAgent{RestartAgent: &pb.RestartAgent{PaneId: other}}}); err == nil {
		t.Error("restarted another pane's agent")
	}
}
