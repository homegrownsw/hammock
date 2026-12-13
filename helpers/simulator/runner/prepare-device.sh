#!/usr/bin/env bash
# Builds Hammock Helper for real iPhones and iPads, signed by the person's own
# Apple developer team (a UI-test runner must be development-signed for the
# device it runs on, so it can't ship signed), and makes it the test
# runner's host: one app on the device, no XCTRunner beside it (App/main.m).
#
#   prepare-device.sh TEAM_ID OUT_DIR [BUNDLE_PREFIX] [iOS|tvOS] [UDID]
#
# TEAM_ID is a team in Xcode's accounts (Xcode ▸ Settings ▸ Accounts); a
# free Personal Team works, its profiles lasting 7 days. Automatic signing
# registers the device and makes the profile (-allowProvisioningUpdates). OUT_DIR
# gets the products and one .xctestrun, ready for
#   xcodebuild test-without-building -xctestrun OUT_DIR/*.xctestrun -destination id=UDID
# with TEST_RUNNER_HMK_DEVICE_RUNNER_{PORT,TOKEN} set (Tests/Runner.m).
# BUNDLE_PREFIX defaults to one of the team's own (an App ID belongs to one
# team): hammock.helper.<team id>.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
team="${1:?usage: prepare-device.sh TEAM_ID OUT_DIR [BUNDLE_PREFIX] [iOS|tvOS] [UDID]}"
out="${2:?usage: prepare-device.sh TEAM_ID OUT_DIR [BUNDLE_PREFIX] [iOS|tvOS] [UDID]}"
default="hammock.helper.$(tr 'A-Z' 'a-z' <<<"$team")"
prefix="${3:-$default}"
# iOS (iPhones and iPads) or tvOS (an Apple TV: project.yml's HammockTV targets).
platform="${4:-iOS}"
if [ "$platform" = tvOS ]; then
  scheme=HammockTVRunner sdk=appletvos host=tvhost
else
  scheme=HammockSimRunner sdk=iphoneos host=host
fi
# Built for the device itself (UDID, when given), Xcode registers it with the
# team and its profile includes it: built for any device, only those already
# registered, or connected by cable, would be.
dest="generic/platform=$platform"
[ -n "${5:-}" ] && dest="platform=$platform,id=$5"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
# The app carries the project ready made (helpers/simulator/build.sh), as
# people needn't have xcodegen; it's built in a copy, as the app's own files
# can't change. From the repository, it's generated.
if [ -d "$here/HammockSimRunner.xcodeproj" ]; then
  cp -R "$here/." "$work/src"
  project="$work/src/HammockSimRunner.xcodeproj"
else
  xcodegen generate --quiet --spec "$here/project.yml" --project "$work"
  project="$work/HammockSimRunner.xcodeproj"
fi
build() {
  xcodebuild -project "$project" -scheme "$scheme" -configuration Release \
    -destination "$dest" -derivedDataPath "$work/dd" -allowProvisioningUpdates -allowProvisioningDeviceRegistration \
    CODE_SIGN_STYLE=Automatic DEVELOPMENT_TEAM="$team" CODE_SIGN_IDENTITY="Apple Development" CODE_SIGNING_REQUIRED=YES \
    HMK_BUNDLE_PREFIX="$prefix" build-for-testing -quiet >"$work/build.log" 2>&1
}
# The first build for a platform has Xcode make the team's profile for it,
# and it can name the profile's file before writing it ("Build input file
# cannot be found: …/Provisioning Profiles/…"): the second build finds it.
if ! build && ! { grep -q 'cannot be found: .*Provisioning Profiles' "$work/build.log" && build; }; then
  grep -E 'error:' "$work/build.log" | sort -u >&2 || tail -20 "$work/build.log" >&2
  exit 1
fi

products="$work/dd/Build/Products"
helper="$products/Release-$sdk/HammockSimRunnerHost.app"
runner="$products/Release-$sdk/HammockSimRunner-Runner.app"

# The test bundle moves from Apple's runner app into the helper's PlugIns
# (it's signed already), and the helper is signed again around it, with the
# certificate its profile names and the entitlements Xcode gave it.
mkdir -p "$helper/PlugIns"
mv "$runner/PlugIns/HammockSimRunner.xctest" "$helper/PlugIns/"
codesign -d --entitlements :- "$helper" >"$work/entitlements.plist" 2>/dev/null
security cms -D -i "$helper/embedded.mobileprovision" >"$work/profile.plist"
identities="$(security find-identity -v -p codesigning)"
cert=""
for i in $(seq 0 20); do
  /usr/libexec/PlistBuddy -c "Print :DeveloperCertificates:$i" "$work/profile.plist" >"$work/cert.der" 2>/dev/null || break
  sha="$(openssl x509 -inform der -in "$work/cert.der" -noout -fingerprint -sha1 | sed 's/.*=//; s/://g')"
  if grep -q "$sha" <<<"$identities"; then cert="$sha"; break; fi
done
if [ -z "$cert" ]; then
  echo "no signing certificate in the keychain matches Hammock Helper's profile" >&2
  exit 1
fi
codesign -f -s "$cert" --entitlements "$work/entitlements.plist" --generate-entitlement-der "$helper" 2>/dev/null
rm -rf "$runner"

# The xctestrun: the helper hosts the tests, and is the only product to
# install. DSTROOTPath would have the device install the products as a
# "root", which only Apple's internal builds of iOS allow.
xctestrun="$(ls "$products"/*.xctestrun)"
pb() { /usr/libexec/PlistBuddy -c "$1" "$xctestrun"; }
t=":TestConfigurations:0:TestTargets:0"
pb "Set $t:TestHostPath __TESTROOT__/Release-$sdk/HammockSimRunnerHost.app"
pb "Set $t:TestHostBundleIdentifier $prefix.simrunner.$host"
pb "Delete $t:DependentProductPaths"
pb "Add $t:DependentProductPaths array"
pb "Add $t:DependentProductPaths:0 string __TESTROOT__/Release-$sdk/HammockSimRunnerHost.app"
pb "Delete $t:DSTROOTPath" 2>/dev/null || true
pb "Delete $t:CodeCoverageBuildableInfos" 2>/dev/null || true
# The test never ends, so XCTest's default, recording the screen until it does, would fill the disk. No
# recording, no screenshots, nothing kept.
pb "Set $t:PreferredScreenCaptureFormat screenshots"
pb "Set $t:SystemAttachmentLifetime keepNever"
pb "Set $t:UserAttachmentLifetime keepNever"

rm -rf "$out"
mkdir -p "$out"
find "$products" -name '*.dSYM' -prune -exec rm -rf {} +
cp -R "$products/." "$out/"
echo "$out"
