import AppKit
import ScreenCaptureKit
import HammockKit

/// Dev aid: HMK_DEBUG_DIRECTOR=/path/file lets a script direct the window,
/// for the README's demo (`scripts/readme-demo`), without real clicks or
/// keys. The app reads lines appended to the file, one command each, for
/// what `hmk` can't do (it makes the panes; `hmk focus` goes by a
/// hammock:// link, which another copy of Hammock might take):
///
///	collapse NAME | expand NAME   a Group, by name, as clicking its header does
///	focus PANE                    shows that pane, as clicking its notification does
///	groupfocus NAME | groupfocus off  Focus on a Group, by name, or off, as its menu does
///	zoom N                        zooms (or unzooms) the selected tab's Nth pane
///	palette [TEXT]                opens the command palette, typing TEXT into it
///	palette close
///	profile NAME|DEVICE           your name and this Mac's, as Settings ▸ Sharing sets them
///	drag [SECONDS]                resizes the window every frame and reports how it kept up (ResizeDrag)
///	finish-setup                  finishes onboarding, as its last button does
///	agentview PANE                that pane in its agent view, as the header's toggle does
///	agent show|toggle ID          that row at the top of the agent view; open or close it, as a click does
///	agent end | agent list FILE   to its end; its rows, one a line, to FILE (AgentDebug)
///	find PANE TEXT|next|previous|close  that pane's find bar open, looking for TEXT; or Next, Previous, Done
///	prompt previous|next          the focused pane's Previous or Next Prompt, as the View menu's go
///	size W H                      the window's content this size
///	appearance light|dark|auto    the app's appearance (the config's, as Settings sets it)
///	theme NAME                    the app's theme, by name, as Settings ▸ Theme picks it
///	themes PATH                   the themes' names, one a line, in Settings' order, to PATH
///	capture PATH                  the window as drawn, to PATH.png (needs Screen Recording)
///	panel PATH                    β's floating panel (a tab's preview) as drawn, to PATH.png
///	screen PATH                   the whole display (floating panels too), to PATH.png
///	burst PATH SECONDS [COMMAND]  frames for SECONDS, to PATH-NN.png, running COMMAND after the first
///	hit X,Y PATH                  what a click at (X, Y) in the window (from its top left) lands on, and whether it'd move the window, to PATH
///	responder PATH                the key window's first responder (its class), to PATH
///	pins on|off PANE              Pin Notes on or off there, as Pane ▸ Pin Notes does
///	pins point PANE X Y           a pointer at (X, Y) (fractions of the page), hovering as the mouse does; "pins point PANE" hides it
///	pins add PANE X Y NOTE        a pin there with that note, as a click and typing do
///	pins send PANE                Send, as the bar's button does
///	sidebar scroll Y               scrolls the sidebar's Groups list to Y points from its top, as the wheel does
///	sidebar dump PATH             its scroll view's frame (in the window), insets and scroll, to PATH
///	sidebar clamp                 fits the list's table to its rows and its scroll within them, as Focus does after it changes
///	typing N                      types N characters in the message box shown, then deletes them, and reports the main thread's time a key to stderr
///	cpu SECONDS                   reports the main thread's time a second over SECONDS, to stderr
///	wait SECONDS
@MainActor enum DebugDirector {
    /// What the palette's search field should hold, set as it's typed.
    static var paletteQuery: ((String) -> Void)?

    static func startIfRequested() {
        guard let path = ProcessInfo.processInfo.environment["HMK_DEBUG_DIRECTOR"], !path.isEmpty else { return }
        // Lines written before launch count too: it waits for the daemon's
        // state, then reads the file from its start.
        if !FileManager.default.fileExists(atPath: path) { FileManager.default.createFile(atPath: path, contents: nil) }
        var offset = 0
        Task { @MainActor in
            while !(AppModelRegistry.shared?.connected ?? false) || AppModelRegistry.shared?.groups.isEmpty != false {
                try? await Task.sleep(for: .milliseconds(100))
            }
            while true {
                try? await Task.sleep(for: .milliseconds(100))
                guard let data = FileManager.default.contents(atPath: path), data.count > offset else { continue }
                let text = String(decoding: data[offset...], as: UTF8.self)
                guard let end = text.lastIndex(of: "\n") else { continue }
                offset += text[..<end].utf8.count + 1
                for line in text[..<end].split(separator: "\n") { await run(String(line)) }
            }
        }
    }

    private static var mainWindow: NSWindow? { NSApp.windows.first { $0.isVisible && $0.contentView != nil && $0.styleMask.contains(.titled) } }

    private static func write(_ image: CGImage, to path: String) {
        try? NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: path))
    }

    private static func failed(_ line: String) {
        FileHandle.standardError.write(Data("HammockDirector: couldn't capture the window (\(line)): is the screen awake, and has β Screen Recording?\n".utf8))
    }

    private static func paneDrag(_ arg: String, model m: AppModel) async {
        var a = arg.split(separator: " ").map(String.init)
        let esc = a.last == "esc"
        if esc { a.removeLast() }
        guard a.count >= 3, let n = Int(a[0]), let seconds = Double(a[1]), let w = mainWindow,
              let tab = m.selectedTabID.flatMap({ m.tabs[$0] }), let area = PaneDrag.shared.areas[tab.id] else { return }
        let ids = AppModel.paneIDs(tab.layout)
        guard n >= 1, n <= ids.count else { return }
        let rect = tab.layout.rects(in: CGRect(origin: .zero, size: area.size), gap: PaneLook.gap).first { $0.0 == ids[n - 1] }?.1 ?? .zero
        let start = CGPoint(x: area.minX + rect.minX + min(80, rect.width / 3), y: area.minY + rect.minY + 14)
        let points = [start] + a.dropFirst(2).compactMap { p -> CGPoint? in
            let xy = p.split(separator: ",").compactMap { Double($0) }
            return xy.count == 2 ? CGPoint(x: xy[0], y: xy[1]) : nil
        }
        PaneDrag.shared.start(ids[n - 1], model: m, at: start, in: w, following: false)
        let frames = max(Int(seconds * 60), 1), legs = points.count - 1
        var last = CACurrentMediaTime(), gaps: [Double] = []
        for f in 1...frames {
            try? await Task.sleep(for: .seconds(1.0 / 60))
            let now = CACurrentMediaTime()
            gaps.append((now - last) * 1000)
            last = now
            // Each leg eased in and out, as a hand moves.
            let t = Double(f) / Double(frames) * Double(legs)
            let i = min(Int(t), legs - 1), u = t - Double(i)
            let e = u * u * (3 - 2 * u)
            let p = CGPoint(x: points[i].x + (points[i + 1].x - points[i].x) * e, y: points[i].y + (points[i + 1].y - points[i].y) * e)
            PaneDrag.shared.move(to: p)
        }
        if esc { PaneDrag.shared.cancel() } else { PaneDrag.shared.drop() }
        // How the main thread kept up: a step every 1/60 s, or later.
        let sorted = gaps.sorted()
        let over = gaps.filter { $0 > 33 }.count
        let late = gaps.reduce(0) { $0 + max(0, $1 - 1000.0 / 60) }
        let line = String(format: "PaneDrag: %d steps, median %.1f ms, p95 %.1f, max %.1f, %d over 33 ms, %.0f ms late in all\n",
                          gaps.count, sorted[sorted.count / 2], sorted[sorted.count * 95 / 100], sorted.last ?? 0, over, late)
        FileHandle.standardError.write(Data(line.utf8))
    }

    /// The main thread's own CPU time: what else the Mac is doing doesn't count.
    private static func mainThreadMs() -> Double { Double(clock_gettime_nsec_np(CLOCK_THREAD_CPUTIME_ID)) / 1e6 }

    private static func report(_ text: String) { FileHandle.standardError.write(Data(text.utf8)) }

    /// typing N: N characters typed into the message box that's showing, one
    /// every 60 ms, then deleted: what each cost the main thread, SwiftUI's
    /// update and layout after it included.
    private static func typing(_ n: Int) async {
        func box(_ v: NSView) -> NSTextView? {
            if let t = v as? NSTextView, "\(type(of: t))".contains("Composer"), !t.isHiddenOrHasHiddenAncestor { return t }
            return v.subviews.lazy.compactMap(box).first
        }
        guard n > 0, let t = mainWindow?.contentView.flatMap(box) else { return report("typing: no message box showing\n") }
        t.window?.makeFirstResponder(t)
        let words = Array("the quick brown fox jumps over the lazy dog ")
        var costs: [Double] = []
        for i in 0..<n {
            let start = mainThreadMs()
            t.insertText(String(words[i % words.count]), replacementRange: NSRange(location: NSNotFound, length: 0))
            try? await Task.sleep(for: .milliseconds(60))
            costs.append(mainThreadMs() - start)
        }
        for _ in 0..<n { t.deleteBackward(nil) }
        let s = RenderBench.Stats(costs)
        report(String(format: "typing: %d keys, main thread ms a key: p50 %.2f p99 %.2f mean %.2f\n", n, s.p50, s.p99, s.mean))
    }

    private static func run(_ line: String) async {
        let parts = line.split(separator: " ", maxSplits: 1).map(String.init)
        guard let verb = parts.first, let m = AppModelRegistry.shared else { return }
        let arg = parts.count > 1 ? parts[1] : ""
        switch verb {
        case "hit":
            // hit X,Y PATH: what a click there (window, from the top left)
            // lands on, and whether each view up from it moves the window.
            let a = arg.split(separator: " ").map(String.init)
            let xy = a[0].split(separator: ",").compactMap { Double($0) }
            guard a.count == 2, xy.count == 2, let w = mainWindow, let frame = w.contentView?.superview else { return failed(line) }
            let p = NSPoint(x: xy[0], y: frame.bounds.height - xy[1])
            var text = ""
            var v = frame.hitTest(p)
            while let view = v {
                text += "\(type(of: view)) movesWindow=\(view.mouseDownCanMoveWindow) opaque=\(view.isOpaque)\n"
                v = view.superview
            }
            try? text.write(toFile: a[1], atomically: true, encoding: .utf8)
        case "collapse", "expand":
            guard let g = m.groups.first(where: { $0.name == arg }) else { return }
            GroupCollapse.set([g.id], collapsed: verb == "collapse")
        case "focus":
            m.reveal(paneID: arg)
        case "groupfocus":
            FocusMotion.set(m, arg == "off" ? nil : m.groups.first { $0.name == arg }?.id)
        case "profile":
            let p = arg.split(separator: "|", maxSplits: 1).map(String.init)
            guard p.count == 2 else { return }
            await m.setProfile(name: p[0], avatar: nil, deviceName: p[1])
        case "zoom":
            guard let n = Int(arg), let tab = m.selectedTabID.flatMap({ m.tabs[$0] }) else { return }
            let ids = AppModel.paneIDs(tab.layout)
            if n >= 1, n <= ids.count { PaneZoom.shared.toggle(ids[n - 1], model: m) }
        case "agentview":
            AgentModes.shared.set(arg, true)
        case "find":
            let a = arg.split(separator: " ", maxSplits: 1).map(String.init)
            guard let pane = a.first else { return }
            PaneFind.debug(pane, a.count > 1 ? a[1] : "")
        case "agent":
            let a = arg.split(separator: " ", maxSplits: 1).map(String.init)
            guard let cmd = a.first else { return }
            AgentDebug.send(cmd, a.count > 1 ? a[1] : "")
        case "prompt":
            guard PaneActions.canGoToPrompt(m, m.paneHere) else { return report("prompt: none in the focused pane\n") }
            PaneActions.goToPrompt(m, m.paneHere, arg == "next" ? .next : .previous)
        case "size":
            let a = arg.split(separator: " ").compactMap { Double($0) }
            guard a.count == 2, let w = mainWindow else { return }
            w.setContentSize(NSSize(width: a[0], height: a[1]))
        case "appearance":
            // As Settings sets it (the config's appearance), which the window follows.
            AppConfig.shared.setAppearance(AppConfig.Appearance(rawValue: arg) ?? .auto)
        case "theme":
            // As Settings ▸ Theme picks one (the config's app-theme), by name: `theme Tokyo Night`.
            guard AppTheme.named(arg) != nil else {
                return FileHandle.standardError.write(Data("HammockDirector: no theme \(arg)\n".utf8))
            }
            AppConfig.shared.setAppTheme(arg)
        case "themes":
            // The themes' names, one a line, in Settings' order, to the file given.
            try? AppTheme.all.map(\.name).joined(separator: "\n").write(toFile: arg, atomically: true, encoding: .utf8)
        case "responder":
            let r = (NSApp.keyWindow ?? mainWindow)?.firstResponder
            try? (r.map { "\(type(of: $0))" } ?? "none").write(toFile: arg, atomically: true, encoding: .utf8)
        case "pins":
            let a = arg.split(separator: " ", maxSplits: 4).map(String.init)
            guard a.count >= 2 else { return }
            let pane = a[1]
            let point = a.count >= 4 ? Double(a[2]).flatMap { x in Double(a[3]).map { CGPoint(x: x, y: $0) } } : nil
            switch a[0] {
            case "on", "off": PinMode.shared.set(pane, a[0] == "on")
            case "point": PinPointer.shared.set(pane, point)
            case "add":
                guard let p = point else { return }
                let note = a.count > 4 ? a[4] : ""
                await m.pinCommand(pane) { $0.action = .add; $0.x = Double(p.x); $0.y = Double(p.y); $0.note = note }
            case "send": m.sendPins(pane)
            default: break
            }
        case "sidebar":
            sidebar(arg)
        case "wait":
            try? await Task.sleep(for: .seconds(Double(arg) ?? 1))
        case "capture":
            guard let w = mainWindow, let image = await DebugSnapshot.grabWindow(w) else { return failed(line) }
            write(image, to: arg + ".png")
        case "panel":
            // β's floating panel (a tab's preview), and only it.
            guard let w = NSApp.windows.first(where: { $0.isVisible && $0 !== mainWindow && !$0.styleMask.contains(.titled) && $0.frame.width > 100 }),
                  let image = await DebugSnapshot.grabWindow(w) else { return failed(line) }
            write(image, to: arg + ".png")
        case "screen":
            guard let content = try? await SCShareableContent.excludingDesktopWindows(false, onScreenWindowsOnly: true),
                  let d = content.displays.first else { return failed(line) }
            let config = SCStreamConfiguration()
            config.width = d.width * 2
            config.height = d.height * 2
            guard let image = try? await SCScreenshotManager.captureImage(contentFilter: SCContentFilter(display: d, excludingWindows: []), configuration: config)
            else { return failed(line) }
            write(image, to: arg + ".png")
        case "burst":
            let a = arg.split(separator: " ", maxSplits: 2).map(String.init)
            guard a.count >= 2, let seconds = Double(a[1]), let w = mainWindow else { return }
            let start = Date()
            var n = 0, times: [String] = []
            while Date().timeIntervalSince(start) < seconds {
                guard let image = await DebugSnapshot.grabWindow(w) else { return failed(line) }
                times.append(String(format: "%02d %.3f", n, Date().timeIntervalSince(start)))
                write(image, to: String(format: "%@-%02d.png", a[0], n))
                if n == 0, a.count > 2 { await run(a[2]) }
                n += 1
            }
            try? times.joined(separator: "\n").write(toFile: a[0] + "-times.txt", atomically: true, encoding: .utf8)
        case "finish-setup":
            Onboarding.shared.finish()
        case "drag":
            await ResizeDrag.run(seconds: Double(arg) ?? 4)
        case "typing":
            await typing(Int(arg) ?? 60)
        case "cpu":
            // cpu SECONDS: what the main thread uses, left alone.
            let seconds = Double(arg) ?? 5, start = mainThreadMs()
            try? await Task.sleep(for: .seconds(seconds))
            report(String(format: "cpu: %.2f ms a second\n", (mainThreadMs() - start) / seconds))
        case "pane":
            // pane float|dock|minimise|restore N: the selected tab's Nth pane
            // (in the splits, then the floats), moved as the menus move it.
            let w = arg.split(separator: " ").map(String.init)
            guard w.count == 2, let n = Int(w[1]), let tab = m.selectedTabID.flatMap({ m.tabs[$0] }) else { break }
            let ids = AppModel.paneIDs(tab.layout) + tab.floating.map(\.paneID)
            guard ids.indices.contains(n - 1) else { break }
            let id = ids[n - 1]
            switch w[0] {
            case "float", "dock": FloatMotion.shared.toggle(m, id)
            case "minimise": FloatMotion.shared.minimise(m, id)
            case "restore": FloatMotion.shared.restore(m, id)
            default: break
            }
        case "panedrag":
            // panedrag N SECONDS X,Y [X,Y...] [esc]: the selected tab's Nth
            // pane held by its header and moved through the points (in the
            // window) as a hand would, every frame, then let go (or Escape).
            // Not awaited, so a burst can watch it.
            Task { await paneDrag(arg, model: m) }
        case "palette" where arg == "close":
            PaletteState.shared.isOpen = false
        case "palette":
            if !PaletteState.shared.isOpen { PaletteState.shared.open(.commands) }
            try? await Task.sleep(for: .milliseconds(400))
            var typed = ""
            for c in arg {
                typed.append(c)
                paletteQuery?(typed)
                try? await Task.sleep(for: .milliseconds(90))
            }
        default:
            FileHandle.standardError.write(Data("HammockDirector: unknown command \(line)\n".utf8))
        }
    }
}

extension DebugDirector {
    /// The sidebar's Groups list: the visible table nearest the window's
    /// leading edge (Sessions' sits off to the side while Groups shows).
    private static var sidebarScroll: NSScrollView? {
        guard let root = mainWindow?.contentView else { return nil }
        var found: [NSScrollView] = []
        func walk(_ v: NSView) {
            if let t = v as? NSTableView, let s = t.enclosingScrollView, !s.isHiddenOrHasHiddenAncestor { found.append(s) }
            v.subviews.forEach(walk)
        }
        walk(root)
        return found.min { $0.convert($0.bounds, to: nil).minX < $1.convert($1.bounds, to: nil).minX }
    }

    static func sidebar(_ arg: String) {
        let p = arg.split(separator: " ", maxSplits: 1).map(String.init)
        guard let verb = p.first, let s = sidebarScroll else { return }
        let arg = p.count > 1 ? p[1] : ""
        switch verb {
        case "scroll":
            let y = (Double(arg) ?? 0) - s.contentInsets.top
            s.contentView.setBoundsOrigin(NSPoint(x: 0, y: y))
            s.reflectScrolledClipView(s.contentView)
        case "clamp":
            if let t = s.documentView as? NSTableView { SidebarScroller.clamp(t) }
        case "dump":
            let f = s.convert(s.bounds, to: nil)
            let h = s.window?.contentView?.bounds.height ?? 0
            var text = "frame(top-left) x=\(f.minX) y=\(h - f.maxY) w=\(f.width) h=\(f.height)\ninsets top=\(s.contentInsets.top) bottom=\(s.contentInsets.bottom) auto=\(s.automaticallyAdjustsContentInsets)\nscroll y=\(s.contentView.bounds.minY) clip h=\(s.contentView.bounds.height)\n"
            text += "document \(s.documentView.map { "\(type(of: $0)) h=\($0.frame.height)" } ?? "none")\n"
            if let t = s.documentView as? NSTableView ?? s.documentView?.subviews.compactMap({ $0 as? NSTableView }).first {
                let last = t.numberOfRows > 0 ? t.rect(ofRow: t.numberOfRows - 1).maxY : 0
                text += "table rows=\(t.numberOfRows) h=\(t.frame.height) lastRowMaxY=\(last) visibleRows=\(t.rows(in: t.visibleRect))\n"
            }
            try? text.write(toFile: arg, atomically: true, encoding: .utf8)
        default: break
        }
    }
}
