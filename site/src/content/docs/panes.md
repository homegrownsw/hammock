---
title: Browsers, simulators, devices, logs, editors, diffs and files
description: The panes that aren't terminals, how to open them from the app, from hmk and by agents, and how to turn each off.
---

Besides terminals, a pane can hold a web page, an iOS simulator, your own iPhone, a log, a file to edit, a git diff or a folder's files. They sit in your splits and tabs, and keep running, like any [other pane](/hammock/docs/workspace/).

Open them from the File and Pane menus, the toolbar's **+** and split buttons, the [command palette](/hammock/docs/workspace/#the-command-palette) (⌘K), with [`hmk`](/hammock/docs/cli/) (most commands open beside the pane you run them in), or let agents open them with Hammock's [MCP tools](/hammock/docs/agents/mcp/) (tool names below link to the [MCP reference](/hammock/docs/reference/mcp/)).

To show one in place of a pane you have, click the pane's name and choose from **Show**. Hammock asks first unless nothing can be lost: a running agent, a program still running, a page, unsaved edits or the last view of a simulator.

## Turning a kind of pane off

To leave one out of Hammock's menus and agents' tools, turn it off in Settings ▸ Tools, or in the config file:

```ini
browser-enabled = false
simulator-enabled = false
editor-enabled = false
diff-enabled = false
files-enabled = false
log-enabled = false
```

Settings ▸ Tools also has Show what agents do in browsers and simulators (`agent-presence`), which shows an agent's cursor while it acts in one.

## Browser

A browser pane is a real Chromium page. Each Group has its own browser logins and cookies, shared by its browser panes and kept when you quit, so an agent in one Group sees only that Group's. A browser tab moved to another Group reloads with that Group's logins. A closed Group's are deleted once it can no longer be reopened.

Open one with File ▸ New Browser Tab (⇧⌘B) or Pane ▸ Split Right with Browser (⌥⌘B). In a terminal, ⇧⌘-click a link to open it in a browser pane beside it; to make that the default for a plain ⌘-click, change Settings ▸ General ▸ Links ▸ Clicked links open in (`link-open`).

```sh
hmk browser http://localhost:3000 --split "$HMK_PANE_ID"
hmk show coverage/index.html     # a file, image, PDF or URL beside this pane; again reloads it
```

⌘L (Pane ▸ **Open Location…**) goes to the address bar. As you type in it, pages this Group's browser panes have visited appear under it, and the first one that starts with what you typed fills in: press Return to go there, or keep typing. ↑ and ↓ pick a suggestion.

Pane ▸ **Clear Browsing Data…** clears the Group's history, cookies and site data, or cached files (`hmk browser clear-data`); clearing cookies signs you out of websites in that Group.

Pane ▸ Back (⌘←), Forward (⌘→) and Reload Page (⌘R) navigate the focused page; a text field on the page keeps ⌘← and ⌘→. Pane ▸ Show DevTools (⌥⌘I) opens Chromium's DevTools beside the page, and Pane ▸ **Open in Default Browser** and **Copy Address** take the page elsewhere. Links a page opens in a new tab go to your default browser unless you set Settings ▸ Browser ▸ Links that open a new tab (`browser-new-tab = hammock`); links to other apps (`mailto:` and so on) ask first.

**Extensions** work in every Group's browser panes, each with that Group's logins. To add one, click **Add to Chrome** on its [Chrome Web Store](https://chromewebstore.google.com) page in a browser pane, or paste its link in Settings ▸ Browser ▸ Extensions, which also adds an unpacked extension's folder, and turns each off (it stays installed) or removes it. The pane's puzzle-piece button (Pane ▸ **Show Extensions**) opens their menu, and each one's popup from there; pin one in that menu to keep its button on the pane's toolbar, in that Group. Adding, removing or turning one on or off reloads every page. Web Store extensions update themselves once a day, taking effect when the browser next starts.

```sh
hmk browser extension add https://chromewebstore.google.com/detail/1password/aeblfdkhhhdcdjpifhhbdiojplfjncoa
hmk browser extension ls
```

A password manager's extension that talks to its Mac app (1Password, Bitwarden) needs that app to trust Hammock's browser: in 1Password, add **Hammock Browser** under Settings ▸ Browser ▸ Add Browser. 1Password only trusts it while Hammock is in your Applications folder. Agents can't open an extension's popup or its pages.

A page that asks for your camera, microphone or location gets Chrome's own prompt, over the page. Asked while an agent or another of your devices is using the page, it's refused.

**Agents** open pages with [`browser_open`](/hammock/docs/reference/mcp/#browser_open), read them with [`browser_snapshot`](/hammock/docs/reference/mcp/#browser_snapshot), act on them, attach files the agent can read to a page's uploads with [`browser_upload`](/hammock/docs/reference/mcp/#browser_upload) (each file listed in [Settings ▸ Activity](/hammock/docs/remote/#activity)), and use [`show_output`](/hammock/docs/reference/mcp/#show_output) to show you a report.

## Simulator

A simulator pane shows an iPhone, iPad or Apple TV simulator, or an Android emulator, in your layout. It needs Xcode (or the Android SDK) and at least one simulator (or AVD) installed. Open one from the toolbar's **+** ▸ Simulator Tab or Pane ▸ Split Right with Simulator:

```sh
hmk sim list
hmk sim "iPhone 17 Pro" --split "$HMK_PANE_ID"
```

Click to tap, drag to swipe, and type with your keyboard. To pinch, pinch on your trackpad, or hold ⌥ to show two fingers and drag (⇧⌥ moves both). The Pane menu has Home, Lock, rotation, the software keyboard and screenshots. To move text between your Mac and the device, Send Clipboard to Device (⇧⌘V) puts your clipboard on the device, ready to paste there, and Copy Device Clipboard (⇧⌘C) brings the device's back; both are buttons in the pane's header too. Simulators Hammock booted shut down a minute after their last pane closes, once nothing else uses them (Simulator.app, or `xcodebuild` testing on one), unless you turn off Settings ▸ General ▸ Shut down simulators when their last pane closes.

An **Apple TV** has no touch screen: drive it with the Siri Remote beside it, which Pane ▸ Show Remote (⌃⌘R) hides and shows. With the pane focused, the arrow keys are the clickpad, Return is Select, Escape is Back and Space is Play/Pause, sent as the remote sends them; other keys type. Hold a button for a long press. The Pane menu also has the remote's Play/Pause, volume, Mute and Siri.

An **Android emulator** opens the same way: your Android Virtual Devices are listed under Android and Android TV (`hmk sim avd:Pixel_9`). Hammock boots the AVD with no window, or shows its emulator if one is already running with `-grpc-use-token`. One running in Android Studio can't be driven from Hammock: its pane offers Restart in Hammock, which stops it in Studio and boots it here. If the emulator stops, its pane offers Start in Hammock. Hammock finds AVDs in `~/.android/avd` (or `$ANDROID_AVD_HOME`) and `~/.local/share/android/avd`, and the Android SDK where Android Studio puts it, or set `android-sdk` in the config file. The header has Back, Home and Recents, and Escape is Back. An Android TV has a remote beside it, driven like an Apple TV's.

**Agents** open one with [`sim_open`](/hammock/docs/reference/mcp/#sim_open), then look, tap, type, and install, launch and debug apps, and drive an Apple TV or Android TV with [`sim_remote`](/hammock/docs/reference/mcp/#sim_remote).

## Device

A device pane shows your own iPhone, iPad, Apple TV or Android device, connected to this Mac by cable or on the same Wi-Fi, and lets you and your agents use it. An Apple device needs Xcode, and the device paired with this Mac (connect it by cable, unlock it and tap Trust) with Developer Mode on (Settings ▸ Privacy & Security ▸ Developer Mode). Open one from the toolbar's **+** ▸ Device Tab or Pane ▸ Split Right with Device:

```sh
hmk device list
hmk device open "Sam's iPhone" --split "$HMK_PANE_ID"
```

By cable the screen is live; over Wi-Fi it updates a few times a second. To touch and type on it, Hammock puts **Hammock Helper** on the device: the first time, Xcode builds it and signs it with your Apple developer team (a free Personal Team works, signed again each week), and the pane asks which team if you have several. When it starts, the device may ask for its passcode to allow UI Automation. Click to tap, drag to swipe, and type with your keyboard; a drag plays on the device when you let go. The header has Home and Lock. An **Apple TV** shows over your network and has its Siri Remote beside it, as a simulator's does. Hammock never erases, restarts or shuts down a device.

An **Android** phone, tablet or TV needs adb (Android Studio's, or `brew install android-platform-tools`) and USB debugging on (Settings ▸ Developer options): connect it by cable and allow this Mac when it asks. For Wi-Fi, turn on Wireless debugging and pair it with `adb pair`, or `adb connect` to it. Its screen is live either way, and touches play as you make them; an Android TV has its remote beside it.

**Agents** can't see your devices until you let them: turn on **Agents Can Ask to Use This Device** in the pane's More menu. Then an agent that wants one asks you first, even to take a screenshot, and you choose how long it may use it: 15 minutes, an hour or 4 hours (`device-grant-times`). An agent on another of your linked Macs can ask too: the request names that Mac. While it does, the pane says which agent and how long is left, with **End** to stop it. Devices in use are listed in the Window menu, and Settings ▸ Your Devices lists all your devices with their agent switches. When the time's up, or its pane or the device's closes, it has to ask again. Deleting an app asks you every time. Agents use the [`device_` tools](/hammock/docs/reference/mcp/#device_list), not the simulator's. People you share a Group with never reach your devices.

## Design notes

To show an agent what you mean on a page or a simulator's screen, pin notes on it. Pane ▸ **Pin Notes** (⇧⌘P), or the pin button in a browser's address bar or a simulator's header, turns pinning on: click to drop a numbered pin and write what should change there. On a page, the element under the pointer is outlined as you move. Click a pin to change its note or delete it, and right-click a page for **Add Note Here**. Esc stops pinning; the pins stay until you send or clear them (Pane ▸ **Send Notes** and **Clear Notes**).

**Send to** in the bar along the bottom sends every pin to one agent as a single message: a screenshot with the pins drawn on it, and each note with what's under its pin (a page's element, with its selector, HTML and styles, or an app's accessibility element). If the screen changed between pins, the agent gets a screenshot of each. The notes go to the agent that opened the pane, else the Group's most recently active one; pick another from the button's menu. While that agent is waiting on you, they're held for it until it isn't.

## Log

A log pane follows a file, this Mac's unified log, a simulator's log, an Android device's logcat or a command's output, and splits it into entries you can filter by text, `/regex/`, level, process or tag. Open one with File ▸ New Log Tab… (⌥⌘L), or Pane ▸ Show Simulator Log beside a simulator (an emulator's is its logcat). Pane ▸ Toggle Log View (⇧⌘A) shows the raw output.

```sh
hmk log file ./server.log
hmk log macos --process MyApp --level debug
hmk log -- pnpm dev
```

**Agents** open one with [`log_open`](/hammock/docs/reference/mcp/#log_open) and read it, filtered, with [`log_read`](/hammock/docs/reference/mcp/#log_read).

## Editor

An editor pane shows a text file, with syntax highlighting, find and go to line. Hammock keeps its buffer, so unsaved edits survive closing the app, and you can edit the same file from your Mac, your phone or [the TUI](/hammock/docs/tui/#editor-panes).

Open one with File ▸ New Editor Tab… (⌥⌘E), Pane ▸ Split Right with Editor… (⌃⌘E) or Quick Open… (⌘P), which ask which file, or New Empty File (⌘N) for an untitled one; or with File ▸ Open File… (⌘O):

```sh
hmk edit src/main.go:42-60       # beside this pane, lines 42 to 60 selected
```

When a program changes the file on disk, the pane reloads it, or offers to if you have unsaved edits. When the file is renamed or moved, in the Finder or by git or an agent, the pane follows it; moved to the Trash, it shows as missing. File ▸ Rename… renames it from the pane, unsaved edits and all, and Reveal in Finder shows it there. Settings ▸ Editor sets wrapping, line numbers, indentation, the font and **Vim keys**; a file's `.editorconfig` wins over them. All the keys are in the [config reference](/hammock/docs/reference/config/#editor-panes).

### Markdown preview

A Markdown file can be read rendered: the buttons in the pane's header switch between its source, the source with the preview beside it, and the preview alone (View ▸ Show Preview, ⇧⌘V). The preview follows your edits, and an agent's changes to the file, as they happen, and Find (⌘F) searches it. Tick a task's checkbox to tick it in the file; a link to another file opens it beside. In a Group shared with you to view, the view you pick is yours alone. On a phone, Show Preview is in the pane's menu; the TUI shows the source.

```sh
hmk edit docs/plan.md --view preview
```

**Obsidian notes** render as Obsidian shows them: `[[links]]` to notes anywhere in the vault (the nearest folder above the note with `.obsidian` in it, else the note's own folder), headings and `^blocks`; `![[embeds]]` of images, sized with `|300` or `|300x200`, and of other notes, whole or one section, in a box linking to them; callouts (`> [!tip]`, folded with `-` or `+`), `==highlights==`, `#tags`, and `%%comments%%` hidden. A link to a note that doesn't exist shows dimmer. Tasks in an embedded note are ticked in that note, not here.

**Agents** use [`editor_open`](/hammock/docs/reference/mcp/#editor_open) to show you code with the lines selected, or a Markdown file rendered, and [`editor_read`](/hammock/docs/reference/mcp/#editor_read) to see what you've selected, so you can ask about "the lines I've selected".

## Diff

A diff pane shows a git diff like a pull request's Files Changed, and lets you add comments to send to an agent.

View ▸ Review Changes (⌥⌘R) shows what a pull request from this branch would, uncommitted changes included. File ▸ New Diff Tab… compares a branch, uncommitted changes, a commit or a range (in the TUI, the palette's New Diff Tab… and Split Right with Diff…, with commits picked from a list):

```sh
hmk diff                           # this branch against its base
hmk diff main...feature --split    # a range, side by side
```

Layout, whitespace and wrapping are in the pane's settings button; a change there is kept for the next diff too (Settings ▸ Editor has them as well).

When what the diff compares moves on (you or an agent edit, commit or amend), the pane offers to refresh. A commit or range given by name (`HEAD`, `main..HEAD`) follows the name; one given by its id stays put. In a repository [jj](https://jj-vcs.github.io/jj/) shares with git, a commit follows its change as jj rewrites it, and revisions can be given as jj writes them (`@-`, a change id).

### Reviewing an agent's work

Comment on lines as you would on a pull request: ⌘Return sends a comment to the agent and ⌥⌘Return adds it to send later (hold ⌘ to see them on the buttons), or the other way round with Settings ▸ Editor ▸ ⌘Return in a comment. When you send them, your comments go to the agent that opened the diff, or another in the Group that you pick. The agent answers in the threads and marks each addressed; only you resolve one. Close the diff with threads open and they come back when you open it again.

**Finish Review** (q), in the bar once an agent is waiting on the diff or you've commented, is how you tell the agent you're done: pick Approve, Request Changes or Comment, add a summary if you like, and it goes to the agent with any comments not yet sent, then the diff closes. A comment on its own is only ever about its lines; only finishing speaks for the whole diff. Closing a diff with comments not yet sent asks whether to finish first.

Tick **Viewed** on a file's header (Space) to fold it away and move on to the next; the bar counts how many you've viewed. A file that changes after you've viewed it is unticked, so you look at it again.

### The keyboard

A diff pane works from the keyboard, with keys like revdiff's and GitHub's: j and k (or the arrows) move line by line, n and p from file to file, ] and [ from change to change, and Return comments on the line. Tab moves between the file list and the diff. Press ? (or the keyboard button in the pane's bar) to see them all. e opens the file at the cursor in your editor and, once you close it, refreshes the diff where you were: a Hammock editor pane unless you pick another in Settings ▸ Editor (VS Code, Zed, your shell's $EDITOR in a pane beside the diff, or a command of your own). The Diff submenu of the View menu has the same commands, to give shortcuts of your own in Settings ▸ Keyboard.

**Agents** open a diff with [`diff_open`](/hammock/docs/reference/mcp/#diff_open) and read your comments with [`review_threads`](/hammock/docs/reference/mcp/#review_threads). An agent without the MCP tools uses `hmk review` from its shell.

## Files

A files pane shows a folder's files as a tree, like an editor's file explorer. It starts at the Group's folder, and follows it to another project; folders you open stay open, on every device and after a restart. It refreshes as files change, and colours them by their git status, with files git ignores dimmed.

Open one with Pane ▸ Split Left with Files (⇧⌘E) or File ▸ New Files Tab. Pane ▸ Reveal in Files shows the focused editor's file in it.

```sh
hmk files                          # on this pane's left, the Group's folder
hmk files --reveal src/main.go     # show a file in this tab's files pane
```

Double-click a file to open it: text in an editor beside the tree (the next file you open replaces it), web pages, images and PDFs in a browser pane, anything else in its own app. Right-click for Open In, Open Terminal Here, Reveal in Finder and Copy Path, and to rename (F2), create, duplicate or move files to the Trash (⌘⌫); ⌘Z undoes the last of those. Drag files onto a folder to move them (⌥ copies), onto a terminal to type their paths, onto an editor to open one there, or out to the Finder; files dragged in from the Finder are copied (⌘ moves them). Press Space to see the selection in Quick Look. Type to filter the folders that are open. On the Mac, click the folder's path in the pane's header to go to a folder it's in, and press ⇧⌘. to show hidden files; on the iPhone and Android, the bar above the tree goes up a folder, back to the Group's folder, and shows hidden files.

**Agents** show you a file in one with [`files_open`](/hammock/docs/reference/mcp/#files_open).

