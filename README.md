<p align="center">
  <img src="marketing/banner.png" alt="Hammock: terminals, coding agents, browsers and simulators, always on" width="100%">
</p>

<p align="center">
  <a href="https://homegrownsw.com/hammock/"><b>Website</b></a> ·
  <a href="https://homegrownsw.com/hammock/download"><b>Download for Mac</b></a> ·
  <a href="https://homegrownsw.com/hammock/docs/install/iphone/"><b>iPhone app</b></a> ·
  <a href="https://homegrownsw.com/hammock/docs/"><b>Documentation</b></a> ·
  <a href="https://homegrownsw.com/hammock/docs/whats-new/">What's new</a>
</p>

<p align="center">
  <a href="https://github.com/homegrownsw/hammock/releases/latest"><img src="https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fhomegrownsw.com%2Fhammock%2Fandroid.json&query=%24.version&label=version&color=3fb88a" alt="Latest version"></a>
  <a href="https://testflight.apple.com/join/sxdESS64"><img src="https://img.shields.io/badge/iPhone-TestFlight-0a84ff" alt="iPhone app on TestFlight"></a>
  <a href="https://homegrownsw.com/hammock/docs/install/android/"><img src="https://img.shields.io/badge/Android-APK-3ddc84" alt="Android app as an APK"></a>
  <a href="https://homegrownsw.com/hammock/docs/install/mac/"><img src="https://img.shields.io/badge/macOS-26%2B-555" alt="macOS 26 or later"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/homegrownsw/hammock?color=555" alt="MIT licence"></a>
</p>

# Hammock

Hammock is a fast, native Mac terminal that never loses your work. A daemon owns your shells, coding agents,
browsers and simulators, organised into Groups, tabs and panes, so they keep running whatever happens to the
window: a terminal multiplexer, like tmux or Zellij, as a native app. The Mac, iPhone and Android apps, a TUI and
the `hmk` CLI all show the same workspace, and agents can drive it too, through MCP.

Free and open source, with no account and no telemetry ([privacy](https://homegrownsw.com/hammock/privacy/)).

<p align="center">
  <img src="marketing/demo.gif" alt="Hammock on the Mac: a shell running tests, a browser and a dev server split beside it, Groups collapsing, an agent asking a question and the command palette" width="100%">
</p>

<p align="center">
  <img src="marketing/phone.png" alt="Hammock on iPhone: agents that need you and what they've finished, a permission prompt from Claude Code, and a terminal with the keyboard's extra keys" width="100%">
</p>

| | |
|---|---|
| 🟢 **Always on** | Every pane lives in its own process: quit the app, update it or crash it, and your terminals and agents keep running. After a reboot, agents resume their sessions. |
| 🟡 **An agent cockpit** | See at a glance which agent is working, which needs you and which has finished, across every Group. |
| 🟠 **Finds you** | A notification on the Mac you're using, or on your phone when you're away from it. Answer from there. |
| 🟤 **In your pocket** | The iPhone and Android apps show your whole workspace, live: read an agent's conversation, answer it, or type in any terminal. Apple Watch, Live Activities and a widget too. |
| 🔴 **More than terminals** | Chromium browser, iOS Simulator, real device, log, editor, files and diff panes, side by side with your shells. |
| 🟣 **Agents drive it too** | Through `hmk mcp`, agents open panes, run dev servers, check pages and tap through simulators, inside their own Group. |
| ⚪ **Automations** | Run an agent or a command on a schedule, or when something happens: CI fails, someone reviews your pull request, a release goes out. |
| ⚫ **Your Mac's screen, anywhere** | See and control your Mac's whole screen from your phone or another Mac, for the prompt or app no terminal can reach. |
| 🔵 **Native, and quick** | SwiftUI on the Mac and iPhone, terminals built on libghostty, plus a TUI and the `hmk` CLI. |

## Project status

Hammock is in rapid development. New versions come out often, and features, settings and `hmk` commands can change
between them. Panes live in their own processes, so a crash or an update doesn't end your shells and agents. Bug
reports are welcome (below).

## Install

- **Mac:** [download Hammock](https://homegrownsw.com/hammock/download) (macOS 26 or later), open it and drag Hammock
  to Applications, or `brew install --cask homegrownsw/tap/hammock`. It updates itself. Like other terminals, it
  works best with Full Disk Access (System Settings ▸ Privacy & Security): without it, macOS can quietly stop
  programs in your panes from reading your files and other apps' data. Everything you run in Hammock gets it too,
  agents included. Setup offers it, and Settings ▸ General shows whether it's on.
- **iPhone:** in beta on TestFlight. Pair it with your Mac from Hammock ▸ Settings ▸ Your Devices.
- **Android:** an APK from GitHub Releases. See [Install on Android](https://homegrownsw.com/hammock/docs/install/android/).
- **Linux and Unraid:** the daemon, `hmk` and the TUI, so sessions can live on a server your Mac links to. See
  [Install on Linux](https://homegrownsw.com/hammock/docs/install/linux/).

## Use

- **Mac app:** it starts its daemon if none is running; Settings ▸ General ▸ *Start the server at login* makes that permanent.
- **TUI:** `hmk tui`: a sidebar of Groups and tabs, and split panes, with a Ctrl-B prefix (`c` tab, `%`/`"` split, `o` pane, `n`/`p` tab, `x` close, `q` quit).
- **CLI:** `hmk ls`, `hmk group new NAME`, `hmk tab new GROUP -- CMD`, `hmk split PANE`, `hmk attach PANE`, `hmk send/read PANE`, `hmk audit`. `hmk help` lists the rest.
- **Agents:** their status is detected automatically; for precise states install hooks with `hmk hooks install` (it backs up and merges your Claude Code and Codex config).
- **MCP:** add `hmk mcp` as an MCP server so your agents can open, watch and drive panes (they read your Groups and fully control the panes they open; typing into, closing or scripting other panes asks you first, and pairing, sharing, linking and the like are yours alone). The scope is a guardrail, not a sandbox: for a real boundary, use your agent harness's own sandbox.

State lives in `~/Library/Application Support/Hammock` (override with `HMK_DIR`), and settings in
`~/.config/hammock/config`.

## Build from source

Requirements: macOS 26 and Xcode 27.2 (Swift 6; the project is Xcode's JSON format), Go 1.27+, `zig` 0.17 (for
libghostty-vt), `just`, `uv` only for the DMG (`just share`, `just dmg`), and `protoc` with `protoc-gen-go` and
`protoc-gen-swift` only to regenerate protocol code.

```sh
just build          # Go binaries → bin/ (hmkd, hmk, pane-holder); builds libghostty-vt the first
                    # time, into a cache every checkout and worktree shares
just mac-dev        # dist/Hammock β.app: a development copy, with its own state, beside an installed Hammock
just beta           # build β and (re)start it
just test           # Go tests; just swift-test for the Swift tests, just android-test for Android's
just bench          # latency and throughput benchmarks
just linux          # Linux tarballs (amd64 and arm64); just unraid for the Unraid plugin
```

**Signing.** Put the name of a code-signing identity from your keychain (an Apple Development certificate will
do) in `.signing-identity`, which git ignores. Without one, builds are signed ad hoc: they run, but macOS forgets
their privacy grants (Accessibility, Screen Recording) at every rebuild.

**On an iPhone.** `HMK_TEAM=<your team id> just ios-device <device udid>` builds, signs and installs it. Signed by
your own team, the app needs bundle ids of your own too (`apple/iOS/Config/*.xcconfig`). Notifications on the
iPhone go through Hammock's push relay, which only reaches the official app: a build of your own needs its own
relay ([relay/push](relay/push), a Cloudflare Worker, with your APNs key), passed to the build as
`HMK_PUSH_RELAY`.

**Working on Hammock**, by hand or with a coding agent: [AGENTS.md](AGENTS.md) has how it fits together, how to
test without touching your installed copy, and what a new feature needs. Every change to the apps comes with a
release note ([release-notes/README.md](release-notes/README.md)).

## Feedback and contributing

Bugs and ideas are welcome as [GitHub issues](https://github.com/homegrownsw/hammock/issues). To report a security
problem, don't open an issue: see [SECURITY.md](SECURITY.md).

Pull requests are welcome when they're small: bug fixes and small improvements. For anything bigger, open an
issue first. [CONTRIBUTING.md](CONTRIBUTING.md) says how.

## Docs

Using Hammock: **[the documentation](https://homegrownsw.com/hammock/docs/)** (installing, configuration, agents,
the iPhone app, and a full reference for the config file, keyboard shortcuts, `hmk` and the MCP tools), made from
[site/](site/README.md). For working on Hammock:

- [Product spec](docs/product-spec.md) · [Technical spec](docs/tech-spec.md) · [Build plan](docs/build-plan.md)
- [UI direction](docs/design/ui-direction.md) · [Decision records](docs/adr/)
- [Benchmarks](docs/benchmarks.md) · [Linux and Unraid](docs/linux.md) · [Releases](release-notes/README.md)

## AI policy

Hammock is written almost entirely with AI coding agents (mainly Claude Code), directed by an experienced software
engineer who designs and tests each feature. I believe this has made Hammock better than it would otherwise be. If it
puts you off, that's a fair choice, and there are good alternatives out there.

## Licence

Hammock's code is under the [MIT licence](LICENSE). The Hammock name and icon aren't: a fork may use the
code, but not ship under the name or with the icon. Third-party work Hammock uses is credited in
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
