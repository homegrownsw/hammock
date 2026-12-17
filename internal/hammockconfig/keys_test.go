package hammockconfig

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const swiftHeaderPath = "../../apple/Sources/HammockMac/ConfigHeader.generated.swift"

// The Mac app's header is generated from Keys: run `just config-header`.
func TestSwiftHeaderIsCurrent(t *testing.T) {
	b, err := os.ReadFile(swiftHeaderPath)
	if err != nil {
		t.Skip("no Mac app source here:", err)
	}
	if string(b) != SwiftHeaderFile() {
		t.Error("ConfigHeader.generated.swift is stale: run `just config-header`")
	}
}

func TestKeysAreWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, k := range Keys {
		if seen[k.Name] {
			t.Errorf("%s is listed twice", k.Name)
		}
		seen[k.Name] = true
		if !slices.Contains(Groups, k.Group) {
			t.Errorf("%s: group %q isn't in Groups", k.Name, k.Group)
		}
		if k.Value == "" {
			t.Errorf("%s has no Value to show", k.Name)
		}
		if strings.Contains(k.Doc, "\n") {
			t.Errorf("%s: Doc is one line", k.Name)
		}
	}
	for _, g := range Groups {
		if !slices.ContainsFunc(Keys, func(k Key) bool { return k.Group == g }) {
			t.Errorf("group %s has no keys", g)
		}
	}
	for _, k := range Tools {
		if KeyNamed(ToolKey(k)) == nil {
			t.Errorf("%s isn't in Keys", ToolKey(k))
		}
	}
}

// Every setting the apps read through Pref("…") is a key people can look up.
func TestEveryPrefIsAKey(t *testing.T) {
	root := filepath.Join("..", "..", "apple", "Sources")
	if _, err := os.Stat(root); err != nil {
		t.Skip("no app source here:", err)
	}
	pref := regexp.MustCompile(`Pref\("([a-z0-9-]+)"`)
	// Read for old files: usage-live replaced claude-usage-live, and each
	// kind's notify-sound-* replaced notify-sound (AppConfig.migrateSoundSwitch).
	retired := map[string]bool{"claude-usage-live": true, "notify-sound": true}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".swift") {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range pref.FindAllStringSubmatch(string(b), -1) {
			if KeyNamed(m[1]) == nil && !retired[m[1]] {
				t.Errorf("%s reads %s, which isn't in Keys (keys.go)", filepath.Base(path), m[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Settings' search finds a setting by its config key: each SettingsIndex entry
// (SettingsNavigation.swift) names the keys it edits, and every key is in the
// index unless Settings has no row for it.
func TestSettingsIndexNamesEveryKey(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "apple", "Sources", "HammockMac", "SettingsNavigation.swift"))
	if err != nil {
		t.Skip("no Mac app source here:", err)
	}
	src := string(b)
	// Edited only in the file, or elsewhere in the app (a pane's menu, the
	// automation editor), or read by another app.
	notInSettings := map[string]bool{
		"sidebar-color": true, "toolbar-color": true, "terminal-renderer": true,
		"clipboard-paste-bracketed-safe": true, "pane-icon": true, "quick-reply": true,
		"editor-tui-external": true, "simulator-frame": true, "simulator-remote": true,
		"android-sdk": true, "device-grant-times": true, "device-team": true, "place": true,
		"ssh-upstream-agent": true, "tui-animations": true, "tui-nerd-font": true,
	}
	indexed := map[string]bool{}
	for _, list := range regexp.MustCompile(`keys: \[([^\]]*)\]`).FindAllStringSubmatch(src, -1) {
		for _, m := range regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(list[1], -1) {
			indexed[m[1]] = true
			if KeyNamed(m[1]) == nil {
				t.Errorf("SettingsIndex names %s, which isn't in Keys (keys.go)", m[1])
			}
			if notInSettings[m[1]] {
				t.Errorf("SettingsIndex names %s: take it out of notInSettings", m[1])
			}
		}
	}
	// The Tools pane's rows come from HammockTool, each with its pref's key.
	if strings.Contains(src, "keys: [$0.pref.key]") {
		for _, tool := range Tools {
			indexed[ToolKey(tool)] = true
		}
	} else {
		t.Error("SettingsIndex's HammockTool entries don't name their keys")
	}
	for _, k := range Keys {
		if !indexed[k.Name] && !notInSettings[k.Name] {
			t.Errorf("%s isn't in SettingsIndex: give its Settings row's entry keys: [\"%s\"], or list it in notInSettings", k.Name, k.Name)
		}
	}
}
