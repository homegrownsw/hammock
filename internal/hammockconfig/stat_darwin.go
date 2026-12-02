package hammockconfig

import (
	"os"
	"syscall"
	"time"
)

// changed is when st's file last changed in any way (its ctime): a write
// with its modification time put back still moves it.
func changed(st os.FileInfo) time.Time {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return time.Unix(s.Ctimespec.Sec, s.Ctimespec.Nsec)
	}
	return time.Time{}
}

// inode is st's file's inode number: a file renamed over the config (as
// Settings and SetAll write it) is a new one.
func inode(st os.FileInfo) uint64 {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return uint64(s.Ino)
	}
	return 0
}
