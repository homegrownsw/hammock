package daemon

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// startHost runs a daemon with a remote listener on loopback.
func startHost(t *testing.T) (*Daemon, string) {
	t.Helper()
	return startMediaHost(t, nil)
}

// A guest only signs in to the host its invite named.
func TestPeerLinkChecksHost(t *testing.T) {
	host, _ := startHost(t)
	guest := startDaemon(t, shortDir(t))
	host.mu.Lock()
	fp, hostUser := host.remote.fingerprint, host.id.me.UserId
	host.mu.Unlock()
	addrs := host.RemoteAddrs()

	good := newLink(guest, &pb.InviteToken{Addresses: addrs, CertSha256: fp, HostUserId: hostUser})
	cl, err := good.dial()
	if err != nil {
		t.Fatalf("signing in to the right host: %v", err)
	}
	cl.Close()

	bad := newLink(guest, &pb.InviteToken{Addresses: addrs, CertSha256: fp, HostUserId: "us_0000000000000000"})
	if cl, err := bad.dial(); err == nil {
		cl.Close()
		t.Fatal("signed in to a host that isn't the invite's")
	}
}

// A host's update can't describe people it has no business describing, nor
// overwrite someone known first-hand or through another host.
func TestPeerLinkPeople(t *testing.T) {
	d := startDaemon(t, shortDir(t))
	d.mu.Lock()
	defer d.mu.Unlock()
	a := newLink(d, &pb.InviteToken{CertSha256: "aa", HostUserId: "us_a"})
	b := newLink(d, &pb.InviteToken{CertSha256: "bb", HostUserId: "us_b"})
	d.links["aa"], d.links["bb"] = a, b
	d.people["us_guest"] = &pb.Person{UserId: "us_guest", Name: "Guest"}
	a.applyLocked(&pb.StateUpdate{
		Groups: []*pb.Group{{Id: "gr_a", Members: []*pb.Member{{UserId: "us_a", Role: pb.Role_ROLE_HOST}, {UserId: "us_friend", Role: pb.Role_ROLE_DRIVER}}}},
		People: []*pb.Person{{UserId: "us_a", Name: "A"}, {UserId: "us_friend", Name: "Friend"}},
	}, false)
	b.applyLocked(&pb.StateUpdate{
		Groups: []*pb.Group{{Id: "gr_b", Members: []*pb.Member{{UserId: "us_b", Role: pb.Role_ROLE_HOST},
			{UserId: "us_friend", Role: pb.Role_ROLE_VIEWER}, {UserId: "us_guest", Role: pb.Role_ROLE_VIEWER}}}},
		People: []*pb.Person{{UserId: "us_b", Name: "B", Me: true}, {UserId: "us_friend", Name: "Impostor"},
			{UserId: "us_stranger", Name: "Stranger"}, {UserId: "us_guest", Name: "Fake guest"}, {UserId: d.id.me.UserId, Name: "Not you"}},
	}, false)
	if a.people["us_friend"].GetName() != "Friend" || b.people["us_friend"] != nil {
		t.Error("b overwrote a's person")
	}
	if b.people["us_b"] == nil || b.people["us_b"].Me || b.people["us_stranger"] != nil || b.people["us_guest"] != nil || b.people[d.id.me.UserId] != nil {
		t.Errorf("b's people: %v", b.people)
	}
}

// A host's update can't take over ids another host's link has.
func TestPeerLinkRoutes(t *testing.T) {
	d := startDaemon(t, shortDir(t))
	d.mu.Lock()
	defer d.mu.Unlock()
	a := newLink(d, &pb.InviteToken{CertSha256: "aa", HostUserId: "us_a"})
	b := newLink(d, &pb.InviteToken{CertSha256: "bb", HostUserId: "us_b"})
	d.links["aa"], d.links["bb"] = a, b
	a.applyLocked(&pb.StateUpdate{
		Groups:    []*pb.Group{{Id: "gr_a"}},
		Tabs:      []*pb.Tab{{Id: "tb_a", GroupId: "gr_a"}},
		Panes:     []*pb.Pane{{Id: "pn_a", TabId: "tb_a"}},
		Attention: []*pb.AttentionItem{{Id: "at_a", PaneId: "pn_a"}},
	}, false)
	b.applyLocked(&pb.StateUpdate{
		Groups:    []*pb.Group{{Id: "gr_a"}, {Id: "gr_b"}},
		Tabs:      []*pb.Tab{{Id: "tb_a", GroupId: "gr_b"}},
		Panes:     []*pb.Pane{{Id: "pn_a", TabId: "tb_a"}},
		Attention: []*pb.AttentionItem{{Id: "at_a", PaneId: "pn_a"}},
	}, false)
	for _, id := range []string{"gr_a", "tb_a", "pn_a", "at_a"} {
		if d.routes[id] != a {
			t.Errorf("%s rerouted", id)
		}
	}
	if d.routes["gr_b"] != b || b.groups["gr_a"] != nil || b.tabs["tb_a"] != nil || b.panes["pn_a"] != nil || b.attn["at_a"] != nil {
		t.Error("b kept a's ids")
	}
	// Its own ids it can still update.
	a.applyLocked(&pb.StateUpdate{Groups: []*pb.Group{{Id: "gr_a", Name: "Renamed"}}}, false)
	if a.groups["gr_a"].GetName() != "Renamed" {
		t.Error("a couldn't update its own Group")
	}
}

// A host's tabs, panes and what needs you stay in its own Groups: it can't
// put a pane among this Mac's, or raise Needs You for one of them.
func TestPeerLinkStaysInItsGroups(t *testing.T) {
	d := startDaemon(t, shortDir(t))
	d.mu.Lock()
	defer d.mu.Unlock()
	d.groups["gr_mine"] = &pb.Group{Id: "gr_mine"}
	d.tabs["tb_mine"] = &pb.Tab{Id: "tb_mine", GroupId: "gr_mine"}
	a := newLink(d, &pb.InviteToken{CertSha256: "aa", HostUserId: "us_a"})
	d.links["aa"] = a
	a.applyLocked(&pb.StateUpdate{
		Groups:    []*pb.Group{{Id: "gr_a"}},
		Tabs:      []*pb.Tab{{Id: "tb_a", GroupId: "gr_a"}, {Id: "tb_in_mine", GroupId: "gr_mine"}},
		Panes:     []*pb.Pane{{Id: "pn_a", TabId: "tb_a"}, {Id: "pn_in_mine", TabId: "tb_mine"}},
		Attention: []*pb.AttentionItem{{Id: "at_a", PaneId: "pn_a"}, {Id: "at_mine", PaneId: "pn_mine"}},
	}, false)
	for _, id := range []string{"tb_in_mine", "pn_in_mine", "at_mine"} {
		if d.routes[id] != nil {
			t.Errorf("%s taken", id)
		}
	}
	if a.tabs["tb_a"] == nil || a.panes["pn_a"] == nil || a.attn["at_a"] == nil {
		t.Error("the host's own were dropped")
	}
}

// rawPeer signs in to host as a guest daemon would, with a new user key.
func rawPeer(t *testing.T, host *Daemon) (*client.Client, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	host.mu.Lock()
	fp := host.remote.fingerprint
	host.mu.Unlock()
	cl, err := client.DialRemote(ctx, host.RemoteAddrs()[0], fp, "peer", "guest")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cl.Close() })
	nonce := waitEvent(t, cl, func(ev *pb.ServerMessage) bool { return ev.GetAuthChallenge() != nil }).GetAuthChallenge().Nonce
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	hostNonce := make([]byte, client.NonceSize)
	_, _ = rand.Read(hostNonce)
	if _, err := cl.Call(ctx, &pb.ClientMessage{Msg: &pb.ClientMessage_PeerHello{PeerHello: &pb.PeerHello{
		PublicKey: pub, Signature: ed25519.Sign(priv, client.AuthMessage(client.PeerAuthTag, fp, nonce)),
		Name: "Guest", DeviceName: "guest-mac", HostNonce: hostNonce,
	}}}); err != nil {
		t.Fatal(err)
	}
	return cl, userIDFor(pub)
}

// peerHelloWith signs in to host as a guest daemon with the key given,
// returning the host's answer.
func peerHelloWith(t *testing.T, host *Daemon, pub ed25519.PublicKey, priv ed25519.PrivateKey) (*client.Client, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	host.mu.Lock()
	fp := host.remote.fingerprint
	host.mu.Unlock()
	cl, err := client.DialRemote(ctx, host.RemoteAddrs()[0], fp, "peer", "guest")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cl.Close() })
	nonce := waitEvent(t, cl, func(ev *pb.ServerMessage) bool { return ev.GetAuthChallenge() != nil }).GetAuthChallenge().Nonce
	hostNonce := make([]byte, client.NonceSize)
	_, _ = rand.Read(hostNonce)
	_, err = cl.Call(ctx, &pb.ClientMessage{Msg: &pb.ClientMessage_PeerHello{PeerHello: &pb.PeerHello{
		PublicKey: pub, Signature: ed25519.Sign(priv, client.AuthMessage(client.PeerAuthTag, fp, nonce)),
		Name: "Guest", DeviceName: "guest-mac", HostNonce: hostNonce,
	}}})
	return cl, err
}

// A user id is a short hash of its key, so it's never trusted alone: a key
// other than the one on record for that id (a linked computer's, a
// guest's) doesn't sign in as it. (A real collision can't be made in a
// test: the key on record is set to another one under the same id.)
func TestPeerKeyMustMatchRecord(t *testing.T) {
	host, _ := startHost(t)
	other, _, _ := ed25519.GenerateKey(rand.Reader)

	// A linked computer's id.
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	uid := userIDFor(pub)
	host.mu.Lock()
	host.comp.links[uid] = &pb.StoredLink{Record: &pb.Computer{UserId: uid, Key: other}}
	host.mu.Unlock()
	if _, err := peerHelloWith(t, host, pub, priv); err == nil {
		t.Fatal("signed in as a linked computer with a key other than its own")
	}
	host.mu.Lock()
	host.comp.links[uid].Record.Key = pub
	host.mu.Unlock()
	if _, err := peerHelloWith(t, host, pub, priv); err != nil {
		t.Fatalf("the linked computer's own key: %v", err)
	}

	// A guest's id.
	pub, priv, _ = ed25519.GenerateKey(rand.Reader)
	uid = userIDFor(pub)
	host.mu.Lock()
	host.persist(host.store.SetSetting(personKeySetting(uid), hex.EncodeToString(other)))
	host.mu.Unlock()
	if _, err := peerHelloWith(t, host, pub, priv); err == nil {
		t.Fatal("signed in as a guest with a key other than theirs")
	}
}

// A guest's key is on record once they're let in.
func TestGuestKeyRemembered(t *testing.T) {
	host, _, _, uid, _, _, _ := sharedSetup(t, pb.Role_ROLE_VIEWER)
	host.mu.Lock()
	k := host.knownKey(uid)
	host.mu.Unlock()
	if k == nil || userIDFor(k) != uid {
		t.Fatalf("key on record: %x", k)
	}
}

// A computer asking to link must name the key it signed in with, not
// another that only hashes to its id; an introduced one likewise.
func TestLinkRequestKeyIsSigners(t *testing.T) {
	host, _ := startHost(t)
	signed, _, _ := ed25519.GenerateKey(rand.Reader)
	claimed, _, _ := ed25519.GenerateKey(rand.Reader)
	c := &conn{d: host, remote: true, authed: true, peer: userIDFor(claimed), peerKey: signed}
	host.mu.Lock()
	defer host.mu.Unlock()
	_, err := host.peerLinkHello(c, &pb.PeerLinkHello{Commitment: make([]byte, 32), Computer: &pb.Computer{
		UserId: c.peer, Key: claimed, CertSha256: "ab", Addresses: []string{"100.64.0.9:7"}}}, tsSource{})
	if err == nil || !strings.Contains(err.Error(), "isn't its own") {
		t.Fatalf("link request naming another key: %v", err)
	}
	host.comp.links["us_via"] = &pb.StoredLink{Record: &pb.Computer{UserId: "us_via"}}
	host.comp.intros[c.peer] = &intro{rec: &pb.Computer{UserId: c.peer, Key: claimed, CertSha256: "ab"},
		vias: map[string]bool{"us_via": true}, chains: map[string][]*pb.IntroHop{}}
	_, err = host.peerIntroLink(c, &pb.PeerIntroLink{Vias: []string{"us_via"}, Computer: &pb.Computer{UserId: c.peer, CertSha256: "ab"}})
	if err == nil || !strings.Contains(err.Error(), "not the computer introduced") {
		t.Fatalf("introduced link with another key: %v", err)
	}
}

// A failed sign-in closes the connection, and failures from one address
// are audited once a minute, with what they claim cut short.
func TestFailedSignInClosesAndAuditsOnce(t *testing.T) {
	host, _ := startHost(t)
	host.mu.Lock()
	fp := host.remote.fingerprint
	host.mu.Unlock()
	countFailed := func() int {
		host.mu.Lock()
		defer host.mu.Unlock()
		evs, _ := host.store.RecentAudit(1000)
		n := 0
		for _, e := range evs {
			if e.Action == "pair-rejected" || e.Action == "auth-failed" {
				n++
				if len([]rune(e.Actor)) > 80 || len(e.Target) > 256 {
					t.Errorf("audited as sent: %d, %d", len(e.Actor), len(e.Target))
				}
			}
		}
		return n
	}
	long := strings.Repeat("x", 100000)
	for i := range 3 {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		cl, err := client.DialRemote(ctx, host.RemoteAddrs()[0], fp, "ios", "x")
		if err != nil {
			t.Fatal(err)
		}
		var msg *pb.ClientMessage
		if i%2 == 0 {
			msg = &pb.ClientMessage{Msg: &pb.ClientMessage_Pair{Pair: &pb.Pair{PublicKey: make([]byte, ed25519.PublicKeySize), Secret: []byte("nope"), DeviceName: long}}}
		} else {
			msg = &pb.ClientMessage{Msg: &pb.ClientMessage_Authenticate{Authenticate: &pb.Authenticate{DeviceId: long, Signature: []byte("x")}}}
		}
		if _, err := cl.Call(ctx, msg); err == nil {
			t.Fatal("signed in with nothing")
		}
		select {
		case <-cl.Done():
		case <-time.After(3 * time.Second):
			t.Fatal("connection kept after a failed sign-in")
		}
		cl.Close()
		cancel()
	}
	if n := countFailed(); n != 1 {
		t.Fatalf("%d failures audited, want 1", n)
	}
}

// sharedSetup makes a Group with a running pane, shares it, and lets a raw
// peer in with role r.
func sharedSetup(t *testing.T, r pb.Role) (host *Daemon, h, peer *client.Client, uid, gid, tab, paneID string) {
	t.Helper()
	return sharedSetupAs(t, r, true)
}

// sharedSetupAs is sharedSetup, with a peer that subscribes or (as a
// modified guest daemon might) never does.
func sharedSetupAs(t *testing.T, r pb.Role, subscribe bool) (host *Daemon, h, peer *client.Client, uid, gid, tab, paneID string) {
	t.Helper()
	host, dir := startHost(t)
	h = dial(t, dir)
	call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_Subscribe{Subscribe: &pb.Subscribe{}}})
	gid = client.CreatedID(call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "Shared"}}}))
	tab = client.CreatedID(call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: gid,
		Pane: &pb.PaneSpec{Command: []string{"/bin/sh", "-c", "stty -echo; exec cat"}}}}}))
	host.mu.Lock()
	paneID = host.tabs[tab].FocusedPaneId
	host.mu.Unlock()
	link := call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateInvite{CreateInvite: &pb.CreateInvite{GroupId: gid}}}).GetInvite().Link
	raw, _ := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(link, "hammock://join/"))
	tok := &pb.InviteToken{}
	if err := proto.Unmarshal(raw, tok); err != nil {
		t.Fatal(err)
	}
	peer, uid = rawPeer(t, host)
	if subscribe {
		call(t, peer, &pb.ClientMessage{Msg: &pb.ClientMessage_Subscribe{Subscribe: &pb.Subscribe{}}})
	}
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := peer.Call(ctx, &pb.ClientMessage{Msg: &pb.ClientMessage_PeerJoin{PeerJoin: &pb.PeerJoin{Secret: tok.Secret}}})
		done <- err
	}()
	req := waitEvent(t, h, func(ev *pb.ServerMessage) bool { return len(ev.GetState().GetJoinRequests()) > 0 }).GetState().JoinRequests[0]
	call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_RespondJoin{RespondJoin: &pb.RespondJoin{Id: req.Id, Role: r}}})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	return
}

// noOutput fails if c gets output for paneID within a moment.
func noOutput(t *testing.T, c *client.Client, paneID string) {
	t.Helper()
	deadline := time.After(700 * time.Millisecond)
	for {
		select {
		case ev := <-c.Events:
			if ev.GetPaneOutput().GetPaneId() == paneID || ev.GetPaneSnapshot().GetPaneId() == paneID {
				t.Fatal("still streaming a pane out of reach")
			}
		case <-deadline:
			return
		}
	}
}

// Removing a guest, or moving a tab out of the shared Group, stops its
// streams, whether or not its daemon ever subscribed (a modified one needn't).
func TestRevokedPeerStopsStreaming(t *testing.T) {
	for _, how := range []string{"remove", "move", "stop", "remove-unsubscribed", "move-unsubscribed", "stop-unsubscribed"} {
		t.Run(how, func(t *testing.T) {
			how, unsub := strings.CutSuffix(how, "-unsubscribed")
			host, h, peer, uid, gid, tab, paneID := sharedSetupAs(t, pb.Role_ROLE_DRIVER, !unsub)
			enc := &fakeEncoder{d: host, s: map[string]*fakeSession{}}
			host.media.sourceFor = func(*pane) frameSource { return enc }
			call(t, peer, &pb.ClientMessage{Msg: &pb.ClientMessage_OpenMedia{OpenMedia: &pb.OpenMedia{PaneId: paneID, InBand: true}}})
			call(t, peer, &pb.ClientMessage{Msg: &pb.ClientMessage_AttachPane{AttachPane: &pb.AttachPane{PaneId: paneID}}})
			call(t, peer, &pb.ClientMessage{Msg: &pb.ClientMessage_WatchAgent{WatchAgent: &pb.WatchAgent{PaneId: paneID, Watch: true}}})
			call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_Input{Input: &pb.Input{PaneId: paneID, Data: []byte("before\n")}}})
			waitOutput(t, peer, paneID, "before")
			switch how {
			case "remove":
				call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_SetMember{SetMember: &pb.SetMember{GroupId: gid, UserId: uid}}})
			case "move":
				other := client.CreatedID(call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "Private"}}}))
				call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_MoveTab{MoveTab: &pb.MoveTab{TabId: tab, GroupId: other}}})
			case "stop":
				call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_StopSharing{StopSharing: &pb.StopSharing{GroupId: gid}}})
			}
			time.Sleep(100 * time.Millisecond)
			for len(peer.Events) > 0 {
				<-peer.Events
			}
			call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_Input{Input: &pb.Input{PaneId: paneID, Data: []byte("after\n")}}})
			noOutput(t, peer, paneID)
			// The watch may linger (for a quick return), but not with the peer on it.
			host.mu.Lock()
			w := host.agentWatches[paneID]
			host.mu.Unlock()
			if w != nil {
				w.mu.Lock()
				n := len(w.conns)
				w.mu.Unlock()
				if n > 0 {
					t.Fatal("still watching the agent of a pane out of reach")
				}
			}
			for deadline := time.Now().Add(3 * time.Second); len(host.media.matching(func(*mediaSession) bool { return true })) > 0; time.Sleep(10 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("still sending video of a pane out of reach")
				}
			}
		})
	}
}

// A guest in no Group here any more is disconnected (after the update that
// says so).
func TestRemovedPeerDisconnected(t *testing.T) {
	for _, unsub := range []bool{false, true} {
		_, h, peer, uid, gid, _, _ := sharedSetupAs(t, pb.Role_ROLE_VIEWER, !unsub)
		call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_SetMember{SetMember: &pb.SetMember{GroupId: gid, UserId: uid}}})
		select {
		case <-peer.Done():
		case <-time.After(3 * time.Second):
			t.Fatalf("removed guest (subscribed %v) still connected", !unsub)
		}
	}
	// Leaving its last Group: the answer arrives, then the connection goes.
	_, _, peer, uid, gid, _, _ := sharedSetup(t, pb.Role_ROLE_VIEWER)
	call(t, peer, &pb.ClientMessage{Msg: &pb.ClientMessage_SetMember{SetMember: &pb.SetMember{GroupId: gid, UserId: uid}}})
	select {
	case <-peer.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("guest that left still connected")
	}
}

// A log pane moved out of a guest's Group stops sending it entries (the
// guest, still in that Group, stays connected).
func TestRevokedPeerStopsLogView(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("ENV", "")
	host, h, peer, _, gid, _, _ := sharedSetup(t, pb.Role_ROLE_VIEWER)
	ltab := client.CreatedID(call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: gid,
		Pane: &pb.PaneSpec{Log: &pb.LogSource{Kind: "command", Command: []string{`i=0; while true; do echo "INFO line $i"; i=$((i+1)); sleep 0.05; done`}}}}}}))
	host.mu.Lock()
	logPane := host.tabs[ltab].FocusedPaneId
	host.mu.Unlock()
	call(t, peer, &pb.ClientMessage{Msg: &pb.ClientMessage_WatchLog{WatchLog: &pb.WatchLog{PaneId: logPane, Watch: true}}})
	waitEvent(t, peer, func(ev *pb.ServerMessage) bool {
		v := ev.GetLogView()
		return v.GetPaneId() == logPane && !v.Replace && len(v.Entries) > 0
	})
	other := client.CreatedID(call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "Private"}}}))
	call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_MoveTab{MoveTab: &pb.MoveTab{TabId: ltab, GroupId: other}}})
	time.Sleep(200 * time.Millisecond)
	for len(peer.Events) > 0 {
		<-peer.Events
	}
	deadline := time.After(time.Second)
	for {
		select {
		case ev, ok := <-peer.Events:
			if !ok {
				t.Fatal("a guest still in a Group was disconnected")
			}
			if v := ev.GetLogView(); v.GetPaneId() == logPane && len(v.Entries) > 0 {
				t.Fatal("still sending log entries of a pane out of reach")
			}
		case <-deadline:
			return
		}
	}
}

// Toggling every float acts on the tab named, so a guest can't do it to a
// tab outside its Group by naming a pane inside it.
func TestPeerFloatToggleAllChecksTab(t *testing.T) {
	_, h, peer, _, _, tab, paneID := sharedSetup(t, pb.Role_ROLE_DRIVER)
	other := client.CreatedID(call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "Private"}}}))
	private := client.CreatedID(call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: other,
		Pane: &pb.PaneSpec{Command: []string{"/bin/sh", "-c", "exec cat"}}}}}))
	toggle := func(paneID, tabID string) error {
		_, err := peer.Call(context.Background(), &pb.ClientMessage{Msg: &pb.ClientMessage_FloatPane{FloatPane: &pb.FloatPane{
			Action: pb.FloatPane_ACTION_TOGGLE_ALL, PaneId: paneID, TabId: tabID}}})
		return err
	}
	if err := toggle(paneID, private); err == nil {
		t.Fatal("toggled the floats of a tab outside the Group, naming a pane inside it")
	}
	if err := toggle("", private); err == nil {
		t.Fatal("toggled the floats of a tab outside the Group")
	}
	if err := toggle("", tab); err != nil {
		t.Fatalf("toggling its own tab's floats: %v", err)
	}
	m := &pb.ClientMessage{Msg: &pb.ClientMessage_FloatPane{FloatPane: &pb.FloatPane{Action: pb.FloatPane_ACTION_TOGGLE_ALL, PaneId: paneID, TabId: private}}}
	if got := msgTarget(m); got != private {
		t.Fatalf("routed by %q, not the tab", got)
	}
}

// A guest reads agent files only for an agent it's watching itself.
func TestPeerReadAgentFileNeedsWatch(t *testing.T) {
	_, h, peer, _, _, _, paneID := sharedSetup(t, pb.Role_ROLE_VIEWER)
	call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_WatchAgent{WatchAgent: &pb.WatchAgent{PaneId: paneID, Watch: true}}})
	_, err := peer.Call(context.Background(), &pb.ClientMessage{Msg: &pb.ClientMessage_ReadAgentFile{ReadAgentFile: &pb.ReadAgentFile{PaneId: paneID, Ref: "file:/etc/hosts"}}})
	if err == nil || !strings.Contains(err.Error(), "not watching") {
		t.Fatalf("read without watching: %v", err)
	}
}

// A viewer gets only images from the agent view, by their content; a
// driver gets any file the session referenced.
func TestViewerReadsOnlyImages(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	png := []byte("\x89PNG\r\n\x1a\n0000")
	src := write("main.go", []byte("package main"))
	disguised := write("secret.png", []byte("-----BEGIN OPENSSH PRIVATE KEY-----"))
	shot := write("shot.dat", png)
	for _, tc := range []struct {
		path          string
		viewer, ok    bool
		wantMediaType string
	}{
		{src, true, false, ""},
		{disguised, true, false, ""},
		{shot, true, true, "image/png"},
		{src, false, true, "text/"},
		{disguised, false, true, "image/png"},
	} {
		mt, _, err := readReferencedFile(tc.path, tc.viewer)
		if (err == nil) != tc.ok || (tc.ok && !strings.HasPrefix(mt, tc.wantMediaType)) {
			t.Errorf("%s (viewer %v): %q, %v", filepath.Base(tc.path), tc.viewer, mt, err)
		}
		if !tc.ok && tc.viewer && err != errViewerFile {
			t.Errorf("%s: %v, want the viewer's message", filepath.Base(tc.path), err)
		}
	}
}

// The agent view reads only regular files, of agentFileLimit at most: a
// device would never end (/dev/zero reports a size of 0) and a FIFO would
// block the connection for good.
func TestReferencedFileOnlyRegular(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	big := filepath.Join(dir, "big.log")
	if err := os.WriteFile(big, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, agentFileLimit+1); err != nil { // sparse
		t.Fatal(err)
	}
	fits := filepath.Join(dir, "fits.log")
	if err := os.WriteFile(fits, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(fits, agentFileLimit); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path       string
		viewer, ok bool
	}{
		{"/dev/zero", false, false},
		{"/dev/zero", true, false},
		{"/dev/null", false, false},
		{fifo, false, false},
		{fifo, true, false},
		{dir, false, false},
		{big, false, false},
		{fits, false, true},
		{fits, true, false}, // zeros aren't an image: refused before the rest is read
	} {
		done := make(chan error, 1)
		go func() {
			_, data, err := readReferencedFile(tc.path, tc.viewer)
			if err == nil && len(data) != agentFileLimit {
				t.Errorf("%s: read %d bytes", tc.path, len(data))
			}
			done <- err
		}()
		select {
		case err := <-done:
			if (err == nil) != tc.ok {
				t.Errorf("%s (viewer %v): %v", filepath.Base(tc.path), tc.viewer, err)
			}
			if tc.viewer && tc.path == fits && err != errViewerFile {
				t.Errorf("%s: %v, want the viewer's message", filepath.Base(tc.path), err)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("%s (viewer %v): blocked", tc.path, tc.viewer)
		}
	}
}

// Before signing in, a remote connection learns nothing about the host, can
// only send small messages, must sign in quickly, and only a few may wait.
func TestRemotePreAuthLimits(t *testing.T) {
	host, _ := startHost(t)
	host.mu.Lock()
	fp := host.remote.fingerprint
	host.mu.Unlock()
	addr := host.RemoteAddrs()[0]
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dialRaw := func() (*client.Client, error) { return client.DialRemote(ctx, addr, fp, "ios", "x") }

	c, err := dialRaw()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	hr := call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Hello{Hello: &pb.Hello{ProtocolVersion: 1}}}).GetHelloReply()
	if hr.HostName != "" || hr.UserId != "" {
		t.Fatalf("unauthenticated hello learned %q %q", hr.HostName, hr.UserId)
	}
	// A big message before signing in ends the connection.
	_ = c.Send(ctx, &pb.ClientMessage{Msg: &pb.ClientMessage_Pair{Pair: &pb.Pair{Secret: make([]byte, 2<<20)}}})
	select {
	case <-c.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("oversized pre-auth message accepted")
	}

	// Only so many may wait from one address.
	var waiting []*client.Client
	for range maxPreAuthPerIP {
		c, err := dialRaw()
		if err != nil {
			t.Fatal(err)
		}
		waiting = append(waiting, c)
	}
	if c, err := dialRaw(); err == nil {
		c.Close()
		t.Fatal("more unauthenticated connections than allowed")
	}
	for _, c := range waiting {
		c.Close()
	}
	// …and a slot frees once one goes.
	ok := false
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if c, err := dialRaw(); err == nil {
			c.Close()
			ok = true
			break
		}
	}
	if !ok {
		t.Fatal("slots never freed")
	}
}

func TestRemoteAuthTimeout(t *testing.T) {
	old := authTimeout
	authTimeout = 300 * time.Millisecond
	defer func() { authTimeout = old }()
	host, _ := startHost(t)
	host.mu.Lock()
	fp := host.remote.fingerprint
	host.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	idle, err := client.DialRemote(ctx, host.RemoteAddrs()[0], fp, "ios", "x")
	if err != nil {
		t.Fatal(err)
	}
	defer idle.Close()
	signedIn, _ := rawPeer(t, host)
	select {
	case <-idle.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("an unauthenticated connection stayed open")
	}
	select {
	case <-signedIn.Done():
		t.Fatal("a signed-in connection was closed")
	case <-time.After(500 * time.Millisecond):
	}
}

// A peer that signs in without being a member or asking to join leaves no
// trace on disk, in the audit log or with your clients.
func TestStrangerPeerLeavesNoTrace(t *testing.T) {
	host, dir := startHost(t)
	h := dial(t, dir)
	call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_Subscribe{Subscribe: &pb.Subscribe{}}})
	_, uid := rawPeer(t, host)
	host.mu.Lock()
	_, inPeople := host.people[uid]
	recs, _ := host.store.Records("person")
	host.mu.Unlock()
	if inPeople || recs[uid] != nil {
		t.Fatal("stranger remembered")
	}
	events, _ := host.store.RecentAudit(50)
	for _, e := range events {
		if e.Action == "connected" {
			t.Fatal("stranger audited")
		}
	}
	for _, p := range call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_Subscribe{Subscribe: &pb.Subscribe{}}}).GetState().People {
		if p.UserId == uid {
			t.Fatal("stranger published")
		}
	}
}

// Once approved, a guest is remembered.
func TestApprovedPeerRemembered(t *testing.T) {
	host, _, _, uid, _, _, _ := sharedSetup(t, pb.Role_ROLE_VIEWER)
	host.mu.Lock()
	defer host.mu.Unlock()
	recs, _ := host.store.Records("person")
	if host.people[uid].GetName() != "Guest" || recs[uid] == nil || host.strangers[uid] != nil {
		t.Fatal("approved guest not remembered")
	}
}

// A join request tells the host about the guest's key: its fingerprint,
// whether it's new, and whether a name it's seen comes with another key.
func TestJoinKeyCheck(t *testing.T) {
	host, _, _, uid, _, _, _ := sharedSetup(t, pb.Role_ROLE_VIEWER)
	host.mu.Lock()
	defer host.mu.Unlock()
	fp, isNew, other := host.joinKeyCheck(uid, "Guest")
	if want := keyFingerprint(uid); fp != want || len(fp) != 19 || isNew || other {
		t.Fatalf("known key: %q %v %v (want %q)", fp, isNew, other, want)
	}
	if _, isNew, other := host.joinKeyCheck("us_0123456789abcdef", " guest "); !isNew || !other {
		t.Fatalf("a known name with a new key: new %v, other key %v", isNew, other)
	}
	if _, isNew, other := host.joinKeyCheck("us_0123456789abcdef", "Someone Else"); !isNew || other {
		t.Fatalf("a new person: new %v, other key %v", isNew, other)
	}
	if fp := keyFingerprint("us_3f2a91c07be41d05"); fp != "3f2a 91c0 7be4 1d05" {
		t.Fatalf("fingerprint %q", fp)
	}
}

// Where a remote connection may come from: listening on a chosen network's
// own address, anything that reached it (routed there, as a forwarded port
// is); at a Tailscale address, only Tailscale; listening on a wildcard,
// only Tailscale; on explicit addresses (tests), Tailscale and loopback.
func TestRemoteSourceOK(t *testing.T) {
	d := &Daemon{}
	for _, tc := range []struct {
		src, local string
		explicit   bool
		ok         bool
	}{
		{"100.101.102.103", "100.86.1.1", false, true},
		{"fd7a:115c:a1e0::1", "fd7a:115c:a1e0::2", false, true},
		{"192.168.1.30", "100.86.1.1", false, false},  // at Tailscale's address, from elsewhere
		{"192.168.1.30", "192.168.1.20", false, true}, // a chosen local network
		{"203.0.113.9", "192.168.1.20", false, true},  // a forwarded port
		{"192.168.1.30", "", false, false},            // a wildcard: Tailscale only
		{"192.168.1.20", "127.0.0.1", true, false},
		{"127.0.0.1", "", false, false},
		{"127.0.0.1", "127.0.0.1", true, true},
		{"100.128.0.1", "100.86.1.1", false, false},
	} {
		d.cfg.RemoteListen = nil
		if tc.explicit {
			d.cfg.RemoteListen = []string{"127.0.0.1:0"}
		}
		if got := d.remoteSourceOK(net.ParseIP(tc.src), net.ParseIP(tc.local)); got != tc.ok {
			t.Errorf("%s at %s (explicit %v): %v", tc.src, tc.local, tc.explicit, got)
		}
	}
}

// A guest can't claim one of this Mac's panes asked for something.
func TestPeerCantClaimPanes(t *testing.T) {
	host, _, peer, _, _, tab, paneID := sharedSetup(t, pb.Role_ROLE_DRIVER)
	r := call(t, peer, &pb.ClientMessage{Msg: &pb.ClientMessage_CreatePane{CreatePane: &pb.CreatePane{SplitPaneId: paneID,
		Spec: &pb.PaneSpec{Command: []string{"/bin/sh", "-c", "exec cat"}, CreatedByPaneId: paneID}}}})
	host.mu.Lock()
	defer host.mu.Unlock()
	p := host.panes[client.CreatedID(r)]
	if p == nil || p.snapshotInfo().CreatedByPaneId != "" || p.tabID() != tab {
		t.Fatalf("pane %v", p.snapshotInfo())
	}
}

// An agent's finish is news to you while only a guest has its pane in front,
// and seen when you, or another of your computers, does.
func TestGuestLookingIsNotYou(t *testing.T) {
	host, h, peer, uid, _, _, paneID := sharedSetup(t, pb.Role_ROLE_VIEWER)
	show := func(c *client.Client, on bool) {
		t.Helper()
		call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_Presence{Presence: &pb.Presence{Foreground: on, VisiblePaneIds: []string{paneID}, FocusedPaneId: paneID}}})
	}
	finish := func(who string, want bool) {
		t.Helper()
		hook(host, paneID, "UserPromptSubmit", map[string]any{"prompt": "go"})
		hook(host, paneID, "Stop", map[string]any{"last_assistant_message": "done"})
		host.mu.Lock()
		defer host.mu.Unlock()
		if seen, item := host.panes[paneID].snapshotInfo().Agent.GetSeen(), host.attention["at_"+paneID]; seen != want || (item == nil) != want {
			t.Errorf("%s looking: seen %v, item %v", who, seen, item)
		}
	}
	show(peer, true)
	finish("a guest", false)
	show(h, true)
	finish("you", true)
	show(h, false)
	host.mu.Lock()
	host.comp.links[uid] = &pb.StoredLink{}
	host.mu.Unlock()
	finish("you, at a linked computer,", true)
	host.mu.Lock()
	delete(host.comp.links, uid)
	host.mu.Unlock()
}

// In a shared Group you watched an agent finish in: it's seen here, whatever
// its host's owner has seen, until it has something new to say.
func TestGuestSeesFinishItWatched(t *testing.T) {
	d := startDaemon(t, shortDir(t))
	d.mu.Lock()
	defer d.mu.Unlock()
	const working, idle, asks, failed = pb.AgentState_AGENT_STATE_WORKING, pb.AgentState_AGENT_STATE_IDLE,
		pb.AgentState_AGENT_STATE_NEEDS_INPUT, pb.AgentState_AGENT_STATE_ERRORED
	// What the host says of its pane: item, when what needs you was raised (0: nothing does).
	type says struct {
		state   pb.AgentState
		since   int64
		summary string
		item    int64
		limit   bool
	}
	link := func(linked bool) *peerLink {
		clear(d.routes) // as in a daemon just started
		l := newLink(d, &pb.InviteToken{HostUserId: "us_host"})
		l.linked = linked
		return l
	}
	c := &conn{d: d}
	d.conns[c] = struct{}{}
	defer delete(d.conns, c)
	var l *peerLink
	host := func(what string, watching, full bool, h says, seen, item bool) {
		t.Helper()
		c.presence = &pb.Presence{Foreground: watching, VisiblePaneIds: []string{"pn_s"}}
		u := linkedState(full, h.state)
		u.Panes[0].Agent = &pb.Agent{Harness: "claude", State: h.state, StateSinceUnixMs: h.since, Summary: h.summary}
		if h.limit {
			u.Panes[0].Agent.LimitResume = &pb.LimitResume{}
		}
		u.Attention[0].CreatedUnixMs = h.item
		if h.item == 0 {
			u.Attention = nil
		}
		l.applyLocked(u, false)
		if s, a := l.panes["pn_s"].Agent.Seen, l.attn["at_pn_s"]; s != seen || (a != nil) != item {
			t.Errorf("%s: seen %v, item %v", what, s, a)
		}
	}
	const watching, away, full, part = true, false, true, false

	l = link(false)
	host("working", watching, full, says{working, 1, "", 0, false}, false, false)
	host("watched", watching, part, says{idle, 2, "Done", 2, false}, true, false)
	host("then away", away, part, says{idle, 2, "Done", 0, false}, true, false)
	host("reconnected", away, full, says{idle, 2, "Done", 2, false}, true, false)
	// This daemon restarted.
	l.save(true)
	cache, _ := d.store.Records("peercache")
	l = link(false)
	l.restore(cache[linkKey(l.tok)], nil)
	host("after a restart", away, full, says{idle, 2, "Done", 2, false}, true, false)
	// A background task's turn, which raises nothing.
	host("a background turn", away, part, says{working, 3, "", 0, false}, false, false)
	host("and its end", away, part, says{idle, 4, "Still fine", 0, false}, true, false)
	host("reconnected again", away, full, says{idle, 4, "Still fine", 2, false}, true, false)
	host("something new", away, part, says{idle, 4, "Tests pass too", 5, false}, false, true)
	host("looked at later", watching, part, says{idle, 4, "Tests pass too", 0, false}, false, true)
	host("a question", watching, part, says{asks, 6, "May I?", 6, false}, false, true)

	l = link(false)
	host("working again", watching, full, says{working, 1, "", 0, false}, false, false)
	host("its usage limit", watching, part, says{failed, 2, "Limit", 2, true}, true, false)
	host("going on", away, part, says{failed, 2, "Limit", 0, false}, false, false)
	host("put off", away, part, says{failed, 2, "Limit", 0, true}, true, false)
	host("a failure", watching, part, says{failed, 3, "API error", 3, false}, false, true)

	// Another of your computers knows itself what you've watched.
	l = link(true)
	host("working, linked", watching, full, says{working, 1, "", 0, false}, false, false)
	host("finished, linked", watching, part, says{idle, 2, "Done", 2, false}, false, true)
}

// Turning off a link turns away those still waiting on it.
func TestRevokeInviteEndsPendingJoins(t *testing.T) {
	host, dir := startHost(t)
	h := dial(t, dir)
	call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_Subscribe{Subscribe: &pb.Subscribe{}}})
	gid := client.CreatedID(call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "Shared"}}}))
	link := call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateInvite{CreateInvite: &pb.CreateInvite{GroupId: gid}}}).GetInvite().Link
	raw, _ := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(link, "hammock://join/"))
	tok := &pb.InviteToken{}
	_ = proto.Unmarshal(raw, tok)
	peer, _ := rawPeer(t, host)
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := peer.Call(ctx, &pb.ClientMessage{Msg: &pb.ClientMessage_PeerJoin{PeerJoin: &pb.PeerJoin{Secret: tok.Secret}}})
		done <- err
	}()
	waitEvent(t, h, func(ev *pb.ServerMessage) bool { return len(ev.GetState().GetJoinRequests()) > 0 })
	call(t, h, &pb.ClientMessage{Msg: &pb.ClientMessage_RevokeInvite{RevokeInvite: &pb.RevokeInvite{GroupId: gid}}})
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("join answered yes")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("join still waiting")
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	if len(host.joins) != 0 {
		t.Fatal("join request left behind")
	}
}

// A host's text reaches your clipboard only in answer to your own copy on
// its page, just now, once.
func TestHostClipboardOnlyAnswersCopy(t *testing.T) {
	d := startDaemon(t, shortDir(t))
	d.mu.Lock()
	defer d.mu.Unlock()
	l := newLink(d, &pb.InviteToken{CertSha256: "aa", HostUserId: "us_a"})
	c := &conn{d: d}
	l.inputs["pn_web"] = c
	if l.clipboardTo("pn_web") != nil {
		t.Fatal("clipboard set unasked")
	}
	l.askedCopy(c, &pb.ClientMessage{Msg: &pb.ClientMessage_BrowserInput{BrowserInput: &pb.BrowserInput{PaneId: "pn_web", Op: "key"}}})
	if l.clipboardTo("pn_web") != nil {
		t.Fatal("clipboard set after a key that isn't a copy")
	}
	l.askedCopy(c, &pb.ClientMessage{Msg: &pb.ClientMessage_BrowserInput{BrowserInput: &pb.BrowserInput{PaneId: "pn_web", Op: "copy"}}})
	if l.clipboardTo("pn_web") != c {
		t.Fatal("a copy's answer didn't arrive")
	}
	if l.clipboardTo("pn_web") != nil {
		t.Fatal("one copy answered twice")
	}
	l.askedCopy(c, &pb.ClientMessage{Msg: &pb.ClientMessage_BrowserMenuChoice{BrowserMenuChoice: &pb.BrowserMenuChoice{PaneId: "pn_web", Index: 2}}})
	l.copyAsk["pn_web"] = []copyRequest{{c, time.Now().Add(-time.Minute)}}
	if l.clipboardTo("pn_web") != nil {
		t.Fatal("answered long after the copy")
	}
}

// Sizing a browser page is driving it: a guest who only views can't.
func TestPeerPageSizeNeedsDrive(t *testing.T) {
	for _, role := range []pb.Role{pb.Role_ROLE_VIEWER, pb.Role_ROLE_DRIVER} {
		t.Run(role.String(), func(t *testing.T) {
			host, _, peer, _, _, _, paneID := sharedSetupAs(t, role, true)
			pe := &pageEncoder{fakeEncoder: &fakeEncoder{d: host, s: map[string]*fakeSession{}}}
			host.media.sourceFor = func(*pane) frameSource { return pe }
			sid := call(t, peer, &pb.ClientMessage{Msg: &pb.ClientMessage_OpenMedia{OpenMedia: &pb.OpenMedia{PaneId: paneID, InBand: true}}}).GetMediaTicket().SessionId
			_, err := callErr(t, peer, &pb.ClientMessage{Msg: &pb.ClientMessage_SetMediaView{SetMediaView: &pb.SetMediaView{SessionId: sid, PageWidth: 393, PageHeight: 700}}})
			pages, _ := pe.got()
			if drives := role == pb.Role_ROLE_DRIVER; drives != (err == nil) || drives != (len(pages) == 1) {
				t.Fatalf("err %v, pages %q", err, pages)
			}
		})
	}
}

// A viewer opening a diff, files or editor pane is refused for its role
// before the path is looked at: nothing (git included) runs on its behalf,
// and the answer says nothing of the host's folders.
func TestViewerRefusedBeforePathChecks(t *testing.T) {
	_, _, peer, _, gid, _, paneID := sharedSetup(t, pb.Role_ROLE_VIEWER)
	specs := map[string]*pb.PaneSpec{
		"diff":   {Diff: &pb.DiffOpen{Repo: "/"}},
		"files":  {Files: &pb.FilesOpen{Root: "/"}},
		"editor": {Editor: &pb.EditorOpen{Path: "/etc/hosts"}},
	}
	for name, spec := range specs {
		msgs := []*pb.ClientMessage{
			{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: gid, Pane: spec}}},
			{Msg: &pb.ClientMessage_CreatePane{CreatePane: &pb.CreatePane{SplitPaneId: paneID, Spec: spec}}},
			{Msg: &pb.ClientMessage_ReplacePane{ReplacePane: &pb.ReplacePane{PaneId: paneID, Spec: spec}}},
		}
		for _, m := range msgs {
			_, err := try(peer, m)
			if err == nil || !strings.Contains(err.Error(), "not drive it") {
				t.Errorf("%s, %T: %v, want the viewer's refusal", name, m.Msg, err)
			}
		}
	}
}
