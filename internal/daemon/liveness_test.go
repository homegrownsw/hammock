package daemon

import (
	"context"
	"crypto/rand"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// lossyProxy forwards TCP to target. dropAll makes the connections through
// it now go silent, both ways, without closing (a network that went away
// under them); refuse turns new ones away (the host out of reach).
type lossyProxy struct {
	ln     net.Listener
	target string

	mu     sync.Mutex
	refuse bool
	conns  []*lossyConn
}

type lossyConn struct {
	a, b net.Conn
	mu   sync.Mutex
	dead bool
	slow time.Duration // held back for each 32 KB, each way
}

func startLossyProxy(t *testing.T, target string) *lossyProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &lossyProxy{ln: ln, target: target}
	t.Cleanup(func() {
		ln.Close()
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, c := range p.conns {
			c.a.Close()
			c.b.Close()
		}
	})
	go func() {
		for {
			a, err := ln.Accept()
			if err != nil {
				return
			}
			p.mu.Lock()
			refuse := p.refuse
			p.mu.Unlock()
			if refuse {
				a.Close()
				continue
			}
			b, err := net.Dial("tcp", target)
			if err != nil {
				a.Close()
				continue
			}
			c := &lossyConn{a: a, b: b}
			p.mu.Lock()
			p.conns = append(p.conns, c)
			p.mu.Unlock()
			go c.pipe(a, b)
			go c.pipe(b, a)
		}
	}()
	return p
}

func (c *lossyConn) pipe(from, to net.Conn) {
	buf := make([]byte, 32<<10)
	for {
		n, err := from.Read(buf)
		if err != nil {
			to.Close()
			return
		}
		c.mu.Lock()
		dead, slow := c.dead, c.slow
		c.mu.Unlock()
		time.Sleep(slow * time.Duration(n) / time.Duration(len(buf)))
		if dead {
			continue // read and dropped: nothing comes back up the other side
		}
		if _, err := to.Write(buf[:n]); err != nil {
			from.Close()
			return
		}
	}
}

func (p *lossyProxy) addr() string { return p.ln.Addr().String() }

func (p *lossyProxy) dropAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		c.mu.Lock()
		c.dead = true
		c.mu.Unlock()
	}
}

// setSlow makes the connections through it now slow: each 32 KB takes d.
func (p *lossyProxy) setSlow(d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		c.mu.Lock()
		c.slow = d
		c.mu.Unlock()
	}
}

func (p *lossyProxy) setRefuse(on bool) {
	p.mu.Lock()
	p.refuse = on
	p.mu.Unlock()
}

// setLinkTimings shortens the liveness intervals for the daemons a test
// starts next (not parallel).
func setLinkTimings(t *testing.T, every, within, redial time.Duration) {
	oldEvery, oldWithin := linkPingEvery, linkCheckWithin
	oldRedial, oldMax := peerRedial, peerRedialMax
	linkPingEvery, linkCheckWithin = every, within
	peerRedial, peerRedialMax = redial, redial
	t.Cleanup(func() {
		linkPingEvery, linkCheckWithin = oldEvery, oldWithin
		peerRedial, peerRedialMax = oldRedial, oldMax
	})
}

// guestLinkVia makes guest a link to host through p, kept (a join waiting)
// and running.
func guestLinkVia(t *testing.T, guest, host *Daemon, p *lossyProxy) *peerLink {
	t.Helper()
	host.mu.Lock()
	tok := &pb.InviteToken{HostName: "host", Addresses: []string{p.addr()}, CertSha256: host.remote.fingerprint, HostUserId: host.id.me.UserId}
	host.mu.Unlock()
	guest.mu.Lock()
	l := newLink(guest, tok)
	l.pending = 1 // (so it isn't tidied away: in no Group there)
	guest.links[linkKey(tok)] = l
	guest.mu.Unlock()
	go l.run()
	t.Cleanup(l.close)
	return l
}

func waitOnline(t *testing.T, d *Daemon, l *peerLink, want bool, within time.Duration, what string) time.Duration {
	t.Helper()
	start := time.Now()
	for deadline := start.Add(within); ; time.Sleep(10 * time.Millisecond) {
		d.mu.Lock()
		on := l.online
		d.mu.Unlock()
		if on == want {
			return time.Since(start)
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within %v", what, within)
		}
	}
}

// remoteConns is the host's remote clients now.
func remoteConns(d *Daemon) map[*conn]bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := map[*conn]bool{}
	for c := range d.conns {
		if c.remote {
			out[c] = true
		}
	}
	return out
}

// A link whose connection goes silent (the network went away under it,
// TCP none the wiser) is noticed within a few pings on both ends: the
// guest shows the host offline and dials again, and the host drops the
// guest's connection.
func TestLinkNoticesSilentConnection(t *testing.T) {
	setLinkTimings(t, 200*time.Millisecond, 200*time.Millisecond, 100*time.Millisecond)
	host, _ := startHost(t)
	guest := startDaemon(t, shortDir(t))
	p := startLossyProxy(t, host.RemoteAddrs()[0])
	l := guestLinkVia(t, guest, host, p)
	waitOnline(t, guest, l, true, 10*time.Second, "the link didn't come up")
	before := remoteConns(host)
	if len(before) == 0 {
		t.Fatal("the host has no remote client")
	}

	p.dropAll()
	// Two pings' silence, noticed at the next: 3 intervals (600ms) at most.
	took := waitOnline(t, guest, l, false, 3*time.Second, "the guest didn't notice the silent host")
	t.Logf("guest noticed in %v", took)
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		now := remoteConns(host)
		kept := false
		for c := range before {
			kept = kept || now[c]
		}
		if !kept {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the host didn't drop the silent guest")
		}
	}
	waitOnline(t, guest, l, true, 5*time.Second, "the link didn't come back")
}

// When the network changes (or the computer wakes), a live link is checked
// at once, without waiting for its next ping, and a link waiting to dial
// again dials now, not after its backoff.
func TestKickChecksAndRedials(t *testing.T) {
	// Pings and redials an hour apart: only the kick can do it in time.
	setLinkTimings(t, time.Hour, 300*time.Millisecond, time.Hour)
	host, _ := startHost(t)
	guest := startDaemon(t, shortDir(t))
	p := startLossyProxy(t, host.RemoteAddrs()[0])
	p.setRefuse(true)
	l := guestLinkVia(t, guest, host, p)
	time.Sleep(500 * time.Millisecond) // (its first dial refused: now waiting an hour)
	p.setRefuse(false)
	guest.kickLinks("test")
	waitOnline(t, guest, l, true, 5*time.Second, "a kick didn't dial again")
	cl, err := l.connected(context.Background(), 5*time.Second) // (online is shown a moment before)
	if err != nil {
		t.Fatal(err)
	}

	p.dropAll()
	start := time.Now()
	guest.kickLinks("test")
	select {
	case <-cl.Done():
		t.Logf("noticed in %v", time.Since(start))
	case <-time.After(3 * time.Second):
		t.Fatal("a kick didn't notice the silent host")
	}
	// Dialled again at once (it may be back already: offline only a moment).
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if again, err := l.connected(context.Background(), 0); err == nil && again != cl {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the link didn't dial again at once after its check failed")
		}
	}
}

func TestSlept(t *testing.T) {
	if slept(5*time.Second, 5*time.Second) || slept(5100*time.Millisecond, 5*time.Second) {
		t.Fatal("awake taken for asleep")
	}
	// The wall clock ran on a minute that the monotonic one didn't.
	if !slept(65*time.Second, 5*time.Second) {
		t.Fatal("a minute asleep not noticed")
	}
}

// A host that's off is dialled again and again: your clients hear it went
// offline once, with nobody shown online or typing there, and its cache is
// written once.
func TestOfflineHostToldOnce(t *testing.T) {
	d := startDaemon(t, shortDir(t))
	d.mu.Lock()
	defer d.mu.Unlock()
	l := newLink(d, &pb.InviteToken{HostName: "Studio", HostUserId: "us_studio", CertSha256: "cert_studio"})
	l.online = true
	d.links["cert_studio"] = l
	l.applyLocked(&pb.StateUpdate{Full: true, Groups: []*pb.Group{{Id: "gp_s", Name: "S", MyRole: pb.Role_ROLE_DRIVER,
		Members: []*pb.Member{{UserId: "us_studio", Role: pb.Role_ROLE_OWNER, Online: true, Typing: true}}}}}, true)

	var told []*pb.StateUpdate
	c := &conn{d: d, subscribed: true, out: make(chan outMsg, 16), cancel: func() {}}
	d.conns[c] = struct{}{}
	defer delete(d.conns, c)
	offline := func() {
		d.mu.Unlock()
		l.setOffline()
		d.mu.Lock()
		for len(c.out) > 0 {
			if u := (<-c.out).GetState(); len(u.GetGroups()) > 0 {
				told = append(told, u)
			}
		}
	}
	offline()
	if len(told) != 1 || !told[0].Groups[0].Offline {
		t.Fatalf("going offline: told %v", told)
	}
	if m := told[0].Groups[0].Members[0]; m.Online || m.Typing {
		t.Errorf("told a member of an offline Group is there: %v", m)
	}
	saved := l.savedAt
	offline()
	offline()
	if len(told) != 1 || l.savedAt != saved {
		t.Errorf("still offline: told %d times, cache saved again: %v", len(told), l.savedAt != saved)
	}
}

// A big message on a slow link (a file sent from a phone) takes longer to
// come than silence is allowed: whoever's taking it doesn't count the sender
// gone meanwhile.
func TestSlowMessageIsNotSilence(t *testing.T) {
	setLinkTimings(t, 500*time.Millisecond, 500*time.Millisecond, 100*time.Millisecond)
	host, _ := startHost(t)
	linkPingEvery = time.Hour // the sender's: as a phone, it doesn't ping while it sends
	guest := startDaemon(t, shortDir(t))
	p := startLossyProxy(t, host.RemoteAddrs()[0])
	l := guestLinkVia(t, guest, host, p)
	waitOnline(t, guest, l, true, 10*time.Second, "the link didn't come up")
	cl, err := l.connected(context.Background(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	p.setSlow(90 * time.Millisecond)
	// 2.5 s of it, that can't be made smaller (under the 1 MB a guest in no Group here may send).
	data := make([]byte, 7<<17)
	_, _ = rand.Read(data)
	ctx, cancel := context.WithTimeout(context.Background(), slow(30*time.Second))
	defer cancel()
	start := time.Now()
	r, err := cl.Call(ctx, &pb.ClientMessage{Msg: &pb.ClientMessage_UploadFile{UploadFile: &pb.UploadFile{PaneId: "pn_none", Name: "a.bin", Data: data}}})
	took := time.Since(start)
	select {
	case <-cl.Done():
		t.Fatalf("the link was dropped after %v: %v, %v", took, r, err)
	default:
	}
	if took < 2000*time.Millisecond {
		t.Fatalf("sent in %v: not slow enough to tell", took)
	}
}

// This computer renamed while a link dials (for -race).
func TestRenameWhileDialling(t *testing.T) {
	d := startDaemon(t, shortDir(t))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close() // nobody there: each dial fails at once
	l := newLink(d, &pb.InviteToken{HostName: "Studio", HostUserId: "us_studio", CertSha256: "cert_studio", Addresses: []string{addr}})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 50 {
			if cl, err := l.dial(); err == nil {
				cl.Close()
				t.Error("dialled a computer that isn't there")
			}
		}
	}()
	for i := 0; ; i++ {
		select {
		case <-done:
			return
		default:
		}
		d.mu.Lock()
		name := "Mac " + strconv.Itoa(i%2)
		err := d.setProfile(&pb.SetProfile{Name: "Sam", DeviceName: &name})
		d.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	}
}

// A link that comes up just as something asks for it gives its client, never
// none without an error.
func TestConnectedAsTheLinkComesUp(t *testing.T) {
	for range 200_000 {
		l := &peerLink{ready: make(chan struct{}), stop: make(chan struct{})}
		go func() {
			l.cmu.Lock()
			l.cl = &client.Client{}
			close(l.ready)
			l.cmu.Unlock()
		}()
		if cl, err := l.connected(context.Background(), time.Minute); cl == nil {
			t.Fatalf("no client, error %v", err)
		}
	}
}
