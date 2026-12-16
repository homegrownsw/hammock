package browserext

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// manifest keeps every field as it was, so a copy rewritten with a "key" loses nothing.
type manifest map[string]json.RawMessage

// parseManifest reads a manifest.json, which Chrome lets carry a BOM and comments.
func parseManifest(raw []byte) (manifest, error) {
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	var m manifest
	if err := json.Unmarshal(stripComments(raw), &m); err != nil {
		return nil, fmt.Errorf("manifest.json: %w", err)
	}
	if m == nil {
		return nil, errors.New("manifest.json isn't an object")
	}
	return m, nil
}

// stripComments blanks // and /* */ comments outside strings.
func stripComments(b []byte) []byte {
	if !bytes.Contains(b, []byte("/")) {
		return b
	}
	out := make([]byte, 0, len(b))
	inStr := false
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case inStr:
			out = append(out, c)
			if c == '\\' && i+1 < len(b) {
				i++
				out = append(out, b[i])
			} else if c == '"' {
				inStr = false
			}
		case c == '"':
			inStr = true
			out = append(out, c)
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			for i < len(b) && b[i] != '\n' {
				i++
			}
			out = append(out, '\n')
		case c == '/' && i+1 < len(b) && b[i+1] == '*':
			end := bytes.Index(b[i+2:], []byte("*/"))
			if end < 0 {
				return out
			}
			i += end + 3
			out = append(out, ' ')
		default:
			out = append(out, c)
		}
	}
	return out
}

func (m manifest) str(key string) string {
	var s string
	if raw, ok := m[key]; ok {
		_ = json.Unmarshal(raw, &s)
	}
	return s
}

func (m manifest) checkVersion() error {
	var v int
	if raw, ok := m["manifest_version"]; ok {
		_ = json.Unmarshal(raw, &v)
	}
	if v != 2 && v != 3 {
		return errors.New("manifest.json needs manifest_version 2 or 3")
	}
	return nil
}

// resolveName replaces a __MSG_name__ placeholder with the default locale's message.
func resolveName(dir, name, defaultLocale string) string {
	if !strings.HasPrefix(name, "__MSG_") || !strings.HasSuffix(name, "__") || len(name) <= 8 {
		return name
	}
	key := name[6 : len(name)-2]
	for _, loc := range []string{defaultLocale, "en", "en_US"} {
		if loc == "" || strings.ContainsAny(loc, `/\.`) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, "_locales", loc, "messages.json"))
		if err != nil {
			continue
		}
		var msgs map[string]struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(stripComments(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))), &msgs) != nil {
			continue
		}
		for k, v := range msgs {
			if strings.EqualFold(k, key) && v.Message != "" {
				return v.Message
			}
		}
	}
	return name
}

// findIcon picks the largest PNG among the manifest's icons, else its toolbar button's.
func findIcon(dir string, m manifest) string {
	for _, field := range []string{"icons", "action", "browser_action"} {
		raw, ok := m[field]
		if !ok {
			continue
		}
		if field != "icons" {
			var action struct {
				DefaultIcon json.RawMessage `json:"default_icon"`
			}
			if json.Unmarshal(raw, &action) != nil || action.DefaultIcon == nil {
				continue
			}
			raw = action.DefaultIcon
			var single string
			if json.Unmarshal(raw, &single) == nil {
				if p := iconPath(dir, single); p != "" {
					return p
				}
				continue
			}
		}
		var sizes map[string]string
		if json.Unmarshal(raw, &sizes) != nil {
			continue
		}
		keys := make([]string, 0, len(sizes))
		for k := range sizes {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			a, _ := strconv.Atoi(keys[i])
			b, _ := strconv.Atoi(keys[j])
			return a > b
		})
		for _, k := range keys {
			if p := iconPath(dir, sizes[k]); p != "" {
				return p
			}
		}
	}
	return ""
}

func iconPath(dir, rel string) string {
	if !strings.EqualFold(filepath.Ext(rel), ".png") {
		return ""
	}
	p, ok := within(dir, rel)
	if !ok {
		return ""
	}
	if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	return p
}

// within joins a manifest's relative path onto dir, refusing one that leaves it.
func within(dir, rel string) (string, bool) {
	clean := filepath.Clean(filepath.FromSlash(strings.TrimLeft(rel, "/")))
	if clean == "." || filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.Join(dir, clean), true
}

// CompareVersions orders Chrome extension versions (1–4 dot-separated integers): -1, 0 or 1. Missing parts
// count as 0, and a part that isn't a number as 0 too.
func CompareVersions(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y uint64
		if i < len(pa) {
			x, _ = strconv.ParseUint(strings.TrimSpace(pa[i]), 10, 64)
		}
		if i < len(pb) {
			y, _ = strconv.ParseUint(strings.TrimSpace(pb[i]), 10, 64)
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}
