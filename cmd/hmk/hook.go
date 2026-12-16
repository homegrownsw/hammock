package main

import (
	"fmt"
	"os"

	"github.com/homegrownsw/hammock/internal/hookfwd"
)

// runHook forwards an agent hook event to the daemon (hookfwd.Forward), as
// hmk-hook does: hooks installed before hmk-hook run this. It never fails.
func runHook(args []string) error {
	hookfwd.Forward(args, os.Stdin, os.Stdout)
	return nil
}

// runHooks prints the configuration snippets that route agent hooks to hammock.
func runHooks(args []string) error {
	if len(args) > 0 && args[0] == "install" {
		return runHooksInstall(args[1:])
	}
	if len(args) == 0 || args[0] != "print" {
		return fmt.Errorf("usage: hmk hooks print | install [--dry-run [--json]] [--uninstall] [--harness claude,codex]")
	}
	exe, err := os.Executable()
	if err != nil {
		exe = "hmk"
	}
	claude, _, _ := installClaudeHooks(nil, exe)
	codex, _, _ := installCodexHooks(nil, exe)
	fmt.Printf("# Claude Code — merge into ~/.claude/settings.json\n%s\n", claude)
	fmt.Printf("# Codex — merge into ~/.codex/hooks.json, with [features] hooks = true in ~/.codex/config.toml\n%s", codex)
	return nil
}

// paneEnv reads a variable Hammock sets in panes (HMK_<name>).
func paneEnv(name string) string {
	return os.Getenv("HMK_" + name)
}
