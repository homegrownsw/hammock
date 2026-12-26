package daemon

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
	"github.com/homegrownsw/hammock/internal/vt"
)

// notifyRig is a daemon whose pane runs a shell that runs each line it's
// sent, and every push asked for.
type notifyRig struct {
	t      *testing.T
	d      *Daemon
	c      *client.Client
	dir    string
	pane   string
	pushes []string // guarded by d.mu
	runs   int
}

func newNotifyRig(t *testing.T, gap time.Duration) *notifyRig {
	t.Helper()
	if !vt.Emulated {
		t.Skip("needs libghostty-vt (-tags ghostty)")
	}
	was, wasPushed := statusGap, pushed
	r := &notifyRig{t: t, dir: shortDir(t)}
	statusGap = gap
	pushed = func(event, _ string) { r.pushes = append(r.pushes, event) }
	t.Cleanup(func() { statusGap, pushed = was, wasPushed }) // (after the daemon's shut down)
	r.start()
	t.Cleanup(func() { r.d.Shutdown() })
	call(t, r.c, &pb.ClientMessage{Msg: &pb.ClientMessage_Subscribe{Subscribe: &pb.Subscribe{}}})
	g := client.CreatedID(call(t, r.c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "app"}}}))
	tab := client.CreatedID(call(t, r.c, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{
		GroupId: g, Pane: &pb.PaneSpec{Command: []string{"/bin/bash", "-c", `stty -echo; echo ready; while IFS= read -r x; do eval "$x"; done`}},
	}}}))
	r.d.mu.Lock()
	r.pane = r.d.tabs[tab].FocusedPaneId
	r.d.mu.Unlock()
	call(t, r.c, &pb.ClientMessage{Msg: &pb.ClientMessage_AttachPane{AttachPane: &pb.AttachPane{PaneId: r.pane}}})
	waitOutput(t, r.c, r.pane, "ready")
	return r
}

// start starts the daemon, one that phones can reach (else nothing's
// pushed), on this computer only.
func (r *notifyRig) start() {
	r.t.Helper()
	r.d = newDaemon(r.t, Config{Dir: r.dir, HolderPath: holderBin, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Remote: true, RemoteListen: []string{"127.0.0.1:0"}})
	go r.d.Serve()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if c, err := net.Dial("unix", SocketPath(r.dir)); err == nil {
			c.Close()
			break
		}
		if time.Now().After(deadline) {
			r.t.Fatal("daemon did not start")
		}
	}
	r.c = dial(r.t, r.dir)
}

// run has the shell run line, a moment later: typing in the pane takes its
// Needs You item away, so it mustn't come before that.
func (r *notifyRig) run(line string) {
	r.t.Helper()
	call(r.t, r.c, &pb.ClientMessage{Msg: &pb.ClientMessage_Input{Input: &pb.Input{PaneId: r.pane, Data: []byte("sleep 0.1; " + line + "\r")}}})
}

// ran runs line and waits until the daemon has read, and acted on, all it
// printed. It types nothing after it: typing counts as looking.
func (r *notifyRig) ran(line string) {
	r.t.Helper()
	r.runs++
	r.run(fmt.Sprintf("%s; echo ran:%d.", line, r.runs))
	r.printed(line)
}

func (r *notifyRig) printed(line string) {
	r.t.Helper()
	r.waitFor("the end of "+line, func(p *pb.Pane, _ *pb.AttentionItem) bool {
		r.d.mu.Lock()
		defer r.d.mu.Unlock()
		return strings.Contains(r.d.panes[r.pane].text(false), fmt.Sprintf("ran:%d.", r.runs))
	})
	time.Sleep(3 * termGap) // what came too soon is looked at by now
}

func (r *notifyRig) now() (*pb.Pane, *pb.AttentionItem) {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	return r.d.panes[r.pane].snapshotInfo(), r.d.attention["at_"+r.pane]
}

func (r *notifyRig) waitFor(what string, ok func(*pb.Pane, *pb.AttentionItem) bool) {
	r.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		p, at := r.now()
		if ok(p, at) {
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("%s: agent %v, bell %v, Needs You %v", what, p.Agent, p.Bell, at)
		}
	}
}

func (r *notifyRig) pushed() []string {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	return slices.Clone(r.pushes)
}

func (r *notifyRig) watch(on bool) {
	r.t.Helper()
	call(r.t, r.c, &pb.ClientMessage{Msg: &pb.ClientMessage_Presence{Presence: &pb.Presence{VisiblePaneIds: []string{r.pane}, Foreground: on}}})
}

// A program's notification is a Needs You item, one a pane, and a
// "finished" push for another program, until you look at the pane. The
// same words are news again once the last were dealt with.
func TestTerminalNotification(t *testing.T) {
	r := newNotifyRig(t, 0)
	said := func(words string) func(*pb.Pane, *pb.AttentionItem) bool {
		return func(p *pb.Pane, at *pb.AttentionItem) bool {
			return at != nil && at.Program && at.State == pb.AgentState_AGENT_STATE_IDLE && at.Summary == words &&
				p.Agent.GetReported() && p.Agent.GetHarness() == "" && !p.Agent.Seen
		}
	}
	r.run(`printf '\033]9;Build done\a'`)
	r.waitFor("OSC 9", said("Build done"))
	r.run(`printf '\033]777;notify;Tests;2 failed\a'`)
	r.waitFor("OSC 777", said("Tests: 2 failed"))
	if got := r.pushed(); !slices.Equal(got, []string{"program_finished", "program_finished"}) {
		t.Fatalf("pushed %v", got)
	}

	call(t, r.c, &pb.ClientMessage{Msg: &pb.ClientMessage_ClearAttention{ClearAttention: &pb.ClearAttention{Id: "at_" + r.pane}}})
	r.run(`printf '\033]777;notify;Tests;2 failed\a'`)
	r.waitFor("the same words after the last were dismissed", said("Tests: 2 failed"))

	looked := func(p *pb.Pane, at *pb.AttentionItem) bool { return at == nil && p.Agent == nil }
	call(t, r.c, &pb.ClientMessage{Msg: &pb.ClientMessage_Focus{Focus: &pb.Focus{PaneId: r.pane}}})
	r.waitFor("looked at", looked)
	r.run(`printf '\033]9;Build done\a'`)
	r.waitFor("another", said("Build done"))
	r.run("true")
	r.waitFor("typed in", looked)
}

// Nothing is said of a pane you're watching, by its bell or its program.
func TestTerminalNotificationWatched(t *testing.T) {
	r := newNotifyRig(t, 0)
	const both = `sleep 1.1; printf '\a\033]9;Build done\a'` // (a bell sooner after a key answers it)
	r.watch(true)
	r.ran(both)
	if p, at := r.now(); at != nil || p.Agent != nil || p.Bell {
		t.Fatalf("watched: agent %v, bell %v, Needs You %v", p.Agent, p.Bell, at)
	}
	r.watch(false)
	r.run(both)
	r.waitFor("out of sight", func(p *pb.Pane, at *pb.AttentionItem) bool { return p.Bell && at != nil })
	r.watch(true)
	r.waitFor("in sight again", func(p *pb.Pane, _ *pb.AttentionItem) bool { return !p.Bell })
}

// The bell marks the pane and tells nobody. One that answers a key marks
// nothing, and looking takes the mark off.
func TestTerminalBell(t *testing.T) {
	r := newNotifyRig(t, 0)
	r.ran(`printf '\a'`)
	if p, _ := r.now(); p.Bell {
		t.Fatal("a bell as you type is an answer to you")
	}
	r.run(`sleep 1.1; printf '\a'`)
	r.waitFor("the bell", func(p *pb.Pane, _ *pb.AttentionItem) bool { return p.Bell })
	if p, at := r.now(); at != nil || p.Agent != nil || len(r.pushed()) > 0 {
		t.Fatalf("the bell only marks the tab: agent %v, Needs You %v, pushed %v", p.Agent, at, r.pushed())
	}
	call(t, r.c, &pb.ClientMessage{Msg: &pb.ClientMessage_Focus{Focus: &pb.Focus{PaneId: r.pane}}})
	r.waitFor("looked at", func(p *pb.Pane, _ *pb.AttentionItem) bool { return !p.Bell })
}

// An agent Hammock follows, and a program that reports its status, say what
// they have to that way: their notifications and bells are ignored.
func TestTerminalNotificationFromAgent(t *testing.T) {
	r := newNotifyRig(t, 0)
	r.run(`printf '\033]7501;state=working:app=brew\a'`)
	r.waitFor("a report", func(p *pb.Pane, _ *pb.AttentionItem) bool { return p.Agent.GetApp() == "brew" })
	r.ran(`printf '\033]9;Build done\a'`)
	if p, at := r.now(); at != nil || p.Agent.GetState() != pb.AgentState_AGENT_STATE_WORKING {
		t.Fatalf("a program that reports: agent %v, Needs You %v", p.Agent, at)
	}
	sendHook(t, r.dir, HookEvent{PaneID: r.pane, Harness: "claude", Payload: json.RawMessage(
		`{"hook_event_name":"UserPromptSubmit","session_id":"s1","prompt":"go on"}`)})
	r.ran(`sleep 1.1; printf '\a\033]9;Claude is waiting for your input\a'`)
	p, at := r.now()
	q := r.d.panes[r.pane]
	q.mu.Lock()
	recs := q.status.Records()
	q.mu.Unlock()
	if at != nil || p.Bell || p.Agent.GetHarness() != "claude" || slices.ContainsFunc(recs, func(x vt.StatusRecord) bool { return x.ID == vt.NotificationID }) {
		t.Fatalf("an agent with hooks: agent %v, bell %v, Needs You %v, records %+v", p.Agent, p.Bell, at, recs)
	}
}

// A flood raises one item every statusGap: the first, then the latest.
func TestTerminalNotificationFlood(t *testing.T) {
	r := newNotifyRig(t, 2*time.Second)
	start := time.Now()
	r.ran(`for i in {1..50}; do printf '\033]9;Step %d\a' $i; sleep 0.01; done`)
	r.waitFor("the last", func(_ *pb.Pane, at *pb.AttentionItem) bool { return at.GetSummary() == "Step 50" })
	if n, most := len(r.pushed()), 2+int(time.Since(start)/statusGap); n < 2 || n > most {
		t.Fatalf("pushed %d times, want 2 to %d", n, most)
	}
}

// A daemon restarted reads its holders' output again: what was said (and
// seen, or not) before isn't said twice, and what's unseen stays.
func TestTerminalNotificationNotReplayed(t *testing.T) {
	for _, c := range []struct {
		name  string
		saved bool // its screen was saved as it stopped, and it reads on from there
		seen  bool
	}{{"after a clean stop", true, true}, {"after a crash", false, true}, {"unseen, after a crash", false, false}} {
		t.Run(c.name, func(t *testing.T) {
			r := newNotifyRig(t, 0)
			r.ran(`sleep 1.1; printf '\a\033]9;Build done\a'`)
			if p, at := r.now(); at == nil || !p.Bell {
				t.Fatalf("before: bell %v, Needs You %v", p.Bell, at)
			}
			if c.seen {
				call(t, r.c, &pb.ClientMessage{Msg: &pb.ClientMessage_Focus{Focus: &pb.Focus{PaneId: r.pane}}})
				r.waitFor("seen", func(p *pb.Pane, at *pb.AttentionItem) bool { return at == nil && !p.Bell })
			}
			told := len(r.pushed())
			r.c.Close()
			r.d.Shutdown()
			if !c.saved {
				for _, ext := range []string{"", ".offset"} {
					_ = os.Remove(r.d.panes[r.pane].snapshotPath() + ext)
				}
			}
			r.start()
			r.printed("the output from before") // (after a crash, replayed)
			if p, at := r.now(); (at == nil) != c.seen || c.seen && (p.Bell || p.Agent != nil) || len(r.pushed()) != told {
				t.Fatalf("restarted: agent %v, bell %v, Needs You %v, pushed %v", p.Agent, p.Bell, at, r.pushed())
			}
			call(t, r.c, &pb.ClientMessage{Msg: &pb.ClientMessage_AttachPane{AttachPane: &pb.AttachPane{PaneId: r.pane}}})
			r.run(`printf '\033]9;Tests done\a'`)
			r.waitFor("news", func(_ *pb.Pane, at *pb.AttentionItem) bool { return at.GetSummary() == "Tests done" })
		})
	}
}

func TestCleanNotification(t *testing.T) {
	for _, c := range []struct {
		name string
		in   vt.Notification
		want string // "title|body", "" for nothing
	}{
		{"as sent", vt.Notification{Title: "Tests", Body: "2 failed"}, "Tests|2 failed"},
		{"only a title", vt.Notification{Title: "Done"}, "|Done"},
		{"controls and line breaks", vt.Notification{Body: "a\x1b[31mb\nc\u0085d\x00"}, "|a [31mb c d"},
		{"text direction and zero width", vt.Notification{Body: "a\u202eb\u200bc"}, "|abc"},
		{"not UTF-8", vt.Notification{Body: "caf\xe9 done"}, "|caf done"},
		{"nothing to read", vt.Notification{Title: " \u200b", Body: "\t\n"}, ""},
	} {
		n, ok := cleanNotification(c.in)
		got := n.Title + "|" + n.Body
		if ok != (c.want != "") || ok && got != c.want {
			t.Errorf("%s: %q (%v), want %q", c.name, got, ok, c.want)
		}
	}
	long := strings.Repeat("é", 10_000)
	n, _ := cleanNotification(vt.Notification{Title: long, Body: long})
	if len([]rune(n.Title)) != noteTitleMax || len([]rune(n.Body)) != noteBodyMax || !strings.HasSuffix(n.Body, "…") {
		t.Errorf("cut to %d and %d characters", len([]rune(n.Title)), len([]rune(n.Body)))
	}
}
