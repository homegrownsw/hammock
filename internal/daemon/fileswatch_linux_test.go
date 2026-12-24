package daemon

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// watchedDirs is a watcher on root showing shown; told writes a file in a
// folder and waits for the watcher to say so.
func watchedDirs(t *testing.T, root, gitDir string, shown ...string) (w *inotifyWatcher, told func(dir string)) {
	t.Helper()
	ch := make(chan []string, 1000)
	dw, err := newDirWatcher(root, gitDir, func(dirs []string, _ bool) { ch <- dirs })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dw.close)
	dw.set(append([]string{root}, shown...))
	return dw.(*inotifyWatcher), func(dir string) {
		t.Helper()
		for quiet := false; !quiet; { // what was said of earlier changes
			select {
			case <-ch:
			case <-time.After(200 * time.Millisecond):
				quiet = true
			}
		}
		os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644)
		for timeout := time.After(10 * time.Second); ; {
			select {
			case dirs := <-ch:
				if slices.Contains(dirs, dir) {
					return
				}
			case <-timeout:
				t.Fatalf("not told of a file written in %s", dir)
			}
		}
	}
}

func (w *inotifyWatcher) follows(dir string) bool {
	w.wmu.Lock()
	defer w.wmu.Unlock()
	return w.followed[dir]
}

// In a repository, the folders not shown are followed, however deep, as
// they come and go: but not those git ignores, nor another repository's.
func TestInotifyFollowsRepository(t *testing.T) {
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("build/\n"), 0o644)
	for _, d := range []string{"src/deep", "build/out", "src/build", "other"} {
		os.MkdirAll(filepath.Join(repo, d), 0o755)
	}
	gitIn(t, filepath.Join(repo, "other"), "init", "-q")
	w, _ := watchedDirs(t, repo, filepath.Join(repo, ".git"))
	at := func(p string) string { return filepath.Join(repo, p) }

	waitFor(t, "src/deep to be followed", func() bool { return w.follows(at("src/deep")) })
	os.MkdirAll(at("src/new/a/b"), 0o755)
	waitFor(t, "new folders to be followed", func() bool { return w.follows(at("src/new/a/b")) })
	os.Rename(at("src/new"), at("src/moved"))
	waitFor(t, "moved folders to be followed", func() bool { return w.follows(at("src/moved/a/b")) && !w.follows(at("src/new/a/b")) })
	os.RemoveAll(at("src/moved"))
	waitFor(t, "a deleted folder to be let go", func() bool { return !w.follows(at("src/moved")) })
	for _, d := range []string{"build", "build/out", "src/build", "other", ".git"} {
		if w.follows(at(d)) {
			t.Errorf("%s is followed", d)
		}
	}

	// What git ignores changes, and a folder becomes another repository.
	os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("deep/\n"), 0o644)
	waitFor(t, "the new .gitignore to be followed", func() bool { return w.follows(at("build/out")) && !w.follows(at("src/deep")) })
	gitIn(t, at("build"), "init", "-q")
	waitFor(t, "another repository to be let go", func() bool { return !w.follows(at("build")) && !w.follows(at("build/out")) })
}

// A folder shown, deleted and made again (a branch switched and back), is
// still watched, even with a shell still in the old one.
func TestInotifyFolderMadeAgain(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	os.Mkdir(src, 0o755)
	_, told := watchedDirs(t, root, "", src)
	told(src)
	held, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(src)
	os.Mkdir(src, 0o755)
	told(src)
	held.Close()
	told(src)
}

// A folder shown, renamed, is watched by its new name, whether the pane or
// the watcher hears of it first.
func TestInotifyFolderRenamed(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	os.Mkdir(a, 0o755)
	w, told := watchedDirs(t, root, "", a)
	for range 5 {
		os.Rename(a, b)
		w.set([]string{root, b})
		told(b)
		os.Rename(b, a)
		w.set([]string{root, a})
		told(a)
	}
}

// A link shown, to a folder of the same repository: both names are told of.
func TestInotifyFolderAndLinkToIt(t *testing.T) {
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	src, link := filepath.Join(repo, "src"), filepath.Join(repo, "link")
	os.Mkdir(src, 0o755)
	os.Symlink("src", link)
	w, told := watchedDirs(t, repo, filepath.Join(repo, ".git"), link)
	waitFor(t, "src to be followed", func() bool { return w.follows(src) })
	told(link)
}
