// Package statedir says where a copy of Hammock keeps its state, and the
// sockets in it agents' hooks report to. It's a leaf (the standard library
// and appbundle), so hmk-hook, which runs on every agent hook, links no more
// than it needs.
package statedir

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/homegrownsw/hammock/internal/appbundle"
)

// Default is the default state directory: $HMK_DIR, else the one
// named by the enclosing app bundle (so "Hammock β" and Hammock keep
// separate daemons), else ~/Library/Application Support/Hammock on a Mac
// and $XDG_STATE_HOME/hammock (~/.local/state/hammock) elsewhere.
func Default() string {
	if d := os.Getenv("HMK_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	if runtime.GOOS != "darwin" {
		if x := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(x) {
			return filepath.Join(x, "hammock")
		}
		return filepath.Join(home, ".local", "state", "hammock")
	}
	name := "Hammock"
	if n := appbundle.Info("HammockStateDir"); n != "" {
		name = n
	}
	return filepath.Join(home, "Library", "Application Support", name)
}

// HookSocket returns the agent-hook socket path for a state dir.
func HookSocket(dir string) string { return filepath.Join(dir, "run", "hooks.sock") }
