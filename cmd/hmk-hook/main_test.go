package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/homegrownsw/hammock/internal/daemon"
	"github.com/homegrownsw/hammock/internal/hookfwd"
)

// hmk-hook sends the daemon what `hmk hook` does, prints what it prints and
// exits 0, and the daemon reads it.
func TestSendsWhatHmkHookSends(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "hmk-hook")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	// A short path: a unix socket's is limited to about 100 bytes.
	dir, err := os.MkdirTemp("", "hk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "hooks.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan []byte, 1)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(c).ReadBytes('\n')
			c.Close()
			got <- line
		}
	}()
	recv := func() []byte {
		select {
		case b := <-got:
			return b
		case <-time.After(5 * time.Second):
			t.Fatal("nothing sent")
			return nil
		}
	}
	t.Setenv("HMK_PANE_ID", "p1")
	t.Setenv("HMK_HOOK_SOCKET", sock)
	t.Setenv("GROK_HOOK_EVENT", "")

	for _, tc := range []struct {
		args    []string
		payload string
	}{
		{[]string{"claude"}, `{"session_id":"s1","hook_event_name":"PreToolUse","tool_name":"Bash"}`},
		{[]string{"gemini", "BeforeAgent"}, `{"session_id":"s2"}`},
		{[]string{"cursor"}, `{"conversation_id":"c1","hook_event_name":"stop","cursor_version":"2026.11.05"}`},
		{[]string{"codex", `{"type":"agent-turn-complete"}`}, ``},
	} {
		cmd := exec.Command(bin, tc.args...)
		cmd.Stdin = strings.NewReader(tc.payload)
		var binOut bytes.Buffer
		cmd.Stdout = &binOut
		if err := cmd.Run(); err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		fromBin := recv()

		var hmkOut bytes.Buffer
		hookfwd.Forward(tc.args, strings.NewReader(tc.payload), &hmkOut) // hmk hook's
		fromHmk := recv()

		if !bytes.Equal(fromBin, fromHmk) || binOut.String() != hmkOut.String() {
			t.Fatalf("%v: hmk-hook sent %s printing %q; hmk hook sent %s printing %q", tc.args, fromBin, binOut.String(), fromHmk, hmkOut.String())
		}
		var ev daemon.HookEvent
		if err := json.Unmarshal(fromBin, &ev); err != nil || ev.PaneID != "p1" || ev.Harness != tc.args[0] || !json.Valid(ev.Payload) {
			t.Fatalf("%v: the daemon read %+v (%v) from %s", tc.args, ev, err, fromBin)
		}
	}

	// Outside Hammock, or with Hammock away, it still answers and exits 0.
	t.Setenv("HMK_HOOK_SOCKET", filepath.Join(dir, "none.sock"))
	out, err := exec.Command(bin, "antigravity", "Stop").Output()
	if err != nil || string(out) != "{}\n" {
		t.Fatalf("Hammock away: %q, %v", out, err)
	}
}

// It links only the standard library and Hammock's leaf packages: anything
// more (the daemon's, the TUI's) runs its initialisers on every hook.
func TestLinksOnlyLeafPackages(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	leaf := map[string]bool{}
	for _, p := range []string{"cmd/hmk-hook", "internal/hookfwd", "internal/statedir", "internal/appbundle"} {
		leaf["github.com/homegrownsw/hammock/"+p] = true
	}
	for _, p := range strings.Fields(string(out)) {
		if !leaf[p] {
			t.Errorf("hmk-hook links %s", p)
		}
	}
}
