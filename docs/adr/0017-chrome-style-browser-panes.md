# ADR-0017: Browser panes run Chrome-style browsers, for extensions

Status: Accepted · 2026-12-16 · Amends [ADR-0011](0011-browser-panes-hidden-window-host.md) (windowed Alloy CEF)

## Context

People want extensions in browser panes, a password manager's above all. CEF's Alloy style loads extensions and
injects their content scripts, but an extension can't see the page as a tab: `chrome.tabs.query` finds nothing and
`chrome.windows.getAll` no window, so a password manager has nothing to fill. Chrome style, CEF's other runtime, has
Chrome's tabs, windows and extension UI. It's only given to a browser made with CEF Views (`CefBrowserView` in a
`CefWindow`): a browser made as a child of a native view (`parent_view`, which ADR-0011's shadow window used) is
always Alloy.

## Decision

- **Every browser pane is a Chrome-style browser** in a frameless CEF Views window, made a shadow window as soon as
  it exists: transparent, ignoring the mouse, kept behind its pane. The app still shows the window's `CALayerHost`
  and replays input into `RenderWidgetHostViewCocoa`, as ADR-0011 decided. There is one code path, not Alloy for most
  panes and Chrome style for extensions.
- **Chrome's toolbar is in the window, above the page,** and out of the pane: the app shows the layer moved up by its
  height. Extensions need it: a popup only opens anchored to its button, and `chrome.windows` reports a window
  without one as a popup, which extensions treat as not in use. The pane's Extensions button presses Chrome's own
  (through the window's accessibility tree, in-process), which opens Chrome's Extensions menu over the pane.
- **One list of extensions, in every Group's profile,** kept by the daemon (`internal/browserext`) as unpacked copies
  and passed to the host with `--load-extension`, which Chromium reads at start only: adding or removing one restarts
  the host, and each page reloads where it was. A Web Store extension keeps its official id (the copy's manifest gets
  the CRX's public key), so its native messaging host (a password manager's app) recognises it. Those hosts'
  manifests are copied from Chrome's own folders into the profile root, where Chrome style looks for them.
- **The Web Store's Add to Chrome asks Hammock,** not Chrome: a script on the store's pages answers its
  `webstorePrivate` install call "cancelled" and tells the host, and the app asks the person, showing what the
  extension may do, before the daemon installs it.
- **Chrome's commands are refused** (`OnChromeCommand`), except its Extensions menu's links, which go to Settings ▸
  Browser and the Web Store. A window Chrome opens itself (an extension's tab, its welcome page) is hidden at once and
  opened as a Hammock browser tab in its profile's Group.
- **Permission prompts are Chrome's,** over the page, for the person at this Mac. One asked while the latest input
  was a remote viewer's or an agent's, or with no Mac showing the page, is refused.
- Agents drive pages as before, through each page's in-process DevTools; extensions' popups, pages and service
  workers aren't theirs to reach.

## Consequences

- Extensions work as in Chrome, per Group profile: each Group signs in to them separately.
- More Chromium internals to keep working across CEF updates: the toolbar's accessibility names (taken from Chrome's
  own localised strings), `webstorePrivate`'s install call, and Views' window delegate, which is told the shadow window
  became key (`-[NSApplication isActive]` is answered yes while a pane is focused, or Chrome refuses to open popups).
- Chrome's background services (Safe Browsing, optimisation hints) were already on with CEF's Chrome bootstrap.
- Unhandled downloads now proceed rather than being cancelled, and an unresponsive page shows Chrome's dialog.
