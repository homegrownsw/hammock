package regfile

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestOpenLocal(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.png"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, to := range map[string]string{"abs": filepath.Join(dir, "a.png"), "sub/rel": "../a.png", "folder": "sub", "loop": "loop"} {
		if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	for path, ok := range map[string]bool{
		"a.png": true, "abs": true, "sub/rel": true, "folder/rel": true, "sub/../a.png": true,
		"loop": false, "fifo": false, "sub": false, "missing.png": false,
	} {
		within(t, func() {
			f, _, err := OpenLocal(filepath.Join(dir, path), "")
			if (err == nil) != ok {
				t.Errorf("%s: %v", path, err)
			}
			if err == nil {
				f.Close()
			}
		})
	}
	if _, _, err := OpenLocal("a.png", dir); err == nil {
		t.Error("a relative path opened")
	}
}

// Nothing in an automounter's folder is looked up, however the path gets
// there.
func TestResolveStopsBeforeRemote(t *testing.T) {
	link := filepath.Join(t.TempDir(), "link.png")
	if err := os.Symlink("/net/host.example/x.png", link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/net/host.example/x.png", "/NET/host.example/x.png", "/tmp/../net/host.example/x.png", link} {
		_, err := resolve(path, func(p string) bool { return mountOf([]mount{{"/", true}, {"/net", false}}, p).local })
		if !errors.Is(err, ErrRemote) {
			t.Errorf("%s: %v", path, err)
		}
	}
}

func TestMountOf(t *testing.T) {
	ms := []mount{{"/", true}, {"/Volumes/NAS", false}, {"/Volumes/NAS/disk", true}, {"/System/Volumes/Data", true}, {"/System/Volumes/Data/home", false}}
	for path, want := range map[string]string{
		"/Users/me/a.png": "/System/Volumes/Data", "/Volumes/NAS/a.png": "/Volumes/NAS", "/Volumes/NAS": "/Volumes/NAS",
		"/Volumes/NAS2/a.png": "/System/Volumes/Data", "/Volumes/NAS/disk/a.png": "/Volumes/NAS/disk",
		"/home/me/a.png": "/System/Volumes/Data/home", "/System/Volumes/Data/Volumes/NAS/a.png": "/Volumes/NAS",
	} {
		if got := mountOf(ms, path).point; got != want {
			t.Errorf("%s is on %s, want %s", path, got, want)
		}
	}
}
