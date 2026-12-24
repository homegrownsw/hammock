# The lock on a Ghostty commit's shared cache (ghostty-deps.sh, android-vt.sh, build-linux.sh): checkouts building the same
# commit at once would otherwise share its source and build into the same prefix. Sourced; bash.
#   ghostty_lock CACHE   waits for, then takes, CACHE.lock (released when the script exits); again is a no-op
#   ghostty_unlock       releases it early
# A directory, as macOS has no flock(1): mkdir is atomic. It holds the owner's PID; a lock whose owner has
# gone (killed, the Mac restarted) is taken over.
_ghostty_lock=""
_ghostty_lock_held=""

# The lock's modification time in seconds: BSD stat (macOS), GNU stat (Linux, android-vt.sh in CI), else now.
_ghostty_lock_mtime() {
  local t
  t="$(stat -f %m "$_ghostty_lock" 2>/dev/null)" && [[ "$t" =~ ^[0-9]+$ ]] ||
    t="$(stat -c %Y "$_ghostty_lock" 2>/dev/null)" && [[ "$t" =~ ^[0-9]+$ ]] ||
    t="$(date +%s)"
  echo "$t"
}

ghostty_lock() {
  [ -z "$_ghostty_lock_held" ] || return 0
  _ghostty_lock="$1.lock"
  local said="" pid
  until mkdir "$_ghostty_lock" 2>/dev/null; do
    pid="$(cat "$_ghostty_lock/pid" 2>/dev/null || true)"
    if [ -n "$pid" ] && ! kill -0 "$pid" 2>/dev/null; then
      # Its owner is gone. Read again just before taking it over, in case another waiter already did.
      [ "$(cat "$_ghostty_lock/pid" 2>/dev/null || true)" != "$pid" ] || rm -rf "$_ghostty_lock"
      continue
    fi
    # No PID yet: its owner is between mkdir and writing it, or died there (then it's stale after a while).
    if [ -z "$pid" ] && [ -d "$_ghostty_lock" ] &&
      [ $(($(date +%s) - $(_ghostty_lock_mtime))) -gt 30 ]; then
      rm -rf "$_ghostty_lock"
      continue
    fi
    if [ -z "$said" ]; then
      echo "libghostty-vt: waiting for another checkout's build of it${pid:+ (PID $pid)}…" >&2
      said=1
    fi
    sleep 1
  done
  echo $$ > "$_ghostty_lock/pid"
  _ghostty_lock_held=1
  trap ghostty_unlock EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
}

ghostty_unlock() {
  [ -n "$_ghostty_lock_held" ] || return 0
  [ "$(cat "$_ghostty_lock/pid" 2>/dev/null || true)" != $$ ] || rm -rf "$_ghostty_lock"
  _ghostty_lock_held=""
}
