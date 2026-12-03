package daemon

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// hmk debug: a profile in the logs folder, the newest few of each kind kept.
func TestWriteProfile(t *testing.T) {
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	var paths []string
	for range profilesKept + 2 {
		p := call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_WriteProfile{WriteProfile: &pb.WriteProfile{}}}).GetProfileWritten()
		if p == nil || p.HeapInUse == 0 || p.RuntimeSys < p.HeapInUse || filepath.Dir(p.Path) != filepath.Join(dir, "logs") {
			t.Fatalf("reply %v", p)
		}
		data, err := os.ReadFile(p.Path)
		if err != nil || !bytes.HasPrefix(data, []byte{0x1f, 0x8b}) { // gzipped, as pprof writes them
			t.Fatalf("profile: %v", err)
		}
		paths = append(paths, p.Path)
	}
	for i, p := range paths {
		_, err := os.Stat(p)
		if kept := i >= len(paths)-profilesKept; kept != (err == nil) {
			t.Errorf("%s: kept %v, want %v", filepath.Base(p), err == nil, kept)
		}
	}
	if p := call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_WriteProfile{WriteProfile: &pb.WriteProfile{Kind: "goroutine"}}}).GetProfileWritten(); p == nil || !strings.Contains(filepath.Base(p.Path), "goroutine") {
		t.Fatalf("goroutine profile: %v", p)
	}
	r, err := c.Call(t.Context(), &pb.ClientMessage{Msg: &pb.ClientMessage_WriteProfile{WriteProfile: &pb.WriteProfile{Kind: "../x"}}})
	if err == nil && r.GetError() == nil {
		t.Fatal("wrote a profile of an unknown kind")
	}
}
