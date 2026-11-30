package daemon

// Restart Agent (RestartAgent): a pane's agent process ends and a new one
// resumes its session, with the options it was started with, in the same
// pane, as putting it to sleep and waking it would (sleep.go), without the
// apps seeing it asleep. It's for what an agent only takes in when it
// starts: an MCP server added since, a new hmk, changed settings or
// environment, an update to the agent itself.
//
// A person restarts an agent at rest. An agent restarts itself (the
// restart_agent tool, hmk restart in its own pane) once its turn ends
// (after_turn): the restart is checked when asked, then waits until its
// agent is at rest, so its transcript has the tool's answer before it's
// resumed. It may do that once until someone types in its pane, so it
// can't restart itself over and over.
//
// A message, if one's given, is sent to the agent once it's at its prompt
// (what it was doing, so it carries on), unless something's in its input
// box then: typed and not sent before, which is typed in again, or typed
// while it restarted.

import (
	"errors"
	"math"
	"time"

	"github.com/homegrownsw/hammock/internal/agentview"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// dueRestart is a restart asked for at the end of a pane's turn.
type dueRestart struct {
	message, actor string
	at             time.Time
	self           bool // its own agent asked
}

// restartDueWait is how long a restart asked for at the end of a turn
// waits for its agent to rest (its turn, commands or subagents to end)
// before it's dropped.
var restartDueWait = 10 * time.Minute

// restartAgent is RestartAgent. It runs without d.mu held.
func (d *Daemon) restartAgent(c *conn, m *pb.RestartAgent) error {
	d.mu.Lock()
	p := d.panes[m.PaneId]
	actor := c.auditActor()
	d.mu.Unlock()
	if p == nil {
		return errors.New("no such pane")
	}
	// The agent itself (the restart_agent tool, or hmk in its pane), not a
	// person running hmk in a shell.
	self := inputSourceOf(c).kind == "agent"

	p.mu.Lock()
	why := p.whyNotRestLocked(m.AfterTurn)
	switch {
	case why != "":
	case p.restarting || p.restartDue != nil:
		why = "it's restarting already"
	case self && p.selfRestart:
		why = "it restarted itself already: it can again once someone has typed in its pane"
	}
	if why != "" {
		p.mu.Unlock()
		return errors.New("its agent can't restart now: " + why)
	}
	if self {
		p.selfRestart = true
	}
	if m.AfterTurn {
		p.restartDue = &dueRestart{message: m.Message, actor: actor, at: time.Now(), self: self}
		p.mu.Unlock()
		d.log.Info("an agent will restart when its turn ends", "pane", p.id, "by", actor)
		return nil
	}
	p.restarting = true
	p.mu.Unlock()
	return d.restartNow(p, actor, m.Message, self)
}

// restartDueAgents restarts the agents whose restart waits for the end of
// their turn, now at rest. Callers hold d.mu (pollCwds' ticks).
func (d *Daemon) restartDueAgents() {
	for _, p := range d.panes {
		p.mu.Lock()
		r := p.restartDue
		if r == nil {
			p.mu.Unlock()
			continue
		}
		if p.whyNotRestLocked(false) == "" {
			p.restartDue, p.restarting = nil, true
			p.mu.Unlock()
			go func() {
				if err := d.restartNow(p, r.actor, r.message, r.self); err != nil {
					d.log.Warn("couldn't restart an agent", "pane", p.id, "err", err)
				}
			}()
			continue
		}
		// It won't rest: it's gone, or can't sleep at all, or it's waited
		// too long (a background command that never ends).
		why := p.whyNotRestLocked(true)
		if why == "" && time.Since(r.at) > restartDueWait {
			why = "it didn't come to rest in " + restartDueWait.String()
		}
		if why != "" {
			p.restartDue = nil
			if r.self {
				p.selfRestart = false // it never did
			}
			p.mu.Unlock()
			d.log.Info("dropped an agent's restart", "pane", p.id, "why", why)
			continue
		}
		p.mu.Unlock()
	}
}

// restartNow restarts p's agent, at rest, p.restarting set: its process
// ends (an error if it can't), then a new one resumes its session, and
// message is sent to it, after it returns. self: its agent asked.
func (d *Daemon) restartNow(p *pane, actor, message string, self bool) error {
	if err := d.endAgent(p, actor, true); err != nil {
		p.mu.Lock()
		p.restarting = false
		if self {
			p.selfRestart = false // it never did
		}
		p.mu.Unlock()
		return err
	}
	go d.resumeRestarted(p, actor, message)
	return nil
}

// resumeRestarted is restartNow's second half: a new process resumes the
// session of p's agent, ended for it, and message is sent once it's up.
func (d *Daemon) resumeRestarted(p *pane, actor, message string) {
	defer func() {
		p.mu.Lock()
		p.restarting = false
		p.mu.Unlock()
	}()
	p.mu.Lock()
	draft := p.wakeDraft
	p.mu.Unlock()
	ch, err := d.wakeAgent(p, actor, "restarted")
	d.mu.Lock()
	harness := p.snapshotInfo().Agent.GetHarness()
	if err == nil {
		d.audit(actor, "restart-agent", p.id, harness)
		d.log.Info("restarted an agent", "pane", p.id, "harness", harness, "by", actor)
	}
	d.mu.Unlock()
	if err != nil || ch == nil {
		return
	}
	<-ch
	if message == "" {
		return
	}
	// Sending it would send what's in its input box with it, or clear it
	// first: what was there before, or typed while it restarted.
	time.Sleep(restartTypedWait) // what wakeDone typed, drawn
	if draft != "" || agentview.InputDraft(p.bottomText(math.MaxInt32)) != "" {
		d.log.Info("didn't send a restarted agent its message: something's typed in its input box", "pane", p.id)
		return
	}
	if err := typeParts(p, nil, sendParts(message, nil, false)); err != nil {
		d.log.Warn("couldn't send a restarted agent its message", "pane", p.id, "err", err)
	}
}

// restartTypedWait is how long a restarted agent is given to draw what
// was typed in it while it started, before its input box is read.
var restartTypedWait = 300 * time.Millisecond
