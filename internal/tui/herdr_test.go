package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// Import from herdr… is offered while herdr has a saved workspace, and
// lists its workspaces (all at once too), saying which are here already.
func TestImportFromHerdrListsWorkspaces(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERDR_HOME", dir)
	a, _ := paletteApp()
	a.groups = []*pb.Group{{Id: "g", Name: "Notes"}}
	offered := func() bool {
		return slices.ContainsFunc(a.paletteItems(), func(it paletteItem) bool { return it.id == "action:import-herdr" })
	}
	if offered() {
		t.Fatal("offered with no herdr workspace")
	}

	session := `{"version": 3, "workspaces": [
	  {"id": "w1", "custom_name": "app", "identity_cwd": "/Users/me/Developer/app", "tabs": [
	    {"custom_name": null, "layout": {"Pane": 1}, "panes": {"1": {"cwd": "/Users/me/Developer/app"}}, "focused": 1}]},
	  {"id": "w2", "custom_name": "Notes", "identity_cwd": "/Users/me/Documents", "tabs": [
	    {"custom_name": null, "layout": {"Pane": 2}, "panes": {"2": {"cwd": "/Users/me/Documents"}}, "focused": 2}]}]}`
	if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte(session), 0o600); err != nil {
		t.Fatal(err)
	}
	if !offered() {
		t.Fatal("not offered with a herdr workspace")
	}
	l := a.herdrChoices()
	if got := paletteTitles(l.items); !slices.Equal(got, []string{"All 2 Workspaces", "app", "Notes"}) {
		t.Fatalf("items %v", got)
	}
	if strings.Contains(l.items[1].sub, "already") || !strings.HasSuffix(l.items[2].sub, "already in Hammock") {
		t.Errorf("subs %q, %q", l.items[1].sub, l.items[2].sub)
	}
}
