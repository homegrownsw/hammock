package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// With no daemon, whether it never ran or left its socket behind, hmk says
// what to do rather than how the connection failed.
func TestConnectWithoutADaemon(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "hmk") // short: a socket's path has a limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	t.Setenv("HMK_SOCKET", sock)
	check := func(what string) {
		if _, err := connect(context.Background()); err == nil || !strings.Contains(err.Error(), "hmk start") {
			t.Errorf("%s: %v", what, err)
		}
	}
	check("no socket")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	l.Close()
	check("a socket nothing listens on")
}
