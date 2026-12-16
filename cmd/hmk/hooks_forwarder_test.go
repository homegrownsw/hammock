package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Hooks are written for whatever hmk-hook is beside the hmk they name:
// tests say for themselves whether there's one (withForwarder), not the
// copy of Hammock installed on the Mac running them.
func TestMain(m *testing.M) {
	isProgram = func(string) bool { return false }
	os.Exit(m.Run())
}

// withForwarder: hmk-hook is beside every hmk, for the rest of the test.
func withForwarder(t *testing.T) {
	isProgram = func(path string) bool { return filepath.Base(path) == "hmk-hook" }
	t.Cleanup(func() { isProgram = func(string) bool { return false } })
}

// With hmk-hook beside hmk, hooks run it; reinstalling moves `hmk hook`
// entries to it, and both kinds are Hammock's to replace or remove.
func TestHooksRunTheForwarder(t *testing.T) {
	withForwarder(t)
	exe := "/Applications/Hammock β.app/Contents/Helpers/hmk"
	fw := "'/Applications/Hammock β.app/Contents/Helpers/hmk-hook'"
	if got := claudeHookCommand(exe); got != fw+" claude" {
		t.Fatalf("claude: %q", got)
	}
	if got := hookCommand("/usr/local/bin/hmk", "gemini", "BeforeAgent"); got != "/usr/local/bin/hmk-hook gemini BeforeAgent" {
		t.Fatalf("gemini: %q", got)
	}
	if got := hookArgvJS(exe); got != `["/Applications/Hammock β.app/Contents/Helpers/hmk-hook"]` {
		t.Fatalf("plugins: %s", got)
	}

	old := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"'` + exe + `' hook claude","timeout":5}]},` +
		`{"hooks":[{"type":"command","command":"atuin hook claude-code"}]}]}}`
	out, changed, err := installClaudeHooks([]byte(old), exe)
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if s := string(out); strings.Contains(s, " hook claude\"") || !strings.Contains(s, "atuin hook claude-code") {
		t.Fatalf("reinstalled:\n%s", s)
	}
	var doc struct {
		Hooks map[string][]struct {
			Hooks []struct{ Command string } `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if got := doc.Hooks["Stop"][0].Hooks[0].Command; got != fw+" claude" {
		t.Fatalf("Stop: %q", got)
	}
	if _, changed, _ := installClaudeHooks(out, exe); changed {
		t.Fatal("reinstalling again changed it")
	}
	if missingClaudeHooks(out) != 0 {
		t.Fatal("the forwarder's hooks don't count as installed")
	}

	gone, changed, err := uninstallClaudeHooks(out)
	if err != nil || !changed || strings.Contains(string(gone), "hmk-hook") || !strings.Contains(string(gone), "atuin") {
		t.Fatalf("uninstalled (changed=%v err=%v):\n%s", changed, err, gone)
	}
	for _, c := range []string{"/x/other-hook claude", "/x/hmk-hook claude; rm -rf /", "/x/hmk-hook claude-code"} {
		if isHookFor(c, hookMarker) {
			t.Errorf("%q counted as Hammock's", c)
		}
	}
}
