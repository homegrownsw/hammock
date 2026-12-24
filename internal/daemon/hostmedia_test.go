package daemon

import (
	"bufio"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// A helper that goes is started again for whoever's watching, and left be
// when nobody is, until someone does.
func TestHostMediaConnectsForSessions(t *testing.T) {
	sock := filepath.Join(shortDir(t), "host.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conns := make(chan net.Conn, 16)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				if _, err := bufio.NewReader(c).ReadString('\n'); err == nil {
					_, _ = c.Write([]byte(`{"t":"mediaReady"}` + "\n"))
				}
			}()
			conns <- c
		}
	}()
	d := &Daemon{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	d.media = &mediaHub{d: d, byID: map[string]*mediaSession{}}
	var started atomic.Int32
	h := &hostMedia{d: d, name: "test", socket: func() string { return sock }, ensure: func() { started.Add(1) }}
	watch := func(id string) {
		d.media.mu.Lock()
		d.media.byID[id] = &mediaSession{id: id, src: h}
		d.media.mu.Unlock()
		h.startEncode("pane", id, 1, 1, 1)
	}
	next := func(what string) net.Conn {
		t.Helper()
		select {
		case c := <-conns:
			return c
		case <-time.After(slow(10 * time.Second)):
			t.Fatal("the helper wasn't connected to " + what)
		}
		return nil
	}

	watch("a")
	c := next("for a session")
	c.Close()
	c = next("again while it's watched")

	d.media.mu.Lock()
	delete(d.media.byID, "a")
	d.media.mu.Unlock()
	n := started.Load()
	c.Close()
	select {
	case <-conns:
		t.Fatal("connected with nobody watching")
	case <-time.After(1500 * time.Millisecond):
	}
	if started.Load() != n {
		t.Fatal("started the helper with nobody watching")
	}

	watch("b")
	next("for the next session").Close()
	d.media.mu.Lock()
	clear(d.media.byID)
	d.media.mu.Unlock()
}
