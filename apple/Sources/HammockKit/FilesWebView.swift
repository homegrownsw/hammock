import Foundation
import Observation
import SwiftUI
import WebKit
#if os(macOS)
import AppKit
#else
import UIKit
#endif

// Files panes: a folder's tree, like an editor's file explorer. The daemon
// keeps what the pane shows (its folder, the folders open, the selection)
// and lists a folder at a time; the page (files.html, built from
// apple/Editor/src/files.js) draws the tree. This is the go-between, shared
// by the Mac and iOS apps: FilesSession talks to the daemon, FilesBridge to
// the page. Menus and what opening a file does are each app's own.

public typealias FilesInfo = Hammock_V1_FilesInfo

extension Hammock_V1_Pane {
    public var isFiles: Bool { kind == .files }
}

/// What a files page shows: the theme and font, and what you may do there.
public struct FilesConfig: Equatable {
    public var theme: TerminalTheme
    public var dark: Bool
    public var fontSize: Double
    public var canDrive: Bool
    /// The daemon renames, creates, moves and trashes files.
    public var ops = true
    /// The app's accent (the theme's), for the selection ("" its own).
    public var accent = ""
    /// The home folder on the pane's computer, shown as ~ ("" none known).
    public var home = ""

    @MainActor public init(theme: TerminalTheme, dark: Bool, fontSize: Double, canDrive: Bool, accent: Color? = nil, home: String = "") {
        self.theme = theme
        self.dark = dark
        self.fontSize = fontSize
        self.canDrive = canDrive
        self.accent = accent.map(DiffConfig.hex) ?? ""
        self.home = home
    }

    var json: [String: Any] {
        func hex(_ c: RGB) -> String { String(format: "#%02x%02x%02x", c.r, c.g, c.b) }
        #if os(iOS)
        let platform = "ios"
        #else
        let platform = "mac"
        #endif
        return [
            "theme": ["background": hex(theme.background), "foreground": hex(theme.foreground), "palette": theme.ansi.map(hex), "dark": dark],
            "font": ["size": fontSize], "canDrive": canDrive, "ops": ops, "platform": platform, "accent": accent, "home": home,
            "icons": FilesIcons.urls,
        ]
    }
}

/// The SF Symbols a files page draws its rows with (files.js `KINDS`), by
/// the page's name for each: rendered once, in black, each in a square the
/// size the page shows it (so they keep their optical sizes), as images the
/// page masks in the row's colour.
public enum FilesIcons {
    /// key: (symbol, point size, weight, the square's side in points).
    static let symbols: [String: (name: String, size: CGFloat, weight: Font.Weight, box: CGFloat)] = [
        "folder": ("folder.fill", 13, .regular, 16), "file": ("doc", 13, .regular, 16), "text": ("doc.text", 13, .regular, 16),
        "code": ("chevron.left.forwardslash.chevron.right", 10, .medium, 16), "swift": ("swift", 12, .regular, 16),
        "config": ("doc.badge.gearshape", 13, .regular, 16), "web": ("globe", 12.5, .regular, 16), "image": ("photo", 12, .regular, 16),
        "shell": ("terminal", 12, .regular, 16), "lock": ("lock", 12, .regular, 16), "archive": ("doc.zipper", 13, .regular, 16),
        "pdf": ("doc.richtext", 13, .regular, 16), "movie": ("film", 12, .regular, 16), "audio": ("waveform", 12, .regular, 16),
        "chevron": ("chevron.right", 9, .semibold, 10), "search": ("magnifyingglass", 11, .medium, 13),
    ]

    /// The SF Symbol drawn for a key (a drag's image).
    public static func symbolName(_ key: String) -> String { symbols[key]?.name ?? "doc" }

    static let urls: [String: String] = {
        var out: [String: String] = [:]
        for (key, s) in symbols {
            if let png = render(s.name, size: s.size, weight: s.weight, box: s.box) {
                out[key] = "data:image/png;base64," + png.base64EncodedString()
            }
        }
        return out
    }()

    private static func render(_ name: String, size: CGFloat, weight: Font.Weight, box: CGFloat) -> Data? {
        let scale: CGFloat = 3
        #if os(macOS)
        let w: NSFont.Weight = weight == .semibold ? .semibold : weight == .medium ? .medium : .regular
        guard let img = NSImage(systemSymbolName: name, accessibilityDescription: nil)?
            .withSymbolConfiguration(.init(pointSize: size, weight: w)),
            let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(box * scale), pixelsHigh: Int(box * scale), bitsPerSample: 8,
                                       samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)
        else { return nil }
        rep.size = NSSize(width: box, height: box)
        let fit = min(1, box / max(img.size.width, img.size.height))
        let sz = NSSize(width: img.size.width * fit, height: img.size.height * fit)
        NSGraphicsContext.saveGraphicsState()
        NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
        img.draw(in: NSRect(x: (box - sz.width) / 2, y: (box - sz.height) / 2, width: sz.width, height: sz.height))
        NSGraphicsContext.restoreGraphicsState()
        return rep.representation(using: .png, properties: [:])
        #else
        let w: UIImage.SymbolWeight = weight == .semibold ? .semibold : weight == .medium ? .medium : .regular
        guard let img = UIImage(systemName: name, withConfiguration: UIImage.SymbolConfiguration(pointSize: size, weight: w))?
            .withTintColor(.black, renderingMode: .alwaysOriginal) else { return nil }
        let format = UIGraphicsImageRendererFormat()
        format.scale = scale
        format.opaque = false
        let fit = min(1, box / max(img.size.width, img.size.height))
        let sz = CGSize(width: img.size.width * fit, height: img.size.height * fit)
        return UIGraphicsImageRenderer(size: CGSize(width: box, height: box), format: format).pngData { _ in
            img.draw(in: CGRect(x: (box - sz.width) / 2, y: (box - sz.height) / 2, width: sz.width, height: sz.height))
        }
        #endif
    }
}

public enum FilesError: LocalizedError {
    case offline
    public var errorDescription: String? { "Not connected to Hammock" }
}

// MARK: - The session

/// One files pane as this app shows it: lists folders for its pages, and
/// passes on what's done there.
@MainActor
@Observable
public final class FilesSession {
    public let paneID: String
    public var error = ""
    /// The page's filter field is showing (the Mac's header lights its button).
    public internal(set) var filtering = false

    weak var model: AppModel?
    var refs = 0
    /// Every page showing the pane (two windows can show one tab).
    @ObservationIgnored private let pages = NSHashTable<FilesBridge>.weakObjects()
    /// The page commands go to: the newest (or last focused).
    @ObservationIgnored weak var bridge: FilesBridge?

    init(paneID: String, model: AppModel) {
        self.paneID = paneID
        self.model = model
    }

    /// Asks the daemon to watch what the pane shows while it's showing.
    func attach() { model?.connection?.send { $0.attachPane = .with { $0.paneID = paneID } } }
    func detach() { model?.connection?.send { $0.detachPane = .with { $0.paneID = paneID } } }

    func pageReady(_ b: FilesBridge) {
        pages.add(b)
        bridge = b
    }

    func pageFocused(_ b: FilesBridge) { bridge = b }

    /// Folders whose entries changed on disk: each page lists the ones it has again.
    func apply(_ c: Hammock_V1_FilesChanged) {
        for p in pages.allObjects { p.changed(c.paths) }
    }

    /// After reconnecting: every page lists what it shows again.
    func relist() {
        for p in pages.allObjects { p.relist() }
    }

    /// The page the pane's commands go to (to give it the keyboard).
    public var webView: WKWebView? { bridge?.webView }

    /// One of the page's commands (files.js `command`): the menus'.
    public func command(_ name: String) { bridge?.command(name) }

    func list(_ path: String, for page: FilesBridge) {
        guard let conn = model?.connection else {
            page.listing(["path": path, "entries": [], "error": FilesError.offline.localizedDescription])
            return
        }
        conn.call({ $0.listDir = .with { $0.paneID = self.paneID; $0.path = path } }) { [weak page] r in
            Task { @MainActor in
                switch r {
                case .success(let m): page?.listing(Self.json(m.dirListing))
                case .failure(let e): page?.listing(["path": path, "entries": [], "error": e.localizedDescription])
                }
            }
        }
    }

    /// One folder's entries, for a picker of the app's own (Move to…).
    public func listDir(_ path: String) async -> Hammock_V1_DirListing? {
        guard let conn = model?.connection else { return nil }
        return try? await conn.call { $0.listDir = .with { $0.paneID = self.paneID; $0.path = path } }.dirListing
    }

    /// Changes what the pane shows (FilesCommand).
    public func send(_ build: @escaping (inout Hammock_V1_FilesCommand) -> Void) {
        guard let conn = model?.connection else {
            error = FilesError.offline.localizedDescription
            return
        }
        conn.call({ m in m.filesCommand = .with { $0.paneID = self.paneID; build(&$0) } }) { [weak self] r in
            Task { @MainActor in
                if case .failure(let e) = r { self?.error = e.localizedDescription }
            }
        }
    }

    public func reveal(_ path: String) { send { $0.action = .reveal; $0.path = path } }
    public func undo() { send { $0.action = .undo } }
    public func rename(_ path: String, to name: String) { send { $0.action = .rename; $0.path = path; $0.name = name } }
    public func trash(_ paths: [String]) { send { $0.action = .trash; $0.paths = paths } }
    /// paths moved (or copied) into folder.
    public func move(_ paths: [String], into folder: String, copy: Bool = false) {
        send { $0.action = copy ? .copy : .move; $0.paths = paths; $0.path = folder }
    }
    public func create(_ name: String, in folder: String, isFolder: Bool) {
        send { $0.action = isFolder ? .createFolder : .createFile; $0.path = folder; $0.name = name }
    }

    /// A change from the page: rename, create, trash, move.
    public func op(_ m: [String: Any]) {
        let paths = m["paths"] as? [String] ?? []
        switch m["type"] as? String {
        case "rename":
            if let p = m["path"] as? String, let n = m["name"] as? String { rename(p, to: n) }
        case "create":
            if let d = m["dir"] as? String, let n = m["name"] as? String { create(n, in: d, isFolder: m["folder"] as? Bool ?? false) }
        case "trash":
            trash(paths)
        case "move":
            if let d = m["dest"] as? String { move(paths, into: d, copy: m["copy"] as? Bool ?? false) }
        case "undo":
            undo()
        default:
            break
        }
    }
    public func setRoot(_ path: String) { send { $0.action = .setRoot; $0.path = path } }
    public func setHidden(_ on: Bool) { send { $0.action = .showHidden; $0.on = on } }

    static func json(_ l: Hammock_V1_DirListing) -> [String: Any] {
        [
            "path": l.path, "error": l.error, "truncated": l.truncated,
            "entries": l.entries.map { e -> [String: Any] in
                ["name": e.name, "dir": e.dir, "symlink": e.symlink, "size": NSNumber(value: e.size),
                 "mtime": NSNumber(value: e.mtimeUnixMs), "git": e.git, "ignored": e.ignored]
            },
        ]
    }

    static func infoJSON(_ f: FilesInfo) -> [String: Any] {
        [
            "root": f.root, "followGroup": f.followGroup, "expanded": f.expanded, "showHidden": f.showHidden,
            "selected": f.selected, "error": f.error, "repo": f.repo, "reveal": f.reveal, "revealSeq": NSNumber(value: f.revealSeq),
        ]
    }
}

extension AppModel {
    /// The pane's files session, attached on first use.
    public func acquireFiles(_ paneID: String) -> FilesSession {
        let s = filesSessions[paneID] ?? FilesSession(paneID: paneID, model: self)
        filesSessions[paneID] = s
        s.refs += 1
        if s.refs == 1 { s.attach() }
        return s
    }

    public func releaseFiles(_ paneID: String) {
        guard let s = filesSessions[paneID] else { return }
        s.refs -= 1
        if s.refs <= 0 {
            filesSessions[paneID] = nil
            s.detach()
        }
    }

    public func filesSession(_ paneID: String) -> FilesSession? { filesSessions[paneID] }

    /// The pane's files session, held until the lease is let go.
    public func leaseFiles(_ paneID: String) -> PaneLease<FilesSession> {
        PaneLease(acquireFiles(paneID)) { [self] in releaseFiles(paneID) }
    }

    /// After reconnecting: watched again, and listed again.
    func reattachFiles() {
        for s in filesSessions.values {
            s.attach()
            s.relist()
        }
    }

    /// Opens a files pane on root ("" the Group's folder, followed): a new
    /// tab, a split beside splitPane, or in replacePane's place. reveal: a
    /// file or folder in it to show.
    @discardableResult
    public func openFiles(root: String = "", reveal: String = "", groupID: String?, splitPane: String? = nil,
                          direction: SplitDirection = .horizontal, before: Bool = false, replacePane: String? = nil) async -> String? {
        let spec = Hammock_V1_PaneSpec.with { $0.files = .with { $0.root = root; $0.reveal = reveal } }
        var id: String?
        if let replacePane {
            id = await run { $0.replacePane = .with { $0.paneID = replacePane; $0.spec = spec } }?.created.id
        } else if let splitPane {
            id = await run {
                $0.createPane = .with {
                    $0.splitPaneID = splitPane
                    $0.direction = direction
                    $0.before = before
                    $0.spec = spec
                }
            }?.created.id
        } else if let groupID {
            id = await run { $0.createTab = .with { $0.groupID = groupID; $0.pane = spec } }?.created.id
            if let id { selectedTabID = id }
            return id
        }
        if let id { focus(id) }
        return id
    }

    /// Shows path in files pane pane: selected, its folders opened, scrolled to.
    public func revealInFiles(pane: String, path: String) {
        connection?.send { $0.filesCommand = .with { $0.paneID = pane; $0.action = .reveal; $0.path = path } }
    }

    /// A terminal beside paneID, in folder.
    @discardableResult
    public func splitTerminal(_ paneID: String, cwd: String, direction: SplitDirection = .horizontal) async -> String? {
        let size = initialSize(splitting: paneID, direction: direction)
        let id = await run {
            $0.createPane = .with {
                $0.splitPaneID = paneID
                $0.direction = direction
                $0.spec = .with {
                    $0.cwd = cwd
                    if let s = size { $0.cols = s.cols; $0.rows = s.rows }
                }
            }
        }?.created.id
        if let id { focus(id) }
        return id
    }

    /// The files pane in paneID's tab, if there is one.
    public func filesPane(besides paneID: String) -> String? {
        guard let p = panes[paneID], let tab = tab(of: p) else { return nil }
        return self.panes(in: tab).first { $0.isFiles }?.id
    }
}

// MARK: - The page

/// The pane's files page and its messages both ways.
@MainActor
public final class FilesBridge: NSObject, WKScriptMessageHandler, WKNavigationDelegate {
    public let webView: WKWebView
    public let session: FilesSession
    private var ready = false
    private var config: FilesConfig?
    private var info: [String: Any] = [:]
    private var page: URL?
    public var onFocus: (() -> Void)?
    /// A file or folder opened: double-click or Return (a tap on the
    /// iPhone); how: "" its default.
    public var onOpen: ((_ path: String, _ dir: Bool, _ how: String) -> Void)?
    /// A right-click (touch and hold): the selection, which are folders,
    /// and where, in the page's coordinates. No paths: the folder's background.
    public var onMenu: ((_ paths: [String], _ dirs: [Bool], _ point: CGPoint) -> Void)?
    /// A drag of the selection started (the Mac takes it over): each path's
    /// look, as the row shows it.
    public var onDrag: ((_ paths: [String], _ looks: [FilesDragLook], _ point: CGPoint) -> Void)?
    /// Space: the selection, to Quick Look (the Mac).
    public var onQuickLook: ((_ paths: [String]) -> Void)?
    /// The selection changed in the page.
    public var onSelect: ((_ paths: [String]) -> Void)?
    /// Renaming, creating, trashing, moving: the page's in-place edits
    /// (unset: straight to the session).
    public var onOp: ((_ message: [String: Any]) -> Void)?
    /// A name being typed in the page (renaming, creating): its keys are the page's.
    public private(set) var editing = false

    public init(session: FilesSession, makeWebView: (WKWebViewConfiguration) -> WKWebView) {
        self.session = session
        let conf = WKWebViewConfiguration()
        // No Writing Tools button by a selection (Siri's rewrite and proofread):
        // what's shown here isn't prose to rewrite in place.
        if #available(macOS 15.0, iOS 18.0, *) { conf.writingToolsBehavior = .none }
        let ucc = WKUserContentController()
        conf.userContentController = ucc
        WebProcesses.name(conf, .files)
        webView = makeWebView(conf)
        super.init()
        WebProcesses.track(webView) { [paneID = session.paneID] in paneID }
        ucc.add(FilesWeakHandler(self), name: "hammock")
        webView.navigationDelegate = self
        #if os(macOS)
        webView.setValue(false, forKey: "drawsBackground")
        #else
        webView.isOpaque = false
        webView.backgroundColor = .clear
        webView.scrollView.backgroundColor = .clear
        webView.scrollView.bounces = false
        #endif
        #if DEBUG
        webView.isInspectable = true
        #endif
        if let url = Bundle.main.url(forResource: "files", withExtension: "html") {
            page = url
            webView.loadFileURL(url, allowingReadAccessTo: url.deletingLastPathComponent())
        } else {
            session.error = "The files view is missing from this build (files.html)"
        }
    }

    public func userContentController(_ ucc: WKUserContentController, didReceive message: WKScriptMessage) {
        guard message.frameInfo.isMainFrame, let page, EditorBridge.isPage(message.frameInfo.request.url, page) else { return }
        guard let m = message.body as? [String: Any], let type = m["type"] as? String else { return }
        let paths = m["paths"] as? [String] ?? []
        func point() -> CGPoint { CGPoint(x: (m["x"] as? NSNumber)?.doubleValue ?? 0, y: (m["y"] as? NSNumber)?.doubleValue ?? 0) }
        switch type {
        case "ready":
            ready = true
            if let config { call("hammock.configure(c)", ["c": config.json]) }
            if !info.isEmpty { call("hammock.setInfo(i)", ["i": info]) }
            session.pageReady(self)
        case "list":
            if let p = m["path"] as? String { session.list(p, for: self) }
        case "expand":
            session.send { $0.action = .expand; $0.paths = paths }
        case "collapse":
            session.send { $0.action = .collapse; $0.paths = paths }
        case "select":
            session.send { $0.action = .select; $0.paths = paths }
            onSelect?(paths)
        case "quicklook":
            onQuickLook?(paths)
        case "filtering":
            session.filtering = m["on"] as? Bool ?? false
        case "setRoot":
            session.setRoot(m["path"] as? String ?? "")
        case "hidden":
            session.setHidden(m["on"] as? Bool ?? false)
        case "open":
            if let p = m["path"] as? String { onOpen?(p, m["dir"] as? Bool ?? false, m["how"] as? String ?? "") }
        case "menu":
            onMenu?(paths, m["dirs"] as? [Bool] ?? [], point())
        case "drag":
            let dirs = m["dirs"] as? [Bool] ?? [], icons = m["icons"] as? [String] ?? [], colors = m["colors"] as? [String] ?? []
            let looks = paths.indices.map { i in
                FilesDragLook(dir: i < dirs.count && dirs[i], icon: i < icons.count ? icons[i] : "file", color: i < colors.count ? colors[i] : "")
            }
            onDrag?(paths, looks, point())
        case "rename", "create", "trash", "move", "undo":
            if let onOp { onOp(m) } else { session.op(m) }
        case "editing":
            editing = m["on"] as? Bool ?? false
        case "focus":
            session.pageFocused(self)
            onFocus?()
        default:
            break
        }
    }

    /// The page shows files.html and nothing else.
    public func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                        decisionHandler: @escaping @MainActor (WKNavigationActionPolicy) -> Void) {
        let url = action.request.url
        decisionHandler(page.map { EditorBridge.isPage(url, $0) } == true || url?.absoluteString == "about:blank" ? .allow : .cancel)
    }

    public func configure(_ c: FilesConfig) {
        guard c != config else { return }
        config = c
        if ready { call("hammock.configure(c)", ["c": c.json]) }
    }

    public func setInfo(_ f: FilesInfo) {
        let i = FilesSession.infoJSON(f)
        guard !NSDictionary(dictionary: i).isEqual(to: info) else { return }
        info = i
        if ready { call("hammock.setInfo(i)", ["i": i]) }
    }

    func listing(_ l: [String: Any]) { call("hammock.listing(l)", ["l": l]) }
    func changed(_ paths: [String]) { call("hammock.changed(p)", ["p": paths]) }
    func relist() {
        guard ready else { return }
        call("hammock.relist && hammock.relist()", [:])
    }
    public func command(_ name: String) { call("hammock.command(n)", ["n": name]) }
    public func focus() { call("hammock.focus()", [:]) }

    /// A drag over the page (the Mac's, back over its own tree): the
    /// folder it would drop into, highlighted (nil point: none).
    public func dragOver(_ p: CGPoint?) async -> String? {
        let r = try? await webView.callAsyncJavaScript("return hammock.dragOver(x, y)",
                                                       arguments: ["x": p.map { $0.x } ?? NSNull(), "y": p.map { $0.y } ?? NSNull()],
                                                       in: nil, contentWorld: .page)
        return r as? String
    }

    /// Where a drop at p lands: the folder under it (the pane's own over
    /// empty space), its highlight cleared.
    public func dropAt(_ p: CGPoint) async -> String? {
        let r = try? await webView.callAsyncJavaScript("return hammock.dropAt(x, y)", arguments: ["x": p.x, "y": p.y],
                                                       in: nil, contentWorld: .page)
        return r as? String
    }

    public func dragEnded() { call("hammock.dragEnded()", [:]) }

    private func call(_ js: String, _ args: [String: Any]) {
        webView.callAsyncJavaScript(js, arguments: args, in: nil, in: .page) { r in
            if case .failure(let e) = r { DevLog.editor("files page: \(e.localizedDescription)") }
        }
    }
}

/// How a dragged file looks in its row: its symbol (FilesIcons' key) and
/// its colour ("#rrggbb", "" the text's).
public struct FilesDragLook {
    public var dir: Bool
    public var icon: String
    public var color: String
}

/// WKUserContentController keeps its handlers: this one lets the bridge go.
private final class FilesWeakHandler: NSObject, WKScriptMessageHandler {
    weak var target: (any WKScriptMessageHandler)?
    init(_ t: any WKScriptMessageHandler) { target = t }
    func userContentController(_ ucc: WKUserContentController, didReceive message: WKScriptMessage) {
        target?.userContentController(ucc, didReceive: message)
    }
}
