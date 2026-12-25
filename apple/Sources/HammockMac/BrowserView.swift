import AppKit
import HammockKit
import QuartzCore
import SwiftUI
import UniformTypeIdentifiers

// Browser panes. The page runs in the browser host ("Hammock Browser",
// helpers/browser/host.mm), which the daemon starts; this file shows it and
// feeds it input. Pixels arrive as Chromium's own GPU-process CAContext,
// shown here through CALayerHost (no copies); input goes back as raw CGEvent
// bytes so trackpad phases, momentum and gestures survive. Native UI the host
// can't keep open as a background app (<select> menus, context menus, JS
// dialogs, file pickers) is shown here instead. See docs/adr/0011.

/// The app's one connection to the browser host. Each visible browser pane
/// registers its view; messages for a pane go to its view. A pane shown in
/// two windows (DetachedWindows) has its page in one of them, the one you
/// were in last; the other view waits on standby, saying where it is.
@MainActor
final class BrowserHost {
    static let shared = BrowserHost()

    private var fd: Int32 = -1
    private var readSource: DispatchSourceRead?
    private var writer: HostLineWriter?
    private var inbuf = Data()
    private var views: [String: BrowserPaneNSView] = [:]
    /// Every view of a page, the one showing it and any on standby.
    private let all = NSHashTable<BrowserPaneNSView>.weakObjects()
    private var retrying = false

    private var socketPath: String {
        ((DaemonConnection.defaultSocketPath as NSString).deletingLastPathComponent as NSString)
            .appendingPathComponent("browser-host.sock")
    }

    func register(_ v: BrowserPaneNSView) {
        all.add(v)
        // Already showing in another window, and this one isn't where you are: it waits.
        if let shown = views[v.paneID], shown !== v, shown.window?.isVisible == true, v.window?.isKeyWindow != true {
            v.standby = true
            return
        }
        activate(v)
    }

    /// Shows the page in v (from standby: a click on it, or its window
    /// coming to the front), the view that had it going on standby.
    func activate(_ v: BrowserPaneNSView) {
        if let shown = views[v.paneID], shown !== v { shown.standby = true }
        views[v.paneID] = v
        v.standby = false
        if fd < 0 { connect() } else { v.hostConnected() }
    }

    func unregister(_ v: BrowserPaneNSView) {
        all.remove(v)
        guard views[v.paneID] === v else { return }
        views[v.paneID] = nil
        // Another window shows it: the page goes there.
        if let next = all.allObjects.first(where: { $0.paneID == v.paneID && $0.window != nil }) {
            activate(next)
            return
        }
        send(["t": "detach", "id": v.paneID])
    }

    private func connect() {
        guard fd < 0, !views.isEmpty else { return }
        let s = socket(AF_UNIX, SOCK_STREAM, 0)
        var addr = sockaddr_un()
        addr.sun_family = sa_family_t(AF_UNIX)
        let path = socketPath
        withUnsafeMutableBytes(of: &addr.sun_path) { buf in
            _ = path.withCString { strlcpy(buf.baseAddress!.assumingMemoryBound(to: CChar.self), $0, buf.count) }
        }
        let ok = withUnsafePointer(to: &addr) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { Darwin.connect(s, $0, socklen_t(MemoryLayout<sockaddr_un>.size)) }
        }
        guard ok == 0 else {
            close(s)
            retry() // the daemon is still starting the host
            return
        }
        var on: Int32 = 1
        setsockopt(s, SOL_SOCKET, SO_NOSIGPIPE, &on, socklen_t(MemoryLayout<Int32>.size))
        fd = s
        inbuf = Data()
        writer = HostLineWriter(fd: s) { [weak self] in self?.disconnect() }
        let src = DispatchSource.makeReadSource(fileDescriptor: s, queue: .main)
        src.setEventHandler { [weak self] in MainActor.assumeIsolated { self?.readable() } }
        src.resume()
        readSource = src
        for v in views.values { v.hostConnected() }
    }

    private func retry() {
        guard !retrying else { return }
        retrying = true
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) { [weak self] in
            MainActor.assumeIsolated {
                self?.retrying = false
                self?.connect()
            }
        }
    }

    private func disconnect() {
        readSource?.cancel()
        writer?.cancel()
        readSource = nil
        writer = nil
        if fd >= 0 { close(fd) }
        fd = -1
        for v in views.values { v.hostLost() }
        retry() // the host restarts (the daemon replaces it), and pages come back
    }

    /// Read into, again each time.
    private var readBuffer = [UInt8](repeating: 0, count: 65536)

    private func readable() {
        let n = read(fd, &readBuffer, readBuffer.count)
        if n < 0, errno == EAGAIN || errno == EINTR { return }
        guard n > 0 else { disconnect(); return }
        inbuf.append(readBuffer, count: n)
        // Each whole line, then what's left kept once (not copied per line).
        var start = inbuf.startIndex
        while let nl = inbuf[start...].firstIndex(of: 0x0A) {
            let line = inbuf[start..<nl]
            start = nl + 1
            if let m = try? JSONSerialization.jsonObject(with: line) as? [String: Any] { handle(m) }
            // (Handling it can't replace inbuf, but don't run past it if it did.)
            guard inbuf.indices.contains(start) || start == inbuf.endIndex else { return }
        }
        if start > inbuf.startIndex { inbuf = Data(inbuf[start...]) }
    }

    private func handle(_ m: [String: Any]) {
        guard let id = m["id"] as? String, let v = views[id] else { return }
        v.handle(m)
    }

    /// Never blocks the main thread: what the host can't take yet waits.
    func send(_ m: [String: Any]) {
        writer?.send(m)
    }
}

// MARK: - Pane view

/// Shows one browser pane's page and forwards input to it.
final class BrowserPaneNSView: NSView, NSTextInputClient {
    let paneID: String
    var onFocus: (() -> Void)?
    var onCommand: ((BrowserCommand) -> Void)?
    /// Where the page is in the pane (top-down; nil: all of it), as it
    /// changes: design notes' pins sit on it (PinOverlay).
    var onPage: ((CGRect?) -> Void)?
    /// The page's right-click Add Note Here: a pin at this point (fractions of the page).
    var onAddNote: ((CGPoint) -> Void)?
    /// Find in page's results: how many matches, and which is selected (1-based).
    var onFound: ((Int, Int) -> Void)?
    /// The host's word about extensions (extInstall, manageExtensions).
    var onExtensions: (([String: Any]) -> Void)?
    var isFocusTarget = false {
        didSet { if isFocusTarget, !oldValue { focusSoon() } }
    }
    /// The page is showing in another window (BrowserHost): this one says
    /// so, and takes it back when clicked or its window comes to the front.
    var standby = false {
        didSet {
            guard standby != oldValue else { return }
            if standby {
                let c = StandbyCover(frame: bounds)
                c.autoresizingMask = [.width, .height]
                addSubview(c)
                cover = c
            } else {
                cover?.removeFromSuperview()
                cover = nil
            }
        }
    }
    private var cover: NSView?

    private let container = CALayer()
    private var remote: CALayer?
    /// Where the page is in the pane while another device sizes it (the
    /// host's page message: x and y from the top-left, in points); nil: it
    /// fills the pane.
    private var page: NSRect?
    private var sizedCover: SizedElsewhereCover?
    private var cursor = NSCursor.arrow
    private var lastGeometry: [String: Any] = [:]
    private var observers: [NSObjectProtocol] = []
    private var host: BrowserHost { .shared }

    // Text input: NSTextInputClient calls made during a keyDown are recorded
    // and sent with the key; the host replays them inside Chromium's own
    // keyDown (the host is never the active app, so its text system can't run).
    private var ops: [[String: Any]]?
    private var hostSel = NSRange(location: 0, length: 0)
    private var hostMarked = NSRange(location: NSNotFound, length: 0)
    private var hostCaret = NSRect.zero

    // Drags the page starts: the latest left-button event (a drag session
    // has to start from one), and what the page allows done with its data.
    // Cleared with focus: a menu's tracking can eat the mouse-up.
    private var dragEvent: NSEvent?
    private var dragMask: NSDragOperation = []
    private var dragSeq = 0 // the host's, for the drag running now

    init(paneID: String) {
        self.paneID = paneID
        super.init(frame: .zero)
        wantsLayer = true
        layer?.backgroundColor = NSColor.textBackgroundColor.cgColor
        // Mirror Chromium's own structure: a geometry-flipped container holding
        // the CALayerHost at the origin (the remote tree is in points).
        container.isGeometryFlipped = true
        container.anchorPoint = .zero
        container.frame = bounds
        // Kept to the view's bounds by fitContainer, not autoresizing (which
        // works from size deltas and can drift: the page then drew over the
        // address bar, leaving a strip under it), and clipped, so the page
        // never covers the pane's own controls.
        container.masksToBounds = true
        layer?.addSublayer(container)
        layer?.masksToBounds = true // a page sized for a wider screen than the pane
        addTrackingArea(NSTrackingArea(rect: .zero, options: [.mouseMoved, .mouseEnteredAndExited, .cursorUpdate, .activeInKeyWindow, .inVisibleRect], owner: self))
        observers.append(NotificationCenter.default.addObserver(forName: TerminalNSView.refocus, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { if self?.isFocusTarget == true { self?.focusSoon() } }
        })
    }

    required init?(coder: NSCoder) { fatalError() }

    deinit {
        for o in observers { NotificationCenter.default.removeObserver(o) }
    }

    override var acceptsFirstResponder: Bool { true }
    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }

    func focusSoon() {
        DispatchQueue.main.async { [weak self] in
            guard let self, self.isFocusTarget, !PaletteState.shared.isOpen, let w = self.window, w.firstResponder !== self else { return }
            w.makeFirstResponder(self)
        }
    }

    // MARK: Host connection

    func hostConnected() {
        lastGeometry = [:]
        host.send(["t": "attach", "id": paneID])
        sendGeometry()
        keyChanged()
    }

    override var debugDescription: String {
        "pane=\(paneID) layer=\((remote?.value(forKey: "contextId") as? NSNumber)?.uint32Value ?? 0) firstResponder=\(window?.firstResponder === self)"
    }

    func hostLost() {
        remote?.removeFromSuperlayer()
        remote = nil
        sized([:]) // a new host says again
    }

    func handle(_ m: [String: Any]) {
        switch m["t"] as? String {
        case "layer":
            // The layer is the page's whole window, with Chrome's toolbar
            // (its Extensions button, which anchors extensions' popups) above
            // the page: shown moved up by the toolbar's height, out of view.
            let top = (m["top"] as? NSNumber)?.doubleValue ?? 0
            if let ctx = (m["ctx"] as? NSNumber)?.uint32Value { show(context: ctx, top: top) }
        case "extInstall", "manageExtensions", "state":
            // The Chrome Web Store's Add to Chrome in this page, Chrome's
            // Extensions menu's Manage Extensions, or the page's state, for
            // the extensions pinned to its toolbar (BrowserExtensionsUI).
            onExtensions?(m)
        case "cursor":
            cursor = Self.cursor((m["type"] as? Int) ?? 0)
            if !ResizeCursor.holding, let w = window, w.isKeyWindow, let p = w.mouseLocationOutsideOfEventStream as NSPoint?, bounds.contains(convert(p, from: nil)) {
                cursor.set()
            }
        case "ti":
            hostTextState(m)
        case "unhandled":
            // A ⌘-key the page didn't want: Back and Forward (⌘← and ⌘→, as
            // in Chrome) go back and forward now that no text field on the
            // page kept them (performKeyEquivalent), and our menus get the rest.
            if let s = m["cg"] as? String, let d = Data(base64Encoded: s), let cg = CGEvent(withDataAllocator: nil, data: d as CFData),
               let e = NSEvent(cgEvent: cg) {
                if let c = Keys.browserAction(for: e).flatMap(BrowserCommand.init(action:)) {
                    onCommand?(c)
                } else {
                    NSApp.mainMenu?.performKeyEquivalent(with: e)
                }
            }
        case "menu":
            // After this message: the popup tracks in a nested run loop.
            DispatchQueue.main.async { [weak self] in self?.showSelectMenu(m) }
        case "context":
            DispatchQueue.main.async { [weak self] in self?.showContextMenu(m) }
        case "dialog":
            showDialog(m)
        case "external":
            openExternal(m)
        case "file":
            showFilePanel(m)
        case "found":
            onFound?((m["count"] as? Int) ?? 0, (m["active"] as? Int) ?? 0)
        case "page":
            sized(m)
        case "drag":
            startDrag(m)
        default:
            break
        }
    }

    /// Chromium may move to a new GPU context (surface recreated, GPU process
    /// restart). The new host goes on top, transparent until Chromium draws
    /// into it, and the old one stays underneath briefly, so the swap never
    /// shows a blank frame.
    private func show(context ctx: UInt32, top: Double) {
        if let r = remote, (r.value(forKey: "contextId") as? NSNumber)?.uint32Value == ctx {
            if r.position.y != -top {
                CATransaction.begin()
                CATransaction.setDisableActions(true)
                r.position = CGPoint(x: 0, y: -top)
                CATransaction.commit()
            }
            return
        }
        guard let cls = NSClassFromString("CALayerHost") as? CALayer.Type else { return }
        let old = remote
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        let l = cls.init()
        l.setValue(NSNumber(value: ctx), forKey: "contextId")
        l.anchorPoint = .zero
        l.position = CGPoint(x: 0, y: -top)
        container.addSublayer(l)
        remote = l
        CATransaction.commit()
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.25) {
            CATransaction.begin()
            CATransaction.setDisableActions(true)
            old?.removeFromSuperlayer()
            CATransaction.commit()
        }
    }

    // MARK: Geometry and focus

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        for o in observers.dropFirst() { NotificationCenter.default.removeObserver(o) }
        observers = Array(observers.prefix(1))
        guard let w = window else {
            host.unregister(self)
            return
        }
        let nc = NotificationCenter.default
        for n in [NSWindow.didMoveNotification, NSWindow.didResizeNotification, NSWindow.didChangeScreenNotification, NSWindow.didEndLiveResizeNotification] {
            observers.append(nc.addObserver(forName: n, object: w, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.sendGeometry() }
            })
        }
        for n in [NSWindow.didBecomeKeyNotification, NSWindow.didResignKeyNotification] {
            observers.append(nc.addObserver(forName: n, object: w, queue: .main) { [weak self] note in
                MainActor.assumeIsolated {
                    guard let self else { return }
                    // On standby, its window coming to the front brings the page here.
                    if self.standby {
                        if note.name == NSWindow.didBecomeKeyNotification { self.host.activate(self) }
                        return
                    }
                    self.keyChanged()
                }
            })
        }
        host.register(self)
        if isFocusTarget { focusSoon() }
    }

    override func setFrameSize(_ s: NSSize) {
        super.setFrameSize(s)
        fitContainer()
        sendGeometry()
    }

    /// The page's layer exactly over the view, or where the host says it is
    /// while it's sized for another device.
    private func fitContainer() {
        var f = bounds
        if let p = page { f = NSRect(x: p.minX, y: bounds.height - p.minY - p.height, width: p.width, height: p.height) }
        guard container.frame != f else { return }
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        container.frame = f
        CATransaction.commit()
    }

    /// The page's size is its last user's, like a terminal's (host.mm): this
    /// pane's, or a phone's that opened or used it last. Sized for one, it
    /// sits at the top of the pane, saying so; a click or key here takes it
    /// back (the host sees to that).
    private func sized(_ m: [String: Any]) {
        let by = (m["by"] as? String) ?? ""
        let d = { (k: String) in (m[k] as? Double) ?? 0 }
        page = by.isEmpty ? nil : NSRect(x: d("x"), y: d("y"), width: d("w"), height: d("h"))
        onPage?(page)
        fitContainer()
        if by.isEmpty {
            sizedCover?.removeFromSuperview()
            sizedCover = nil
            layer?.backgroundColor = NSColor.textBackgroundColor.cgColor
        } else {
            if sizedCover == nil {
                let c = SizedElsewhereCover(frame: bounds)
                c.autoresizingMask = [.width, .height]
                addSubview(c, positioned: .below, relativeTo: cover)
                sizedCover = c
            }
            sizedCover?.device = by
            layer?.backgroundColor = NSColor.windowBackgroundColor.cgColor
        }
    }

    override func setFrameOrigin(_ p: NSPoint) {
        super.setFrameOrigin(p)
        sendGeometry()
    }

    override func layout() {
        super.layout()
        fitContainer()
        sendGeometry()
    }

    /// The host keeps its transparent window exactly behind this pane, so
    /// anything Chromium places on screen (IME candidates) lands in the right
    /// place, at the pane's size.
    func sendGeometry() {
        guard !standby, let w = window, bounds.width > 0, bounds.height > 0 else { return }
        let r = w.convertToScreen(convert(bounds, to: nil))
        let g: [String: Any] = ["t": "geom", "id": paneID, "x": r.origin.x, "y": r.origin.y, "w": r.width, "h": r.height, "wid": w.windowNumber]
        guard !NSDictionary(dictionary: g).isEqual(to: lastGeometry) else { return }
        lastGeometry = g
        host.send(g)
    }

    private func sendFocus(_ on: Bool) {
        guard !standby else { return }
        host.send(["t": "focus", "id": paneID, "on": on && window?.isKeyWindow == true])
    }

    private func keyChanged() { sendFocus(window?.firstResponder === self) }

    override func becomeFirstResponder() -> Bool {
        sendFocus(true)
        onFocus?()
        return true
    }

    override func resignFirstResponder() -> Bool {
        dragEvent = nil
        sendFocus(false)
        return true
    }

    // MARK: Input

    private func forward(_ e: NSEvent, at p: NSPoint, ops: [[String: Any]] = []) {
        guard !standby, let cg = e.cgEvent, let d = cg.data as Data? else { return }
        host.send(["t": "ev", "id": paneID, "cg": d.base64EncodedString(), "x": p.x, "y": bounds.height - p.y, "ops": ops])
    }

    private func fwd(_ e: NSEvent) { forward(e, at: convert(e.locationInWindow, from: nil)) }

    override func mouseDown(with e: NSEvent) {
        window?.makeFirstResponder(self)
        if standby { host.activate(self); return } // the page comes here
        dragEvent = e
        fwd(e)
    }
    override func mouseUp(with e: NSEvent) { dragEvent = nil; fwd(e) }
    override func mouseDragged(with e: NSEvent) { dragEvent = e; fwd(e) }
    override func mouseMoved(with e: NSEvent) { fwd(e); if !ResizeCursor.holding { cursor.set() } }
    override func mouseEntered(with e: NSEvent) { fwd(e) }
    override func mouseExited(with e: NSEvent) { fwd(e) }
    override func rightMouseDown(with e: NSEvent) { window?.makeFirstResponder(self); fwd(e) }
    override func rightMouseUp(with e: NSEvent) { fwd(e) }
    override func rightMouseDragged(with e: NSEvent) { fwd(e) }
    override func otherMouseDown(with e: NSEvent) { fwd(e) }
    override func otherMouseUp(with e: NSEvent) { fwd(e) }
    override func otherMouseDragged(with e: NSEvent) { fwd(e) }
    override func scrollWheel(with e: NSEvent) { fwd(e) }
    override func magnify(with e: NSEvent) { fwd(e) }
    override func smartMagnify(with e: NSEvent) { fwd(e) }
    override func rotate(with e: NSEvent) { fwd(e) }
    override func cursorUpdate(with e: NSEvent) { if !ResizeCursor.holding { cursor.set() } }
    override func keyUp(with e: NSEvent) { fwd(e) }
    override func flagsChanged(with e: NSEvent) { fwd(e) }

    /// Text input runs here, in the active app, where dead keys and IMEs work.
    override func keyDown(with e: NSEvent) {
        ops = []
        interpretKeyEvents([e])
        let recorded = ops ?? []
        ops = nil
        forward(e, at: .zero, ops: recorded)
    }

    /// ⌘-keys go to the page first, as in Chrome; the host bounces back any
    /// it didn't use, and those reach our menus. The browser's own keys
    /// (address bar; Back, Forward and Reload, as the person has them) and
    /// Hammock's shortcuts (`Keys`: tabs, Groups, panes, the palette, find)
    /// never reach the page, except Back and Forward's on keys text fields
    /// use (⌘← and ⌘→): the page has those first, and they navigate when it
    /// bounces them back. The simulator's reach it (they only apply to a
    /// simulator), and so do Bigger, Smaller and Actual Size, which zoom the
    /// page there. ⌘[ and ⌘] are back and forward only while no shortcut has
    /// them: by default they're Previous and Next Pane, which must not stop here.
    override func performKeyEquivalent(with e: NSEvent) -> Bool {
        guard !standby, window?.firstResponder === self, e.type == .keyDown else { return false }
        let flags = e.modifierFlags.intersection(.deviceIndependentFlagsMask)
        let key = e.charactersIgnoringModifiers?.lowercased() ?? ""
        if let c = Keys.browserAction(for: e).flatMap(BrowserCommand.init(action:)) {
            // The host bounces back only ⌘-keys the page didn't use.
            if flags.contains(.command), KeyChord(event: e)?.isTextEditingKey == true {
                fwd(e)
            } else {
                onCommand?(c)
            }
            return true
        }
        let action = Keys.action(for: e)
        if flags == .command {
            switch key {
            case "[" where action == nil: onCommand?(.back); return true
            case "]" where action == nil: onCommand?(.forward); return true
            default: break
            }
        }
        switch action {
        case "find_in_page": onCommand?(.find); return true
        case "find_next": onCommand?(.findNext); return true
        case "find_previous": onCommand?(.findPrevious); return true
        case "dev_tools": onCommand?(.devTools); return true
        default: break
        }
        // The zoom keys zoom the page (the host bounces back what it doesn't
        // use), and Previous and Next Prompt's are its own: no browser has any.
        let toPage = ["bigger", "smaller", "actual_size", "previous_prompt", "next_prompt"]
        if let action, Keybinds.byID[action]?.group != "Simulator", !toPage.contains(action) { return false }
        if flags.contains(.control) || (flags.contains(.command) && key == "q") { return false }
        guard flags.contains(.command) else { return false }
        fwd(e)
        return true
    }

    // NSTextInputClient

    private static func json(_ r: NSRange) -> [Int] { [r.location == NSNotFound ? -1 : r.location, r.length] }
    // Copied: the text system passes a mutable string it reuses and clears.
    private static func plain(_ s: Any) -> String {
        if let a = s as? NSAttributedString { return String(a.string) }
        return String((s as? String) ?? "")
    }

    private func record(_ op: [String: Any]) {
        if ops != nil {
            ops!.append(op)
        } else {
            host.send(["t": "ti", "id": paneID, "ops": [op]]) // outside a key press
        }
    }

    func insertText(_ string: Any, replacementRange: NSRange) {
        hostMarked = NSRange(location: NSNotFound, length: 0)
        record(["op": "insert", "s": Self.plain(string), "r": Self.json(replacementRange)])
    }

    func setMarkedText(_ string: Any, selectedRange: NSRange, replacementRange: NSRange) {
        let p = Self.plain(string)
        let base = hostMarked.location != NSNotFound ? hostMarked.location : hostSel.location
        hostMarked = p.isEmpty ? NSRange(location: NSNotFound, length: 0) : NSRange(location: base, length: (p as NSString).length)
        record(["op": "mark", "s": p, "sel": Self.json(selectedRange), "r": Self.json(replacementRange)])
    }

    func unmarkText() {
        hostMarked = NSRange(location: NSNotFound, length: 0)
        record(["op": "unmark"])
    }

    override func doCommand(by selector: Selector) { record(["op": "cmd", "sel": NSStringFromSelector(selector)]) }
    func hasMarkedText() -> Bool { hostMarked.location != NSNotFound && hostMarked.length > 0 }
    func markedRange() -> NSRange { hasMarkedText() ? hostMarked : NSRange(location: NSNotFound, length: 0) }
    func selectedRange() -> NSRange { hostSel }
    func validAttributesForMarkedText() -> [NSAttributedString.Key] { [] }
    func attributedSubstring(forProposedRange range: NSRange, actualRange: NSRangePointer?) -> NSAttributedString? { nil }
    func characterIndex(for point: NSPoint) -> Int { NSNotFound }

    func firstRect(forCharacterRange range: NSRange, actualRange: NSRangePointer?) -> NSRect {
        if hostCaret.height == 0, let w = window {
            return w.convertToScreen(convert(NSRect(x: 0, y: bounds.height - 20, width: 1, height: 20), to: nil))
        }
        return hostCaret
    }

    private func hostTextState(_ m: [String: Any]) {
        func range(_ a: Any?) -> NSRange {
            guard let a = a as? [NSNumber], a.count == 2 else { return NSRange(location: NSNotFound, length: 0) }
            return NSRange(location: a[0].intValue < 0 ? NSNotFound : a[0].intValue, length: a[1].intValue)
        }
        hostSel = range(m["sel"])
        hostMarked = range(m["marked"])
        if let r = m["rect"] as? [NSNumber], r.count == 4 {
            hostCaret = NSRect(x: r[0].doubleValue, y: r[1].doubleValue, width: r[2].doubleValue, height: r[3].doubleValue)
        }
    }

    // MARK: Native UI for the page

    /// <select>: an NSPopUpButtonCell over the element, with the current item
    /// over it, as Chrome shows them.
    private func showSelectMenu(_ m: [String: Any]) {
        let seq = m["seq"] ?? 0
        let menu = NSMenu()
        menu.autoenablesItems = false
        menu.font = .menuFont(ofSize: (m["font"] as? Double) ?? 13)
        let picker = MenuPick()
        for (i, it) in ((m["items"] as? [[String: Any]]) ?? []).enumerated() {
            let item = (it["sep"] as? Bool) == true ? NSMenuItem.separator()
                : NSMenuItem(title: (it["title"] as? String) ?? "", action: #selector(MenuPick.pick(_:)), keyEquivalent: "")
            item.target = picker
            item.tag = i
            item.isEnabled = (it["enabled"] as? Bool) ?? true
            item.isHidden = (it["hidden"] as? Bool) ?? false
            item.indentationLevel = (it["indent"] as? Int) ?? 0
            menu.addItem(item)
        }
        let cell = NSPopUpButtonCell(textCell: "", pullsDown: false)
        cell.menu = menu
        cell.font = menu.font
        cell.selectItem(withTag: (m["index"] as? Int) ?? 0)
        let x = (m["x"] as? Double) ?? 0, y = (m["y"] as? Double) ?? 0, w = (m["w"] as? Double) ?? 0, h = (m["h"] as? Double) ?? 0
        let frame = NSRect(x: x, y: bounds.height - y - h, width: w, height: h)
        cell.attachPopUp(withFrame: bounds, in: self)
        cell.performClick(withFrame: frame, in: self) // tracks until dismissed
        cell.dismissPopUp()
        host.send(["t": "menuResult", "seq": seq, "index": picker.chosen])
    }

    private func showContextMenu(_ m: [String: Any]) {
        let menu = NSMenu()
        menu.autoenablesItems = false
        let picker = MenuPick()
        for it in (m["items"] as? [[String: Any]]) ?? [] {
            if (it["sep"] as? Bool) == true {
                if menu.items.last.map({ !$0.isSeparatorItem }) ?? false { menu.addItem(.separator()) }
                continue
            }
            let item = NSMenuItem(title: (it["title"] as? String) ?? "", action: #selector(MenuPick.pick(_:)), keyEquivalent: "")
            item.target = picker
            item.tag = (it["cmd"] as? Int) ?? -1
            item.isEnabled = (it["enabled"] as? Bool) ?? true
            item.state = (it["checked"] as? Bool) == true ? .on : .off
            // Chromium's Back, Forward and Reload (cef_menu_id_t), with their shortcuts.
            switch item.tag {
            case 100: item.showShortcut("browser_back")
            case 101: item.showShortcut("browser_forward")
            case 102: item.showShortcut("browser_reload")
            default: break
            }
            menu.addItem(item)
        }
        // Design notes: a pin here, for an agent (PinOverlay).
        let x = (m["x"] as? Double) ?? 0, y = (m["y"] as? Double) ?? 0
        if onAddNote != nil {
            if menu.items.last.map({ !$0.isSeparatorItem }) ?? false { menu.addItem(.separator()) }
            let item = NSMenuItem(title: "Add Note Here", action: #selector(MenuPick.pick(_:)), keyEquivalent: "")
            item.target = picker
            item.tag = MenuPick.addNote
            menu.addItem(item)
        }
        let p = NSPoint(x: x, y: bounds.height - y)
        menu.popUp(positioning: nil, at: p, in: self) // tracks until dismissed
        let addNote = picker.chosen == MenuPick.addNote
        host.send(["t": "contextResult", "seq": m["seq"] ?? 0, "cmd": addNote ? -1 : picker.chosen])
        if addNote {
            let r = page ?? bounds // both top-down from the view's top left
            onAddNote?(CGPoint(x: min(max((x - r.minX) / max(r.width, 1), 0), 1), y: min(max((y - r.minY) / max(r.height, 1), 0), 1)))
        }
    }

    /// alert(), confirm() and prompt(), as a sheet over the window.
    private func showDialog(_ m: [String: Any]) {
        let seq = m["seq"] ?? 0
        guard let w = window else {
            host.send(["t": "dialogResult", "seq": seq, "ok": false])
            return
        }
        let kind = m["kind"] as? String ?? "alert"
        let alert = NSAlert()
        var origin = (m["origin"] as? String).flatMap { URL(string: $0)?.host } ?? ""
        if origin.isEmpty { origin = "This page" }
        alert.messageText = "\(origin) says"
        alert.informativeText = m["message"] as? String ?? ""
        alert.addButton(withTitle: "OK")
        if kind != "alert" { alert.addButton(withTitle: "Cancel") }
        var field: NSTextField?
        if kind == "prompt" {
            let f = NSTextField(string: m["default"] as? String ?? "")
            f.frame = NSRect(x: 0, y: 0, width: 260, height: 22)
            alert.accessoryView = f
            field = f
        }
        alert.beginSheetModal(for: w) { [weak self] r in
            MainActor.assumeIsolated {
                self?.host.send(["t": "dialogResult", "seq": seq, "ok": r == .alertFirstButtonReturn, "text": field?.stringValue ?? ""])
                self?.focusSoon()
            }
        }
        if let field { alert.window.initialFirstResponder = field }
    }

    /// A link for another app (obsidian:, zoommtg:, …), which Chromium can't
    /// load: opened in that app once the person says so, as Chrome asks.
    /// "Always allow" remembers the scheme (browser-open-schemes in the
    /// config; Settings ▸ General lists them).
    private func openExternal(_ m: [String: Any]) {
        guard let s = m["url"] as? String, let url = URL(string: s), let scheme = url.scheme?.lowercased(),
              let appPath = m["app"] as? String else { return }
        let app = URL(fileURLWithPath: appPath)
        if AppConfig.shared.browserOpenSchemes.contains(scheme) {
            NSWorkspace.shared.open([url], withApplicationAt: app, configuration: NSWorkspace.OpenConfiguration())
            return
        }
        // One question at a time: a page can't stack them up.
        guard let w = window, w.attachedSheet == nil else { return }
        let name = FileManager.default.displayName(atPath: appPath).replacingOccurrences(of: ".app", with: "")
        let from = (m["from"] as? String).flatMap { $0.isEmpty ? nil : $0 } ?? "This page"
        let alert = NSAlert()
        alert.icon = NSWorkspace.shared.icon(forFile: appPath)
        alert.messageText = "Open “\(name)”?"
        let shown = s.count > 300 ? String(s.prefix(300)) + "…" : s
        alert.informativeText = "\(from) wants to open this link in \(name).\n\n\(shown)"
        alert.addButton(withTitle: "Open \(name)")
        alert.addButton(withTitle: "Cancel")
        alert.showsSuppressionButton = true
        alert.suppressionButton?.title = "Always open \(scheme): links in \(name)"
        alert.beginSheetModal(for: w) { [weak self] r in
            MainActor.assumeIsolated {
                if r == .alertFirstButtonReturn {
                    if alert.suppressionButton?.state == .on {
                        AppConfig.shared.setBrowserOpenSchemes(AppConfig.shared.browserOpenSchemes + [scheme])
                    }
                    NSWorkspace.shared.open([url], withApplicationAt: app, configuration: NSWorkspace.OpenConfiguration())
                } else {
                    self?.focusSoon()
                }
            }
        }
    }

    /// <input type=file>, showSaveFilePicker and downloads, as a sheet.
    private func showFilePanel(_ m: [String: Any]) {
        let seq = m["seq"] ?? 0
        let mode = m["mode"] as? String ?? "open"
        guard let w = window else {
            host.send(["t": "fileResult", "seq": seq, "paths": [String]()])
            return
        }
        let types = ((m["exts"] as? [String]) ?? []).compactMap { UTType(filenameExtension: $0) }
        let done: (NSSavePanel, NSApplication.ModalResponse) -> Void = { [weak self] panel, r in
            var paths: [String] = []
            if r == .OK {
                if let open = panel as? NSOpenPanel { paths = open.urls.map(\.path) } else if let u = panel.url { paths = [u.path] }
            }
            self?.host.send(["t": "fileResult", "seq": seq, "paths": paths])
            self?.focusSoon()
        }
        if mode == "save" || mode == "download" {
            let panel = NSSavePanel()
            let def = m["default"] as? String ?? ""
            if !def.isEmpty { panel.nameFieldStringValue = (def as NSString).lastPathComponent }
            if !types.isEmpty { panel.allowedContentTypes = types }
            if mode == "download" {
                // Every download asks where it goes, starting in ~/Downloads.
                if !def.isEmpty { panel.directoryURL = URL(fileURLWithPath: (def as NSString).deletingLastPathComponent, isDirectory: true) }
                let from = m["from"] as? String ?? ""
                panel.message = from.isEmpty ? "Save this download?" : "Save this download from \(from)?"
                panel.isExtensionHidden = false
            }
            panel.beginSheetModal(for: w) { r in MainActor.assumeIsolated { done(panel, r) } }
            return
        }
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = mode == "multiple"
        panel.canChooseDirectories = mode == "folder"
        panel.canChooseFiles = mode != "folder"
        if !types.isEmpty, mode != "folder" { panel.allowedContentTypes = types }
        if let t = m["title"] as? String, !t.isEmpty { panel.message = t }
        panel.beginSheetModal(for: w) { r in MainActor.assumeIsolated { done(panel, r) } }
    }

    private static func cursor(_ type: Int) -> NSCursor {
        switch type {
        case 1: return .crosshair
        case 2: return .pointingHand
        case 3: return .iBeam
        case 6, 13, 15, 18: return .resizeLeftRight
        case 7, 10, 14, 19: return .resizeUpDown
        case 30: return .iBeamCursorForVerticalLayout
        case 32: return .contextualMenu
        case 33: return .dragLink
        case 35, 38, 46: return .operationNotAllowed
        case 36, 48: return .dragCopy
        case 41: return .openHand
        case 42: return .closedHand
        default: return .arrow
        }
    }
}

// MARK: - Drags from the page

/// A drag the page starts (selected text, a link, an image) runs here, from
/// the pane, with the real mouse: begun in the host, a background app, macOS
/// never ended it and the whole window stayed stuck in it. Its data and
/// image come from the host, which hears back how it ended. The pane isn't a
/// drop target, so dropping back onto the page does nothing.
extension BrowserPaneNSView: NSDraggingSource {
    fileprivate func startDrag(_ m: [String: Any]) {
        let items = (m["items"] as? [[String: String]] ?? []).compactMap { types -> NSPasteboardItem? in
            let item = NSPasteboardItem()
            for (type, b64) in types {
                if let d = Data(base64Encoded: b64) { item.setData(d, forType: NSPasteboard.PasteboardType(type)) }
            }
            return item.types.isEmpty ? nil : item
        }
        dragSeq = m["seq"] as? Int ?? 0
        // The button may be up already (a quick flick): nothing to drag then.
        guard let e = dragEvent, e.window === window, NSEvent.pressedMouseButtons & 1 != 0, !items.isEmpty else {
            endDrag(at: NSEvent.mouseLocation, operation: [])
            return
        }
        dragMask = NSDragOperation(rawValue: (m["mask"] as? UInt) ?? NSDragOperation.copy.rawValue)
        var image: NSImage?
        var frame = NSRect(origin: convert(e.locationInWindow, from: nil), size: .zero)
        if let png = (m["png"] as? String).flatMap({ Data(base64Encoded: $0) }), let img = NSImage(data: png) {
            let w = (m["w"] as? Double) ?? img.size.width, h = (m["h"] as? Double) ?? img.size.height
            img.size = NSSize(width: w, height: h)
            image = img
            frame = NSRect(x: (m["x"] as? Double) ?? 0, y: bounds.height - ((m["y"] as? Double) ?? 0) - h, width: w, height: h)
        }
        let dragging = items.enumerated().map { i, item in
            let d = NSDraggingItem(pasteboardWriter: item)
            d.setDraggingFrame(frame, contents: i == 0 ? image : nil)
            return d
        }
        beginDraggingSession(with: dragging, event: e, source: self)
        dragEvent = nil
    }

    func draggingSession(_ session: NSDraggingSession, sourceOperationMaskFor context: NSDraggingContext) -> NSDragOperation {
        dragMask
    }

    func draggingSession(_ session: NSDraggingSession, endedAt screenPoint: NSPoint, operation: NSDragOperation) {
        endDrag(at: screenPoint, operation: operation)
    }

    private func endDrag(at p: NSPoint, operation: NSDragOperation) {
        host.send(["t": "dragEnd", "id": paneID, "seq": dragSeq, "x": p.x, "y": p.y, "op": operation.rawValue])
    }
}

/// Records which item of a menu shown for the page was chosen (-1: none).
private final class MenuPick: NSObject {
    /// Add Note Here's tag: none of Chromium's commands.
    static let addNote = -100
    var chosen = -1
    @objc func pick(_ item: NSMenuItem) { chosen = item.tag }
}

enum BrowserCommand: String { case focusAddress, reload, back, forward, find, findNext, findPrevious, devTools, extensions, clearData }

extension BrowserCommand {
    /// Back, Forward, Reload or Open Location for its action (`Keybinds`, group Browser).
    init?(action: String) {
        switch action {
        case "browser_back": self = .back
        case "browser_forward": self = .forward
        case "browser_reload": self = .reload
        case "browser_focus_address": self = .focusAddress
        default: return nil
        }
    }

    /// From the menu bar, whose items have the shortcut. A menu's shortcut
    /// fires before the focused view's keyDown, so one on a key text fields
    /// use (Back's ⌘←) is handed to the text field that has focus (the
    /// address bar, the find bar, a page shared with you), as if no menu had
    /// it. (A local page has its keys first: BrowserPaneNSView.)
    @MainActor func runFromMenu() {
        if let e = NSApp.currentEvent, e.type == .keyDown, KeyChord(event: e)?.isTextEditingKey == true,
           let r = NSApp.keyWindow?.firstResponder as? NSView, r is NSTextView || r is RemoteBrowserNSView {
            r.keyDown(with: e)
            return
        }
        post()
    }

    /// The menu bar and palette's way to the focused browser pane (its
    /// command in userInfo["command"]).
    static let notification = Notification.Name("HammockBrowserCommand")
    /// For the focused pane in the window you're in (one of its own, or the main one).
    @MainActor func post() {
        NotificationCenter.default.post(name: Self.notification, object: nil,
                                        userInfo: ["command": rawValue, "window": DetachedWindows.shared.keyScope?.id.uuidString ?? ""])
    }
}

/// Over a browser pane whose page is in another window (BrowserHost).
private final class StandbyCover: NSView {
    override init(frame: NSRect) {
        super.init(frame: frame)
        wantsLayer = true
        layer?.backgroundColor = NSColor.windowBackgroundColor.withAlphaComponent(0.85).cgColor
        let title = NSTextField(labelWithString: "Showing in another window")
        title.font = .systemFont(ofSize: 15, weight: .semibold)
        let hint = NSTextField(labelWithString: "Click to show it here")
        hint.font = .systemFont(ofSize: 13)
        hint.textColor = .secondaryLabelColor
        let stack = NSStackView(views: [title, hint])
        stack.orientation = .vertical
        stack.spacing = 4
        stack.translatesAutoresizingMaskIntoConstraints = false
        addSubview(stack)
        NSLayoutConstraint.activate([stack.centerXAnchor.constraint(equalTo: centerXAnchor), stack.centerYAnchor.constraint(equalTo: centerYAnchor)])
    }

    required init?(coder: NSCoder) { fatalError() }

    // Clicks reach the pane under it, which takes the page back.
    override func hitTest(_ point: NSPoint) -> NSView? { nil }
}

/// Over a browser pane whose page is sized for another device (a phone that
/// opened or used it last): who for, under the page.
private final class SizedElsewhereCover: NSView {
    private let title = NSTextField(labelWithString: "")

    var device = "" {
        didSet { title.stringValue = "Sized for \(device)" }
    }

    override init(frame: NSRect) {
        super.init(frame: frame)
        title.font = .systemFont(ofSize: 13, weight: .semibold)
        let hint = NSTextField(labelWithString: "Click to fit this pane")
        hint.font = .systemFont(ofSize: 12)
        hint.textColor = .secondaryLabelColor
        let stack = NSStackView(views: [title, hint])
        stack.orientation = .vertical
        stack.spacing = 2
        stack.edgeInsets = NSEdgeInsets(top: 6, left: 12, bottom: 6, right: 12)
        stack.wantsLayer = true
        stack.layer?.backgroundColor = NSColor.windowBackgroundColor.withAlphaComponent(0.9).cgColor
        stack.layer?.cornerRadius = 8
        stack.translatesAutoresizingMaskIntoConstraints = false
        addSubview(stack)
        NSLayoutConstraint.activate([stack.centerXAnchor.constraint(equalTo: centerXAnchor),
                                     stack.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -16)])
    }

    required init?(coder: NSCoder) { fatalError() }

    // Clicks reach the pane under it, whose page the host gives back to it.
    override func hitTest(_ point: NSPoint) -> NSView? { nil }
}

// MARK: - SwiftUI

struct BrowserView: NSViewRepresentable {
    let paneID: String
    let model: AppModel
    var isFocused: Bool
    var onCommand: (BrowserCommand) -> Void
    var onFound: (Int, Int) -> Void = { _, _ in }
    var onPage: (CGRect?) -> Void = { _ in }

    func makeNSView(context: Context) -> BrowserPaneNSView {
        let v = BrowserPaneNSView(paneID: paneID)
        v.onFocus = { [paneID, model] in model.viewFocused(paneID) }
        v.onCommand = onCommand
        v.onFound = onFound
        v.onPage = onPage
        v.onAddNote = { [paneID, model] p in model.addPin(paneID, at: p) }
        v.onExtensions = { [model] m in BrowserExtensionsUI.handle(model, m) }
        v.isFocusTarget = isFocused
        return v
    }

    func updateNSView(_ v: BrowserPaneNSView, context: Context) {
        v.onCommand = onCommand
        v.onFound = onFound
        v.onPage = onPage
        v.isFocusTarget = isFocused
    }
}

/// A browser pane: address bar over the page.
struct BrowserPaneView: View {
    let model: AppModel
    let paneID: String
    let isFocused: Bool
    @State private var address = ""
    @State private var editing = false
    @FocusState private var addressFocused: Bool
    @State private var addressSelection: TextSelection?
    /// The address bar's suggestions from the Group's history, and what it
    /// last filled in itself (a completion, a suggestion picked with the
    /// arrow keys), which isn't typing.
    @State private var suggestions: AddressSuggestions?
    @State private var filledIn: String?
    @State private var clearingData = false
    @State private var hoveredSuggestion: Int?
    // Find in page (⌘F): its bar, what's searched for, and the results.
    @State private var finding = false
    @State private var findText = ""
    @State private var matches = 0
    @State private var activeMatch = 0
    @FocusState private var findFocused: Bool
    @Environment(\.windowScope) private var windowScope
    /// Where the page is while another device sizes it (nil: the whole view).
    @State private var pageRect: CGRect?

    private var pane: Pane? { model.panes[paneID] }
    private var pageURL: String { pane.map { $0.url == "about:blank" ? "" : $0.url } ?? "" }

    /// In a Group shared with you, the page runs in its host's browser.
    private var remote: WorkspaceGroup? { model.group(ofPane: paneID).flatMap { $0.isRemote ? $0 : nil } }

    var body: some View {
        VStack(spacing: 0) {
            toolbar
                .disabled(remote.map { !$0.canDrive || $0.offline } ?? false)
                .paneHeaderHandle(paneID, model: model)
                .zIndex(1) // its suggestions over the page
            if finding, remote == nil {
                findBar
                    .transition(.move(edge: .top).combined(with: .opacity))
            }
            if let remote {
                RemoteBrowserPane(model: model, group: remote, pane: pane, paneID: paneID)
            } else {
                BrowserView(paneID: paneID, model: model, isFocused: isFocused && !addressFocused && !findFocused,
                            onCommand: { run($0) }, onFound: { matches = $0; activeMatch = $1 }, onPage: { pageRect = $0 })
                    .overlay { AgentPresenceOverlay(model: model, paneID: paneID, isSimulator: false) }
                    .overlay { PinOverlay(model: model, paneID: paneID, area: pageRect, inspects: true) }
            }
        }
        .onReceive(NotificationCenter.default.publisher(for: BrowserCommand.notification)) { n in
            // Only in the window it was meant for (the pane may show in two).
            guard (n.userInfo?["window"] as? String ?? "") == (windowScope?.id.uuidString ?? "") else { return }
            guard isFocused, let raw = n.userInfo?["command"] as? String, let c = BrowserCommand(rawValue: raw) else { return }
            run(c)
        }
        .onChange(of: findText) { _, t in search(t, next: false) }
        .onChange(of: address) { _, text in typed(text) }
        .sheet(isPresented: $clearingData) {
            if let g = model.group(ofPane: paneID) {
                NavigationStack {
                    ClearBrowsingDataForm(model: model, groupID: g.id) { clearingData = false }
                        .navigationTitle("Clear Browsing Data")
                }
                .frame(width: 400, height: 260)
            }
        }
        .onAppear {
            address = pageURL
            // A new, empty browser tab starts in its address bar.
            if pageURL.isEmpty, isFocused { DispatchQueue.main.async { addressFocused = true } }
        }
        // As does a blank page once it's focused (a new tab is shown, then
        // focused): there's nothing else on it to type into.
        .onChange(of: isFocused) { _, f in
            if f, pageURL.isEmpty, remote == nil { DispatchQueue.main.async { addressFocused = true } }
        }
        .onChange(of: pageURL) { _, u in if !addressFocused { address = u } }
        .onChange(of: addressFocused) { _, f in
            if f { model.focus(paneID) } else {
                suggestions?.clear()
                address = pageURL
            }
        }
    }

    private var toolbar: some View {
        HStack(spacing: 2) {
            PaneKindMenu(model: model, paneID: paneID) {
                Image(systemName: "globe").accessibilityLabel("Browser")
            }
            .fixedSize() // only an icon: never squeezed away
            .padding(.trailing, 4)
            button("chevron.left", Keys.hint("Back", "browser_back"), label: "Back", enabled: pane?.canGoBack == true) { run(.back) }
            button("chevron.right", Keys.hint("Forward", "browser_forward"), label: "Forward", enabled: pane?.canGoForward == true) { run(.forward) }
            if pane?.loading == true {
                button("xmark", "Stop", label: "Stop") { model.navigate(paneID, "stop") }
            } else {
                button("arrow.clockwise", Keys.hint("Reload", "browser_reload"), label: "Reload") { run(.reload) }
            }
            TextField("Search or enter address", text: $address, selection: $addressSelection)
                .textFieldStyle(.plain)
                .font(.callout)
                .focused($addressFocused)
                .padding(.horizontal, 8)
                .frame(height: 22)
                .background(RoundedRectangle(cornerRadius: 6).fill(Color.primary.opacity(addressFocused ? 0.09 : 0.05)))
                .overlay(alignment: .topLeading) { suggestionList }
                .onSubmit { go(destination) }
                .onKeyPress(.downArrow) { pick(1) }
                .onKeyPress(.upArrow) { pick(-1) }
                .onKeyPress(.escape) {
                    suggestions?.clear()
                    address = pageURL
                    addressFocused = false
                    NotificationCenter.default.post(name: TerminalNSView.refocus, object: nil)
                    return .handled
                }
                .padding(.leading, 4)
            if remote == nil, !pageURL.hasPrefix("hmk-devtools:") {
                // Those pinned in Chrome's Extensions menu, each opening its popup.
                ForEach(BrowserPins.shared.pinned(paneID), id: \.id) { e in
                    Button {
                        model.focus(paneID)
                        BrowserHost.shared.send(["t": "action", "id": paneID, "ext": e.id])
                    } label: {
                        Image(nsImage: BrowserPins.shared.icon(e))
                            .resizable()
                            .interpolation(.high)
                            .frame(width: 16, height: 16)
                            .frame(width: 24, height: 22)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.borderless)
                    .tooltip(e.name, label: e.name)
                }
                button("puzzlepiece.extension", Keys.hint("Extensions", "browser_extensions"), label: "Extensions") { run(.extensions) }
            }
            pinButton
            ZoomButton(model: model, paneID: paneID) // with Float and Minimise
            PaneCloseButton(model: model, paneID: paneID)
        }
        .padding(.leading, 15) // lined up with the window title, as the terminal's header
        .padding(.trailing, 6)
        .frame(height: 28)
        .background(isFocused ? Color.themeAccent.opacity(0.06) : Color.clear)
    }

    /// Pin Notes, lit while it's on.
    private var pinButton: some View {
        let on = PinMode.shared.isOn(paneID)
        return Button { PinMode.shared.toggle(paneID) } label: {
            Image(systemName: "mappin.and.ellipse")
                .font(.system(size: 12, weight: .medium))
                .foregroundStyle(on ? Color.themeAccent : Color.primary)
                .frame(width: 24, height: 22)
                .contentShape(Rectangle())
        }
        .buttonStyle(.borderless)
        .tooltip(Keys.hint(on ? "Stop Pinning Notes" : "Pin Notes", "pin_notes"), label: "Pin Notes")
    }

    private func button(_ symbol: String, _ help: String, label: String, enabled: Bool = true, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: symbol)
                .font(.system(size: 12, weight: .medium))
                .frame(width: 24, height: 22)
                .contentShape(Rectangle())
        }
        .buttonStyle(.borderless)
        .disabled(!enabled)
        .tooltip(help, label: label)
    }

    private func run(_ c: BrowserCommand) {
        switch c {
        case .focusAddress: addressFocused = true
        case .reload: model.navigate(paneID, "reload")
        case .back: model.navigate(paneID, "back")
        case .forward: model.navigate(paneID, "forward")
        case .find:
            guard remote == nil else { return }
            withAnimation(.snappy(duration: 0.18)) { finding = true }
            DispatchQueue.main.async { findFocused = true }
            if !findText.isEmpty { search(findText, next: false) }
        case .findNext: if finding { search(findText, next: true) } else { run(.find) }
        case .findPrevious: if finding { search(findText, next: true, backward: true) } else { run(.find) }
        case .devTools:
            guard remote == nil, !(pane?.url.hasPrefix("hmk-devtools:") ?? false) else { return }
            Task { await model.showDevTools(paneID) }
        case .clearData:
            if model.canClearBrowsingData(model.group(ofPane: paneID)?.id) { clearingData = true }
        case .extensions:
            // Chrome's own Extensions menu, by the top right of the page.
            guard remote == nil, !(pane?.url.hasPrefix("hmk-devtools:") ?? false) else { return }
            model.focus(paneID)
            BrowserHost.shared.send(["t": "extensions", "id": paneID])
        }
    }

    // MARK: Address bar suggestions

    /// The address bar's text changed: unless it filled that in itself, the
    /// person typed, so it's looked up, and filled in once found when they
    /// added to it (not when they deleted: the completion they deleted).
    private func typed(_ text: String) {
        guard addressFocused else { return }
        if text == filledIn { return }
        filledIn = nil
        guard let groupID = model.group(ofPane: paneID)?.id, !text.isEmpty, text != pageURL else {
            suggestions?.clear()
            return
        }
        let s = suggestions ?? AddressSuggestions(model: model, groupID: groupID)
        suggestions = s
        s.groupID = groupID
        let before = s.typed
        let grew = text.count > before.count && text.lowercased().hasPrefix(before.lowercased())
        s.update(text, grew: grew) { full in
            guard address == text, addressFocused else { return }
            fill(full, selectingFrom: text.count)
        }
    }

    /// Shows text the address bar filled in, with what follows from
    /// selected (so typing on replaces it).
    private func fill(_ text: String, selectingFrom: Int) {
        filledIn = text
        address = text
        let start = text.index(text.startIndex, offsetBy: min(selectingFrom, text.count))
        addressSelection = TextSelection(range: start..<text.endIndex)
    }

    /// Up or down the suggestions (the arrow keys), showing the one picked,
    /// or what was typed again past either end.
    private func pick(_ by: Int) -> KeyPress.Result {
        guard let s = suggestions, !s.entries.isEmpty else { return .ignored }
        let text = s.move(by).map { AddressCompletion.display($0) } ?? s.typed
        fill(text, selectingFrom: text.count)
        return .handled
    }

    /// Where Return goes: the suggestion picked, or the page (or site) the
    /// address bar filled in, with its own scheme, or else what was typed.
    private var destination: String {
        guard let s = suggestions else { return address }
        if let h = s.highlighted, s.entries.indices.contains(h) { return s.entries[h].url }
        return AddressCompletion.url(for: address, in: s.entries.map(\.url)) ?? address
    }

    private func go(_ url: String) {
        suggestions?.clear()
        model.navigate(paneID, "load", url: url)
        addressFocused = false
        NotificationCenter.default.post(name: TerminalNSView.refocus, object: nil)
    }

    /// The suggestions, under the address bar, over the page.
    @ViewBuilder private var suggestionList: some View {
        if addressFocused, let s = suggestions, !s.entries.isEmpty {
            VStack(spacing: 0) {
                ForEach(Array(s.entries.enumerated()), id: \.offset) { i, e in
                    let on = s.highlighted == i
                    AddressSuggestionRow(e, highlighted: on)
                        .font(.callout)
                        .foregroundStyle(on ? Color.white : Color.primary)
                        .padding(.horizontal, 8)
                        .padding(.vertical, 4)
                        .background(RoundedRectangle(cornerRadius: 5).fill(
                            on ? Color.themeAccent : hoveredSuggestion == i ? Color.primary.opacity(0.08) : Color.clear))
                        .onHover { hoveredSuggestion = $0 ? i : (hoveredSuggestion == i ? nil : hoveredSuggestion) }
                        .onTapGesture { go(e.url) }
                }
            }
            .padding(4)
            .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 8))
            .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(.separator))
            .shadow(color: .black.opacity(0.2), radius: 8, y: 3)
            .fixedSize(horizontal: false, vertical: true)
            .offset(y: 26)
        }
    }

    // MARK: Find in page

    /// Searches the page: a new search as the text changes, else the next
    /// (or previous) match.
    private func search(_ text: String, next: Bool, backward: Bool = false) {
        guard finding else { return }
        if text.isEmpty {
            BrowserHost.shared.send(["t": "stopFind", "id": paneID, "clear": true])
            matches = 0
            activeMatch = 0
            return
        }
        BrowserHost.shared.send(["t": "find", "id": paneID, "text": text, "next": next, "backward": backward])
    }

    private func endFind() {
        // The match stays selected, as in Safari and Chrome.
        BrowserHost.shared.send(["t": "stopFind", "id": paneID, "clear": false])
        withAnimation(.snappy(duration: 0.18)) { finding = false }
        findFocused = false
        NotificationCenter.default.post(name: TerminalNSView.refocus, object: nil)
    }

    private var findBar: some View {
        HStack(spacing: 6) {
            Image(systemName: "magnifyingglass").font(.system(size: 11, weight: .medium)).foregroundStyle(.secondary)
            TextField("Find in page", text: $findText)
                .textFieldStyle(.plain)
                .font(.callout)
                .focused($findFocused)
                .onSubmit { search(findText, next: true, backward: NSEvent.modifierFlags.contains(.shift)) }
                .onKeyPress(.escape) { endFind(); return .handled }
            if !findText.isEmpty {
                Text(matches == 0 ? "Not found" : "\(activeMatch) of \(matches)")
                    .font(.caption)
                    .monospacedDigit()
                    .foregroundStyle(matches == 0 ? Color.red.opacity(0.8) : .secondary)
            }
            button("chevron.up", Keys.hint("Previous", "find_previous"), label: "Previous Match", enabled: matches > 0) { search(findText, next: true, backward: true) }
            button("chevron.down", Keys.hint("Next", "find_next"), label: "Next Match", enabled: matches > 0) { search(findText, next: true) }
            Button("Done") { endFind() }
                .buttonStyle(.borderless)
                .font(.callout)
                .padding(.leading, 2)
        }
        .padding(.leading, 15)
        .padding(.trailing, 8)
        .frame(height: 30)
        .background(Color.primary.opacity(0.04))
        .overlay(alignment: .bottom) { Divider() }
    }
}

/// A page open in the host's browser, in a Group shared with you: what it
/// is and where it's got to, live. Drivers steer it from the toolbar above;
/// anyone can open it in their own browser.
struct RemotePageCard: View {
    let model: AppModel
    let group: WorkspaceGroup
    let pane: Pane?

    var body: some View {
        let host = model.people[group.hostUserID]
        VStack(spacing: 14) {
            Favicon(url: pane?.faviconURL ?? "", size: 40)
            VStack(spacing: 4) {
                Text(pane.map { $0.title.isEmpty ? "Untitled page" : $0.title } ?? "")
                    .font(.title3.weight(.semibold))
                    .multilineTextAlignment(.center)
                    .lineLimit(2)
                Text(pane?.url ?? "")
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .truncationMode(.middle)
                    .textSelection(.enabled)
                if pane?.loading == true {
                    ProgressView().controlSize(.small).padding(.top, 4)
                }
            }
            Text((host.map { "Open in \($0.name)'s browser on \($0.deviceName)." } ?? "Open in its host's browser.")
                + (group.canDrive ? " The controls above steer it." : ""))
            if let url = pane.flatMap({ URL(string: $0.url) }), url.scheme?.hasPrefix("http") == true {
                Button("Open in Your Browser") { NSWorkspace.shared.open(url) }
                    .buttonStyle(.borderedProminent)
            }
        }
        .foregroundStyle(.primary)
        .font(.callout)
        .multilineTextAlignment(.center)
        .padding(32)
        .frame(maxWidth: 460)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .opacity(group.offline ? 0.5 : 1)
    }
}

/// A browser pane's page, for Open in Default Browser and Copy Address (the
/// pane's menus, the Pane menu and the palette).
@MainActor
enum BrowserPage {
    /// The page's address, if it's a web page or file (not a blank page or DevTools).
    static func url(_ model: AppModel, _ paneID: String?) -> URL? {
        guard let p = paneID.flatMap({ model.panes[$0] }), p.kind == .browser,
              let url = URL(string: p.url), let scheme = url.scheme?.lowercased(),
              ["http", "https", "file"].contains(scheme) else { return nil }
        return url
    }

    static func openInDefaultBrowser(_ model: AppModel, _ paneID: String?) {
        guard let url = url(model, paneID) else { return }
        NSWorkspace.shared.open(url)
    }

    /// Whether Clear Browsing Data… is offered for a pane: a browser pane in
    /// a Group of yours (not DevTools).
    static func canClearData(_ model: AppModel, _ paneID: String?) -> Bool {
        guard let p = paneID.flatMap({ model.panes[$0] }), p.kind == .browser, !p.url.hasPrefix("hmk-devtools:") else { return false }
        return model.canClearBrowsingData(model.group(ofPane: p.id)?.id)
    }

    /// Asks which of the pane's Group's browsing data to clear (its pane
    /// shows the sheet: focused first, for a pane's own menu).
    static func clearData(_ model: AppModel, _ paneID: String?) {
        guard let paneID, canClearData(model, paneID) else { return }
        model.focus(paneID)
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.15) { BrowserCommand.clearData.post() }
    }

    static func copyAddress(_ model: AppModel, _ paneID: String?) {
        guard let url = url(model, paneID) else { return }
        let pb = NSPasteboard.general
        pb.clearContents()
        pb.setString(url.absoluteString, forType: .string)
        model.showToast("Address copied")
    }
}
