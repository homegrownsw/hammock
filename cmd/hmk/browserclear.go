package main

import (
	"fmt"
	"strings"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

const clearDataUsage = "usage: hmk browser clear-data [GROUP] [--history] [--cookies] [--cache]"

// hmk browser clear-data: a Group's browser history, cookies and site data,
// and cached files (all three unless some are named), this pane's Group's
// unless another is named.
func clearBrowsingData(call func(*pb.ClientMessage) (*pb.ServerMessage, error), w *world, args []string) error {
	m := &pb.ClearBrowsingData{}
	ref := ""
	for _, a := range args {
		switch a {
		case "--history":
			m.History = true
		case "--cookies":
			m.Cookies = true
		case "--cache":
			m.Cache = true
		default:
			if strings.HasPrefix(a, "-") || ref != "" {
				return fmt.Errorf("%s", clearDataUsage)
			}
			ref = a
		}
	}
	if !m.History && !m.Cookies && !m.Cache {
		m.History, m.Cookies, m.Cache = true, true, true
	}
	if ref == "" {
		if m.GroupId = w.groupOfPane(paneEnv("PANE_ID")); m.GroupId == "" {
			return fmt.Errorf("%s (outside a pane, name the Group)", clearDataUsage)
		}
	} else {
		id, err := w.resolve(ref, "group")
		if err != nil {
			return err
		}
		m.GroupId = id
	}
	if _, err := call(&pb.ClientMessage{Msg: &pb.ClientMessage_ClearBrowsingData{ClearBrowsingData: m}}); err != nil {
		return err
	}
	fmt.Println("cleared")
	return nil
}
