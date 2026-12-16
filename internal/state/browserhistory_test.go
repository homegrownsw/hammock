package state

import (
	"path/filepath"
	"testing"
	"time"
)

func TestBrowserHistory(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.AddVisit("a", "https://example.com/", "Example", "https://example.com/favicon.ico", true, now.Add(-time.Hour)))
	must(s.AddVisit("a", "https://example.com/", "", "", false, now)) // keeps its title and icon
	must(s.AddVisit("a", "https://docs.example.com/100%_done", "Docs", "data:image/png;base64,AAAA", false, now.Add(-2*time.Hour)))
	must(s.AddVisit("b", "https://example.com/", "B's", "", false, now))

	es, err := s.History("a", "", 10)
	must(err)
	if len(es) != 2 || es[0].URL != "https://example.com/" || es[0].Title != "Example" || es[0].Icon != "https://example.com/favicon.ico" || es[1].Icon != "" || es[0].Visits != 2 || es[0].Typed != 1 {
		t.Fatalf("history: %+v", es)
	}
	must(s.SetVisitPage("a", "https://example.com/", "Example Domain", ""))
	must(s.SetVisitPage("a", "https://docs.example.com/100%_done", "", "https://docs.example.com/icon.png"))
	if es, _ := s.History("a", "docs", 1); len(es) != 1 || es[0].Title != "Docs" || es[0].Icon != "https://docs.example.com/icon.png" {
		t.Errorf("after SetVisitPage: %+v", es)
	}
	// Every word, in the address or the title, case ignored; % and _ are
	// plain characters.
	for text, want := range map[string]int{"EXAMPLE domain": 1, "docs": 1, "example": 2, "100%_": 1, "1000": 0, "%": 1, "nope": 0} {
		es, err := s.History("a", text, 10)
		must(err)
		if len(es) != want {
			t.Errorf("History(%q): %d, want %d", text, len(es), want)
		}
	}

	// Each Group's beyond its newest keep, and anything too old, go.
	must(s.AddVisit("a", "https://old.example.com/", "", "", false, now.Add(-100*24*time.Hour)))
	must(s.PruneHistory(1, HistoryKeepAge))
	es, _ = s.History("a", "", 10)
	if len(es) != 1 || es[0].Title != "Example Domain" {
		t.Errorf("after pruning: %+v", es)
	}
	if es, _ := s.History("b", "", 10); len(es) != 1 {
		t.Errorf("pruning a dropped b's: %+v", es)
	}

	must(s.KeepHistory(map[string]bool{"b": true}))
	if es, _ := s.History("a", "", 10); len(es) != 0 {
		t.Errorf("a gone Group's history kept: %+v", es)
	}
	must(s.ClearHistory("b"))
	if es, _ := s.History("b", "", 10); len(es) != 0 {
		t.Errorf("cleared history: %+v", es)
	}
}
