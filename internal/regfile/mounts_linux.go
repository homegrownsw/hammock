package regfile

import (
	"os"
	"strconv"
	"strings"
)

// remoteTypes are the filesystems whose files are on a server, and the
// automounter's folders. The rest are local, FUSE ones included (Unraid's
// shares are fuse.shfs).
var remoteTypes = map[string]bool{
	"autofs": true, "nfs": true, "nfs4": true, "cifs": true, "smb3": true, "smbfs": true, "ncpfs": true, "afs": true, "ceph": true,
	"davfs": true, "fuse.sshfs": true, "fuse.rclone": true, "fuse.s3fs": true, "fuse.davfs2": true, "fuse.glusterfs": true,
	"fuse.ceph-fuse": true, "fuse.curlftpfs": true, "fuse.gvfsd-fuse": true,
}

// mounts lists the mounted volumes, without asking any of them.
func mounts() ([]mount, error) {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	return parseMountinfo(string(data)), nil
}

// parseMountinfo reads proc(5)'s mountinfo: "36 35 98:0 /root /point opts
// [optional…] - type source opts", with spaces in names as \040.
func parseMountinfo(s string) []mount {
	var out []mount
	for line := range strings.Lines(s) {
		before, after, ok := strings.Cut(line, " - ")
		f, t := strings.Fields(before), strings.Fields(after)
		if !ok || len(f) < 5 || len(t) < 1 {
			continue
		}
		out = append(out, mount{point: unescapeMount(f[4]), local: !remoteTypes[t[0]]})
	}
	return out
}

func unescapeMount(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
