package daemon

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"
)

// unixPair is two connected Unix sockets, so each end's peer pid is ours.
func unixPair(t testing.TB) (net.Conn, net.Conn) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	conn := func(fd int) net.Conn {
		f := os.NewFile(uintptr(fd), "pair")
		defer f.Close()
		c, err := net.FileConn(f)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	a, b := conn(fds[0]), conn(fds[1])
	t.Cleanup(func() { a.Close(); b.Close() })
	return a, b
}

// Frames written at once from many goroutines each arrive whole.
func TestFrameTransportConcurrentWrites(t *testing.T) {
	s, c := unixPair(t)
	w, r := &frameTransport{c: s}, &frameTransport{c: c, r: bufio.NewReader(c)}
	const writers, each = 8, 50
	var wg sync.WaitGroup
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			msg := bytes.Repeat([]byte{byte('a' + i)}, 1000+i*20000)
			for range each {
				if err := w.Write(context.Background(), msg); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	for range writers * each {
		b, err := r.Read(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(b) != 1000+int(b[0]-'a')*20000 || bytes.Count(b, b[:1]) != len(b) {
			t.Fatalf("a %d-byte frame of %q came mixed or cut", len(b), b[:1])
		}
	}
	wg.Wait()
}

// BenchmarkFrameWrite measures sending one message to a local client.
func BenchmarkFrameWrite(b *testing.B) {
	s, c := unixPair(b)
	go io.Copy(io.Discard, c)
	t := &frameTransport{c: s}
	msg := bytes.Repeat([]byte("x"), 4096)
	b.ReportAllocs()
	b.SetBytes(int64(len(msg)))
	for b.Loop() {
		if err := t.Write(context.Background(), msg); err != nil {
			b.Fatal(err)
		}
	}
}

// A connection that gets in just as the daemon shuts down is dropped too: a stopped daemon answering a linked
// computer would keep it from dialling the one started after it.
func TestConnAsDaemonStops(t *testing.T) {
	d := startDaemon(t, shortDir(t))
	d.Shutdown()
	ours, theirs := net.Pipe()
	defer theirs.Close()
	go d.serveConnWith(&frameTransport{c: ours, r: bufio.NewReader(ours)}, nil)
	_ = theirs.SetReadDeadline(time.Now().Add(slow(5 * time.Second)))
	if _, err := theirs.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("still connected to a stopped daemon: %v", err)
	}
}
