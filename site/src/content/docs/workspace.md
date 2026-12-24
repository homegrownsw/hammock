---
title: Groups, tabs and panes
description: How Hammock organises your work into Groups, tabs and panes, and how to arrange, float, move and close them.
---

Everything in Hammock lives in one workspace, and the Mac app, the iPhone and Android apps, [the TUI](/hammock/docs/tui/) and the [`hmk` CLI](/hammock/docs/cli/) all show the same one.

- A **Group** is a project: a set of tabs, usually opened in one folder. Groups are listed in the sidebar.
- A **tab** holds one or more panes, split side by side or floating over each other.
- A **pane** is a terminal, an agent, or one of the [other kinds of pane](/hammock/docs/panes/): a browser, a simulator, a log, an editor or a diff.

This page uses the Mac app's default shortcuts. You can change any of them: see [Keyboard shortcuts](/hammock/docs/reference/keyboard-shortcuts/).

## Panes keep running

The Hammock Server, running in the background, owns your panes; the window is only a view of them. Quit Hammock, update it, or even crash it, and your shells, servers and agents carry on. After a restart or log-out, your Groups and tabs come back as they were: each pane starts again in its folder with its earlier output, and agents resume their sessions.

When a pane's program fails, the pane stays, with its output, and a bar along its bottom: **Run Again** (or Return) starts it again in the same pane, and an agent's pane says **Resume** and carries on its session. A program that finishes cleanly closes its pane.

## Groups

**New Group** (⌘N), or **New Group in Directory…** (⇧⌘N) for one named after a folder. **Configure Group…** (⌥⌘G) changes its name, icon and folder. ⌥⌘↓ and ⌥⌘↑ move between Groups; drag one in the sidebar to reorder it. Click a Group's header to collapse or expand it; its right-click menu also has **Collapse Others**.

Drag folders from the Finder onto the sidebar: between Groups, each makes a Group there; onto one of this Mac's Groups, each opens a tab in it. A folder that already has a Group selects that Group instead. Dropping folders on the Dock icon makes Groups too.

```sh
hmk group new api --folder ~/Developer/api
```

### Focus

To work in one Group for a while, right-click it and choose **Focus on Group** (View ▸ Focus on Group, ⌥⌘F). The sidebar then lists only that Group's tabs, under a banner with **Turn Off**; with the tabs along the top, the sidebar hides and the tab bar starts with the Group's name. ⇧⌘] and ⇧⌘[ stay in the Group, and ⌥⌘↓ and ⌥⌘↑ move Focus to the next Group. Going to another Group from a notification, Needs You or the command palette turns Focus off. To keep the other Groups out of notifications, the Dock badge and Needs You meanwhile, turn on Settings ▸ Notifications ▸ Mute other Groups while focused.

### A Group's folder

New tabs open in the Group's folder, which follows you: it's the folder you last worked in. Set it yourself with File ▸ Change Group Folder… or `hmk group folder`, and open it with File ▸ Reveal Group in Finder.

### Group icons

A Group's icon is an emoji or picture set in Configure Group… (or `hmk group icon`), or, if you haven't set one, the project's own `.hammock/icon.png` (or `.jpg`): commit one and everyone who opens the repository in Hammock sees it. Settings ▸ Appearance ▸ Group icons hides them.

## Tabs

- **New Tab** (⌘T) opens a terminal; the sidebar's **+** opens any other kind of tab.
- **New Agent Tab…** (⌃⌥⌘T, or ⌥⌘T with no default agent) starts a coding agent; your default agent's item (⌥⌘T) starts that one straight away. See [Agents](/hammock/docs/agents/overview/#starting-an-agent).
- Switch with ⌘1 to ⌘9, or ⇧⌘] and ⇧⌘[.
- **Rename Tab…** (⇧⌘R). Unnamed tabs are named after what's running in them.

Drag a tab to reorder it or move it to another Group, or use File ▸ **Move Tab Up** and **Move Tab Down** (give them shortcuts in Settings ▸ Keyboard). Right-click a tab and choose **Merge into Tab** to put its panes beside another tab's; Pane ▸ Move Pane to New Tab does the reverse.

## The sidebar

The sidebar (⌃⌘S) lists your Groups with their tabs, vertically, compactly, or with the tabs along the top (Settings ▸ Appearance ▸ Layout). A tab running an agent shows its state in its icon: [Agents](/hammock/docs/agents/overview/) explains each one. A tab in a git worktree, or on a branch with a pull request, shows that too: see [Agents in a new worktree](/hammock/docs/agents/overview/#in-a-new-worktree).

Rest the pointer on a tab to preview it: its panes, live, with its full title, its agent's state, who's in it and when it last printed anything. Click a pane in the preview to go straight to it. Turn this off with Settings ▸ Appearance ▸ Preview on hover.

**Groups** and **Sessions**, at the bottom left (View ▸ Show Groups, ⌥⌘1, and Show Sessions, ⌥⌘2), switch what the sidebar lists (or swipe sideways over it with two fingers); with the tabs along the top, their bar hides while Sessions shows. Sessions lists every tab with an agent, as your phone does: **Needs You**, **Working**, **Finished** (not yet looked at), then **Recent**, newest first. Click one to go to its agent. The switch appears once you've run an agent in a pane; Settings ▸ Appearance ▸ Groups and Sessions switch shows or hides it for good. Your computers are at the bottom right: right-click one for its menu, and with others [linked](/hammock/docs/remote/), click one to show only its Groups.

At the bottom of Groups, **Needs You** lists agents waiting on you, and **Finished** those that are done (rest the pointer on one and click its ✕, or right-click it, to dismiss it); **+N more** under a list counts the cards scrolled out of sight below it, and clicking it scrolls to them. View ▸ **Next Agent That Needs You** (⌥⌘A) goes to each waiting agent in turn, and ⌥⇧⌘A goes back. A permission request shows what the agent is asking to do, as its terminal does; when that's more than the card can show, **Review…** opens the pane in place of **Allow**. Allow answers only the request its card shows: if the agent is asking something else by then, the card shows that instead.

To come back to an agent later, right-click its tab, pane or card, or use the Pane menu:

- **Mark as Unread** (⌥⌘U) puts it back in Finished. The pane you're in stays unread until you leave it and come back. **Mark as Read** clears it without going to it.
- **Remind Me** (**In 1 Hour**, **This Evening** at 18:00, or **Tomorrow Morning** at 09:00) takes it out of the lists until then, when it's back with a notification, whichever ones you've turned off. The menu has **Cancel Reminder** meanwhile. If the agent starts work again first, the reminder goes.

An agent waiting for your answer can be put off with Remind Me too. In a Group someone shares with you, only marking is offered. From a shell, use `hmk unread`, `hmk seen` and `hmk remind`; agents can't.

## Splits

- **Split Right** (⌘D) and **Split Down** (⇧⌘D). The toolbar's split buttons split with other kinds of pane. Panes split the same way share the space evenly: split three times and you have quarters.
- Each pane takes the size that suits it. A simulator gets its screen's width and a files pane a sidebar's, and a diff gets two files' width side by side. Terminals and agents take the rest, and give way first when there isn't enough room. An agent can get narrower than a plain terminal.
- Move between panes with ⌘] and ⌘[, and drag the line between them to resize. A pane you drag keeps its size until keeping it would squeeze its neighbours, and gets it back when there's room again. Double-click the line to let the panes size themselves again.
- Drag a pane by its header to rearrange the tab: over another pane it swaps with it, and near one of that pane's edges it goes beside it, on that side. Along the edge of the whole tab, it takes that side's full height or width. Drag it into the sidebar to make it a tab of its own, in any of your Groups; drag it back out and it's a pane again. Esc puts it back.
- **Rotate Split** (⌥⇧⌘D) turns the split the focused pane is in from side by side to stacked, or back.
- **Zoom Pane** (⇧⌘↩) fills the tab with the focused pane, and puts it back.
- View ▸ **Hide Title Bar** (⌃⌘T) takes away the tab's title and the toolbar's buttons over the panes, so they reach the top of the window.
- View ▸ **Bigger** (⌘+), **Smaller** (⌘−) and **Actual Size** (⌘0) change the text size of every pane of the focused pane's kind: terminals; agent views; or editors, diffs, files and logs, which share Settings ▸ Editor's size. In a browser pane they zoom the page.
- **Rename Pane…**, in the Pane menu or a pane's right-click menu, names a pane in place of its title, there and on the shelf. A tab with only that pane takes its name too.
- **Copy Path** and **Reveal in Finder**, in the same menus, use the pane's path: a terminal's folder, an editor's file, a files pane's selection (or its folder), a diff's repository.

```sh
hmk split PANE --down -- npm run dev
```

## Floating panes

A floating pane sits over the tab's splits, handy for a dev server's output or a quick shell.

- **New Floating Pane** (⇧⌘F), or **Float or Dock Pane** (⇧⌘J) to lift the focused pane out or put it back.
- Drag one by its header to move it; hold ⌥ to dock it into the split under the pointer.
- **Minimise Pane** (⌃⌘M) puts it, still running, on the tab's **shelf**, a short pane along the bottom. Click it there to bring it back. A pane whose program ends gets a badge there, red if it failed. **Show or Hide Floating Panes** (⌘J) does it for them all.

A pane in the splits minimises too, when the tab has more than one: click it on the shelf to put it back where it was.

```sh
hmk split PANE --float -- tail -f server.log
hmk split PANE --float --minimised --name Metro -- npx react-native start
```

## Windows of their own

Right-click a Group, tab or pane and choose **Open in New Window** (or use the Window menu) to show it in a window of its own, for instance to share just that on a call. It's the same Group, tab or pane, not a copy: what you do there happens in your workspace, and closing the window closes nothing. A tab or pane fills its window; a Group's window has only that Group's tabs, with its own selected tab.

A pane showing in two windows takes the size of the one you were in last. A browser page shows in one window at a time: click it in the other to bring it there.

```sh
hmk window open tab TAB
```

## Finding text

Edit ▸ **Find…** (⌘F) finds in the focused pane, whatever it holds. In a terminal and the agent view it goes from the newest match up, the terminal's scrollback included: Return or ⌘G goes to the next, further back, and ⇧Return or ⇧⌘G the previous. In the agent view, a match inside a closed tool call or run of tools opens it; in a diff, the cursor goes to the match's line, unfolding unchanged lines to show it. Esc closes the bar. Browser and editor panes find in their page or file, and a files pane filters its tree.

## The command palette

**Command Palette…** (⌘K) finds any action by name, with its shortcut, and any setting, which opens in Settings. **Resume Session…** (⇧⌘O) searches agents' past sessions so you can resume one.

## Closing and reopening

⌘W closes the focused pane, and with it an emptied tab. However you close a pane, tab or Group, on the Mac, in the TUI or on your phone, Hammock asks first if that would stop an agent at work. **Reopen Closed Tab or Pane** (⇧⌘T, or `hmk reopen`) brings it back, and its agent resumes its session.

Close a Group you've named or given an icon, and Hammock remembers its name, icon and folder for six months, and its browser panes' logins for 30 days. **File ▸ Reopen Group** (or the sidebar's **+**, the command palette, or the clock button on your phone's Groups screen) brings one back, with its tabs if Reopen Closed still has them, else a shell in its folder. It also comes back by itself when you open its folder: start an agent there, use New Group in Directory…, or `cd` into it from a Group you've just made.

```sh
hmk group reopen api
```

## Notifications

Hammock tells you when an agent is waiting for you, asks for permission, finishes, hits an error, or replies to your [review comments](/hammock/docs/panes/#diff). Choose which, where they appear and their sounds in Settings ▸ Notifications. A notification about an agent's permission prompt has **Allow** and **Deny**, which answer it as Needs You does; if the prompt has changed, or can only be answered in the agent view, nothing is pressed and the notification says so. With a phone paired, they reach it when you're away: see [Hammock on iPhone](/hammock/docs/iphone/) or [on Android](/hammock/docs/android/). Every setting is in the [config reference](/hammock/docs/reference/config/#notifications).
