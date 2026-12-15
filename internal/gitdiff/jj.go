package gitdiff

// Jujutsu (jj): in a repository jj shares with git (colocated, a .jj beside
// the .git), the commits are git's, so diffs are worked out with git as
// anywhere else. Two things differ. jj rewrites a commit every time it
// changes (an amend, a squash, an edit to the working copy), giving it a new
// id while its change id stays the same, so a diff of a commit follows its
// change rather than the id it had when it opened. And revisions can be
// given as jj writes them ('@-', a change id), which git can't read.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// jjInstallDirs are where jj is installed when it isn't on the daemon's
// PATH (launched by launchd, the daemon gets a short one).
var jjInstallDirs = []string{
	"/opt/homebrew/bin", "/usr/local/bin", "~/.cargo/bin", "~/.local/bin",
	"~/.nix-profile/bin", "/run/current-system/sw/bin", "/nix/var/nix/profiles/default/bin",
	"~/.local/share/mise/shims", "~/.asdf/shims",
}

// FindJJ is jj's path, "" if it isn't installed (replaceable in tests).
var FindJJ = func() string {
	if p, err := exec.LookPath("jj"); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	for _, d := range jjInstallDirs {
		if rest, ok := strings.CutPrefix(d, "~/"); ok {
			if home == "" {
				continue
			}
			d = filepath.Join(home, rest)
		}
		p := filepath.Join(d, "jj")
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// isJJ reports whether repo is also a jj repository.
func isJJ(repo string) bool {
	st, err := os.Stat(filepath.Join(repo, ".jj"))
	return err == nil && st.IsDir()
}

// jjLog prints template for the one commit rev names, in repo. It never
// snapshots the working copy (that would write to the repository, and race
// with the jj the person is running): the working-copy commit is as jj last
// saw it, which is whenever jj last ran there.
func jjLog(ctx context.Context, repo, rev, template string) (string, error) {
	jj := FindJJ()
	if jj == "" {
		return "", os.ErrNotExist
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, jj, "--ignore-working-copy", "--no-pager", "--color=never", "-R", repo,
		"log", "--no-graph", "-r", "exactly("+rev+", 1)", "-T", template+` ++ "\n"`)
	c.Dir = repo
	out, err := c.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// jjRoot is the commit id jj gives its root commit (root()), the empty
// parent of every first commit. It's jj's alone: git has no such object.
const jjRoot = "0000000000000000000000000000000000000000"

// commit is the commit rev names: git's name for it, else (in a jj
// repository) jj's. jj's root commit is EmptyTree, as nothing is.
func commit(ctx context.Context, repo, rev string) (string, error) {
	c, err := line(ctx, repo, "rev-parse", "--verify", "-q", rev+"^{commit}")
	if err == nil && c != "" {
		return c, nil
	}
	if isJJ(repo) {
		if c, jerr := jjLog(ctx, repo, rev, "commit_id"); jerr == nil && isSHA(c) {
			if c == jjRoot {
				return EmptyTree, nil
			}
			return c, nil
		}
	}
	if err == nil {
		err = os.ErrNotExist
	}
	return "", err
}

// follow is what a diff keeps to find rev again: in a jj repository, a
// commit's id becomes its change's (which outlives jj rewriting it); any
// other name stays as it was given.
func follow(ctx context.Context, repo, rev, c string) string {
	if !isJJ(repo) || !isHex(rev) {
		return rev
	}
	if ch, err := jjLog(ctx, repo, c, "change_id"); err == nil && ch != "" && !isHex(ch) {
		return ch
	}
	return rev
}

// isHex reports whether s could be a commit's id (or the start of one).
func isHex(s string) bool {
	return len(s) >= 4 && strings.Trim(s, "0123456789abcdef") == ""
}

func isSHA(s string) bool { return len(s) == 40 && isHex(s) }

// fixed reports whether rev always names the same commit: its id. A name
// (HEAD, main, a jj change) can move on.
func fixed(rev string) bool { return isHex(rev) }
