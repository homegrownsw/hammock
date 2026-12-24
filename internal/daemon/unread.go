package daemon

// Marking an agent as seen or unseen without going to its pane, and Remind
// Me: putting it away until a time you choose (MarkAgent, people only).
//
// Seen is what looking at the pane does (agentSeen, which focusPane uses
// too). Not seen puts a finished agent back in Finished, or a failure or a
// question back in Needs You, quietly: no notification, no automation set
// off. It holds against typing in the pane and a program's reports there
// until you next come to it; the apps don't say you have (Focus) until you
// leave it and come back.
//
// A reminder is kept with the agent (Agent.reminder, saved with its pane),
// so it outlives the daemon, and holds only while the agent is in the state
// it was set on: working, asking or failing, it has moved on, and the
// reminder goes (liveReminder). Its session only being resumed (after a
// restart of the computer, or sleep) isn't moving on, nor is a background
// task's progress turn (carryReminder). Times are the wall clock's, looked
// at every couple of seconds, so one that passed while the computer slept
// comes as it wakes.

import (
	"errors"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/homegrownsw/hammock/internal/agentview"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// canPutBack: an agent in state has something to go back in Finished or
// Needs You, or to be reminded of.
func canPutBack(state pb.AgentState) bool {
	return state == pb.AgentState_AGENT_STATE_IDLE || state == pb.AgentState_AGENT_STATE_NEEDS_INPUT || state == pb.AgentState_AGENT_STATE_ERRORED
}

// markAgent is MarkAgent. Callers hold d.mu.
func (d *Daemon) markAgent(m *pb.MarkAgent) error {
	p := d.panes[m.PaneId]
	if p == nil {
		return errors.New("no such pane")
	}
	p.mu.Lock()
	a := proto.CloneOf(p.info.Agent)
	exited := p.info.Exited
	p.mu.Unlock()
	if a == nil {
		return errors.New("there's no agent in that pane")
	}
	remind := m.RemindAtUnixMs != 0
	if remind || !m.Seen {
		if !canPutBack(a.State) || a.State == pb.AgentState_AGENT_STATE_NEEDS_INPUT && exited {
			return errors.New("the agent isn't finished or waiting for you")
		}
		if remind && m.RemindAtUnixMs <= time.Now().UnixMilli() {
			return errors.New("that time has passed")
		}
	}
	u := &pb.StateUpdate{}
	switch {
	case remind:
		r := &pb.AgentReminder{AtUnixMs: m.RemindAtUnixMs, Summary: a.Summary}
		if at := d.attention["at_"+p.id]; at != nil {
			r.Summary, r.Question = at.Summary, at.Question
		} else if was := liveReminder(a); was != nil {
			r.Summary, r.Question = was.Summary, was.Question // a new time for it
		}
		set := func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			if a := p.info.Agent; a != nil {
				r.State, r.StateSinceUnixMs, a.Reminder = a.State, a.StateSinceUnixMs, r
			}
		}
		set() // (a program's report is kept for it: statusSeen)
		d.agentSeen(p, u)
		d.clearAttentionForPane(p.id, u)
		set() // a report seen starts its state anew (syncStatus)
	case m.Seen:
		p.mu.Lock()
		p.info.Agent.Reminder = nil
		p.mu.Unlock()
		d.agentSeen(p, u)
		if a.State == pb.AgentState_AGENT_STATE_ERRORED {
			d.clearAttentionForPane(p.id, u)
		}
	default:
		p.mu.Lock()
		p.info.Agent.Reminder = nil
		p.mu.Unlock()
		d.agentUnseen(p)
		if at := d.attention["at_"+p.id]; at == nil {
			d.putBack(p, nil, u)
		} else if !at.Reminder { // (said again if it was put back already: a guest may have it hidden, seenHere)
			at.PutBack = true
			d.persist(d.store.PutRecord(attentionRecord, at.Id, at))
			u.Attention = append(u.Attention, proto.CloneOf(at))
		}
	}
	d.publishPane(p, u)
	return nil
}

// agentSeen acknowledges what p's agent finished: the checkmark and its
// "finished" item in Needs You go away. So does what a program reported it
// finished, or failed at, and the error of an agent stopped at its usage
// limit, waiting calmly now (limitresume.go). Reports whether the pane
// changed, for the caller to publish with u. Callers hold d.mu.
func (d *Daemon) agentSeen(p *pane, u *pb.StateUpdate) bool {
	d.statusSeen(p)
	p.mu.Lock()
	a := p.info.Agent
	ack := a != nil && !a.Seen && a.State == pb.AgentState_AGENT_STATE_IDLE
	if ack {
		a.Seen = true
	}
	p.mu.Unlock()
	if d.seeLimitWait(p, u) {
		ack = true
	}
	if at := d.attention["at_"+p.id]; ack && at != nil && at.State == pb.AgentState_AGENT_STATE_IDLE {
		d.clearAttentionForPane(p.id, u)
	}
	return ack
}

// agentUnseen is agentSeen undone: what p's agent finished is unseen again,
// until you next come to the pane. Callers hold d.mu.
func (d *Daemon) agentUnseen(p *pane) {
	p.mu.Lock()
	defer p.mu.Unlock()
	a := p.info.Agent
	if a == nil {
		return
	}
	if a.Reported && p.status.Unseen() {
		top, _ := p.status.Top()
		a.State, _, a.Summary = statusAgentState(top, false)
		a.Records = statusProto(p.status.Records())
	}
	a.Seen = false
}

// keptUnread: you marked p's agent as unread, or were reminded of it, and
// haven't been to it since, nor has it moved on. Callers hold d.mu.
func (d *Daemon) keptUnread(p *pane) bool {
	at := d.attention["at_"+p.id]
	return at != nil && (at.PutBack || at.Reminder)
}

// putBack raises p's Needs You item again as its agent is now: quietly, as
// you asked for it, or (r) as the reminder you set. Unlike raiseAttention,
// it's nothing new to automations. Callers hold d.mu.
func (d *Daemon) putBack(p *pane, r *pb.AgentReminder, u *pb.StateUpdate) {
	p.mu.Lock()
	a := p.info.Agent
	item := &pb.AttentionItem{Id: "at_" + p.id, PaneId: p.id, State: a.State, Summary: a.Summary, CreatedUnixMs: a.StateSinceUnixMs,
		Program: a.Reported && a.Harness == "", PutBack: r == nil}
	if r != nil {
		item.Reminder, item.Summary, item.Question, item.CreatedUnixMs = true, r.Summary, r.Question, time.Now().UnixMilli()
	}
	if q := p.asking; q != nil && a.State == pb.AgentState_AGENT_STATE_NEEDS_INPUT {
		item.Question = true
	}
	p.mu.Unlock()
	needs := item.State == pb.AgentState_AGENT_STATE_NEEDS_INPUT
	if needs {
		setPrompt(item, agentview.ReadScreen(p.text(false)))
	}
	d.attention[item.Id] = item
	d.persist(d.store.PutRecord(attentionRecord, item.Id, item))
	u.Attention = append(u.Attention, proto.CloneOf(item))
	if r != nil {
		d.pushAttention(item)
	}
	if needs && item.PromptId == "" {
		go d.awaitPrompt(p, item)
	}
}

// remindDue brings back the agents whose reminders' time has come. One
// whose session is being resumed waits until it has been. Callers hold d.mu.
func (d *Daemon) remindDue(now time.Time) {
	for _, p := range d.panes {
		p.mu.Lock()
		r := liveReminder(p.info.Agent)
		due := r != nil && now.UnixMilli() >= r.AtUnixMs && p.info.Agent.State == r.State
		if due {
			p.info.Agent.Reminder = nil
		}
		p.mu.Unlock()
		if !due {
			continue
		}
		d.agentUnseen(p)
		u := &pb.StateUpdate{}
		d.putBack(p, r, u)
		d.publishPane(p, u)
	}
}

// remindSettle is how long after the daemon starts a reminder whose time
// has passed waits: the apps have connected by then, and tell you of it.
const remindSettle = 10 * time.Second

// liveReminder is a's reminder, nil once it has moved on.
func liveReminder(a *pb.Agent) *pb.AgentReminder {
	if r := a.GetReminder(); r != nil && r.StateSinceUnixMs == a.StateSinceUnixMs {
		return r
	}
	return nil
}

// carryReminder keeps the reminder of an agent that finished, or failed,
// through a change of its state that isn't it moving on: same says whether
// it's one. (A question is gone with the process that asked it.) Call what
// it returns once a's state is changed.
func carryReminder(a *pb.Agent, same bool) func() {
	r := liveReminder(a)
	if !same || r == nil || r.State == pb.AgentState_AGENT_STATE_NEEDS_INPUT {
		return func() {}
	}
	return func() {
		r.StateSinceUnixMs = a.StateSinceUnixMs
		if a.State == pb.AgentState_AGENT_STATE_IDLE {
			r.State = a.State // one that failed rests, resumed
		}
	}
}
