#!/usr/bin/env bash
# just prod: the Hammock you're running, updated to this checkout's build.
# Builds it (swapped in beside the running one), quits the running app and
# its daemon, and opens the new app, which starts the new daemon. Panes keep
# running throughout (their holders outlive the daemon), agents included.
#
# Where it goes: with a Developer ID identity in the keychain, signed with
# it and installed as /Applications/Hammock.app, as a release is, so what
# trusts only released builds trusts it too (1Password's browser
# integration). Otherwise dist/Hammock.app, signed as β is (.signing-identity).
#   PROD_SIGN_IDENTITY: the identity (name or SHA-1), instead of the first
#                       Developer ID Application one
#   PROD_DIR:           where it goes instead (dist: the checkout's dist/)
#
# The first build into /Applications moves prod there: the hmk links and
# agents' hooks that pointed into dist/ are pointed at the new app, the old
# dist/Hammock.app goes (or its login item would start its old daemon), and
# the new app registers its own login item. macOS ties privacy grants (Full
# Disk Access, Screen Recording, Accessibility) to the signature, so they're
# asked for again once.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"

# Prod is the main checkout's build: a worktree's app is its β (just beta).
if [ "$(git -C "$root" rev-parse --path-format=absolute --git-dir)" != "$(git -C "$root" rev-parse --path-format=absolute --git-common-dir)" ]; then
  echo "just prod: run it in the main checkout; this is a worktree (its own app is β: just beta)" >&2
  exit 1
fi

olddist="$root/dist/Hammock.app"
identity="${PROD_SIGN_IDENTITY:-$(security find-identity -v -p codesigning 2>/dev/null | awk '/"Developer ID Application:/ { print $2; exit }')}"
dir="${PROD_DIR:-}"
if [ -z "$dir" ]; then
  if [ -n "$identity" ]; then
    dir=/Applications
  elif [ ! -e "$olddist" ] && [ -e /Applications/Hammock.app ]; then
    # Prod moved to /Applications, but the identity it's signed with can't be
    # seen: an agent's sandbox hides the keychain. A build into dist/ now
    # would be a second Hammock.
    echo "just prod: no Developer ID identity in the keychain (in a sandbox? it hides the keychain). Run it outside one, or set PROD_DIR=dist to build into dist/ instead" >&2
    exit 1
  fi
fi
[ "$dir" = dist ] && dir="$root/dist"
dir="${dir:-$root/dist}"
[ "$dir" = "$root/dist" ] && identity="${PROD_SIGN_IDENTITY:-}"

app="$dir/Hammock.app"
OUT="$dir" DSYM_DIR="$root/dist" SIGN_IDENTITY="$identity" "$root/scripts/build-mac-app.sh"
hmk="$app/Contents/Helpers/hmk"
[ -x "$hmk" ] || { echo "just prod: the build left no $app" >&2; exit 1; }
# Prod's own hmk, on prod's daemon: not a pane's (HMK_SOCKET and HMK_DIR beat
# the bundle's), nor β's.
prodhmk() { env -u HMK_SOCKET -u HMK_DIR -u HMK_CONFIG_DIR "$hmk" "$@"; }
moving=0
[ "$app" != "$olddist" ] && [ -e "$olddist" ] && moving=1

# waitgone PID SECONDS: until the process has exited (false if it hasn't).
waitgone() {
  local i
  for ((i = 0; i < $2 * 4; i++)); do
    kill -0 "$1" 2>/dev/null || return 0
    sleep 0.25
  done
  return 1
}

# The app first: an open app starts the daemon again. By its path (β runs
# as "Hammock" too, from another); when moving, the old one too.
apps=("$app"); [ "$moving" = 1 ] && apps+=("$olddist")
for a in "${apps[@]}"; do
  for pid in $(pgrep -f "^$a/Contents/MacOS/Hammock\$" || true); do
    kill -TERM "$pid"
    if ! waitgone "$pid" 15; then
      echo "just prod: Hammock (pid $pid) didn't quit: is it asking something on screen?" >&2
      exit 1
    fi
  done
done

# Then the daemon, asked to stop: panes keep running.
prodhmk stop >/dev/null 2>&1 || true

args=()
if [ "$moving" = 1 ]; then
  # hmk links into the old app (the app's own places for them), then agents'
  # hooks and MCP entries, which hmk hooks install points at the hmk it runs.
  for d in /opt/homebrew/bin /usr/local/bin "$HOME/.local/bin"; do
    if [ "$(readlink "$d/hmk" 2>/dev/null)" = "$olddist/Contents/Helpers/hmk" ]; then
      ln -sfn "$hmk" "$d/hmk" && echo "hmk: $d/hmk now points at $hmk"
    fi
  done
  prodhmk hooks install || echo "just prod: agents' hooks weren't all moved: run $hmk hooks install" >&2
  # Renamed first: rm can fail on files a pane's holder still has open.
  gone="$root/dist/.Hammock.app.moved-$$"
  mv "$olddist" "$gone" && { rm -rf "$gone" 2>/dev/null || echo "note: the old dist/Hammock.app is at $gone until it's no longer in use" >&2; }
  # The app registers its login item when it's opened with this.
  args=(--args --moved-to-applications)
fi

open "$app" ${args[@]+"${args[@]}"}
# Up once it answers (the app starts the daemon).
for ((i = 0; i < 60; i++)); do
  if prodhmk status >/dev/null 2>&1; then
    echo "Hammock updated: $(prodhmk status 2>/dev/null | head -1), in $dir"
    [ "$moving" = 1 ] && echo "Hammock moved to $app. macOS asks again for the privacy permissions it had (Full Disk Access, Screen Recording, Accessibility): grant them to it in System Settings ▸ Privacy & Security. Programs in panes opened before the move get Full Disk Access back once those panes are reopened."
    exit 0
  fi
  sleep 0.5
done
echo "just prod: Hammock is open, but its daemon hasn't answered yet (hmk status)" >&2
exit 1
