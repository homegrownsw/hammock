#!/usr/bin/env bash
# This checkout's Hammock β (scripts/beta-identity.sh says which): the shared
# one in the main checkout, a worktree's own elsewhere.
#   scripts/beta.sh info     its name, app, state dir, socket and whether it runs
#   scripts/beta.sh restart  quit this β (only this copy, by path) and open it
#   scripts/beta.sh env      exports for the CLI to talk to its daemon
#   scripts/beta.sh clean    a worktree's β: quit it, its daemon, panes and
#                            helpers, and delete its state dir, caches and app
#   scripts/beta.sh prune    the same for state dirs and caches ("Hammock Beta <name>")
#                            that no worktree of this repo builds any more
#   scripts/beta.sh sharers  the other worktrees whose β has this one's name (it's cut to 20
#                            characters), and so its state dir: clean leaves that to them
# BETA_ROOT=dir answers for another checkout (just worktree-remove).
set -euo pipefail
scripts="$(cd "$(dirname "$0")" && pwd)"
eval "$("$scripts/beta-identity.sh")"
app="$beta_app"
state="$HOME/Library/Application Support/$beta_dir"
sock="$state/run/hmkd.sock"
caches="$HOME/Library/Caches" # Chromium keeps browser panes' caches in $caches/<state dir's name>

# PIDs of processes running from this app bundle: $1 is a path inside it
# ("" for all of them: the app, hmkd, pane holders and helper hosts).
pids() {
  local prefix="$app/${1:-}"
  ps -axww -o pid=,command= | while read -r pid cmd; do
    case "${cmd:-}" in "$prefix"*) echo "$pid" ;; esac
  done
}

# The daemon holding this state dir's lock (it writes its pid there), or "".
daemon_pid() {
  local pid
  pid="$(cat "$state/run/daemon.lock" 2>/dev/null || true)"
  [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null && echo "$pid" || true
}

# Processes using a state dir: its daemon (it writes its pid in the lock),
# and pane holders and helper hosts (given sockets in it), from any build.
state_pids() {
  local dir="$1" pid
  pid="$(cat "$dir/run/daemon.lock" 2>/dev/null || true)"
  [ -z "$pid" ] || ! kill -0 "$pid" 2>/dev/null || echo "$pid"
  ps -axww -o pid=,command= | while read -r pid cmd; do
    case "${cmd:-}" in *"$dir/run/"*) echo "$pid" ;; esac
  done
}

# Each worktree of this repo and its β's state dir: "<state dir's name><tab><path>".
worktree_betas() {
  git -C "$scripts/.." worktree list --porcelain | sed -n 's/^worktree //p' | while IFS= read -r wt; do
    ids="$(env -u BETA_NAME -u BETA_SHARED BETA_ROOT="$wt" "$scripts/beta-identity.sh" 2>/dev/null)" || continue
    (eval "$ids" && printf '%s\t%s\n' "$beta_dir" "$wt")
  done
}

# The other worktrees whose β has this one's state dir.
sharers() {
  local own
  own="$(git -C "${BETA_ROOT:-$scripts/..}" rev-parse --show-toplevel)"
  worktree_betas | while IFS=$'\t' read -r dir wt; do
    if [ "$dir" = "$beta_dir" ] && [ "$wt" != "$own" ]; then echo "$wt"; fi
  done
}

# SIGTERM the given PIDs and wait (up to 5 s) for them to go.
stop() {
  [ $# -gt 0 ] || return 0
  kill -TERM "$@" 2>/dev/null || true
  for _ in $(seq 50); do
    kill -0 "$@" 2>/dev/null || return 0
    sleep 0.1
  done
  echo "still running after 5 s: $*" >&2
  return 1
}

case "${1:-info}" in
  info)
    echo "name:   $beta_name${beta_slug:+ (this worktree only)}"
    echo "app:    $app$([ -d "$app" ] || echo ' (not built: just mac-dev)')"
    echo "state:  $state"
    echo "socket: $sock"
    echo "label:  $beta_label"
    echo "port:   $beta_port"
    app_pid="$(pids Contents/MacOS/Hammock | head -1)"
    if [ -n "$app_pid" ]; then echo "app:    running, pid $app_pid"; else echo "app:    not running"; fi
    # Whichever app started it (the shared β's may be another checkout's).
    daemon_pid="$(daemon_pid)"
    # Its executable (launchd starts it as plain "hmkd").
    daemon_exe="$([ -z "$daemon_pid" ] || lsof -a -p "$daemon_pid" -d txt -Fn 2>/dev/null | sed -n 's/^n//p' | head -1)"
    case "$daemon_exe" in
      "") if [ -n "$daemon_pid" ]; then echo "daemon: running, pid $daemon_pid"; else echo "daemon: not running"; fi ;;
      "$app/"*) echo "daemon: running, pid $daemon_pid" ;;
      *) echo "daemon: running, pid $daemon_pid, from another build: $daemon_exe" ;;
    esac
    ;;
  restart)
    [ -d "$app" ] || { echo "error: $app isn't built (just mac-dev)" >&2; exit 1; }
    # Only the app; it replaces a daemon of another version itself.
    # shellcheck disable=SC2046
    stop $(pids Contents/MacOS/Hammock)
    # -n: another worktree's β has the same bundle id, and open would
    # bring that one forward instead.
    open -n "$app"
    echo "opened $app"
    ;;
  env)
    # The pane you run in sets HMK_SOCKET (its own daemon, often prod),
    # which beats HMK_DIR: eval "$(just beta-env)" points hmk at this β.
    # β's config is in its state dir too (hammockconfig.Dir).
    # β's hmk first on PATH, not an alias: an alias doesn't take in the same command line, or in an
    # agent's non-interactive shell, so `hmk` there would still be the installed one.
    # shellcheck disable=SC2016 # $PATH is for the eval, not here
    printf 'unset HMK_SOCKET HMK_HOOK_SOCKET HMK_PANE_ID HMK_PERSON_KEY\nexport HMK_DIR=%q HMK_CONFIG_DIR=%q\nexport PATH=%q:"$PATH"\n' "$state" "$state" "$app/Contents/Helpers"
    ;;
  clean)
    if [ -z "$beta_slug" ]; then
      echo "error: this is the shared β ($beta_name); clean only removes a worktree's own" >&2
      exit 1
    fi
    # The app first, so it doesn't start the daemon again.
    # shellcheck disable=SC2046
    stop $(pids Contents/MacOS/Hammock)
    others="$(sharers)"
    if [ -n "$others" ]; then
      # shellcheck disable=SC2046
      stop $(pids)
      rm -rf "$app"
      printf 'removed %s; kept its state, which these worktrees share:\n%s\n' "$app" "$others"
      exit 0
    fi
    # Its daemon ends its panes, and shuts down the simulators it booted
    # that nothing else uses: killed, it would leave them running.
    hmk="$app/Contents/Helpers/hmk"
    if [ -x "$hmk" ] && [ -n "$(daemon_pid)" ]; then
      env -u HMK_SOCKET -u HMK_HOOK_SOCKET -u HMK_PANE_ID HMK_DIR="$state" HMK_CONFIG_DIR="$state" "$hmk" stop --panes >/dev/null 2>&1 || true
    fi
    # shellcheck disable=SC2046
    stop $(state_pids "$state") $(pids)
    launchctl bootout "gui/$(id -u)/$beta_label" 2>/dev/null || true
    rm -rf "$state" "${caches:?}/${beta_dir:?}" "$app"
    echo "removed $beta_name: its processes, $state and $app"
    ;;
  prune)
    live="$(worktree_betas | cut -f1)"
    found=0
    for dir in "$HOME/Library/Application Support/Hammock Beta "*; do
      [ -d "$dir" ] || continue
      grep -qxF "$(basename "$dir")" <<<"$live" && continue
      # Kept while its daemon runs from a build that's still there (a
      # worktree's β built with BETA_NAME, which isn't its branch).
      pid="$(cat "$dir/run/daemon.lock" 2>/dev/null || true)"
      exe="$([ -z "$pid" ] || lsof -a -p "$pid" -d txt -Fn 2>/dev/null | sed -n 's/^n//p' | head -1)"
      if [ -n "$exe" ] && [ -e "$exe" ]; then
        echo "kept $dir: its daemon (pid $pid) runs from $exe"
        continue
      fi
      found=1
      # shellcheck disable=SC2046
      stop $(state_pids "$dir") || true
      name="$(basename "$dir")"
      launchctl bootout "gui/$(id -u)/com.homegrownsw.hammock.daemon.beta.${name#Hammock Beta }" 2>/dev/null || true
      rm -rf "$dir"
      echo "removed $dir (no worktree builds it)"
    done
    for dir in "$caches/Hammock Beta "*; do
      name="$(basename "$dir")"
      # Kept with its state dir: a live worktree's, or one kept above.
      if [ ! -d "$dir" ] || [ -d "$HOME/Library/Application Support/$name" ] || grep -qxF "$name" <<<"$live"; then continue; fi
      found=1
      rm -rf "$dir"
      echo "removed $dir (no worktree builds it)"
    done
    [ "$found" = 1 ] || echo "no β state left over from removed worktrees"
    ;;
  sharers) sharers ;;
  *)
    echo "usage: scripts/beta.sh [info|restart|env|clean|prune|sharers]" >&2
    exit 2
    ;;
esac
