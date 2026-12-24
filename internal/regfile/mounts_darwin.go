package regfile

import "golang.org/x/sys/unix"

// mounts lists the mounted volumes, without asking any of them (one whose
// server has gone would never answer).
func mounts() ([]mount, error) {
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return nil, err
	}
	st := make([]unix.Statfs_t, n+8) // some more, in case one's mounted meanwhile
	if n, err = unix.Getfsstat(st, unix.MNT_NOWAIT); err != nil {
		return nil, err
	}
	var out []mount
	for _, s := range st[:n] {
		out = append(out, mount{point: unix.ByteSliceToString(s.Mntonname[:]), local: s.Flags&unix.MNT_LOCAL != 0})
	}
	return out, nil
}
