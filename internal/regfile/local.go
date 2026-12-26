package regfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ErrRemote: on a network volume, or where the system would mount one.
var ErrRemote = errors.New("on a network volume")

// mount is a mounted volume.
type mount struct {
	point string
	local bool // a disk of this machine's, not a server or an automounter's folder
}

// OpenLocal is Open for a path that came from text nobody has vouched for:
// only a file on this machine's own disks, or on the volume near is on (the
// folder being worked in). Looking up a name in an automounter's folder
// (/net/HOST) contacts the server it names, and so does reading one from a
// network volume, so every step of the path, links' targets included, is
// checked against the mounted volumes before it's looked up.
func OpenLocal(path, near string) (*os.File, fs.FileInfo, error) {
	if !filepath.IsAbs(path) {
		return nil, nil, fs.ErrNotExist
	}
	ms, err := mounts()
	if err != nil {
		return nil, nil, err
	}
	home := "" // near's volume
	if near != "" {
		if real, err := filepath.EvalSymlinks(near); err == nil {
			home = mountOf(ms, real).point
		}
	}
	real, err := resolve(path, func(p string) bool {
		m := mountOf(ms, p)
		return m.local || home != "" && m.point == home
	})
	if err != nil {
		return nil, nil, err
	}
	return Open(real)
}

// resolve follows path's links, asking ok about each step before it's looked
// up: ErrRemote when it says no.
func resolve(path string, ok func(string) bool) (string, error) {
	split := func(p string) []string { return strings.Split(filepath.Clean(p), "/") }
	at, links := "/", 0
	for rest := split(path); len(rest) > 0; {
		name := rest[0]
		rest = rest[1:]
		if name == "" || name == "." {
			continue
		}
		next := filepath.Join(at, name) // ".." too: at has no links in it
		if !ok(next) {
			return "", ErrRemote
		}
		st, err := os.Lstat(next)
		if err != nil {
			return "", err
		}
		if st.Mode()&fs.ModeSymlink == 0 {
			at = next
			continue
		}
		if links++; links > 40 {
			return "", errors.New("too many links")
		}
		to, err := os.Readlink(next)
		if err != nil {
			return "", err
		}
		if filepath.IsAbs(to) {
			at = "/"
		}
		rest = append(split(to), rest...)
	}
	return at, nil
}

// mountOf is the volume path is on, by name alone. Case is ignored: the
// Mac's disks do, so /NET is /net.
func mountOf(ms []mount, path string) mount {
	var best mount
	most := -1
	path = plainPath(path)
	for _, m := range ms {
		p := strings.TrimSuffix(plainPath(m.point), "/")
		if len(path) >= len(p) && strings.EqualFold(path[:len(p)], p) && (len(path) == len(p) || path[len(p)] == '/') && len(p) >= most {
			best, most = m, len(p)
		}
	}
	return best
}

// plainPath is path without the Mac's other name for its data volume, which
// holds the same folders.
func plainPath(path string) string {
	const data = "/System/Volumes/Data"
	if len(path) < len(data) || !strings.EqualFold(path[:len(data)], data) {
		return path
	}
	if rest := path[len(data):]; rest == "" {
		return "/"
	} else if rest[0] == '/' {
		return rest
	}
	return path
}
