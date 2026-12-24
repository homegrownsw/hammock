// Package linkalive notices a network connection that has silently died:
// a Wi-Fi switch, sleep or a NAT forgetting it leaves TCP thinking it's
// up for minutes. The side that watches pings the other every so often
// (a WebSocket ping, answered by every client and daemon, old ones
// included) and gives up on the connection once nothing at all, pong or
// message, has come back for two of those.
package linkalive

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
	"time"
)

// ErrSilent: nothing has come from the other end for too long.
var ErrSilent = errors.New("no answer from the other end")

// base is what Watch's times count from: monotonic, so a clock change
// isn't taken for silence (sleep doesn't count: the wake check is for that).
var base = time.Now()

func now() int64 { return int64(time.Since(base)) }

// Watch follows when a connection last heard from the other end.
type Watch struct {
	last  atomic.Int64
	check chan struct{}
	pings [2]time.Time // when the last two pings went, the latest second (Run's own)
	// Busy, when set, says the connection's reader is held up (handling a
	// message, or its reader's queue full): nothing can be heard meanwhile,
	// so that isn't counted as silence.
	Busy func() bool
}

// New starts a Watch, as if just heard from.
func New() *Watch {
	w := &Watch{check: make(chan struct{}, 1)}
	w.Heard()
	return w
}

// Heard notes that something came from the other end.
func (w *Watch) Heard() { w.last.Store(now()) }

// Reader is r, each piece read from it noted as heard: a big message on a
// slow connection can take longer to come than silence is allowed, and no
// pong can come until all of it has.
func (w *Watch) Reader(r io.Reader) io.Reader { return heardReader{w, r} }

type heardReader struct {
	w *Watch
	r io.Reader
}

// heardPiece is the most read at once: a WebSocket message's reader fills
// all it's given before it returns.
const heardPiece = 16 << 10

func (h heardReader) Read(b []byte) (int, error) {
	if len(b) > heardPiece {
		b = b[:heardPiece]
	}
	n, err := h.r.Read(b)
	if n > 0 {
		h.w.Heard()
	}
	return n, err
}

// Check asks Run to make sure of the connection now (the network changed,
// or the computer woke): a ping, which must be answered within Run's
// within.
func (w *Watch) Check() {
	select {
	case w.check <- struct{}{}:
	default:
	}
}

func (w *Watch) silentSince(at int64) bool {
	return w.last.Load() < at && (w.Busy == nil || !w.Busy())
}

// pingDue is a ping's turn at at: false if nothing has come since the ping
// before the last went, so two have gone unanswered. Told by the pings, not
// by how long it's been: when this end was held up itself (a stopped or
// starved process), no ping went for the other end to answer.
func (w *Watch) pingDue(at time.Time) bool {
	if old := w.pings[0]; !old.IsZero() && w.silentSince(int64(old.Sub(base))) {
		return false
	}
	w.pings = [2]time.Time{w.pings[1], at}
	return true
}

// Run pings every every and returns ErrSilent once two pings have had no
// answer (or, after Check, one within within), or nil when ctx ends.
// ping sends a ping and waits for its pong; its error is ignored (a pong,
// or anything else that comes, is what counts: Heard).
func (w *Watch) Run(ctx context.Context, every, within time.Duration, ping func(context.Context) error) error {
	t := time.NewTicker(every)
	defer t.Stop()
	send := func(wait time.Duration) {
		go func() {
			pctx, cancel := context.WithTimeout(ctx, wait)
			defer cancel()
			_ = ping(pctx)
		}()
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			if !w.pingDue(time.Now()) {
				return ErrSilent
			}
			send(2 * every)
			t.Reset(every) // (a late tick would be followed by the next at once: no time to answer)
		case <-w.check:
			at := now()
			send(within)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(within):
			}
			if w.silentSince(at) {
				return ErrSilent
			}
		}
	}
}
