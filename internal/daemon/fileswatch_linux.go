package daemon

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// inotify watches a folder at a time (it isn't recursive): each folder the
// pane shows, and in a repository its .git folder, its branches, and the
// folders not shown whose changes can colour the ones that are (follow).
type inotifyWatcher struct {
	dirSet
	f        *os.File
	fd       int
	on       func([]string, bool)
	wmu      sync.Mutex
	closed   bool
	byWD     map[int32][]string // a folder can have two names: a link to it open too, or one it had before
	wds      map[string]int32
	followed map[string]bool // watched for the repository's sake, shown or not
}

const inotifyMask = unix.IN_CREATE | unix.IN_DELETE | unix.IN_MOVED_FROM | unix.IN_MOVED_TO |
	unix.IN_MODIFY | unix.IN_ATTRIB | unix.IN_CLOSE_WRITE | unix.IN_DELETE_SELF | unix.IN_ONLYDIR

// filesFollowMax is the most folders followed, for every pane together: a
// user's inotify watches are limited (8192 on older kernels), and shared with
// the folders panes show and every other program of theirs.
const filesFollowMax = 4096

var filesFollowed atomic.Int32

func newDirWatcher(root, gitDir string, on func([]string, bool)) (dirWatcher, error) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, err
	}
	w := &inotifyWatcher{dirSet: dirSet{root: root, gitDir: gitDir}, fd: fd, on: on,
		f: os.NewFile(uintptr(fd), "inotify"), byWD: map[int32][]string{}, wds: map[string]int32{}, followed: map[string]bool{}}
	w.add(root)
	if gitDir != "" {
		w.add(gitDir)
		w.add(filepath.Join(gitDir, "refs", "heads"))
		go func() {
			w.follow(subfolders(root))
			w.on(nil, true) // what changed before they were watched
		}()
	}
	go w.read()
	return w, nil
}

// again watches everything afresh: events were dropped, or what git ignores
// changed.
func (w *inotifyWatcher) again() {
	w.mu.Lock()
	dirs := []string{w.root}
	for d := range w.dirs {
		dirs = append(dirs, d)
	}
	if w.gitDir != "" {
		dirs = append(dirs, w.gitDir, filepath.Join(w.gitDir, "refs", "heads"))
	}
	w.wmu.Lock()
	if !w.closed {
		for d := range w.wds {
			w.dropLocked(d)
		}
	}
	for _, d := range dirs {
		w.addLocked(d)
	}
	w.wmu.Unlock()
	w.mu.Unlock()
	if w.gitDir != "" {
		w.follow(subfolders(w.root))
	}
}

// add watches dir, and says whether it's watched.
func (w *inotifyWatcher) add(dir string) bool {
	w.wmu.Lock()
	defer w.wmu.Unlock()
	return w.addLocked(dir)
}

func (w *inotifyWatcher) addLocked(dir string) bool {
	if w.closed {
		return false // its descriptor may be another's by now
	}
	if _, ok := w.wds[dir]; ok {
		return true
	}
	wd, err := unix.InotifyAddWatch(w.fd, dir, inotifyMask)
	if err != nil {
		return false
	}
	w.wds[dir], w.byWD[int32(wd)] = int32(wd), append(w.byWD[int32(wd)], dir)
	return true
}

func (w *inotifyWatcher) unfollowLocked(dir string) {
	if w.followed[dir] {
		delete(w.followed, dir)
		filesFollowed.Add(-1)
	}
}

// follow watches dirs and the folders in them, to filesFollowMax, but not
// those git ignores (a build's output, node_modules) nor another
// repository (a submodule, a worktree: git's status doesn't say what changed
// in one). Each is watched before it's looked in, so a folder made
// meanwhile is found one way or the other.
func (w *inotifyWatcher) follow(dirs []string) {
	for len(dirs) > 0 {
		ignored, err := w.ignored(dirs)
		if err != nil {
			return // they could be a build's thousands
		}
		var next []string
		for _, dir := range dirs {
			if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil || ignored[dir] {
				continue
			}
			w.wmu.Lock()
			if filesFollowed.Load() >= filesFollowMax {
				w.wmu.Unlock()
				return
			}
			ok := w.addLocked(dir)
			if ok && !w.followed[dir] {
				w.followed[dir] = true
				filesFollowed.Add(1)
			}
			w.wmu.Unlock()
			if ok {
				next = append(next, subfolders(dir)...)
			}
		}
		dirs = next
	}
}

// subfolders is the folders in dir, but for a repository's .git.
func subfolders(dir string) []string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() && e.Name() != ".git" {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

// ignored is which of dirs (under the root) git ignores.
func (w *inotifyWatcher) ignored(dirs []string) (map[string]bool, error) {
	var in bytes.Buffer
	for _, dir := range dirs {
		if rel, err := filepath.Rel(w.root, dir); err == nil {
			in.WriteString("./" + rel + "\x00")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", w.root, "check-ignore", "-z", "--stdin")
	cmd.Stdin = &in
	o, err := cmd.Output()
	if err != nil && cmd.ProcessState.ExitCode() != 1 { // 1: none is ignored
		return nil, err
	}
	out := map[string]bool{}
	for _, p := range strings.Split(string(o), "\x00") {
		if p != "" {
			out[filepath.Join(w.root, p)] = true
		}
	}
	return out, nil
}

func (w *inotifyWatcher) set(dirs []string) {
	w.dirSet.set(dirs)
	keep := map[string]bool{}
	for _, d := range dirs {
		keep[d] = true
		w.add(d)
	}
	if w.gitDir != "" {
		keep[w.gitDir], keep[filepath.Join(w.gitDir, "refs", "heads")] = true, true
	}
	w.wmu.Lock()
	defer w.wmu.Unlock()
	for d := range w.wds {
		if !keep[d] && !w.followed[d] {
			w.dropLocked(d)
		}
	}
}

func (w *inotifyWatcher) dropLocked(dir string) {
	wd := w.wds[dir]
	delete(w.wds, dir)
	if names := slices.DeleteFunc(slices.Clone(w.byWD[wd]), func(d string) bool { return d == dir }); len(names) > 0 {
		w.byWD[wd] = names
	} else {
		delete(w.byWD, wd)
		_, _ = unix.InotifyRmWatch(w.fd, uint32(wd))
	}
	w.unfollowLocked(dir)
}

func (w *inotifyWatcher) close() {
	w.wmu.Lock()
	defer w.wmu.Unlock()
	w.closed = true
	for d := range w.followed {
		w.unfollowLocked(d)
	}
	_ = w.f.Close()
}

// otherRepo stops following dir, a repository of its own now, and the
// folders in it.
func (w *inotifyWatcher) otherRepo(dir string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.wmu.Lock()
	defer w.wmu.Unlock()
	if w.closed {
		return
	}
	for d := range w.followed {
		if d != dir && !strings.HasPrefix(d, dir+"/") {
			continue
		}
		if w.dirs[d] {
			w.unfollowLocked(d)
		} else {
			w.dropLocked(d)
		}
	}
}

// came watches dir, made or moved here, if the pane shows it, and says
// whether it does, and whether to follow it.
func (w *inotifyWatcher) came(dir string) (shown, follow bool) {
	w.mu.Lock()
	shown = w.dirs[dir]
	w.mu.Unlock()
	if shown {
		w.add(dir)
	}
	w.wmu.Lock()
	defer w.wmu.Unlock()
	parent := filepath.Dir(dir)
	return shown, filepath.Base(dir) != ".git" && (w.followed[parent] || w.gitDir != "" && parent == w.root)
}

// left stops watching dir, moved away or deleted, and the folders in it:
// their watches stay with them, whatever has their names next.
func (w *inotifyWatcher) left(dir string) {
	w.wmu.Lock()
	defer w.wmu.Unlock()
	if w.closed {
		return
	}
	for d := range w.wds {
		if d == dir || strings.HasPrefix(d, dir+"/") {
			w.dropLocked(d)
		}
	}
}

func (w *inotifyWatcher) read() {
	buf := make([]byte, 64*1024)
	for {
		n, err := w.f.Read(buf)
		if err != nil {
			return
		}
		var dirs, follow []string
		git, again := false, false
		for off := 0; off+unix.SizeofInotifyEvent <= n; {
			ev := (*unix.InotifyEvent)(unsafe.Pointer(&buf[off]))
			name := string(bytes.TrimRight(buf[off+unix.SizeofInotifyEvent:off+unix.SizeofInotifyEvent+int(ev.Len)], "\x00"))
			off += unix.SizeofInotifyEvent + int(ev.Len)
			if ev.Mask&unix.IN_Q_OVERFLOW != 0 {
				ds, _ := w.match(w.root, true) // (of no folder: some events were dropped)
				dirs, git, again = append(dirs, ds...), true, true
				continue
			}
			w.wmu.Lock()
			names := slices.Clone(w.byWD[ev.Wd])
			if ev.Mask&unix.IN_IGNORED != 0 { // deleted: one made in its place is another
				for _, dir := range names {
					delete(w.wds, dir)
					w.unfollowLocked(dir)
				}
				delete(w.byWD, ev.Wd)
			}
			w.wmu.Unlock()
			for _, dir := range names {
				path := filepath.Join(dir, name)
				switch {
				case w.gitDir == "" || dir == w.gitDir || strings.HasPrefix(dir, w.gitDir+"/"):
				case name == ".gitignore":
					again = again || ev.Mask&(unix.IN_CLOSE_WRITE|unix.IN_MOVED_TO|unix.IN_MOVED_FROM|unix.IN_DELETE) != 0
				case name == ".git" && dir != w.root && ev.Mask&(unix.IN_CREATE|unix.IN_MOVED_TO) != 0:
					w.otherRepo(dir)
					follow = slices.DeleteFunc(follow, func(d string) bool { return strings.HasPrefix(d, dir+"/") })
				}
				if ev.Mask&unix.IN_ISDIR != 0 && name != "" {
					if ev.Mask&(unix.IN_MOVED_FROM|unix.IN_DELETE) != 0 {
						w.left(path)
					}
					if ev.Mask&(unix.IN_CREATE|unix.IN_MOVED_TO) != 0 {
						shown, f := w.came(path)
						if shown {
							dirs = append(dirs, path) // what was made in it before it was watched
						}
						if f {
							follow = append(follow, path)
						}
					}
				}
				ds, g := w.match(dir, false)
				dirs, git = append(dirs, ds...), git || g
			}
		}
		if len(dirs) > 0 || git {
			w.on(dirs, git)
		}
		if again {
			w.again()
			dirs, _ = w.match(w.root, true) // events of the old watches are lost
			w.on(dirs, true)
		} else if len(follow) > 0 {
			w.follow(follow)
			w.on(nil, true) // what changed in them before they were watched
		}
	}
}
