#!/usr/bin/env bash
# Builds the simulator host into bin/Hammock Simulator.app: the process that
# shows and drives simulator panes (helpers/simulator/host.m). It links no
# private framework; it loads CoreSimulator and SimulatorKit at run time.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
app="$root/bin/Hammock Simulator.app"
name="Hammock Simulator"
rm -rf "$app"
mkdir -p "$app/Contents/MacOS"
clang -fobjc-arc -O2 -mmacosx-version-min=14.0 -Wall -Wno-objc-method-access \
  "$here/host.m" "$here/../media/encoder.m" -o "$app/Contents/MacOS/$name" \
  -framework AppKit -framework QuartzCore -framework CoreImage -framework IOSurface \
  -framework VideoToolbox -framework CoreMedia -framework CoreVideo -framework Security -framework Accelerate \
  -framework AVFoundation -framework CoreMediaIO -framework ImageIO
cat > "$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleExecutable</key><string>$name</string>
  <key>CFBundleIdentifier</key><string>com.homegrownsw.hammock.simulator</string>
  <key>CFBundleName</key><string>$name</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>0.1.0</string>
  <key>LSUIElement</key><true/>
  <key>LSMinimumSystemVersion</key><string>14.0</string>
  <key>NSCameraUsageDescription</key><string>Hammock shows the screen of an iPhone or iPad connected by cable in its Device pane, as QuickTime does.</string>
</dict></plist>
PLIST

# The guest helper (guest/): runs inside a foldable simulator for its fold.
mkdir -p "$app/Contents/Resources"
if xcrun -sdk iphonesimulator clang -arch arm64 -mios-simulator-version-min=26.0 -fobjc-arc -O2 -Wall \
  -framework Foundation "$here/guest/main.m" -o "$app/Contents/Resources/hmk-sim-guest"; then
  codesign -s - -f "$app/Contents/Resources/hmk-sim-guest" 2>/dev/null
else
  echo "warning: the simulator guest helper didn't build; foldables won't fold" >&2
fi

# The XCTest runner (runner/): rotation and multi-finger gestures. Built
# with xcodebuild, so cached by its sources' hash under bin/.sim-runner.
cache="$root/bin/.sim-runner"
# Its sources, how it's built (this script) and the Xcode building it.
hash="$( (cd "$here/runner" && find . -type f -not -name '.*' | LC_ALL=C sort | xargs shasum; shasum <"$here/build.sh"; xcodebuild -version 2>/dev/null) | shasum | cut -c1-16)"
if [ ! -f "$cache/$hash.ok" ]; then
  if command -v xcodegen >/dev/null; then
    rm -rf "$cache"
    mkdir -p "$cache"
    work="$(mktemp -d)"
    # Either failing only loses the runner (a warning), not the whole build.
    # Release, stripped and with source paths mapped away: the bundle carries no path from the Mac that
    # built it.
    if xcodegen generate --quiet --spec "$here/runner/project.yml" --project "$work" >"$work/build.log" 2>&1 &&
      xcodebuild -project "$work/HammockSimRunner.xcodeproj" -scheme HammockSimRunner -configuration Release \
      -destination 'generic/platform=iOS Simulator' -derivedDataPath "$work/dd" CODE_SIGNING_ALLOWED=NO \
      DEBUG_INFORMATION_FORMAT=dwarf-with-dsym DEPLOYMENT_POSTPROCESSING=YES STRIP_INSTALLED_PRODUCT=YES STRIP_STYLE=non-global \
      OTHER_CFLAGS="-ffile-prefix-map=$here/runner=runner" build-for-testing -quiet >"$work/build.log" 2>&1; then
      products="$work/dd/Build/Products"
      find "$products" -name "*.dSYM" -prune -exec rm -rf {} +
      # Xcode's runner app is Apple's (its XCTRunner, with its Info.plist filled in): not ours to ship. The
      # simulator host makes it again at first use from the Xcode on the Mac it runs on (host.m,
      # prepareRunner). Only its PlugIns, our test bundle, ship, in X-Runner.plugins: a folder named .app
      # with no app in it would fail the Mac app's code signing.
      for runnerApp in "$products"/*/*-Runner.app; do
        mv "$runnerApp/PlugIns" "${runnerApp%.app}.plugins"
        rm -rf "$runnerApp"
      done
      # Code coverage's list of source files is the only absolute path in the xctestrun.
      # The test never ends, so XCTest's default, recording the screen until it does, fills the simulator's
      # disk (gigabytes an hour, and a second copy once it stops). No recording, no screenshots, nothing kept.
      for f in "$products"/*.xctestrun; do
        plutil -remove CodeCoverageBuildableInfos "$f"
        t=TestConfigurations.0.TestTargets.0
        plutil -replace "$t.PreferredScreenCaptureFormat" -string screenshots "$f"
        plutil -replace "$t.SystemAttachmentLifetime" -string keepNever "$f"
        plutil -replace "$t.UserAttachmentLifetime" -string keepNever "$f"
      done
      mkdir -p "$cache/products"
      cp -R "$products/." "$cache/products/"
      touch "$cache/$hash.ok"
    else
      tail -20 "$work/build.log" >&2
      echo "warning: the simulator runner didn't build; no rotation or pinch in simulator panes" >&2
    fi
    rm -rf "$work"
  else
    echo "warning: xcodegen not found; no rotation or pinch in simulator panes (brew install xcodegen)" >&2
  fi
fi
if [ -f "$cache/$hash.ok" ]; then
  mkdir -p "$app/Contents/Resources"
  cp -R "$cache/products" "$app/Contents/Resources/runner"
fi

# scrcpy's server (https://github.com/Genymobile/scrcpy, Apache-2.0), for
# Android devices in Device panes (internal/androiddevice): pushed to the
# device to stream its screen and take input. A pinned release, checked
# against its checksum, cached under bin/.scrcpy. Its protocol changes with
# each release: bump androiddevice.ScrcpyVersion with it.
scrcpy_version="5.0.1"
scrcpy_sha256="764eb6f79811d5211fe9df341120882ba9994c7a61b897d7bf3fb662e53bc536"
scrcpy="$root/bin/.scrcpy/scrcpy-server-v$scrcpy_version"
if [ ! -f "$scrcpy" ] || [ "$(shasum -a 256 "$scrcpy" | cut -d' ' -f1)" != "$scrcpy_sha256" ]; then
  mkdir -p "$root/bin/.scrcpy"
  rm -f "$scrcpy"
  if curl -fsSL --retry 3 -o "$scrcpy.download" \
    "https://github.com/Genymobile/scrcpy/releases/download/v$scrcpy_version/scrcpy-server-v$scrcpy_version" &&
    [ "$(shasum -a 256 "$scrcpy.download" | cut -d' ' -f1)" = "$scrcpy_sha256" ]; then
    mv "$scrcpy.download" "$scrcpy"
  else
    rm -f "$scrcpy.download"
    echo "warning: scrcpy's server didn't download (or didn't match its checksum); Android devices show screenshots, not live" >&2
  fi
fi
if [ -f "$scrcpy" ]; then
  cp "$scrcpy" "$app/Contents/Resources/"
fi

# Hammock Helper for real iPhones and iPads (Device panes): its sources and
# a project made from them, built on the Mac it runs on with its owner's
# own team (runner/prepare-device.sh, internal/iosdevice/setup.go), as a
# UI-test runner must be signed for the device it runs on.
helper="$app/Contents/Resources/device-helper"
if command -v xcodegen >/dev/null; then
  mkdir -p "$helper"
  cp -R "$here/runner/App" "$here/runner/Tests" "$here/runner/project.yml" "$here/runner/prepare-device.sh" "$helper/"
  if ! xcodegen generate --quiet --spec "$helper/project.yml" --project "$helper" >/dev/null 2>&1; then
    rm -rf "$helper"
    echo "warning: Hammock Helper's project didn't generate; Device panes can show iPhones but not control them" >&2
  fi
else
  echo "warning: xcodegen not found; Device panes can show iPhones but not control them (brew install xcodegen)" >&2
fi
echo "$app"
