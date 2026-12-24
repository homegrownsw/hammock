package linkalive

import (
	"testing"
	"testing/synctest"
	"time"
)

// Silence is pings unanswered, not time gone by: this end held up for a
// while (a stopped or starved process) sent none, so the other end had
// nothing to answer.
func TestPingDue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := New()
		ping := func(want bool, what string) {
			t.Helper()
			if w.pingDue(time.Now()) != want {
				t.Fatalf("%s: pinging again %v", what, !want)
			}
			time.Sleep(time.Second)
		}
		answer := func() {
			w.Heard()
			time.Sleep(time.Millisecond)
		}
		ping(true, "the first")
		answer()
		ping(true, "answered")
		answer()
		time.Sleep(time.Minute)
		ping(true, "answered, then held up")
		ping(true, "one unanswered")
		answer()
		ping(true, "answered late")
		ping(true, "one unanswered again")
		ping(false, "two unanswered")
	})
}
