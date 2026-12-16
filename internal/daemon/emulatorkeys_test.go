package daemon

import "testing"

// An emulator without a hardware keyboard takes every key by adb: each key
// name the emulator path sends needs Android's keycode.
func TestEmulatorKeycodesCoverEveryKey(t *testing.T) {
	names := []string{"Paste"}
	for _, m := range []map[string]string{androidButtons, androidRemote} {
		for _, n := range m {
			names = append(names, n)
		}
	}
	for _, n := range usageKeys {
		names = append(names, n)
	}
	for _, n := range names {
		if _, ok := emulatorKeycodes[n]; !ok {
			t.Errorf("emulatorKeycodes has no %q", n)
		}
	}
}
