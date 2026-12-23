package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/homegrownsw/hammock/internal/agents"
	"github.com/homegrownsw/hammock/internal/gitdiff"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// jjRepo makes a jj repository with one commit under its working copy, and
// a .git beside its .jj when colocated.
func jjRepo(t *testing.T, colocated bool) string {
	t.Helper()
	if gitdiff.FindJJ() == "" {
		t.Skip("jj isn't installed")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	conf := filepath.Join(dir, "jj.toml")
	writeFile(t, conf, "user.name = \"Sam\"\nuser.email = \"you@example.com\"\n")
	t.Setenv("JJ_CONFIG", conf)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	repo := filepath.Join(dir, "app")
	how := "--no-colocate"
	if colocated {
		how = "--colocate"
	}
	jj(t, dir, "git", "init", how, repo)
	writeFile(t, filepath.Join(repo, "README"), "hi\n")
	writeFile(t, filepath.Join(repo, ".gitignore"), ".env\n")
	writeFile(t, filepath.Join(repo, ".worktreeinclude"), ".env\n")
	jj(t, repo, "commit", "-m", "first")
	writeFile(t, filepath.Join(repo, ".env"), "TOKEN=x\n")
	return repo
}

func jj(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(gitdiff.FindJJ(), args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("jj %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func eachJJRepo(t *testing.T, f func(t *testing.T, repo string)) {
	for name, colocated := range map[string]bool{"colocated": true, "jj only": false} {
		t.Run(name, func(t *testing.T) { f(t, jjRepo(t, colocated)) })
	}
}

func TestJJWorkspaceCommand(t *testing.T) {
	eachJJRepo(t, func(t *testing.T, repo string) {
		check := func(want string) {
			t.Helper()
			if got, isJJ := worktreeCommand(repo, "claude"); got != want || !isJJ {
				t.Fatalf("%q (jj %v), want %q", got, isJJ, want)
			}
		}
		// Recipes and Claude Code's --worktree make git worktrees: not here.
		writeFile(t, filepath.Join(repo, "Makefile"), "worktree:\n\tgit worktree add $(NAME)\n")
		check("jj workspace add --name {name} -r @- .claude/worktrees/{name}")
		// With an immutable commit to start from, jj's own choice.
		jj(t, repo, "config", "set", "--repo", `revset-aliases."immutable_heads()"`, "@-")
		check("jj workspace add --name {name} .claude/worktrees/{name}")
		writeFile(t, filepath.Join(repo, ".hammock", "config"), "worktree-create = scripts/ws {name}\n")
		check("scripts/ws {name}")
	})
}

func TestJJNotInstalled(t *testing.T) {
	colocated, only := jjRepo(t, true), jjRepo(t, false)
	old := gitdiff.FindJJ
	t.Cleanup(func() { gitdiff.FindJJ = old })
	gitdiff.FindJJ = func() string { return "" }
	if got, isJJ := worktreeCommand(colocated, "codex"); isJJ || got != "git worktree add -b {name} .claude/worktrees/{name}" {
		t.Fatalf("colocated: %q (jj %v)", got, isJJ)
	}
	if got, _ := worktreeCommand(only, "codex"); got != "" {
		t.Fatalf("no .git: %q", got)
	}
}

func TestJJWorkspaceLifecycle(t *testing.T) {
	eachJJRepo(t, func(t *testing.T, repo string) {
		sub := filepath.Join(repo, "src")
		os.Mkdir(sub, 0o755)
		w, err := makeWorktree(sub, "fix/login", agents.Get("claude"))
		want := filepath.Join(repo, ".claude", "worktrees", "fix-login")
		if err != nil || w.path != want || w.agentFlag != "" || w.reused {
			t.Fatalf("made %+v %v, want %s", w, err, want)
		}
		for _, f := range []string{"README", ".env"} {
			if _, err := os.Stat(filepath.Join(want, f)); err != nil {
				t.Fatalf("the workspace lacks %s", f)
			}
		}
		if co, ok := gitCheckoutOf(want); !ok || !co.jj || !co.linked || co.repo != repo || co.top != want {
			t.Fatalf("its checkout: %+v %v", co, ok)
		}
		if out := jj(t, repo, "diff", "--name-only"); out != "" {
			t.Fatalf("it shows as a change in the main workspace: %s", out)
		}
		if w, err := makeWorktree(repo, "fix/login", agents.Get("claude")); err != nil || !w.reused || w.path != want {
			t.Fatalf("again: %+v %v", w, err)
		}

		writeFile(t, filepath.Join(want, "new.txt"), "x")
		d := &Daemon{tabs: map[string]*pb.Tab{}, panes: map[string]*pane{}}
		if err := d.removeWorktree(&pb.RemoveWorktree{Path: repo}, false); err == nil {
			t.Fatal("removed the main workspace")
		}
		if err := d.removeWorktree(&pb.RemoveWorktree{Path: want}, false); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(want); err == nil {
			t.Fatal("its folder is still there")
		}
		if out := jj(t, repo, "workspace", "list"); strings.Contains(out, "fix/login") {
			t.Fatalf("jj still has it: %s", out)
		}
		if out := jj(t, repo, "log", "--no-graph", "-r", `files("new.txt")`, "-T", `"kept"`); out != "kept" {
			t.Fatalf("its uncommitted change is lost: %q", out)
		}
	})
}

// .hammock/config's commands, making and removing a jj workspace.
func TestJJWorkspaceRepoCommand(t *testing.T) {
	eachJJRepo(t, func(t *testing.T, repo string) {
		bin := shellQuote(gitdiff.FindJJ())
		writeFile(t, filepath.Join(repo, ".hammock", "config"),
			"worktree-create = "+bin+" workspace add -r @- --name {name} ../{name}\n"+
				"worktree-remove = "+bin+" workspace forget {name} && rm -r {path}\n")
		w, err := makeWorktree(repo, "pricing", agents.Get("claude"))
		want := filepath.Join(filepath.Dir(repo), "pricing")
		if err != nil || w.path != want {
			t.Fatalf("made %+v %v, want %s", w, err, want)
		}
		d := &Daemon{tabs: map[string]*pb.Tab{}, panes: map[string]*pane{}}
		if err := d.removeWorktree(&pb.RemoveWorktree{Path: want}, false); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(want); err == nil {
			t.Fatal("its folder is still there")
		}
	})
}

// A workspace whose folder was deleted isn't one to start an agent in: jj
// says its name is taken.
func TestJJWorkspaceFolderDeleted(t *testing.T) {
	repo := jjRepo(t, true)
	w, err := makeWorktree(repo, "pricing", agents.Get("codex"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(w.path); err != nil {
		t.Fatal(err)
	}
	if w, err := makeWorktree(repo, "pricing", agents.Get("codex")); err == nil {
		t.Fatalf("started in a deleted folder: %+v", w)
	} else if !strings.Contains(err.Error(), "already exists") {
		t.Fatal(err)
	}
}
