package thread

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// claudeProjects makes a config folder with projects project folders of
// sessions sessions each, named "s<project>-<session>".
func claudeProjects(tb testing.TB, projects, sessions int) string {
	tb.Helper()
	cfg := tb.TempDir()
	for p := range projects {
		dir := filepath.Join(cfg, "projects", fmt.Sprintf("-Users-me-Developer-app%d", p))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			tb.Fatal(err)
		}
		for s := range sessions {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("s%d-%d.jsonl", p, s)), nil, 0o600); err != nil {
				tb.Fatal(err)
			}
		}
	}
	return cfg
}

func TestClaudeLocate(t *testing.T) {
	cfg := claudeProjects(t, 3, 2)
	projects := filepath.Join(cfg, "projects")
	// Something that isn't a project, and a session in two of them.
	if err := os.WriteFile(filepath.Join(projects, "notes.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"0", "1"} {
		if err := os.WriteFile(filepath.Join(projects, "-Users-me-Developer-app"+p, "twice.jsonl"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := Claude{Home: cfg}
	if got, ok := c.Locate("s2-1"); !ok || got != filepath.Join(projects, "-Users-me-Developer-app2", "s2-1.jsonl") {
		t.Errorf("Locate(s2-1) = %q, %v", got, ok)
	}
	for _, id := range []string{"none", "twice", "s2-*"} {
		if got, ok := c.Locate(id); ok {
			t.Errorf("Locate(%s) = %q, want none", id, got)
		}
	}
}

// BenchmarkClaudeLocate looks for a session with no file yet, as an agent
// view does each poll until something's sent.
func BenchmarkClaudeLocate(b *testing.B) {
	c := Claude{Home: claudeProjects(b, 100, 20)}
	b.ReportAllocs()
	for b.Loop() {
		if _, ok := c.Locate("none"); ok {
			b.Fatal("found")
		}
	}
}
