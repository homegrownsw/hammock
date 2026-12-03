package daemon

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"slices"
	"strings"
	"time"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// profileKinds are the Go profiles hmk debug writes.
var profileKinds = []string{"heap", "allocs", "goroutine"}

// profilesKept: how many of each kind stay in the logs folder.
const profilesKept = 5

// writeProfile writes a Go profile of the daemon to logs/hmkd-<kind>-<time>.pb.gz,
// for go tool pprof, and replies with it and how much memory the Go
// runtime holds.
func (d *Daemon) writeProfile(m *pb.WriteProfile) (*pb.ServerMessage, error) {
	kind := cmp.Or(m.GetKind(), "heap")
	if !slices.Contains(profileKinds, kind) {
		return nil, fmt.Errorf("no %q profile: %s", kind, strings.Join(profileKinds, ", "))
	}
	if kind == "heap" {
		runtime.GC() // what's in use now, not as of the last collection
	}
	dir := filepath.Join(d.cfg.Dir, "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	prefix := "hmkd-" + kind + "-"
	path := filepath.Join(dir, prefix+time.Now().Format("20060102-150405.000000000")+".pb.gz")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	err = pprof.Lookup(kind).WriteTo(f, 0)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	pruneProfiles(dir, prefix)

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return &pb.ServerMessage{Msg: &pb.ServerMessage_ProfileWritten{ProfileWritten: &pb.ProfileWritten{
		Path: path, HeapInUse: ms.HeapAlloc, HeapHeld: ms.HeapInuse, HeapReleased: ms.HeapReleased, RuntimeSys: ms.Sys,
	}}}, nil
}

// pruneProfiles keeps the newest profilesKept profiles named prefix… in dir
// (their names sort by time).
func pruneProfiles(dir, prefix string) {
	ents, _ := os.ReadDir(dir)
	var names []string
	for _, e := range ents {
		if e.Type().IsRegular() && strings.HasPrefix(e.Name(), prefix) && strings.HasSuffix(e.Name(), ".pb.gz") {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	for _, n := range names[:max(0, len(names)-profilesKept)] {
		_ = os.Remove(filepath.Join(dir, n))
	}
}
