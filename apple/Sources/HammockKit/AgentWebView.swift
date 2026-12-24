import SwiftUI
import WebKit
import ImageIO
import UniformTypeIdentifiers
#if canImport(AppKit)
import AppKit
#else
import UIKit
#endif

// The agent view's conversation, drawn by a web page (agent.html, built from
// apple/Editor/src/agent.js), as Android's is too. The session (AgentSession)
// is the model: this sends the page the rows that changed since it last did,
// with what they show worked out here (tool summaries, diffs' lines), and the
// platform's own colours, text sizes and SF Symbols. The page owns the
// scrolling; the composer and prompt cards are native, floating over it (its
// bottom inset).

/// What the page is drawn with, from the conversation view.
struct AgentWebStyle: Equatable {
    var fonts: AgentFonts
    var accent: Color
    var bubble: Color
    var canOpenDiff: Bool
    var agentName: String
    /// Pictured for a tab's preview: no scroller.
    var preview = false
    /// Light or dark, as what it's drawn on is (AgentBackdrop), not the
    /// web view's own appearance.
    var dark = false
}

@MainActor
final class AgentWebBridge: NSObject, WKScriptMessageHandler, WKNavigationDelegate {
    let webView: WKWebView
    private(set) var session: AgentSession?
    private(set) var ready = false
    private var page: URL?
    private var style: AgentWebStyle?
    /// What the page has: each row as it was sent, in order, and the rest.
    private var sentItems: [String: AgentItem] = [:]
    private var sentOrder: [String] = []
    /// The tools of the runs the page has, by id: one that hasn't changed
    /// goes as its id alone (a long run otherwise sends every call it has
    /// each time one changes).
    private var sentTools: [String: AgentBlock] = [:]
    /// Who the messages from other agents were shown as from, by row: a pane
    /// renamed since (or closed) has its messages sent again.
    private var sentSenders: [String: AgentSenderLabel] = [:]
    private var sentTail: NSDictionary?
    private var sentMeta: NSDictionary?
    private var sentPending = 0
    /// Replies already shown arriving (revealed once, not again when redrawn).
    private var revealed: Set<String> = []
    private var insets: (top: CGFloat, bottom: CGFloat) = (-1, -1)
    private var scheduled = false

    var onLink: ((URL) -> Void)?
    var onOpenDiff: ((String) -> Void)?
    /// The web view joined a window or changed size (AgentWebHost measures the bars again).
    var onPlaced: (() -> Void)?
    /// A picture or video to open: its session, ref, file name and whether it's a video.
    var onOpenImage: ((AgentSession, String, String, Bool) -> Void)?
    #if os(macOS)
    /// The message box that pictures and movies dropped on the page go to
    /// (nil: none, so WebKit has the drop).
    var dropTarget: (() -> ComposerTextController?)? {
        get { (webView as? AgentPageView)?.dropTarget }
        set { (webView as? AgentPageView)?.dropTarget = newValue }
    }
    #endif

    override init() {
        let conf = WKWebViewConfiguration()
        let ucc = WKUserContentController()
        conf.userContentController = ucc
        BundledFonts.addFontFaces(to: ucc, page: "agent")
        // No Writing Tools button by a selection: the conversation is read, not edited.
        if #available(macOS 15.0, iOS 18.0, *) { conf.writingToolsBehavior = .none }
        WebProcesses.name(conf, .agentView)
        let pageView = AgentPageView(frame: .zero, configuration: conf)
        webView = pageView
        super.init()
        WebProcesses.track(pageView) { [weak self] in self?.session?.paneID }
        ucc.add(AgentWeakHandler(self), name: "hammock")
        webView.navigationDelegate = self
        // In a window, or resized: where the bars are over it can be measured
        // now (it can't before it has a window, which is when SwiftUI first
        // lays it out).
        pageView.onPlaced = { [weak self] joined in
            self?.onPlaced?()
            #if os(macOS)
            if joined { self?.reapplyObscured() }
            #else
            // WebKit makes the conversation's scroll view once the page is
            // shown, which for one loaded ahead (the spare) is long after it
            // was ready: its indicator's insets go to it then.
            if joined {
                for after in [0.1, 0.5, 1.5] {
                    DispatchQueue.main.asyncAfter(deadline: .now() + after) { [weak self] in self?.applyIndicators() }
                }
            }
            #endif
        }
        #if os(macOS)
        webView.setValue(false, forKey: "drawsBackground")
        #else
        webView.isOpaque = false
        webView.backgroundColor = .clear
        webView.scrollView.backgroundColor = .clear
        // The page pads itself for the bars (setInsets): none of UIKit's too.
        webView.scrollView.contentInsetAdjustmentBehavior = .never
        // The page doesn't scroll: its conversation does, in an element of its own (agent.js).
        webView.scrollView.isScrollEnabled = false
        // Nor does the status bar's tap go to it: its slot takes it (StatusBarTap).
        webView.scrollView.scrollsToTop = false
        webView.scrollView.bounces = false
        webView.scrollView.showsHorizontalScrollIndicator = false
        webView.allowsLinkPreview = false
        // Soft edges under the bars, as the native conversation has (agentSoftEdges).
        if #available(iOS 26.0, *) {
            webView.scrollView.topEdgeEffect.style = .soft
            webView.scrollView.bottomEdgeEffect.style = .soft
        }
        #endif
        #if DEBUG
        webView.isInspectable = true
        #endif
        if let url = Self.pageFile {
            page = url
            webView.loadFileURL(url, allowingReadAccessTo: url.deletingLastPathComponent())
        }
    }

    /// The page itself (the tests' is the one in the repo).
    static var pageFile = Bundle.main.url(forResource: "agent", withExtension: "html")

    // MARK: From the view

    func attach(_ s: AgentSession) {
        guard s !== session else { return }
        session = s
        WebProcesses.changed()
        resetSent()
        if ready { push(replace: true) }
        observe()
    }

    func configure(_ st: AgentWebStyle) {
        guard st != style else { return }
        style = st
        if ready { call("hammock.configure(c)", ["c": Self.config(st)]) }
    }

    /// How much of the page the bars cover, at the top (the navigation bar)
    /// and the bottom (the message box, the keyboard).
    func setInsets(top: CGFloat, bottom: CGFloat) {
        var t = max(0, top.rounded()), b = max(0, bottom.rounded())
        #if os(iOS)
        indicators = UIEdgeInsets(top: t, left: 0, bottom: b, right: 0)
        applyIndicators()
        #endif
        #if os(macOS)
        // The web view keeps clear of the bars itself, as a SwiftUI scroll
        // view's safe area does: the page lays out between them and scrolls
        // under them, and its scroller stops at them.
        if #available(macOS 26.0, *) {
            obscured = (t, b)
            applyObscured()
            t = 0; b = 0
        }
        #endif
        guard t != insets.top || b != insets.bottom else { return }
        insets = (t, b)
        if ready { call("hammock.setInsets(i)", ["i": ["top": t, "bottom": b]]) }
    }

    #if os(macOS)
    /// The bars' insets, which WebKit forgets when the view leaves its window
    /// (a renderer switched, a pane moved): set again when it's back.
    private var obscured: (top: CGFloat, bottom: CGFloat) = (0, 0)

    /// `force`: set again even if WebKit says it has them. It reports what
    /// it was given, not what it uses: set before the view had a window (a
    /// renderer just switched on), they're kept but not applied.
    func applyObscured(force: Bool = false) {
        guard #available(macOS 26.0, *) else { return }
        let now = webView.obscuredContentInsets
        guard force || now.top != obscured.top || now.bottom != obscured.bottom else { return }
        if force { webView.obscuredContentInsets = NSEdgeInsetsZero }
        webView.obscuredContentInsets = NSEdgeInsets(top: obscured.top, left: 0, bottom: obscured.bottom, right: 0)
    }

    /// Set again once the view has settled in its first window (WebKit keeps
    /// insets set before that but doesn't use them). Not when it comes back
    /// to one: it has them, and clearing them moved the page.
    private var placed = false
    private func reapplyObscured() {
        guard !placed else { return applyObscured() }
        placed = true
        DispatchQueue.main.async { [weak self] in self?.applyObscured(force: true) }
    }
    #endif

    #if os(iOS)
    /// The bars over the page, for the conversation's scroll indicator.
    private var indicators = UIEdgeInsets.zero

    /// The conversation scrolls in an element of its own, which WebKit backs
    /// with a scroll view of its own: its indicator keeps between the bars, as
    /// the native one does (the page's padding is what keeps the rows clear).
    func applyIndicators() {
        func walk(_ v: UIView) {
            for sub in v.subviews {
                if let sv = sub as? UIScrollView, sv.verticalScrollIndicatorInsets != indicators {
                    sv.verticalScrollIndicatorInsets = indicators
                }
                walk(sub)
            }
        }
        walk(webView.scrollView)
    }
    #endif

    /// In front (shown) or parked: parked, its animations wait (Working…'s
    /// sparkle and shimmer, spinners), so a page out of sight draws only
    /// what changes.
    func setFront(_ front: Bool) { if ready { call("hammock.setFront(f)", ["f": front]) } }

    #if os(iOS)
    /// The status bar tapped: the conversation to its top.
    func toTop() { if ready { call("hammock.toTop()", [:]) } }
    #endif

    /// The director's commands (AgentDebug).
    func debug(_ cmd: String, _ arg: String) {
        guard ready else { return }
        // eval's "PATH<tab>CODE": the page's answer is written only to PATH, once.
        if cmd == "eval" {
            guard let path = arg.split(separator: "\t", maxSplits: 1).first, let file = Self.debugFile(String(path)) else { return }
            debugFiles.insert(file)
        }
        call("hammock.debug(c, a)", ["c": cmd, "a": arg])
    }

    /// The files eval was given, not yet answered (debugResult).
    private var debugFiles: Set<String> = []

    /// PATH as written to: its folder's real path (no `..` or links), and only
    /// in a temporary folder.
    nonisolated static func debugFile(_ path: String) -> String? {
        func real(_ p: String) -> String? {
            guard let r = realpath(p, nil) else { return nil }
            defer { free(r) }
            return String(cString: r)
        }
        let url = URL(fileURLWithPath: path).standardizedFileURL
        let name = url.lastPathComponent
        guard !name.isEmpty, name != "/", let dir = real(url.deletingLastPathComponent().path) else { return nil }
        let file = (dir == "/" ? "" : dir) + "/" + name
        let temps = [NSTemporaryDirectory(), "/tmp"].compactMap(real)
        return temps.contains { file.hasPrefix($0 + "/") } ? file : nil
    }

    #if DEBUG
    /// The demo's takes scrolling the conversation (HammockDebugScroll).
    func debugScroll(_ to: String) { if ready { call("hammock.debugScroll(t)", ["t": to]) } }
    #endif

    /// The pane's find bar, looking in this page (agent.js `find`).
    private weak var findState: FindState?

    func attachFind(_ f: FindState) {
        // A find open in the page this bar no longer looks in ends there.
        if let old = findState, old !== f, ready { call("hammock.find(q, s)", ["q": "", "s": 0]) }
        findState = f
        f.search = { [weak self] text, step in
            guard let self, self.ready else { return }
            self.call("hammock.find(q, s)", ["q": text, "s": step])
        }
        f.end = { [weak self] in
            guard let self, self.ready else { return }
            self.call("hammock.find(q, s)", ["q": "", "s": 0])
        }
        if f.open, !f.text.isEmpty { f.search?(f.text, 0) }
    }

    // MARK: To the page

    private func resetSent() {
        sentItems = [:]
        sentOrder = []
        sentTools = [:]
        sentSenders = [:]
        sentTail = nil
        sentMeta = nil
        sentPending = session?.pendingSends.count ?? 0
    }

    /// Watches what the page shows; changes are sent together, once per turn of the run loop.
    private func observe() {
        guard let s = session else { return }
        withObservationTracking {
            _ = s.items
            _ = s.pendingSends.count
            _ = s.working
            _ = s.status
            _ = s.bangOutput
            _ = s.hasMore
            _ = s.loadingOlder
            _ = s.error
            _ = s.heard
            _ = s.prompt.kind
        } onChange: { [weak self] in
            Task { @MainActor in self?.schedule() }
        }
    }

    private func schedule() {
        guard !scheduled else { return }
        scheduled = true
        Task { @MainActor in
            scheduled = false
            push()
            observe()
        }
    }

    private func push(replace: Bool = false) {
        guard ready, let s = session else { return }
        #if os(iOS)
        // WebKit can make the conversation's scroll view again as it changes.
        defer { applyIndicators() }
        #endif
        var u: [String: Any] = [:]
        if replace {
            u["replace"] = true
            resetSent()
            // Where you were in it, when a page before this one had it.
            if let place = AgentWebPool.shared.place(in: self) { u["place"] = place }
        }
        let order = s.items.map(\.id)
        var rows: [[String: Any]] = []
        var senders: [String: AgentSenderLabel] = [:]
        for it in s.items {
            if let b = it.block, b.hasFrom { senders[it.id] = AgentSenderLabel(b.from, in: s.model) }
            if sentItems[it.id] != it || sentSenders[it.id] != senders[it.id] { rows.append(row(it, s, from: senders[it.id])) }
        }
        sentSenders = senders
        // Only when rows changed: the status line changes several times a second.
        if replace || order != sentOrder || !rows.isEmpty {
            u["order"] = order
            u["rows"] = rows
            sentItems = Dictionary(s.items.map { ($0.id, $0) }, uniquingKeysWith: { $1 })
            sentOrder = order
            sentTools = [:]
            for it in s.items where it.block == nil && it.tools.count > 1 {
                for t in it.tools { sentTools[t.id] = t }
            }
        }
        let meta: NSDictionary = [
            "hasMore": s.hasMore, "loadingOlder": s.loadingOlder,
            "error": !s.error.isEmpty && s.blocks.isEmpty ? s.error : "",
            "working": s.working, "prompt": s.prompt.kind != .none,
        ]
        if meta != sentMeta { u["meta"] = meta; sentMeta = meta }
        let tail = tailJSON(s)
        if tail != sentTail { u["tail"] = tail; sentTail = tail }
        // Sent from here: down to see it go.
        if s.pendingSends.count > sentPending { u["sent"] = true }
        sentPending = s.pendingSends.count
        if !u.isEmpty { call("hammock.update(u)", ["u": u]) }
    }

    private func row(_ it: AgentItem, _ s: AgentSession, from: AgentSenderLabel?) -> [String: Any] {
        var r: [String: Any] = ["id": it.id]
        guard let b = it.block else {
            if it.tools.count == 1, let only = it.tools.first {
                r["kind"] = "tool"
                r["b"] = block(only)
            } else {
                r["kind"] = "group"
                r["tools"] = it.tools.map { t -> [String: Any] in sentTools[t.id] == t ? ["id": t.id, "same": true] : block(t) }
                r["summary"] = ToolSummary.words(it.tools)
                r["failed"] = ToolSummary.failed(it.tools) ?? ""
            }
            return r
        }
        switch b.kind {
        case .user:
            r["kind"] = "user"
            r["text"] = b.text
            // With a mark where each attachment sat, for its chip.
            r["rich"] = b.richText
            r["images"] = b.images.map(\.ref)
            if let from { r["from"] = ["name": from.name, "icon": from.harness.isEmpty ? "" : Self.agentIcon(from.harness)] }
        case .text:
            r["kind"] = "text"
            r["text"] = b.text
            // Arrived while watched: shown from the top down .
            if let at = s.arrived[b.id], Date.now.timeIntervalSince(at) < 2, !revealed.contains(b.id) {
                revealed.insert(b.id)
                r["live"] = true
            }
        case .thinking:
            r["kind"] = "thinking"
            r["text"] = b.text
            if let secs = it.thoughtSeconds { r["seconds"] = secs }
        case .tool where b.tool == "SendUserFile":
            r["kind"] = "files"
            r["b"] = block(b)
        case .tool:
            r["kind"] = "tool"
            r["b"] = block(b)
        case .question:
            r["kind"] = "question"
            r["b"] = block(b)
        case .plan:
            r["kind"] = "plan"
            r["b"] = block(b)
        case .subagent:
            r["kind"] = "subagent"
            r["b"] = block(b)
        case .note:
            r["kind"] = "note"
            r["b"] = block(b)
        case .done:
            r["kind"] = "done"
            r["words"] = TurnWords.words(durationMs: b.durationMs, doneUnixMs: b.timeUnixMs)
        default:
            r["kind"] = ""
        }
        return r
    }

    private func block(_ b: AgentBlock) -> [String: Any] {
        var d: [String: Any] = [
            "id": b.id, "tool": b.tool, "title": b.title, "input": b.input, "output": b.output, "text": b.text,
            "error": b.error, "pending": b.pending, "time": NSNumber(value: b.timeUnixMs),
            "added": Int(b.added), "removed": Int(b.removed), "images": b.images.map(\.ref),
            "bang": b.tool == "Bash" && (b.turnID == b.id || b.id.hasPrefix(PendingSend.runPrefix)),
        ]
        if !b.diff.isEmpty { d["diff"] = Self.diff(b) }
        if !b.questions.isEmpty {
            d["questions"] = b.questions.map { ["question": $0.question, "answer": $0.answer, "notes": $0.notes] }
        }
        return d
    }

    /// An edit's diff as DiffView shows it: its file, and its lines numbered.
    private static func diff(_ b: AgentBlock) -> [String: Any] {
        let lines = RenderCache.get("difflines\u{0}" + b.diff) { DiffLines.numbered(b.diff) }
        let path = ToolSummary.diffPath(tool: b.tool, input: b.input, diff: b.diff)
        let files = DiffLines.files(lines)
        var name = "Changes", folder = ""
        if !path.isEmpty {
            name = (path as NSString).lastPathComponent
            folder = (path as NSString).deletingLastPathComponent
        } else if let first = files.first {
            name = (first as NSString).lastPathComponent
            if files.count == 1 { folder = (first as NSString).deletingLastPathComponent } else { name += " and \(files.count - 1) more" }
        }
        let kinds: [DiffLines.Kind: String] = [.context: "c", .added: "a", .removed: "r", .hunk: "h", .file: "f", .note: "n"]
        return [
            "name": name, "folder": folder, "path": path.isEmpty ? (files.first ?? "") : path, "raw": b.diff,
            "lines": lines.map { [kinds[$0.kind] ?? "c", $0.old ?? 0, $0.new ?? 0, $0.text] as [Any] },
        ]
    }

    private func tailJSON(_ s: AgentSession) -> NSDictionary {
        let pending: [[String: Any]] = s.pendingSends.map { p in
            if let run = p.bangRun(output: s.runningBang == p.id ? s.bangOutput : "") {
                return ["id": p.id.uuidString, "kind": "tool", "b": block(run)]
            }
            // Its pictures as the composer had them (ChipRenderer's numbering): from
            // here, by a ref the page asks for like any other (localAttachment).
            let refs = p.attachments.map { a -> String in
                if case .local(let id, let name, _, _) = a { return Self.localPrefix + id.uuidString + "/" + name }
                return a.id
            }
            return ["id": p.id.uuidString, "kind": "user", "text": p.text, "rich": p.rich, "images": refs]
        }
        return ["pending": pending, "working": s.working, "status": s.status]
    }

    /// Counts what's been sent to the page: a preview pictures it again only
    /// once this has moved.
    private(set) var changes = 0

    /// Returns once the page has drawn what's been sent to it (the next
    /// frame after the calls before this one), or a moment on if it doesn't
    /// draw (out of a window): a preview pictures it then, not on a timer.
    func drawn() async {
        guard ready else { return }
        _ = try? await webView.callAsyncJavaScript(
            "await new Promise(r => { requestAnimationFrame(() => requestAnimationFrame(r)); setTimeout(r, 250) })",
            arguments: [:], in: nil, in: .page)
    }

    private func call(_ js: String, _ args: [String: Any]) {
        changes &+= 1
        webView.callAsyncJavaScript(js, arguments: args, in: nil, in: .page) { r in
            if case .failure(let e) = r { DevLog.agent("agent page: \(e.localizedDescription)") }
        }
    }

    // MARK: From the page

    func userContentController(_ ucc: WKUserContentController, didReceive message: WKScriptMessage) {
        guard message.frameInfo.isMainFrame, let page, EditorBridge.isPage(message.frameInfo.request.url, page) else { return }
        guard let m = message.body as? [String: Any], let type = m["type"] as? String else { return }
        switch type {
        case "ready":
            // Loaded (or loaded again): it has nothing, so everything goes.
            ready = true
            #if os(iOS)
            // Made once the page has laid out its scrolling element.
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) { [weak self] in self?.applyIndicators() }
            #endif
            #if os(macOS)
            reapplyObscured()
            #endif
            if let style { call("hammock.configure(c)", ["c": Self.config(style)]) }
            if insets.top >= 0 { call("hammock.setInsets(i)", ["i": ["top": insets.top, "bottom": insets.bottom]]) }
            push(replace: true)
        case "debugResult":
            // The director's `agent eval` (AgentDebug): only to the file it named.
            if let path = m["path"] as? String, let file = Self.debugFile(path), debugFiles.remove(file) != nil {
                try? (m["text"] as? String ?? "").write(toFile: file, atomically: true, encoding: .utf8)
            }
        case "log":
            DevLog.agent("agent page: \(m["text"] as? String ?? "")")
        case "found":
            findState?.found((m["count"] as? Int) ?? 0, current: (m["current"] as? Int) ?? 0)
        case "touch":
            // About to scroll: its indicator keeps between the bars, whatever
            // WebKit has made since.
            #if os(iOS)
            applyIndicators()
            #endif
        case "dismissKeyboard":
            #if os(iOS)
            // The message box's keyboard, not the page: resigning the page
            // (first responder while you select text) drops the selection,
            // and it takes no new one until it's tapped again.
            if !webView.containsFirstResponder {
                UIApplication.shared.sendAction(#selector(UIResponder.resignFirstResponder), to: nil, from: nil, for: nil)
            }
            #endif
        case "loadOlder":
            session?.loadOlder()
        case "place":
            if let place = m["place"] as? [String: Any] { AgentWebPool.shared.keep(place, of: self) }
        case "resync":
            // It was sent a tool it didn't have: everything again.
            DevLog.agent("agent page: resync")
            push(replace: true)
        case "link":
            if let href = m["href"] as? String, let url = URL(string: href) { onLink?(url) }
        case "copy":
            if let text = m["text"] as? String { HammockKit.copy(text) }
        case "image":
            guard let ref = m["ref"] as? String else { return }
            if ref.hasPrefix(WebPictures.prefix) {
                webPicture(ref, load: m["kept"] as? Bool != true)
                return
            }
            guard let s = session else { return }
            if let url = s.pageImages[ref] {
                call("hammock.image(r, u)", ["r": ref, "u": url])
                return
            }
            Task { @MainActor in
                // A video shows its first frame; one
                // that can't be read, what it is ("").
                var url = ""
                let local = await localData(ref)
                let link = s.model?.connection
                var fetched = local == nil ? await s.file(ref) : nil
                // (A message's picture that isn't there is an ordinary answer, and others wait behind it.)
                let answered = Self.isSaid(ref) && link != nil && s.model?.connected == true && s.model?.connection === link
                if local == nil, fetched == nil, !answered {
                    // Asked as the link dropped, maybe: once more, when it's back.
                    repeat { try? await Task.sleep(for: .seconds(1)) } while s.model.map { !$0.connected && !$0.stopped } == true && session === s
                    if session === s { fetched = await s.file(ref) }
                }
                if let data = local ?? fetched {
                    if Self.isVideo(ref, data) {
                        let name = (ref as NSString).lastPathComponent
                        if let poster = await VideoPoster.image(data: data, name: name, maxPixels: 800) {
                            url = await Self.encoded(poster)
                        }
                    } else {
                        // Megabytes of base64: off the main thread, and no bigger than it's shown.
                        url = await Task.detached(priority: .userInitiated) { Self.dataURL(Self.pageImage(data) ?? data) }.value
                    }
                    if !url.isEmpty { s.keepPageImage(ref, url) }
                }
                call("hammock.image(r, u)", ["r": ref, "u": url])
            }
        case "openImage":
            // Named as what it is (a ref has no extension of its own), so
            // Quick Look knows how to show it.
            guard let ref = m["ref"] as? String, let s = session else { return }
            if let png = (m["png"] as? String).flatMap(Self.pngData) {
                onOpenImage?(s, s.keepDrawn(ref, png), (Self.pictureName(ref) as NSString).deletingPathExtension + ".png", false)
                return
            }
            Task { @MainActor in
                // One you'd loaded, if it's been let go since.
                if ref.hasPrefix(WebPictures.prefix) { _ = await WebPictures.shared.load(ref) }
                let local = await localData(ref)
                let fetched = local == nil ? await s.file(ref) : nil
                guard let data = local ?? fetched else { return }
                let type = Self.mediaType(data)
                let last = Self.pictureName(ref)
                // A message's picture is what it holds, not what the message
                // calls it: Quick Look goes by the name.
                let name = Self.isSaid(ref) ? ((last as NSString).deletingPathExtension) + "." + PreviewFiles.ext(type)
                    : (last as NSString).pathExtension.isEmpty ? "attachment." + PreviewFiles.ext(type.isEmpty ? "image/png" : type) : last
                onOpenImage?(s, ref, name, Self.isVideo(ref, data))
            }
        case "openDiff":
            if let path = m["path"] as? String { onOpenDiff?(path) }
        case "pendingMenu":
            #if os(macOS)
            let p = CGPoint(x: (m["x"] as? NSNumber)?.doubleValue ?? 0, y: (m["y"] as? NSNumber)?.doubleValue ?? 0)
            pendingMenu(at: p)
            #endif
        default:
            break
        }
    }

    /// A picture on the web, for the page: fetched when you've asked for it
    /// (load), else only if it was before.
    private func webPicture(_ ref: String, load: Bool) {
        Task { @MainActor in
            let data = load ? await WebPictures.shared.load(ref) : WebPictures.shared.picture(ref)
            guard let data else {
                if load { call("hammock.image(r, u)", ["r": ref, "u": ""]) }
                return
            }
            let url = await Task.detached(priority: .userInitiated) { Self.dataURL(Self.pageImage(data) ?? data) }.value
            call("hammock.image(r, u)", ["r": ref, "u": url])
        }
    }

    /// A picture in a message's Markdown.
    nonisolated static func isSaid(_ ref: String) -> Bool { ref.hasPrefix("pic:") || ref.hasPrefix(WebPictures.prefix) }

    /// What a picture's file is called, by its ref: a message's is its
    /// address as written, percent-encoded and perhaps with a query.
    nonisolated static func pictureName(_ ref: String) -> String {
        guard isSaid(ref) else { return (ref as NSString).lastPathComponent }
        var path = Substring(ref)
        if ref.hasPrefix(WebPictures.prefix) { path = path.prefix { $0 != "?" } }
        let last = path.split(separator: "/").last.map(String.init) ?? ""
        let name = (last.split(separator: ":").last.map(String.init) ?? "").removingPercentEncoding ?? ""
        return name.replacingOccurrences(of: "/", with: "-").prefix(200).description
    }

    /// The PNG in a data: URL the page drew.
    nonisolated static func pngData(_ url: String) -> Data? {
        let head = "data:image/png;base64,"
        guard url.hasPrefix(head), let d = Data(base64Encoded: String(url.dropFirst(head.count))), mediaType(d) == "image/png" else { return nil }
        return d
    }

    /// The page shows agent.html and nothing else.
    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                 decisionHandler: @escaping @MainActor (WKNavigationActionPolicy) -> Void) {
        let url = action.request.url
        decisionHandler(page.map { EditorBridge.isPage(url, $0) } == true || url?.absoluteString == "about:blank" ? .allow : .cancel)
    }

    /// The page's process went away (memory, a crash): loaded again, it asks for everything.
    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        ready = false
        if let page { webView.loadFileURL(page, allowingReadAccessTo: page.deletingLastPathComponent()) }
    }

    #if os(macOS)
    /// A waiting message's menu: Send Now, while Claude Code holds it.
    private func pendingMenu(at p: CGPoint) {
        guard let s = session else { return }
        let menu = NSMenu()
        let item = NSMenuItem(title: "Send Now", action: #selector(sendNow), keyEquivalent: "")
        item.target = self
        item.image = NSImage(systemSymbolName: "paperplane", accessibilityDescription: nil)
        item.isEnabled = s.canSendNow
        menu.autoenablesItems = false
        menu.addItem(item)
        menu.popUp(positioning: nil, at: NSPoint(x: p.x, y: webView.isFlipped ? p.y : webView.bounds.height - p.y), in: webView)
    }

    @objc private func sendNow() { session?.sendNow() }
    #endif

    /// A message waiting to go's attachments are named so ("local:" id "/" name).
    static let localPrefix = "local:"

    /// One of the waiting messages' attachments, by its ref, or nil (one of the transcript's).
    private func localData(_ ref: String) async -> Data? {
        guard ref.hasPrefix(Self.localPrefix), let s = session else { return nil }
        let id = ref.dropFirst(Self.localPrefix.count).split(separator: "/").first.map(String.init) ?? ""
        for p in s.pendingSends {
            for a in p.attachments {
                if case .local(let aid, _, let data, let file) = a, aid.uuidString == id {
                    if !data.isEmpty { return data }
                    return file.flatMap { try? Data(contentsOf: $0) }
                }
            }
        }
        return nil
    }

    /// A video, by its name or its first bytes.
    private static func isVideo(_ ref: String, _ data: Data) -> Bool {
        if !isSaid(ref), ["mp4", "mov", "m4v", "webm"].contains((ref as NSString).pathExtension.lowercased()) { return true }
        return mediaType(data).hasPrefix("video/")
    }

    /// A video's poster as a data: URL, made off the main thread.
    private static func encoded(_ image: PlatformImage) async -> String {
        await Task.detached(priority: .userInitiated) { png(image).map(dataURL) ?? "" }.value
    }

    private nonisolated static func png(_ image: PlatformImage) -> Data? {
        #if os(macOS)
        guard let tiff = image.tiffRepresentation, let rep = NSBitmapImageRep(data: tiff) else { return nil }
        return rep.representation(using: .png, properties: [:])
        #else
        return image.pngData()
        #endif
    }

    /// What a file is, by its first bytes ("" when it can't tell).
    nonisolated static func mediaType(_ d: Data) -> String {
        let m = [UInt8](d.prefix(12))
        if m.starts(with: [0x89, 0x50, 0x4E, 0x47]) { return "image/png" }
        if m.starts(with: [0xFF, 0xD8, 0xFF]) { return "image/jpeg" }
        if m.starts(with: [0x47, 0x49, 0x46]) { return "image/gif" }
        if m.count == 12, m[8...11] == [0x57, 0x45, 0x42, 0x50] { return "image/webp" }
        if m.starts(with: [0x1A, 0x45, 0xDF, 0xA3]) { return "video/webm" }
        if m.count == 12, m[4...7] == [0x66, 0x74, 0x79, 0x70] {
            // An ISO box file: a HEIF picture or a video, by its brand.
            let brand = String(decoding: m[8...11], as: UTF8.self)
            if ["heic", "heix", "heim", "heis", "mif1", "msf1"].contains(brand) { return "image/heic" }
            if brand == "avif" { return "image/avif" }
            return brand == "qt  " ? "video/quicktime" : "video/mp4"
        }
        if m.starts(with: [0x42, 0x4D]) { return "image/bmp" }
        if m.starts(with: [0x49, 0x49, 0x2A, 0x00]) || m.starts(with: [0x4D, 0x4D, 0x00, 0x2A]) { return "image/tiff" }
        if m.starts(with: [0x00, 0x00, 0x01, 0x00]) { return "image/x-icon" }
        return isSVG(d) ? "image/svg+xml" : ""
    }

    /// Text whose first element is <svg>, after what may come before it (an
    /// XML declaration, comments, a doctype).
    nonisolated static func isSVG(_ d: Data) -> Bool {
        var s = String(decoding: d.prefix(16 << 10), as: UTF8.self)[...]
        while true {
            s = s.drop { $0.isWhitespace || $0 == "\u{FEFF}" }
            let end = s.hasPrefix("<!--") ? "-->" : s.hasPrefix("<?") ? "?>" : s.lowercased().hasPrefix("<!doctype") ? ">" : ""
            guard !end.isEmpty else { break }
            // (A doctype may have declarations of its own, in [].)
            var from = s.startIndex
            if end == ">", let i = s.firstIndex(of: "["), let e = s.firstIndex(of: ">"), i < e { from = s[i...].firstIndex(of: "]") ?? from }
            guard let r = s[from...].range(of: end) else { return false }
            s = s[r.upperBound...]
        }
        return s.hasPrefix("<svg") && s.dropFirst(4).first.map { $0.isWhitespace || $0 == ">" || $0 == "/" } == true
    }

    /// The longest side, in pixels, of a picture sent to the page: it shows
    /// them a few hundred points across at most (opened, it's the original).
    nonisolated static let pagePixels = 1600

    /// A picture bigger than the page shows it, made smaller (a JPEG, or a
    /// PNG if it has transparency): a screenshot is otherwise megabytes of
    /// base64 through the bridge and decoded at full size in the page. Nil:
    /// it's small enough already, or not one to shrink (a GIF moves).
    nonisolated static func pageImage(_ d: Data, maxPixels: Int = pagePixels) -> Data? {
        let type = mediaType(d)
        guard type.hasPrefix("image/"), type != "image/gif",
              let src = CGImageSourceCreateWithData(d as CFData, nil),
              let props = CGImageSourceCopyPropertiesAtIndex(src, 0, nil) as? [CFString: Any],
              let w = props[kCGImagePropertyPixelWidth] as? Int, let h = props[kCGImagePropertyPixelHeight] as? Int,
              max(w, h) > maxPixels,
              let img = CGImageSourceCreateThumbnailAtIndex(src, 0, [
                  kCGImageSourceCreateThumbnailFromImageAlways: true,
                  kCGImageSourceThumbnailMaxPixelSize: maxPixels,
                  kCGImageSourceCreateThumbnailWithTransform: true,
              ] as CFDictionary)
        else { return nil }
        let opaque = [.none, .noneSkipFirst, .noneSkipLast].contains(img.alphaInfo)
        let out = NSMutableData()
        guard let dest = CGImageDestinationCreateWithData(out, (opaque ? UTType.jpeg : UTType.png).identifier as CFString, 1, nil) else { return nil }
        CGImageDestinationAddImage(dest, img, opaque ? [kCGImageDestinationLossyCompressionQuality: 0.85] as CFDictionary : nil)
        guard CGImageDestinationFinalize(dest) else { return nil }
        return out as Data
    }

    private nonisolated static func dataURL(_ d: Data) -> String {
        let type = mediaType(d)
        return "data:\(type.isEmpty ? "application/octet-stream" : type);base64," + d.base64EncodedString()
    }
}

// MARK: - What the page is drawn with

extension AgentWebBridge {
    static func config(_ st: AgentWebStyle) -> [String: Any] {
        #if os(macOS)
        let platform = "mac"
        #else
        let platform = "ios"
        #endif
        let f = st.fonts
        let body = Self.font(f.name, f.size, mono: false)
        let code = Self.font(f.codeName, f.codeSize, mono: true)
        let bodyLine = Self.lineHeight(body, f.body())
        return [
            "platform": platform,
            "codeWrap": f.codeWrap,
            "canOpenDiff": st.canOpenDiff,
            "agentName": st.agentName,
            "fonts": [
                "family": f.name.isEmpty ? "-apple-system, system-ui, sans-serif" : "\"\(f.name)\", -apple-system, system-ui, sans-serif",
                "size": f.size,
                // SwiftUI's line spacing goes between lines, on top of the font's own height.
                "lineHeight": bodyLine + f.spacing,
                // Between prose blocks: a line at 0.45 of the size, as MarkdownView puts there.
                "gap": bodyLine * 0.45 + f.spacing,
                "code": f.codeName.isEmpty ? "ui-monospace, \"SF Mono\", Menlo, monospace" : "\"\(f.codeName)\", ui-monospace, Menlo, monospace",
                "codeSize": f.codeSize,
                "codeLineHeight": Self.lineHeight(code, f.code()),
                "spacing": f.spacing,
                // Each smaller size the rows use, with the line SwiftUI gives it.
                "lines": Self.lines(f),
            ],
            "preview": st.preview,
            "scheme": st.dark ? "dark" : "light",
            // A sample's width in the native fonts: the page matches its tracking to it.
            "calibrate": [
                "body": ["text": Self.sample, "width": Self.width(Self.sample, body)],
                "bold": ["text": Self.sample, "width": Self.width(Self.sample, Self.bold(body))],
                "code": ["text": Self.sample, "width": Self.width(Self.sample, code)],
            ],
            "metrics": Self.metrics,
            "colors": ["light": Self.colors(st, dark: false), "dark": Self.colors(st, dark: true)],
            "symbols": Self.symbols,
        ]
    }

    /// Line heights by the size the rows use: b88 is the body at 0.88, c95 code at 0.95.
    private static func lines(_ f: AgentFonts) -> [String: Double] {
        var out: [String: Double] = [:]
        for k in [100, 93, 90, 88, 80] { out["b\(k)"] = lineHeight(font(f.name, f.size * Double(k) / 100, mono: false), f.body(Double(k) / 100)) }
        for k in [100, 95, 88] { out["c\(k)"] = lineHeight(font(f.codeName, f.codeSize * Double(k) / 100, mono: true), f.code(Double(k) / 100)) }
        #if os(macOS)
        for (k, style, font) in [("caption", NSFont.TextStyle.caption1, Font.caption), ("caption2", .caption2, .caption2), ("callout", .callout, .callout)] {
            out[k] = lineHeight(NSFont.preferredFont(forTextStyle: style), font)
        }
        #else
        for (k, style, font) in [("caption", UIFont.TextStyle.caption1, Font.caption), ("caption2", .caption2, .caption2), ("callout", .callout, .callout)] {
            out[k] = lineHeight(UIFont.preferredFont(forTextStyle: style), font)
        }
        #endif
        return out
    }

    private static let sample = "let value0 = compute(0) // The quick brown fox jumps over the lazy dog"

    #if os(macOS)
    private static func width(_ s: String, _ f: NSFont) -> Double { Double((s as NSString).size(withAttributes: [.font: f]).width) }
    #else
    private static func width(_ s: String, _ f: UIFont) -> Double { Double((s as NSString).size(withAttributes: [.font: f]).width) }
    #endif

    #if os(macOS)
    private static func font(_ name: String, _ size: Double, mono: Bool) -> NSFont {
        if !name.isEmpty, let f = NSFont(name: name, size: size) { return f }
        return mono ? .monospacedSystemFont(ofSize: size, weight: .regular) : .systemFont(ofSize: size)
    }
    /// A line as SwiftUI lays it out, which on the Mac is rounded to a whole point (19 for 15pt SF, not 17.7).
    private static func bold(_ f: NSFont) -> NSFont { NSFontManager.shared.convert(f, toHaveTrait: .boldFontMask) }
    private static func lineHeight(_ f: NSFont, _ font: Font) -> Double {
        Double(NSHostingView(rootView: Text("Hg").font(font).fixedSize()).fittingSize.height)
    }
    private static let metrics: [String: Double] = [
        "caption": Double(NSFont.preferredFont(forTextStyle: .caption1).pointSize),
        "caption2": Double(NSFont.preferredFont(forTextStyle: .caption2).pointSize),
        "callout": Double(NSFont.preferredFont(forTextStyle: .callout).pointSize),
        "button": Double(NSFont.systemFontSize),
    ]
    #else
    private static func font(_ name: String, _ size: Double, mono: Bool) -> UIFont {
        if !name.isEmpty, let f = UIFont(name: name, size: size) { return f }
        return mono ? .monospacedSystemFont(ofSize: size, weight: .regular) : .systemFont(ofSize: size)
    }
    private static func lineHeight(_ f: UIFont, _ font: Font) -> Double { Double(f.lineHeight) }
    private static func bold(_ f: UIFont) -> UIFont {
        f.fontDescriptor.withSymbolicTraits(.traitBold).map { UIFont(descriptor: $0, size: f.pointSize) } ?? f
    }
    private static var metrics: [String: Double] {
        [
            "caption": Double(UIFont.preferredFont(forTextStyle: .caption1).pointSize),
            "caption2": Double(UIFont.preferredFont(forTextStyle: .caption2).pointSize),
            "callout": Double(UIFont.preferredFont(forTextStyle: .callout).pointSize),
            "button": Double(UIFont.preferredFont(forTextStyle: .body).pointSize),
        ]
    }
    #endif

    /// The platform's colours, resolved for light or dark.
    private static func colors(_ st: AgentWebStyle, dark: Bool) -> [String: String] {
        #if os(macOS)
        let named: [(String, NSColor)] = [
            ("fg", .labelColor), ("fg2", .secondaryLabelColor), ("fg3", .tertiaryLabelColor), ("fg4", .quaternaryLabelColor),
            ("sep", .separatorColor), ("green", .systemGreen), ("red", .systemRed), ("orange", .systemOrange),
            ("purple", .systemPurple), ("teal", .systemTeal), ("accent", NSColor(st.accent)), ("bubble", NSColor(st.bubble)),
        ]
        var out: [String: String] = [:]
        NSAppearance(named: dark ? .darkAqua : .aqua)?.performAsCurrentDrawingAppearance {
            for (k, c) in named { out[k] = css(c) }
        }
        out["bubbleFill"] = gradient(st.bubble, dark: dark)
        return out
        #else
        let traits = UITraitCollection(userInterfaceStyle: dark ? .dark : .light)
        let named: [(String, UIColor)] = [
            ("fg", .label), ("fg2", .secondaryLabel), ("fg3", .tertiaryLabel), ("fg4", .quaternaryLabel),
            ("sep", .separator), ("green", .systemGreen), ("red", .systemRed), ("orange", .systemOrange),
            ("purple", .systemPurple), ("teal", .systemTeal), ("accent", UIColor(st.accent)), ("bubble", UIColor(st.bubble)),
        ]
        var out = Dictionary(uniqueKeysWithValues: named.map { ($0.0, css($0.1.resolvedColor(with: traits))) })
        out["bubbleFill"] = gradient(st.bubble, dark: dark)
        return out
        #endif
    }

    /// SwiftUI's `color.gradient`, as the bubbles are filled, sampled top to
    /// bottom into a CSS gradient: it's far from a plain light-to-dark blend.
    private static func gradient(_ c: Color, dark: Bool) -> String {
        let h = 64
        let r = ImageRenderer(content: Rectangle().fill(c.gradient).frame(width: 1, height: CGFloat(h))
            .environment(\.colorScheme, dark ? .dark : .light))
        r.scale = 1
        guard let img = r.cgImage, let space = CGColorSpace(name: CGColorSpace.sRGB),
              let ctx = CGContext(data: nil, width: 1, height: h, bitsPerComponent: 8, bytesPerRow: 4, space: space,
                                  bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue),
              let data = ctx.data else { return "" }
        ctx.draw(img, in: CGRect(x: 0, y: 0, width: 1, height: h))
        let px = data.bindMemory(to: UInt8.self, capacity: h * 4)
        let stops = stride(from: 0, through: h - 1, by: 7).map { y -> String in
            let i = y * 4 // the bitmap's first row is the top
            return String(format: "rgb(%d, %d, %d) %.1f%%", px[i], px[i + 1], px[i + 2], (Double(y) + 0.5) / Double(h) * 100)
        }
        return "linear-gradient(to bottom, " + stops.joined(separator: ", ") + ")"
    }

    #if os(macOS)
    private static func css(_ c: NSColor) -> String {
        guard let s = c.usingColorSpace(.sRGB) else { return "transparent" }
        return rgba(s.redComponent, s.greenComponent, s.blueComponent, s.alphaComponent)
    }
    #else
    private static func css(_ c: UIColor) -> String {
        var r: CGFloat = 0, g: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 0
        guard c.getRed(&r, green: &g, blue: &b, alpha: &a) else { return "transparent" }
        return rgba(r, g, b, a)
    }
    #endif

    private static func rgba(_ r: CGFloat, _ g: CGFloat, _ b: CGFloat, _ a: CGFloat) -> String {
        func v(_ x: CGFloat) -> Int { Int((min(max(x, 0), 1) * 255).rounded()) }
        return String(format: "rgba(%d, %d, %d, %.3f)", v(r), v(g), v(b), min(max(a, 0), 1))
    }

    /// An agent's logo on its colours (they read on any bubble), as a data: URL.
    private static func agentIcon(_ harness: String) -> String {
        if let url = agentIcons[harness] { return url }
        let r = ImageRenderer(content: ProgramIcon(agent: harness, size: 18, style: .colorful).environment(\.programSquircleScale, 1))
        r.scale = 3
        guard let img = r.cgImage else { return "" }
        let out = NSMutableData()
        guard let dest = CGImageDestinationCreateWithData(out, UTType.png.identifier as CFString, 1, nil) else { return "" }
        CGImageDestinationAddImage(dest, img, nil)
        guard CGImageDestinationFinalize(dest) else { return "" }
        let url = dataURL(out as Data)
        agentIcons[harness] = url
        return url
    }
    private static var agentIcons: [String: String] = [:]

    /// The SF Symbols the rows use, rendered once as images the page masks
    /// in its text's colour: w and h are their size at a point size of 1.
    static let symbols: [String: [String: Any]] = {
        let names = [
            "arrow.turn.down.left", "doc.on.doc", "checkmark", "terminal", "doc.text", "doc.badge.plus", "pencil", "magnifyingglass",
            "globe", "checklist", "wand.and.stars", "puzzlepiece.extension", "wrench.and.screwdriver", "xmark.circle.fill",
            "checkmark.circle.fill", "chevron.down", "chevron.right", "rectangle.split.2x1", "square.stack.3d.up", "brain",
            "questionmark.bubble", "arrowshape.turn.up.left.fill", "text.bubble", "arrow.uturn.backward", "list.bullet.clipboard",
            "person.2.wave.2", "paperclip", "sparkle", "arrow.down", "bubble.left.and.text.bubble.right", "photo", "film", "play.fill",
        ]
        let pt: CGFloat = 64
        var out: [String: [String: Any]] = [:]
        for name in names {
            #if os(macOS)
            guard let img = NSImage(systemSymbolName: name, accessibilityDescription: nil)?
                .withSymbolConfiguration(.init(pointSize: pt, weight: .regular)) else { continue }
            let size = img.size
            guard let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int((size.width * 2).rounded(.up)),
                                             pixelsHigh: Int((size.height * 2).rounded(.up)), bitsPerSample: 8, samplesPerPixel: 4,
                                             hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)
            else { continue }
            rep.size = size
            NSGraphicsContext.saveGraphicsState()
            NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
            img.draw(in: NSRect(origin: .zero, size: size))
            NSGraphicsContext.restoreGraphicsState()
            guard let png = rep.representation(using: .png, properties: [:]) else { continue }
            #else
            guard let img = UIImage(systemName: name, withConfiguration: UIImage.SymbolConfiguration(pointSize: pt, weight: .regular))?
                .withTintColor(.black, renderingMode: .alwaysOriginal) else { continue }
            let size = img.size
            let format = UIGraphicsImageRendererFormat()
            format.scale = 2
            format.opaque = false
            let png = UIGraphicsImageRenderer(size: size, format: format).pngData { _ in img.draw(at: .zero) }
            #endif
            out[name] = ["url": "data:image/png;base64," + png.base64EncodedString(), "w": size.width / pt, "h": size.height / pt]
        }
        return out
    }()
}

// MARK: - The view

/// Holds the page for a conversation view: made the first time it's needed,
/// kept for the view's life, with where the bars are over it.
@MainActor
final class AgentWebHost {
    /// It has bars over it to keep clear of (a conversation's); a preview has none.
    let measures: Bool
    init(measures: Bool = true) { self.measures = measures }
    private(set) var key = ""
    private var current: AgentWebBridge?

    /// The page for the conversation the view's showing (key: which, as
    /// AgentWebPool keeps them), the same one while it's the same.
    func bridge(_ key: String) -> AgentWebBridge {
        if let current, key == self.key { return current }
        self.key = key
        let b = AgentWebPool.shared.bridge(for: key)
        b.onPlaced = measures ? { [weak self] in self?.pushInsets() } : nil
        if !measures { b.setInsets(top: 0, bottom: 0) }
        current = b
        return b
    }

    /// The page it has (one from the pool, unkeyed, until it's asked for one).
    var bridge: AgentWebBridge { current ?? bridge("") }

    /// A preview's page: one the pool keeps for previews, until it's given
    /// back (returnPreview).
    func previewBridge() -> AgentWebBridge {
        if let current { return current }
        let b = AgentWebPool.shared.previewBridge()
        b.onPlaced = nil
        b.setInsets(top: 0, bottom: 0)
        current = b
        return b
    }

    /// Gives a preview's page back to the pool.
    func returnPreview() {
        guard let current else { return }
        self.current = nil
        AgentWebPool.shared.returnPreview(current)
    }
    var page = CGRect.zero, stack = CGRect.zero, bar = CGRect.zero
    /// The stack's own safe area at the top: the navigation bar, when the
    /// stack runs under it already (the iPhone's).
    var stackTop: CGFloat = 0
    #if os(iOS)
    /// Where its page shows (AgentWebTranscript's, given this host).
    weak var slot: AgentPageSlot?
    #endif

    /// The navigation bar over the page's top (it runs under it), and the
    /// message box (and the keyboard) over its bottom.
    func pushInsets() {
        guard measures else { return }
        #if os(macOS)
        // Parked, it's not under the bars it measures against.
        guard bridge.webView.superview is AgentPageSlot else { return }
        #else
        // The page open in another view too, and showing there: that one's
        // bars are over it, not this one's.
        if let slot, !slot.holds { return }
        #endif
        // The web view's own frame: SwiftUI's leaves out what it runs into
        // under the bars (ignoresSafeArea).
        guard let f = webFrame(), f.height > 0 else { return }
        // The bar's height, whether the stack starts under it (and has it as
        // its safe area) or below it.
        bridge.setInsets(top: max(0, stack.minY - f.minY, stackTop),
                         bottom: bar.height > 0 ? max(0, f.maxY - bar.minY) : max(0, f.maxY - stack.maxY))
    }

    /// The web view's frame in the window, top-left first, as SwiftUI's global frames are.
    private func webFrame() -> CGRect? {
        let v = bridge.webView
        guard v.window != nil else { return nil }
        #if os(macOS)
        guard let content = v.window?.contentView else { return nil }
        let r = v.convert(v.bounds, to: content)
        return content.isFlipped ? r : CGRect(x: r.minX, y: content.bounds.height - r.maxY, width: r.width, height: r.height)
        #else
        return v.convert(v.bounds, to: nil)
        #endif
    }
}

#if os(macOS)
struct AgentWebTranscript: NSViewRepresentable {
    let bridge: AgentWebBridge
    /// The iPhone's slot needs it; here a parked page isn't in a slot, so
    /// isn't measured.
    var host: AgentWebHost?
    func makeNSView(context: Context) -> AgentPageSlot { AgentPageSlot(bridge: bridge) }
    func updateNSView(_ v: AgentPageSlot, context: Context) {}
}

/// Where a conversation's page shows. The page isn't the slot's to lose:
/// a page the pool keeps, when its slot goes (its tab switched away), is
/// parked in the window, out of sight (AgentPageParking), where WebKit goes
/// on drawing it as it changes. Taken back, it shows at once, as it is now:
/// taken out of the window, WebKit drops its drawing, and it came back blank
/// for a moment.
final class AgentPageSlot: NSView {
    let bridge: AgentWebBridge
    init(bridge: AgentWebBridge) {
        self.bridge = bridge
        super.init(frame: .zero)
    }
    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        guard window != nil else { return }
        let v = bridge.webView
        // From where it's parked, or new: never out of the window between.
        v.frame = bounds
        v.autoresizingMask = [.width, .height]
        addSubview(v)
        bridge.setFront(true)
    }

    override func viewWillMove(toWindow newWindow: NSWindow?) {
        super.viewWillMove(toWindow: newWindow)
        guard newWindow == nil, let w = window, bridge.webView.superview === self else { return }
        if AgentWebPool.shared.keeps(bridge) {
            bridge.setFront(false)
            AgentPageParking.park(bridge.webView, in: w, at: convert(bounds, to: nil))
        }
    }
}

/// A window's parking for conversation pages: in the window (so WebKit keeps
/// drawing them), invisible, taking no clicks. Each keeps its size, so it's
/// laid out as it'll be shown.
final class AgentPageParking: NSView {
    override func hitTest(_ point: NSPoint) -> NSView? { nil }
    override var isFlipped: Bool { false }

    static func park(_ v: NSView, in window: NSWindow, at rect: NSRect) {
        guard let frame = window.contentView?.superview else { return }
        let lot = frame.subviews.first { $0 is AgentPageParking } ?? {
            let p = AgentPageParking(frame: frame.bounds)
            p.autoresizingMask = [.width, .height]
            p.alphaValue = 0
            frame.addSubview(p, positioned: .below, relativeTo: nil)
            return p
        }()
        // Moved first: sized while still in its slot, it would measure the
        // bars against the slot and keep insets that are wrong when shown.
        lot.addSubview(v)
        v.autoresizingMask = []
        v.frame = lot.convert(rect, from: nil)
    }
}

/// The page's web view, without the menu's Reload (the page is the app's, not a site).
final class AgentPageView: WKWebView {
    /// In a window (true: it just joined one), or resized there.
    var onPlaced: ((Bool) -> Void)?
    /// The message box that pictures and movies dropped on it go to, not
    /// WebKit (which would open them in the page).
    var dropTarget: (() -> ComposerTextController?)?

    private func target(_ info: any NSDraggingInfo) -> ComposerTextController? {
        guard info.draggingSource as? NSView !== self, let c = dropTarget?(), c.takesFiles(info.draggingPasteboard) else { return nil }
        return c
    }

    override func draggingEntered(_ info: any NSDraggingInfo) -> NSDragOperation {
        target(info) != nil ? .copy : super.draggingEntered(info)
    }

    override func draggingUpdated(_ info: any NSDraggingInfo) -> NSDragOperation {
        target(info) != nil ? .copy : super.draggingUpdated(info)
    }

    override func performDragOperation(_ info: any NSDraggingInfo) -> Bool {
        guard let c = target(info) else { return super.performDragOperation(info) }
        return c.dropAtEnd(info.draggingPasteboard)
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        if window != nil { onPlaced?(true) }
    }

    override func setFrameSize(_ size: NSSize) {
        super.setFrameSize(size)
        if window != nil { onPlaced?(false) }
    }

    /// None: the page has nothing to type into (the message box is native),
    /// and on macOS 27 WebKit sends its selection to the input context, which
    /// shows Siri's button by it even with writingToolsBehavior .none (fixed
    /// in WebKit: bugs.webkit.org/show_bug.cgi?id=327446).
    override var inputContext: NSTextInputContext? { nil }

    override func willOpenMenu(_ menu: NSMenu, with event: NSEvent) {
        menu.items.removeAll { $0.identifier?.rawValue == "WKMenuItemIdentifierReload" }
        super.willOpenMenu(menu, with: event)
    }
}
#else
/// The page's web view, saying when it's placed in a window or resized.
final class AgentPageView: WKWebView {
    var onPlaced: ((Bool) -> Void)?
    private var size = CGSize.zero

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if window != nil { onPlaced?(true) }
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        guard window != nil, bounds.size != size else { return }
        size = bounds.size
        onPlaced?(false)
    }
}

struct AgentWebTranscript: UIViewRepresentable {
    let bridge: AgentWebBridge
    /// The conversation view it's in, which measures the bars over it.
    var host: AgentWebHost?
    func makeUIView(context: Context) -> AgentPageSlot {
        let slot = AgentPageSlot(bridge: bridge)
        slot.host = host
        host?.slot = slot
        return slot
    }
    func updateUIView(_ v: AgentPageSlot, context: Context) {}
}

/// Where a conversation's page shows. A pane open in two places (in
/// Sessions and in Groups) has one page between them: a tab out of sight
/// isn't in the window, so the pool gives it to the other. The slot shown
/// takes it back.
final class AgentPageSlot: UIView {
    let bridge: AgentWebBridge
    weak var host: AgentWebHost?
    init(bridge: AgentWebBridge) {
        self.bridge = bridge
        super.init(frame: .zero)
    }
    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    /// Holds the page.
    var holds: Bool { bridge.webView.superview === self }
    private var statusBarTap: StatusBarTap?

    override func didMoveToWindow() {
        super.didMoveToWindow()
        guard window != nil else { return }
        // A conversation's, not a preview's (which has no bars to measure).
        if statusBarTap == nil, host?.measures == true {
            let t = StatusBarTap(frame: bounds)
            t.autoresizingMask = [.flexibleWidth, .flexibleHeight]
            t.onTap = { [weak self] in
                guard let self, self.holds else { return }
                self.bridge.toTop()
            }
            insertSubview(t, at: 0)
            statusBarTap = t
        }
        if let host {
            // Its own bars, not the other view's: they differ (the keyboard's
            // up under only one of them).
            bridge.onPlaced = host.measures ? { [weak host] in host?.pushInsets() } : nil
        }
        if !holds {
            let v = bridge.webView
            v.frame = bounds
            v.autoresizingMask = [.flexibleWidth, .flexibleHeight]
            addSubview(v)
        }
        host?.pushInsets()
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        if holds { bridge.webView.frame = bounds }
    }
}

/// Takes the status bar's tap for a conversation's page, behind it. UIKit
/// gives the tap to a scroll view, and the one that scrolls the conversation
/// (WebKit's, for the page's scrolling element) doesn't take it: the page
/// scrolls itself there (agent.js's toTop), which also tells it the move
/// is yours, not one to undo by following the end.
private final class StatusBarTap: UIScrollView, UIScrollViewDelegate {
    var onTap: (() -> Void)?

    override init(frame: CGRect) {
        super.init(frame: frame)
        delegate = self
        scrollsToTop = true
        // It takes touches (UIKit passes over one that doesn't), but none
        // reach it: the page over it has them all.
        accessibilityElementsHidden = true
        showsVerticalScrollIndicator = false
        showsHorizontalScrollIndicator = false
    }
    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    /// Kept a point from its top: UIKit passes over one at its top already.
    override func layoutSubviews() {
        super.layoutSubviews()
        let size = CGSize(width: bounds.width, height: bounds.height + 2)
        if contentSize != size { contentSize = size }
        if contentOffset.y != 1 { contentOffset = CGPoint(x: 0, y: 1) }
    }

    func scrollViewShouldScrollToTop(_ scrollView: UIScrollView) -> Bool {
        onTap?()
        return false
    }
}
#endif

/// A conversation drawn by the page with nothing over it: a past session,
/// read only. Links to the web and mail open; nothing else does.
struct AgentPage: View {
    let session: AgentSession
    @State private var web = AgentWebHost()
    @Environment(\.agentAutomaticColor) private var accent
    @Environment(\.agentAutomaticBubble) private var bubble
    @Environment(\.openURL) private var openURL
    @Environment(\.agentBackground) private var background
    @Environment(\.colorScheme) private var outerScheme
    private var backdrop: AgentBackdrop { AgentBackdrop(background, outer: outerScheme) }

    private var style: AgentWebStyle {
        AgentWebStyle(fonts: AgentFonts.current, accent: accent, bubble: bubble, canOpenDiff: false, agentName: session.agentName,
                      dark: backdrop.scheme == .dark)
    }

    var body: some View {
        AgentWebTranscript(bridge: web.bridge("past:" + (session.pastSession.map { $0.id } ?? "")))
            .background(backdrop.color)
            .environment(\.colorScheme, backdrop.scheme)
            .onChange(of: style, initial: true) { _, st in web.bridge.configure(st) }
            .onChange(of: ObjectIdentifier(session), initial: true) {
                // Not the view, whose state has the page (AgentConversationView's Links).
                web.bridge.onLink = { [openURL] url in
                    if AgentLink.opening(url) == .web || AgentLink.opensDirectly(url) { openURL(url) }
                }
                web.bridge.attach(session)
            }
    }
}

/// The conversation pages, kept so opening a conversation is as quick as
/// it can be: the last few shown, each as it was left (its rows drawn, where
/// it was scrolled to), and one more loaded ahead, waiting for the next one
/// opened for the first time (a web view, its process and the page are most
/// of the wait).
@MainActor
final class AgentWebPool {
    static let shared = AgentWebPool()
    /// How many conversations keep their page when not shown.
    static let keep = 4
    private var byKey: [String: AgentWebBridge] = [:]
    /// Least recently shown first.
    private var order: [String] = []
    private var spare: AgentWebBridge?
    private var warming = false

    /// Its page: the one it had, if it isn't showing somewhere else (in a
    /// window of its own too), else the spare, ready. "": not kept.
    /// A page the pool keeps (parked when its slot goes, not let go).
    func keeps(_ b: AgentWebBridge) -> Bool { byKey.values.contains { $0 === b } }

    /// Its page in a slot, showing (not parked).
    private func showing(_ b: AgentWebBridge) -> Bool {
        #if os(macOS)
        return b.webView.superview is AgentPageSlot && b.webView.window != nil
        #else
        return b.webView.window != nil
        #endif
    }

    func bridge(for key: String) -> AgentWebBridge {
        if let b = byKey[key], !showing(b) {
            order.removeAll { $0 == key }
            order.append(key)
            return b
        }
        let b = spare ?? AgentWebBridge()
        spare = nil
        warmSoon()
        guard !key.isEmpty, byKey[key] == nil else { return b }
        adopt(b, as: key)
        // Too many kept: the longest unshown goes (not one on screen).
        while order.count > Self.keep, let i = order.firstIndex(where: { byKey[$0].map { !showing($0) } ?? true }) {
            // Out of its parking too: nothing keeps it now.
            byKey.removeValue(forKey: order.remove(at: i))?.webView.removeFromSuperview()
        }
        return b
    }

    /// b is key's page from now on.
    func adopt(_ b: AgentWebBridge, as key: String) {
        byKey[key] = b
        order.append(key)
    }

    /// A conversation's session is let go (AppModel.releaseAgent, a while
    /// after it was last shown): so is its page, unless it's showing. Shown
    /// again it has a new session, which the page would start again for
    /// anyway, and until then it's a WebKit process kept for nothing.
    func forget(_ s: AgentSession) {
        for (key, b) in byKey where b.session === s && !showing(b) {
            byKey[key] = nil
            order.removeAll { $0 == key }
            b.webView.removeFromSuperview()
        }
        previews.removeAll { $0.session === s }
    }

    /// Where you are in each conversation (agent.js's tellPlace: the row at
    /// the top unless it's following the end, and what you've opened), for
    /// the next page to go back to once this one's let go. Oldest first.
    private var places: [(key: String, place: [String: Any])] = []

    private func placeKey(_ b: AgentWebBridge) -> String? {
        guard let s = b.session, s.pastSession == nil else { return nil }
        return byKey.first { $0.value === b }?.key
    }

    func keep(_ place: [String: Any], of b: AgentWebBridge) {
        guard let key = placeKey(b) else { return }
        places.removeAll { $0.key == key }
        places.append((key, place))
        if places.count > 200 { places.removeFirst() }
    }

    func place(in b: AgentWebBridge) -> [String: Any]? {
        guard let key = placeKey(b) else { return nil }
        return places.last { $0.key == key }?.place
    }

    /// Pages for tabs' previews, not showing: a card takes one (previewing
    /// another conversation in it) rather than the spare, which would have a
    /// new page made for every card.
    private var previews: [AgentWebBridge] = []

    func previewBridge() -> AgentWebBridge {
        if let b = previews.popLast() { return b }
        guard let b = spare else { return AgentWebBridge() }
        spare = nil
        warmSoon()
        return b
    }

    /// A preview's page, back for the next card.
    func returnPreview(_ b: AgentWebBridge) {
        guard previews.count < 4, !previews.contains(where: { $0 === b }) else { return }
        previews.append(b)
    }

    /// A page loaded ahead, a moment from now (not in the way of what's opening).
    func warmSoon(after seconds: Double = 1) {
        guard spare == nil, !warming else { return }
        warming = true
        DispatchQueue.main.asyncAfter(deadline: .now() + seconds) { [self] in
            warming = false
            if spare == nil { spare = AgentWebBridge() }
        }
    }
}

/// An agent pane's conversation as the pane shows it, shrunk: its own page,
/// laid out at the pane's size (`size`, in points) and scaled to fit, at its
/// end. For a tab's preview; it takes no clicks (the tile does).
public struct AgentPreview: View {
    let model: AppModel
    let paneID: String
    let size: CGSize
    @State private var lease: AgentLease?
    @State private var web = AgentWebHost(measures: false)
    @State private var image: PlatformImage?
    @Environment(\.agentAutomaticColor) private var accent
    @Environment(\.agentAutomaticBubble) private var bubble
    @Environment(\.agentBackground) private var background
    @Environment(\.colorScheme) private var outerScheme
    private var backdrop: AgentBackdrop { AgentBackdrop(background, outer: outerScheme) }

    public init(model: AppModel, paneID: String, size: CGSize) {
        self.model = model
        self.paneID = paneID
        self.size = size
    }

    public var body: some View {
        GeometryReader { g in
            ZStack(alignment: .bottomLeading) {
                if let s = lease?.session {
                    // The page at the pane's own size, drawn but not seen (out of
                    // sight it would draw nothing), pictured a few times a second.
                    // Not zoomed out: WebKit keeps text at least 9 points on
                    // screen, which at a tile's scale is several times too big.
                    AgentWebTranscript(bridge: web.previewBridge())
                        .frame(width: size.width, height: size.height)
                        .opacity(0.011)
                        .onChange(of: ObjectIdentifier(s), initial: true) {
                            web.bridge.configure(AgentWebStyle(fonts: AgentFonts.current, accent: accent, bubble: bubble, canOpenDiff: false,
                                                               agentName: s.agentName, preview: true, dark: backdrop.scheme == .dark))
                            web.bridge.attach(s)
                        }
                }
                // Over the page drawn underneath (its background is clear):
                // the terminal theme's, as the pane has it.
                backdrop.color
                if let image {
                    // The picture shrunk to the tile's width, its latest at the bottom.
                    #if os(macOS)
                    Image(nsImage: image).resizable().interpolation(.high).aspectRatio(contentMode: .fit)
                        .frame(width: g.size.width).transition(.opacity)
                    #else
                    Image(uiImage: image).resizable().interpolation(.high).aspectRatio(contentMode: .fit)
                        .frame(width: g.size.width).transition(.opacity)
                    #endif
                }
            }
            .frame(width: g.size.width, height: g.size.height, alignment: .bottomLeading)
        }
        .allowsHitTesting(false)
        .clipped()
        .onAppear { if lease == nil { lease = AgentLease(model, paneID) } }
        .onDisappear { web.returnPreview() }
        .task(id: paneID) {
            // The first as soon as the page has the conversation and has
            // drawn it, then as it changes: once something's been sent to
            // the page, and once more a second on (what it sent may still
            // have been drawing).
            var seen: Int?
            var again = false
            while image == nil, !Task.isCancelled {
                if let s = lease?.session, s.heard, web.bridge.session === s, web.bridge.ready {
                    let changes = web.bridge.changes
                    await web.bridge.drawn()
                    if let i = await snapshot() {
                        // Once more a second on, as below: pictures may still be loading.
                        again = true
                        seen = changes
                        withAnimation(.easeOut(duration: 0.15)) { image = i }
                        break
                    }
                }
                try? await Task.sleep(for: .milliseconds(16))
            }
            try? await Task.sleep(for: .seconds(1))
            while !Task.isCancelled {
                let changes = web.bridge.changes
                if image == nil || changes != seen || again, let i = await snapshot() {
                    again = changes != seen
                    seen = changes
                    if image == nil { withAnimation(.easeOut(duration: 0.15)) { image = i } } else { image = i }
                }
                try? await Task.sleep(for: .seconds(1))
            }
        }
        // The director's `agent preview-eval PATH<tab>CODE`, run in this page.
        .onReceive(NotificationCenter.default.publisher(for: AgentDebug.command)) { n in
            let (cmd, arg) = AgentDebug.parse(n)
            if cmd == "preview-eval" { web.bridge.debug("eval", arg) }
        }
    }

    private func snapshot() async -> PlatformImage? {
        guard lease?.session != nil, web.bridge.ready else { return nil }
        return await withCheckedContinuation { c in
            web.bridge.webView.takeSnapshot(with: nil) { i, _ in c.resume(returning: i) }
        }
    }
}

/// For the apps at launch: a conversation page loaded ahead, so the first
/// agent view opened doesn't wait for one.
public enum AgentViewWarmup {
    @MainActor public static func start() { AgentWebPool.shared.warmSoon(after: 2) }
}

/// WKUserContentController keeps its handlers: this one lets the bridge go.
private final class AgentWeakHandler: NSObject, WKScriptMessageHandler {
    weak var target: (any WKScriptMessageHandler)?
    init(_ t: any WKScriptMessageHandler) { target = t }
    func userContentController(_ ucc: WKUserContentController, didReceive message: WKScriptMessage) {
        target?.userContentController(ucc, didReceive: message)
    }
}

#if os(iOS)
private extension UIView {
    /// This view, or one inside it, is first responder.
    var containsFirstResponder: Bool { isFirstResponder || subviews.contains { $0.containsFirstResponder } }
}
#endif
