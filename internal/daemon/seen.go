package daemon

import (
	"context"
	"slices"
	"time"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// Who's looking at a pane, and whether they still are. An agent finishing
// in front of you is seen as it does. A client on this computer says when
// you look away; a phone that loses its signal, or its battery, can't, and
// counts as looking until its connection is noticed to be dead
// (liveness.go). So a finish only phones (and linked computers) are showing
// is seen for now, and they're asked: a WebSocket ping, which every client
// ever released answers, and none that's suspended or gone. Presence said
// before the answer has been read by then, so one that answers and still
// shows the pane has seen it. With no answer within seenWithin the finish
// is new after all, raised as if nobody had been looking. Nothing's shown
// in Needs You meanwhile.
//
// A linked computer answers for itself, not for the phone it may be passing
// on (Presence.relayed): it asks the phone in turn, and says.

// seenWithin is how long a phone has to answer; relayedWithin is a linked
// computer's, which waits as long for its own phones.
var seenWithin, relayedWithin = 10 * time.Second, 15 * time.Second

// looking is who has a pane in front of them.
type looking int

const (
	notLooking   looking = iota
	maybeLooking         // only clients that may have gone without saying are showing it
	isLooking            // you, at this computer
)

// shows reports whether c says someone can be looking at the pane: on
// screen in a client that's in front, or the pane it has focused (a linked
// computer's presence names only that). Callers hold d.mu.
func (c *conn) shows(paneID string) bool {
	return !c.silent && (c.presence.GetForeground() || c.presence.GetOnScreen()) &&
		(slices.Contains(c.presence.VisiblePaneIds, paneID) || c.presence.FocusedPaneId == paneID)
}

// isYou: c isn't a guest's: a guest looking at a pane isn't you looking.
// Callers hold d.mu.
func (c *conn) isYou() bool { return c.peer == "" || c.d.isLinked(c.peer) }

// looker is who's looking at the pane. Callers hold d.mu.
func (d *Daemon) looker(paneID string) looking {
	who := notLooking
	for c := range d.conns {
		switch {
		case !c.isYou() || !c.shows(paneID):
		case c.ping == nil:
			return isLooking
		default:
			who = maybeLooking
		}
	}
	return who
}

// lookerAtFinish is who's looking at p as its agent finishes. Not a phone,
// if it's a scheduled run's: that says how it went itself, so there's
// nothing to hold back. Callers hold d.mu, not p.mu.
func (d *Daemon) lookerAtFinish(p *pane) looking {
	who := d.looker(p.id)
	if who == maybeLooking && d.scheduleRunActive(p) {
		return notLooking
	}
	return who
}

// seenHold is a finish taken as seen until those showing its pane answer.
type seenHold struct {
	timer        *time.Timer
	asked        map[string]bool // the clients asked (conn.who)
	answered     map[*conn]bool
	seen, unseen func()            // what the answer does; called with d.mu held
	item         *pb.AttentionItem // what a host raised for it meanwhile (peer.go)
}

// who tells c's client from others across its connections.
func (c *conn) who() string { return c.deviceID + "/" + c.peer }

// holdSeen asks the clients showing the pane whether they're still there:
// seen if one is, else unseen. A later finish in the pane takes over from
// this one. Callers hold d.mu.
func (d *Daemon) holdSeen(paneID string, seen, unseen func()) *seenHold {
	d.dropHold(paneID)
	h := &seenHold{asked: map[string]bool{}, answered: map[*conn]bool{}, seen: seen, unseen: unseen}
	d.holds[paneID] = h
	within := seenWithin
	for c := range d.conns {
		if c.isYou() && c.shows(paneID) {
			if c.presence.Relayed {
				within = relayedWithin
			}
			d.askSeen(h, paneID, c)
		}
	}
	h.timer = time.AfterFunc(within, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.holdTimedOut(h, paneID)
	})
	return h
}

// holdTimedOut: nobody has said they saw h in time. Those that didn't
// answer count for nothing until they're heard from. Callers hold d.mu.
func (d *Daemon) holdTimedOut(h *seenHold, paneID string) {
	if d.holds[paneID] != h || d.stopped {
		return
	}
	for c := range d.conns {
		if c.ping != nil && c.isYou() && c.shows(paneID) && !h.answered[c] {
			c.silent = true
		}
	}
	d.endHold(paneID, false)
	d.presenceChanged()
}

// askSeen pings c about h. Callers hold d.mu.
func (d *Daemon) askSeen(h *seenHold, paneID string, c *conn) {
	h.asked[c.who()] = true
	go func() {
		if c.ping(c.ctx) != nil { // (until its connection's dropped)
			return
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		h.answered[c] = true
		if c.silent {
			c.silent = false // late, but there
			d.presenceChanged()
		}
		if d.holds[paneID] == h && !d.stopped && c.shows(paneID) && !c.presence.Relayed {
			d.endHold(paneID, true)
		}
	}()
}

// heardPresence settles the holds c's new presence bears on: one that
// shows the pane is asked (it may be a phone back on a new connection), and
// once all that were asked have left it, it wasn't seen. Callers hold d.mu.
func (d *Daemon) heardPresence(c *conn) {
	if !c.isYou() {
		return
	}
	for paneID, h := range d.holds {
		switch {
		case !c.shows(paneID):
			if h.asked[c.who()] {
				delete(h.asked, c.who())
				if len(h.asked) == 0 {
					d.endHold(paneID, d.looker(paneID) == isLooking)
				}
			}
		case c.ping == nil, c.peer != "" && !c.presence.Relayed:
			// You're here, or at the other computer, or it has asked its phone.
			d.endHold(paneID, true)
		case c.peer == "":
			d.askSeen(h, paneID, c)
		}
	}
}

// endHold settles the pane's finish, if it's held. Callers hold d.mu.
func (d *Daemon) endHold(paneID string, seen bool) {
	h := d.holds[paneID]
	if h == nil {
		return
	}
	d.dropHold(paneID)
	if seen {
		h.seen()
	} else {
		h.unseen()
	}
}

// dropHold forgets the pane's hold, settling nothing. Callers hold d.mu.
func (d *Daemon) dropHold(paneID string) {
	if h := d.holds[paneID]; h != nil {
		if h.timer != nil {
			h.timer.Stop()
		}
		delete(d.holds, paneID)
		if id := "at_" + paneID; d.attention[id] == nil {
			d.persist(d.store.DeleteRecord(attentionRecord, id))
		}
	}
}

// holdFinish holds the finish p's agent has just been given as seen (or its
// stop at its usage limit) until whoever's showing it answers. The hold
// lasts as long as its Needs You item would: through a background task's
// turns and the agent exiting, but not once it's given more to do
// (clearAttentionForPane). Callers hold d.mu.
func (d *Daemon) holdFinish(p *pane) {
	a := p.snapshotInfo().Agent
	d.holdSeen(p.id, func() {}, func() {
		p.mu.Lock()
		now := p.info.Agent
		if d.panes[p.id] != p || now == nil {
			p.mu.Unlock()
			return
		}
		if now.State == a.State {
			now.Seen = false
		}
		p.mu.Unlock()
		u := &pb.StateUpdate{}
		d.raiseAttention(p, a.State, a.Summary, u)
		d.publishPane(p, u)
	})
	d.keepHeld(p, a)
}

// keepHeld saves a held finish as the Needs You item it becomes if the
// daemon stops before it's settled (restoreAttention). Callers hold d.mu.
func (d *Daemon) keepHeld(p *pane, a *pb.Agent) {
	id := "at_" + p.id
	d.persist(d.store.PutRecord(attentionRecord, id, &pb.AttentionItem{Id: id, PaneId: p.id, State: a.State, Summary: a.Summary,
		CreatedUnixMs: a.StateSinceUnixMs, Program: a.Reported && a.Harness == ""}))
}

// relayHold asks this computer's phones about a finish in a linked
// computer's pane, for that computer, which is holding it: one that answers
// is said to be a person looking, then a phone again; with none, that
// nobody is. Until then what it was told stands (presenceChanged): the
// phone may be reconnecting. Callers hold d.mu.
func (l *peerLink) relayHold(paneID string) {
	l.d.holdSeen(paneID, func() {
		if !l.gone && l.sent.GetFocusedPaneId() == paneID && l.sent.GetRelayed() {
			l.tell(&pb.Presence{Foreground: true, FocusedPaneId: paneID})
			l.tell(l.sent)
		}
		l.d.presenceChanged()
	}, l.d.presenceChanged)
}

// tell sends the linked computer (or host) p, after what it was told
// before. Callers hold d.mu.
func (l *peerLink) tell(p *pb.Presence) {
	l.telling = append(l.telling, p)
	if len(l.telling) > 1 {
		return // the goroutine below sends it
	}
	go func() {
		for {
			l.d.mu.Lock()
			p := l.telling[0]
			l.d.mu.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			if cl, err := l.connected(ctx, time.Second); err == nil {
				_ = cl.Send(ctx, &pb.ClientMessage{Msg: &pb.ClientMessage_Presence{Presence: p}})
			}
			cancel()
			l.d.mu.Lock()
			l.telling = l.telling[1:]
			done := len(l.telling) == 0
			l.d.mu.Unlock()
			if done {
				return
			}
		}
	}()
}
