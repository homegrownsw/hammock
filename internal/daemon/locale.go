package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// localeEnv is the LANG to add to env, or nothing when env has a locale or
// this isn't a Mac. launchd gives the daemon none, and without one a Mac's
// programs take text for Mac Roman: pbcopy (which Claude Code copies with)
// turned "ą" into "ƒÖ". Terminal.app sets it for its shells too.
func localeEnv(env []string) []string {
	if runtime.GOOS != "darwin" {
		return nil
	}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if v != "" && (k == "LANG" || k == "LC_ALL" || k == "LC_CTYPE") {
			return nil
		}
	}
	return []string{"LANG=" + macLocale()}
}

// macLocale is this Mac's locale, asked for once: panes start with the
// daemon's lock held.
var macLocale = sync.OnceValue(func() string {
	out, _ := exec.Command("/usr/bin/defaults", "read", "-g", "AppleLocale").Output()
	return utf8Locale(strings.TrimSpace(string(out)), func(name string) bool {
		_, err := os.Stat(filepath.Join("/usr/share/locale", name))
		return err == nil
	})
})

// utf8Locale is the UTF-8 locale for a Mac's region setting ("en_GB",
// "zh-Hans_CN", "pl_PL@currency=EUR"), or en_US's when macOS has none for it
// (English in Poland, en_PL): a locale that doesn't exist counts as none.
func utf8Locale(apple string, exists func(string) bool) string {
	apple, _, _ = strings.Cut(apple, "@")
	lang, region, _ := strings.Cut(apple, "_")
	lang, _, _ = strings.Cut(lang, "-") // (its script)
	if name := lang + "_" + region + ".UTF-8"; lang != "" && region != "" && !strings.Contains(name, "/") && exists(name) {
		return name
	}
	return "en_US.UTF-8"
}
