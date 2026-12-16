package daemon

import (
	"context"
	"encoding/json"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
	"github.com/homegrownsw/hammock/internal/state"
)

func TestHistoryURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://example.com/a?b=1#top": "https://example.com/a?b=1",
		"http://localhost:3000/":        "http://localhost:3000/",
		"file:///tmp/index.html":        "file:///tmp/index.html",
		"about:blank":                   "",
		"data:text/html,hi":             "",
		"chrome://settings":             "",
		"hmk-devtools:pn_1":             "",
		"https://me:secret@example.com": "",
		"https:///nohost":               "",
	} {
		if got := historyURL(in); got != want {
			t.Errorf("historyURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRankHistory(t *testing.T) {
	now := time.Now()
	day := 24 * time.Hour
	entries := []state.HistoryEntry{
		{URL: "https://news.example.com/legit-story", Title: "A story", Visits: 50, LastVisit: now},
		{URL: "https://www.github.com/acme/widgets", Title: "acme/widgets", Visits: 3, LastVisit: now},
		{URL: "https://github.com/", Title: "GitHub", Visits: 3, LastVisit: now},
		{URL: "https://docs.example.com/", Title: "Using GitHub Actions", Visits: 9, LastVisit: now},
		{URL: "https://gitlab.example.com/", Title: "Old", Visits: 40, LastVisit: now.Add(-60 * day)},
	}
	urls := func(es []state.HistoryEntry) []string {
		var out []string
		for _, e := range es {
			out = append(out, e.URL)
		}
		return out
	}
	// Addresses starting with it (www. ignored) first, the home page before
	// a page with the same score; then a word of the title; then anywhere.
	got := urls(rankHistory("git", entries, 10, now))
	want := []string{"https://gitlab.example.com/", "https://github.com/", "https://www.github.com/acme/widgets",
		"https://docs.example.com/", "https://news.example.com/legit-story"}
	if !slices.Equal(got, want) {
		t.Errorf("rank(git):\n got %q\nwant %q", got, want)
	}
	if got := urls(rankHistory("git", entries, 2, now)); len(got) != 2 {
		t.Errorf("limit 2 gave %d", len(got))
	}
	// Typed counts for more than visited, and recent beats long ago.
	typed := []state.HistoryEntry{
		{URL: "https://a.example/", Visits: 6, LastVisit: now},
		{URL: "https://b.example/", Visits: 2, Typed: 3, LastVisit: now},
		{URL: "https://c.example/", Visits: 20, LastVisit: now.Add(-100 * day)},
	}
	if got := urls(rankHistory("", typed, 10, now)); !slices.Equal(got, []string{"https://b.example/", "https://a.example/", "https://c.example/"}) {
		t.Errorf("rank(\"\") = %q", got)
	}
}

func TestClearedWhat(t *testing.T) {
	if got := clearedWhat(&pb.ClearBrowsingData{History: true, Cookies: true, Cache: true}); got != "browsing history, cookies and site data and cached files" {
		t.Errorf("all: %q", got)
	}
	if got := clearedWhat(&pb.ClearBrowsingData{Cache: true}); got != "cached files" {
		t.Errorf("cache: %q", got)
	}
}

// A browser pane's pages go into its Group's history as they load (typed
// ones counting for more), the address bar gets them back, and clearing
// the Group's browsing data clears its history and, through the page, its
// cookies and every site's data.
func TestBrowserHistory(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	ui := dial(t, dir)
	msgs, conns := fakeBrowserHost(t, dir, func() map[string]any { return map[string]any{"t": "hello", "ids": []string{}} })
	d.browsers.path = "/nonexistent"

	group := func(name string) string {
		return client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: name}}}))
	}
	a, b := group("a"), group("b")
	tab := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{
		GroupId: a, Pane: &pb.PaneSpec{Url: "about:blank"},
	}}}))
	d.mu.Lock()
	page := d.tabs[tab].FocusedPaneId
	d.mu.Unlock()
	expectHostMsg(t, msgs, "create", page)
	var host net.Conn
	select {
	case host = <-conns:
	case <-time.After(5 * time.Second):
		t.Fatal("no host connection")
	}
	send := func(m map[string]any) {
		t.Helper()
		bs, _ := json.Marshal(m)
		if _, err := host.Write(append(bs, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	state := func(url, title string, loading bool, icon ...string) {
		m := map[string]any{"t": "state", "id": page, "url": url, "title": title, "loading": loading}
		if len(icon) > 0 {
			m["icon"] = icon[0]
		}
		send(m)
	}
	query := func(group, text string) []string {
		t.Helper()
		r := call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_BrowserHistoryQuery{BrowserHistoryQuery: &pb.BrowserHistoryQuery{GroupId: group, Text: text}}})
		var out []string
		for _, e := range r.GetBrowserHistory().Entries {
			out = append(out, strings.TrimSpace(e.Url+" "+e.Title+" "+e.IconUrl))
		}
		return out
	}
	waitFor := func(group, text string, want []string) {
		t.Helper()
		var got []string
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if got = query(group, text); slices.Equal(got, want) {
				return
			}
		}
		t.Fatalf("history(%q) = %q, want %q", text, got, want)
	}

	// Typed in the address bar, then a page linked from it; a loading page
	// isn't recorded until it's loaded, and its title follows.
	call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_BrowserNavigate{BrowserNavigate: &pb.BrowserNavigate{PaneId: page, Action: "load", Url: "docs.example.com"}}})
	state("https://docs.example.com/", "", true)
	state("https://docs.example.com/", "", false)
	state("https://docs.example.com/", "Docs", false)
	state("https://docs.example.com/", "Docs", false, "https://docs.example.com/favicon.ico")
	state("https://example.com/docs#intro", "Example", false)
	state("about:blank", "", false)
	icon := "https://docs.example.com/ Docs https://docs.example.com/favicon.ico"
	waitFor(a, "", []string{icon, "https://example.com/docs Example"})
	waitFor(a, "exa", []string{"https://example.com/docs Example", icon})
	if got := query(b, ""); len(got) != 0 {
		t.Fatalf("Group b has a's history: %q", got)
	}

	// Clearing: the fake host answers each DevTools call (answered: those it did).
	answered, others := make(chan map[string]any, 100), make(chan map[string]any, 100)
	go func() {
		for m := range msgs {
			if m["t"] != "cdp" {
				others <- m
				continue
			}
			result := map[string]any{}
			if m["method"] == "Network.getAllCookies" {
				result["cookies"] = []map[string]any{{"domain": ".login.example.net"}}
			}
			send(map[string]any{"t": "cdpResult", "seq": m["seq"], "ok": true, "result": result})
			if m["method"] != "Browser.getVersion" {
				answered <- m
			}
		}
	}()
	clear := func(m *pb.ClearBrowsingData) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := ui.Call(ctx, &pb.ClientMessage{Msg: &pb.ClientMessage_ClearBrowsingData{ClearBrowsingData: m}}); err != nil {
			t.Fatal(err)
		}
	}
	clear(&pb.ClearBrowsingData{GroupId: a, Cookies: true})
	var origins []string
	var methods []string
	for len(answered) > 0 {
		m := <-answered
		methods = append(methods, m["method"].(string))
		if m["method"] == "Storage.clearDataForOrigin" {
			origins = append(origins, m["params"].(map[string]any)["origin"].(string))
		}
	}
	slices.Sort(origins)
	if want := []string{"http://login.example.net", "https://docs.example.com", "https://example.com", "https://login.example.net"}; !slices.Equal(origins, want) {
		t.Errorf("cleared site data of %q, want %q", origins, want)
	}
	if !slices.Contains(methods, "Network.clearBrowserCookies") || slices.Contains(methods, "Network.clearBrowserCache") {
		t.Errorf("cookies alone called %q", methods)
	}
	if got := query(a, ""); len(got) != 2 {
		t.Errorf("clearing cookies alone cleared the history: %q", got)
	}

	clear(&pb.ClearBrowsingData{GroupId: a, History: true, Cache: true})
	if got := query(a, ""); len(got) != 0 {
		t.Errorf("history after clearing it: %q", got)
	}
	methods = nil
	for len(answered) > 0 {
		methods = append(methods, (<-answered)["method"].(string))
	}
	if !slices.Equal(methods, []string{"Network.clearBrowserCache"}) {
		t.Errorf("history and cache called %q", methods)
	}

	// A Group with no page open: through a blank one, opened for it in its
	// profile and closed after.
	clear(&pb.ClearBrowsingData{GroupId: b, Cache: true})
	created := expectHostMsg(t, others, "create", "")
	if created["group"] != b || created["url"] != "about:blank" {
		t.Errorf("opened %v", created)
	}
	expectHostMsg(t, others, "close", created["id"].(string))
	if m := <-answered; m["method"] != "Network.clearBrowserCache" || m["id"] != created["id"] {
		t.Errorf("cleared through %v", m)
	}
}
