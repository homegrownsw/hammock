package main

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// The MCP server's connection is subscribed (the first fetch subscribes
// it), so after one full state the daemon's updates keep a copy of the
// world current, and a tool call needn't fetch all of it again.
//
// Updates reach the client in the order the daemon sent them, before any
// reply sent after them: an update the daemon published before answering
// a call (a pane it made) is in Events once that call returns, and world()
// takes everything in Events before it answers. While follow runs for a
// connection, it alone reads Events, waiting on it, and applies each update
// under liveWorld.mu before taking the next; world() asks it to take all
// that's waiting (it may be holding one not yet applied) rather than read
// Events itself, so updates are always applied in order.

// liveWorld is the world kept current from the connection's updates.
type liveWorld struct {
	mu      sync.Mutex
	c       *client.Client // the connection w came from
	w       *world         // nil until fetched
	version uint64         // the newest update in w
	at      time.Time      // when w was last fetched whole
	// Updates taken from Events while there was no w (a fetch on its way),
	// applied after it when newer; more than maxEarly, and it fetches again.
	early    []*pb.StateUpdate
	overflow bool
	// The connection follow is reading, and how to ask it to take what's
	// waiting: it closes the channel sent once it has.
	following *client.Client
	takeReq   chan chan struct{}
}

const (
	liveRefetch = 30 * time.Second // fetched whole again this often, whatever came
	maxEarly    = 1024
)

// follow takes c's updates as they come, until it's done.
func (l *liveWorld) follow(c *client.Client) {
	req := make(chan chan struct{})
	l.mu.Lock()
	l.following, l.takeReq = c, req
	l.mu.Unlock()
	for {
		select {
		case m, ok := <-c.Events:
			l.mu.Lock()
			if !ok { // the connection ended
				if l.c == c {
					l.w, l.c = nil, nil
				}
				if l.following == c {
					l.following, l.takeReq = nil, nil
				}
				l.mu.Unlock()
				return
			}
			l.take(c, m)
			l.mu.Unlock()
		case done := <-req:
			l.mu.Lock()
			l.drain(c)
			l.mu.Unlock()
			close(done)
		}
	}
}

// takeWaiting has every update now waiting in c's Events taken: by follow,
// if it's reading c. Callers don't hold l.mu.
func (l *liveWorld) takeWaiting(c *client.Client) {
	l.mu.Lock()
	if l.following != c {
		l.drain(c)
		l.mu.Unlock()
		return
	}
	req := l.takeReq
	l.mu.Unlock()
	done := make(chan struct{})
	select {
	case req <- done:
		<-done
	case <-c.Done(): // (follow has taken all there was, or is about to drop it)
	}
}

// drain takes every update waiting in c's Events. Callers hold l.mu, and
// are follow or there's no follow for c.
func (l *liveWorld) drain(c *client.Client) {
	for {
		select {
		case m, ok := <-c.Events:
			if !ok {
				return
			}
			l.take(c, m)
		default:
			return
		}
	}
}

// take applies an update from c's Events. Callers hold l.mu.
func (l *liveWorld) take(c *client.Client, m *pb.ServerMessage) {
	u := m.GetState()
	if u == nil {
		return // output, snapshots: not the world
	}
	switch {
	case l.c != c:
		// Not the connection the world is from (or none yet).
		if len(l.early) < maxEarly {
			l.early = append(l.early, u)
		} else {
			l.overflow = true
		}
	case u.Version > l.version:
		l.w.apply(u)
		l.version = u.Version
	}
}

// get returns a copy of the world as c's updates have it, fetching it
// whole first if there's none yet (or it's from another connection, or
// it's due).
func (l *liveWorld) get(ctx context.Context, c *client.Client) (*world, error) {
	l.takeWaiting(c)
	l.mu.Lock()
	if l.c == c && l.w != nil && time.Since(l.at) < liveRefetch {
		w := l.w.clone()
		l.mu.Unlock()
		return w, nil
	}
	l.early, l.overflow = nil, false
	l.mu.Unlock()

	// Off the lock: Events must keep being read meanwhile, or a full
	// buffer would hold up the reply.
	st, err := subscribe(ctx, c)
	if err != nil {
		return nil, err
	}
	w := newWorld()
	w.apply(st)

	l.takeWaiting(c) // (into early, unless l.c is still c)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.overflow {
		l.early, l.overflow = nil, false
		return w, nil // too much came meanwhile: this answer, and fetch again next time
	}
	l.c, l.w, l.version, l.at = c, w, st.Version, time.Now()
	for _, u := range l.early {
		if u.Version > l.version {
			l.w.apply(u)
			l.version = u.Version
		}
	}
	l.early = nil
	return l.w.clone(), nil
}

func newWorld() *world {
	return &world{tabs: map[string]*pb.Tab{}, panes: map[string]*pb.Pane{}, people: map[string]*pb.Person{}}
}

// clone copies w's maps and lists, sharing their messages (apply replaces
// a message, never changes one).
func (w *world) clone() *world {
	c := *w
	c.groups, c.attn, c.grants, c.joins = slices.Clone(w.groups), slices.Clone(w.attn), slices.Clone(w.grants), slices.Clone(w.joins)
	c.linkReqs, c.schedules, c.closed = slices.Clone(w.linkReqs), slices.Clone(w.schedules), slices.Clone(w.closed)
	c.tabs, c.panes, c.people = maps.Clone(w.tabs), maps.Clone(w.panes), maps.Clone(w.people)
	return &c
}

// upsert puts each of add in list in place of the one with its id, or
// after the others, and takes out those whose ids are in gone.
func upsert[T any](list []T, add []T, gone []string, id func(T) string) []T {
	for _, x := range add {
		if i := slices.IndexFunc(list, func(y T) bool { return id(y) == id(x) }); i >= 0 {
			list[i] = x
		} else {
			list = append(list, x)
		}
	}
	if len(gone) > 0 {
		list = slices.DeleteFunc(list, func(y T) bool { return slices.Contains(gone, id(y)) })
	}
	return list
}

// apply takes a state update: a full one replaces everything.
func (w *world) apply(u *pb.StateUpdate) {
	if u.Full {
		*w = *newWorld()
	}
	w.groups = upsert(w.groups, u.Groups, u.DeletedGroupIds, (*pb.Group).GetId)
	slices.SortStableFunc(w.groups, func(a, b *pb.Group) int { return cmp.Compare(a.Order, b.Order) })
	for _, t := range u.Tabs {
		w.tabs[t.Id] = t
	}
	for _, id := range u.DeletedTabIds {
		delete(w.tabs, id)
	}
	for _, p := range u.Panes {
		w.panes[p.Id] = p
	}
	for _, id := range u.DeletedPaneIds {
		delete(w.panes, id)
	}
	w.attn = upsert(w.attn, u.Attention, u.ClearedAttentionIds, (*pb.AttentionItem).GetId)
	w.grants = upsert(w.grants, u.Grants, u.ResolvedGrantIds, (*pb.GrantRequest).GetId)
	w.joins = upsert(w.joins, u.JoinRequests, u.ResolvedJoinIds, (*pb.JoinRequest).GetId)
	for _, p := range u.People {
		w.people[p.UserId] = p
	}
	if u.Computers != nil {
		w.computers = u.Computers
	}
	w.linkReqs = upsert(w.linkReqs, u.LinkRequests, u.ResolvedLinkIds, (*pb.LinkRequest).GetId)
	w.schedules = upsert(w.schedules, u.Schedules, u.DeletedScheduleIds, (*pb.Schedule).GetId)
	if len(u.ClosedGroups)+len(u.ForgottenClosedGroupIds) > 0 {
		closedID := func(c *pb.ClosedGroup) string { return c.GetGroup().GetId() }
		w.closed = upsert(w.closed, u.ClosedGroups, u.ForgottenClosedGroupIds, closedID)
		slices.SortStableFunc(w.closed, func(a, b *pb.ClosedGroup) int { return cmp.Compare(b.ClosedUnixMs, a.ClosedUnixMs) })
	}
}
