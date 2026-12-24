package main

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// fastWait makes --wait's polling and redialling instant for a test.
func fastWait(t *testing.T, within time.Duration) {
	t.Helper()
	poll, redial, back := waitPoll, waitRedial, waitBackWithin
	waitPoll, waitRedial, waitBackWithin = time.Millisecond, time.Millisecond, within
	t.Cleanup(func() { waitPoll, waitRedial, waitBackWithin = poll, redial, back })
}

// The daemon restarting while a --wait command runs (an update): hmk
// connects again and still exits with the command's own status.
func TestWaitSurvivesDaemonRestart(t *testing.T) {
	fastWait(t, time.Minute)
	dropped := errors.New("failed to get reader: EOF")
	calls, up := 0, true
	fetch := func(context.Context) (*pb.Pane, error) {
		calls++
		switch {
		case !up:
			return nil, dropped
		case calls == 2:
			up = false // the daemon goes away
			return nil, dropped
		case calls < 2:
			return &pb.Pane{Id: "pn_1"}, nil
		default:
			return &pb.Pane{Id: "pn_1", Exited: true, ExitStatus: 3}, nil
		}
	}
	tries := 0
	redial := func(context.Context) error {
		tries++
		if tries < 3 {
			return errors.New("connection refused") // still restarting
		}
		up = true
		return nil
	}
	var status exitStatus
	if err := waitPane(context.Background(), "pn_1", nil, fetch, redial); !errors.As(err, &status) || status != 3 {
		t.Fatalf("got %v, want the command's exit status 3", err)
	}
}

// A daemon that doesn't come back ends the wait, saying so.
func TestWaitGivesUpWhenDaemonStaysAway(t *testing.T) {
	fastWait(t, 20*time.Millisecond)
	fetch := func(context.Context) (*pb.Pane, error) { return nil, errors.New("EOF") }
	redial := func(context.Context) error { return errors.New("connection refused") }
	if err := waitPane(context.Background(), "pn_1", nil, fetch, redial); err == nil {
		t.Fatal("waited forever for a daemon that's gone")
	}
}

// An error straight after connecting again is the daemon's answer: not
// retried forever.
func TestWaitDoesNotRetryTheDaemonsError(t *testing.T) {
	fastWait(t, time.Minute)
	redials := 0
	fetch := func(context.Context) (*pb.Pane, error) { return nil, errors.New("refused") }
	redial := func(context.Context) error { redials++; return nil }
	if err := waitPane(context.Background(), "pn_1", nil, fetch, redial); err == nil || redials != 1 {
		t.Fatalf("got %v after %d redials, want an error after one", err, redials)
	}
}

// --wait ends as soon as the daemon says the pane has, not at its next look.
func TestWaitLooksWhenThePaneEnds(t *testing.T) {
	events, changed := make(chan *pb.ServerMessage, 4), make(chan struct{}, 1)
	go watchPane(events, "pn_1", changed)
	say := func(u *pb.StateUpdate) {
		events <- &pb.ServerMessage{Msg: &pb.ServerMessage_State{State: u}}
	}
	looks := 0
	fetch := func(context.Context) (*pb.Pane, error) {
		if looks++; looks > 1 {
			return &pb.Pane{Id: "pn_1", Exited: true, ExitStatus: 3}, nil
		}
		say(&pb.StateUpdate{Panes: []*pb.Pane{{Id: "pn_2", Exited: true}, {Id: "pn_1", Title: "building"}}})
		say(&pb.StateUpdate{Panes: []*pb.Pane{{Id: "pn_1", Exited: true}}})
		return &pb.Pane{Id: "pn_1"}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second) // well within waitPoll
	defer cancel()
	var status exitStatus
	if err := waitPane(ctx, "pn_1", changed, fetch, nil); !errors.As(err, &status) || status != 3 || looks != 2 {
		t.Fatalf("got %v after %d looks, want exit status 3 after 2", err, looks)
	}
	// Nothing to look at when another pane ends; gone, or the connection is: look.
	for _, c := range []struct {
		update *pb.StateUpdate
		want   bool
	}{
		{&pb.StateUpdate{DeletedPaneIds: []string{"pn_2"}}, false},
		{&pb.StateUpdate{DeletedPaneIds: []string{"pn_1"}}, true},
	} {
		say(c.update)
		select {
		case <-changed:
			if !c.want {
				t.Errorf("looked for %v", c.update)
			}
		case <-time.After(map[bool]time.Duration{false: 50 * time.Millisecond, true: 5 * time.Second}[c.want]):
			if c.want {
				t.Errorf("didn't look for %v", c.update)
			}
		}
	}
	close(events)
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Error("didn't look when the connection ended")
	}
}

// wait_for_pane's new_output_only: a PASS from the last run doesn't count,
// the next one does, and so does one after the screen was cleared.
func TestNewMatch(t *testing.T) {
	re := regexp.MustCompile("(?m)PASS|FAIL")
	m, seen := newMatch(re, "$ npm test\nPASS\n$ ", -1)
	if m != "" || seen != 1 {
		t.Fatalf("first look: got %q, %d; want nothing new, 1 seen", m, seen)
	}
	if m, seen = newMatch(re, "$ npm test\nPASS\n$ npm test\nrunning", seen); m != "" {
		t.Fatalf("old PASS matched again: %q", m)
	}
	if m, _ = newMatch(re, "$ npm test\nPASS\n$ npm test\nrunning\nFAIL", seen); m != "FAIL" {
		t.Fatalf("got %q, want the new FAIL", m)
	}
	// Cleared: nothing matches, which is the new baseline.
	if m, seen = newMatch(re, "$ npm test\nrunning", seen); m != "" || seen != 0 {
		t.Fatalf("after clear: got %q, %d", m, seen)
	}
	if m, _ = newMatch(re, "$ npm test\nrunning\nPASS", seen); m != "PASS" {
		t.Fatalf("after clear: got %q, want PASS", m)
	}
}
