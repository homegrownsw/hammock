package daemon

// When a scheduled task runs next (schedules.go): weekdays at a time of
// day, or a five-field cron expression, both in the time zone of the times
// given (the computer's zone now: schedZone).

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// cronSpec is a parsed cron expression: the allowed values of each field.
type cronSpec struct {
	minute, hour, dom, month, dow uint64 // bit n set: value n allowed
	domStar, dowStar              bool   // the field was * (for the either-day rule)
}

var cronMacros = map[string]string{
	"@yearly": "0 0 1 1 *", "@annually": "0 0 1 1 *", "@monthly": "0 0 1 * *",
	"@weekly": "0 0 * * 0", "@daily": "0 0 * * *", "@midnight": "0 0 * * *", "@hourly": "0 * * * *",
}

var cronNames = map[string]int{
	"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6,
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
}

// parseCron reads "minute hour day-of-month month day-of-week", with *,
// lists, ranges, steps, names (mon, jan) and the @daily-style shorthands.
// Day of week 7 is Sunday too.
func parseCron(expr string) (*cronSpec, error) {
	expr = strings.TrimSpace(expr)
	if m, ok := cronMacros[strings.ToLower(expr)]; ok {
		expr = m
	}
	f := strings.Fields(expr)
	if len(f) != 5 {
		return nil, errors.New("a cron expression has five fields: minute hour day-of-month month day-of-week")
	}
	var s cronSpec
	var err error
	parts := []struct {
		name     string
		lo, hi   int
		dst      *uint64
		starFlag *bool
	}{
		{"minute", 0, 59, &s.minute, nil}, {"hour", 0, 23, &s.hour, nil},
		{"day of month", 1, 31, &s.dom, &s.domStar}, {"month", 1, 12, &s.month, nil},
		{"day of week", 0, 7, &s.dow, &s.dowStar},
	}
	for i, p := range parts {
		if *p.dst, err = cronField(f[i], p.lo, p.hi); err != nil {
			return nil, fmt.Errorf("cron %s: %w", p.name, err)
		}
		if p.starFlag != nil {
			// As cron does: a field starting with * (*/2 too) doesn't
			// restrict the day for the either-day rule.
			*p.starFlag = strings.HasPrefix(f[i], "*") || f[i] == "?"
		}
	}
	if s.dow&(1<<7) != 0 {
		s.dow |= 1 // 7 is Sunday
	}
	return &s, nil
}

func cronField(field string, lo, hi int) (uint64, error) {
	var bits uint64
	for _, part := range strings.Split(field, ",") {
		step := 1
		if i := strings.IndexByte(part, '/'); i >= 0 {
			n, err := strconv.Atoi(part[i+1:])
			if err != nil || n < 1 {
				return 0, fmt.Errorf("bad step in %q", part)
			}
			step, part = n, part[:i]
		}
		a, b := lo, hi
		switch {
		case part == "*" || part == "?":
		case strings.Contains(part, "-"):
			x, y, _ := strings.Cut(part, "-")
			var err error
			if a, err = cronValue(x); err != nil {
				return 0, err
			}
			if b, err = cronValue(y); err != nil {
				return 0, err
			}
		default:
			v, err := cronValue(part)
			if err != nil {
				return 0, err
			}
			a, b = v, v
			if step > 1 {
				b = hi // "5/15": from 5, every 15
			}
		}
		if a < lo || b > hi || a > b {
			return 0, fmt.Errorf("%q is outside %d–%d", part, lo, hi)
		}
		for v := a; ; v += step {
			bits |= 1 << v
			if step > b-v { // (not v+step > b: a huge step overflows)
				break
			}
		}
	}
	return bits, nil
}

func cronValue(s string) (int, error) {
	if v, ok := cronNames[strings.ToLower(s)]; ok {
		return v, nil
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("%q isn't a number", s)
	}
	return v, nil
}

func (s *cronSpec) dayMatches(t time.Time) bool {
	dom := s.dom&(1<<t.Day()) != 0
	dow := s.dow&(1<<int(t.Weekday())) != 0
	// Cron's rule: with both day fields restricted, either may match.
	if !s.domStar && !s.dowStar {
		return dom || dow
	}
	return dom && dow
}

// next is the first time after t that matches (zero if none within a few
// years). Around clock changes: a time the clock skips in spring runs as
// long after the change as it would have been (02:30 at 03:30, where 02:00
// becomes 03:00), and one in the hour repeated in autumn runs once, the
// first time (unless it's due every hour).
func (s *cronSpec) next(t time.Time) time.Time {
	t = t.Truncate(time.Minute).Add(time.Minute)
	limit := t.AddDate(5, 0, 0)
	allHours := s.hour == 1<<24-1
	// late is a run still to come that's due in time the clock skipped, just
	// before t or on the way from it.
	var late time.Time
	for u := t.Truncate(clockStep).Add(-changeSeen); u.Before(t) && late.IsZero(); u = u.Add(clockStep) {
		late = s.skipped(u, t)
	}
	for t.Before(limit) {
		if late.IsZero() {
			late = s.skipped(t, t)
		}
		if !late.IsZero() && !t.Before(late) {
			return late
		}
		// Days and hours are stepped to as instants: time.Date of a time the
		// clock skips can be one before it, and of one it repeats, either.
		if s.month&(1<<int(t.Month())) == 0 {
			t = dayStart(t.Year(), t.Month()+1, 1, t.Location())
			continue
		}
		if !s.dayMatches(t) {
			t = dayStart(t.Year(), t.Month(), t.Day()+1, t.Location())
			continue
		}
		if s.hour&(1<<t.Hour()) == 0 {
			t = t.Truncate(clockStep).Add(clockStep) // (not the hour: a change can come within it)
			continue
		}
		if s.minute&(1<<t.Minute()) == 0 || !allHours && secondPass(t) {
			t = t.Add(time.Minute)
			continue
		}
		return t
	}
	return time.Time{}
}

// clockStep: clocks change on a quarter of an hour, and are set to one
// (Chatham's go from 02:45 to 03:45). changeSeen is how long after a change
// what it did still matters: longer than any change.
const (
	clockStep  = 15 * time.Minute
	changeSeen = 3 * time.Hour
)

// skipped is when the first run due in the time the clock skipped to reach
// t runs, by the clock as it was before, if that's from from on (else zero).
func (s *cronSpec) skipped(t, from time.Time) time.Time {
	_, is := t.Zone()
	_, was := t.Add(-time.Minute).Zone()
	if is <= was {
		return time.Time{}
	}
	old := t.In(time.FixedZone("", was))
	for i := range (is - was) / 60 {
		m := old.Add(time.Duration(i) * time.Minute)
		if !m.Before(from) && s.month&(1<<int(m.Month())) != 0 && s.dayMatches(m) && s.hour&(1<<m.Hour()) != 0 && s.minute&(1<<m.Minute()) != 0 {
			return m.In(t.Location())
		}
	}
	return time.Time{}
}

// secondPass: the clock went back within the last few hours, and showed
// t's time before it did.
func secondPass(t time.Time) bool {
	_, is := t.Zone()
	_, was := t.Add(-changeSeen).Zone()
	if was <= is {
		return false
	}
	_, then := t.Add(-time.Duration(was-is) * time.Second).Zone()
	return then == was
}

// dayStart is the first instant of a day (a day or month past the end of
// its month or year carries over): 01:00 where the clock skips midnight,
// the first 00:00 where it repeats it.
func dayStart(year int, month time.Month, day int, loc *time.Location) time.Time {
	want := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	before := func(t time.Time) bool {
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Before(want)
	}
	t := time.Date(year, month, day, 0, 0, 0, 0, loc)
	for before(t) {
		t = t.Add(30 * time.Minute)
	}
	for u := t.Add(-30 * time.Minute); !before(u); u = u.Add(-30 * time.Minute) {
		t = u
	}
	return t
}

// weekdaySpec is the cron form of "these weekdays (none: every day) at
// minute m of the day".
func weekdaySpec(days []int32, m int32) *cronSpec {
	s := &cronSpec{minute: 1 << (m % 60), hour: 1 << (m / 60), dom: ^uint64(0), month: ^uint64(0), domStar: true}
	if len(days) == 0 {
		s.dow, s.dowStar = ^uint64(0), true
	}
	for _, d := range days {
		s.dow |= 1 << d
	}
	return s
}
