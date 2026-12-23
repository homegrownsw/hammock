package daemon

// Jujutsu (jj) workspaces: jj's own worktrees. Where a repository is jj's
// (a .jj in its folder, with or without git's .git beside it) and jj is
// installed, an agent in a new worktree gets a jj workspace instead: a git
// worktree has no .jj, so jj doesn't work in one. The rest of worktrees.go
// treats it as a worktree, its name standing for the branch.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/homegrownsw/hammock/internal/gitdiff"
	"github.com/homegrownsw/hammock/internal/regfile"
)

// jjCheckoutAt is the jj workspace whose folder is d: false when it isn't
// one. Its .jj/repo is the repository itself in the main one, and a file
// naming it (relative to .jj) in the others.
func jjCheckoutAt(d string) (checkout, bool) {
	dot := filepath.Join(d, ".jj")
	st, err := os.Stat(filepath.Join(dot, "repo"))
	if err != nil {
		return checkout{}, false
	}
	co := checkout{top: d, repo: d, jj: true}
	if st.IsDir() {
		return co, true
	}
	b, err := regfile.ReadFile(filepath.Join(dot, "repo"), 4096)
	if err != nil {
		return checkout{}, false
	}
	repo := strings.TrimSpace(string(b))
	if repo == "" {
		return checkout{}, false
	}
	if !filepath.IsAbs(repo) {
		repo = filepath.Join(dot, repo)
	}
	co.repo, co.linked = filepath.Dir(filepath.Dir(filepath.Clean(repo))), true
	return co, true
}

// usesJJ: the repository is jj's, and jj is here to work with it.
func (co checkout) usesJJ() bool { return co.jj && gitdiff.FindJJ() != "" }

// jjGitArgs are the options that point git at a jj repository with no .git
// of its own (its git store is inside .jj); none when it has one.
func (co checkout) jjGitArgs() []string {
	if !co.jj || co.gitDir != "" {
		return nil
	}
	store := filepath.Join(co.repo, ".jj", "repo", "store")
	b, err := regfile.ReadFile(filepath.Join(store, "git_target"), 4096)
	if err != nil {
		return nil
	}
	target := strings.TrimSpace(string(b))
	if !filepath.IsAbs(target) {
		target = filepath.Join(store, target)
	}
	return []string{"--git-dir=" + target, "--work-tree=" + co.repo}
}

// jjCommand is jj in dir, for its output.
func jjCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, gitdiff.FindJJ(), append([]string{"--no-pager", "--color=never"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	cmd.WaitDelay = time.Second
	return cmd
}

// jjAsk asks jj something, quickly, without it saving the working copy first.
func jjAsk(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := jjCommand(ctx, dir, append([]string{"--ignore-working-copy"}, args...)...).Output()
	return strings.TrimSpace(string(out)), err
}

// jjRun runs a jj command that changes something, for as long as a
// worktree's may take.
func jjRun(dir string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), worktreeTimeout)
	defer cancel()
	if out, err := jjCommand(ctx, dir, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("jj %s failed (%v): %s", strings.Join(args, " "), err, tailLines(out, 8))
	}
	return nil
}

// jjBase is the revision to start a workspace from, "" for jj's own choice
// (revsets.workspace-add: by default the nearest immutable commit, so two
// workspaces don't rewrite the same ones). That's jj's empty root commit in
// a repository never pushed anywhere, and the workspace would have no files:
// there, it's what this one's working copy is on.
func jjBase(dir string) string {
	revset, err := jjAsk(dir, "config", "get", "revsets.workspace-add")
	if err != nil || revset == "" {
		return "" // an older jj: what the working copy is on already
	}
	out, err := jjAsk(dir, "log", "--no-graph", "-r", "("+revset+") ~ root()", "-T", `commit_id ++ "\n"`)
	if err != nil || out != "" {
		return ""
	}
	return "@-"
}

// jjAddArgs are jj's arguments to make a workspace called name at path.
func jjAddArgs(base, name, path string) []string {
	args := []string{"workspace", "add", "--name", name}
	if base != "" {
		args = append(args, "-r", base)
	}
	return append(args, path)
}

// jjWorkspaces are the repository's workspaces, by name (as their branch).
func jjWorkspaces(dir string) ([]worktreeEntry, error) {
	out, err := jjAsk(dir, "workspace", "list", "-T", `name ++ "\t" ++ root ++ "\n"`)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil, fmt.Errorf("jj workspace list: %s", tailLines(exit.Stderr, 4))
		}
		return nil, fmt.Errorf("jj workspace list: %w", err)
	}
	var list []worktreeEntry
	for _, line := range strings.Split(out, "\n") {
		if name, root, ok := strings.Cut(line, "\t"); ok && filepath.IsAbs(root) {
			list = append(list, worktreeEntry{path: filepath.Clean(root), branch: name})
		}
	}
	return list, nil
}

// jjAddWorkspace makes a workspace called name at path, on what jjBase says.
func jjAddWorkspace(co checkout, path, name string) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s is there already", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := jjRun(co.top, jjAddArgs(jjBase(co.top), name, path)...); err != nil {
		return err
	}
	if co.gitDir != "" {
		excludeWorktrees(co.repo, path)
	}
	return nil
}

// jjWorkspaceName is the name of the workspace at path.
func jjWorkspaceName(path string) (string, error) {
	list, err := jjWorkspaces(path)
	if err != nil {
		return "", err
	}
	for _, w := range list {
		if evalPath(w.path) == evalPath(path) {
			return w.branch, nil
		}
	}
	return "", fmt.Errorf("jj has no workspace at %s", path)
}

// removeJJWorkspace removes the workspace co: .hammock/config's
// worktree-remove, else jj workspace remove. Uncommitted changes don't stop
// it, as they do a git worktree: jj keeps them in a commit.
func removeJJWorkspace(co checkout) error {
	name, err := jjWorkspaceName(co.top)
	if err != nil {
		return err
	}
	if cfg := readRepoConfig(co.repo); cfg.remove != "" {
		if err := jjRun(co.top, "status"); err != nil { // saves its changes
			return err
		}
		run := cfg.removeCommand(name, co.top, name)
		if _, err := runInRepo(co.repo, run); err != nil {
			return err
		}
		if _, err := os.Stat(co.top); err == nil {
			return fmt.Errorf("ran %s, but the workspace is still there", run)
		}
		return nil
	}
	return jjRun(co.repo, "workspace", "remove", name)
}
