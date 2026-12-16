#!/usr/bin/env bash
# Assembles the Mac app: the SwiftUI client and hmkd in Contents/MacOS; the
# CLI (hammock), pane holder and browser host in Contents/Helpers.
#   VARIANT=prod (default): dist/Hammock.app
#   VARIANT=beta:           dist/Hammock β.app, a dev build with its own
#                           bundle id, icon, login item and state directory
#                           (~/Library/Application Support/Hammock Beta), so
#                           it never touches the prod app's daemon or panes.
#                           In a worktree, dist/Hammock β <branch>.app, with a
#                           state dir and daemon of its own as well
#                           (scripts/beta-identity.sh).
#   UPDATES=1:              a release build that updates itself through
#                           Sparkle from FEED_URL (just release-mac sets it);
#                           β only with an explicit FEED_URL, for testing.
#   BUILD_NUMBER=N:         override CFBundleVersion (testing updates).
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
config="${CONFIG:-release}"
variant="${VARIANT:-prod}"
case "$variant" in
  prod) name="Hammock"; dir="Hammock"; id="com.homegrownsw.hammock"; label="com.homegrownsw.hammock.daemon"; icon="AppIcon.icns"; port=7433 ;;
  # The state dir stays ASCII: Network.framework can't open a Unix socket
  # whose path contains "β".
  # β's remote port is its own, so both can take your phone at once.
  beta)
    eval "$("$root/scripts/beta-identity.sh")"
    name="$beta_name"; dir="$beta_dir"; id="com.homegrownsw.hammock.beta"; label="$beta_label"; icon="AppIcon-Beta.icns"; port="$beta_port"
    [ "$beta_menu" = 1 ] || export EMBED_MENU=0 ;;
  *) echo "unknown VARIANT $variant (prod|beta)" >&2; exit 2 ;;
esac
cd "$root/apple"
swift build -c "$config" --product HammockMac
bin="$(swift build -c "$config" --show-bin-path)"

# OUT puts the app elsewhere (a build to share, leaving your own alone).
final="${OUT:-$root/dist}/$name.app"
parent="$(dirname "$final")"
mkdir -p "$parent"
# Built beside it and swapped in at the end, not rebuilt in place: the app
# being replaced is usually running (deleting it under itself can fail,
# with "Input/output error", and breaks it before the new one is ready).
app="$parent/.$name.app.next"
rm -rf "$app"
# Copies a previous build left behind, still in use then (below).
for old in "$parent/.$name.app.old-"*; do [ -e "$old" ] && { rm -rf "$old" 2>/dev/null || true; }; done
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
cp "$bin/HammockMac" "$app/Contents/MacOS/Hammock"
# Sparkle (updates, HammockUpdates) is a dynamic framework SwiftPM leaves
# beside the binary; Xcode builds embed it themselves.
mkdir -p "$app/Contents/Frameworks"
cp -R "$bin/Sparkle.framework" "$app/Contents/Frameworks/"
# Read whole first: grep -q stopping early would fail otool (SIGPIPE, under pipefail), adding it twice.
loads="$(otool -l "$app/Contents/MacOS/Hammock")"
grep -q '@executable_path/../Frameworks' <<<"$loads" ||
  install_name_tool -add_rpath @executable_path/../Frameworks "$app/Contents/MacOS/Hammock"
cp "$root/apple/Resources/$icon" "$app/Contents/Resources/AppIcon.icns"
# Alert sounds (scripts/alert-sounds.py; AlertSound.own lists them, as does the Xcode project).
for s in NeedsYou Chime Low Marimba Bell; do cp "$root/apple/Resources/$s.caf" "$app/Contents/Resources/"; done
# Editor, diff and files panes' pages (CodeMirror, built by `just editor-js`).
cp "$root/apple/Resources/editor.html" "$root/apple/Resources/diff.html" "$root/apple/Resources/files.html" "$root/apple/Resources/agent.html" "$app/Contents/Resources/"
# Bundled terminal fonts (HammockKit's BundledFonts registers them; the Xcode project bundles the same folder).
cp -R "$root/apple/Resources/Fonts" "$app/Contents/Resources/"
# Third-party software and its licences (Settings ▸ About ▸ Acknowledgements;
# `just acknowledgements` makes it). The Xcode project bundles the same file.
cp "$root/internal/acknowledgements/Acknowledgements.json" "$app/Contents/Resources/"
# The app's accent colour (NSAccentColorName, below): Hammock's forest green,
# which macOS uses while the system accent is left at multicolour.
assets_plist="$(mktemp)"
xcrun actool "$root/apple/Resources/Brand.xcassets" --compile "$app/Contents/Resources" --platform macosx \
  --minimum-deployment-target 26.0 --accent-color AccentColor --output-partial-info-plist "$assets_plist" >/dev/null
rm -f "$assets_plist"
# Shortcuts' Run Hammock Automation (App Intents' metadata, which SwiftPM doesn't make).
"$root/scripts/mac-app-intents.sh" "$app/Contents/Resources" "$app/Contents/MacOS/Hammock" "$id"
# The menu bar item (bin/Hammock Menu.app), then hmkd, the CLI, the pane
# holder, the browser, simulator and screen hosts and the login items
# (shared with the Xcode project's HammockMac target).
CONFIG="$config" "$root/scripts/build-menu-app.sh" >/dev/null
"$root/scripts/embed-mac-helpers.sh" "$app" "$id" "$label" "$dir"
# Sparkle compares CFBundleVersion, so it only goes up: main's commit number (scripts/commit-number),
# which a release's tag carries too (Mac-v2026.1.0-r615 is build 615). The
# version people see is the Mac's (HAMMOCK_MAC_VERSION in apple/iOS/Config/Version.xcconfig).
build="${BUILD_NUMBER:-$("$root/scripts/commit-number" "$root" 2>/dev/null || echo 0)}"
short="$("$root/scripts/mac-version")"
# Release builds check FEED_URL for updates, which must be signed with the
# key whose public half is SUPublicEDKey (private half: the login keychain,
# account "fika", backed up in 1Password).
# SUAllowsAutomaticUpdates is off: an update Sparkle has downloaded ahead of
# time is all Check for Updates shows until the app relaunches (it never reads
# the feed again), so with several releases a week it offered stale builds.
# Off, every Check for Updates reads the feed.
updates=""
if [ "${UPDATES:-}" = 1 ] && { [ "$variant" = prod ] || [ -n "${FEED_URL:-}" ]; }; then
  updates="  <key>SUFeedURL</key><string>${FEED_URL:-https://homegrownsw.com/hammock/appcast.xml}</string>
  <key>SUPublicEDKey</key><string>ho8jbNLzTzVnl0Zx+EmeH7ROWjPTiYNFUROU5cPOMlw=</string>
  <key>SUEnableAutomaticChecks</key><true/>
  <key>SUAllowsAutomaticUpdates</key><false/>"
fi
# Only prod claims hammock:// (invite links); β leaves them to it.
url_types=""
if [ "$variant" = prod ]; then
  url_types="  <key>CFBundleURLTypes</key><array><dict>
    <key>CFBundleURLName</key><string>$id</string>
    <key>CFBundleURLSchemes</key><array><string>hammock</string></array>
  </dict></array>"
fi
cat > "$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key><string>$name</string>
  <key>CFBundleDisplayName</key><string>$name</string>
  <key>CFBundleIdentifier</key><string>$id</string>
  <key>CFBundleExecutable</key><string>Hammock</string>
  <key>CFBundleIconFile</key><string>AppIcon</string>
  <key>NSAccentColorName</key><string>AccentColor</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$short</string>
  <key>CFBundleVersion</key><string>$build</string>
  <key>LSMinimumSystemVersion</key><string>26.0</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSPrincipalClass</key><string>NSApplication</string>
  <key>LSApplicationCategoryType</key><string>public.app-category.developer-tools</string>
  <!-- Remote access on a local network (Settings ▸ Remote Access), and Bonjour finding
       Hammock on your other computers there (hmkd's _hammock._tcp). -->
  <key>NSLocalNetworkUsageDescription</key><string>Hammock connects to your other computers and your iPhone over your local network, when you choose it for remote access.</string>
  <key>NSBonjourServices</key><array><string>_hammock._tcp</string></array>
  <!-- The agent view's dictation button: on-device speech recognition. The microphone also
       needs the audio-input entitlement (scripts/entitlements/app.plist). -->
  <key>NSMicrophoneUsageDescription</key><string>Dictate messages to your agents when you click the microphone.</string>
  <key>NSCameraUsageDescription</key><string>Show the screen of an iPhone or iPad connected by cable, in a Device pane.</string>
  <key>NSSpeechRecognitionUsageDescription</key><string>Turn what you say into text, on this Mac, when you dictate a message.</string>
  <!-- Scheduled tasks' calendar triggers: the events coming up, read on this Mac. -->
  <key>NSCalendarsFullAccessUsageDescription</key><string>Start automations before calendar events you choose.</string>
  <!-- Automations' Wi-Fi and place triggers: macOS tells only apps with Location access the
       network's name, and where the Mac is. -->
  <key>NSLocationUsageDescription</key><string>Start automations when this Mac joins or leaves a Wi-Fi network, or arrives at or leaves a place, you choose.</string>
  <key>NSLocationWhenInUseUsageDescription</key><string>Start automations when this Mac joins or leaves a Wi-Fi network, or arrives at or leaves a place, you choose.</string>
  <!-- Places: Home and Work from your own contact card, when you ask. -->
  <key>NSContactsUsageDescription</key><string>Offer your home and work addresses, from your own contact card, as places for automations.</string>
  <!-- hammock:// links (invites: hammock://join/…) open the app. -->
$url_types
  <!-- Folders dropped on the Dock icon, or opened with the app, become Groups. Rank None:
       Hammock takes them when asked, never as the Mac's default for opening folders. -->
  <key>CFBundleDocumentTypes</key><array><dict>
    <key>CFBundleTypeName</key><string>Folder</string>
    <key>CFBundleTypeRole</key><string>Viewer</string>
    <key>LSHandlerRank</key><string>None</string>
    <key>LSItemContentTypes</key><array><string>public.folder</string></array>
  </dict></array>
$updates
  <!-- Read by the app, hmkd and hmk to find this variant's daemon. -->
  <key>HammockStateDir</key><string>$dir</string>
  <key>HammockAgentLabel</key><string>$label</string>
  <key>HammockRemotePort</key><string>$port</string>
</dict>
</plist>
PLIST
# Prod's Swift executables (the app and the menu bar item) lose their symbols, a
# third of their size, as Xcode strips an archive. Their debug info is kept
# beside the app first, in $name.dSYMs (a release keeps each build's: scripts/mac-update),
# so a crash report can still be symbolicated (DSYM_DIR puts them elsewhere: just prod, into
# dist/ rather than /Applications). β keeps its symbols, for the debugger.
# STRIP=0/1 overrides.
if [ "${STRIP:-$([ "$variant" = prod ] && echo 1 || echo 0)}" = 1 ]; then
  dsyms="${DSYM_DIR:-$parent}/$name.dSYMs"
  rm -rf "$dsyms" && mkdir -p "$dsyms"
  for exe in "$app/Contents/MacOS/Hammock" "$app/Contents/Library/LoginItems/Hammock Menu.app/Contents/MacOS/Hammock Menu"; do
    [ -f "$exe" ] || continue
    dsymutil "$exe" -o "$dsyms/$(basename "$exe").dSYM"
    strip -rSTx "$exe" 2>&1 | { grep -v 'invalidate the code signature' || true; } >&2
  done
fi
# A stable signing identity keeps macOS privacy grants (Files & Folders, etc.)
# across rebuilds; ad-hoc signatures are a new identity every build. Set
# SIGN_IDENTITY or put a codesigning identity (name or SHA-1) in
# .signing-identity (gitignored); otherwise builds are ad-hoc signed.
# Signed inside out with the hardened runtime, as shared builds are.
identity="${SIGN_IDENTITY:-$(cat "$root/.signing-identity" 2>/dev/null || true)}"
"$root/scripts/sign-mac-app.sh" "$app" "${identity:--}" --timestamp=none
# The swap: renames, which work whatever's running from the old one.
old=""
if [ -e "$final" ]; then
  old="$parent/.$name.app.old-$(date +%s)-$$"
  mv "$final" "$old"
fi
mv "$app" "$final"
if [ -n "$old" ] && ! rm -rf "$old" 2>/dev/null; then
  echo "note: the previous $name.app is still in use; it's at $old until the next build" >&2
fi
echo "$final"
