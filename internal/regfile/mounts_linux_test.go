package regfile

import "testing"

func TestParseMountinfo(t *testing.T) {
	ms := parseMountinfo(`22 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw
31 22 0:30 / /net rw,relatime shared:9 - autofs systemd-1 rw,fd=30
40 22 0:44 / /mnt/user rw,nosuid - fuse.shfs shfs rw
41 22 0:45 / /mnt/My\040NAS rw - cifs //nas/share rw
`)
	for path, local := range map[string]bool{"/home/me/a.png": true, "/net/host/a.png": false, "/network/a.png": true, "/mnt/user/a.png": true, "/mnt/My NAS/a.png": false} {
		if got := mountOf(ms, path).local; got != local {
			t.Errorf("%s: local %v, want %v", path, got, local)
		}
	}
}
