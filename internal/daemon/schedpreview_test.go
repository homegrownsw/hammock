package daemon

import (
	"strings"
	"testing"
	"time"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

func TestPreviewSchedule(t *testing.T) {
	start := time.Date(2026, 11, 4, 10, 0, 0, 0, time.Local) // a Wednesday
	useSchedClock(t, start)
	at := func(s string) int64 {
		tm, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
		if err != nil {
			t.Fatal(err)
		}
		return tm.UnixMilli()
	}
	preview := func(s *pb.Schedule, n int32) *pb.SchedulePreview {
		return previewSchedule(&pb.PreviewSchedule{Schedule: s, Count: n}).GetSchedulePreview()
	}
	for _, c := range []struct {
		name string
		s    *pb.Schedule
		n    int32
		want []string
	}{
		{"weekdays", &pb.Schedule{Weekdays: []int32{1, 2, 3, 4, 5}, MinuteOfDay: 8*60 + 30}, 0,
			[]string{"2026-11-05 08:30", "2026-11-06 08:30", "2026-11-09 08:30"}},
		{"every day, later today", &pb.Schedule{MinuteOfDay: 17 * 60}, 2, []string{"2026-11-04 17:00", "2026-11-05 17:00"}},
		{"cron", &pb.Schedule{Cron: "0 9 1 * *", Weekdays: []int32{1}}, 2, []string{"2026-12-01 09:00", "2027-01-01 09:00"}},
		{"once", &pb.Schedule{Timing: pb.Schedule_TIMING_ONCE, OnceUnixMs: at("2026-11-20 12:00")}, 3, []string{"2026-11-20 12:00"}},
		{"once, passed", &pb.Schedule{Timing: pb.Schedule_TIMING_ONCE, OnceUnixMs: at("2026-11-01 12:00")}, 3, nil},
		{"triggers only", &pb.Schedule{Timing: pb.Schedule_TIMING_EVENTS, Cron: "nonsense"}, 3, nil},
		{"never comes round", &pb.Schedule{Cron: "0 0 31 2 *"}, 3, nil},
	} {
		p := preview(c.s, c.n)
		if p.Error != "" {
			t.Errorf("%s: %s", c.name, p.Error)
			continue
		}
		var got []string
		for _, ms := range p.RunUnixMs {
			got = append(got, time.UnixMilli(ms).In(time.Local).Format("2006-01-02 15:04"))
		}
		if strings.Join(got, ", ") != strings.Join(c.want, ", ") {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	// What saving would refuse, in its words.
	for s, want := range map[*pb.Schedule]string{
		{Cron: "30 25 * * *"}:  "cron hour",
		{Cron: "30 8 * *"}:     "five fields",
		{MinuteOfDay: 24 * 60}: "time of day",
		{Weekdays: []int32{7}}: "weekday 7",
	} {
		if p := preview(s, 3); !strings.Contains(p.Error, want) || len(p.RunUnixMs) != 0 {
			t.Errorf("%v: %q (%d runs), want an error saying %q", s, p.Error, len(p.RunUnixMs), want)
		}
	}
	if n := len(preview(&pb.Schedule{Cron: "* * * * *"}, 50).RunUnixMs); n != 10 {
		t.Errorf("asked for 50: %d, want at most 10", n)
	}
	if !agentReachable(&pb.ClientMessage{Msg: &pb.ClientMessage_PreviewSchedule{}}) {
		t.Error("agents can't preview a schedule")
	}
}
