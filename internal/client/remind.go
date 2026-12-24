package client

import (
	"fmt"
	"strings"
	"time"
)

// A RemindTime is one Remind Me offers.
type RemindTime struct {
	ID, Label string
	At        time.Time
}

// RemindTimes are what Remind Me offers, in now's zone, as the apps do: in
// an hour, this evening (18:00, until then) and tomorrow morning (09:00).
func RemindTimes(now time.Time) []RemindTime {
	y, m, d := now.Date()
	out := []RemindTime{{"hour", "In 1 Hour", now.Add(time.Hour)}}
	if evening := time.Date(y, m, d, 18, 0, 0, 0, now.Location()); evening.After(now) {
		out = append(out, RemindTime{"evening", "This Evening", evening})
	}
	return append(out, RemindTime{"tomorrow", "Tomorrow Morning", time.Date(y, m, d+1, 9, 0, 0, 0, now.Location())})
}

// ParseRemindTime reads hmk remind's time: how long from now ("45m",
// "2h"), "evening", "tomorrow", or the next time it's HH:MM.
func ParseRemindTime(s string, now time.Time) (time.Time, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if d, err := time.ParseDuration(s); err == nil {
		if d <= 0 {
			return time.Time{}, fmt.Errorf("%q isn't a time to come", s)
		}
		return now.Add(d), nil
	}
	for _, t := range RemindTimes(now) {
		if t.ID == s {
			return t.At, nil
		}
	}
	if s == "evening" {
		return time.Time{}, fmt.Errorf("it's evening already: say how long from now (2h), or HH:MM")
	}
	c, err := time.Parse("15:04", s)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q isn't a time: say how long from now (45m, 2h), evening, tomorrow or HH:MM", s)
	}
	y, m, d := now.Date()
	at := time.Date(y, m, d, c.Hour(), c.Minute(), 0, 0, now.Location())
	if !at.After(now) {
		at = time.Date(y, m, d+1, c.Hour(), c.Minute(), 0, 0, now.Location())
	}
	return at, nil
}
