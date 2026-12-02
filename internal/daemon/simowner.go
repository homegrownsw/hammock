package daemon

import (
	"context"
	"encoding/json"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Which simulators Hammock booted, and shutting them down once nothing needs
// them.
//
// A device is Hammock's when a pane saw it off, then on: the host booted it
// for the pane. That's kept in the store with the boot's launchd_sim pid, so
// a daemon that restarts (an update) still knows; one that forgot left the
// device running for good once its pane closed. A while after its last pane
// closes it's shut down, unless:
//   - a pane shows it again;
//   - it isn't the boot Hammock started any more (shut down, or booted again
//     by something else): then it's not Hammock's;
//   - something else uses it (simUsers): xcodebuild testing on it, simctl,
//     another Hammock's runner, a test runner in it, or Simulator.app. Then
//     it's looked at again every simulatorRecheckDelay until nothing does.
//
// Killing a device someone's mid-test on is worse than leaving one running,
// so anything that can't be told (ps failing) keeps it.

// simOwnedKey is the store setting holding the devices Hammock booted:
// a JSON object of UDID to the boot's launchd_sim pid (0 not yet known).
const simOwnedKey = "simulators-booted"

// simulatorRecheckDelay: how often a device Hammock booted, with no pane but
// in use by something else, is looked at again.
var simulatorRecheckDelay = 5 * time.Minute

// simProcesses lists this Mac's processes as "PID COMMAND" lines. A
// variable, for tests. A Mac deep in swap can take minutes to answer (every
// process's arguments are read); one that doesn't in time keeps the device
// until the next look.
var simProcesses = func() ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/bin/ps", "-axww", "-o", "pid=,command=").Output()
	if err != nil {
		return nil, err
	}
	return strings.Split(string(out), "\n"), nil
}

// splitProc splits a simProcesses line into its pid and command.
func splitProc(line string) (int, string, bool) {
	line = strings.TrimSpace(line)
	i := strings.IndexByte(line, ' ')
	if i < 0 {
		return 0, "", false
	}
	pid, err := strconv.Atoi(line[:i])
	if err != nil {
		return 0, "", false
	}
	return pid, strings.TrimSpace(line[i+1:]), true
}

// simDeviceDir is what every process of a device's own has in its command
// line: its data folder.
func simDeviceDir(udid string) string { return "/CoreSimulator/Devices/" + udid + "/" }

// isLaunchdSim reports whether cmd is a device's launchd_sim.
func isLaunchdSim(cmd, udid string) bool {
	exe, _, _ := strings.Cut(cmd, " ")
	return filepath.Base(exe) == "launchd_sim" && strings.Contains(cmd, simDeviceDir(udid))
}

// simBoot is a device's current boot, its launchd_sim's pid: 0 when it isn't
// booted.
func simBoot(procs []string, udid string) int {
	for _, l := range procs {
		if pid, cmd, ok := splitProc(l); ok && isLaunchdSim(cmd, udid) {
			return pid
		}
	}
	return 0
}

// simUsers says what, other than Hammock's panes, is using a device:
// Simulator.app (it shows every booted device), a process outside the device
// that names it (xcodebuild -destination id=…, simctl, idb, another Hammock's
// XCTest runner, a log stream), or an XCTest runner inside it (xcodebuild
// testing on a device it found by name).
func simUsers(procs []string, udid string) []string {
	var users []string
	dir := simDeviceDir(udid)
	for _, l := range procs {
		pid, cmd, ok := splitProc(l)
		if !ok {
			continue
		}
		what := ""
		switch {
		case strings.Contains(cmd, "/Simulator.app/Contents/MacOS/Simulator"):
			what = "Simulator.app"
		case strings.Contains(cmd, dir):
			// The device's own: its apps don't count (an app left running
			// would keep it forever), its test runners do.
			if !isLaunchdSim(cmd, udid) && (strings.Contains(cmd, "-Runner.app/") || strings.Contains(cmd, "/XCTRunner.app/") || strings.Contains(cmd, ".xctest/")) {
				what = cmd
			}
		case strings.Contains(cmd, udid):
			what = cmd
		}
		if what == "" {
			continue
		}
		if len(what) > 120 {
			what = what[:120] + "…"
		}
		users = append(users, strconv.Itoa(pid)+" "+what)
	}
	return users
}

// loadOwned reads the devices Hammock booted from the store, and looks at
// each again a while from now: their panes, reopened by then, keep them.
func (h *simHub) loadOwned() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.d.store.Setting(simOwnedKey); s != "" {
		if err := json.Unmarshal([]byte(s), &h.owned); err != nil {
			h.d.log.Warn("simulators Hammock booted: unreadable", "err", err)
			h.owned = map[string]int{}
		}
	}
	if !simulatorAutoShutdown() {
		return
	}
	for udid := range h.owned {
		h.scheduleLocked(udid, simulatorShutdownDelay)
	}
}

// saveOwnedLocked stores the devices Hammock booted. Callers hold h.mu.
func (h *simHub) saveOwnedLocked() {
	b, _ := json.Marshal(h.owned)
	h.d.persist(h.d.store.SetSetting(simOwnedKey, string(b)))
}

// ownLocked records that Hammock booted a device, and finds which boot.
// Callers hold h.mu.
func (h *simHub) ownLocked(udid string) {
	h.owned[udid] = 0
	h.saveOwnedLocked()
	go func() {
		procs, err := simProcesses()
		if err != nil {
			return
		}
		boot := simBoot(procs, udid)
		if boot == 0 {
			return
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if b, ok := h.owned[udid]; ok && b == 0 {
			h.owned[udid] = boot
			h.saveOwnedLocked()
		}
	}()
}

// disownLocked forgets a device Hammock booted. Callers hold h.mu.
func (h *simHub) disownLocked(udid string) {
	if t := h.shutdown[udid]; t != nil {
		t.Stop()
	}
	delete(h.shutdown, udid)
	delete(h.inUse, udid)
	if _, ok := h.owned[udid]; ok {
		delete(h.owned, udid)
		h.saveOwnedLocked()
	}
}

// scheduleLocked looks at a device Hammock booted again after d. Callers
// hold h.mu.
func (h *simHub) scheduleLocked(udid string, d time.Duration) {
	if t := h.shutdown[udid]; t != nil {
		t.Stop()
	}
	var t *time.Timer
	t = time.AfterFunc(d, func() {
		h.mu.Lock()
		current := h.shutdown[udid] == t
		if current {
			delete(h.shutdown, udid)
		}
		h.mu.Unlock()
		if current {
			h.shutDownIfUnused(udid)
		}
	})
	h.shutdown[udid] = t
}

// shown reports whether one of this daemon's panes shows a device.
func (h *simHub) shown(udid string) bool {
	h.d.mu.Lock()
	defer h.d.mu.Unlock()
	for _, p := range h.d.panes {
		if p.isSimulator() && p.snapshotInfo().DeviceUdid == udid {
			return true
		}
	}
	return false
}

// shutDownIfUnused shuts a device Hammock booted down once no pane shows it
// and nothing else uses it.
func (h *simHub) shutDownIfUnused(udid string) {
	h.mu.Lock()
	_, ok := h.owned[udid]
	h.mu.Unlock()
	h.d.mu.Lock()
	stopped := h.d.stopped
	h.d.mu.Unlock()
	if !ok || stopped || !simulatorAutoShutdown() || h.shown(udid) {
		return // a pane closing schedules it again
	}
	if h.free(udid) && !h.shown(udid) {
		h.shutDown(udid)
	}
}

// free reports whether a device Hammock booted can be shut down: it's still
// the boot Hammock started, and nothing else uses it. Otherwise it forgets a
// device that isn't Hammock's any more, or looks again later at one in use.
func (h *simHub) free(udid string) bool {
	procs, err := simProcesses()
	if err != nil {
		h.d.log.Warn("simulator Hammock booted: can't tell what uses it; keeping it", "udid", udid, "err", err)
		h.mu.Lock()
		h.scheduleLocked(udid, simulatorRecheckDelay)
		h.mu.Unlock()
		return false
	}
	boot := simBoot(procs, udid)
	users := simUsers(procs, udid)
	h.mu.Lock()
	defer h.mu.Unlock()
	was, ok := h.owned[udid]
	if !ok {
		return false
	}
	if boot == 0 || (was != 0 && boot != was) {
		h.d.log.Info("simulator Hammock booted was shut down or booted again elsewhere; leaving it", "udid", udid)
		h.disownLocked(udid)
		return false
	}
	if len(users) > 0 {
		if by := strings.Join(users, "; "); h.inUse[udid] != by {
			h.inUse[udid] = by
			h.d.log.Info("simulator Hammock booted is in use; keeping it", "udid", udid, "by", by)
		}
		h.scheduleLocked(udid, simulatorRecheckDelay)
		return false
	}
	return true
}

// endAll: every pane is ending with the daemon (hmk stop --panes, a
// worktree's β removed), so the devices Hammock booted go too, unless
// something else uses them. ids are the simulator panes, closed in the host
// first: a device shut down under a pane crashes it.
func (h *simHub) endAll(ids []string) {
	h.mu.Lock()
	up := h.c != nil
	owned := slices.Collect(maps.Keys(h.owned))
	h.mu.Unlock()
	if len(owned) == 0 || !simulatorAutoShutdown() {
		return
	}
	if up {
		for _, id := range ids {
			h.send(map[string]any{"t": "close", "id": id})
		}
		if _, err := h.ask(map[string]any{"t": "barrier"}, 5*time.Second); err != nil {
			h.d.log.Warn("ending simulator panes: the host didn't confirm", "err", err)
		}
	}
	for _, udid := range owned {
		if h.free(udid) {
			h.shutDown(udid)
		}
	}
}
