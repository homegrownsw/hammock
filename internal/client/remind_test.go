package client

import (
	"testing"
	"time"
)

func TestRemindTimes(t *testing.T) {
	london, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Skip(err)
	}
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, london)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		now  string
		want map[string]string
	}{
		{"2026-10-24 14:30", map[string]string{"hour": "2026-10-24 15:30", "evening": "2026-10-24 18:00", "tomorrow": "2026-10-25 09:00"}}, // the clocks go back that night
		{"2026-12-31 18:00", map[string]string{"hour": "2026-12-31 19:00", "tomorrow": "2027-01-01 09:00"}},
	} {
		got := RemindTimes(at(c.now))
		if len(got) != len(c.want) {
			t.Errorf("at %s: %v", c.now, got)
		}
		for _, g := range got {
			if !g.At.Equal(at(c.want[g.ID])) {
				t.Errorf("at %s, %s: %v, want %s", c.now, g.ID, g.At, c.want[g.ID])
			}
		}
	}
	for _, c := range []struct{ in, want string }{
		{"45m", "2026-12-24 20:15"}, {"tomorrow", "2026-12-25 09:00"}, {"21:00", "2026-12-24 21:00"},
		{"08:15", "2026-12-25 08:15"}, {"evening", ""}, {"soon", ""}, {"-1h", ""},
	} {
		got, err := ParseRemindTime(c.in, at("2026-12-24 19:30"))
		if (err != nil) != (c.want == "") || c.want != "" && !got.Equal(at(c.want)) {
			t.Errorf("%q: %v, %v; want %q", c.in, got, err, c.want)
		}
	}
}
