package tui

import (
	"testing"
	"time"
)

// Once the loop has ended, work from other goroutines is dropped rather
// than waiting for it for good.
func TestDoAfterQuit(t *testing.T) {
	a := &App{actions: make(chan func()), ended: make(chan struct{})}
	done := make(chan bool)
	go func() { done <- a.do(func() {}) }()
	close(a.ended)
	select {
	case ok := <-done:
		if ok {
			t.Fatal("taken with no loop")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("do waited for a loop that had ended")
	}
	if found, on := a.hasGroup("g"); found || on {
		t.Fatalf("hasGroup after quitting: %v, %v", found, on)
	}
}
