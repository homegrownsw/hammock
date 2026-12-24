package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// fakeDaemon is a client of a daemon that answers Hello, then keeps reading
// (and so answering pings) if answer is set, or falls silent: a connection
// that died without a word. It's in memory, for a synctest bubble's clock.
func fakeDaemon(t *testing.T, answer bool) *Client {
	t.Helper()
	stop := make(chan struct{})
	srv := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		_, b, err := ws.Read(r.Context())
		if err != nil {
			return
		}
		hello := &pb.ClientMessage{}
		_ = proto.Unmarshal(b, hello)
		reply, _ := proto.Marshal(&pb.ServerMessage{ReplyTo: hello.Id, Msg: &pb.ServerMessage_HelloReply{HelloReply: &pb.HelloReply{}}})
		if ws.Write(r.Context(), websocket.MessageBinary, reply) != nil {
			return
		}
		if answer {
			go func() {
				for {
					if _, _, err := ws.Read(context.Background()); err != nil {
						return
					}
				}
			}()
		}
		<-stop
	}))
	t.Cleanup(func() { close(stop) })
	return dialWith(t, "ws://example.com/v1", srv.Client())
}

func dialFake(t *testing.T, url string) *Client {
	t.Helper()
	return dialWith(t, url, http.DefaultClient)
}

func dialWith(t *testing.T, url string, hc *http.Client) *Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := dialURL(ctx, url, hc, "test", "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// A daemon that stops answering is dropped within a few pings; one that
// answers stays.
func TestKeepAliveDropsSilentDaemon(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		alive, silent := fakeDaemon(t, true), fakeDaemon(t, false)
		alive.KeepAlive(15*time.Second, 5*time.Second)
		silent.KeepAlive(15*time.Second, 5*time.Second)
		select {
		case <-silent.Done():
		case <-time.After(46 * time.Second): // three pings' time
			t.Fatal("a daemon answering nothing wasn't dropped")
		}
		if _, err := silent.Call(context.Background(), &pb.ClientMessage{}); err == nil {
			t.Fatal("a call on a dropped connection went through")
		}
		select {
		case <-alive.Done():
			t.Fatal("a daemon answering its pings was dropped")
		case <-time.After(time.Hour):
		}
	})
}

// CheckAlive drops a silent daemon within its own wait, however long the
// pings' interval; one that answers stays.
func TestCheckAlive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		alive, silent := fakeDaemon(t, true), fakeDaemon(t, false)
		alive.KeepAlive(time.Hour, 5*time.Second)
		silent.KeepAlive(time.Hour, 5*time.Second)
		time.Sleep(time.Second) // (since it was last heard from: a bubble's clock stands still otherwise)
		alive.CheckAlive()
		silent.CheckAlive()
		select {
		case <-silent.Done():
		case <-time.After(6 * time.Second):
			t.Fatal("a daemon answering nothing wasn't dropped when checked")
		}
		select {
		case <-alive.Done():
			t.Fatal("a daemon answering its ping was dropped when checked")
		case <-time.After(time.Minute):
		}
	})
}
