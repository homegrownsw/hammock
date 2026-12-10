#!/bin/sh
# Installs node_modules exactly as package-lock.json says (npm ci), for build.sh and `just editor-test`: skipped
# when they were last installed from this package.json, lockfile and Node.
set -eu
cd "$(dirname "$0")"
want="$(cat package.json package-lock.json | shasum -a 256 | cut -d' ' -f1) $(node --version)"
[ "$(cat node_modules/.hammock-deps 2>/dev/null || true)" != "$want" ] || exit 0
npm ci --silent --no-audit --no-fund
echo "$want" > node_modules/.hammock-deps
