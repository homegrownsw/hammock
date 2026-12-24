package daemon

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// The state dir's logs are appended to by the daemon, and by helpers and
// holders that outlive it: one past logMax bytes keeps its last
// logKeep.
const (
	logMax  = 8 << 20
	logKeep = 2 << 20
)

// capLogs trims the logs in dir that have grown past max to their last keep
// bytes, from a line's start. In place, as whoever writes one has it open
// (O_APPEND, so what they write next follows on); a line written while it's
// trimmed can be lost.
func capLogs(dir string, max, keep int64) {
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		if fi, err := e.Info(); err == nil && fi.Size() > max {
			_ = capLog(filepath.Join(dir, e.Name()), keep)
		}
	}
}

func capLog(path string, keep int64) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	tail, err := io.ReadAll(io.NewSectionReader(f, max(0, fi.Size()-keep), keep))
	if err != nil {
		return err
	}
	if _, rest, ok := bytes.Cut(tail, []byte("\n")); ok {
		tail = rest
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	_, err = f.Write(tail)
	return err
}
