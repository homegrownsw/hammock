package browserext

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readManifest(t *testing.T, dir string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("manifest.json isn't valid JSON: %v", err)
	}
	return m
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func sampleCRX(t *testing.T, version string) []byte {
	return makeCRX(t, makeZip(t,
		zipEntry{name: "manifest.json", body: "\xef\xbb\xbf" + `{
			// a comment Chrome allows
			"name": "__MSG_extName__", "version": "` + version + `", "manifest_version": 3,
			"default_locale": "en_GB",
			"icons": {"16": "icons/16.png", "128": "icons/128.png", "48": "icons/48.png"},
			"permissions": ["storage"], "minimum_chrome_version": 120
		}`},
		zipEntry{name: "_locales/en_GB/messages.json", body: `{"EXTNAME": {"message": "Sample Vault"}}`},
		zipEntry{name: "icons/16.png", body: "png"},
		zipEntry{name: "icons/128.png", body: "png"},
		zipEntry{name: "_metadata/verified_contents.json", body: "[]"},
		zipEntry{name: "js/", body: ""},
		zipEntry{name: "js/background.js", body: "// background"},
	), crxOpts{idKey: testKey(t, 0), publisher: true})
}

func TestAddCRX(t *testing.T) {
	s := NewStore(filepath.Join(t.TempDir(), "browser-extensions"))
	ext, err := s.AddCRX(sampleCRX(t, "1.2.3"), SourceWebStore, "")
	if err != nil {
		t.Fatal(err)
	}
	want := Extension{
		ID:      IDFromKey(pubDER(t, testKey(t, 0))),
		Name:    "Sample Vault",
		Version: "1.2.3",
		Source:  SourceWebStore,
	}
	want.Dir = filepath.Join(s.Dir, want.ID)
	want.Icon = filepath.Join(want.Dir, "icons", "128.png")
	if ext != want {
		t.Errorf("AddCRX = %+v\nwant %+v", ext, want)
	}
	if _, err := os.Stat(filepath.Join(ext.Dir, "_metadata")); !errors.Is(err, os.ErrNotExist) {
		t.Error("_metadata wasn't removed")
	}
	if _, err := os.Stat(filepath.Join(ext.Dir, "js", "background.js")); err != nil {
		t.Error(err)
	}
	m := readManifest(t, ext.Dir)
	if m["key"] != base64.StdEncoding.EncodeToString(pubDER(t, testKey(t, 0))) {
		t.Errorf("manifest key = %v, want the CRX's public key", m["key"])
	}
	if m["minimum_chrome_version"] != float64(120) || m["default_locale"] != "en_GB" {
		t.Errorf("manifest lost fields: %v", m)
	}
	if got, err := s.Get(ext.ID); err != nil || got != want {
		t.Errorf("Get = %+v, %v", got, err)
	}
	if got := s.LoadPaths(); len(got) != 1 || got[0] != want.Dir {
		t.Errorf("LoadPaths = %v", got)
	}

	// The same extension again replaces it; from a folder, it's refused.
	if _, err := s.AddCRX(sampleCRX(t, "1.2.4"), SourceWebStore, ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ext.ID); got.Version != "1.2.4" {
		t.Errorf("re-added version = %s", got.Version)
	}
	if _, err := s.AddCRX(sampleCRX(t, "1.2.5"), SourceFolder, "/Users/me/ext"); err == nil {
		t.Error("AddCRX replaced a Web Store extension with one from another source")
	}
	assertNoScratch(t, s)
}

func TestAddCRXRejectsUnsafeArchives(t *testing.T) {
	manifest := zipEntry{name: "manifest.json", body: `{"name":"X","version":"1","manifest_version":3}`}
	tests := []struct {
		name  string
		entry zipEntry
	}{
		{"parent path", zipEntry{name: "../evil.txt", body: "x"}},
		{"nested parent path", zipEntry{name: "js/../../evil.txt", body: "x"}},
		{"absolute path", zipEntry{name: "/tmp/evil.txt", body: "x"}},
		{"backslash parent path", zipEntry{name: `..\evil.txt`, body: "x"}},
		{"symlink", zipEntry{name: "link", body: "/etc/passwd", mode: 0o120777}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			s := NewStore(filepath.Join(root, "store"))
			crx := makeCRX(t, makeZip(t, manifest, tt.entry), crxOpts{idKey: testKey(t, 0)})
			_, err := s.AddCRX(crx, SourceWebStore, "")
			if err == nil {
				t.Fatal("AddCRX accepted it")
			}
			if msg := err.Error(); !strings.Contains(msg, "unsafe path") && !strings.Contains(msg, "insecure") && !strings.Contains(msg, "link") {
				t.Errorf("refused for another reason: %v", err)
			}
			if _, err := os.Stat(filepath.Join(root, "evil.txt")); err == nil {
				t.Error("a file was written outside the store")
			}
			if exts, _ := s.List(); len(exts) != 0 {
				t.Errorf("installed %v", exts)
			}
			assertNoScratch(t, s)
		})
	}
}

func TestAddCRXNeedsManifest(t *testing.T) {
	s := NewStore(t.TempDir())
	for _, entries := range [][]zipEntry{
		{{name: "readme.txt", body: "x"}},
		{{name: "manifest.json", body: `{"name":"Old","version":"1","manifest_version":1}`}},
	} {
		crx := makeCRX(t, makeZip(t, entries...), crxOpts{idKey: testKey(t, 0)})
		if _, err := s.AddCRX(crx, SourceWebStore, ""); err == nil {
			t.Errorf("AddCRX accepted %v", entries)
		}
	}
}

func TestStageAndApply(t *testing.T) {
	s := NewStore(t.TempDir())
	ext, err := s.AddCRX(sampleCRX(t, "1.0"), SourceWebStore, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Stage(makeCRX(t, makeZip(t, zipEntry{name: "manifest.json", body: `{"name":"Other","version":"1","manifest_version":3}`}), crxOpts{idKey: testKey(t, 1)})); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Stage of an extension that isn't installed: %v", err)
	}

	staged, err := s.Stage(sampleCRX(t, "2.0"))
	if err != nil {
		t.Fatal(err)
	}
	if staged.Version != "2.0" || staged.Source != SourceWebStore {
		t.Errorf("Stage = %+v", staged)
	}
	if got, _ := s.Get(ext.ID); got.Version != "1.0" {
		t.Errorf("installed version changed before ApplyStaged: %s", got.Version)
	}
	if exts, _ := s.List(); len(exts) != 1 {
		t.Errorf("List shows the staged copy too: %v", exts)
	}

	changed, err := s.ApplyStaged()
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 1 || changed[0].Version != "2.0" || changed[0].Dir != ext.Dir {
		t.Errorf("ApplyStaged = %+v", changed)
	}
	if changed, _ := s.ApplyStaged(); len(changed) != 0 {
		t.Errorf("second ApplyStaged = %+v", changed)
	}

	// An update staged for an extension removed since is dropped.
	if _, err := s.Stage(sampleCRX(t, "3.0")); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(ext.ID); err != nil {
		t.Fatal(err)
	}
	if changed, err := s.ApplyStaged(); err != nil || len(changed) != 0 {
		t.Errorf("ApplyStaged after Remove = %+v, %v", changed, err)
	}
	assertNoScratch(t, s)
}

func TestAddFolder(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "my-extension")
	files := map[string]string{
		"manifest.json":              `{"name": "Folder Ext", "version": "0.1", "manifest_version": 3}`,
		"popup.html":                 "<p>hi</p>",
		"lib/util.js":                "// util",
		".git/config":                "[core]",
		".DS_Store":                  "x",
		".well-known/thing.json":     "{}",
		"node_modules/.cache/x.json": "{}",
	}
	writeFiles(t, src, files)
	s := NewStore(filepath.Join(root, "store"))

	ext, err := s.AddFolder(src)
	if err != nil {
		t.Fatal(err)
	}
	if ext.Name != "Folder Ext" || ext.Source != SourceFolder || ext.Origin != src || !isID(ext.ID) {
		t.Errorf("AddFolder = %+v", ext)
	}
	key, err := base64.StdEncoding.DecodeString(readManifest(t, ext.Dir)["key"].(string))
	if err != nil || IDFromKey(key) != ext.ID {
		t.Errorf("copied manifest's key doesn't give id %s", ext.ID)
	}
	for name, want := range map[string]bool{
		"popup.html": true, "lib/util.js": true, ".well-known/thing.json": true,
		".git/config": false, ".DS_Store": false, "node_modules/.cache/x.json": false,
	} {
		_, err := os.Stat(filepath.Join(ext.Dir, filepath.FromSlash(name)))
		if (err == nil) != want {
			t.Errorf("%s copied = %v, want %v", name, err == nil, want)
		}
	}
	if raw, _ := os.ReadFile(filepath.Join(src, "manifest.json")); string(raw) != files["manifest.json"] {
		t.Error("the source folder's manifest was changed")
	}
	if _, err := os.Stat(filepath.Join(src, metaFile)); err == nil {
		t.Error("wrote into the source folder")
	}

	// Adding it again updates it in place, under the same id.
	writeFiles(t, src, map[string]string{"manifest.json": `{"name": "Folder Ext", "version": "0.2", "manifest_version": 3}`})
	again, err := s.AddFolder(src)
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != ext.ID || again.Version != "0.2" {
		t.Errorf("re-added = %+v, want id %s version 0.2", again, ext.ID)
	}

	// Another folder without a key is another extension.
	other := filepath.Join(root, "other")
	writeFiles(t, other, map[string]string{"manifest.json": `{"name": "another", "version": "1", "manifest_version": 2}`})
	o, err := s.AddFolder(other)
	if err != nil {
		t.Fatal(err)
	}
	if o.ID == ext.ID {
		t.Error("two folders got the same id")
	}
	exts, _ := s.List()
	if len(exts) != 2 || exts[0].Name != "another" || exts[1].Name != "Folder Ext" {
		t.Errorf("List = %+v, want sorted by name ignoring case", exts)
	}
	assertNoScratch(t, s)
}

func TestAddFolderWithKey(t *testing.T) {
	root := t.TempDir()
	s := NewStore(filepath.Join(root, "store"))
	k := pubDER(t, testKey(t, 0))
	src := filepath.Join(root, "keyed")
	writeFiles(t, src, map[string]string{"manifest.json": `{"name": "Keyed", "version": "1", "manifest_version": 3, "key": "` + base64.StdEncoding.EncodeToString(k) + `"}`})

	ext, err := s.AddFolder(src)
	if err != nil {
		t.Fatal(err)
	}
	if ext.ID != IDFromKey(k) {
		t.Errorf("id = %s, want the manifest key's %s", ext.ID, IDFromKey(k))
	}

	// The Web Store copy of the same extension can't be added over it, nor the folder over the Web Store's.
	if _, err := s.AddCRX(sampleCRX(t, "1.0"), SourceWebStore, ""); err == nil || !strings.Contains(err.Error(), src) {
		t.Errorf("AddCRX over a folder extension: %v", err)
	}
	if err := s.Remove(ext.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddCRX(sampleCRX(t, "1.0"), SourceWebStore, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddFolder(src); err == nil || !strings.Contains(err.Error(), "Web Store") {
		t.Errorf("AddFolder over a Web Store extension: %v", err)
	}
}

func TestAddFolderRejects(t *testing.T) {
	root := t.TempDir()
	s := NewStore(filepath.Join(root, "store"))
	for name, manifest := range map[string]string{
		"no-manifest": "",
		"bad-version": `{"name": "x", "version": "1", "manifest_version": 1}`,
		"not-json":    `{"name": `,
	} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if manifest != "" {
			writeFiles(t, dir, map[string]string{"manifest.json": manifest})
		}
		if _, err := s.AddFolder(dir); err == nil {
			t.Errorf("%s: AddFolder accepted it", name)
		}
	}
}

func TestRemove(t *testing.T) {
	s := NewStore(t.TempDir())
	ext, err := s.AddCRX(sampleCRX(t, "1.0"), SourceWebStore, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(ext.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ext.ID); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Get after Remove: %v", err)
	}
	if err := s.Remove(ext.ID); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("second Remove: %v", err)
	}
	if err := s.Remove("../../etc"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Remove of a path: %v", err)
	}
	assertNoScratch(t, s)
}

func TestListSkipsOthers(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	writeFiles(t, dir, map[string]string{
		"abcdefghijklmnopabcdefghijklmnop/manifest.json":             `{"name": "__MSG_appName__", "version": "1", "manifest_version": 3}`,
		"abcdefghijklmnopabcdefghijklmnop/_locales/en/messages.json": `{"appname": {"message": "Fallback Locale"}}`,
		"bbcdefghijklmnopabcdefghijklmnop/readme.txt":                "no manifest",
		".staged/cbcdefghijklmnopabcdefghijklmnop/manifest.json":     `{"name": "Staged", "version": "1", "manifest_version": 3}`,
		"stray.txt": "x",
	})
	exts, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(exts) != 1 || exts[0].Name != "Fallback Locale" || exts[0].Source != "" {
		t.Errorf("List = %+v", exts)
	}
	if exts, err := NewStore(filepath.Join(dir, "missing")).List(); err != nil || len(exts) != 0 {
		t.Errorf("List of a missing store = %v, %v", exts, err)
	}
}

// assertNoScratch checks nothing was left behind but the store's extensions and staged updates.
func assertNoScratch(t *testing.T, s *Store) {
	t.Helper()
	entries, _ := os.ReadDir(s.Dir)
	for _, e := range entries {
		if n := e.Name(); strings.HasPrefix(n, ".") && n != ".staged" {
			t.Errorf("left %s in the store", n)
		}
	}
}

// An extension's options page, for Chrome's chrome://extensions/?options=ID.
func TestOptionsURL(t *testing.T) {
	s := NewStore(t.TempDir())
	add := func(manifest string) string {
		src := t.TempDir()
		if err := os.WriteFile(filepath.Join(src, "manifest.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		e, err := s.AddFolder(src)
		if err != nil {
			t.Fatal(err)
		}
		return e.ID
	}
	ui := add(`{"manifest_version": 3, "name": "A", "version": "1", "options_ui": {"page": "options/index.html"}}`)
	if got, want := s.OptionsURL(ui), "chrome-extension://"+ui+"/options/index.html"; got != want {
		t.Errorf("options_ui: %q, want %q", got, want)
	}
	old := add(`{"manifest_version": 2, "name": "B", "version": "1", "options_page": "opts.html"}`)
	if got := s.OptionsURL(old); got != "chrome-extension://"+old+"/opts.html" {
		t.Errorf("options_page: %q", got)
	}
	for _, id := range []string{add(`{"manifest_version": 3, "name": "C", "version": "1"}`),
		add(`{"manifest_version": 3, "name": "D", "version": "1", "options_page": "../../etc/x.html"}`), "missing"} {
		if got := s.OptionsURL(id); got != "" {
			t.Errorf("%s: %q, want none", id, got)
		}
	}
}

// An extension turned off stays installed but isn't loaded, through an update
// (a re-add of its folder), until it's turned on again or removed.
func TestSetOff(t *testing.T) {
	root := t.TempDir()
	s := NewStore(filepath.Join(root, "store"))
	src := filepath.Join(root, "ext")
	writeFiles(t, src, map[string]string{"manifest.json": `{"name": "Ext", "version": "1", "manifest_version": 3}`})
	ext, err := s.AddFolder(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetOff(ext.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddFolder(src); err != nil {
		t.Fatal(err)
	}
	exts, _ := s.List()
	if got, _ := s.Get(ext.ID); len(exts) != 1 || !exts[0].Off || !got.Off || len(s.LoadPaths()) != 0 {
		t.Fatalf("off: List %+v, Get %+v, LoadPaths %v", exts, got, s.LoadPaths())
	}
	if err := s.SetOff(ext.ID, false); err != nil {
		t.Fatal(err)
	}
	if paths := s.LoadPaths(); len(paths) != 1 || paths[0] != ext.Dir {
		t.Fatalf("on again: LoadPaths %v", paths)
	}
	s.SetOff(ext.ID, true)
	if err := s.Remove(ext.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddFolder(src); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ext.ID); got.Off {
		t.Error("added again after removing it, it's still off")
	}
	if err := s.SetOff("abcdefghijklmnopabcdefghijklmnop", true); err == nil {
		t.Error("turned off an extension that isn't installed")
	}
}
