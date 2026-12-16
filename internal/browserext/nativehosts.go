package browserext

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const mirroredList = ".hammock-mirrored"

// DefaultNativeHostDirs are where Chromium browsers find native-messaging hosts (the desktop apps an
// extension talks to), the user's own first.
func DefaultNativeHostDirs(home string) []string {
	as := filepath.Join(home, "Library", "Application Support")
	return []string{
		filepath.Join(as, "Google", "Chrome", "NativeMessagingHosts"),
		filepath.Join(as, "Chromium", "NativeMessagingHosts"),
		filepath.Join(as, "BraveSoftware", "Brave-Browser", "NativeMessagingHosts"),
		filepath.Join(as, "Microsoft Edge", "NativeMessagingHosts"),
		"/Library/Google/Chrome/NativeMessagingHosts",
		"/Library/Application Support/Chromium/NativeMessagingHosts",
	}
}

// MirrorNativeHosts copies into dst the native-messaging host manifests in srcDirs (the first of each name)
// that let one of ids connect, so installed extensions reach the desktop apps they were made for. Ones it
// copied before that no longer qualify are removed; files it didn't copy are never touched.
func MirrorNativeHosts(ids []string, srcDirs []string, dst string) ([]string, error) {
	origins := map[string]bool{}
	for _, id := range ids {
		origins["chrome-extension://"+id+"/"] = true
	}
	prev := map[string]bool{}
	if raw, err := os.ReadFile(filepath.Join(dst, mirroredList)); err == nil {
		for _, name := range strings.Split(string(raw), "\n") {
			if name = strings.TrimSpace(name); name != "" {
				prev[name] = true
			}
		}
	}

	type host struct {
		name string
		data []byte
	}
	var want []host
	seen := map[string]bool{}
	cleanDst := filepath.Clean(dst)
	for _, dir := range srcDirs {
		if filepath.Clean(dir) == cleanDst {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if !strings.HasSuffix(name, ".json") || strings.HasPrefix(name, ".") || seen[name] {
				continue
			}
			seen[name] = true
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				continue
			}
			var m struct {
				AllowedOrigins []string `json:"allowed_origins"`
			}
			if json.Unmarshal(data, &m) != nil {
				continue
			}
			for _, o := range m.AllowedOrigins {
				if origins[o] {
					want = append(want, host{name, data})
					break
				}
			}
		}
	}

	if err := os.MkdirAll(dst, 0o700); err != nil {
		return nil, err
	}
	var copied []string
	var errs []error
	now := map[string]bool{}
	for _, h := range want {
		target := filepath.Join(dst, h.name)
		if !prev[h.name] {
			if _, err := os.Lstat(target); err == nil {
				continue // someone else's
			}
		}
		tmp := filepath.Join(dst, ".tmp-"+h.name)
		if err := os.WriteFile(tmp, h.data, 0o644); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := os.Rename(tmp, target); err != nil {
			os.Remove(tmp)
			errs = append(errs, err)
			continue
		}
		now[h.name] = true
		copied = append(copied, h.name)
	}
	for name := range prev {
		if now[name] || strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, ".") {
			continue
		}
		if err := os.Remove(filepath.Join(dst, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
			now[name] = true // still ours to remove next time
		}
	}

	names := make([]string, 0, len(now))
	for name := range now {
		names = append(names, name)
	}
	sort.Strings(names)
	sort.Strings(copied)
	list := filepath.Join(dst, mirroredList)
	if len(names) == 0 {
		if err := os.Remove(list); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	} else if err := os.WriteFile(list, []byte(strings.Join(names, "\n")+"\n"), 0o600); err != nil {
		errs = append(errs, err)
	}
	return copied, errors.Join(errs...)
}
