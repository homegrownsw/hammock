package browserext

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

const sampleID = "abcdefghijklmnopabcdefghijklmnop"

func TestParseWebStoreRef(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{sampleID, sampleID},
		{"  " + sampleID + "\n", sampleID},
		{"https://chromewebstore.google.com/detail/sample-vault/" + sampleID, sampleID},
		{"https://chromewebstore.google.com/detail/sample-vault/" + sampleID + "/", sampleID},
		{"https://chromewebstore.google.com/detail/sample-vault/" + sampleID + "?hl=en-GB&authuser=0", sampleID},
		{"chromewebstore.google.com/detail/" + sampleID, sampleID},
		{"https://chrome.google.com/webstore/detail/sample-vault/" + sampleID + "?hl=en", sampleID},
		{"https://chromewebstore.google.com/detail/sample-vault/" + strings.ToUpper(sampleID), sampleID},
		{"https://example.com/detail/sample-vault/" + sampleID, ""},
		{"https://chromewebstore.google.com/category/extensions", ""},
		{"https://chromewebstore.google.com/detail/sample-vault/qrstuvwxyzqrstuvwxyzqrstuvwxyzqr", ""},
		{"abcdefghijklmnop", ""},
		{"", ""},
	}
	for _, tt := range tests {
		got, ok := ParseWebStoreRef(tt.in)
		if got != tt.want || ok != (tt.want != "") {
			t.Errorf("ParseWebStoreRef(%q) = %q, %v; want %q", tt.in, got, ok, tt.want)
		}
	}
}

func TestURLs(t *testing.T) {
	if got, want := DownloadURL(sampleID, "158.0.1.2"), "https://clients2.google.com/service/update2/crx?response=redirect&prodversion=158.0.1.2&acceptformat=crx3&x=id%3D"+sampleID+"%26uc"; got != want {
		t.Errorf("DownloadURL = %s\nwant %s", got, want)
	}
	if got, want := UpdateCheckURL(sampleID, "1.2.3", "158.0.1.2"), "https://clients2.google.com/service/update2/crx?prodversion=158.0.1.2&acceptformat=crx3&x=id%3D"+sampleID+"%26v%3D1.2.3%26uc"; got != want {
		t.Errorf("UpdateCheckURL = %s\nwant %s", got, want)
	}
}

func TestParseUpdateCheck(t *testing.T) {
	const otherID = "pppppppppppppppppppppppppppppppp"
	resp := func(apps string) []byte {
		return []byte(`<?xml version="1.0" encoding="UTF-8"?><gupdate xmlns="http://www.google.com/update2/response" protocol="2.0" server="prod">` + apps + `</gupdate>`)
	}
	tests := []struct {
		name                  string
		body                  []byte
		wantVersion, wantCode string
		wantErr               bool
	}{
		{"update", resp(`<app appid="` + otherID + `" status="ok"><updatecheck status="noupdate"/></app><app appid="` + sampleID + `" cohort="1::" status="ok"><updatecheck codebase="https://example.com/sample.crx" fp="1.abc" hash_sha256="00" size="10" status="ok" version="2.0.1"/></app>`), "2.0.1", "https://example.com/sample.crx", false},
		{"no update", resp(`<app appid="` + sampleID + `" status="ok"><updatecheck status="noupdate"/></app>`), "", "", false},
		{"missing app", resp(`<app appid="` + otherID + `" status="ok"><updatecheck status="noupdate"/></app>`), "", "", true},
		{"unknown app", resp(`<app appid="` + sampleID + `" status="error-unknownApplication"/>`), "", "", true},
		{"update without codebase", resp(`<app appid="` + sampleID + `" status="ok"><updatecheck status="ok" version="2"/></app>`), "", "", true},
		{"not XML", []byte("<html"), "", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, code, err := ParseUpdateCheck(tt.body, sampleID)
			if (err != nil) != tt.wantErr || v != tt.wantVersion || code != tt.wantCode {
				t.Errorf("ParseUpdateCheck = %q, %q, %v", v, code, err)
			}
		})
	}
}

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"1.0", "1.0", 0},
		{"1", "1.0.0.0", 0},
		{"1.2", "1.10", -1},
		{"2.0", "1.99.99.99", 1},
		{"8.10.60.24", "8.10.60.3", 1},
		{"1.0.1", "1.0", 1},
		{"0.9", "1", -1},
	}
	for _, tt := range tests {
		if got := CompareVersions(tt.a, tt.b); got != tt.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			if ua := r.Header.Get("User-Agent"); ua != "Hammock" {
				t.Errorf("User-Agent = %q", ua)
			}
			w.Write([]byte("crx bytes"))
		case "/big":
			chunk := make([]byte, 1<<20)
			for i := 0; i < 51; i++ {
				if _, err := w.Write(chunk); err != nil {
					return
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	if body, err := Fetch(ctx, srv.Client(), srv.URL+"/ok"); err != nil || string(body) != "crx bytes" {
		t.Errorf("Fetch = %q, %v", body, err)
	}
	if _, err := Fetch(ctx, srv.Client(), srv.URL+"/missing"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("Fetch of a 404: %v", err)
	}
	if _, err := Fetch(ctx, srv.Client(), srv.URL+"/big"); err == nil {
		t.Error("Fetch accepted 51 MiB")
	}
}

func TestMirrorNativeHosts(t *testing.T) {
	root := t.TempDir()
	user, system, dst := filepath.Join(root, "user"), filepath.Join(root, "system"), filepath.Join(root, "dst")
	const ext1, ext2 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	host := func(origins ...string) string {
		return `{"name": "com.example.host", "path": "/Applications/Example.app/host", "type": "stdio", "allowed_origins": ["` + strings.Join(origins, `", "`) + `"]}`
	}
	writeFiles(t, user, map[string]string{
		"com.example.vault.json": host("chrome-extension://" + ext1 + "/"),
		"com.example.other.json": host("chrome-extension://cccccccccccccccccccccccccccccccc/"),
		"com.example.both.json":  host("chrome-extension://" + ext2 + "/"),
		"notes.txt":              "not a manifest",
	})
	writeFiles(t, system, map[string]string{
		"com.example.vault.json":  host("chrome-extension://cccccccccccccccccccccccccccccccc/"), // shadowed by the user's
		"com.example.system.json": host("chrome-extension://" + ext2 + "/"),
	})
	writeFiles(t, dst, map[string]string{
		"com.example.mine.json": host("chrome-extension://" + ext1 + "/"),
	})
	dirs := []string{user, filepath.Join(root, "missing"), system}

	got, err := MirrorNativeHosts([]string{ext1, ext2}, dirs, dst)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"com.example.both.json", "com.example.system.json", "com.example.vault.json"}; !reflect.DeepEqual(got, want) {
		t.Errorf("copied %v, want %v", got, want)
	}
	if raw, _ := os.ReadFile(filepath.Join(dst, "com.example.vault.json")); !strings.Contains(string(raw), ext1) {
		t.Error("copied the shadowed manifest")
	}

	// With ext2 gone, its hosts go; the file someone else put there stays.
	got, err = MirrorNativeHosts([]string{ext1}, dirs, dst)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"com.example.vault.json"}; !reflect.DeepEqual(got, want) {
		t.Errorf("copied %v, want %v", got, want)
	}
	if names := dirNames(t, dst); !reflect.DeepEqual(names, []string{".hammock-mirrored", "com.example.mine.json", "com.example.vault.json"}) {
		t.Errorf("dst holds %v", names)
	}

	// A file that isn't its own is never overwritten.
	writeFiles(t, user, map[string]string{"com.example.mine.json": host("chrome-extension://" + ext1 + "/")})
	got, _ = MirrorNativeHosts([]string{ext1}, dirs, dst)
	if want := []string{"com.example.vault.json"}; !reflect.DeepEqual(got, want) {
		t.Errorf("copied %v, want %v", got, want)
	}

	if _, err := MirrorNativeHosts(nil, dirs, dst); err != nil {
		t.Fatal(err)
	}
	if names := dirNames(t, dst); !reflect.DeepEqual(names, []string{"com.example.mine.json"}) {
		t.Errorf("dst holds %v after every extension went", names)
	}
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func TestDefaultNativeHostDirs(t *testing.T) {
	dirs := DefaultNativeHostDirs("/Users/me")
	if dirs[0] != "/Users/me/Library/Application Support/Google/Chrome/NativeMessagingHosts" || len(dirs) != 6 {
		t.Errorf("DefaultNativeHostDirs = %v", dirs)
	}
}

func TestWarnings(t *testing.T) {
	tests := []struct {
		name     string
		manifest string
		want     []string
	}{
		{"password manager", `{"manifest_version": 3, "permissions": ["tabs", "storage", "nativeMessaging", "clipboardWrite", "contextMenus"], "host_permissions": ["<all_urls>"], "optional_permissions": ["history"]}`,
			[]string{allSitesWarning, "Read your browsing history", "Modify data you copy and paste", "Communicate with cooperating native applications"}},
		{"content script on every site", `{"manifest_version": 3, "content_scripts": [{"matches": ["https://*/*"], "js": ["a.js"]}]}`,
			[]string{allSitesWarning}},
		{"one host", `{"manifest_version": 3, "host_permissions": ["https://example.com/*"], "permissions": ["storage"]}`,
			[]string{"Read and change your data on example.com"}},
		{"three hosts, V2", `{"manifest_version": 2, "permissions": ["https://b.example.org/*", "http://a.example.com:8080/x", "*://*.example.net/*", "file:///*", "bookmarks"]}`,
			[]string{"Read and change your data on a.example.com, all example.net sites, and b.example.org", "Read and change your bookmarks"}},
		{"many hosts", `{"manifest_version": 3, "host_permissions": ["https://a.test/*", "https://b.test/*", "https://c.test/*", "https://d.test/*"]}`,
			[]string{"Read and change your data on a number of websites"}},
		{"history covers tabs", `{"manifest_version": 3, "permissions": ["tabs", "history", "webNavigation"]}`,
			[]string{"Read and change your browsing history on all your signed-in devices"}},
		{"proxy is all sites, once", `{"manifest_version": 3, "permissions": ["proxy", "declarativeNetRequest", "declarativeNetRequestWithHostAccess"], "host_permissions": ["*://*/*"]}`,
			[]string{allSitesWarning, "Block content on any page"}},
		{"nothing", `{"manifest_version": 3, "permissions": ["storage", "alarms"]}`, nil},
		{"not JSON", `{`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Warnings([]byte(tt.manifest)); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Warnings = %q\nwant %q", got, tt.want)
			}
		})
	}
}
