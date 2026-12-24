package schedtrig

import (
	"cmp"
	"testing"
	"time"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// GitHub commit and release triggers, in the folder's repository or one
// named after @, read back as written.
func TestParseGitHubCommitAndRelease(t *testing.T) {
	for spec, want := range map[string]string{
		"github:commit":                             "A new commit on the default branch",
		"github:commit=dev":                         "A new commit on dev",
		"github:commit@mitchellh/go-libghostty":     "A new commit on the default branch (mitchellh/go-libghostty)",
		"github:release":                            "A new release or tag",
		"github:release=vt-*@ghostty-org/ghostty":   "A new release or tag matching vt-* (ghostty-org/ghostty)",
		"github:label=needs triage@acme/widgets":    "An issue or pull request is labelled “needs triage” (acme/widgets)",
		"github:label=me@example.com":               "An issue or pull request is labelled “me@example.com”",
		"gh:merged@https://github.com/acme/widgets": "My pull request is merged (acme/widgets)",
	} {
		tr, err := Parse(spec, nil)
		if err != nil {
			t.Fatalf("%s: %v", spec, err)
		}
		if got := Describe(tr, nil); got != want {
			t.Errorf("%s: %q, want %q", spec, got, want)
		}
		again, err := Parse(Spec(tr), nil)
		if err != nil || Spec(again) != Spec(tr) {
			t.Errorf("%s: written as %q, read back as %q (%v)", spec, Spec(tr), Spec(again), err)
		}
	}
	if _, err := Parse("github:release=[v", nil); err == nil {
		t.Error("a bad tag pattern was taken")
	}
}

func TestGitHubRepo(t *testing.T) {
	for in, want := range map[string]string{
		"acme/widgets":                            "acme/widgets",
		"https://github.com/acme/widgets.git":     "acme/widgets",
		"git@github.com:acme/widgets.git":         "acme/widgets",
		"ssh://git@github.com/acme/widgets":       "acme/widgets",
		"https://gitlab.com/acme/widgets":         "",
		"acme":                                    "",
		"acme/widgets/tree/main":                  "",
		"tangled.org/mitchellh.com/go-libghostty": "",
	} {
		if got := GitHubRepo(in); got != want {
			t.Errorf("GitHubRepo(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTagMatchesAndCooldownWords(t *testing.T) {
	if !TagMatches("", "anything") || !TagMatches("vt-*", "vt-1.0.2") || TagMatches("vt-*", "v1.0") {
		t.Error("TagMatches")
	}
	for secs, want := range map[int]string{86400: "1 day cooldown", 604800: "1 week cooldown", 2592000: "1 month cooldown", 3600: "1 hour cooldown"} {
		if got := CooldownWords(secs); got != want {
			t.Errorf("CooldownWords(%d) = %q, want %q", secs, got, want)
		}
	}
}

// A command check is said in words with its command whole, written out as
// hmk's options; a trigger's status line says when it looked and fired.
func TestCheckWordsAndStatus(t *testing.T) {
	c := &pb.EventTrigger{Kind: &pb.EventTrigger_Check{Check: &pb.CommandCheckTrigger{Command: "make test && echo 'ok'", EveryMinutes: 60, On: pb.CommandCheckTrigger_ON_RECOVER}}}
	if got := Describe(c, nil); got != "“make test && echo 'ok'” passes again, checked every hour" {
		t.Errorf("Describe: %q", got)
	}
	if got := Spec(c); got != `--check-cmd 'make test && echo '\''ok'\''' --check-every 60 --check-on recover` {
		t.Errorf("Spec: %q", got)
	}
	if _, err := Parse("check:5", nil); err == nil {
		t.Error("a check parsed as --trigger")
	}
	if tr, err := Parse("shortcut", nil); err != nil || Kind(tr) != "shortcut" || Describe(tr, nil) != "Shortcuts runs it" {
		t.Errorf("shortcut: %v %v", tr, err)
	}
	now := time.Date(2026, 11, 27, 15, 0, 0, 0, time.Local)
	tr := &pb.EventTrigger{CheckedUnixMs: now.Add(-2 * time.Minute).UnixMilli(), FiredUnixMs: now.Add(-25 * time.Hour).UnixMilli()}
	if got := Status(tr, now); got != "Last checked 2 min ago · last fired yesterday 14:00" {
		t.Errorf("Status: %q", got)
	}
	tr = &pb.EventTrigger{FiredUnixMs: now.Add(-time.Hour).UnixMilli(), Held: "waiting for its cooldown, until 15:05"}
	if got := Status(tr, now); got != "Last fired 14:00 · waiting for its cooldown, until 15:05" {
		t.Errorf("Status: %q", got)
	}
	if Status(&pb.EventTrigger{}, now) != "" {
		t.Error("a status for nothing")
	}
}

// Yesterday is yesterday, however long the clocks made it.
func TestWhenAcrossClockChanges(t *testing.T) {
	loc, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	at := func(m time.Month, d int) time.Time { return time.Date(2026, m, d, 14, 2, 0, 0, loc) }
	for _, c := range []struct {
		at, now time.Time
		want    string
	}{
		{at(3, 29), at(3, 30), "yesterday 14:02"}, // 23 hours long
		{at(3, 28), at(3, 30), "Sat 14:02"},
		{at(10, 25), at(10, 26), "yesterday 14:02"}, // 25 hours
		{at(10, 26), at(10, 26), "14:02"},
	} {
		if got := When(c.at, c.now); got != c.want {
			t.Errorf("%s from %s: %q, want %q", c.at, c.now, got, c.want)
		}
	}
}

// A schedule's when in words, as hmk (days joined by ", ") and the TUI
// (by ",") say it.
func TestScheduleWhen(t *testing.T) {
	ci := &pb.EventTrigger{Kind: &pb.EventTrigger_Github{Github: &pb.GitHubTrigger{Event: pb.GitHubTrigger_EVENT_CI_FAILED}}}
	hook := &pb.EventTrigger{Kind: &pb.EventTrigger_Webhook{Webhook: &pb.WebhookTrigger{}}}
	once := time.Date(2026, 12, 23, 17, 0, 0, 0, time.Local).UnixMilli()
	for _, c := range []struct {
		s        *pb.Schedule
		hmk, tui string
	}{
		{&pb.Schedule{MinuteOfDay: 7 * 60}, "every day at 07:00", ""},
		{&pb.Schedule{Weekdays: []int32{0, 1, 2, 3, 4, 5, 6}, MinuteOfDay: 7 * 60}, "every day at 07:00", ""},
		{&pb.Schedule{Weekdays: []int32{1, 2, 3, 4, 5}, MinuteOfDay: 8*60 + 30}, "weekdays at 08:30", ""},
		{&pb.Schedule{Weekdays: []int32{0, 6}, MinuteOfDay: 23*60 + 5}, "weekends at 23:05", ""},
		{&pb.Schedule{Weekdays: []int32{0, 1, 3}, MinuteOfDay: 9 * 60}, "Sun, Mon, Wed at 09:00", "Sun,Mon,Wed at 09:00"},
		{&pb.Schedule{Cron: "0 * * * *", Weekdays: []int32{1}}, "cron 0 * * * *", ""},
		{&pb.Schedule{Timing: pb.Schedule_TIMING_ONCE, OnceUnixMs: once}, "once, 23 Dec 2026 17:00", ""},
		{&pb.Schedule{Timing: pb.Schedule_TIMING_EVENTS}, "never", ""},
		{&pb.Schedule{Timing: pb.Schedule_TIMING_EVENTS, Events: []*pb.EventTrigger{ci}}, "on github:ci-failed", ""},
		{&pb.Schedule{Timing: pb.Schedule_TIMING_EVENTS, Events: []*pb.EventTrigger{ci, hook}}, "on 2 triggers", ""},
		{&pb.Schedule{Weekdays: []int32{1, 2, 3, 4, 5}, MinuteOfDay: 8*60 + 30, Events: []*pb.EventTrigger{hook}}, "weekdays at 08:30, +1 trigger", ""},
		{&pb.Schedule{Weekdays: []int32{2, 4}, MinuteOfDay: 12 * 60, Events: []*pb.EventTrigger{ci, hook}}, "Tue, Thu at 12:00, +2 triggers", "Tue,Thu at 12:00, +2 triggers"},
	} {
		if got := ScheduleWhen(c.s, ", "); got != c.hmk {
			t.Errorf("%v: %q, want %q", c.s, got, c.hmk)
		}
		tui := cmp.Or(c.tui, c.hmk)
		if got := ScheduleWhen(c.s, ","); got != tui {
			t.Errorf("%v with \",\": %q, want %q", c.s, got, tui)
		}
	}
}
