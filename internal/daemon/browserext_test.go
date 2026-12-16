package daemon

import (
	"os"
	"path/filepath"
	"testing"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

func extCmd(action, ref, manifest string) *pb.ClientMessage {
	return &pb.ClientMessage{Msg: &pb.ClientMessage_BrowserExtensionCommand{BrowserExtensionCommand: &pb.BrowserExtensionCommand{Action: action, Ref: ref, Manifest: manifest}}}
}

// hmk browser extension: one added from a folder is listed, until it's
// removed, and can be turned off and on; anything else to add is refused.
func TestBrowserExtensionCommand(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)

	src := filepath.Join(t.TempDir(), "notes")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "manifest.json"), []byte(`{"manifest_version": 3, "name": "Notes", "version": "1.2"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	r := call(t, c, extCmd("add", src, "")).GetBrowserExtensions()
	if r == nil || r.Added.GetName() != "Notes" || r.Added.Source != "folder" || r.Added.Origin != src || len(r.Extensions) != 1 {
		t.Fatalf("add: %v", r)
	}
	id := r.Added.Id
	if _, err := os.Stat(filepath.Join(browserExtensionsDir(dir), id, "manifest.json")); err != nil {
		t.Fatalf("not in the store: %v", err)
	}
	if l := call(t, c, extCmd("list", "", "")).GetBrowserExtensions(); len(l.Extensions) != 1 || l.Extensions[0].Version != "1.2" {
		t.Fatalf("list: %v", l)
	}
	if l := call(t, c, extCmd("off", id, "")).GetBrowserExtensions(); len(l.Extensions) != 1 || !l.Extensions[0].Off {
		t.Fatalf("off: %v", l)
	}
	if l := call(t, c, extCmd("on", id, "")).GetBrowserExtensions(); len(l.Extensions) != 1 || l.Extensions[0].Off {
		t.Fatalf("on: %v", l)
	}
	if l := call(t, c, extCmd("remove", id, "")).GetBrowserExtensions(); l == nil || len(l.Extensions) != 0 {
		t.Fatalf("remove: %v", l)
	}

	for _, ref := range []string{"not a thing", filepath.Join(src, "missing"), id} {
		action := "add"
		if ref == id {
			action = "remove" // (gone)
		}
		if r, err := c.Call(t.Context(), extCmd(action, ref, "")); err == nil && r.GetError() == nil {
			t.Errorf("%s %q: %v", action, ref, r)
		}
	}

	w := call(t, c, extCmd("check", "", `{"permissions": ["tabs"], "host_permissions": ["<all_urls>"]}`)).GetBrowserExtensions()
	if w == nil || len(w.Warnings) == 0 {
		t.Fatalf("check: %v", w)
	}
}

// A page an extension opens as each Group's profile loads it opens once,
// whatever its query.
func TestFirstWelcome(t *testing.T) {
	d := &Daemon{}
	d.cfg.Dir = t.TempDir()
	if !d.firstWelcome("https://example.com/welcome?profile=1") {
		t.Fatal("first: not opened")
	}
	if d.firstWelcome("https://example.com/welcome?profile=2#top") {
		t.Fatal("again: opened")
	}
	if !d.firstWelcome("https://example.com/other") {
		t.Fatal("another page: not opened")
	}
}

// Listing extensions, or what one may do, is anyone's; adding, removing or
// turning one on or off is the person's alone.
func TestBrowserExtensionPersonOnly(t *testing.T) {
	for action, want := range map[string]bool{"": false, "list": false, "check": false, "add": true, "remove": true, "on": true, "off": true} {
		if got := personOnly(extCmd(action, "", "")); got != want {
			t.Errorf("%q: personOnly %v, want %v", action, got, want)
		}
	}
}
