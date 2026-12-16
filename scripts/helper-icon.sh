#!/usr/bin/env bash
# A helper app's icon (scripts/helper-icon.swift), made once per base icon,
# symbol and colour and kept in ~/Library/Caches/hammock/helper-icons: it
# takes a few seconds to render.
#   scripts/helper-icon.sh BASE_1024.png SF_SYMBOL HEX_COLOUR OUT.icns
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
base="$1" symbol="$2" colour="$3" out="$4"
key=$(cat "$base" "$root/scripts/helper-icon.swift" <(printf '%s %s' "$symbol" "$colour") | shasum -a 256 | cut -c1-16)
cache="$HOME/Library/Caches/hammock/helper-icons"
if [ ! -f "$cache/$key.icns" ]; then
  mkdir -p "$cache"
  swift "$root/scripts/helper-icon.swift" "$base" "$symbol" "$colour" "$cache/$key.tmp.icns"
  mv "$cache/$key.tmp.icns" "$cache/$key.icns"
fi
cp "$cache/$key.icns" "$out"
