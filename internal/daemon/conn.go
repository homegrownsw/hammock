package daemon

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	"github.com/homegrownsw/hammock/internal/codesign"
	"github.com/homegrownsw/hammock/internal/linkalive"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
	"github.com/homegrownsw/hammock/internal/state"
	"github.com/homegrownsw/hammock/internal/vt"
)

// sendQueue bounds how far a client can fall behind before it is dropped.
// Long before that, pane output stops being queued for it (lagHigh) and it
// gets each such pane's screen afresh once it has caught up (lagLow): a
// client on a slow link (a phone, a guest) catches up instead of being cut
// off and loading everything again.
const (
	sendQueue = 8192
	lagHigh   = sendQueue / 2
	lagLow    = sendQueue / 8
)

// mergeMax bounds how much of a pane's output one queued message gathers
// (sendOutput). Merged messages hold far more than one read each, so lag is
// also judged by the output queued (lagBytes), not only by messages: a client
// on a slow link is sent a fresh screen rather than a backlog of old output.
const (
	mergeMax = 256 << 10
	lagBytes = 16 << 20
)

// conn is one connected client.
type conn struct {
	d      *Daemon
	t      transport
	out    chan outMsg
	ctx    context.Context
	cancel context.CancelFunc

	// guarded by d.mu
	subscribed bool
	kind, name string
	presence   *pb.Presence
	lastInput  time.Time

	// remote clients (Tailscale) must authenticate before anything else
	remote   bool
	srcIP    string // a remote client's address (Tailscale's, normally)
	localAt  string // the listener address a remote client reached (host:port)
	authed   bool
	nonce    []byte
	deviceID string

	// multiplayer (guarded by d.mu)
	peer     string               // a guest daemon: its user id (share.go)
	peerKey  []byte               // the user key it signed in with (identity.go)
	seen     map[string]bool      // ids a peer has been sent, so it's told when they go
	fromPane string               // a CLI run inside a pane (an agent, likely)
	auditAt  map[string]time.Time // a peer's typing, audited once a minute per pane
	focus    string               // the pane this client last focused
	viewerID string               // its name to linked computers whose screens it watches through this daemon (made by Daemon.viewerID)
	caller   *caller              // a local client's process, as the daemon sees it (caller.go)
	pid      int                  // a local client's process id (0 unknown)
	tok      codesign.Token       // and its audit token as it connected (macOS)
	// sandboxed: a local client's process runs in a sandbox (sandbox.go),
	// told as it connected: scope keeps it scoped as an agent.
	sandboxed bool
	// Refused attempts audited (auditRefused, guarded by d.mu): since
	// refusedAt, how many, and how many more not recorded one by one.
	refusedAt             time.Time
	refusedN, refusedMore int
	// Whether a local client is positively you (the Hammock app), worked
	// out before its first message is handled (person.go): read elsewhere
	// (who may answer a request), so atomic.
	personOnce sync.Once
	personOK   atomic.Bool
	// The app's proof (appproof.go), read loop only: how many messages have
	// been read, whether one asked to prove, and whether it held.
	read       int
	proofTried bool
	proven     bool

	attached map[string]*pane // only touched by the read loop
	// Panes this client sized (Resize), attached or not (a client sizes a
	// pane before attaching it, and may again after detaching): its size
	// goes with it when it closes. Only touched by the read loop.
	sized map[string]*pane

	// Panes whose output was skipped while this client was behind
	// (sendOutput), to be resent as snapshots (resync).
	lagMu   sync.Mutex
	lagging map[*pane]bool
	hasLag  atomic.Bool

	// Output still waiting in out, by pane id (sendOutput): more of the
	// same pane's output joins it instead of queueing another message, so a
	// client behind a flood is sent fewer, larger messages. sendMu guards it
	// and putting anything on out.
	sendMu sync.Mutex
	queued map[string]*queuedOutput
	// Bytes of pane output in out: added as it's queued, taken away as it's
	// written (taken).
	queuedBytes atomic.Int64

	once sync.Once
	// Why it was dropped (drop), for the log when a remote client goes.
	dropped atomic.Pointer[string]
	hangUp  atomic.Bool // close once the message being handled is answered

	// A remote client's liveness (liveness.go): when it was last heard
	// from; set before it's served. busy: the read loop is handling a
	// message, so isn't reading what comes meanwhile (pongs included).
	live *linkalive.Watch
	busy atomic.Bool
}

var engineName = sync.OnceValue(func() string {
	m := vt.New(2, 2)
	defer m.Close()
	return m.Engine()
})

func (d *Daemon) handleWS(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"hammock.v1"}})
	if err != nil {
		return
	}
	ws.SetReadLimit(32 << 20)
	lp, _ := r.Context().Value(peerPIDKey{}).(localPeer)
	cl, sandboxed := d.identifyPeer(lp)
	d.serveConnWith(&wsTransport{ws: ws}, func(c *conn) { c.caller, c.pid, c.tok, c.sandboxed = cl, lp.pid, lp.tok, sandboxed })
}

func (d *Daemon) serveFrames(nc net.Conn, r *bufio.Reader, lp localPeer) {
	cl, sandboxed := d.identifyPeer(lp)
	d.serveConnWith(&frameTransport{c: nc, r: r}, func(c *conn) { c.caller, c.pid, c.tok, c.sandboxed = cl, lp.pid, lp.tok, sandboxed })
}

func (d *Daemon) serveConnWith(t transport, setup func(*conn)) {
	ctx, cancel := context.WithCancel(context.Background())
	c := &conn{d: d, t: t, out: make(chan outMsg, sendQueue), ctx: ctx, cancel: cancel, attached: map[string]*pane{}}
	if setup != nil {
		setup(c)
	}
	d.mu.Lock()
	d.conns[c] = struct{}{}
	if d.stopped {
		cancel() // it came as the daemon shut down, which has dropped the others already
	}
	d.mu.Unlock()

	go c.writeLoop()
	c.readLoop()
	c.close()
}

// send queues msg without blocking; a client that can't keep up is dropped
// and must reconnect (re-attaching gives it a fresh snapshot).
func (c *conn) send(msg *pb.ServerMessage) {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	// Output queued before msg mustn't grow past it: a snapshot or a
	// change sent now would arrive before output that came after it.
	clear(c.queued)
	c.enqueue(outMsg{msg, nil})
}

// sendShared is send for a message sent to many connections at once
// (publish): enc is its encoding, made once by the first to write it.
func (c *conn) sendShared(msg *pb.ServerMessage, enc *sharedEnc) {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	clear(c.queued) // (as send)
	c.enqueue(outMsg{msg, enc})
}

// outMsg is a message on a conn's queue (nil: hang up once the rest is
// written), with its shared encoding if it has one.
type outMsg struct {
	*pb.ServerMessage
	enc *sharedEnc
}

// sharedEnc is a message's encoding, made once for every conn it's sent to.
type sharedEnc struct {
	once sync.Once
	b    []byte
	err  error
}

// marshal is msg's encoding: enc's if it has one (made now if it isn't
// yet), else its own.
func (m outMsg) marshal() ([]byte, error) {
	if m.enc == nil {
		return proto.Marshal(m.ServerMessage)
	}
	m.enc.once.Do(func() { m.enc.b, m.enc.err = proto.Marshal(m.ServerMessage) })
	return m.enc.b, m.enc.err
}

// enqueue puts m on out, or drops c if it's full. Callers hold sendMu.
func (c *conn) enqueue(m outMsg) {
	if o := m.GetPaneOutput(); o != nil {
		c.queuedBytes.Add(int64(len(o.Data)))
	}
	select {
	case c.out <- m:
	default:
		c.drop("fell behind: its send queue is full")
	}
}

// drop ends c, saying why (the first reason given is kept).
func (c *conn) drop(why string) {
	c.dropped.CompareAndSwap(nil, &why)
	c.cancel()
}

// queuedOutput is a pane's output message waiting in a conn's queue.
type queuedOutput struct {
	out   *pb.PaneOutput
	owned bool // Data is this message's own, to append to (not the pane's read)
}

// sendOutput queues a pane's output for c, unless c has fallen behind (its
// queue past lagHigh messages or lagBytes of output): then that pane's output is skipped until c has caught
// up, when resync sends the pane's screen instead. Output arriving while the
// pane's last output is still queued is added to that message (up to
// mergeMax): when c is keeping up, each read is sent as it comes, and when
// it isn't, it's sent fewer, larger messages. Callers hold p.mu.
func (c *conn) sendOutput(p *pane, offset uint64, data []byte) {
	c.lagMu.Lock()
	if c.lagging[p] {
		c.lagMu.Unlock()
		return
	}
	if len(c.out) >= lagHigh || c.queuedBytes.Load() >= lagBytes {
		if c.lagging == nil {
			c.lagging = map[*pane]bool{}
		}
		c.lagging[p] = true
		c.hasLag.Store(true)
		c.lagMu.Unlock()
		return
	}
	c.lagMu.Unlock()

	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	// Only output that follows on joins: after a holder restart, say, the
	// pane's output starts again at another offset.
	if q := c.queued[p.id]; q != nil && len(q.out.Data)+len(data) <= mergeMax && q.out.Offset+uint64(len(q.out.Data)) == offset {
		if !q.owned {
			q.out.Data = append(make([]byte, 0, min(mergeMax, 2*(len(q.out.Data)+len(data)))), q.out.Data...)
			q.owned = true
		}
		q.out.Data = append(q.out.Data, data...)
		c.queuedBytes.Add(int64(len(data)))
		return
	}
	out := &pb.PaneOutput{PaneId: p.id, Offset: offset, Data: data}
	if c.queued == nil {
		c.queued = map[string]*queuedOutput{}
	}
	c.queued[p.id] = &queuedOutput{out: out}
	c.enqueue(outMsg{&pb.ServerMessage{Msg: &pb.ServerMessage_PaneOutput{PaneOutput: out}}, nil})
}

// taken stops output joining msg, which the write loop is about to write,
// and counts its output as no longer queued.
func (c *conn) taken(msg *pb.ServerMessage) {
	o := msg.GetPaneOutput()
	if o == nil {
		return
	}
	c.sendMu.Lock()
	if q := c.queued[o.PaneId]; q != nil && q.out == o {
		delete(c.queued, o.PaneId)
	}
	c.queuedBytes.Add(-int64(len(o.Data)))
	c.sendMu.Unlock()
}

// resync sends the screen of each pane whose output c missed while behind.
// A snapshot replaces the client's screen, so output queued just before it
// does no harm.
func (c *conn) resync() {
	c.lagMu.Lock()
	panes := make([]*pane, 0, len(c.lagging))
	for p := range c.lagging {
		panes = append(panes, p)
	}
	c.lagMu.Unlock()
	for _, p := range panes {
		p.mu.Lock()
		c.lagMu.Lock()
		delete(c.lagging, p)
		if len(c.lagging) == 0 {
			c.hasLag.Store(false)
		}
		c.lagMu.Unlock()
		if _, ok := p.attached[c]; ok && p.mirror != nil {
			c.send(p.snapshotMsgLocked())
		}
		p.mu.Unlock()
	}
}

func (c *conn) writeLoop() {
	defer c.t.Close() // unblocks readLoop (frame reads ignore ctx)
	for {
		select {
		case <-c.ctx.Done():
			c.t.Close()
			return
		case m := <-c.out:
			msg := m.ServerMessage
			if msg == nil {
				c.cancel() // hung up (everything before it written)
				return
			}
			c.taken(msg)
			b, err := m.marshal()
			if err != nil {
				// A string that isn't UTF-8, most likely: sent with it
				// mended rather than not at all (a client waiting on its
				// state would wait for ever).
				kind := "?"
				if f := msg.ProtoReflect().WhichOneof(msg.ProtoReflect().Descriptor().Oneofs().ByName("msg")); f != nil {
					kind = string(f.Name())
				}
				c.d.log.Error("can't send message", "client", c.kind, "msg", kind, "err", err)
				if b, err = proto.Marshal(withValidUTF8(msg)); err != nil {
					continue
				}
			}
			wctx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
			if wt, ok := c.t.(*wsTransport); ok {
				err = wt.writeMsg(wctx, b, msg.GetMediaFrame() == nil) // video is compressed already
			} else {
				err = c.t.Write(wctx, b)
			}
			cancel()
			if err != nil {
				c.drop("couldn't write to it: " + err.Error())
				return
			}
			if c.hasLag.Load() && len(c.out) <= lagLow && c.queuedBytes.Load() <= lagBytes/8 {
				c.resync()
			}
		}
	}
}

func (c *conn) readLoop() {
	for {
		c.busy.Store(false)
		b, err := c.t.Read(c.ctx)
		if err != nil {
			if c.ctx.Err() == nil {
				c.drop("its connection ended: " + err.Error())
			}
			return
		}
		c.busy.Store(true)
		if c.live != nil {
			c.live.Heard()
		}
		c.read++
		msg := &pb.ClientMessage{}
		if err := proto.Unmarshal(b, msg); err != nil {
			c.replyErr(0, fmt.Errorf("bad message: %w", err))
			continue
		}
		// A close is described before it happens, while what it closes has
		// its name (and written only once it has: finish).
		var pre *state.AuditEvent
		if c.audited(msg) && closes(msg) {
			c.d.mu.Lock()
			if c.signedIn() {
				pre = c.d.auditEvent(c.auditActor(), auditAction(msg), auditTarget(msg), "")
			}
			c.d.mu.Unlock()
		}
		reply, err := c.handle(msg)
		if err == errDeferred {
			continue
		}
		c.finish(msg, pre, reply, err)
		if c.hangUp.CompareAndSwap(true, false) {
			// The write loop closes it there, once the answer is written.
			// Nothing more is read or handled meanwhile: what came in the
			// same burst (more sign-in tries) is dropped.
			c.send(nil)
			<-c.ctx.Done()
			return
		}
	}
}

// finish audits a handled message (pre: a close, described before it)
// and sends its reply. What was done is audited as done; what was refused
// as a refused attempt (auditRefused); nothing from a connection that
// hasn't signed in (signedIn).
func (c *conn) finish(msg *pb.ClientMessage, pre *state.AuditEvent, reply *pb.ServerMessage, err error) {
	if c.audited(msg) {
		c.d.mu.Lock()
		switch {
		case !c.signedIn():
		case err != nil:
			c.auditRefused(msg, err)
		case pre != nil:
			c.d.persist(c.d.store.Audit(*pre))
		case c.throttleAudit(msg):
			c.d.audit(c.auditActor(), auditAction(msg), auditTarget(msg), "")
		}
		c.d.mu.Unlock()
	}
	if msg.Id != 0 {
		if err != nil {
			c.replyErr(msg.Id, err)
		} else {
			if reply == nil {
				reply = &pb.ServerMessage{Msg: &pb.ServerMessage_Ok{Ok: &pb.Ok{}}}
			}
			reply.ReplyTo = msg.Id
			c.send(reply)
		}
	}
}

func (c *conn) replyErr(id uint64, err error) {
	c.send(&pb.ServerMessage{ReplyTo: id, Msg: &pb.ServerMessage_Error{Error: &pb.Error{Message: err.Error()}}})
}

func (c *conn) close() {
	c.once.Do(func() {
		c.cancel()
		if c.remote {
			why := "dropped"
			if w := c.dropped.Load(); w != nil {
				why = *w
			}
			c.d.log.Info("remote client gone", "kind", c.kind, "name", c.name, "why", why)
		}
		for _, p := range c.attached {
			p.detach(c)
		}
		for id, p := range c.sized {
			if c.attached[id] == nil {
				p.unsize(c)
			}
		}
		c.d.dropAgentWatches(c)
		c.d.dropLogWatches(c)
		c.d.media.closeFor(c)
		c.d.browsers.closeMenusFor(c)
		c.d.mu.Lock()
		delete(c.d.conns, c)
		if c.kind == "mac" {
			c.d.appChanged()
		}
		c.d.macAppClosed(c)
		c.d.webProcsClosed(c)
		c.d.dropGrantsFor(c)
		if c.peer != "" {
			c.d.peerClosed(c)
		} else {
			c.d.localClosed(c)
		}
		c.d.mu.Unlock()
	})
}

func created(id string) *pb.ServerMessage {
	return &pb.ServerMessage{Msg: &pb.ServerMessage_Created{Created: &pb.Created{Id: id}}}
}

func (c *conn) pane(id string) (*pane, error) {
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	p, ok := c.d.panes[id]
	if !ok {
		return nil, fmt.Errorf("no such pane %q", id)
	}
	return p, nil
}

// forgetClosedPanes lets go of panes this client showed or sized that have
// closed since: it needn't detach them, and may stay connected for weeks.
// Called from the read loop.
func (c *conn) forgetClosedPanes() {
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	closed := func(id string, p *pane) bool { return c.d.panes[id] != p }
	maps.DeleteFunc(c.attached, closed)
	maps.DeleteFunc(c.sized, closed)
}

func (c *conn) paneResized(p *pane) {
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	if _, ok := c.d.panes[p.id]; ok {
		c.d.paneChanged(p)
	}
}

func (c *conn) handle(msg *pb.ClientMessage) (*pb.ServerMessage, error) {
	if _, ok := msg.Msg.(*pb.ClientMessage_ProveApp); ok {
		// Before anything works out who this is (scope): it's how the app
		// says (appproof.go). Refused to anything else, remote or late.
		return c.proveApp(msg.Id)
	}
	if c.remote {
		if reply, err, done := c.handleRemoteAuth(msg); done {
			return reply, err
		}
	}
	c.d.mu.Lock()
	peer := c.peer
	if c.deviceID != "" && phoneAction(msg) {
		c.d.phoneUsed() // you're on your phone: prompts go there (usingPhone)
	}
	c.d.mu.Unlock()
	if peer != "" {
		ignore, err := c.peerCheck(msg)
		if err != nil || ignore {
			return nil, err
		}
		return c.dispatch(msg)
	}
	if err := c.agentCheck(msg); err != nil {
		// An agent's scope is checked first, so it can't reach a shared
		// Group's panes with your role in it.
		return nil, err
	}
	if err := c.d.identityGate(msg); err != nil {
		return nil, err
	}
	if err := c.personCheck(msg); err != nil {
		return nil, err // (errDeferred: it waits for you to allow it, person.go)
	}
	return c.route(msg)
}

// route handles a local client's message once it's checked: on its host
// if it's for a Group shared with you, else here.
func (c *conn) route(msg *pb.ClientMessage) (*pb.ServerMessage, error) {
	d := c.d
	if l, err := c.d.routeFor(c, msg); l != nil || err != nil {
		// Something in a Group shared with you: it's handled on its host.
		if err != nil {
			return nil, err
		}
		switch m := msg.Msg.(type) {
		case *pb.ClientMessage_OpenMedia:
			return l.openMedia(c, m.OpenMedia)
		case *pb.ClientMessage_ScreenInput:
			return l.relayScreenInput(c, msg)
		}
		switch msg.Msg.(type) {
		case *pb.ClientMessage_CloseTab, *pb.ClientMessage_ClosePane:
			// A person closing it on another of your computers: that one
			// keeps it, and it's in your order here (its place taken now,
			// filled in once it's closed). Only this computer says whether
			// it's kept: what the client sent is overwritten (an agent's
			// close never is).
			d.mu.Lock()
			remember, uid := l.linked && c.reopenable(), l.tok.HostUserId
			var spot *closedTab
			if remember {
				spot = d.rememberRemoteClose(uid)
			}
			d.mu.Unlock()
			up := proto.CloneOf(msg)
			switch x := up.Msg.(type) {
			case *pb.ClientMessage_CloseTab:
				x.CloseTab.Remember = remember
			case *pb.ClientMessage_ClosePane:
				x.ClosePane.Remember = remember
			}
			if !remember {
				return l.forward(c, up)
			}
			r, err := l.forwardThen(c, up, func(r *pb.ServerMessage, err error) *pb.ServerMessage {
				d.mu.Lock()
				if ref := r.GetCreated().GetId(); err == nil && ref != "" {
					spot.ref = ref
				} else {
					d.dropClosed(spot) // not closed there (or not kept): no place in your order
				}
				d.mu.Unlock()
				if err != nil {
					return nil
				}
				return &pb.ServerMessage{Msg: &pb.ServerMessage_Ok{Ok: &pb.Ok{}}} // closed, as here
			})
			if err != nil && err != errDeferred {
				// Never sent (it's offline): no place in your order either.
				d.mu.Lock()
				d.dropClosed(spot)
				d.mu.Unlock()
			}
			return r, err
		}
		return l.forward(c, msg)
	}
	return c.dispatch(msg)
}

// dispatch handles a checked message here.
func (c *conn) dispatch(msg *pb.ClientMessage) (*pb.ServerMessage, error) {
	d := c.d
	// A diff pane's git, before d.mu is taken to make it (dropped if the
	// pane isn't made after all).
	if open := d.prepareDiff(msg); open != nil {
		defer d.diffs.takePrepared(open)
	}
	c.wakeFor(msg) // a sleeping agent talked to (sleep.go)
	switch m := msg.Msg.(type) {
	case *pb.ClientMessage_Hello:
		d.mu.Lock()
		if c.peer == "" {
			c.kind = m.Hello.ClientKind
			if !c.remote {
				// A remote connection's name is what it signs in as (pair,
				// authenticate), never what its Hello says (before signing
				// in, or after); and it's in no pane here.
				c.name, c.fromPane = m.Hello.ClientName, m.Hello.FromPaneId
			}
			if c.kind == "mac" && !c.remote && !c.personOK.Load() {
				// Only the app is the app (person.go): where notifications
				// and requests go, and who's shown a pairing code, follow it.
				c.kind = "other"
			}
		}
		if c.kind == "mac" && !c.remote && c.peer == "" && c.personOK.Load() {
			d.closeBootstrap("the Hammock app connected") // there's someone to ask from now on (bootstrap.go)
		}
		remoteOn := !c.remote && d.remote.on
		anon := c.remote && !c.authed
		host := d.macName()
		var addrs, lan []string
		if c.remote && c.authed && (c.deviceID != "" || c.peer != "" && d.isLinked(c.peer)) {
			addrs, lan = d.reachAt() // (a paired phone keeps them: where to find this computer next time)
		}
		d.mu.Unlock()
		hr := &pb.HelloReply{
			ProtocolVersion: ProtocolVersion, DaemonVersion: Version, HostName: host, VtEngine: engineName(), RemoteEnabled: remoteOn,
			UserId: d.id.me.UserId, Addresses: addrs, LanSubnets: lan,
		}
		if anon {
			hr.HostName, hr.UserId = "", "" // who this is, only once signed in
		}
		return &pb.ServerMessage{Msg: &pb.ServerMessage_HelloReply{HelloReply: hr}}, nil

	case *pb.ClientMessage_Subscribe:
		// Reply under the lock so no newer delta can be queued ahead of the
		// full state.
		d.mu.Lock()
		defer d.mu.Unlock()
		c.subscribed = true
		full := d.fullState()
		if c.peer != "" {
			c.seen = nil
			full = d.filterFor(c, full)
		}
		c.send(&pb.ServerMessage{ReplyTo: msg.Id, Msg: &pb.ServerMessage_State{State: full}})
		if c.kind == "mac" {
			d.appChanged() // this computer can notify now (after its base state: deltas follow it)
		}
		return nil, errDeferred

	case *pb.ClientMessage_CreateGroup:
		d.mu.Lock()
		defer d.mu.Unlock()
		// An empty name means automatic: clients name it after its directory.
		s := d.createGroup(m.CreateGroup.Name)
		return created(s.Id), nil

	case *pb.ClientMessage_RenameGroup:
		d.mu.Lock()
		defer d.mu.Unlock()
		s, ok := d.groups[m.RenameGroup.GroupId]
		if !ok {
			return nil, errors.New("no such group")
		}
		s.Name = m.RenameGroup.Name
		d.persist(d.store.PutGroup(s))
		d.publish(&pb.StateUpdate{Groups: []*pb.Group{proto.CloneOf(s)}})
		return nil, nil

	case *pb.ClientMessage_ShutdownDaemon:
		d.log.Info("shutdown requested by client", "client", c.kind, "end_panes", m.ShutdownDaemon.EndPanes)
		if m.ShutdownDaemon.EndPanes {
			d.mu.Lock()
			d.endPanes = true
			d.mu.Unlock()
		}
		// After the reply is on its way.
		time.AfterFunc(100*time.Millisecond, d.Shutdown)
		return nil, nil

	case *pb.ClientMessage_SetGroupIcon:
		d.mu.Lock()
		defer d.mu.Unlock()
		s, ok := d.groups[m.SetGroupIcon.GroupId]
		if !ok {
			return nil, errors.New("no such group")
		}
		s.Icon = m.SetGroupIcon.Icon
		d.persist(d.store.PutGroup(s))
		d.publish(&pb.StateUpdate{Groups: []*pb.Group{proto.CloneOf(s)}})
		return nil, nil

	case *pb.ClientMessage_SetGroupFolder:
		d.mu.Lock()
		defer d.mu.Unlock()
		was := d.groups[m.SetGroupFolder.GroupId].GetFolder()
		if err := d.setGroupFolder(m.SetGroupFolder.GroupId, m.SetGroupFolder.Folder); err != nil {
			return nil, err
		}
		if g := d.groups[m.SetGroupFolder.GroupId]; g != nil && g.Folder != was {
			// A new Group given a closed one's folder (New Group in
			// Directory): that one comes back in its place, and the
			// reply names it (closedgroups.go).
			if back := d.adoptClosedGroup(g.Id); back != "" {
				return created(back), nil
			}
		}
		return nil, nil

	case *pb.ClientMessage_ReadGroupIcon:
		ic, err := d.readGroupIcon(m.ReadGroupIcon)
		if err != nil {
			return nil, err
		}
		return &pb.ServerMessage{Msg: &pb.ServerMessage_GroupIcon{GroupIcon: ic}}, nil

	case *pb.ClientMessage_SetGroupIconImage:
		// Decoding and writing a picture takes a moment: reply when done.
		id, sm := msg.Id, m.SetGroupIconImage
		go func() {
			reply := &pb.ServerMessage{ReplyTo: id, Msg: &pb.ServerMessage_Ok{Ok: &pb.Ok{}}}
			if err := d.setGroupIconImage(sm); err != nil {
				reply.Msg = &pb.ServerMessage_Error{Error: &pb.Error{Message: err.Error()}}
			}
			if id != 0 {
				c.send(reply)
			}
		}()
		return nil, errDeferred

	case *pb.ClientMessage_CloseGroup:
		d.mu.Lock()
		defer d.mu.Unlock()
		return nil, d.closeGroup(m.CloseGroup.GroupId, c.reopenable(), !c.isAgent())

	case *pb.ClientMessage_CreateTab:
		d.mu.Lock()
		defer d.mu.Unlock()
		was := d.groups[m.CreateTab.GroupId].GetFolder()
		t, err := d.createTab(m.CreateTab.GroupId, m.CreateTab.Name, m.CreateTab.Pane, m.CreateTab.TabId, m.CreateTab.AfterTabId)
		if err != nil {
			return nil, err
		}
		c.madeByAgent(tabPanes(t)...)
		if g := d.groups[t.GroupId]; g != nil && g.Folder != was {
			// A new Group opened in a closed one's folder (New Group in
			// Folder): that one comes back in its place (closedgroups.go).
			d.adoptClosedGroup(t.GroupId)
		}
		return created(t.Id), nil

	case *pb.ClientMessage_ReopenGroup:
		d.mu.Lock()
		defer d.mu.Unlock()
		g, err := d.reopenGroup(m.ReopenGroup.GroupId)
		if err != nil {
			return nil, err
		}
		return created(g.Id), nil

	case *pb.ClientMessage_RenameTab:
		d.mu.Lock()
		defer d.mu.Unlock()
		t, ok := d.tabs[m.RenameTab.TabId]
		if !ok {
			return nil, errors.New("no such tab")
		}
		t.Name = m.RenameTab.Name
		d.persist(d.store.PutTab(t))
		d.publish(&pb.StateUpdate{Tabs: []*pb.Tab{proto.CloneOf(t)}})
		d.nameSessions(t)
		return nil, nil

	case *pb.ClientMessage_RenamePane:
		d.mu.Lock()
		defer d.mu.Unlock()
		p, ok := d.panes[m.RenamePane.PaneId]
		if !ok {
			return nil, errors.New("no such pane")
		}
		p.mu.Lock()
		p.info.Name = paneName(m.RenamePane.Name)
		p.mu.Unlock()
		info := p.snapshotInfo()
		d.persist(d.store.PutPane(info))
		d.publish(&pb.StateUpdate{Panes: []*pb.Pane{info}})
		return nil, nil

	case *pb.ClientMessage_CloseTab:
		d.mu.Lock()
		defer d.mu.Unlock()
		var ct *closedTab
		if c.reopenable() || m.CloseTab.Remember && d.isLinked(c.peer) {
			ct = d.rememberTab(m.CloseTab.TabId, c.peer)
		}
		return d.closedReply(c, ct, d.closeTab(m.CloseTab.TabId))

	case *pb.ClientMessage_ReopenClosed:
		if c.peer != "" {
			// A linked computer's marker: the very entry it names.
			d.mu.Lock()
			defer d.mu.Unlock()
			if !d.isLinked(c.peer) {
				return nil, errors.New("nothing closed to reopen")
			}
			t, err := d.reopenFor(c.peer, m.ReopenClosed.CloseId)
			if err != nil {
				return nil, err
			}
			return created(t.Id), nil
		}
		go d.reopenClosed(c, msg.Id) // may ask another computer: off this connection's loop
		return nil, errDeferred

	case *pb.ClientMessage_CreatePane:
		d.mu.Lock()
		defer d.mu.Unlock()
		if m.CreatePane.SplitPaneId == "" {
			return nil, errors.New("split_pane_id is required (use CreateTab for a tab's first pane)")
		}
		if m.CreatePane.Floating {
			p, err := d.createFloating(m.CreatePane.SplitPaneId, m.CreatePane.Spec, m.CreatePane.Frame, m.CreatePane.Minimised)
			if err != nil {
				return nil, err
			}
			c.madeByAgent(p.id)
			return created(p.id), nil
		}
		p, err := d.splitPane(m.CreatePane.SplitPaneId, m.CreatePane.Direction, m.CreatePane.Spec, m.CreatePane.Before)
		if err != nil {
			return nil, err
		}
		c.madeByAgent(p.id)
		return created(p.id), nil

	case *pb.ClientMessage_ClosePane:
		d.mu.Lock()
		defer d.mu.Unlock()
		var ct *closedTab
		if c.reopenable() || m.ClosePane.Remember && d.isLinked(c.peer) {
			ct = d.rememberPane(m.ClosePane.PaneId, c.peer)
		}
		return d.closedReply(c, ct, d.closePane(m.ClosePane.PaneId))

	case *pb.ClientMessage_WatchAgent:
		return nil, d.watchAgent(c, m.WatchAgent)

	case *pb.ClientMessage_WatchLog:
		return nil, d.watchLog(c, m.WatchLog)

	case *pb.ClientMessage_EditorPush:
		ok, err := d.editors.push(m.EditorPush)
		if err != nil {
			return nil, err
		}
		return &pb.ServerMessage{Msg: &pb.ServerMessage_EditorPushReply{EditorPushReply: &pb.EditorPushReply{Accepted: ok}}}, nil

	case *pb.ClientMessage_EditorSelect:
		d.editors.selectPane(m.EditorSelect)
		return nil, nil

	case *pb.ClientMessage_EditorCommand:
		d.mu.Lock()
		folder := d.folderOf(d.groupOfPane(m.EditorCommand.PaneId))
		guest := c.peer != "" && !d.isLinked(c.peer)
		d.mu.Unlock()
		return nil, d.editors.command(m.EditorCommand, folder, guest)

	case *pb.ClientMessage_ReadEditorImage:
		d.mu.Lock()
		folder := d.folderOf(d.groupOfPane(m.ReadEditorImage.PaneId))
		guest := c.peer != "" && !d.isLinked(c.peer)
		d.mu.Unlock()
		return d.readEditorImage(m.ReadEditorImage, folder, guest)

	case *pb.ClientMessage_ResolveEditorLinks:
		d.mu.Lock()
		folder := d.folderOf(d.groupOfPane(m.ResolveEditorLinks.PaneId))
		guest := c.peer != "" && !d.isLinked(c.peer)
		d.mu.Unlock()
		return d.resolveEditorLinks(m.ResolveEditorLinks, folder, guest)

	case *pb.ClientMessage_ReadEditor:
		u, err := d.editors.read(m.ReadEditor)
		if err != nil {
			return nil, err
		}
		return &pb.ServerMessage{Msg: &pb.ServerMessage_EditorUpdate{EditorUpdate: u}}, nil

	case *pb.ClientMessage_ReadDiff:
		dc, err := d.diffs.read(m.ReadDiff)
		if err != nil {
			return nil, err
		}
		return &pb.ServerMessage{Msg: &pb.ServerMessage_DiffContent{DiffContent: dc}}, nil

	case *pb.ClientMessage_ReadRepo:
		return &pb.ServerMessage{Msg: &pb.ServerMessage_RepoInfo{RepoInfo: d.readRepo(m.ReadRepo)}}, nil

	case *pb.ClientMessage_SleepPane:
		// Waits for the agent's process to be found and ended: reply then.
		id, sp := msg.Id, m.SleepPane
		go func() {
			if err := d.setPaneAsleep(c, sp); err != nil {
				c.replyErr(id, err)
				return
			}
			c.send(&pb.ServerMessage{ReplyTo: id, Msg: &pb.ServerMessage_Ok{Ok: &pb.Ok{}}})
		}()
		return nil, errDeferred

	case *pb.ClientMessage_CancelLimitResume:
		if err := d.cancelLimitResume(c, m.CancelLimitResume.PaneId); err != nil {
			return nil, err
		}
		return &pb.ServerMessage{Msg: &pb.ServerMessage_Ok{Ok: &pb.Ok{}}}, nil

	case *pb.ClientMessage_RestartPane:
		if err := d.restartPane(c, m.RestartPane); err != nil {
			return nil, err
		}
		return &pb.ServerMessage{Msg: &pb.ServerMessage_Ok{Ok: &pb.Ok{}}}, nil

	case *pb.ClientMessage_RestartAgent:
		if err := d.restartAgent(c, m.RestartAgent); err != nil {
			return nil, err
		}
		return &pb.ServerMessage{Msg: &pb.ServerMessage_Ok{Ok: &pb.Ok{}}}, nil

	case *pb.ClientMessage_HoldPane:
		// The person taking a pane over from agents (agentpresence.go);
		// agents never get here (agentCheck has no case for it).
		d.mu.Lock()
		defer d.mu.Unlock()
		return nil, d.holdPane(m.HoldPane)

	case *pb.ClientMessage_OpenWindow:
		// Open in New Window (window.go): you, or an agent showing you
		// something of its own (agentCheck).
		d.mu.Lock()
		defer d.mu.Unlock()
		return nil, d.openWindow(m.OpenWindow)

	case *pb.ClientMessage_ReadDiffFile:
		t, err := d.diffs.readFile(m.ReadDiffFile)
		if err != nil {
			return nil, err
		}
		return &pb.ServerMessage{Msg: &pb.ServerMessage_DiffFileText{DiffFileText: t}}, nil

	case *pb.ClientMessage_DiffCommand:
		return nil, d.diffs.command(m.DiffCommand)

	case *pb.ClientMessage_ListDir:
		l, err := d.files.list(m.ListDir, d.filesLimit(c, m.ListDir.PaneId))
		if err != nil {
			return nil, err
		}
		return &pb.ServerMessage{Msg: &pb.ServerMessage_DirListing{DirListing: l}}, nil

	case *pb.ClientMessage_FilesCommand:
		return nil, d.files.command(m.FilesCommand, d.filesLimit(c, m.FilesCommand.PaneId))

	case *pb.ClientMessage_ReadReview:
		rv, err := d.diffs.readReview(m.ReadReview)
		if err != nil {
			return nil, err
		}
		return &pb.ServerMessage{Msg: &pb.ServerMessage_Review{Review: rv}}, nil

	case *pb.ClientMessage_ListReviews:
		list := d.diffs.listReviews()
		if c.caller.isAgent() {
			// An agent's: those in your Groups.
			d.mu.Lock()
			list = slices.DeleteFunc(list, func(rv *pb.Review) bool { _, ok := d.groups[rv.GroupId]; return !ok })
			d.mu.Unlock()
		}
		return &pb.ServerMessage{Msg: &pb.ServerMessage_ReviewList{ReviewList: &pb.ReviewList{Reviews: list}}}, nil

	case *pb.ClientMessage_ReviewCommand:
		who := reviewer{}
		d.mu.Lock()
		if cl := c.caller; cl.isAgent() {
			who.agent, who.pane, who.name = true, cl.pane, "agent"
			if p := d.panes[cl.pane]; p != nil {
				if a := p.snapshotInfo().Agent; a != nil && a.Harness != "" {
					who.name = a.Harness
				}
			}
		} else if c.peer != "" && !d.isLinked(c.peer) {
			// Named for showing ("" would read as "You"); owning by user id.
			who.guest, who.name, who.id = true, cmp.Or(c.name, "Guest"), c.peer
		}
		group := d.groupOfPane(m.ReviewCommand.PaneId)
		d.mu.Unlock()
		r, err := d.diffs.reviewCommand(m.ReviewCommand, who, group)
		if err != nil {
			return nil, err
		}
		return &pb.ServerMessage{Msg: &pb.ServerMessage_ReviewReply{ReviewReply: r}}, nil

	case *pb.ClientMessage_SendPullRequestFailures:
		id, pane := msg.Id, m.SendPullRequestFailures.PaneId
		go func() { // off the read loop: it's typed a step at a time
			queued, err := d.sendFailures(c, pane)
			if err != nil {
				c.replyErr(id, err)
				return
			}
			c.send(&pb.ServerMessage{ReplyTo: id, Msg: &pb.ServerMessage_PullRequestFailuresReply{PullRequestFailuresReply: &pb.PullRequestFailuresReply{Queued: queued}}})
		}()
		return nil, errDeferred

	case *pb.ClientMessage_PinCommand:
		// Off the read loop: sending waits for pins still being looked up,
		// and a hover asks the page.
		who := pinWho{}
		d.mu.Lock()
		if c.peer != "" && !d.isLinked(c.peer) {
			who = pinWho{guest: true, name: cmp.Or(c.name, "Guest")}
		}
		d.mu.Unlock()
		id, pc := msg.Id, m.PinCommand
		go func() {
			r, err := d.pins.command(pc, who)
			if err != nil {
				c.replyErr(id, err)
				return
			}
			c.send(&pb.ServerMessage{ReplyTo: id, Msg: &pb.ServerMessage_PinReply{PinReply: r}})
		}()
		return nil, errDeferred

	case *pb.ClientMessage_ListFiles:
		d.mu.Lock()
		g := m.ListFiles.GroupId
		if g == "" {
			g = d.groupOfPane(m.ListFiles.PaneId)
		}
		folder := d.folderOf(g)
		d.mu.Unlock()
		l, err := d.editors.listFiles(folder, m.ListFiles.Query, int(m.ListFiles.Limit))
		if err != nil {
			return nil, err
		}
		return &pb.ServerMessage{Msg: &pb.ServerMessage_FileList{FileList: l}}, nil

	case *pb.ClientMessage_ReadLog:
		lp, err := d.logOf(m.ReadLog.PaneId)
		if err != nil {
			return nil, err
		}
		return &pb.ServerMessage{Msg: &pb.ServerMessage_LogView{LogView: lp.read(m.ReadLog)}}, nil

	case *pb.ClientMessage_ClearLog:
		lp, err := d.logOf(m.ClearLog.PaneId)
		if err != nil {
			return nil, err
		}
		lp.clear()
		return nil, nil

	case *pb.ClientMessage_AgentAnswer:
		return nil, d.answerAgent(c, msg.Id, m.AgentAnswer)

	case *pb.ClientMessage_AgentSend:
		d.mu.Lock()
		if p := d.panes[m.AgentSend.PaneId]; p != nil {
			d.keepRun(p, agentAsking(p)) // a scheduled run you've talked to stays
		}
		d.mu.Unlock()
		return nil, d.sendAgent(c, msg.Id, m.AgentSend)

	case *pb.ClientMessage_SetComposerDraft:
		return nil, d.setComposerDraft(m.SetComposerDraft)

	case *pb.ClientMessage_ShowOutput:
		return d.showOutputMsg(c, m.ShowOutput)

	case *pb.ClientMessage_SaveSchedule, *pb.ClientMessage_DeleteSchedule, *pb.ClientMessage_RunSchedule,
		*pb.ClientMessage_SetSchedulePaused, *pb.ClientMessage_SkipScheduleRun:
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.handleSchedule(c, msg)

	case *pb.ClientMessage_ScheduleWebhook:
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.scheduleWebhook(c, m.ScheduleWebhook)

	case *pb.ClientMessage_PreviewSchedule:
		return previewSchedule(m.PreviewSchedule), nil

	case *pb.ClientMessage_SlackCommand:
		return d.slackCommand(c, m.SlackCommand) // (slack.go; who may: the gates)

	case *pb.ClientMessage_CalendarEvents:
		// The Mac app's calendars (person-only, strictly: person.go).
		d.mu.Lock()
		defer d.mu.Unlock()
		if c.remote || c.peer != "" {
			return nil, errors.New("only available on this Mac")
		}
		d.calendarEvents(m.CalendarEvents)
		return nil, nil

	case *pb.ClientMessage_MacAppState:
		// What the Mac app sees for This Mac triggers (person-only, strictly: person.go).
		d.mu.Lock()
		defer d.mu.Unlock()
		if c.remote || c.peer != "" {
			return nil, errors.New("only available on this Mac")
		}
		d.macAppState(c, m.MacAppState)
		return nil, nil

	case *pb.ClientMessage_WebProcesses:
		// Which of the Mac app's WebKit processes draws which pane (webprocs.go).
		d.mu.Lock()
		defer d.mu.Unlock()
		if c.remote || c.peer != "" {
			return nil, errors.New("only available on this Mac")
		}
		d.webProcesses(c, m.WebProcesses)
		return nil, nil

	case *pb.ClientMessage_ReadAgentFile:
		return d.readAgentFile(c, m.ReadAgentFile)

	case *pb.ClientMessage_BrowserCall:
		return nil, d.browserCall(c, msg.Id, m.BrowserCall)

	case *pb.ClientMessage_SimulatorCall:
		return nil, d.simulatorCall(c, msg.Id, m.SimulatorCall)

	case *pb.ClientMessage_BrowserInput:
		return nil, d.browserInput(c, m.BrowserInput)

	case *pb.ClientMessage_BrowserMenuChoice:
		return nil, d.browsers.menuChoice(c, m.BrowserMenuChoice)

	case *pb.ClientMessage_OpenMedia:
		return d.media.open(c, m.OpenMedia)

	case *pb.ClientMessage_ServerStatus:
		return d.serverStatus(), nil

	case *pb.ClientMessage_WriteProfile:
		return d.writeProfile(m.WriteProfile)

	case *pb.ClientMessage_BrowserExtensionCommand:
		// (browserext.go.) An add downloads: answered when it's done, without
		// holding up the connection.
		if m.BrowserExtensionCommand.Action != "add" {
			return d.browserExtensionCommand(c.ctx, m.BrowserExtensionCommand)
		}
		id := msg.Id
		go func() {
			reply, err := d.browserExtensionCommand(c.ctx, m.BrowserExtensionCommand)
			if err != nil {
				reply = &pb.ServerMessage{Msg: &pb.ServerMessage_Error{Error: &pb.Error{Message: err.Error()}}}
			}
			reply.ReplyTo = id
			if id != 0 {
				c.send(reply)
			}
		}()
		return nil, errDeferred

	case *pb.ClientMessage_EndScreenSession:
		d.endScreenSessions(m.EndScreenSession)
		return nil, nil

	case *pb.ClientMessage_SetMediaView:
		v := m.SetMediaView
		if s := d.media.session(c, v.SessionId); s != nil {
			if v.MaxFps > 0 {
				s.setFPS(int(v.MaxFps))
			} else if v.PageWidth > 0 && v.PageHeight > 0 {
				d.mu.Lock()
				by, peer := c.name, c.peer
				d.mu.Unlock()
				if peer != "" {
					// Sizing the page is driving it: a guest who only views can't.
					drive := &pb.ClientMessage{Msg: &pb.ClientMessage_BrowserInput{BrowserInput: &pb.BrowserInput{PaneId: s.paneID}}}
					if _, err := c.peerCheck(drive); err != nil {
						return nil, err
					}
				}
				s.page(v.PageWidth, v.PageHeight, by)
			} else {
				s.view(v.X, v.Y, v.W, v.H, v.Aspect)
			}
		} else if r := d.media.relay(c, v.SessionId); r != nil {
			r.setView(v)
		}
		return nil, nil

	case *pb.ClientMessage_ListDisplays:
		if a := m.ListDisplays.RequestAccess; a != "" {
			d.mu.Lock()
			here := !c.remote && c.peer == "" && !c.isAgent() && !c.caller.isAgent()
			d.mu.Unlock()
			if !here {
				return nil, errors.New("only available on this Mac")
			}
		}
		// Off this connection's loop: it waits on the screen host (started
		// on demand, and on macOS's prompt when asking for access), and the
		// app's other requests shouldn't.
		id, ask := msg.Id, m.ListDisplays.RequestAccess
		go func() {
			if ask != "" {
				if _, _, err := d.requestScreenAccess(ask); err != nil {
					if id != 0 {
						c.replyErr(id, err)
					}
					return
				}
			}
			r, err := d.listDisplays(c)
			if id == 0 {
				return
			}
			if err != nil {
				c.replyErr(id, err)
				return
			}
			r.ReplyTo = id
			c.send(r)
		}()
		return nil, errDeferred

	case *pb.ClientMessage_ScreenInput:
		return nil, d.screenInput(c, m.ScreenInput)

	case *pb.ClientMessage_ScreenSnapshot:
		// Off this connection's loop, as ListDisplays: it waits on the screen host.
		id := msg.Id
		go func() {
			r, err := d.screenSnapshot(c, m.ScreenSnapshot)
			if id == 0 {
				return
			}
			if err != nil {
				c.replyErr(id, err)
				return
			}
			r.ReplyTo = id
			c.send(r)
		}()
		return nil, errDeferred

	case *pb.ClientMessage_CloseMedia:
		if s := d.media.session(c, m.CloseMedia.SessionId); s != nil {
			s.end("")
		} else if r := d.media.relay(c, m.CloseMedia.SessionId); r != nil {
			r.end("")
		}
		return nil, nil

	case *pb.ClientMessage_MediaAck:
		if s := d.media.session(c, m.MediaAck.SessionId); s != nil {
			for _, seq := range m.MediaAck.Seqs {
				s.ack(seq)
			}
			if m.MediaAck.Keyframe {
				s.wantKeyframe()
			}
		} else if r := d.media.relay(c, m.MediaAck.SessionId); r != nil && m.MediaAck.Keyframe {
			r.wantKeyframe() // frames were acked to the host on arrival
		}
		return nil, nil

	case *pb.ClientMessage_BrowserLogs:
		p, err := c.browserPane(m.BrowserLogs.PaneId)
		if err != nil {
			return nil, err
		}
		j, err := d.browsers.readLogs(p.id, m.BrowserLogs.Kind, m.BrowserLogs.Clear)
		if err != nil {
			return nil, err
		}
		return &pb.ServerMessage{Msg: &pb.ServerMessage_BrowserResult{BrowserResult: &pb.BrowserResult{Json: j}}}, nil

	case *pb.ClientMessage_BrowserNavigate:
		p, err := c.pane(m.BrowserNavigate.PaneId)
		if err != nil {
			return nil, err
		}
		if !p.isBrowser() {
			return nil, errors.New("not a browser pane")
		}
		switch a := m.BrowserNavigate.Action; a {
		case "load":
			u := BrowserURL(m.BrowserNavigate.Url)
			if isDevToolsAddress(u) {
				return nil, errors.New("open DevTools from a page (Show DevTools), not by its address")
			}
			if c.kind != "mcp" && !c.caller.isAgent() {
				d.noteTyped(p.id) // a person's address bar: it counts for more in its suggestions
			}
			d.browsers.navigate(p.id, a, u)
		case "back", "forward", "reload", "stop":
			d.browsers.navigate(p.id, a, "")
		default:
			return nil, fmt.Errorf("unknown browser action %q", a)
		}
		return nil, nil

	case *pb.ClientMessage_BrowserHistoryQuery:
		return d.browserHistory(m.BrowserHistoryQuery)

	case *pb.ClientMessage_ClearBrowsingData:
		// DevTools calls take a moment: not holding up the connection.
		id := msg.Id
		go func() {
			reply := &pb.ServerMessage{Msg: &pb.ServerMessage_Ok{Ok: &pb.Ok{}}}
			if err := d.clearBrowsingData(m.ClearBrowsingData); err != nil {
				reply = &pb.ServerMessage{Msg: &pb.ServerMessage_Error{Error: &pb.Error{Message: err.Error()}}}
			}
			reply.ReplyTo = id
			if id != 0 {
				c.send(reply)
			}
		}()
		return nil, errDeferred

	case *pb.ClientMessage_AttachPane:
		p, err := c.pane(m.AttachPane.PaneId)
		if err != nil {
			return nil, err
		}
		// Attaching again re-sends the snapshot (a guest's daemon does, for
		// each of its clients that starts viewing).
		if c.attached[p.id] == nil {
			c.forgetClosedPanes()
		}
		c.attached[p.id] = p
		p.attach(c)
		return nil, nil

	case *pb.ClientMessage_DetachPane:
		if p, ok := c.attached[m.DetachPane.PaneId]; ok {
			p.detach(c)
			delete(c.attached, p.id)
		}
		return nil, nil

	case *pb.ClientMessage_Input:
		p, err := c.pane(m.Input.PaneId)
		if err != nil {
			return nil, err
		}
		data := string(m.Input.Data)
		esc := data == "\x1b" || data == "\x1b[27u" || data == "\x1b[27;1u"
		var watch *escWatch
		if esc { // before it goes in: Claude redraws at once
			watch = d.agentHub.watchEsc(p)
		}
		asking := agentAsking(p) // before it goes in: the answer ends the asking
		resized, err := p.input(c, m.Input.Data)
		if resized {
			c.paneResized(p)
		}
		d.mu.Lock()
		c.lastInput = time.Now()
		if !pointerOnly(m.Input.Data) {
			d.agentHub.userInput(p)
		}
		d.typed(cmp.Or(c.peer, d.id.me.UserId), p.id)
		d.sshHub.noteTyped(c, p.id)
		if strings.ContainsAny(string(m.Input.Data), "\r\n") {
			d.keepRun(p, asking) // a scheduled run you've typed into stays
		}
		if esc {
			d.agentHub.interrupted(p, watch)
		}
		d.mu.Unlock()
		return nil, err

	case *pb.ClientMessage_Resize:
		p, err := c.pane(m.Resize.PaneId)
		if err != nil {
			return nil, err
		}
		if m.Resize.CellWidthPx > 0 && m.Resize.CellHeightPx > 0 {
			p.setCellSize(int(m.Resize.CellWidthPx), int(m.Resize.CellHeightPx))
		}
		if c.sized == nil {
			c.sized = map[string]*pane{}
		}
		if c.sized[p.id] == nil {
			c.forgetClosedPanes()
		}
		c.sized[p.id] = p
		if p.resize(c, m.Resize.Cols, m.Resize.Rows) {
			c.paneResized(p)
		}
		return nil, nil

	case *pb.ClientMessage_Focus:
		p, err := c.pane(m.Focus.PaneId)
		if err != nil {
			return nil, err
		}
		if p.focus(c) {
			c.paneResized(p)
		}
		d.mu.Lock()
		if c.peer == "" {
			// A guest focusing doesn't move your focus; it's their presence.
			d.focusPane(p.id, m.Focus.KeepShelved)
			c.focus = p.id
			d.peerPresence(d.id.me.UserId, p.id)
		}
		d.mu.Unlock()
		return nil, nil

	case *pb.ClientMessage_ReadPane:
		p, err := c.pane(m.ReadPane.PaneId)
		if err != nil {
			return nil, err
		}
		return &pb.ServerMessage{Msg: &pb.ServerMessage_PaneText{PaneText: &pb.PaneText{
			PaneId: p.id, Text: p.text(m.ReadPane.Scrollback),
		}}}, nil

	case *pb.ClientMessage_SignalPane:
		p, err := c.pane(m.SignalPane.PaneId)
		if err != nil {
			return nil, err
		}
		return nil, p.signal(syscall.Signal(m.SignalPane.Signal))

	case *pb.ClientMessage_SetColors:
		d.mu.Lock()
		d.setColors(m.SetColors)
		d.mu.Unlock()
		return nil, nil

	case *pb.ClientMessage_Presence:
		d.mu.Lock()
		c.presence = m.Presence
		switch {
		case c.peer != "":
			d.peerPresence(c.peer, m.Presence.FocusedPaneId)
		case m.Presence.FocusedPaneId != "":
			c.focus = m.Presence.FocusedPaneId
			d.peerPresence(d.id.me.UserId, m.Presence.FocusedPaneId)
		}
		d.presenceChanged()
		d.mu.Unlock()
		return nil, nil

	case *pb.ClientMessage_RequestGrant:
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.requestGrant(c, msg.Id, m.RequestGrant)

	case *pb.ClientMessage_RespondGrant:
		d.mu.Lock()
		defer d.mu.Unlock()
		g, ok := d.grants[m.RespondGrant.Id]
		if !ok {
			return nil, errors.New("no such grant request")
		}
		if g.person && (g.c == c || !(c.remote && c.deviceID != "") && !(!c.remote && c.peer == "" && c.personOK.Load())) {
			// What only you may do, asked from outside the app: yours to
			// answer in the app or on a paired phone, never the asker's
			// (nor another computer's).
			return nil, errAnswerInApp
		}
		g.minutes = m.RespondGrant.Minutes
		d.resolveGrant(m.RespondGrant.Id, m.RespondGrant.Decision, "")
		return nil, nil

	case *pb.ClientMessage_CreatePairing:
		d.mu.Lock()
		defer d.mu.Unlock()
		if err := d.mayShowPairingSecret(c); err != nil {
			d.audit("user", "pairing-refused", "", err.Error())
			return nil, err
		}
		p, err := d.createPairing()
		if err != nil {
			return nil, err
		}
		return &pb.ServerMessage{Msg: &pb.ServerMessage_Pairing{Pairing: p}}, nil

	case *pb.ClientMessage_ShowPairing:
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.showPairing()

	case *pb.ClientMessage_ListDevices:
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.listDevices()

	case *pb.ClientMessage_ListAudit:
		n := int(m.ListAudit.Limit)
		if n <= 0 || n > 1000 {
			n = 200
		}
		events, err := d.store.RecentAudit(n)
		if err != nil {
			return nil, err
		}
		d.mu.Lock()
		log := &pb.AuditLog{Events: d.activity(events)}
		d.mu.Unlock()
		return &pb.ServerMessage{Msg: &pb.ServerMessage_AuditLog{AuditLog: log}}, nil

	case *pb.ClientMessage_RevokeDevice:
		d.mu.Lock()
		err := d.revokeDevice(m.RevokeDevice.DeviceId)
		d.mu.Unlock()
		if err == nil {
			go d.hammockKey.forgetDevice(m.RevokeDevice.DeviceId)
		}
		return nil, err

	case *pb.ClientMessage_HammockKeyCommand:
		// The helper asks you with Touch ID: the reply waits for it.
		go func() {
			reply := &pb.ServerMessage{ReplyTo: msg.Id}
			if st, err := d.hammockKey.command(m.HammockKeyCommand); err != nil {
				reply.Msg = &pb.ServerMessage_Error{Error: &pb.Error{Message: err.Error()}}
			} else {
				reply.Msg = &pb.ServerMessage_HammockKeyStatus{HammockKeyStatus: st}
			}
			c.send(reply)
		}()
		return nil, errDeferred

	case *pb.ClientMessage_RespondHammockKey:
		// An approval replies once the helper has checked it.
		id := msg.Id
		reply := func(err error) {
			r := &pb.ServerMessage{ReplyTo: id, Msg: &pb.ServerMessage_Ok{Ok: &pb.Ok{}}}
			if err != nil {
				r.Msg = &pb.ServerMessage_Error{Error: &pb.Error{Message: err.Error()}}
			}
			if id != 0 {
				c.send(r)
			}
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		if err := d.hammockKey.respond(c, m.RespondHammockKey, reply); err != nil {
			return nil, err
		}
		return nil, errDeferred

	case *pb.ClientMessage_SetApprovalKey:
		d.mu.Lock()
		defer d.mu.Unlock()
		return nil, d.hammockKey.setApprovalKey(c, m.SetApprovalKey)

	case *pb.ClientMessage_SshSetup:
		r, err := d.sshSetup(m.SshSetup)
		if err != nil {
			return nil, err
		}
		return &pb.ServerMessage{Msg: &pb.ServerMessage_SshSetupReply{SshSetupReply: r}}, nil

	case *pb.ClientMessage_SetRemoteAccess:
		d.warmRemote()
		d.mu.Lock()
		defer d.mu.Unlock()
		return nil, d.setRemoteAccess(m.SetRemoteAccess.Enabled)

	case *pb.ClientMessage_RestartRemoteAccess:
		refreshTailscale() // (off the lock: its interface may have been created again)
		d.mu.Lock()
		defer d.mu.Unlock()
		return nil, d.restartRemote(c.auditActor())

	case *pb.ClientMessage_SetRemoteNetworks:
		return nil, d.setRemoteNetworks(m.SetRemoteNetworks)

	case *pb.ClientMessage_SwitchAgent:
		// Slow (waits for the agent to exit): reply when done without
		// blocking this connection's other requests.
		id, sw := msg.Id, m.SwitchAgent
		go func() {
			reply := &pb.ServerMessage{ReplyTo: id}
			if report, err := d.switchAgent(sw.PaneId, sw.TargetHarness); err != nil {
				reply.Msg = &pb.ServerMessage_Error{Error: &pb.Error{Message: err.Error()}}
			} else {
				reply.Msg = &pb.ServerMessage_AgentSwitched{AgentSwitched: &pb.AgentSwitched{Report: report}}
			}
			if id != 0 {
				c.send(reply)
			}
		}()
		return nil, errDeferred

	case *pb.ClientMessage_ListSessions:
		return d.listSessions(c, m.ListSessions)

	case *pb.ClientMessage_SessionExcerpts:
		// Reading a long session takes a moment: reply when done.
		id, se := msg.Id, m.SessionExcerpts
		go func() {
			reply := &pb.ServerMessage{ReplyTo: id}
			if v, err := d.sessionExcerpts(c, se); err != nil {
				reply.Msg = &pb.ServerMessage_Error{Error: &pb.Error{Message: err.Error()}}
			} else {
				reply.Msg = &pb.ServerMessage_SessionExcerpt{SessionExcerpt: v}
			}
			if id != 0 {
				c.send(reply)
			}
		}()
		return nil, errDeferred

	case *pb.ClientMessage_ReadSession:
		// A long session takes a moment to parse: reply when done.
		id, rs := msg.Id, m.ReadSession
		go func() {
			reply := &pb.ServerMessage{ReplyTo: id}
			if v, err := d.readSession(rs); err != nil {
				reply.Msg = &pb.ServerMessage_Error{Error: &pb.Error{Message: err.Error()}}
			} else {
				reply.Msg = &pb.ServerMessage_AgentView{AgentView: v}
			}
			if id != 0 {
				c.send(reply)
			}
		}()
		return nil, errDeferred

	case *pb.ClientMessage_StartAgent, *pb.ClientMessage_ListFolders:
		// Both may ask the login shell or the disk: reply when done.
		id := msg.Id
		creator := "" // an agent's (or a scoped caller's) start is its own pane
		if c.caller.isAgent() {
			creator = c.caller.pane
		}
		go func() {
			var r *pb.ServerMessage
			var err error
			if sa := msg.GetStartAgent(); sa != nil {
				r, err = d.startAgent(sa, creator)
			} else {
				r = &pb.ServerMessage{Msg: &pb.ServerMessage_FolderList{FolderList: d.listFolders(msg.GetListFolders())}}
			}
			if err != nil {
				r = &pb.ServerMessage{Msg: &pb.ServerMessage_Error{Error: &pb.Error{Message: err.Error()}}}
			}
			if id != 0 {
				r.ReplyTo = id
				c.send(r)
			}
		}()
		return nil, errDeferred

	case *pb.ClientMessage_RemoveWorktree:
		// Runs the repository's own commands (worktrees.go): reply when done.
		id := msg.Id
		go func() {
			r := &pb.ServerMessage{Msg: &pb.ServerMessage_Ok{Ok: &pb.Ok{}}}
			if err := d.removeWorktree(msg.GetRemoveWorktree(), c.reopenable()); err != nil {
				r = &pb.ServerMessage{Msg: &pb.ServerMessage_Error{Error: &pb.Error{Message: err.Error()}}}
			}
			if id != 0 {
				r.ReplyTo = id
				c.send(r)
			}
		}()
		return nil, errDeferred

	case *pb.ClientMessage_ResumeSession:
		// Converting a session can take a moment: reply when done.
		id, rs := msg.Id, m.ResumeSession
		go func() {
			reply := &pb.ServerMessage{ReplyTo: id}
			if r, err := d.resumeSession(rs); err != nil {
				reply.Msg = &pb.ServerMessage_Error{Error: &pb.Error{Message: err.Error()}}
			} else {
				reply.Msg = &pb.ServerMessage_SessionResumed{SessionResumed: r}
			}
			if id != 0 {
				c.send(reply)
			}
		}()
		return nil, errDeferred

	case *pb.ClientMessage_MoveTab:
		d.mu.Lock()
		defer d.mu.Unlock()
		return nil, d.moveTab(m.MoveTab.TabId, m.MoveTab.GroupId, int(m.MoveTab.Index))

	case *pb.ClientMessage_FloatPane:
		d.mu.Lock()
		defer d.mu.Unlock()
		return nil, d.floatPane(m.FloatPane)

	case *pb.ClientMessage_SetLayout:
		d.mu.Lock()
		defer d.mu.Unlock()
		return nil, d.setLayout(m.SetLayout.TabId, m.SetLayout.Layout)

	case *pb.ClientMessage_MergeTab:
		d.mu.Lock()
		defer d.mu.Unlock()
		return nil, d.mergeTab(m.MergeTab.TabId, m.MergeTab.IntoPaneId, m.MergeTab.Direction)

	case *pb.ClientMessage_ReplacePane:
		d.mu.Lock()
		defer d.mu.Unlock()
		p, err := d.replacePane(m.ReplacePane.PaneId, m.ReplacePane.Spec)
		if err != nil {
			return nil, err
		}
		c.madeByAgent(p.id)
		return created(p.id), nil

	case *pb.ClientMessage_BreakOutPane:
		d.mu.Lock()
		defer d.mu.Unlock()
		t, err := d.breakOutPane(m.BreakOutPane.PaneId, m.BreakOutPane.GroupId, int(m.BreakOutPane.Index))
		if err != nil {
			return nil, err
		}
		return created(t.Id), nil

	case *pb.ClientMessage_CreateInvite:
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.createInvite(m.CreateInvite)

	case *pb.ClientMessage_RevokeInvite:
		d.mu.Lock()
		defer d.mu.Unlock()
		return nil, d.revokeInvite(m.RevokeInvite.GroupId)

	case *pb.ClientMessage_RespondJoin:
		d.mu.Lock()
		defer d.mu.Unlock()
		return nil, d.respondJoin(m.RespondJoin)

	case *pb.ClientMessage_SetMember:
		d.mu.Lock()
		defer d.mu.Unlock()
		if c.peer != "" {
			// A guest leaving.
			if g := d.groups[m.SetMember.GroupId]; g != nil {
				d.setMemberRole(g, c.peer, pb.Role_ROLE_UNSPECIFIED)
				d.resendState(c)
				d.hangUpIfOutside(c, true)
				d.audit("peer:"+c.name, "left", g.Id, "")
			}
			return nil, nil
		}
		return nil, d.setMember(m.SetMember)

	case *pb.ClientMessage_StopSharing:
		d.mu.Lock()
		defer d.mu.Unlock()
		return nil, d.stopSharing(m.StopSharing.GroupId)

	case *pb.ClientMessage_SetProfile:
		d.mu.Lock()
		defer d.mu.Unlock()
		return nil, d.setProfile(m.SetProfile)

	case *pb.ClientMessage_PeerJoin:
		d.mu.Lock()
		defer d.mu.Unlock()
		if c.peer == "" {
			return nil, errors.New("only for other Macs")
		}
		return d.peerJoin(c, msg.Id, m.PeerJoin)

	case *pb.ClientMessage_JoinShared:
		return d.joinShared(c, msg.Id, m.JoinShared.Link)

	case *pb.ClientMessage_DiscoverComputers:
		id := msg.Id
		d.mu.Lock()
		d.expectLinks() // (Link a Computer is open here: a computer you're at may ask)
		d.mu.Unlock()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			r := d.discoverComputers(ctx)
			if id != 0 {
				c.send(&pb.ServerMessage{ReplyTo: id, Msg: &pb.ServerMessage_DiscoveredComputers{DiscoveredComputers: r}})
			}
		}()
		return nil, errDeferred
	case *pb.ClientMessage_LinkComputer:
		return d.linkComputer(c, msg.Id, m.LinkComputer)
	case *pb.ClientMessage_RespondLink:
		d.mu.Lock()
		defer d.mu.Unlock()
		return nil, d.respondLink(m.RespondLink)
	case *pb.ClientMessage_UnlinkComputer:
		d.mu.Lock()
		defer d.mu.Unlock()
		return nil, d.unlinkComputer(m.UnlinkComputer.UserId, m.UnlinkComputer.Forget)
	case *pb.ClientMessage_SetComputerTint:
		// Each computer's record is its own: another's colour and icon are set there.
		d.mu.Lock()
		uid := m.SetComputerTint.UserId
		if uid == "" || uid == d.id.me.UserId {
			defer d.mu.Unlock()
			return nil, d.setOwnLook(m.SetComputerTint.Tint, m.SetComputerTint.Icon)
		}
		l, name := d.linkOf(uid), d.comp.links[uid].GetRecord().GetName()
		online := l != nil && l.online
		d.mu.Unlock()
		if !d.isLinkedLocked(uid) {
			return nil, errors.New("no such linked computer")
		}
		if !online {
			return nil, fmt.Errorf("%s is offline: its icon is set there", firstNonBlank(name, "that computer"))
		}
		return l.forward(c, msg)
	// Between linked computers (links.go): each only from a computer
	// linked with this one, except the introduced link's handshake.
	case *pb.ClientMessage_IntroduceComputers:
		if c.peer == "" {
			return nil, errors.New("only for other computers")
		}
		return nil, d.takeIntroductions(c, m.IntroduceComputers)
	case *pb.ClientMessage_SshAgentCall:
		return d.sshAgentCall(c, msg.Id, m.SshAgentCall)
	case *pb.ClientMessage_SshAgentAnswer:
		return nil, d.takeSSHAnswer(c, m.SshAgentAnswer)
	case *pb.ClientMessage_PeerRecord:
		d.mu.Lock()
		defer d.mu.Unlock()
		return nil, d.takePeerRecord(c, m.PeerRecord)
	case *pb.ClientMessage_UnlinkRequest:
		if c.peer == "" {
			return nil, errors.New("only for other computers")
		}
		return d.takeUnlinkRequest(c, m.UnlinkRequest)
	case *pb.ClientMessage_PeerIntroLink:
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.peerIntroLink(c, m.PeerIntroLink)
	case *pb.ClientMessage_CreateLinkInvite:
		d.warmRemote()
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.createLinkInvite()
	case *pb.ClientMessage_PeerLinkHello:
		return d.peerLinkHelloFrom(c, msg.Id, m.PeerLinkHello)
	case *pb.ClientMessage_PeerLinkReveal:
		d.mu.Lock()
		defer d.mu.Unlock()
		if c.peer == "" {
			return nil, errors.New("only for other computers")
		}
		return d.peerLinkReveal(c, msg.Id, m.PeerLinkReveal)
	case *pb.ClientMessage_PeerLinkConfirm:
		d.mu.Lock()
		defer d.mu.Unlock()
		if c.peer == "" {
			return nil, errors.New("only for other computers")
		}
		return d.peerLinkConfirm(c, msg.Id, m.PeerLinkConfirm)

	case *pb.ClientMessage_LeaveShared:
		return nil, d.leaveShared(m.LeaveShared.GroupId)

	case *pb.ClientMessage_UploadFile:
		return nil, d.uploadFile(c, m.UploadFile)

	case *pb.ClientMessage_RegisterPush:
		d.mu.Lock()
		defer d.mu.Unlock()
		return nil, d.registerPush(c, m.RegisterPush)

	case *pb.ClientMessage_QuickReplyCommand:
		return quickReplies(m.QuickReplyCommand) // (quickreplies.go; who may: the gates)

	case *pb.ClientMessage_MoveGroup:
		d.mu.Lock()
		defer d.mu.Unlock()
		return nil, d.moveGroup(m.MoveGroup.GroupId, int(m.MoveGroup.Index))

	case *pb.ClientMessage_ClearAttention:
		d.mu.Lock()
		defer d.mu.Unlock()
		if strings.HasPrefix(m.ClearAttention.Id, bootstrapAttentionPrefix) {
			// The word that a terminal did what only you may: yours, in the
			// app (or on a phone paired before it was said), not the new
			// phone's or computer's it's about (bootstrap.go).
			if !d.mayClearBootstrap(c) {
				return nil, errAnswerInApp
			}
			d.clearBootstrapWarning()
		}
		d.clearAttention(m.ClearAttention.Id)
		return nil, nil

	case *pb.ClientMessage_ConfigWritten:
		// The Mac app, here (person-only: person.go); never a phone or
		// another computer.
		d.mu.Lock()
		peer := c.peer
		d.mu.Unlock()
		if c.remote || peer != "" {
			return nil, errors.New("only available on this Mac")
		}
		d.configWritten(m.ConfigWritten)
		return nil, nil
	}
	return nil, errors.New("unsupported message")
}

// signedIn reports whether c's messages may be audited at all: a local
// connection, or a remote one signed in as a paired device, a linked
// computer or a guest in a Group here. Not one that hasn't signed in, nor a
// stranger (a peer signed in with a key anyone can make, a member of
// nothing and not linked: share.go), whose every message anyone who can
// reach this Mac could send: what they're refused isn't written down
// (their failed sign-ins are, under limits of their own: auditSignInFailed).
// Callers hold d.mu.
func (c *conn) signedIn() bool {
	switch {
	case !c.remote:
		return true
	case !c.authed:
		return false
	case c.peer == "":
		return true // a paired device
	}
	return c.d.isLinked(c.peer) || len(c.d.scope(c.peer)) > 0
}

// A connection's refused attempts are audited refusedAuditBudget a
// refusedAuditEvery at most: beyond it, one row says how many more.
const refusedAuditBudget = 10

var refusedAuditEvery = time.Minute // (a variable for tests)

// auditRefused records that msg, an audited message from c (signed in),
// was refused with err: as an attempt ("tried to close …", state.RefusedPrefix),
// which the store keeps to a cap of its own, so refused attempts never push
// out what was done; and at most refusedAuditBudget a minute from one
// connection. Callers hold d.mu.
func (c *conn) auditRefused(msg *pb.ClientMessage, err error) {
	d := c.d
	now := time.Now()
	if now.Sub(c.refusedAt) >= refusedAuditEvery {
		c.refusedAt, c.refusedN = now, 0
	}
	if c.refusedN < refusedAuditBudget {
		c.refusedN++
		d.audit(c.auditActor(), state.RefusedPrefix+auditAction(msg), auditTarget(msg), oneLine(err.Error(), 120))
		return
	}
	if c.refusedMore++; c.refusedMore == 1 {
		// One row for the rest, once this minute is up.
		actor := c.auditActor()
		time.AfterFunc(time.Until(c.refusedAt.Add(refusedAuditEvery)), func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			if n := c.refusedMore; n > 0 {
				c.refusedMore = 0
				d.audit(actor, state.RefusedPrefix+"more", "", strconv.Itoa(n))
			}
		})
	}
}

// audited reports whether msg from c goes in the audit log: mutating
// requests made by agents (the MCP server, programs scoped as agents) and
// remote clients (paired devices, guests, linked computers), once signed
// in (finish).
func (c *conn) audited(msg *pb.ClientMessage) bool {
	if c.kind != "mcp" && !c.remote && !c.caller.isAgent() {
		return false
	}
	switch m := msg.Msg.(type) {
	case *pb.ClientMessage_ReplacePane:
		return specDevTools(m.ReplacePane.Spec) != "" // turning a pane into DevTools
	case *pb.ClientMessage_Input, *pb.ClientMessage_CreatePane, *pb.ClientMessage_CreateTab,
		*pb.ClientMessage_ClosePane, *pb.ClientMessage_CloseTab, *pb.ClientMessage_SignalPane,
		*pb.ClientMessage_BrowserNavigate, *pb.ClientMessage_AgentAnswer, *pb.ClientMessage_AgentSend, *pb.ClientMessage_SendPullRequestFailures, *pb.ClientMessage_UploadFile, *pb.ClientMessage_ClearLog, *pb.ClientMessage_StartAgent, *pb.ClientMessage_SetGroupIconImage, *pb.ClientMessage_SetGroupFolder,
		*pb.ClientMessage_ClearBrowsingData,
		*pb.ClientMessage_RemoveWorktree,
		*pb.ClientMessage_EditorPush, *pb.ClientMessage_DiffCommand, *pb.ClientMessage_ReviewCommand:
		return true
	case *pb.ClientMessage_PinCommand:
		return m.PinCommand.Action == pb.PinCommand_ACTION_SEND // typing to an agent; not pinning
	case *pb.ClientMessage_FilesCommand:
		return isFileOp(m.FilesCommand.Action) // renaming, moving, trashing; not what it shows
	case *pb.ClientMessage_EditorCommand:
		// Saving, reloading; not an agent showing you a line, or how it looks.
		switch m.EditorCommand.Action {
		case pb.EditorCommand_ACTION_SELECT, pb.EditorCommand_ACTION_SET_LANGUAGE, pb.EditorCommand_ACTION_SET_VIEW:
			return false
		}
		return true
	case *pb.ClientMessage_FloatPane:
		// Floating, docking and minimising; not every move or raise.
		switch m.FloatPane.Action {
		case pb.FloatPane_ACTION_FRAME, pb.FloatPane_ACTION_RAISE:
			return false
		}
		return true
	}
	return false
}

// browserCallMutates reports whether a DevTools method acts on the page
// (and so goes in the audit log) rather than only reading it.
func browserCallMutates(method string) bool {
	switch method {
	case "Page.captureScreenshot", "Accessibility.getFullAXTree", "DOM.getDocument", "Page.getLayoutMetrics":
		return false
	}
	return true
}

// throttleAudit keeps a guest's typing to one audit row per pane a minute.
// Callers hold d.mu.
func (c *conn) throttleAudit(msg *pb.ClientMessage) bool {
	var paneID string
	switch {
	case msg.GetInput() != nil:
		paneID = msg.GetInput().PaneId
	case msg.GetEditorPush() != nil:
		paneID = "editor:" + msg.GetEditorPush().PaneId
	default:
		return true
	}
	if c.auditAt == nil {
		c.auditAt = map[string]time.Time{}
	}
	if time.Since(c.auditAt[paneID]) < time.Minute {
		return false
	}
	c.auditAt[paneID] = time.Now()
	return true
}

func auditAction(msg *pb.ClientMessage) string {
	if msgDevTools(msg) != "" {
		return "devtools"
	}
	switch msg.Msg.(type) {
	case *pb.ClientMessage_Input:
		return "input"
	case *pb.ClientMessage_CreatePane:
		return "create-pane"
	case *pb.ClientMessage_CreateTab:
		return "create-tab"
	case *pb.ClientMessage_ClosePane:
		return "close-pane"
	case *pb.ClientMessage_CloseTab:
		return "close-tab"
	case *pb.ClientMessage_RemoveWorktree:
		return "remove-worktree"
	case *pb.ClientMessage_SignalPane:
		return "signal"
	case *pb.ClientMessage_BrowserNavigate:
		return "browse"
	case *pb.ClientMessage_ClearBrowsingData:
		return "clear-browsing-data"
	case *pb.ClientMessage_AgentAnswer:
		return "answer"
	case *pb.ClientMessage_AgentSend:
		return "message"
	case *pb.ClientMessage_UploadFile:
		return "upload"
	case *pb.ClientMessage_ClearLog:
		return "clear-log"
	case *pb.ClientMessage_FloatPane:
		return "arrange-pane"
	case *pb.ClientMessage_StartAgent:
		return "start-agent"
	case *pb.ClientMessage_SetGroupIconImage:
		return "group-picture"
	case *pb.ClientMessage_SetGroupFolder:
		return "group-folder"
	case *pb.ClientMessage_EditorPush:
		return "edit"
	case *pb.ClientMessage_PinCommand:
		return "design-notes-send"
	case *pb.ClientMessage_SendPullRequestFailures:
		return "failing-checks-send"
	case *pb.ClientMessage_ReviewCommand:
		return "review-" + strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(msg.GetReviewCommand().Action.String(), "ACTION_"), "_", "-"))
	case *pb.ClientMessage_DiffCommand:
		return "diff-" + strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(msg.GetDiffCommand().Action.String(), "ACTION_"), "_", "-"))
	case *pb.ClientMessage_EditorCommand:
		return "editor-" + strings.ToLower(strings.TrimPrefix(msg.GetEditorCommand().Action.String(), "ACTION_"))
	case *pb.ClientMessage_FilesCommand:
		return "files-" + strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(msg.GetFilesCommand().Action.String(), "ACTION_"), "_", "-"))
	}
	return "other"
}

// msgDevTools is the page msg opens DevTools for ("" if it opens none).
func msgDevTools(msg *pb.ClientMessage) string {
	switch m := msg.Msg.(type) {
	case *pb.ClientMessage_CreatePane:
		return specDevTools(m.CreatePane.Spec)
	case *pb.ClientMessage_CreateTab:
		return specDevTools(m.CreateTab.Pane)
	case *pb.ClientMessage_ReplacePane:
		return specDevTools(m.ReplacePane.Spec)
	}
	return ""
}

func auditTarget(msg *pb.ClientMessage) string {
	if page := msgDevTools(msg); page != "" {
		return page
	}
	switch m := msg.Msg.(type) {
	case *pb.ClientMessage_SetGroupIconImage:
		return m.SetGroupIconImage.GroupId
	case *pb.ClientMessage_SetGroupFolder:
		return m.SetGroupFolder.GroupId + " → " + m.SetGroupFolder.Folder
	case *pb.ClientMessage_StartAgent:
		if w := m.StartAgent.Worktree; w != "" {
			return m.StartAgent.Harness + " in a new worktree " + w + " of " + m.StartAgent.Cwd
		}
		return m.StartAgent.Harness + " in " + m.StartAgent.Cwd
	case *pb.ClientMessage_RemoveWorktree:
		return firstNonBlank(m.RemoveWorktree.Path, m.RemoveWorktree.TabId)
	case *pb.ClientMessage_EditorPush:
		return m.EditorPush.PaneId
	case *pb.ClientMessage_DiffCommand:
		return m.DiffCommand.PaneId
	case *pb.ClientMessage_FilesCommand:
		fc := m.FilesCommand
		if p := firstNonBlank(fc.Path, strings.Join(fc.Paths, ", ")); p != "" {
			return fc.PaneId + " → " + p
		}
		return fc.PaneId
	case *pb.ClientMessage_ReviewCommand:
		return firstNonBlank(m.ReviewCommand.PaneId, m.ReviewCommand.ReviewId)
	case *pb.ClientMessage_PinCommand:
		return m.PinCommand.PaneId
	case *pb.ClientMessage_SendPullRequestFailures:
		return m.SendPullRequestFailures.PaneId
	case *pb.ClientMessage_EditorCommand:
		if m.EditorCommand.Path != "" {
			return m.EditorCommand.PaneId + " → " + m.EditorCommand.Path
		}
		return m.EditorCommand.PaneId
	case *pb.ClientMessage_ClearLog:
		return m.ClearLog.PaneId
	case *pb.ClientMessage_FloatPane:
		return floatTarget(m.FloatPane)
	case *pb.ClientMessage_Input:
		return m.Input.PaneId
	case *pb.ClientMessage_CreatePane:
		return m.CreatePane.SplitPaneId
	case *pb.ClientMessage_CreateTab:
		return m.CreateTab.GroupId
	case *pb.ClientMessage_ClosePane:
		return m.ClosePane.PaneId
	case *pb.ClientMessage_CloseTab:
		return m.CloseTab.TabId
	case *pb.ClientMessage_SignalPane:
		return m.SignalPane.PaneId
	case *pb.ClientMessage_BrowserNavigate:
		return m.BrowserNavigate.PaneId
	case *pb.ClientMessage_ClearBrowsingData:
		return m.ClearBrowsingData.GroupId
	case *pb.ClientMessage_AgentAnswer:
		return m.AgentAnswer.PaneId
	case *pb.ClientMessage_AgentSend:
		return m.AgentSend.PaneId
	}
	return ""
}

// handleRemoteAuth gates remote connections: until authenticated only Hello,
// Pair and Authenticate are accepted, and local-only administration is never
// available remotely. done=true means the message was fully handled here.
func (c *conn) handleRemoteAuth(msg *pb.ClientMessage) (*pb.ServerMessage, error, bool) {
	d := c.d
	switch msg.Msg.(type) {
	case *pb.ClientMessage_Pair, *pb.ClientMessage_Authenticate, *pb.ClientMessage_PeerHello:
		// Once per connection: signing in again can't switch who it is
		// (keeping what the first one watches), nor bring back the limits
		// of one that hasn't signed in.
		d.mu.Lock()
		authed := c.authed
		d.mu.Unlock()
		if authed {
			return nil, errors.New("already signed in"), true
		}
	}
	switch m := msg.Msg.(type) {
	case *pb.ClientMessage_Hello:
		return nil, nil, false
	// A failed sign-in closes the connection (after its answer): each try
	// costs a new connection, under the limits on those (authGate).
	case *pb.ClientMessage_Pair:
		d.mu.Lock()
		defer d.mu.Unlock()
		r, err := d.pair(c, m.Pair)
		if err != nil {
			c.hangUp.Store(true)
		}
		return r, err, true
	case *pb.ClientMessage_Authenticate:
		d.mu.Lock()
		defer d.mu.Unlock()
		err := d.authenticate(c, m.Authenticate)
		if err != nil {
			c.hangUp.Store(true)
		}
		return nil, err, true
	case *pb.ClientMessage_PeerHello:
		d.mu.Lock()
		defer d.mu.Unlock()
		r, err := d.peerHello(c, m.PeerHello)
		if err != nil {
			c.hangUp.Store(true)
		}
		return r, err, true
	case *pb.ClientMessage_CreatePairing, *pb.ClientMessage_ShowPairing, *pb.ClientMessage_ListDevices, *pb.ClientMessage_RevokeDevice, *pb.ClientMessage_SetRemoteAccess, *pb.ClientMessage_RestartRemoteAccess, *pb.ClientMessage_SetRemoteNetworks,
		*pb.ClientMessage_ShutdownDaemon, *pb.ClientMessage_ListAudit, *pb.ClientMessage_BrowserCall, *pb.ClientMessage_BrowserLogs,
		*pb.ClientMessage_ServerStatus, *pb.ClientMessage_EndScreenSession, *pb.ClientMessage_WriteProfile, *pb.ClientMessage_BrowserExtensionCommand,
		*pb.ClientMessage_HammockKeyCommand, *pb.ClientMessage_SshSetup, *pb.ClientMessage_ConfigWritten, *pb.ClientMessage_HoldPane,
		*pb.ClientMessage_OpenWindow, *pb.ClientMessage_CalendarEvents, *pb.ClientMessage_MacAppState, *pb.ClientMessage_WebProcesses:
		return nil, errors.New("only available on this Mac"), true
	case *pb.ClientMessage_CreateInvite, *pb.ClientMessage_RevokeInvite, *pb.ClientMessage_StopSharing,
		*pb.ClientMessage_SetProfile, *pb.ClientMessage_JoinShared, *pb.ClientMessage_LeaveShared:
		return nil, errors.New("only available on this Mac"), true
	case *pb.ClientMessage_DiscoverComputers, *pb.ClientMessage_LinkComputer, *pb.ClientMessage_RespondLink,
		*pb.ClientMessage_UnlinkComputer, *pb.ClientMessage_CreateLinkInvite:
		return nil, errors.New("only available on this computer"), true
	case *pb.ClientMessage_SetComputerTint, *pb.ClientMessage_SshAgentCall, *pb.ClientMessage_SshAgentAnswer:
		// From a linked computer (its person picked this one's colour or icon), not a phone.
		d.mu.Lock()
		peer := c.peer
		d.mu.Unlock()
		if peer == "" {
			return nil, errors.New("only available on this computer"), true
		}
	}
	d.mu.Lock()
	authed, peer := c.authed, c.peer
	d.mu.Unlock()
	if _, ok := msg.Msg.(*pb.ClientMessage_SetMember); ok && peer == "" {
		// A guest's daemon may send it (to leave); a phone may not.
		return nil, errors.New("only available on this Mac"), true
	}
	switch msg.Msg.(type) {
	case *pb.ClientMessage_SaveSchedule, *pb.ClientMessage_DeleteSchedule, *pb.ClientMessage_ScheduleWebhook, *pb.ClientMessage_SlackCommand:
		// Making and changing schedules (and their webhooks' secrets, and
		// Slack's tokens): on a computer (here, or another of yours), not
		// a phone; a phone runs, pauses and skips them.
		d.mu.Lock()
		linked := d.isLinked(peer)
		d.mu.Unlock()
		if !linked {
			return nil, errors.New("only available on this Mac"), true
		}
	case *pb.ClientMessage_ListSessions, *pb.ClientMessage_ResumeSession, *pb.ClientMessage_ReadSession, *pb.ClientMessage_SessionExcerpts:
		// Your transcripts: your phone and your other computers may (the
		// session finder), a guest may not.
		d.mu.Lock()
		linked := d.isLinked(peer)
		d.mu.Unlock()
		if peer != "" && !linked {
			return nil, errors.New("only available on this Mac"), true
		}
	}
	if !authed {
		return nil, errors.New("not authenticated"), true
	}
	return nil, nil, false
}
