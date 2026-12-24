# Hammock dev tasks. Recipes that build fetch libghostty-vt themselves (`deps`):
# built once per pinned Ghostty commit and shared by every checkout and
# worktree. `just worktree NAME` makes a worktree ready to build.

# Release settings naming your own machines and vaults live in .release.env
# (git-ignored, KEY=value lines): UPDATE_HOST,
# UPDATE_DIR and UPDATE_CONTAINER for scripts/mac-update, HMK_SHARE_OP_ITEM and
# HMK_SHARE_OP_ACCOUNT for `just share`, HMK_DSYM_REMOTE for
# scripts/dsyms, HMK_ANDROID_KEY_ITEM and HMK_ANDROID_FIREBASE_ITEM for `just release-android`.
set dotenv-filename := ".release.env"
set dotenv-load

export PKG_CONFIG_PATH := justfile_directory() / "third_party/ghostty/out/lib/pkgconfig"
tags := "ghostty"

default: build

# Build libghostty-vt from the pinned Ghostty commit (needs zig).
ghostty:
    ./scripts/build-libghostty.sh

# libghostty-vt where this checkout's builds want it: linked from the shared
# build in ~/Library/Caches/hammock/ghostty (made the first time for a commit).
deps:
    @git config core.hooksPath .githooks
    ./scripts/ghostty-deps.sh

# A worktree in .claude/worktrees/NAME on a new branch NAME (from main),
# ready to build. It takes the signing identity and AGENTS.local.md (both gitignored), or its β
# would be signed ad hoc and lose macOS privacy grants on every rebuild.
worktree name:
    git worktree add .claude/worktrees/{{name}} -b {{name}} main
    git config core.hooksPath .githooks
    [ ! -f .signing-identity ] || cp .signing-identity .claude/worktrees/{{name}}/
    [ ! -f AGENTS.local.md ] || cp AGENTS.local.md .claude/worktrees/{{name}}/
    cd .claude/worktrees/{{name}} && ./scripts/ghostty-deps.sh

# Build all Go binaries into bin/. What the Mac app ships (no symbol table or DWARF: panics still name
# functions and lines; no home paths: -trimpath), as scripts/build-mac-payloads.sh and build-linux.sh do.
build: deps
    go build -tags {{tags}} -trimpath -ldflags "-s -w -X github.com/homegrownsw/hammock/internal/daemon.Version=$(git describe --always --dirty)+$(date +%Y%m%d%H%M%S) -X github.com/homegrownsw/hammock/internal/daemon.ProductVersion=$(scripts/mac-version)" -o bin/ ./cmd/...

# Go tests, everything or what's named: `just test -run TestX ./internal/agents/` runs that package only
# (flags alone, `just test -run TestX`, still mean every package). The full suite takes minutes, most of it
# internal/daemon: iterate on one package or `test-quick`, and run the whole once before committing. Its
# -timeout 20m is for CI, where internal/daemon nears go test's 10m default; one passed here comes later, and wins.
[positional-arguments]
test *args: deps
    scripts/go-test -tags {{tags}} -timeout 20m "$@"

# Every Go package but internal/daemon (the slow one), or what's named, as `test`: `just test-quick -run TestX`.
[positional-arguments]
test-quick *args: deps
    scripts/go-test --quick -tags {{tags}} "$@"

# The Swift package's tests (HammockKit's, shared by the Mac and iPhone), as CI runs them: `just swift-test`,
# or one with `just swift-test --filter KeybindTests`.
[positional-arguments]
swift-test *args: deps
    cd apple && swift test "$@"

[positional-arguments]
race *args: deps
    scripts/go-test -tags {{tags}} -race "$@"

# go vet, and gofmt: a file gofmt would change fails it (`gofmt -w cmd internal` fixes them).
vet: deps
    go vet -tags {{tags}} ./...
    @files="$(gofmt -l cmd internal)"; [ -z "$files" ] || { echo "gofmt would change:"; echo "$files"; exit 1; } >&2
    @scripts/accent-check
    @scripts/intent-check

proto:
    PATH="$PATH:$(go env GOPATH)/bin" protoc -I proto --go_out=. --go_opt=module=github.com/homegrownsw/hammock proto/hammock/v1/hammock.proto
    # The Android Emulator's gRPC controller (vendored from the SDK's emulator/lib, Apache-2.0): messages only;
    # internal/emulator calls its methods by name.
    PATH="$PATH:$(go env GOPATH)/bin" protoc -I internal/emulator/emupb --go_out=internal/emulator/emupb --go_opt=paths=source_relative --go_opt=Memulator_controller.proto=github.com/homegrownsw/hammock/internal/emulator/emupb internal/emulator/emupb/emulator_controller.proto

# Run the daemon in the foreground against a scratch state dir.
dev-daemon dir="/tmp/hmk-dev": deps
    go build -tags {{tags}} -o bin/ ./cmd/... && ./bin/hmkd --dir {{dir}}

# Regenerate Swift protobuf code for the Apple clients.
proto-swift:
    protoc -I proto --swift_out=apple/Sources/HammockKit/Proto --swift_opt=Visibility=Public proto/hammock/v1/hammock.proto

# Rebuild editor and diff panes' pages (apple/Resources/editor.html and diff.html, committed) from
# apple/Editor: CodeMirror and Hammock's glue, bundled with esbuild.
editor-js:
    ./apple/Editor/build.sh

# Test the editor page's Markdown (apple/Editor/test: the preview's Obsidian flavour), in Node.
editor-test:
    ./apple/Editor/deps.sh && cd apple/Editor && npm test

# Regenerate the apps' Acknowledgements (internal/acknowledgements/Acknowledgements.json, and
# Acknowledgements-android.json for what only Android ships): the third-party software each app ships and
# its licences, from go list, Package.resolved, the editor's bundle, Gradle (it needs the Android
# toolchain), THIRD_PARTY_NOTICES.md and third_party/acknowledgements.json. `just test` fails when it's stale.
acknowledgements: deps
    ./scripts/fetch-cef.sh >/dev/null
    go run ./internal/acknowledgements/gen

# Regenerate the emoji picker's list (a linked computer's icon) from Unicode's emoji-test.txt.
emoji-data version="16.0":
    scripts/emoji-data.sh {{version}}

# Regenerate the program icon tables from scripts/program-icons/icons.json:
# HammockKit's paths and SF Symbols, and the TUI's Nerd Font glyphs.
program-icons:
    cd scripts/program-icons && npm ci --silent
    test -f scripts/program-icons/node_modules/.glyphnames-3.3.0.json || curl -fsSL https://raw.githubusercontent.com/ryanoasis/nerd-fonts/v3.3.0/glyphnames.json -o scripts/program-icons/node_modules/.glyphnames-3.3.0.json
    node scripts/program-icons/generate.mjs scripts/program-icons/node_modules/.glyphnames-3.3.0.json
    gofmt -w internal/tui/programicons_gen.go

# The libghostty-vt xcframework in the Swift package (now part of `deps`).
apple-deps: deps

# Build Hammock for Linux into dist/linux: hmk, hmk-hook, hmkd and pane-holder, and a
# tarball, for each architecture (amd64 and arm64 unless named), with zig.
linux *archs:
    ./scripts/build-linux.sh {{archs}}

# libghostty-vt for Android comes first (once per Ghostty commit, into the shared cache). Gradle needs a
# JDK 17 or later (android/scripts/java.sh finds one).
# Build the Android app (android/README.md) for debugging: android/app/build/outputs/apk/debug/app-debug.apk.
android: deps
    #!/usr/bin/env bash
    set -euo pipefail
    ./scripts/android-vt.sh
    . android/scripts/java.sh
    cd android && ./gradlew :app:assembleDebug

# The Android app's tests: the client's, every module's JVM tests, and lint.
android-test: deps
    #!/usr/bin/env bash
    set -euo pipefail
    ./scripts/android-vt.sh
    . android/scripts/java.sh
    cd android && ./gradlew :client:test testDebugUnitTest lintDebug

# ANDROID_SERIAL picks one when adb sees several.
# Build the Android app, install it on the emulator or phone adb sees, and open it.
android-device: android
    adb install -r -t android/app/build/outputs/apk/debug/app-debug.apk
    adb shell am start -n com.homegrownsw.hammock.dev/com.homegrownsw.hammock.MainActivity

# A scratch daemon for the Android app to pair with (android/scripts/dev-daemon.sh up|pair|hmk|down).
android-dev-daemon *args:
    android/scripts/dev-daemon.sh {{args}}

# Build the Unraid plugin's package (.txz) and .plg into dist/unraid.
unraid: (linux "amd64")
    ./unraid/build.sh

# Build the browser host (CEF; downloads the pinned build on first use).
browser:
    ./helpers/browser/build.sh

# Check the agent view still reads the installed Claude Code's prompts (scripts/claude-screens)
claude-screens *args:
    ./scripts/claude-screens {{args}}

# Pin the newest stable CEF build for browser panes (or VERSION), fetch it and regenerate the
# Acknowledgements; `just cef-bump --check` only compares. Then test browser panes on β.
cef-bump *args:
    ./scripts/cef-bump {{args}}

# Open the by-hand browser test page (scrolling, pinch, <select>, right-click) in this checkout's β.
browser-by-hand:
    #!/usr/bin/env bash
    set -euo pipefail
    eval "$(./scripts/beta.sh env)"
    hmk browser "file://{{justfile_directory()}}/.claude/skills/verify-hammock/features/browser-panes-by-hand.html"

# Build the simulator panes' host into bin/Hammock Simulator.app.
simulator:
    ./helpers/simulator/build.sh

# Build the screen-sharing host into bin/Hammock Screen.app (ADR-0014).
screen:
    ./helpers/screen/build.sh

# Build the Hammock Key helper into bin/Hammock Key.app.
key:
    ./helpers/key/build.sh

# Build Hammock.app (with the Go daemon binaries bundled) into dist/.
mac-app: build apple-deps browser simulator screen key
    ./scripts/build-mac-app.sh

# Update the Hammock you're running to this checkout's build: build it
# (swapped in beside the running one), quit the running app and its daemon
# (panes keep running), and open the new one. With a Developer ID identity
# in the keychain it's signed with that and lives in /Applications, as a
# release does; otherwise in dist/ (scripts/update-prod.sh). The main
# checkout only (a worktree's app is its β: just beta).
prod: build apple-deps browser simulator screen key
    ./scripts/update-prod.sh

# share's first step: a locked screen, or an agent's sandbox hiding the keychain, fails before the build
# (scripts/preflight).
[private]
share-preflight:
    scripts/preflight screen notary

# A notarized Hammock.app to send to someone: built into dist/share, signed
# with Developer ID, notarized and stapled, zipped as dist/share/Hammock.zip,
# and in dist/share/Hammock.dmg, the first-install download (also notarized).
# Notarization's credentials (team Homegrown Software) come from the
# notarytool keychain profile NOTARY_PROFILE (default fika-notary), which
# needs nobody at the Mac. Make it once with `xcrun notarytool
# store-credentials fika-notary --team-id 2G974K78BH` and an Apple ID and
# app-specific password, or an App Store Connect API key (--key, --key-id,
# --issuer). Without it, the Apple ID and password are read from 1Password,
# which asks on screen; OP_BIOMETRIC_UNLOCK_ENABLED makes op find the
# 1Password app even when it doesn't detect the CLI integration by itself.
# Name the item (fields username and password) and account in .release.env:
# HMK_SHARE_OP_ITEM=op://<vault>/<item>, HMK_SHARE_OP_ACCOUNT=<you>.1password.com.
share_op_item := env("HMK_SHARE_OP_ITEM", "")
share_op_account := env("HMK_SHARE_OP_ACCOUNT", "")
share: share-preflight build apple-deps browser simulator screen key
    #!/usr/bin/env bash
    set -euo pipefail
    OUT="{{justfile_directory()}}/dist/share" ./scripts/build-mac-app.sh
    export NOTARY_PROFILE="${NOTARY_PROFILE:-fika-notary}"
    if [ -n "${APPLE_ID:-}" ] && [ -n "${APP_PASSWORD:-}" ]; then
        # Read already (scripts/release asks for them up front).
        unset NOTARY_PROFILE
    elif ! xcrun notarytool history --keychain-profile "$NOTARY_PROFILE" >/dev/null 2>&1; then
        echo "no notarytool profile $NOTARY_PROFILE; reading the credentials from 1Password" >&2
        if [ -z "{{share_op_item}}" ] || [ -z "{{share_op_account}}" ]; then
            echo "set HMK_SHARE_OP_ITEM and HMK_SHARE_OP_ACCOUNT (in .release.env, see the justfile), or make the notarytool profile" >&2
            exit 1
        fi
        unset NOTARY_PROFILE
        export OP_BIOMETRIC_UNLOCK_ENABLED=true
        APPLE_ID="$(op read '{{share_op_item}}/username' --account {{share_op_account}})"
        APP_PASSWORD="$(op read '{{share_op_item}}/password' --account {{share_op_account}})"
        export APPLE_ID APP_PASSWORD
    fi
    ./scripts/notarize-mac-app.sh "{{justfile_directory()}}/dist/share/Hammock.app"

# An unsigned Hammock.dmg, to look at its window (scripts/make-dmg.sh): from
# dist/share/Hammock.app unless given another app, into dist/dmg-preview.
# Open it on each new major macOS before releasing: Finder draws the icons and
# their names over the background, and has moved them before.
dmg app=(justfile_directory() / "dist/share/Hammock.app"):
    ./scripts/make-dmg.sh "{{app}}" "{{justfile_directory()}}/dist/dmg-preview/Hammock.dmg"
    open "{{justfile_directory()}}/dist/dmg-preview/Hammock.dmg"

# ---- Releases and their notes (release-notes/README.md)

# Add a release note: `just note mac fixed "Pane headers no longer flicker."` (mac, ios or both).
[positional-arguments]
note *args:
    scripts/note "$@"

# Frame a screenshot for a release note, under a title and a line about it, to look at or redo one:
# `just note-image shot.png --title "Automations" --text "…" [-o out.png]` (`just note --frame` does it as it adds one).
[positional-arguments]
note-image *args:
    scripts/note-image "$@"

# Check that a change to app code adds a release note for each app it reaches.
[positional-arguments]
note-check *args:
    scripts/note-check "$@"

# Show each app's version, or set them: `just version 2026.2.0` (both), `just version mac 2026.1.4` (one).
[positional-arguments]
version *args:
    scripts/version "$@"

# Cut a Mac release (a Sparkle update, published as a GitHub Release): `just release-mac next` (the next patch,
# 2026.1.0 → 2026.1.1) or a version. Builds, notarizes (the fika-notary keychain profile; see share)
# and uploads it. Versions: release-notes/README.md.
[positional-arguments]
release-mac *args:
    scripts/release-worktree mac "$@"

# Publish main as it is now as a Mac alpha, for people who chose Alphas in Settings ▸ About: no version, tag or
# notes to approve (scripts/mac-alpha). After a failed upload: `just alpha upload <n>`.
[positional-arguments]
alpha *args:
    scripts/release-worktree alpha "$@"

# Cut a TestFlight build, built here and uploaded (scripts/ios-testflight): `just release-ios build` (another build of the
# iPhone's version), `next` (a hotfix's new patch, which App Review sees again) or a version.
[positional-arguments]
release-ios *args:
    scripts/release-worktree ios "$@"

# Cut both apps' joint release in one release commit: `just release-apple next` (2026.1.x → 2026.2.0) or a version.
[positional-arguments]
release-apple *args:
    scripts/release-worktree apple "$@"

# Cut an Android release (an APK on a GitHub Release, signed with the key in 1Password; scripts/android-apk):
# `just release-android next` (the next patch) or a version.
[positional-arguments]
release-android *args:
    scripts/release-worktree android "$@"

# Cut every app's joint release in one release commit, with one read of all their notes: `just release-all next`
# (→ 2026.2.0) or a version. The APK goes on the Mac's GitHub Release.
[positional-arguments]
release-all *args:
    scripts/release-worktree all "$@"

# The iPhone app's App Store listing and TestFlight test information come from marketing/appstore/ (its README).
# Install Fastlane and Playwright (for the marketing images) into marketing/, once per machine (Ruby 3.3, Node 24).
appstore-install:
    cd marketing && bundle config --local path vendor/bundle && bundle install
    cd marketing && pnpm install && pnpm exec playwright install chromium

# Offline: limits, fields, keywords, URLs, categories, age rating, review notes, TestFlight's text.
appstore-check:
    node --disable-warning=ExperimentalWarning marketing/scripts/check-metadata.ts

# A read-only look before appstore-push: the key, the app, its versions, What's New, TestFlight, URLs, precheck.
appstore-preview: appstore-check
    marketing/scripts/appstore-fastlane ios preview

# Saves in App Store Connect; never submits, never a binary.
# Upload the listing text, screenshots, age rating, review details, What's New and TestFlight's test information.
appstore-push: appstore-check
    marketing/scripts/appstore-fastlane ios push

# Upload only TestFlight's test information.
appstore-push-testflight: appstore-check
    marketing/scripts/appstore-fastlane ios push_testflight

# Overwrite marketing/appstore/metadata/ with what App Store Connect holds, then review it with git diff.
appstore-pull:
    marketing/scripts/appstore-pull

# Set the repo's About on GitHub (description, website, topics) from marketing/github/.
github-about:
    marketing/scripts/github-about push

# Overwrite marketing/github/ with the About GitHub has, then review it with git diff.
github-about-pull:
    marketing/scripts/github-about pull

# One page for reviewing the whole App Store listing, text and assets, flagging what's missing or stale:
# marketing/appstore-review.html (gitignored). --open opens it (a Hammock browser tab, from a pane).
appstore-review *args:
    node --disable-warning=ExperimentalWarning marketing/scripts/appstore-review.ts {{args}}

# Take the App Store screenshots from the demo in the Simulator: [SCENE] [--light|--dark] [--device iphone|ipad|duo].
appstore-screenshots *args:
    marketing/scripts/appstore-screenshots {{args}}

# App Review's screenshot for the tips (marketing/appstore/in-app-purchases.md).
appstore-iap-screenshot *args:
    marketing/scripts/appstore-iap-screenshot {{args}}

# The iPhone's alternate app icons, from apple/iOS/Icons/variants.json (scripts/app-icons).
app-icons:
    scripts/app-icons

# Compose the marketing images from the screenshots: [--only PANEL] [--device iphone|ipad|duo].
appstore-marketing *args:
    node --disable-warning=ExperimentalWarning marketing/scripts/appstore-marketing.ts {{args}}

# Record the App Store's videos from the demo and cut them (the app preview and the search results video).
appstore-preview-video *args:
    marketing/scripts/appstore-preview-video {{args}}

# Record the README's demo GIF (marketing/demo.gif) from this checkout's β, on a scratch daemon with made-up Groups.
readme-demo: mac-dev
    scripts/readme-demo

# Make the themes showcase (dist/themes/themes.mp4 and .gif): β's window in each theme, on a scratch daemon with
# made-up Groups, each theme in dark and light. scripts/themes-demo has the options.
themes-demo: mac-dev
    scripts/themes-demo

# Take the press kit's screenshots (marketing/press/: the iPhone's from the Simulator, the Mac's from β's demo scene),
# which `just site` builds the press page and its zip from.
presskit-shots: mac-dev
    scripts/presskit-shots

# What's New for an iPhone version, from its release notes (--pending: with the notes not cut yet).
appstore-whats-new version *args:
    marketing/scripts/appstore-whats-new {{version}} {{args}}

# Build Hammock's part of homegrownsw.com, everything under /hammock/, into dist/website: the page (marketing/),
# privacy and support, and the docs (site/, as docs/). The page's comments are for the repo, so the copy drops
# them: each one starts its own line, `//` or `/* … */`. `just site-deploy` puts it on the server.
site: docs
    #!/usr/bin/env bash
    set -euo pipefail
    out=dist/website
    rm -rf "$out" && mkdir -p "$out"
    strip() { perl -0pe 's{^[ \t]*/\*.*?\*/[ \t]*\n}{}gms; s{^[ \t]*//.*\n}{}gm' "$1"; }
    strip marketing/index.html > "$out/index.html"
    strip marketing/page.css > "$out/page.css"
    for p in privacy support; do mkdir -p "$out/$p"; strip "marketing/$p.html" > "$out/$p/index.html"; done
    cp marketing/banner.png "$out/"
    sips -Z 512 apple/Resources/AppIcon-1024.png --out "$out/icon-512.png" >/dev/null
    sips -Z 256 apple/Resources/AppIcon-1024.png --out "$out/icon-256.png" >/dev/null
    cp -R site/dist "$out/docs"
    # The sitemap: the website's pages, and the docs' own sitemap, which marketing/sitemap.xml names.
    cp marketing/sitemap.xml marketing/sitemap-pages.xml "$out/"
    [ -f "$out/docs/sitemap-0.xml" ] || { echo "site: the docs have no sitemap-0.xml for marketing/sitemap.xml to name" >&2; exit 1; }
    # The Android app's update feed (scripts/release writes it), at homegrownsw.com/hammock/android.json.
    if [ -f marketing/android.json ]; then cp marketing/android.json "$out/"; fi
    # The iPhone app's demo video (pairing, then answering an agent), linked from App Review.
    cp marketing/app-review-demo.mp4 "$out/demo.mp4"
    # The press kit (homegrownsw.com/hammock/press/): the page, its screenshots at full size (`just presskit-shots`)
    # with smaller copies for the page, and one zip of them with the icon, the banner, the videos and the fact
    # sheet, which is the page's facts section as plain text.
    kitdir=$(mktemp -d); kit="$kitdir/Hammock press kit"
    mkdir -p "$out/press/thumbs" "$kit/Icon" "$kit/Video"
    strip marketing/press.html > "$out/press/index.html"
    for d in mac iphone; do
      for look in dark light; do
        mkdir -p "$out/press/$d/$look"
        cp marketing/press/$d/$look/*.png "$out/press/$d/$look/"
        for f in marketing/press/$d/$look/*.png; do
          sips -s format jpeg -s formatOptions 82 -Z 900 "$f" --out "$out/press/thumbs/$d-$look-$(basename "$f" .png).jpg" >/dev/null
        done
      done
    done
    for look in Dark Light; do
      l=$(echo "$look" | tr '[:upper:]' '[:lower:]')
      mkdir -p "$kit/Screenshots/Mac/$look" "$kit/Screenshots/iPhone/$look"
      cp marketing/press/mac/$l/*.png "$kit/Screenshots/Mac/$look/"
      cp marketing/press/iphone/$l/*.png "$kit/Screenshots/iPhone/$look/"
    done
    for s in 1024 512 256; do sips -Z $s apple/Resources/AppIcon-1024.png --out "$kit/Icon/Hammock icon $s.png" >/dev/null; done
    cp marketing/banner.png "$kit/Hammock banner.png"
    cp marketing/demo.gif "$kit/Video/Hammock for Mac.gif"
    cp marketing/app-review-demo.mp4 "$kit/Video/Hammock for iPhone.mp4"
    perl -0ne 'print $1 if m{(<section id="facts">.*?</section>)}s' marketing/press.html |
      textutil -stdin -format html -inputencoding UTF-8 -convert txt -encoding UTF-8 -stdout > "$kit/Hammock fact sheet.txt"
    (cd "$kitdir" && zip -qrX - "Hammock press kit") > "$out/press/hammock-press-kit.zip"
    rm -rf "$kitdir"
    find "$out" -type f -exec chmod 644 {} +
    echo "Built $out ($(find "$out" -type f | wc -l | tr -d ' ') files)."

# Build the website (`just site`) and deploy it to Cloudflare as the hammock-site Worker, which serves
# homegrownsw.com/hammock* (marketing/website.wrangler.jsonc). --dry-run checks without uploading; --preview
# deploys to hammock-site-preview.homegrownsw.workers.dev. Releases run it from the release commit
# (scripts/site-deploy --ref), so the docs match what shipped.
site-deploy *args:
    scripts/site-deploy {{args}}

# Point the Homebrew cask (homegrownsw/homebrew-tap's Casks/hammock.rb) at Mac release N, published on GitHub:
# releases do it themselves, so this is for one that couldn't (scripts/homebrew-cask).
brew-cask n:
    scripts/homebrew-cask push {{n}}

# Send release dSYMs still waiting in dist/release-dsyms (a release that couldn't reach the server) to
# HMK_DSYM_REMOTE (.release.env), deleting each here once it's there whole. Releases do it themselves.
dsyms-backup:
    scripts/dsyms backup

# Bring Mac build N's dSYMs back from HMK_DSYM_REMOTE, unzipped into dist/release-dsyms, to symbolicate a crash.
dsyms n:
    scripts/dsyms fetch {{n}}

# The config file's header in the Mac app (ConfigHeader.generated.swift), from the keys in
# internal/hammockconfig/keys.go: run after changing them (a Go test fails until you do).
config-header:
    go run ./scripts/docsgen swift-header

# The docs site's reference pages (site/src/content/docs/reference/, git-ignored), made from Hammock's
# own source: the config keys, the agents, `hmk help`, `hmk mcp --list-tools` and the Mac's keybinds.
docs-gen: build
    #!/usr/bin/env bash
    set -euo pipefail
    tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
    bin/hmk help > "$tmp/help.txt"
    env -u HMK_PANE_ID bin/hmk mcp --list-tools > "$tmp/mcp.json"
    swiftc -O -o "$tmp/keybinds" apple/Sources/HammockKit/Keybinds.swift site/gen/keybinds/main.swift
    "$tmp/keybinds" > "$tmp/keybinds.json"
    go run -tags {{tags}} ./scripts/docsgen pages site/src/content/docs/reference "$tmp/help.txt" "$tmp/mcp.json" "$tmp/keybinds.json"
    mkdir -p site/src/assets site/public
    sips -Z 256 apple/Resources/AppIcon-1024.png --out site/src/assets/icon.png >/dev/null
    sips -Z 64 apple/Resources/AppIcon-1024.png --out site/public/favicon.png >/dev/null

# Build the docs site (site/) into site/dist: `just site` adds it to the website, as docs/.
docs: docs-gen
    cd site && pnpm install --frozen-lockfile && HMK_DOCS_VERSION="$(../scripts/mac-version)" pnpm build

# Preview the docs site as you edit it, at http://localhost:4321/hammock/docs/. Select text in a page to
# leave a review comment on it (kept in site/.comments.jsonl; `just docs-comments` lists them).
docs-dev: docs-gen
    cd site && pnpm install --frozen-lockfile && HMK_DOCS_VERSION="$(../scripts/mac-version)" pnpm dev

# The open review comments left in `just docs-dev`: page, source file, passage and comment. To answer one,
# set its "status" to "resolved" and add a "reply" in site/.comments.jsonl; the page shows it.
docs-comments:
    @[ -s site/.comments.jsonl ] && jq -r 'select(.status == "open") | "[\(.id)] \(.source) \(.context)\n  page:    \(.page)\n  passage: \(.quote | gsub("\n"; " ") | .[0:300])\n  comment: \(.comment)\n"' site/.comments.jsonl || echo "No comments."

# The release scripts' tests: notes, the check, and cutting releases against a throwaway repo; then the
# GitHub Release uploads against a stand-in gh that fails like GitHub does; the pre-commit privacy check; and
# cleaning up after worktrees' βs.
test-release:
    scripts/tests/release
    scripts/tests/gh-release
    scripts/tests/prune-dist
    scripts/tests/prune-caches
    scripts/tests/homebrew-cask
    scripts/tests/privacy-check
    scripts/tests/beta-clean

# Dev build "Hammock β" with its own daemon and state, for working on
# Hammock without touching the prod app you use day to day. In a worktree it's
# that worktree's own, "Hammock β <branch>", with its own daemon and state too
# (scripts/beta-identity.sh; BETA_SHARED=1 builds the shared one).
mac-dev: build apple-deps browser simulator screen key
    VARIANT=beta ./scripts/build-mac-app.sh

# Build this checkout's β and (re)start it: only this copy, by its path.
beta: mac-dev
    ./scripts/beta.sh restart

# This checkout's β: its app, state dir, socket, and whether it's running.
beta-info:
    @./scripts/beta.sh info

# Point hmk at this checkout's β daemon: eval "$(just beta-env)".
beta-env:
    @./scripts/beta.sh env

# Remove a worktree's own β: its processes, state dir and app. Run it
# before removing the worktree (just worktree-remove does).
beta-clean:
    ./scripts/beta.sh clean

# Remove β state dirs left by worktrees removed without beta-clean.
beta-prune:
    ./scripts/beta.sh prune

# Each worktree's size, and whether it's landed (a merged PR or squash too), has commits to land or uncommitted work.
worktrees:
    scripts/worktrees

# Delete old release builds from dist/, keeping the last two of each; releases do it once published (scripts/prune-dist).
prune-dist:
    scripts/prune-dist

# Delete the shared Ghostty and CEF builds no checkout pins any more, unused for two weeks; worktree-remove does it
# (scripts/prune-caches). `just prune-caches --dry-run` only lists them.
prune-caches *args:
    scripts/prune-caches {{args}}

# Land .claude/worktrees/NAME's branch on main (rebased, fast-forwarded, pushed) and tear the worktree down,
# from any checkout; stops while a release runs (scripts/land). Run the tests first.
land name:
    scripts/land {{name}}

# Tear down .claude/worktrees/NAME: its own β (beta-clean) and simulator
# (ios-sim-clean), then the worktree, then its branch if it's merged. Stops if anything still runs
# from the worktree (the shared β's daemon started from its build, say).
worktree-remove name:
    #!/usr/bin/env bash
    set -euo pipefail
    wt="{{justfile_directory()}}/.claude/worktrees/{{name}}"
    [ -d "$wt" ] || { echo "error: no worktree at $wt" >&2; exit 1; }
    BETA_ROOT="$wt" ./scripts/beta.sh clean
    running="$(ps -axww -o pid=,command= | while read -r pid cmd; do case "${cmd:-}" in (*"$wt/"*) echo "$pid $cmd" ;; esac; done)"
    if [ -n "$running" ]; then
        printf 'error: these still run from %s; stop them (or restart them from another build) first:\n%s\n' "$wt" "$running" >&2
        exit 1
    fi
    # Its simulator, if `just ios-sim` made it one that no other worktree shares.
    if [ -z "$(BETA_ROOT="$wt" ./scripts/beta.sh sharers)" ]; then
        BETA_ROOT="$wt" just ios-sim-clean || echo "couldn't delete its simulator (just ios-sim-clean)" >&2
    fi
    branch="$(git -C "$wt" symbolic-ref --short -q HEAD || true)"
    # Only a link to the shared Ghostty build; untracked in worktrees made
    # before .gitignore matched it.
    [ ! -L "$wt/third_party/ghostty/out" ] || rm "$wt/third_party/ghostty/out"
    git worktree remove "$wt"
    ./scripts/prune-caches || echo "couldn't prune the shared build caches (just prune-caches)" >&2
    [ -z "$branch" ] || git branch -d "$branch" || echo "kept branch $branch: it isn't merged (git branch -D to drop it)"

# Fails when benchmarks leave their budgets (run in CI).
bench-gate:
    ./scripts/bench-gate.sh

# Latency and throughput benchmarks (see docs/benchmarks.md).
bench:
    go test -tags {{tags}} -run xxx -bench InputEcho -benchtime 2000x ./internal/daemon/
    go test -tags {{tags}} -run xxx -bench OutputThroughput -benchtime 1x ./internal/daemon/
    go test -run xxx -bench . -benchtime 3x ./internal/holder/

# The Mac terminal renderer's draw time on fixed screens, offscreen, in this
# checkout's β (RenderBench.swift, docs/benchmarks.md). Writes OUT (a JSON
# file; a temporary one if empty) and a PNG of each screen beside it.
render-bench out="": mac-dev
    #!/usr/bin/env bash
    set -euo pipefail
    eval "$(./scripts/beta-identity.sh)"
    out="{{out}}"
    [ -n "$out" ] || out="$(mktemp -d)/render.json"
    # Light, whatever the Mac's appearance, so runs (and their PNGs) compare.
    HMK_DEBUG_RENDER_BENCH="$out" "$beta_app/Contents/MacOS/Hammock" -appearance light
    echo "results: $out"

# Build the iOS app (Debug) for the simulator: the compile check, printing only its errors (all of it in
# dist/ios/build.log). Each checkout builds into its own dist/ios. ARCHS=arm64: libghostty-vt has no x86_64
# simulator slice.
ios: deps
    #!/usr/bin/env bash
    set -euo pipefail
    mkdir -p dist/ios
    if xcodebuild -project apple/iOS/HammockIOS.xcodeproj -scheme Hammock -destination 'generic/platform=iOS Simulator' -derivedDataPath dist/ios/sim ARCHS=arm64 ONLY_ACTIVE_ARCH=YES CODE_SIGNING_ALLOWED=NO build >dist/ios/build.log 2>&1; then
        echo "Built dist/ios/sim/Build/Products/Debug-iphonesimulator/Hammock.app"
    else
        grep -E '(error|fatal error): ' dist/ios/build.log | sort -u | head -50 >&2 || true
        echo "The iOS build failed: all of it is in dist/ios/build.log." >&2
        exit 1
    fi

# Build the watch app (Debug) for the watchOS simulator: its compile check, printing only its errors (all of it
# in dist/watch/build.log), into this checkout's own dist/watch.
watch: deps
    #!/usr/bin/env bash
    set -euo pipefail
    mkdir -p dist/watch
    if xcodebuild -project apple/iOS/HammockIOS.xcodeproj -scheme HammockWatch -destination 'generic/platform=watchOS Simulator' -derivedDataPath dist/watch/sim ARCHS=arm64 ONLY_ACTIVE_ARCH=YES CODE_SIGNING_ALLOWED=NO build >dist/watch/build.log 2>&1; then
        echo "Built the watch app into dist/watch/sim/Build/Products"
    else
        grep -E '(error|fatal error): ' dist/watch/build.log | sort -u | head -50 >&2 || true
        echo "The watch build failed: all of it is in dist/watch/build.log." >&2
        exit 1
    fi

# Build the iOS app and run it in this checkout's own simulator ("Hammock <checkout>", an iPhone on the newest
# iOS, made the first time): boots it, installs, launches, and prints its UDID (for simctl and simulator panes).
# The app's debug hooks go through SIMCTL_CHILD_ (docs/debug-hooks.md): `SIMCTL_CHILD_HMK_DEBUG_SAMPLE=1 just
# ios-sim` opens the demo. `just ios-sim-clean` deletes the simulator.
ios-sim: ios
    #!/usr/bin/env bash
    set -euo pipefail
    eval "$(scripts/beta-identity.sh)"
    name="Hammock ${beta_slug:-main}"
    udid="$(xcrun simctl list devices -j | jq -r --arg n "$name" '[.devices[][] | select(.name == $n)][0].udid // empty')"
    if [ -z "$udid" ]; then
        runtime="$(xcrun simctl list runtimes -j | jq -r '[.runtimes[] | select(.platform == "iOS" and .isAvailable)] | last | .identifier // empty')"
        type="$(xcrun simctl list devicetypes -j | jq -r '[.devicetypes[] | select(.productFamily == "iPhone")] as $p | ([$p[] | select(.name | test("^iPhone [0-9]+ Pro$"))] | last) // ($p | last) | .identifier')"
        [ -n "$runtime" ] || { echo "No iOS simulator runtime: xcodebuild -downloadPlatform iOS" >&2; exit 1; }
        udid="$(xcrun simctl create "$name" "$type" "$runtime")"
        echo "Made the simulator $name"
    fi
    xcrun simctl bootstatus "$udid" -b >/dev/null
    xcrun simctl install "$udid" dist/ios/sim/Build/Products/Debug-iphonesimulator/Hammock.app
    xcrun simctl launch --terminate-running-process "$udid" com.homegrownsw.hammock >/dev/null
    echo "Running in $name: $udid"

# Delete this checkout's simulator (just ios-sim's).
ios-sim-clean:
    #!/usr/bin/env bash
    set -euo pipefail
    eval "$(scripts/beta-identity.sh)"
    name="Hammock ${beta_slug:-main}"
    udid="$(xcrun simctl list devices -j | jq -r --arg n "$name" '[.devices[][] | select(.name == $n)][0].udid // empty')"
    if [ -z "$udid" ]; then echo "No simulator named $name."; exit 0; fi
    xcrun simctl shutdown "$udid" 2>/dev/null || true
    xcrun simctl delete "$udid"
    echo "Deleted $name"

# Build the iOS app for an iPhone, install it and open it (Release, signed for the team, HMK_TEAM, by default ours;
# with DevLog's timings: HMK_DEV). The iPhone: `just ios-device <udid>`, else HMK_IOS_DEVICE, else the one
# real iPhone paired with this Mac (`xcrun devicectl list devices`). HMK_PUSH_RELAY is the push relay's URL
# (relay/push); it defaults to ours. Builds into this checkout's dist/ios/device.
ios-device device="": deps
    #!/usr/bin/env bash
    set -euo pipefail
    device="{{device}}"
    device="${device:-${HMK_IOS_DEVICE:-}}"
    if [ -z "$device" ]; then
        list="$(mktemp)"; trap 'rm -f "$list"' EXIT
        xcrun devicectl list devices --json-output "$list" >/dev/null
        phones="$(jq -r '.result.devices[] | select(.hardwareProperties.reality == "physical" and .hardwareProperties.deviceType == "iPhone") | "\(.hardwareProperties.udid)\t\(.deviceProperties.name)"' "$list")"
        if [ -z "$phones" ]; then echo "No iPhone is paired with this Mac." >&2; exit 1; fi
        if [ "$(wc -l <<<"$phones")" -gt 1 ]; then
            printf 'More than one iPhone; name one (just ios-device <udid>, or HMK_IOS_DEVICE):\n%s\n' "$phones" >&2; exit 1
        fi
        device="${phones%%$'\t'*}"
        echo "Installing on ${phones#*$'\t'} ($device)"
    fi
    xcodebuild -project apple/iOS/HammockIOS.xcodeproj -scheme Hammock -configuration Release -destination "id=$device" -derivedDataPath dist/ios/device DEVELOPMENT_TEAM="${HMK_TEAM:-2G974K78BH}" SWIFT_ACTIVE_COMPILATION_CONDITIONS='$(inherited) HMK_DEV' HMK_PUSH_RELAY="${HMK_PUSH_RELAY:-https://push.homegrownsw.com}" -allowProvisioningUpdates build
    xcrun devicectl device install app --device "$device" dist/ios/device/Build/Products/Release-iphoneos/Hammock.app
    xcrun devicectl device process launch --terminate-existing --device "$device" com.homegrownsw.hammock
