#!/usr/bin/env bash
# Draws Hammock Helper's icon (App/Assets.xcassets) from background.svg (the
# phone and the tap) and the Hammock mark. Needs rsvg-convert and ImageMagick.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../../../.." && pwd)"
work="$(mktemp -d)"
rsvg-convert "$here/background.svg" -o "$work/base.png"
magick "$root/apple/iOS/Hammock/AppIcon.icon/Assets/mark.png" -resize 470x470 "$work/mark.png"
magick "$work/base.png" "$work/mark.png" -geometry +277+235 -composite -alpha off "$work/icon.png"
cp "$work/icon.png" "$here/../App/Assets.xcassets/AppIcon.appiconset/icon.png"
cp "$work/icon.png" "$here/../App/Assets.xcassets/Mark.imageset/icon.png"
rm -rf "$work"
