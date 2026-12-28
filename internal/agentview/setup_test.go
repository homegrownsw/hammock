package agentview

import (
	"os"
	"strings"
	"testing"
)

func TestClaudeSetup(t *testing.T) {
	file := func(name string) string {
		b, err := os.ReadFile("testdata/" + name + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	const input = "────────────\n❯ \n────────────\n  ? for shortcuts\n"
	for _, tc := range []struct {
		name, screen string
		was, want    bool
	}{
		{"under a shell's own ❯", "❯ claude\n" + file("cc-setup-theme"), false, true},
		{"header scrolled off", " Select login method:\n\n ❯ 1. Claude account with subscription\n", false, true},
		{"a step not known", " Something new\n\n Press Enter to continue\n", true, true},
		{"between steps", "", true, true},
		{"trust dialog", "Welcome to Claude Code v2.1.358\n" + file("cc-trust"), true, false},
		{"input box", input, true, false},
		{"quoted in the conversation", "⏺ It says:\n\n  Select login method:\n\n" + input, false, false},
		{"starting", "$ claude\n", false, false},
	} {
		if got := ClaudeSetup(tc.screen, tc.was); got != tc.want {
			t.Errorf("%s: %v, want %v\n%s", tc.name, got, tc.want, strings.TrimSpace(tc.screen))
		}
	}
}
