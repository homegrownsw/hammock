package daemon

import (
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
	"github.com/homegrownsw/hammock/internal/state"
)

// Each Group's browser history: the pages its browser panes went to, kept
// in the store (state.AddVisit) as long as the Group's browser profile is
// (dropGoneProfiles), for the address bar's suggestions. A Group whose
// profile is only in memory (browserProfileKey "") keeps none.

// browserVisits is what's needed to record visits: each pane's page last
// recorded, and the panes whose next page was typed in an address bar.
type browserVisits struct {
	mu    sync.Mutex
	last  map[string]string // pane → URL last recorded
	typed map[string]bool   // pane → its next visit was typed
}

// historyURL is u as history keeps it (without its #fragment), or "" for
// a page it doesn't keep: only web pages and files.
func historyURL(u string) string {
	pu, err := url.Parse(u)
	if err != nil || pu.User != nil {
		return ""
	}
	switch pu.Scheme {
	case "http", "https":
		if pu.Host == "" {
			return ""
		}
	case "file":
	default:
		return ""
	}
	pu.Fragment, pu.RawFragment = "", ""
	return pu.String()
}

// noteTyped says the next page pane id loads was typed in its address bar.
func (d *Daemon) noteTyped(id string) {
	v := &d.visits
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.typed == nil {
		v.typed = map[string]bool{}
	}
	v.typed[id] = true
}

// forgetVisits drops what's kept about a closed pane's visits.
func (d *Daemon) forgetVisits(id string) {
	v := &d.visits
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.last, id)
	delete(v.typed, id)
}

// recordVisit records a browser pane's page in its Group's history once it
// has loaded, and the page's title as it arrives. Callers hold d.mu.
func (d *Daemon) recordVisit(paneID string, info *pb.Pane) {
	if info.Loading || strings.HasPrefix(info.Url, DevToolsURL) {
		return
	}
	group := browserProfileKey(d.groupOfPane(paneID))
	u := historyURL(info.Url)
	if group == "" || u == "" {
		return
	}
	title := info.Title
	if title == info.Url {
		title = "" // no title of its own
	}
	v := &d.visits
	v.mu.Lock()
	if v.last == nil {
		v.last = map[string]string{}
	}
	same := v.last[paneID] == u
	v.last[paneID] = u
	typed := v.typed[paneID]
	delete(v.typed, paneID)
	v.mu.Unlock()
	if same {
		d.persist(d.store.SetVisitPage(group, u, title, info.FaviconUrl))
		return
	}
	d.persist(d.store.AddVisit(group, u, title, info.FaviconUrl, typed, time.Now()))
}

// browserHistory answers BrowserHistoryQuery.
func (d *Daemon) browserHistory(m *pb.BrowserHistoryQuery) (*pb.ServerMessage, error) {
	d.mu.Lock()
	_, ok := d.groups[m.GroupId]
	d.mu.Unlock()
	if !ok {
		return nil, errors.New("no such Group")
	}
	limit := int(m.Limit)
	if limit <= 0 {
		limit = 8
	}
	limit = min(limit, 50)
	r := &pb.BrowserHistory{}
	if group := browserProfileKey(m.GroupId); group != "" {
		// The most recent of those that match, ranked: enough to find the
		// best, however long the history.
		found, err := d.store.History(group, m.Text, 400)
		if err != nil {
			return nil, err
		}
		for _, e := range rankHistory(m.Text, found, limit, time.Now()) {
			r.Entries = append(r.Entries, &pb.BrowserHistoryEntry{Url: e.URL, Title: e.Title, IconUrl: e.Icon})
		}
	}
	return &pb.ServerMessage{Msg: &pb.ServerMessage_BrowserHistory{BrowserHistory: r}}, nil
}

// HistoryAddress is a page's address as the address bar completes it:
// without its scheme and www.
func HistoryAddress(u string) string {
	for _, p := range []string{"https://", "http://", "file://"} {
		if s, ok := strings.CutPrefix(u, p); ok {
			u = s
			break
		}
	}
	return strings.TrimPrefix(u, "www.")
}

// rankHistory orders the pages matching text best first, at most limit:
// first those whose address starts with it (as the address bar completes
// them), then those with a word starting with it, then the rest; within
// each, those visited (and typed) most, and most lately.
func rankHistory(text string, entries []state.HistoryEntry, limit int, now time.Time) []state.HistoryEntry {
	q := strings.ToLower(strings.TrimSpace(text))
	type scored struct {
		e     state.HistoryEntry
		tier  int
		score float64
	}
	var all []scored
	for _, e := range entries {
		addr := strings.ToLower(HistoryAddress(e.URL))
		tier := 2
		switch {
		case q == "" || strings.HasPrefix(addr, q) || strings.HasPrefix(strings.ToLower(e.URL), q):
			tier = 0
		case wordStarts(addr, q) || wordStarts(strings.ToLower(e.Title), q):
			tier = 1
		}
		all = append(all, scored{e, tier, frecency(e, now)})
	}
	slices.SortStableFunc(all, func(a, b scored) int {
		if a.tier != b.tier {
			return a.tier - b.tier
		}
		if a.score != b.score {
			if a.score > b.score {
				return -1
			}
			return 1
		}
		// A site's home before its pages: shorter first.
		return len(a.e.URL) - len(b.e.URL)
	})
	out := make([]state.HistoryEntry, 0, min(limit, len(all)))
	for _, s := range all {
		if len(out) == limit {
			break
		}
		out = append(out, s.e)
	}
	return out
}

// wordStarts reports whether a word in s (after anything but a letter or
// digit) starts with q.
func wordStarts(s, q string) bool {
	for i := 0; ; {
		j := strings.Index(s[i:], q)
		if j < 0 {
			return false
		}
		j += i
		if j == 0 || !isWordChar(s[j-1]) {
			return true
		}
		i = j + 1
	}
}

func isWordChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c >= 0x80
}

// frecency weighs a page by how often it was visited (typed counting more),
// less the longer ago it last was.
func frecency(e state.HistoryEntry, now time.Time) float64 {
	age := now.Sub(e.LastVisit)
	recency := 0.1
	switch {
	case age < 4*24*time.Hour:
		recency = 1
	case age < 14*24*time.Hour:
		recency = 0.7
	case age < 31*24*time.Hour:
		recency = 0.5
	case age < 90*24*time.Hour:
		recency = 0.3
	}
	return float64(e.Visits+2*e.Typed) * recency
}

// clearBrowsingData answers ClearBrowsingData: a Group loses its history,
// its cookies and site data, its cache. Cookies and cache go through one of
// its pages (DevTools' Network and Storage domains act on the page's whole
// profile, the Group's): its pages stay open, signed out.
func (d *Daemon) clearBrowsingData(m *pb.ClearBrowsingData) error {
	if !m.History && !m.Cookies && !m.Cache {
		return errors.New("nothing to clear: choose history, cookies or cache")
	}
	d.mu.Lock()
	_, ok := d.groups[m.GroupId]
	d.mu.Unlock()
	if !ok {
		return errors.New("no such Group")
	}
	group := browserProfileKey(m.GroupId)
	if m.Cookies || m.Cache {
		page, done, err := d.groupPage(m.GroupId)
		if err != nil {
			return err
		}
		defer done()
		if m.Cookies {
			// Site data is cleared site by site: every site in the history
			// (read before it's cleared) and every site with cookies.
			var pages []string
			if group != "" {
				found, err := d.store.History(group, "", state.HistoryKeepPerGroup)
				if err != nil {
					return err
				}
				for _, e := range found {
					pages = append(pages, e.URL)
				}
			}
			if err := d.browsers.clearSiteData(page, pages); err != nil {
				return err
			}
		}
		if m.Cache {
			if _, err := d.browsers.call(page, "Network.clearBrowserCache", nil, 0); err != nil {
				return err
			}
		}
	}
	if m.History && group != "" {
		if err := d.store.ClearHistory(group); err != nil {
			return err
		}
	}
	return nil
}

// groupPage is a web page in a Group's browser profile to make DevTools
// calls through: one of its browser panes, or, with none open, a blank page
// opened out of sight, which done closes.
func (d *Daemon) groupPage(groupID string) (id string, done func(), err error) {
	d.mu.Lock()
	for pid, p := range d.panes {
		if d.groupOfPane(pid) == groupID && p.isBrowser() && !strings.HasPrefix(p.snapshotInfo().Url, DevToolsURL) {
			id = pid
			break
		}
	}
	d.mu.Unlock()
	if id != "" {
		return id, func() {}, nil
	}
	id = newID("clear")
	d.browsers.create(id, "about:blank", browserProfileKey(groupID))
	done = func() { d.browsers.close(id) }
	// Until it's running (it fails at once before then).
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		_, err := d.browsers.call(id, "Browser.getVersion", nil, 5*time.Second)
		if err == nil {
			return id, done, nil
		}
		if time.Now().After(deadline) {
			done()
			return "", nil, err
		}
	}
}

// clearSiteData clears the cookies and site data (storage, databases,
// service workers) of the profile pane id's page is in: of every site with
// cookies, and the sites of pages (addresses).
func (h *browserHub) clearSiteData(id string, pages []string) error {
	// (Network.getAllCookies is deprecated for Storage.getCookies: either.
	// Without them, every site's cookies still go; the history's sites'
	// data too.)
	res, err := h.call(id, "Network.getAllCookies", nil, 0)
	if err != nil {
		res, _ = h.call(id, "Storage.getCookies", nil, 0)
	}
	var all struct {
		Cookies []struct {
			Domain string `json:"domain"`
		} `json:"cookies"`
	}
	_ = json.Unmarshal(res, &all)
	origins := map[string]bool{}
	for _, c := range all.Cookies {
		if host := strings.TrimPrefix(c.Domain, "."); host != "" {
			origins["https://"+host] = true
			origins["http://"+host] = true
		}
	}
	for _, u := range pages {
		if pu, err := url.Parse(u); err == nil && (pu.Scheme == "http" || pu.Scheme == "https") && pu.Host != "" {
			origins[pu.Scheme+"://"+pu.Host] = true
		}
	}
	if _, err := h.call(id, "Network.clearBrowserCookies", nil, 0); err != nil {
		return err
	}
	for o := range origins {
		params, _ := json.Marshal(map[string]string{"origin": o, "storageTypes": "all"})
		if _, err := h.call(id, "Storage.clearDataForOrigin", params, 0); err != nil {
			return err
		}
	}
	return nil
}

// clearedWhat is what m clears, in words.
func clearedWhat(m *pb.ClearBrowsingData) string {
	var parts []string
	if m.History {
		parts = append(parts, "browsing history")
	}
	if m.Cookies {
		parts = append(parts, "cookies and site data")
	}
	if m.Cache {
		parts = append(parts, "cached files")
	}
	switch len(parts) {
	case 0:
		return "nothing"
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}
