package state

import (
	"strings"
	"time"
)

// Each Group's browser history (the pages its browser panes visited), for
// the address bar's suggestions. Kept per Group, as its browser profile is.

// The history keeps at most HistoryKeepPerGroup pages a Group, and none
// last visited longer ago than HistoryKeepAge.
const (
	HistoryKeepPerGroup = 5000
	HistoryKeepAge      = 90 * 24 * time.Hour
	historyPruneEvery   = 200
	historyTitleMax     = 300
	historyURLMax       = 4096
)

// HistoryEntry is a page in a Group's history.
type HistoryEntry struct {
	URL, Title    string
	Icon          string // its favicon's address
	Visits, Typed int    // typed: times it was gone to from the address bar
	LastVisit     time.Time
}

// AddVisit records a visit to url in group's history, at, with its title
// and favicon's address (each kept from before when "") and whether the
// address was typed.
func (s *Store) AddVisit(group, url, title, icon string, typed bool, at time.Time) error {
	if len(url) > historyURLMax {
		return nil // a data URL or the like: nothing to suggest
	}
	t := 0
	if typed {
		t = 1
	}
	_, err := s.db.Exec(`INSERT INTO browser_history(group_id, url, title, icon, visits, typed, last_visit) VALUES(?,?,?,?,1,?,?)
		ON CONFLICT(group_id, url) DO UPDATE SET visits = visits + 1, typed = typed + excluded.typed, last_visit = excluded.last_visit,
		title = CASE WHEN excluded.title = '' THEN title ELSE excluded.title END,
		icon = CASE WHEN excluded.icon = '' THEN icon ELSE excluded.icon END`,
		group, url, AuditText(title, historyTitleMax), historyIcon(icon), t, at.UnixMilli())
	if err == nil && s.visits.Add(1)%historyPruneEvery == 0 {
		err = s.PruneHistory(HistoryKeepPerGroup, HistoryKeepAge)
	}
	return err
}

// SetVisitPage gives a page in group's history its title and favicon's
// address, those not "" (they often arrive after the page's address).
func (s *Store) SetVisitPage(group, url, title, icon string) error {
	icon = historyIcon(icon)
	if title == "" && icon == "" {
		return nil
	}
	_, err := s.db.Exec(`UPDATE browser_history SET title = CASE WHEN ? = '' THEN title ELSE ? END, icon = CASE WHEN ? = '' THEN icon ELSE ? END
		WHERE group_id = ? AND url = ?`, title, AuditText(title, historyTitleMax), icon, icon, group, url)
	return err
}

// historyIcon is a favicon's address as history keeps it: a web address
// ("" for a data: URL or the like, too big to keep).
func historyIcon(icon string) string {
	if len(icon) > historyURLMax || !(strings.HasPrefix(icon, "https://") || strings.HasPrefix(icon, "http://")) {
		return ""
	}
	return icon
}

// History is group's pages whose address or title contains every word of
// text (case ignored; all of them for ""), at most limit, most recently
// visited first.
func (s *Store) History(group, text string, limit int) ([]HistoryEntry, error) {
	q := `SELECT url, title, icon, visits, typed, last_visit FROM browser_history WHERE group_id = ?`
	args := []any{group}
	for _, w := range strings.Fields(strings.ToLower(text)) {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(w) + "%"
		q += ` AND (lower(url) LIKE ? ESCAPE '\' OR lower(title) LIKE ? ESCAPE '\')`
		args = append(args, like, like)
	}
	q += ` ORDER BY last_visit DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HistoryEntry
	for rows.Next() {
		var e HistoryEntry
		var ms int64
		if err := rows.Scan(&e.URL, &e.Title, &e.Icon, &e.Visits, &e.Typed, &ms); err != nil {
			return nil, err
		}
		e.LastVisit = time.UnixMilli(ms)
		out = append(out, e)
	}
	return out, rows.Err()
}

// ClearHistory forgets group's history.
func (s *Store) ClearHistory(group string) error {
	_, err := s.db.Exec(`DELETE FROM browser_history WHERE group_id = ?`, group)
	return err
}

// KeepHistory forgets the history of every Group not in groups.
func (s *Store) KeepHistory(groups map[string]bool) error {
	rows, err := s.db.Query(`SELECT DISTINCT group_id FROM browser_history`)
	if err != nil {
		return err
	}
	var gone []string
	for rows.Next() {
		var g string
		if err := rows.Scan(&g); err != nil {
			rows.Close()
			return err
		}
		if !groups[g] {
			gone = append(gone, g)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, g := range gone {
		if err := s.ClearHistory(g); err != nil {
			return err
		}
	}
	return nil
}

// PruneHistory drops pages last visited longer ago than maxAge, and each
// Group's beyond its keep most recently visited.
func (s *Store) PruneHistory(keep int, maxAge time.Duration) error {
	_, err := s.db.Exec(`DELETE FROM browser_history WHERE last_visit < ? OR rowid IN (
		SELECT rowid FROM (SELECT rowid, row_number() OVER (PARTITION BY group_id ORDER BY last_visit DESC) AS n FROM browser_history) WHERE n > ?)`,
		time.Now().Add(-maxAge).UnixMilli(), keep)
	return err
}
