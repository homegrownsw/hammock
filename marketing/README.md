# Marketing

- `index.html`: the website, https://homegrownsw.com/hammock/. One static page, no build step; the window and
  iPhone in it are drawn in HTML and CSS, so nothing personal ever ends up in a screenshot.
- `banner.html` → `banner.png`: the banner at the top of the repo's README (also the site's link preview).
- `note-image.html`: a release note's framed screenshot, rendered by `scripts/note-image` (`just note --frame`;
  release-notes/README.md).
- `demo.gif`: the Mac app in use, under the README's introduction, recorded by `just readme-demo`
  (`scripts/readme-demo`) from β on a scratch daemon. Everything in it is made up, in `demo/`: the agents' sessions
  (`sessions/`, made into transcripts by `sessions.jq`), the shop page (`site/`), the shells' `zshrc` and the dev
  server. Change the scene in the script; check the frames for anything of yours before committing a new one.
- The themes showcase, a video and a GIF of every theme, each in dark then light, on one still screen (an agent
  asking a question beside a shell): not committed, `just themes-demo` (`scripts/themes-demo`) makes them in
  `dist/themes/`, from β on a scratch daemon with the same made-up Groups as `demo.gif`. It takes the themes from
  the app, so a new theme is in the next run.
- `dmg-background.html` → `apple/Resources/dmg-background.png` and `@2x`: the window of Hammock.dmg, the download
  (`scripts/make-dmg.sh`; `just dmg` makes one to look at).
- `appstore/`: the iPhone app's App Store listing and TestFlight test information, pushed with Fastlane (`fastlane/`,
  `scripts/`; `appstore/README.md`).


## Re-render the banner

Headless Chrome, at 2× (2560×800), with a transparent background so the corners stay rounded:

```sh
cd marketing && "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" --headless --hide-scrollbars \
  --default-background-color=00000000 --force-device-scale-factor=2 --window-size=1280,400 \
  --virtual-time-budget=8000 --allow-file-access-from-files --screenshot="$PWD/banner.png" "file://$PWD/banner.html"
```

## Re-render the DMG's background

At 1× and 2× (dmgbuild makes a Retina TIFF of the pair). Finder draws the icons and their names over it, at the
places `scripts/dmg-settings.py` gives; the pills under the names have to stay where Finder puts them, so open
the DMG after any change (`just dmg`), and on each new major macOS.

```sh
cd marketing && for s in 1 2; do out=../apple/Resources/dmg-background$([ $s = 2 ] && echo @2x).png
  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" --headless --hide-scrollbars \
    --force-device-scale-factor=$s --window-size=660,400 --virtual-time-budget=8000 \
    --screenshot="$PWD/$out" "file://$PWD/dmg-background.html"; done
```

## The GitHub repo's About

The description, website and topics on the repo's GitHub page live in `marketing/github/` (`description.txt`,
`homepage.txt`, `topics.txt`, one topic per line). Change them there and run `just github-about`, which makes
GitHub match the files exactly (a topic removed from the file is removed from GitHub). `just github-about-pull`
takes in a change someone made on the website.

## Publish the site

It lives at https://homegrownsw.com/hammock/, part of the Homegrown Software site, but everything under `/hammock/`
is this repo's: `just site` builds the page, privacy, support and the docs (`site/`) into `dist/website`, and
`just site-deploy` deploys them to Cloudflare as the `hammock-site` Worker, on the route `homegrownsw.com/hammock*`
(`website.wrangler.jsonc`; wrangler logged in to the Homegrown Software account). Every release does that itself,
from its own commit. The site repo (`homegrownsw/homegrownsw-site`) deploys everything else, as its own Worker on
`homegrownsw.com/*`; the more specific route wins. The App Review demo video is here too (`app-review-demo.mp4`).

Links on the page are relative, so it works under `/hammock/`. Its Download buttons go to `download`, which the
Worker redirects to the latest release's `Hammock.dmg` on GitHub (`_redirects`, here; it
was `Hammock.zip` until the first release with a DMG).
