package daemon

import (
	"bufio"
	"cmp"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/homegrownsw/hammock/internal/agents"
	"github.com/homegrownsw/hammock/internal/agentview"
	"github.com/homegrownsw/hammock/internal/procinfo"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// HookEvent is what `hmk hook` sends to the daemon's hook socket: one JSON
// object per connection.
type HookEvent struct {
	PaneID  string          `json:"pane_id"`
	Harness string          `json:"harness"` // an agents.Agent's ID: "claude", "codex"…
	Event   string          `json:"event"`   // optional override of the payload's event name
	Payload json.RawMessage `json:"payload"`

	from []int // the sender and its ancestors, nearest first (agentexit.go)
	// parsed: the event as read already (a StopFailure read from Codex's
	// session file, limitresume.go), in place of Payload.
	parsed *agents.Hook
	// wrappedUp: a Stop whose turn ended early at the usage limit
	// (stoppedAtLimit, limitresume.go).
	wrappedUp bool
}

// agentHub tracks agent state from hook events and maintains the attention queue.
type agentHub struct {
	d *Daemon

	mu     sync.Mutex // listen runs from Serve, close from shutdown, which can come first (#61)
	ln     net.Listener
	closed bool
}

func newAgentHub(d *Daemon) *agentHub { return &agentHub{d: d} }

func (h *agentHub) listen(path string) error {
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return err
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		ln.Close()
		return nil
	}
	h.ln = ln
	h.mu.Unlock()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go h.serve(c)
		}
	}()
	return nil
}

func (h *agentHub) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	if h.ln != nil {
		h.ln.Close()
	}
}

func (h *agentHub) serve(c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	var ev HookEvent
	if err := json.NewDecoder(bufio.NewReader(c)).Decode(&ev); err != nil {
		c.Write([]byte("error: " + err.Error() + "\n"))
		return
	}
	// The event is for the pane the sender runs in, whatever it says.
	pane := hookPane(h.d, c, ev.PaneID)
	if pane == "" {
		c.Write([]byte("error: " + errNoPaneCaller.Error() + "\n"))
		return
	}
	ev.PaneID = pane
	// An agent run by the pane's agent (a headless `claude -p` from a
	// script, say) sends hooks too, but the pane is the outer one's: its
	// session would take over the agent view.
	if nestedAgent(peerPID(c), h.d.panePIDs()) {
		c.Write([]byte("ok\n"))
		return
	}
	learnTranscriptRoots(procinfo.Env(peerPID(c)))
	ev.from = procAncestors(peerPID(c))
	var again bool
	ev.wrappedUp, again = stoppedAtLimit(ev)
	h.d.mu.Lock()
	h.handle(ev)
	if again {
		h.d.lookAgainForLimit(ev)
	}
	h.d.mu.Unlock()
	c.Write([]byte("ok\n"))
}

// hookPane is the pane a hook event's sender runs in ("" when it isn't in
// one); claimed is the pane it says. A seam for tests, whose hooks come from
// outside any pane.
var hookPane = func(d *Daemon, c net.Conn, claimed string) string {
	pane, _ := d.paneOfProcessClaiming(peerPID(c), claimed)
	return pane
}

// nestedAgent reports whether pid runs under two agent harnesses between it
// and its pane's process (panes maps those processes): an agent started by
// another agent.
func nestedAgent(pid int, panes map[int]string) bool {
	agents := 0
	for i := 0; i < 64 && pid > 1; i++ {
		if isAgentProcess(pid) {
			if agents++; agents > 1 {
				return true
			}
		}
		if _, ok := panes[pid]; ok {
			break
		}
		next, err := procinfo.Parent(pid)
		if err != nil || next == pid {
			break
		}
		pid = next
	}
	return false
}

// classify maps a hook event to an agent state. ok=false means "no change".
func classify(p agents.Hook) (state pb.AgentState, summary string, ok bool) {
	switch event := p.Event; event {
	case "SessionStart":
		// Fired once the agent is at its prompt, ready for input.
		return pb.AgentState_AGENT_STATE_IDLE, "", true
	case "UserPromptSubmit":
		// /rename runs in place: no turn starts, so no Stop would follow.
		if f := strings.Fields(p.Prompt); len(f) > 0 && (f[0] == "/rename" || f[0] == "/name") {
			return 0, "", false
		}
		// A background task woke it: its words, not the tags.
		if n, ok := agentview.ReadTaskNotice(p.Prompt); ok {
			return pb.AgentState_AGENT_STATE_WORKING, firstLine(cmp.Or(n.Summary, "Background task")), true
		}
		return pb.AgentState_AGENT_STATE_WORKING, firstLine(p.Prompt), true
	case "PreToolUse", "PostToolUse":
		// Claude's question tool waits for you as soon as it starts.
		if event == "PreToolUse" && p.ToolName == "AskUserQuestion" {
			return pb.AgentState_AGENT_STATE_NEEDS_INPUT, "", true
		}
		return pb.AgentState_AGENT_STATE_WORKING, toolSummary(p), true
	case "PermissionRequest", "approval-requested":
		return pb.AgentState_AGENT_STATE_NEEDS_INPUT, needsSummary(p), true
	case "Notification":
		// Claude sends Notification both for permission prompts and for
		// "waiting for your input" after going idle.
		msg := strings.ToLower(p.Message)
		if p.NotificationType == "permission_prompt" || strings.Contains(msg, "permission") {
			return pb.AgentState_AGENT_STATE_NEEDS_INPUT, needsSummary(p), true
		}
		if p.NotificationType == "idle_prompt" || strings.Contains(msg, "waiting for your input") {
			return pb.AgentState_AGENT_STATE_IDLE, "", true
		}
		return 0, "", false
	case "Stop", "agent-turn-complete":
		return pb.AgentState_AGENT_STATE_IDLE, replyPreview(p.LastMessage), true
	case "StopFailure":
		// An API error ended the turn (Claude's "API Error: …" line, which
		// is its last message). The agent is back at its prompt, but the
		// work didn't finish.
		return pb.AgentState_AGENT_STATE_ERRORED, firstLine(cmp.Or(p.LastMessage, p.ErrorDetails, apiErrorSummary(p.Error))), true
	case "SessionEnd":
		return pb.AgentState_AGENT_STATE_EXITED, "", true
	}
	return 0, "", false
}

// apiErrorSummary words a StopFailure's error type, for when it came
// without a message.
func apiErrorSummary(kind string) string {
	switch kind {
	case "rate_limit":
		return "Hit a rate limit"
	case "overloaded":
		return "API overloaded"
	case "authentication_failed", "oauth_org_not_allowed", "cloud_credential_error":
		return "API authentication failed"
	case "billing_error":
		return "API billing error"
	case "max_output_tokens":
		return "Ran out of output tokens"
	}
	return "API error"
}

func toolSummary(p agents.Hook) string {
	var in struct {
		Command     string `json:"command"`
		FilePath    string `json:"file_path"`
		Description string `json:"description"`
	}
	_ = json.Unmarshal(p.ToolInput, &in)
	switch {
	case in.Command != "":
		return p.ToolName + ": " + firstLineMore(in.Command)
	case in.FilePath != "":
		return p.ToolName + ": " + in.FilePath
	}
	return p.ToolName
}

func needsSummary(p agents.Hook) string {
	if p.Message != "" {
		return firstLineMore(p.Message)
	}
	if p.ToolName != "" {
		return "Allow " + toolSummary(p) + "?"
	}
	return "Waiting for you"
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	// Long enough for a two-line preview on the phone; cut on a rune.
	if r := []rune(s); len(r) > 240 {
		s = string(r[:237]) + "…"
	}
	return s
}

// firstLineMore is firstLine, saying how many lines it leaves out (a
// command's, which would otherwise read as only its first): "cd x (+2 more
// lines)".
func firstLineMore(s string) string {
	s = strings.TrimSpace(s)
	more := 0
	if _, rest, ok := strings.Cut(s, "\n"); ok {
		more = len(strings.Split(rest, "\n"))
	}
	switch more {
	case 0:
		return firstLine(s)
	case 1:
		return firstLine(s) + " (+1 more line)"
	}
	return fmt.Sprintf("%s (+%d more lines)", firstLine(s), more)
}

// handle applies a hook event. Callers hold d.mu.
func (h *agentHub) handle(ev HookEvent) {
	p, ok := h.d.panes[ev.PaneID]
	if !ok || p.isAsleep() {
		// Asleep: its agent's last words as it was ended (SessionEnd)
		// don't end it here (sleep.go).
		return
	}
	noteAgentProc(p, ev.from) // whose ending, unannounced, ends it (agentexit.go)
	harness := ev.Harness
	if harness == "" {
		harness = p.snapshotInfo().Agent.GetHarness()
	}
	payload := agents.Get(harness).ReadHook(ev.Event, ev.Payload)
	if ev.parsed != nil {
		payload = *ev.parsed
	}
	event := payload.Event
	state, summary, ok := classify(payload)
	if !ok {
		return
	}
	// An agent waiting out its usage limit stays waiting through Claude's
	// "waiting for your input" and its session starting again
	// (limitresume.go), though its hook still counts as it saying
	// something.
	p.mu.Lock()
	if p.keepWaitingLocked(event, state, payload.SessionID) {
		p.hookAt = time.Now()
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	// A subagent's hook: its work goes on beside the agent's turn, and after
	// it in the background, so it doesn't make the agent working (nor is a
	// message sent to it, in the terminal, the agent's turn). It can still
	// ask for you, and its tool going ahead ends that.
	sub := payload.AgentID != ""
	if sub && event != "PreToolUse" && event != "PostToolUse" && event != "Notification" && event != "PermissionRequest" {
		return
	}
	sid := payload.SessionID
	// Its usage limit: "continue" once it resets (limitresume.go).
	var limit *pb.LimitResume
	switch {
	case event == "StopFailure":
		limit = h.d.limitResumeFor(p, harness, payload, time.Now())
	case event == "Stop" && ev.wrappedUp:
		// It finished tidily, but only because its limit was reached: it's
		// stopped there as an error would have (not, with the setting off).
		if limit = h.d.limitResumeAt(p, harness, agents.Limit{}, time.Now()); limit != nil {
			state = pb.AgentState_AGENT_STATE_ERRORED
		}
	}
	// Its web link (Remote Control), looked for as a turn starts and ends:
	// it comes and goes with Remote Control, which isn't a hook event.
	var link string
	findLink := event == "SessionStart" || event == "UserPromptSubmit" || event == "Stop"
	if findLink {
		id := sid
		if id == "" {
			id = p.snapshotInfo().Agent.GetSessionId()
		}
		if ag := agents.Get(harness); ag != nil && ag.SessionURL != nil {
			link = ag.SessionURL(id)
		}
	}

	p.mu.Lock()
	before := proto.CloneOf(p.info.Agent) // (all of the pane's info a hook changes)
	p.hookAt = time.Now()
	// Compacting starts the session again, in the middle of a turn when it's
	// automatic: the agent carries on, and its Stop says when it's done.
	compacted := event == "SessionStart" && payload.Source == "compact"
	if compacted && before.GetState() == pb.AgentState_AGENT_STATE_WORKING {
		state = pb.AgentState_AGENT_STATE_WORKING
	}
	// A Monitor's events wake an idle agent for a turn each (its
	// UserPromptSubmit's prompt is the <task-notification>), every few
	// seconds if it's noisy: those turns finishing isn't news. The task
	// ending (its notification has a status) is, and so is the agent
	// stopping it (TaskStop), which sends no notification of its own.
	switch {
	case event == "UserPromptSubmit":
		n, ok := agentview.ReadTaskNotice(payload.Prompt)
		p.progressTurn = ok && !n.Ended()
	case event == "SessionStart" && !compacted, event == "PreToolUse" && payload.ToolName == "TaskStop":
		p.progressTurn = false
	}
	progress := p.progressTurn
	// What it's doing now, for a phone's Live Activity (live.go): its
	// tool, while one runs; nothing between turns.
	switch {
	case sub:
	case event == "PreToolUse" && payload.ToolName != "AskUserQuestion":
		p.doing = liveDoing(payload.ToolName, payload.ToolInput)
	case event == "UserPromptSubmit" || event == "Stop" || event == "StopFailure" || event == "SessionStart" || event == "SessionEnd":
		p.doing = ""
	}
	switch {
	case sub:
	case event == "Stop" || event == "agent-turn-complete":
		p.reply = replyMore(payload.LastMessage)
	case event == "UserPromptSubmit" || event == "StopFailure" || event == "SessionStart" || event == "SessionEnd":
		p.reply = ""
	}
	switch {
	case (event == "PreToolUse" || event == "PermissionRequest") && payload.ToolName != "" && payload.ToolName != "AskUserQuestion":
		var in map[string]any
		_ = json.Unmarshal(payload.ToolInput, &in)
		p.pendingTool = toolRule(payload.ToolName, in)
	case sub:
		// (Its tool done isn't the agent's.)
	case event == "PostToolUse" || event == "UserPromptSubmit" || event == "Stop":
		p.pendingTool, p.askedFor, p.askedRule = "", "", "" // done with, or never asked about
	}
	if event == "Notification" && payload.NotificationType == "permission_prompt" || event == "Notification" && strings.Contains(strings.ToLower(payload.Message), "permission") {
		p.askedFor, p.askedRule = payload.Message, p.pendingTool
	}
	// Claude's question tool, in full, for the agent view's prompt (the
	// screen cuts it to the terminal's width).
	switch {
	case sub:
	case event == "PreToolUse" && payload.ToolName == "AskUserQuestion":
		p.asking = &pb.AgentBlock{Id: "asking", Kind: pb.AgentBlock_KIND_QUESTION, Pending: true, Questions: agentview.Questions(payload.ToolInput)}
	case event == "PostToolUse" || event == "UserPromptSubmit" || event == "Stop" || event == "StopFailure":
		p.asking = nil
	}
	if q := p.asking; q != nil && state == pb.AgentState_AGENT_STATE_NEEDS_INPUT && len(q.Questions) > 0 {
		summary = firstLine(q.Questions[0].Question)
	}
	a := p.info.Agent
	if a == nil {
		a = &pb.Agent{}
		p.info.Agent = a
	}
	answered := false // a subagent's question, answered
	if sub && state == pb.AgentState_AGENT_STATE_WORKING {
		if a.State != pb.AgentState_AGENT_STATE_NEEDS_INPUT || p.asking != nil {
			p.mu.Unlock()
			return
		}
		answered = true
		state, summary = pb.AgentState_AGENT_STATE_IDLE, p.beforeAsk.summary
		if p.beforeAsk.state == pb.AgentState_AGENT_STATE_WORKING {
			state = pb.AgentState_AGENT_STATE_WORKING
		}
	}
	if state == pb.AgentState_AGENT_STATE_NEEDS_INPUT && a.State != state {
		p.beforeAsk.state, p.beforeAsk.summary = a.State, a.Summary
	}
	// Its hooks tell from now on: what it reports (OSC 7501) is only kept.
	a.Heuristic, a.Reported, a.Progress = false, false, nil
	if ev.Harness != "" {
		a.Harness = ev.Harness
	}
	if sid != "" {
		if sid != a.SessionId {
			// A new session (/clear, or another started here): the old one's
			// file isn't its (its own may not be written yet).
			a.TranscriptPath, a.SessionUrl = "", ""
		}
		a.SessionId = sid
	}
	if findLink {
		a.SessionUrl = link
	}
	if t := safeTranscriptOf(a.Harness, payload.TranscriptPath); t != "" {
		a.TranscriptPath = t
	}
	prev := a.State
	_, waiting := h.d.attention["at_"+p.id] // an earlier finish, not yet seen
	// Back from a progress turn: nothing new to see, unless you still haven't
	// seen what came before it.
	quiet := progress && state == pb.AgentState_AGENT_STATE_IDLE
	if a.State != state {
		a.State = state
		a.StateSinceUnixMs = time.Now().UnixMilli()
		// Only finishing work needs acknowledging; a fresh session at its prompt doesn't.
		a.Seen = state == pb.AgentState_AGENT_STATE_IDLE && (prev != pb.AgentState_AGENT_STATE_WORKING || h.d.watched(p.id) || quiet && !waiting)
	}
	// Its usage limit (limitresume.go): seen as it stops (on screen in
	// front), it's a calm wait at once, not in Needs You.
	limitSeen := false
	switch {
	case event == "StopFailure" || limit != nil:
		a.LimitResume = limit
		if limit != nil {
			p.limitHitLocked(a.StateSinceUnixMs)
			if h.d.watched(p.id) {
				a.Seen, limitSeen = true, true
			}
		}
	case a.State != pb.AgentState_AGENT_STATE_ERRORED:
		a.LimitResume = nil
	}
	if (event == "Stop" || event == "agent-turn-complete") && limit == nil {
		p.limit.tries = 0 // it got through
	}
	seen := a.Seen
	if summary != "" || answered {
		a.Summary = summary
	}
	p.mu.Unlock()

	u := &pb.StateUpdate{}
	switch {
	case limitSeen:
		h.d.clearAttentionForPane(p.id, u)
	case state == pb.AgentState_AGENT_STATE_NEEDS_INPUT, state == pb.AgentState_AGENT_STATE_ERRORED,
		state == pb.AgentState_AGENT_STATE_IDLE && prev == pb.AgentState_AGENT_STATE_WORKING && !seen && !quiet:
		h.d.raiseAttention(p, state, summary, u)
	case (state == pb.AgentState_AGENT_STATE_WORKING || state == pb.AgentState_AGENT_STATE_STARTING) && !progress, answered:
		// (A progress turn leaves an earlier finish waiting for you.)
		h.d.clearAttentionForPane(p.id, u)
	}
	// Most hooks say what the last did (a tool's PostToolUse after its
	// PreToolUse): the pane is saved and sent only if it changed.
	if info := p.snapshotInfo(); !proto.Equal(info.Agent, before) {
		h.d.persist(h.d.store.PutPane(info))
		u.Panes = append(u.Panes, info)
	}
	if proto.Size(u) > 0 {
		h.d.publish(u)
	}
	if event == "Stop" || event == "agent-turn-complete" {
		h.d.scheduleTurnDone(p)
	}
	h.d.scheduleAgentChanged(p) // a scheduled run: started, waiting or done
	// A named tab names its session, again after each turn in case Claude
	// re-wrote an older name, and for a new session (/clear) in the tab.
	if event == "Stop" || event == "StopFailure" || event == "SessionStart" {
		if t := h.d.tabs[p.tabID()]; t != nil {
			h.d.nameSessions(t)
		}
	}
}

// paneExited marks an agent pane's process exit. Callers hold d.mu.
func (h *agentHub) paneExited(p *pane, status int32) {
	// What it reported it was doing ends with it; what it finished or
	// failed at stays, and says so rather than that it exited.
	h.d.statusEnded(p)
	p.mu.Lock()
	if a := p.info.Agent; a != nil && a.Reported && p.status.Len() > 0 {
		p.mu.Unlock()
		return
	}
	a := p.info.Agent
	if a == nil {
		p.mu.Unlock()
		return
	}
	state := pb.AgentState_AGENT_STATE_EXITED
	if status != 0 {
		state = pb.AgentState_AGENT_STATE_ERRORED
		a.Summary = fmt.Sprintf("exited with status %d", status)
	}
	a.State, a.StateSinceUnixMs, a.Seen = state, time.Now().UnixMilli(), false
	summary := a.Summary
	p.mu.Unlock()
	u := &pb.StateUpdate{Panes: []*pb.Pane{p.snapshotInfo()}}
	if state == pb.AgentState_AGENT_STATE_ERRORED {
		h.d.raiseAttention(p, state, summary, u)
	}
	h.d.publish(u)
	h.d.scheduleAgentChanged(p)
}

// pointerOnly reports whether input is nothing but mouse reports (SGR, urxvt
// or X10: clicks, the wheel, the pointer passing over a program that tracks
// motion) and focus reports. Selecting a pane, or scrolling it, isn't
// answering its agent: only keys (and pastes) are.
func pointerOnly(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	for len(b) > 0 {
		if len(b) < 3 || b[0] != 0x1b || b[1] != '[' {
			return false
		}
		switch c := b[2]; {
		case c == 'I' || c == 'O': // focus in, out
			b = b[3:]
		case c == 'M': // X10: three bytes of button and position
			if len(b) < 6 {
				return false
			}
			b = b[6:]
		default: // SGR (ESC [ < b ; x ; y M/m) or urxvt (ESC [ b ; x ; y M)
			i := 2
			if c == '<' {
				i++
			}
			fields, digits := 1, 0
			for ; i < len(b) && (b[i] >= '0' && b[i] <= '9' || b[i] == ';'); i++ {
				if b[i] == ';' {
					fields++
				} else {
					digits++
				}
			}
			if i == len(b) || fields != 3 || digits < 3 || !(b[i] == 'M' || c == '<' && b[i] == 'm') {
				return false
			}
			b = b[i+1:]
		}
	}
	return true
}

// userInput clears a pane's attention item when someone types into it, and
// takes an agent that was waiting for input back to working: answering a
// question or permission prompt sends no hook of its own (only tool events,
// which a hand-edited settings.json may not route to Hammock), so without this
// the pane would wait for the next prompt. Keys aren't always an answer,
// though (↑↓ through a menu, then leaving it): once they stop, a menu still
// on screen means it's still asking, and the agent stays waiting, in Needs
// You. Callers hold d.mu.
func (h *agentHub) userInput(p *pane) {
	// Typing in it takes over from waiting out its usage limit, even as
	// "continue" is being sent.
	h.d.dropLimitResume(p, limitTyped)
	p.mu.Lock()
	if a := p.info.Agent; a != nil && a.State == pb.AgentState_AGENT_STATE_NEEDS_INPUT {
		since := a.StateSinceUnixMs
		if p.answerCheck != nil {
			p.answerCheck.Stop()
		}
		p.answerCheck = time.AfterFunc(answerSettle, func() { h.answered(p, since) })
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	u := &pb.StateUpdate{}
	h.d.clearAttentionForPane(p.id, u)
	if len(u.ClearedAttentionIds) > 0 {
		h.d.publish(u)
	}
}

// answerSettle is how long after the last key into a waiting agent's pane
// its screen is read for the prompt: long enough for it to redraw.
var answerSettle = 400 * time.Millisecond

// answered takes an agent that was waiting (since since) back to working,
// and its Needs You item away, unless its menu is still on screen.
func (h *agentHub) answered(p *pane, since int64) {
	asking := p.menuShowing(p.text(false))
	h.d.mu.Lock()
	defer h.d.mu.Unlock()
	p.mu.Lock()
	a := p.info.Agent
	if asking || a == nil || a.State != pb.AgentState_AGENT_STATE_NEEDS_INPUT || a.StateSinceUnixMs != since {
		p.mu.Unlock()
		return // still asking, or moved on (a hook) since
	}
	a.State, a.StateSinceUnixMs, a.Summary = pb.AgentState_AGENT_STATE_WORKING, time.Now().UnixMilli(), ""
	p.mu.Unlock()
	u := &pb.StateUpdate{}
	h.d.clearAttentionForPane(p.id, u)
	info := p.snapshotInfo()
	h.d.persist(h.d.store.PutPane(info))
	u.Panes = append(u.Panes, info)
	h.d.publish(u)
}

// escWatch is what interrupted needs from the moment Esc goes into a pane,
// before the agent can redraw.
type escWatch struct {
	ag *agents.Agent
	// shown: its spinner, or the question or permission menu it was
	// waiting on, was on screen (Screen.SpinnerStops). Gone, with nothing
	// in its place, it stopped.
	shown bool
	at    time.Time // a hook after this: it carried on, or finished, itself
}

// watchEsc is read as Esc goes into p: nil unless p's agent is working (or,
// for Claude, waiting on a question or permission, which Esc declines,
// ending its turn) and says on screen when Esc stops it.
func (h *agentHub) watchEsc(p *pane) *escWatch {
	a := p.snapshotInfo().Agent
	ag := agents.Get(a.GetHarness())
	working := a.GetState() == pb.AgentState_AGENT_STATE_WORKING
	if ag == nil || ag.Screen.Interrupted == nil || !working && !(ag.Screen.SpinnerStops && a.GetState() == pb.AgentState_AGENT_STATE_NEEDS_INPUT) {
		return nil
	}
	w := &escWatch{ag: ag, at: time.Now()}
	if ag.Screen.SpinnerStops {
		text := p.text(false)
		w.shown = agentview.ReadScreen(text).Status != "" || !working && p.menuShowing(text)
	}
	return w
}

// interrupted watches an agent's pane after Esc (w, from watchEsc) went in:
// an interrupt sends no hook, so without this the pane would show working
// until the next prompt. Stopped is its spinner gone, with no menu in its
// place, and either its "Interrupted" line or the spinner or menu that was
// there as Esc went in gone for good: Claude stopped before it replied puts
// the message back in its prompt and prints nothing, and a declined
// question says only "User declined to answer questions". An Esc that only
// closed something (a completion menu, a question's notes) leaves the
// spinner or menu, and a hook after it means the agent moved on itself.
func (h *agentHub) interrupted(p *pane, w *escWatch) {
	if w == nil {
		return
	}
	go func() {
		gone := 0
		for range 20 {
			time.Sleep(150 * time.Millisecond)
			text := p.text(false)
			switch sc := agentview.ReadScreen(text); {
			case sc.Status != "" || p.menuShowing(text):
				gone = 0 // still working, or asking
				continue
			case slices.ContainsFunc(lastLines(text, 12), w.ag.Screen.Interrupted.MatchString):
			case w.shown:
				// Gone twice running: not a redraw between frames.
				if gone++; gone < 2 {
					continue
				}
			default:
				continue
			}
			h.d.mu.Lock()
			defer h.d.mu.Unlock()
			p.mu.Lock()
			a := p.info.Agent
			// Working, or still waiting (answered moves it back to working).
			if a == nil || a.State != pb.AgentState_AGENT_STATE_WORKING && a.State != pb.AgentState_AGENT_STATE_NEEDS_INPUT || p.hookAt.After(w.at) {
				p.mu.Unlock()
				return
			}
			// You stopped it, looking at it: nothing to acknowledge.
			a.State, a.StateSinceUnixMs, a.Summary, a.Seen = pb.AgentState_AGENT_STATE_IDLE, time.Now().UnixMilli(), "Interrupted", true
			p.mu.Unlock()
			u := &pb.StateUpdate{}
			h.d.clearAttentionForPane(p.id, u)
			info := p.snapshotInfo()
			h.d.persist(h.d.store.PutPane(info))
			u.Panes = append(u.Panes, info)
			h.d.publish(u)
			return
		}
	}()
}

// lastLines is the screen's last n lines with text, skipping blank ones:
// Claude's fullscreen mode pads its conversation down to the prompt with
// blank lines, so "Interrupted" can sit far above the bottom row.
func lastLines(screen string, n int) []string {
	var out []string
	lines := strings.Split(screen, "\n")
	for i := len(lines) - 1; i >= 0 && len(out) < n; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			out = append(out, lines[i])
		}
	}
	return out
}

// resumeCommand returns the command that resumes the pane's agent session
// after a reboot, or nil to just rerun the pane's command.
func (h *agentHub) resumeCommand(info *pb.Pane) []string {
	a := info.Agent
	if a == nil || a.SessionId == "" || a.State == pb.AgentState_AGENT_STATE_EXITED {
		return nil
	}
	ag := agents.Get(a.Harness)
	if ag == nil || ag.Resume == nil {
		return nil
	}
	return agentShellCommand(ag.ResumeWith(a.SessionId, h.d.agentArgs(info.Id)))
}

// agentArgsRecord is the store's kind for the command line a pane's agent
// was last seen running with (JSON, wrapperspb.StringValue), so it resumes
// with the same options after a reboot (agents.Agent.ResumeFlags).
const agentArgsRecord = "agentargs"

func (d *Daemon) saveAgentArgs(paneID string, argv []string) {
	if len(argv) == 0 {
		return
	}
	b, err := json.Marshal(argv)
	if err == nil {
		d.persist(d.store.PutRecord(agentArgsRecord, paneID, wrapperspb.String(string(b))))
	}
}

// agentArgs is the command line saveAgentArgs kept for the pane's agent.
func (d *Daemon) agentArgs(paneID string) []string {
	recs, err := d.store.Records(agentArgsRecord)
	if err != nil {
		return nil
	}
	var v wrapperspb.StringValue
	var argv []string
	if b, ok := recs[paneID]; !ok || proto.Unmarshal(b, &v) != nil || json.Unmarshal([]byte(v.GetValue()), &argv) != nil {
		return nil
	}
	return argv
}

// agentShellCommand is a pane's command that runs typed (a command line
// for the login shell) and then keeps a shell in the pane once it exits:
// the agent started as the pane's command, not typed into an interactive
// shell, where a control character in it would be a keystroke (^U, Return)
// and a line typed before the shell is ready goes through the terminal's
// line buffer (1024 bytes on macOS; the rest, Enter included, dropped).
// typed is quoted for a POSIX shell or fish (agents.Quote); with another
// login shell (csh, nu) /bin/sh runs it, then the login shell.
func agentShellCommand(typed string) []string {
	shell := loginShell()
	run := shell
	switch filepath.Base(shell) {
	case "sh", "bash", "zsh", "dash", "ksh", "mksh", "yash", "fish":
	default:
		run = "/bin/sh"
	}
	return []string{run, "-l", "-c", typed + "; exec " + shellQuote(shell) + " -l"}
}

// raiseAttention adds/replaces the pane's attention item. Callers hold d.mu.
func (d *Daemon) raiseAttention(p *pane, state pb.AgentState, summary string, u *pb.StateUpdate) {
	d.raiseAttentionAs(p, state, summary, false, false, u)
}

// raiseAttentionAs is raiseAttention, for an agent or (program) another
// program reporting its status (programstatus.go), which may say it asks
// (question). Callers hold d.mu.
func (d *Daemon) raiseAttentionAs(p *pane, state pb.AgentState, summary string, program, question bool, u *pb.StateUpdate) {
	// A scheduled run under way says it's done, or failed, itself (in the
	// schedule's words, as it asks: schedules.go); asking you still raises one.
	if state != pb.AgentState_AGENT_STATE_NEEDS_INPUT && d.scheduleRunActive(p) {
		return
	}
	item := &pb.AttentionItem{
		Id: "at_" + p.id, PaneId: p.id, State: state, Summary: summary,
		CreatedUnixMs: time.Now().UnixMilli(), Program: program,
		Question: question && state == pb.AgentState_AGENT_STATE_NEEDS_INPUT,
	}
	// Claude's question tool is open: it's asking, not after permission
	// (its own notification says "needs your permission to use AskUserQuestion").
	p.mu.Lock()
	if q := p.asking; q != nil && state == pb.AgentState_AGENT_STATE_NEEDS_INPUT {
		item.Question = true
		if len(q.Questions) > 0 && q.Questions[0].Question != "" {
			item.Summary = firstLine(q.Questions[0].Question)
		}
	}
	p.mu.Unlock()
	if item.State == pb.AgentState_AGENT_STATE_NEEDS_INPUT {
		setPrompt(item, agentview.ReadScreen(p.text(false)))
	}
	d.attention[item.Id] = item
	d.persist(d.store.PutRecord(attentionRecord, item.Id, item)) // still there after a restart
	u.Attention = append(u.Attention, proto.CloneOf(item))
	d.pushAttention(item)
	d.schedAgentEvent(p, item) // a scheduled task's agent trigger
	if item.State == pb.AgentState_AGENT_STATE_NEEDS_INPUT && item.PromptId == "" {
		go d.awaitPrompt(p, item)
	}
}

// promptDetailMax caps the text of a prompt a card carries.
const promptDetailMax = 16 << 10

// setPrompt gives a waiting agent's item the prompt sc shows (which it is,
// and its whole text), reporting whether that changed it. No menu on
// screen leaves it as it was: the prompt may be redrawing.
func setPrompt(item *pb.AttentionItem, sc agentview.Screen) bool {
	if sc.Key == "" || sc.Key == item.PromptId {
		return false
	}
	detail := sc.Body
	if len(detail) > promptDetailMax {
		cut := strings.LastIndexByte(detail[:promptDetailMax], '\n')
		if cut < 0 {
			cut = promptDetailMax
		}
		detail = strings.ToValidUTF8(detail[:cut], "") + "\n…"
	}
	item.PromptId, item.Detail = sc.Key, detail
	return true
}

// refreshPrompt brings p's Needs You item up to date with the prompt its
// screen shows now, publishing it if that changed: a card always carries
// the prompt that Allow would answer. Callers hold d.mu.
func (d *Daemon) refreshPrompt(p *pane) {
	item := d.attention["at_"+p.id]
	if item == nil || item.State != pb.AgentState_AGENT_STATE_NEEDS_INPUT {
		return
	}
	if setPrompt(item, agentview.ReadScreen(p.text(false))) {
		d.persist(d.store.PutRecord(attentionRecord, item.Id, item))
		d.publish(&pb.StateUpdate{Attention: []*pb.AttentionItem{proto.CloneOf(item)}})
	}
}

// awaitPrompt reads p's screen for the prompt its agent's hook said was
// coming (a hook can come before the menu is drawn), until it's there, or
// item is no longer p's (the 2s poll keeps it up to date after that).
func (d *Daemon) awaitPrompt(p *pane, item *pb.AttentionItem) {
	for range 15 {
		time.Sleep(150 * time.Millisecond)
		d.mu.Lock()
		if d.attention[item.Id] != item {
			d.mu.Unlock()
			return
		}
		d.refreshPrompt(p)
		found := item.PromptId != ""
		d.mu.Unlock()
		if found {
			return
		}
	}
}

// reraisePrompt puts p's Needs You card back, as its screen shows the
// prompt now, after an Allow for another prompt was refused (the card was
// cleared as it was answered). No push: you're looking. Callers hold d.mu.
func (d *Daemon) reraisePrompt(p *pane) {
	a := p.snapshotInfo().Agent
	if a.GetState() != pb.AgentState_AGENT_STATE_NEEDS_INPUT {
		return
	}
	item := d.attention["at_"+p.id]
	if item == nil {
		item = &pb.AttentionItem{Id: "at_" + p.id, PaneId: p.id, State: a.State, Summary: a.Summary,
			CreatedUnixMs: time.Now().UnixMilli(), Program: a.Reported}
		d.attention[item.Id] = item
	}
	setPrompt(item, agentview.ReadScreen(p.text(false)))
	d.persist(d.store.PutRecord(attentionRecord, item.Id, item))
	d.publish(&pb.StateUpdate{Attention: []*pb.AttentionItem{proto.CloneOf(item)}})
}

// attentionRecord is the store's kind for an agent's Needs You item, kept
// so a restarted daemon still has it (restoreAttention).
const attentionRecord = "attention"

// clearAttentionForPane removes the pane's attention item, recording it in u.
// Callers hold d.mu.
func (d *Daemon) clearAttentionForPane(paneID string, u *pb.StateUpdate) {
	id := "at_" + paneID
	if _, ok := d.attention[id]; ok {
		d.forgetAttention(id)
		u.ClearedAttentionIds = append(u.ClearedAttentionIds, id)
	}
}

// clearAttention removes an attention item by id. Callers hold d.mu.
func (d *Daemon) clearAttention(id string) {
	if _, ok := d.attention[id]; ok {
		d.forgetAttention(id)
		d.publish(&pb.StateUpdate{ClearedAttentionIds: []string{id}})
	} else if l := d.routes[id]; l != nil && !l.online {
		// Another computer's (or a shared Group's host's), asleep or away.
		l.dismissOffline(id)
	}
}

// forgetAttention drops an item, and its record if it's an agent's.
// Callers hold d.mu.
func (d *Daemon) forgetAttention(id string) {
	delete(d.attention, id)
	if strings.HasPrefix(id, "at_") {
		d.persist(d.store.DeleteRecord(attentionRecord, id))
	}
}

// restoreAttention brings back, at startup, the Needs You items agents
// raised before the daemon stopped, as they were (not pushed again): those
// whose pane is still here with its agent in the state the item is about.
// A question can't be waiting in a pane whose program has ended. Callers
// hold d.mu.
func (d *Daemon) restoreAttention() {
	recs, err := d.store.Records(attentionRecord)
	if err != nil {
		d.log.Warn("couldn't load Needs You", "err", err)
		return
	}
	for id, b := range recs {
		item := &pb.AttentionItem{}
		keep := proto.Unmarshal(b, item) == nil && item.Id == id
		if p := d.panes[item.PaneId]; keep && p != nil && id == "at_"+p.id {
			info := p.snapshotInfo()
			keep = info.Agent.GetState() == item.State &&
				!(item.State == pb.AgentState_AGENT_STATE_NEEDS_INPUT && info.Exited)
		} else {
			keep = false
		}
		if !keep {
			d.persist(d.store.DeleteRecord(attentionRecord, id))
			continue
		}
		d.attention[id] = item
	}
}

func shellQuote(s string) string { return agents.Quote(s) }

func hostname() (string, error) { return os.Hostname() }

// watched reports whether a foreground client is showing the pane, so an
// agent finishing in front of the user is already seen. Callers hold d.mu.
func (d *Daemon) watched(paneID string) bool {
	for c := range d.conns {
		if c.peer != "" && !d.isLinked(c.peer) {
			continue // a guest looking at it isn't you looking
		}
		// On screen in a client that's in front, or the pane it has focused:
		// a linked computer's presence names only that.
		if c.presence != nil && c.presence.Foreground &&
			(slices.Contains(c.presence.VisiblePaneIds, paneID) || c.presence.FocusedPaneId == paneID) {
			return true
		}
	}
	return false
}
