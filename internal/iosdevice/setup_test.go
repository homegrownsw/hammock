package iosdevice

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A build of the helper is found again after the app's update copied the
// same sources afresh, and not after they changed.
func TestSourcesHash(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "App", "main.m")
	os.MkdirAll(filepath.Dir(f), 0o755)
	os.WriteFile(f, []byte("int main() {}"), 0o644)
	a := sourcesHash(dir)
	later := time.Now().Add(time.Hour)
	os.Chtimes(f, later, later)
	if b := sourcesHash(dir); b != a {
		t.Fatal("touching the sources changed their hash")
	}
	os.WriteFile(f, []byte("int main() { return 1; }"), 0o644)
	if b := sourcesHash(dir); b == a {
		t.Fatal("changing the sources kept their hash")
	}
}
