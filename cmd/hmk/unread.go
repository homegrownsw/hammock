package main

import (
	"errors"
	"fmt"
	"time"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// hmk unread, seen and remind: whether you've seen what a pane's agent
// finished, and being reminded of it later (the daemon's unread.go). Yours
// to say: the daemon refuses them to agents.
//
//	hmk unread [PANE]        back in Finished, as if you hadn't looked
//	hmk seen [PANE]          seen, without going to it
//	hmk remind WHEN [PANE]   seen, until WHEN; "off" takes the reminder away
func runUnread(w *world, call func(*pb.ClientMessage) (*pb.ServerMessage, error), args []string) error {
	cmd, rest := args[0], args[1:]
	usage := "usage: hmk " + cmd + " PANE (or run it inside a Hammock pane)"
	m := &pb.MarkAgent{Seen: cmd != "unread"}
	now := time.Now()
	var at time.Time
	if cmd == "remind" {
		usage = "usage: hmk remind 45m|2h|evening|tomorrow|HH:MM|off [PANE]"
		if len(rest) == 0 {
			return errors.New(usage)
		}
		if rest[0] != "off" {
			var err error
			if at, err = client.ParseRemindTime(rest[0], now); err != nil {
				return err
			}
			m.RemindAtUnixMs = at.UnixMilli()
		}
		rest = rest[1:]
	}
	m.PaneId = paneEnv("PANE_ID")
	if len(rest) > 1 {
		return errors.New(usage)
	}
	if len(rest) == 1 {
		var err error
		if m.PaneId, err = w.resolve(rest[0], "pane"); err != nil {
			return err
		}
	}
	if m.PaneId == "" {
		return errors.New(usage)
	}
	if _, err := call(&pb.ClientMessage{Msg: &pb.ClientMessage_MarkAgent{MarkAgent: m}}); err != nil {
		return err
	}
	if !at.IsZero() {
		fmt.Println("Reminding you " + client.WhenWords(at, now))
	}
	return nil
}
