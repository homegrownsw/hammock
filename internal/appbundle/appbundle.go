// Package appbundle reads the Info.plist of the Mac app a binary is bundled
// in (hmkd, hmk and the helpers are, in Contents/MacOS or Contents/Helpers):
// which state dir, launchd label and remote port that copy of Hammock uses.
package appbundle

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// infos are the keys read so far: a running binary's app is the one it
// started in, and the config's folder (hammockconfig.Dir) asks on every read.
var infos sync.Map // key → string

// Info is a string key from the enclosing app's Info.plist
// (Contents/MacOS/x or Contents/Helpers/x -> Contents/Info.plist), or ""
// outside an app.
func Info(key string) string {
	if v, ok := infos.Load(key); ok {
		return v.(string)
	}
	v, sure := info(key)
	if sure {
		infos.Store(key, v)
	}
	return v
}

// info is Info read from the app, and whether that's sure: not if the
// app's Info.plist couldn't be read (being replaced, say), so it's asked
// again next time.
func info(key string) (v string, sure bool) {
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "..", "Info.plist"))
	if err != nil {
		// Outside an app, there's none to read.
		return "", !strings.Contains(filepath.ToSlash(exe), ".app/Contents/")
	}
	re := regexp.MustCompile(`<key>` + regexp.QuoteMeta(key) + `</key>\s*<string>([^<]+)</string>`)
	if m := re.FindSubmatch(b); m != nil {
		return string(m[1]), true
	}
	return "", true
}
