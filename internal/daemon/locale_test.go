package daemon

import (
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestUTF8Locale(t *testing.T) {
	exists := func(name string) bool {
		return slices.Contains([]string{"en_US.UTF-8", "en_GB.UTF-8", "pl_PL.UTF-8", "zh_CN.UTF-8"}, name)
	}
	for apple, want := range map[string]string{
		"en_GB":              "en_GB.UTF-8",
		"pl_PL@currency=EUR": "pl_PL.UTF-8",
		"zh-Hans_CN":         "zh_CN.UTF-8",
		"en_PL":              "en_US.UTF-8",
		"pl":                 "en_US.UTF-8",
		"":                   "en_US.UTF-8",
	} {
		if got := utf8Locale(apple, exists); got != want {
			t.Errorf("utf8Locale(%q) = %q, want %q", apple, got, want)
		}
	}
}

func TestPanesHaveALocale(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	locale := func() (got []string) {
		for _, kv := range baseEnv() {
			if strings.HasPrefix(kv, "LANG=") || strings.HasPrefix(kv, "LC_") {
				got = append(got, kv)
			}
		}
		return got
	}
	t.Setenv("LANG", "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_CTYPE", "")
	if got := locale(); len(got) == 0 || !strings.HasPrefix(got[len(got)-1], "LANG=") || !strings.HasSuffix(got[len(got)-1], ".UTF-8") {
		t.Errorf("with no locale: %q, want a UTF-8 LANG last", got)
	}
	t.Setenv("LC_CTYPE", "pl_PL.UTF-8")
	if got := locale(); !slices.Contains(got, "LC_CTYPE=pl_PL.UTF-8") || slices.ContainsFunc(got, func(kv string) bool { return strings.HasPrefix(kv, "LANG=") && kv != "LANG=" }) {
		t.Errorf("with LC_CTYPE set: %q, want it alone", got)
	}
}
