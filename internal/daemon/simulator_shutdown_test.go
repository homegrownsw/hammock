package daemon

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestSimulatorBarrierAfterClose: the shutdown op waits on a barrier after closing
// the pane, so the host has torn the pane down before the device goes (a
// device shut down under a pane's teardown crashed the host). The host
// answers a barrier after the lines before it, and the answer reaches ask.
func TestSimulatorBarrierAfterClose(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	ln, err := net.Listen("unix", SimulatorSocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var mu sync.Mutex
	var got []string
	go func() { // a stand-in host: records lines, answers barriers
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		sc := bufio.NewScanner(c)
		for sc.Scan() {
			var m struct {
				T   string `json:"t"`
				Seq int    `json:"seq"`
			}
			if json.Unmarshal(sc.Bytes(), &m) != nil {
				continue
			}
			mu.Lock()
			got = append(got, m.T)
			mu.Unlock()
			if m.T == "barrier" {
				fmt.Fprintf(c, `{"t":"barrierResult","seq":%d}`+"\n", m.Seq)
			}
		}
	}()
	h := d.simulators
	h.path = "stand-in" // found, so run dials the socket above
	h.ensure()
	for i := 0; ; i++ {
		h.mu.Lock()
		up := h.c != nil
		h.mu.Unlock()
		if up {
			break
		}
		if i > 200 {
			t.Fatal("never connected to the stand-in host")
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.close("p1", "")
	if _, err := h.ask(map[string]any{"t": "barrier"}, 2*time.Second); err != nil {
		t.Fatalf("barrier: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || got[0] != "close" || got[1] != "barrier" {
		t.Fatalf("host saw %v, want [close barrier]", got)
	}
}

// Test devices' UDIDs.
const (
	devA = "0A6E2F10-0000-4000-8000-00000000000A"
	devB = "0A6E2F10-0000-4000-8000-00000000000B"
	devC = "0A6E2F10-0000-4000-8000-00000000000C"
	devD = "0A6E2F10-0000-4000-8000-00000000000D"
)

// fakeSims stands in for this Mac's processes and simctl shutdown, for the
// simulator shutdown tests (package variables: not parallel).
type fakeSims struct {
	mu    sync.Mutex
	procs []string
	err   error
	down  []string
}

func (f *fakeSims) set(procs ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.procs = procs
}

func (f *fakeSims) shutDowns() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.down)
}

// launchd is a booted device's launchd_sim line.
func launchd(pid int, udid string) string {
	return fmt.Sprintf("%d launchd_sim /Users/me/Library/Developer/CoreSimulator/Devices/%s/data/var/run/launchd_bootstrap.plist", pid, udid)
}

// fakeSimulators swaps in a fakeSims and short delays until the test ends.
func fakeSimulators(t *testing.T) *fakeSims {
	t.Helper()
	t.Setenv("HMK_CONFIG_DIR", t.TempDir()) // no config: auto shut-down on
	f := &fakeSims{}
	oldProcs, oldDown, oldDelay, oldRecheck := simProcesses, simShutdownDevice, simulatorShutdownDelay, simulatorRecheckDelay
	simProcesses = func() ([]string, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		return slices.Clone(f.procs), f.err
	}
	simShutdownDevice = func(udid string) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.down = append(f.down, udid)
		return nil
	}
	simulatorShutdownDelay, simulatorRecheckDelay = 50*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() {
		simProcesses, simShutdownDevice, simulatorShutdownDelay, simulatorRecheckDelay = oldProcs, oldDown, oldDelay, oldRecheck
	})
	return f
}

// waitShutDown waits until udid, and nothing else, has been shut down: it's
// let go of (waitOwned) just before.
func waitShutDown(t *testing.T, f *fakeSims, udid string) {
	t.Helper()
	waitFor(t, udid+" shut down", func() bool { return len(f.shutDowns()) > 0 })
	if got := f.shutDowns(); !slices.Equal(got, []string{udid}) {
		t.Fatalf("shut down %v, want [%s]", got, udid)
	}
}

// waitOwned waits until whether h owns udid, and its boot, are as wanted.
func waitOwned(t *testing.T, h *simHub, udid string, want bool, boot int) {
	t.Helper()
	for i := 0; ; i++ {
		h.mu.Lock()
		b, ok := h.owned[udid]
		h.mu.Unlock()
		if ok == want && (!want || b == boot) {
			return
		}
		if i > 200 {
			t.Fatalf("%s: owned %v (boot %d), want %v (boot %d)", udid, ok, b, want, boot)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestSimulatorShutdownBookkeeping: a device Hammock booted (seen off, then on)
// is shut down a while after its last pane closes, unless shown again first;
// one already running when opened is left alone.
func TestSimulatorShutdownBookkeeping(t *testing.T) {
	f := fakeSimulators(t)
	f.set(launchd(101, devA), launchd(102, devB), launchd(103, devC))
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	h := d.simulators
	pending := func(udid string) bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.shutdown[udid] != nil
	}

	// Booted by Hammock, closed: shut down after the delay.
	h.booted(devA, false)
	h.booted(devA, true)
	waitOwned(t, h, devA, true, 101)
	h.close("p1", devA)
	time.Sleep(200 * time.Millisecond)
	waitOwned(t, h, devA, false, 0)
	waitShutDown(t, f, devA)

	// Closed, then shown again in time: kept.
	h.booted(devB, false)
	h.booted(devB, true)
	h.close("p2", devB)
	h.open("p3", devB)
	time.Sleep(200 * time.Millisecond)
	waitOwned(t, h, devB, true, 102)
	if pending(devB) || slices.Contains(f.shutDowns(), devB) {
		t.Fatal("B was shut down though it was shown again")
	}

	// Already running when opened: never shut down.
	h.booted(devC, true)
	h.close("p4", devC)
	if pending(devC) {
		t.Fatal("C, which Hammock didn't boot, is due to be shut down")
	}
}

// TestSimulatorOwnershipOutlivesRestart: the devices Hammock booted are kept
// in the store, so a daemon that restarts (an update) still shuts one down
// once no pane shows it, rather than leaving it running for good.
func TestSimulatorOwnershipOutlivesRestart(t *testing.T) {
	f := fakeSimulators(t)
	f.set(launchd(201, devA))
	dir := shortDir(t)
	d := startDaemon(t, dir)
	d.simulators.booted(devA, false)
	d.simulators.booted(devA, true)
	waitOwned(t, d.simulators, devA, true, 201)
	d.Shutdown() // its pane closed while it was down: gone from the store
	if got := f.shutDowns(); len(got) != 0 {
		t.Fatalf("shut down %v on a plain restart, want none", got)
	}

	d = startDaemon(t, dir)
	defer d.Shutdown()
	waitOwned(t, d.simulators, devA, false, 0)
	waitShutDown(t, f, devA)
}

// TestSimulatorKeptWhileInUse: a device Hammock booted with no pane is kept
// while something else uses it (xcodebuild testing on it, a test runner in
// it, Simulator.app), and shut down once nothing does. One shut down or
// booted again elsewhere meanwhile isn't Hammock's any more; one ps can't
// see is kept.
func TestSimulatorKeptWhileInUse(t *testing.T) {
	f := fakeSimulators(t)
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	h := d.simulators
	own := func(udid string, boot int) {
		t.Helper()
		h.booted(udid, false)
		h.booted(udid, true)
		waitOwned(t, h, udid, true, boot)
	}

	users := map[string]string{
		"xcodebuild": "301 /Applications/Xcode.app/Contents/Developer/usr/bin/xcodebuild test -scheme App -destination id=" + devA,
		"runner":     "302 /Users/me/Library/Developer/CoreSimulator/Devices/" + devA + "/data/Containers/Bundle/Application/X/AppUITests-Runner.app/AppUITests-Runner",
		"Simulator":  "303 /Applications/Xcode.app/Contents/Developer/Applications/Simulator.app/Contents/MacOS/Simulator",
	}
	for name, user := range users {
		f.set(launchd(300, devA), user)
		own(devA, 300)
		h.close("p1", devA)
		time.Sleep(250 * time.Millisecond) // the first look and a few more
		if len(f.shutDowns()) != 0 {
			t.Fatalf("%s: shut down while in use", name)
		}
		waitOwned(t, h, devA, true, 300)
		// An app of its own running, Hammock's own host: don't count.
		f.set(launchd(300, devA),
			"304 /Users/me/Library/Developer/CoreSimulator/Devices/"+devA+"/data/Containers/Bundle/Application/X/App.app/App",
			"305 /Applications/Hammock.app/Contents/Helpers/Hammock Simulator.app/Contents/MacOS/Hammock Simulator --socket=/Users/me/run/simulator-host.sock")
		waitOwned(t, h, devA, false, 0)
		waitShutDown(t, f, devA)
		f.mu.Lock()
		f.down = nil
		f.mu.Unlock()
	}

	// Booted again elsewhere (another launchd_sim), or shut down: let go, not shut down.
	f.set(launchd(400, devB))
	own(devB, 400)
	f.set(launchd(401, devB))
	h.close("p2", devB)
	waitOwned(t, h, devB, false, 0)
	f.set(launchd(500, devC))
	own(devC, 500)
	f.set()
	h.close("p3", devC)
	waitOwned(t, h, devC, false, 0)
	if got := f.shutDowns(); len(got) != 0 {
		t.Fatalf("shut down %v, which weren't Hammock's boots any more", got)
	}

	// ps fails: kept.
	f.set(launchd(600, devD))
	own(devD, 600)
	f.mu.Lock()
	f.err = errors.New("ps: no")
	f.mu.Unlock()
	h.close("p4", devD)
	time.Sleep(200 * time.Millisecond)
	if got := f.shutDowns(); len(got) != 0 {
		t.Fatalf("shut down %v without knowing what uses it", got)
	}
	waitOwned(t, h, devD, true, 600)
}

// TestSimulatorEndAll: hmk stop --panes (a worktree's β removed) ends the
// devices Hammock booted with their panes, but not one in use.
func TestSimulatorEndAll(t *testing.T) {
	f := fakeSimulators(t)
	f.set(launchd(701, devA), launchd(702, devB), "703 xcrun simctl spawn "+devB+" log stream")
	dir := shortDir(t)
	d := startDaemon(t, dir)
	h := d.simulators
	for udid, boot := range map[string]int{devA: 701, devB: 702} {
		h.booted(udid, false)
		h.booted(udid, true)
		waitOwned(t, h, udid, true, boot)
	}
	d.mu.Lock()
	d.endPanes = true
	d.mu.Unlock()
	d.Shutdown()
	if got := f.shutDowns(); !slices.Equal(got, []string{devA}) {
		t.Fatalf("shut down %v, want [A]", got)
	}
}

func TestSimUsers(t *testing.T) {
	const u = "2C0F4E9A-0000-4000-8000-000000000001"
	procs := []string{
		"  1 /sbin/launchd",
		launchd(10, u),
		launchd(11, "OTHER"),
		"12 /Users/me/Library/Developer/CoreSimulator/Devices/" + u + "/data/Containers/Bundle/Application/X/App.app/App",
		"13 /Applications/Xcode.app/Contents/Developer/usr/bin/xcodebuild test-without-building -destination id=" + u,
	}
	if got := simBoot(procs, u); got != 10 {
		t.Fatalf("simBoot = %d, want 10", got)
	}
	if got := simBoot(procs, "NONE"); got != 0 {
		t.Fatalf("simBoot of a device that isn't booted = %d, want 0", got)
	}
	got := simUsers(procs, u)
	if len(got) != 1 || !strings.HasPrefix(got[0], "13 ") {
		t.Fatalf("simUsers = %q, want only xcodebuild", got)
	}
}
