package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

const browserExtensionUsage = "usage: hmk browser extension [ls] | add LINK|ID|FOLDER | rm ID | on|off ID"

// hmk browser extension: the extensions in every Group's browser panes.
func browserExtensions(call func(*pb.ClientMessage) (*pb.ServerMessage, error), args []string) error {
	action, ref := "list", ""
	if len(args) > 0 {
		action = args[0]
	}
	switch action {
	case "ls", "list":
		action = "list"
	case "add", "rm", "remove", "on", "off":
		if len(args) != 2 {
			return fmt.Errorf("%s", browserExtensionUsage)
		}
		ref = args[1]
		if action == "rm" {
			action = "remove"
		}
		// A folder: from here, as the daemon may run elsewhere (cwd).
		if action == "add" && (strings.HasPrefix(ref, ".") || strings.Contains(ref, string(os.PathSeparator))) && !strings.Contains(ref, "://") {
			if abs, err := filepath.Abs(ref); err == nil {
				ref = abs
			}
		}
	default:
		return fmt.Errorf("%s", browserExtensionUsage)
	}
	r, err := call(&pb.ClientMessage{Msg: &pb.ClientMessage_BrowserExtensionCommand{BrowserExtensionCommand: &pb.BrowserExtensionCommand{Action: action, Ref: ref}}})
	if err != nil {
		return err
	}
	list := r.GetBrowserExtensions()
	if a := list.GetAdded(); a != nil {
		fmt.Printf("added %s %s (%s)\n", a.Name, a.Version, a.Id)
	}
	if action != "list" {
		return nil
	}
	if len(list.GetExtensions()) == 0 {
		fmt.Println("no browser extensions (add one: hmk browser extension add LINK)")
	}
	for _, e := range list.GetExtensions() {
		from := "Chrome Web Store"
		if e.Source == "folder" {
			from = e.Origin
		}
		off := ""
		if e.Off {
			off = "  off"
		}
		fmt.Printf("%s  %s %s  (%s)%s\n", e.Id, e.Name, e.Version, from, off)
	}
	return nil
}
