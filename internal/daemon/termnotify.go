package daemon

import (
	"strings"
	"time"
	"unicode"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
	"github.com/homegrownsw/hammock/internal/vt"
)

// What a program that doesn't report its status (programstatus.go) can
// still say: a desktop notification (OSC 9, OSC 777) and the bell (BEL).
//
//   - a notification is kept as a record that finished (vt.NotificationID),
//     so the tab's mark, Needs You, your phone and the notify-program-*
//     settings follow it as they do a program that reports it's done, and
//     looking at the pane drops it. Its words are the program's, so they're
//     cleaned and cut, and never said without the pane's name;
//   - the bell only marks the tab (Pane.bell), until you look;
//   - neither counts in a pane you're watching, nor in one whose agent
//     Hammock follows (its hooks, reports or screen tell, and it would tell
//     twice). A program that reports its status notifies by that;
//   - what a holder replays to a restarted daemon is never news.

// termNews is what a pane's program last sent that's yet to be looked at.
// Guarded by the pane's mu.
type termNews struct {
	from  uint64           // output before this offset was replayed: not news
	note  *vt.Notification // the latest wins
	rang  bool             // but not in answer to a key
	at    time.Time        // when it was last looked at
	timer *time.Timer      // looks again, for what came too soon
}

// termGap is the least time between looks at what a pane's program sent, so
// one that floods the terminal costs next to nothing.
const termGap = 100 * time.Millisecond

// bellAnswers is how soon after a key a bell is an answer to it (nothing to
// complete, the end of a history), which whoever typed it heard.
const bellAnswers = time.Second

// watchTermLocked has the pane's mirror pass on notifications and the bell.
// They come during Write, under p.mu, and are looked at after it. Callers
// hold p.mu.
func (p *pane) watchTermLocked() {
	p.mirror.SetNotifyHandler(
		func(n vt.Notification) { p.term.note = &n },
		func() { p.term.rang = p.term.rang || time.Since(p.lastIn) > bellAnswers },
	)
}

// termNewsLocked reports whether the output just written, which began at
// offset, left something for applyTermNews; too soon after the last, a
// timer comes back for it. Callers hold p.mu.
func (p *pane) termNewsLocked(offset uint64) bool {
	n := &p.term
	if n.note == nil && !n.rang {
		return false
	}
	if offset < n.from {
		n.note, n.rang = nil, false
		return false
	}
	if n.timer != nil {
		return false
	}
	if wait := termGap - time.Since(n.at); wait > 0 {
		p.termNewsAfterLocked(wait)
		return false
	}
	return true
}

func (p *pane) termNewsAfterLocked(wait time.Duration) {
	p.term.timer = time.AfterFunc(wait, func() {
		d := p.d
		d.mu.Lock()
		defer d.mu.Unlock()
		p.mu.Lock()
		p.term.timer = nil
		p.mu.Unlock()
		if !d.stopped {
			d.applyTermNews(p)
		}
	})
}

// applyTermNews acts on what the pane's program sent: its last notification
// and its bell. Callers hold d.mu.
func (d *Daemon) applyTermNews(p *pane) {
	if d.panes[p.id] != p {
		return
	}
	watched := d.watched(p.id)
	run := d.scheduleRunActive(p) // it says how it went itself
	now := time.Now()
	p.mu.Lock()
	n := &p.term
	note, rang := n.note, n.rang
	n.note, n.rang, n.at = nil, false, now
	if a := p.info.Agent; watched || a.GetHarness() != "" && a.State != pb.AgentState_AGENT_STATE_EXITED {
		p.mu.Unlock()
		return
	}
	rang = rang && !p.info.Bell
	if rang {
		p.info.Bell = true
	}
	if note != nil && (run || p.status.Reports()) {
		note = nil
	}
	if wait := statusGap - now.Sub(p.statusRaised); note != nil && wait > 0 {
		n.note, note = note, nil
		if n.timer == nil {
			p.termNewsAfterLocked(wait)
		}
	}
	p.mu.Unlock()
	if rang {
		d.publishPane(p, &pb.StateUpdate{})
	}
	if note == nil {
		return
	}
	said, ok := cleanNotification(*note)
	if !ok {
		return
	}
	dismissed := d.attention["at_"+p.id] == nil
	p.mu.Lock()
	if dismissed {
		p.status.Read() // the same words again are news
	}
	told := p.status.Notify(said)
	p.mu.Unlock()
	if told {
		d.syncStatus(p)
	}
}

// Lengths of a notification's title and body, in characters: what a card
// and a phone show.
const (
	noteTitleMax = 80
	noteBodyMax  = 200
)

// cleanNotification is n safe to show outside the terminal, false if it
// says nothing.
func cleanNotification(n vt.Notification) (vt.Notification, bool) {
	n.Title, n.Body = notifyText(n.Title, noteTitleMax), notifyText(n.Body, noteBodyMax)
	if n.Body == "" {
		n.Title, n.Body = "", n.Title
	}
	return n, n.Body != ""
}

// notifyText is a program's text on one line, at most n characters: without
// control characters or invisible formatting (vt.CleanStatusText).
func notifyText(s string, n int) string {
	s = strings.ToValidUTF8(s[:min(len(s), 16*n)], "")
	s = vt.CleanStatusText(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' ' // a line break between two words keeps them apart
		}
		return r
	}, s))
	if r := []rune(s); len(r) > n {
		s = strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return s
}

// noteRead drops the pane's notification: you've typed in the pane. Callers
// hold d.mu.
func (d *Daemon) noteRead(p *pane) {
	p.mu.Lock()
	p.term.note = nil
	read := p.status.Read()
	p.mu.Unlock()
	if read {
		d.syncStatus(p)
	}
}

// bellSeen takes the bell's mark off: you've looked at the pane, or typed
// in it. Callers hold d.mu.
func (d *Daemon) bellSeen(p *pane) {
	p.mu.Lock()
	rang := p.info.Bell
	p.info.Bell, p.term.rang = false, false
	p.mu.Unlock()
	if rang {
		d.publishPane(p, &pb.StateUpdate{})
	}
}

// bellsSeen is bellSeen for the panes c now shows in front: a tab's other
// splits are seen without being focused. A guest seeing one doesn't mean
// you have; another of your computers does. Callers hold d.mu.
func (d *Daemon) bellsSeen(c *conn) {
	if !c.presence.GetForeground() || c.peer != "" && !d.isLinked(c.peer) {
		return
	}
	for _, id := range append(c.presence.VisiblePaneIds[:len(c.presence.VisiblePaneIds):len(c.presence.VisiblePaneIds)], c.presence.FocusedPaneId) {
		if p := d.panes[id]; p != nil {
			d.bellSeen(p)
		}
	}
}
