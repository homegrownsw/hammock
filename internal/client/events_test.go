package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// floodingDaemon answers Hello, then sends more unsolicited state than
// Events holds before answering the next call: a subscribed client while
// panes elsewhere keep changing.
func floodingDaemon(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		write := func(m *pb.ServerMessage) bool {
			b, _ := proto.Marshal(m)
			return ws.Write(r.Context(), websocket.MessageBinary, b) == nil
		}
		for i := 0; ; i++ {
			_, b, err := ws.Read(r.Context())
			if err != nil {
				return
			}
			in := &pb.ClientMessage{}
			_ = proto.Unmarshal(b, in)
			if i > 0 {
				for range 5000 {
					if !write(&pb.ServerMessage{Msg: &pb.ServerMessage_State{State: &pb.StateUpdate{}}}) {
						return
					}
				}
			}
			if !write(&pb.ServerMessage{ReplyTo: in.Id, Msg: &pb.ServerMessage_HelloReply{HelloReply: &pb.HelloReply{}}}) {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	return "ws" + srv.URL[len("http"):] + "/v1"
}

// A client that only makes calls still gets its replies when the daemon
// has sent more events than Events holds (hmk --wait polling for minutes).
func TestDiscardEventsKeepsRepliesFlowing(t *testing.T) {
	c := dialFake(t, floodingDaemon(t))
	c.DiscardEvents()
	for range 2 {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err := c.Call(ctx, &pb.ClientMessage{})
		cancel()
		if err != nil {
			t.Fatalf("call after a flood of events: %v", err)
		}
	}
}
