package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/homegrownsw/hammock/internal/browserext"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// Hammock's browser extensions: one list (browserext.Store, in the state
// dir), loaded into every Group's browser profile. Chromium reads them only
// as the browser host starts, so adding or removing one restarts it (each
// page reloads where it was); a Web Store extension's update waits for the
// host's next start.

func browserExtensionsDir(dir string) string { return filepath.Join(dir, "browser-extensions") }

// chromeVersionFallback is the Chromium the host is built on, for the Web
// Store until a host has said (hello).
const chromeVersionFallback = "158.0.8127.108"

// extensionUpdateEvery is how often Web Store extensions are checked for
// updates.
var extensionUpdateEvery = 24 * time.Hour

var extensionHTTP = &http.Client{Timeout: 2 * time.Minute}

var welcomeMu sync.Mutex // firstWelcome's file

func (h *browserHub) chromeVersion() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.chrome != "" {
		return h.chrome
	}
	return chromeVersionFallback
}

// prepareExtensions readies the extensions before a host starts: updates
// fetched since the last start put in place, and the native messaging hosts
// they talk to (a password manager's app) copied from Chrome's own folders
// into the profile root, where Chromium looks for them. Returns the folder
// to load them from.
func (h *browserHub) prepareExtensions(root string) string {
	if updated, err := h.exts.ApplyStaged(); err != nil {
		h.d.log.Error("browser extension updates", "err", err)
	} else {
		for _, e := range updated {
			h.d.log.Info("updated browser extension", "id", e.ID, "version", e.Version)
		}
	}
	exts, _ := h.exts.List()
	ids := make([]string, 0, len(exts))
	for _, e := range exts {
		ids = append(ids, e.ID)
	}
	if home, err := os.UserHomeDir(); err == nil {
		if _, err := browserext.MirrorNativeHosts(ids, browserext.DefaultNativeHostDirs(home), filepath.Join(root, "NativeMessagingHosts")); err != nil {
			h.d.log.Error("browser extensions' native hosts", "err", err)
		}
	}
	return h.exts.Dir
}

// restart has the running host quit, so the next one (started at once, as
// there are browser panes) loads the extensions as they are now.
func (h *browserHub) restart() {
	h.mu.Lock()
	running := h.c != nil
	h.mu.Unlock()
	if running {
		h.d.log.Info("restarting the browser host for its extensions")
		h.send(map[string]any{"t": "quit"})
	}
}

// waitForExit waits (a while) for a host that quit to be gone, so the next
// one doesn't find its profiles still open.
func waitForExit(pid int) {
	for i := 0; pid > 0 && i < 50 && syscall.Kill(pid, 0) == nil; i++ {
		time.Sleep(100 * time.Millisecond)
	}
}

func extensionsReply(exts []browserext.Extension, added *browserext.Extension, warnings []string) *pb.ServerMessage {
	r := &pb.BrowserExtensions{Warnings: warnings}
	for _, e := range exts {
		r.Extensions = append(r.Extensions, extensionProto(e))
	}
	if added != nil {
		r.Added = extensionProto(*added)
	}
	return &pb.ServerMessage{Msg: &pb.ServerMessage_BrowserExtensions{BrowserExtensions: r}}
}

func extensionProto(e browserext.Extension) *pb.BrowserExtension {
	return &pb.BrowserExtension{Id: e.ID, Name: e.Name, Version: e.Version, Source: e.Source, Origin: e.Origin, IconPath: e.Icon, Off: e.Off}
}

// browserExtensionCommand: BrowserExtensionCommand (hmk browser extension,
// Settings ▸ Browser, the Web Store's Add to Chrome).
func (d *Daemon) browserExtensionCommand(ctx context.Context, m *pb.BrowserExtensionCommand) (*pb.ServerMessage, error) {
	h := d.browsers
	switch m.Action {
	case "list", "":
		exts, err := h.exts.List()
		return extensionsReply(exts, nil, nil), err
	case "check":
		return extensionsReply(nil, nil, browserext.Warnings([]byte(m.Manifest))), nil
	case "add":
		e, err := h.addExtension(ctx, m.Ref)
		if err != nil {
			return nil, err
		}
		d.log.Info("added browser extension", "id", e.ID, "name", e.Name, "source", e.Source)
		h.restart()
		exts, err := h.exts.List()
		return extensionsReply(exts, &e, nil), err
	case "remove":
		id := strings.TrimSpace(m.Ref)
		if _, err := h.exts.Get(id); err != nil {
			return nil, fmt.Errorf("no browser extension %q", id)
		}
		if err := h.exts.Remove(id); err != nil {
			return nil, err
		}
		d.log.Info("removed browser extension", "id", id)
		h.restart()
		exts, err := h.exts.List()
		return extensionsReply(exts, nil, nil), err
	case "on", "off":
		id := strings.TrimSpace(m.Ref)
		e, err := h.exts.Get(id)
		if err != nil {
			return nil, fmt.Errorf("no browser extension %q", id)
		}
		if off := m.Action == "off"; e.Off != off {
			if err := h.exts.SetOff(id, off); err != nil {
				return nil, err
			}
			d.log.Info("turned a browser extension "+m.Action, "id", id)
			h.restart()
		}
		exts, err := h.exts.List()
		return extensionsReply(exts, nil, nil), err
	}
	return nil, fmt.Errorf("unknown action %q (list, add, remove, on, off)", m.Action)
}

// addExtension installs from a Chrome Web Store link or id, or an unpacked
// extension's folder on this Mac.
func (h *browserHub) addExtension(ctx context.Context, ref string) (browserext.Extension, error) {
	ref = strings.TrimSpace(ref)
	if strings.HasPrefix(ref, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			ref = filepath.Join(home, ref[2:])
		}
	}
	if filepath.IsAbs(ref) {
		if st, err := os.Stat(ref); err != nil || !st.IsDir() {
			return browserext.Extension{}, fmt.Errorf("%s isn't a folder", ref)
		}
		return h.exts.AddFolder(ref)
	}
	id, ok := browserext.ParseWebStoreRef(ref)
	if !ok {
		return browserext.Extension{}, errors.New("not a Chrome Web Store link or extension id, nor an extension's folder")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	crx, err := browserext.Fetch(ctx, extensionHTTP, browserext.DownloadURL(id, h.chromeVersion()))
	if err != nil {
		return browserext.Extension{}, fmt.Errorf("couldn't download it from the Chrome Web Store: %w", err)
	}
	return h.exts.AddCRX(crx, browserext.SourceWebStore, "")
}

// updateExtensions checks the Web Store's extensions for updates once a
// day, and fetches each newer version for the host's next start.
func (h *browserHub) updateExtensions() {
	time.Sleep(time.Minute) // not while everything starts
	for {
		h.checkExtensionUpdates(context.Background())
		time.Sleep(extensionUpdateEvery)
	}
}

func (h *browserHub) checkExtensionUpdates(ctx context.Context) {
	exts, _ := h.exts.List()
	chrome := h.chromeVersion()
	for _, e := range exts {
		if e.Source != browserext.SourceWebStore {
			continue
		}
		if err := h.updateExtension(ctx, e, chrome); err != nil {
			h.d.log.Warn("browser extension update check", "id", e.ID, "err", err)
		}
	}
}

func (h *browserHub) updateExtension(ctx context.Context, e browserext.Extension, chrome string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	body, err := browserext.Fetch(ctx, extensionHTTP, browserext.UpdateCheckURL(e.ID, e.Version, chrome))
	if err != nil {
		return err
	}
	version, codebase, err := browserext.ParseUpdateCheck(body, e.ID)
	if err != nil || version == "" || browserext.CompareVersions(version, e.Version) <= 0 {
		return err
	}
	if u, err := url.Parse(codebase); err != nil || u.Scheme != "https" {
		return fmt.Errorf("update from %q: not https", codebase)
	}
	crx, err := browserext.Fetch(ctx, extensionHTTP, codebase)
	if err != nil {
		return err
	}
	staged, err := h.exts.Stage(crx)
	if err != nil {
		return err
	}
	h.d.log.Info("fetched a browser extension update", "id", e.ID, "version", staged.Version)
	return nil
}

// browserOpen opens what Chrome itself opened in a window (an extension's
// new tab or window, its welcome page) as a browser tab in the Group whose
// profile it came from. A page an extension opens as its profile loads
// (fresh: a welcome page, opened again in each Group's profile as it first
// loads the extension) opens only the first time.
// from is the page in use in that Group: the tab goes after its, and the
// app goes to it, as to a link the page opened.
func (d *Daemon) browserOpen(u, group, from string, fresh bool) {
	// An extension's options (chrome.runtime.openOptionsPage): Chrome shows
	// them over its Extensions page; Hammock opens the page itself.
	if rest, ok := strings.CutPrefix(u, "chrome://extensions/?options="); ok {
		u = d.browsers.exts.OptionsURL(rest)
	}
	if u == "" || isDevToolsAddress(u) || strings.HasPrefix(u, "chrome://") || strings.HasPrefix(u, "devtools://") {
		d.log.Info("ignored a page Chrome opened", "url", u)
		return
	}
	if fresh && !d.firstWelcome(u) {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	g := d.groups[group]
	if g == nil {
		d.log.Info("no Group for a page Chrome opened", "group", group)
		return
	}
	spec := &pb.PaneSpec{Url: u}
	var fromTab string
	if p := d.panes[from]; p != nil && p.isBrowser() {
		if t := d.tabs[p.tabID()]; t != nil && t.GroupId == g.Id {
			spec.CreatedByPaneId, fromTab = from, t.Id
		}
	}
	nt, err := d.createTab(g.Id, "", spec, "", "")
	if err != nil {
		d.log.Error("open a page Chrome opened", "err", err)
		return
	}
	if fromTab != "" {
		_ = d.moveTab(nt.Id, g.Id, slices.Index(g.TabIds, fromTab)+1)
	}
}

// firstWelcome records u (without its query and fragment) as opened, and
// says whether it's the first time.
func (d *Daemon) firstWelcome(u string) bool {
	key := u
	if p, err := url.Parse(u); err == nil {
		p.RawQuery, p.Fragment = "", ""
		key = p.String()
	}
	path := filepath.Join(d.cfg.Dir, "browser-extensions-welcomed.json")
	welcomeMu.Lock()
	defer welcomeMu.Unlock()
	var seen []string
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &seen)
	}
	if slices.Contains(seen, key) {
		return false
	}
	seen = append(seen, key)
	if b, err := json.Marshal(seen); err == nil {
		_ = os.WriteFile(path, b, 0o600)
	}
	return true
}
