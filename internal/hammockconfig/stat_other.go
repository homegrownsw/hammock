//go:build !darwin && !linux

package hammockconfig

import (
	"os"
	"time"
)

// changed is when st's file last changed, where that's known: its
// modification time.
func changed(st os.FileInfo) time.Time { return st.ModTime() }

// inode is st's file's inode number, where there's one.
func inode(os.FileInfo) uint64 { return 0 }
