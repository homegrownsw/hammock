package daemon

import (
	"slices"
	"testing"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// An agent on another computer and its subagent are watched apart: letting
// one go leaves the other, and each view goes only to those watching it.
func TestRemoteAgentViewsWatchedApart(t *testing.T) {
	l := newLink(nil, &pb.InviteToken{})
	mac, phone := &conn{}, &conn{}
	watch := func(c *conn, sub string, on bool) bool {
		return l.noteWatch(c, &pb.WatchAgent{PaneId: "pn_1", SubagentId: sub, Watch: on})
	}
	watch(mac, "", true)
	watch(mac, "sub", true)
	watch(phone, "", true)
	if to := l.agentViewTo(&pb.AgentView{PaneId: "pn_1", SubagentId: "sub"}); !slices.Equal(to, []*conn{mac}) {
		t.Errorf("the subagent's view goes to %d, want only the one watching it", len(to))
	}
	if !watch(mac, "sub", false) {
		t.Error("the host isn't told that no one watches the subagent")
	}
	if to := l.agentViewTo(&pb.AgentView{PaneId: "pn_1"}); len(to) != 2 {
		t.Errorf("the agent's view goes to %d, want both", len(to))
	}
	if watch(phone, "", false) {
		t.Error("the host is told to stop while one still watches")
	}
}
