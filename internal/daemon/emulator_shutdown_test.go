package daemon

import (
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/homegrownsw/hammock/internal/emulator"
)

var emuBoot = time.Date(2026, 1, 2, 3, 4, 5, 6000, time.UTC)

// fakeEmulators swaps in emulators that run by name (AVD to process) and a
// short shut-down delay until the test ends: down is the pids stopped.
func fakeEmulators(t *testing.T, running map[string]bootedEmu) (down func() []int) {
	t.Helper()
	t.Setenv("HMK_CONFIG_DIR", t.TempDir()) // no config: auto shut-down on
	var mu sync.Mutex
	var stopped []int
	oldRunning, oldStop, oldDelay := emuRunning, emuStop, simulatorShutdownDelay
	emuRunning = func(avd string) (emulator.Running, bool) {
		b, ok := running[avd]
		return emulator.Running{AVD: avd, Pid: b.Pid, Started: b.Started, GRPCPort: 1, Token: "t"}, ok
	}
	emuStop = func(r emulator.Running) {
		mu.Lock()
		defer mu.Unlock()
		stopped = append(stopped, r.Pid)
	}
	simulatorShutdownDelay = 50 * time.Millisecond
	t.Cleanup(func() { emuRunning, emuStop, simulatorShutdownDelay = oldRunning, oldStop, oldDelay })
	return func() []int {
		mu.Lock()
		defer mu.Unlock()
		slices.Sort(stopped)
		return slices.Clone(stopped)
	}
}

func startedEmulator(d *Daemon, avd string, b bootedEmu) {
	d.emulators.mu.Lock()
	defer d.emulators.mu.Unlock()
	d.emulators.setStartedLocked(avd, b)
}

// The emulators Hammock booted are kept in the store, so a daemon that
// restarts (an update) still shuts one down once no pane shows it: only that
// one, not another run of its AVD, nor one a pane shows, nor a process that
// has its pid now, or can't be told from one.
func TestEmulatorOwnershipOutlivesRestart(t *testing.T) {
	down := fakeEmulators(t, map[string]bootedEmu{
		"Pixel_9": {101, emuBoot}, "Pixel_Fold": {202, emuBoot}, "Pixel_TV": {303, emuBoot},
		"Reused": {404, emuBoot.Add(time.Hour)}, "Unreadable": {505, time.Time{}}, "Booting": {606, emuBoot},
	})
	dir := shortDir(t)
	d := startDaemon(t, dir)
	startedEmulator(d, "Pixel_9", bootedEmu{101, emuBoot})
	startedEmulator(d, "Pixel_Fold", bootedEmu{201, emuBoot}) // since shut down, and run by someone else
	startedEmulator(d, "Pixel_TV", bootedEmu{303, emuBoot})
	startedEmulator(d, "Reused", bootedEmu{404, emuBoot})
	startedEmulator(d, "Unreadable", bootedEmu{505, emuBoot})
	startedEmulator(d, "Booting", bootedEmu{})
	d.Shutdown()
	if got := down(); len(got) != 0 {
		t.Fatalf("stopped %v on a plain restart, want none", got)
	}

	simulatorShutdownDelay = time.Hour
	d = startDaemon(t, dir)
	d.emulators.mu.Lock()
	d.emulators.sessions["p1"] = &emuSession{avd: "Pixel_TV"}
	due := slices.Sorted(maps.Keys(d.emulators.shutdown))
	d.emulators.mu.Unlock()
	if want := []string{"Pixel_9", "Pixel_Fold", "Pixel_TV", "Reused", "Unreadable"}; !slices.Equal(due, want) {
		t.Fatalf("to be looked at again: %v, want %v", due, want)
	}
	for _, avd := range due {
		d.emulators.shutDownIfUnused(avd)
	}
	if got := down(); !slices.Equal(got, []int{101}) {
		t.Fatalf("stopped %v, want only 101", got)
	}
	d.emulators.mu.Lock()
	defer d.emulators.mu.Unlock()
	if len(d.emulators.started) != 1 || d.emulators.started["Pixel_TV"].Pid != 303 {
		t.Errorf("still Hammock's: %v", d.emulators.started)
	}
	delete(d.emulators.sessions, "p1")
}

// Ending every pane with the daemon (hmk stop --panes) ends the emulators
// Hammock booted.
func TestEmulatorsEndWithTheirPanes(t *testing.T) {
	down := fakeEmulators(t, map[string]bootedEmu{"Pixel_9": {101, emuBoot}, "Pixel_Fold": {202, emuBoot}})
	d := startDaemon(t, shortDir(t))
	startedEmulator(d, "Pixel_9", bootedEmu{101, emuBoot})
	d.mu.Lock()
	d.endPanes = true
	d.mu.Unlock()
	d.Shutdown()
	if got := down(); !slices.Equal(got, []int{101}) {
		t.Fatalf("stopped %v, want 101", got)
	}
}
