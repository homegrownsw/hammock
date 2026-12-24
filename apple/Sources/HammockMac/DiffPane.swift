import AppKit
import HammockKit
import SwiftUI
import WebKit

// Diff panes on the Mac: a git diff to review, like a pull request's Files
// Changed: the page (DiffBridge, in HammockKit) under the pane's header.

@MainActor
enum DiffUI {
    /// Opens a diff of the repository the focused pane is in, in a new tab
    /// just after the current one. source nil: what a pull request from its
    /// branch would show (uncommitted changes too), else what's uncommitted.
    /// pane: the repository that pane is in instead, beside its tab.
    static func review(_ model: AppModel, source: Hammock_V1_DiffSource? = nil, pane: String? = nil) {
        guard let group = pane.map({ model.group(ofPane: $0) }) ?? model.groupHere ?? model.groups.first else { return }
        let tab = pane.map { model.panes[$0].flatMap { model.tab(of: $0) } } ?? model.tabHere
        Task {
            do {
                try await model.openDiff(repo: repoFolder(model, pane: pane) ?? "", groupID: group.id, afterTab: tab?.id, source: source)
            } catch {
                // No diff pane to show it in yet: a note in the window.
                model.showToast("Couldn't show the changes: \(PaneNotices.why(error))")
            }
        }
    }

    /// Where to look for a repository: the pane's (or the focused one's)
    /// folder (an editor's file's, a diff's repository), else the Group's.
    static func repoFolder(_ model: AppModel, pane: String? = nil) -> String? {
        if let id = pane ?? model.paneHere, let p = model.panes[id] {
            if p.isEditor, !p.editor.path.isEmpty { return (p.editor.path as NSString).deletingLastPathComponent }
            if p.isDiff, !p.diff.repo.isEmpty { return p.diff.repo }
            if !p.cwd.isEmpty { return p.cwd }
        }
        if let g = pane.map({ model.group(ofPane: $0) }) ?? model.groupHere, !g.folder.isEmpty { return g.folder }
        return nil
    }

    /// The diff's commands for the menus and palette: the keybind id (after
    /// `diff_`), its title, an icon, and the page's command (diff.js) it runs.
    struct Command { let id, title, symbol, page: String }
    static let commands: [Command] = [
        .init(id: "finish_review", title: "Finish Review…", symbol: "checkmark.seal", page: "finish"),
        .init(id: "mark_viewed", title: "Mark File as Viewed", symbol: "checkmark.square", page: "viewed"),
        .init(id: "next_file", title: "Next File", symbol: "chevron.down.2", page: "nextFile"),
        .init(id: "previous_file", title: "Previous File", symbol: "chevron.up.2", page: "previousFile"),
        .init(id: "next_change", title: "Next Change", symbol: "chevron.down", page: "nextChange"),
        .init(id: "previous_change", title: "Previous Change", symbol: "chevron.up", page: "previousChange"),
        .init(id: "next_thread", title: "Next Comment", symbol: "text.bubble", page: "nextThread"),
        .init(id: "previous_thread", title: "Previous Comment", symbol: "text.bubble", page: "previousThread"),
        .init(id: "comment_file", title: "Comment on File", symbol: "plus.bubble", page: "fileComment"),
        .init(id: "open_file", title: "Open File in Editor", symbol: "square.and.pencil", page: "openFile"),
        .init(id: "send_comments", title: "Send Comments", symbol: "paperplane", page: "send"),
        .init(id: "whole_file", title: "Show Whole File or Changes", symbol: "doc.plaintext", page: "wholeFile"),
        .init(id: "toggle_split", title: "Split or Unified", symbol: "rectangle.split.2x1", page: "split"),
        .init(id: "toggle_wrap", title: "Wrap Long Lines", symbol: "text.word.spacing", page: "wrap"),
        .init(id: "hide_viewed", title: "Hide Viewed Files", symbol: "eye.slash", page: "hideViewed"),
        .init(id: "toggle_files", title: "Show or Hide Files", symbol: "sidebar.left", page: "files"),
        .init(id: "refresh", title: "Refresh", symbol: "arrow.clockwise", page: "refresh"),
        .init(id: "keyboard_shortcuts", title: "Diff Keyboard Shortcuts", symbol: "keyboard", page: "help"),
    ]

    static func run(_ model: AppModel, _ paneID: String, _ c: Command) {
        model.diffSession(paneID)?.command(c.page)
    }

    static var uncommitted: Hammock_V1_DiffSource { .with { $0.kind = .uncommitted } }
    static var branch: Hammock_V1_DiffSource { .with { $0.kind = .branch; $0.withUncommitted = true } }
    static var lastCommit: Hammock_V1_DiffSource { .with { $0.kind = .commit; $0.rev = "HEAD" } }
}

struct DiffPaneView: View {
    let model: AppModel
    let paneID: String
    let isFocused: Bool
    @State private var lease: PaneLease<DiffSession>?
    private var session: DiffSession? { lease?.session }
    /// Find in the diff (Edit ▸ Find).
    @State private var find = FindState()
    @Environment(\.colorScheme) private var colorScheme

    private var pane: Pane? { model.panes[paneID] }
    private var info: DiffInfo { pane?.diff ?? DiffInfo() }
    private var canDrive: Bool { model.group(ofPane: paneID)?.canDrive != false && model.group(ofPane: paneID)?.offline != true }

    var body: some View {
        VStack(spacing: 0) {
            header
                .paneHeaderHandle(paneID, model: model)
            PaneErrorBanner(paneID: paneID)
            if let session {
                DiffWebViewRep(model: model, session: session, paneID: paneID, isFocused: isFocused, config: config, info: info, find: find)
                    .overlay(alignment: .bottom) {
                        PanePopup(text: Bindable(session).error)
                    }
                    .paneFindBar(find, paneID: paneID)
            } else {
                Color.clear
            }
        }
        .animation(.easeOut(duration: 0.2), value: PaneNotices.shared.banners[paneID]?.id)
        .background(PaneWindowReader(paneID: paneID))
        .onAppear { if lease == nil { lease = model.leaseDiff(paneID) } }
    }

    private var config: DiffConfig {
        let dark = colorScheme == .dark
        let c = AppConfig.shared
        let agents = model.diffAgents(for: paneID)
        // Sending to an agent is the Group's owner's (a guest comments only).
        let canSend = model.group(ofPane: paneID).map { !$0.isRemote || $0.myRole == .owner } ?? true
        var conf = DiffConfig.from(theme: c.theme(isDark: dark), dark: dark, fontFamily: c.fontFamily ?? "SF Mono", fontSize: c.fontSize ?? 13,
                                   view: info.view, canDrive: canDrive, target: agents.target, agents: agents.agents, canSend: canSend,
                                   accent: .themeAccent)
        conf.editorName = model.group(ofPane: paneID)?.isRemote == true ? "" : DiffEditing.editorName
        return conf
    }

    private var header: some View {
        HStack(spacing: 8) {
            Image(systemName: "plusminus")
                .foregroundStyle(.secondary)
                .frame(width: 14)
            PaneKindMenu(model: model, paneID: paneID) {
                Text("Changes").fontWeight(.semibold)
            }
            .layoutPriority(1) // the folder gives way first
            Text((info.repo as NSString).abbreviatingWithTildeInPath)
                .foregroundStyle(.secondary)
                .lineLimit(1)
                .truncationMode(.head)
            Spacer(minLength: 6)
            if info.unread > 0 {
                Button {
                    session?.showNextUnread()
                } label: {
                    Text(info.unread == 1 ? "1 new reply" : "\(info.unread) new replies")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.white)
                        .padding(.horizontal, 7).padding(.vertical, 2)
                        .background(Color.themeAccent, in: Capsule())
                }
                .buttonStyle(.plain)
                .help("Go to the next reply you haven't seen (u in the diff)")
            }
            if info.queued > 0 {
                Text("\(info.queued) waiting to send")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, 7).padding(.vertical, 2)
                    .background(.quaternary, in: Capsule())
                    .help("Comments held until the agent has your answer: it's waiting on you")
            }
            if session?.loading == true {
                ProgressView().controlSize(.mini)
            }
            AvatarStack(model.presence(inPane: paneID), size: 18)
            if model.group(ofPane: paneID)?.canDrive == false {
                Text("View only")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, 7).padding(.vertical, 2)
                    .background(.quaternary, in: Capsule())
            }
            ZoomButton(model: model, paneID: paneID)
            PaneCloseButton(model: model, paneID: paneID)
        }
        .font(.callout)
        .padding(.leading, 15)
        .padding(.trailing, 12)
        .frame(height: 28)
        .background(isFocused ? Color.themeAccent.opacity(0.06) : Color.clear)
    }
}

struct DiffWebViewRep: NSViewRepresentable {
    let model: AppModel
    let session: DiffSession
    let paneID: String
    let isFocused: Bool
    let config: DiffConfig
    let info: DiffInfo
    let find: FindState

    final class Coordinator {
        var bridge: DiffBridge?
    }

    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeNSView(context: Context) -> DiffWK {
        var made: DiffWK?
        let bridge = DiffBridge(session: session) { conf in
            let v = DiffWK(frame: .zero, configuration: conf)
            made = v
            return v
        }
        context.coordinator.bridge = bridge
        let v = made!
        v.bridge = bridge
        v.model = model
        v.paneID = paneID
        bridge.onFocus = { [model, paneID] in model.viewFocused(paneID) }
        bridge.onOpenFile = { [model, paneID] path, line in
            DiffEditing.open(model, diffPane: paneID, path: path, line: line)
        }
        bridge.configure(config)
        bridge.setInfo(info)
        bridge.onFound = { [weak find] count, current in find?.found(count, current: current) }
        find.search = { [weak bridge] text, step in bridge?.find(text, step: step) }
        find.end = { [weak bridge] in bridge?.find("", step: 0) }
        v.isFocusTarget = isFocused
        return v
    }

    func updateNSView(_ v: DiffWK, context: Context) {
        context.coordinator.bridge?.configure(config)
        context.coordinator.bridge?.setInfo(info)
        v.isFocusTarget = isFocused
    }
}

/// The page's view: focus as the pane's, and a context menu without the
/// browser's items.
final class DiffWK: WKWebView {
    weak var bridge: DiffBridge?
    weak var model: AppModel?
    var paneID = ""
    private var observers: [NSObjectProtocol] = []

    var isFocusTarget = false {
        didSet { if isFocusTarget, !oldValue { focusSoon() } }
    }

    override init(frame: CGRect, configuration: WKWebViewConfiguration) {
        super.init(frame: frame, configuration: configuration)
        observers.append(NotificationCenter.default.addObserver(forName: TerminalNSView.refocus, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { if self?.isFocusTarget == true { self?.focusSoon() } }
        })
    }

    required init?(coder: NSCoder) { fatalError() }

    deinit {
        for o in observers { NotificationCenter.default.removeObserver(o) }
    }

    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }

    func focusSoon() {
        DispatchQueue.main.async { [weak self] in
            guard let self, self.isFocusTarget, !PaletteState.shared.isOpen, let w = self.window else { return }
            if !(w.firstResponder is NSView && (w.firstResponder as! NSView).isDescendant(of: self)) {
                w.makeFirstResponder(self)
            }
        }
    }

    override func willOpenMenu(_ menu: NSMenu, with event: NSEvent) {
        let drop: Set<String> = ["WKMenuItemIdentifierReload", "WKMenuItemIdentifierGoBack", "WKMenuItemIdentifierGoForward",
                                 "WKMenuItemIdentifierOpenLinkInNewWindow", "WKMenuItemIdentifierDownloadLinkedFile",
                                 "WKMenuItemIdentifierOpenImageInNewWindow", "WKMenuItemIdentifierDownloadImage",
                                 "WKMenuItemIdentifierOpenFrameInNewWindow", "WKMenuItemIdentifierShareMenu"]
        for item in menu.items where drop.contains(item.identifier?.rawValue ?? "") { menu.removeItem(item) }
        while menu.items.first?.isSeparatorItem == true { menu.removeItem(at: 0) }
        guard let model, let s = bridge?.session else { return }
        if !menu.items.isEmpty { menu.addItem(.separator()) }
        for id in ["finish_review", "mark_viewed", "keyboard_shortcuts"] {
            guard let c = DiffUI.commands.first(where: { $0.id == id }) else { continue }
            menu.addItem(ClosureItem(c.title, key: "diff_" + c.id) { s.command(c.page) })
        }
        menu.addItem(.separator())
        menu.addItem(ClosureItem("Refresh", key: "diff_refresh") { s.load(refresh: true) })
        if PaneActions.canCopyPath(model, paneID) {
            let id = paneID
            menu.addItem(ClosureItem("Copy Repository Path", key: "copy_path") { PaneActions.copyPath(model, id) })
        }
    }
}

// MARK: - Settings

/// Settings ▸ Editor: diff panes (the diff-* keys).
struct DiffSettingsSection: View {
    private var prefs: Prefs { .shared }
    /// Custom picked, before a command's typed (an empty one is Hammock's).
    @State private var custom = false

    /// The editors to pick from: the setting's value, and its name.
    private static let editors: [(String, String)] = [
        ("", "Hammock Editor"), ("$EDITOR", "Your $EDITOR"), ("code", "VS Code"), ("cursor", "Cursor"),
        ("zed", "Zed"), ("subl", "Sublime Text"),
    ]

    private var editorChoice: Binding<String> {
        Binding(
            get: {
                let v = prefs.string(.diffEditor)
                return !custom && Self.editors.contains { $0.0 == v } ? v : "custom"
            },
            set: { v in
                custom = v == "custom"
                if !custom { prefs.set(.diffEditor, v) }
            })
    }

    var body: some View {
        Section("Diff panes") {
            Picker("Open files in", selection: editorChoice) {
                ForEach(Self.editors, id: \.0) { Text($0.1).tag($0.0) }
                Divider()
                Text("Custom…").tag("custom")
            }
            .settingAnchor("diff.editor")
            if editorChoice.wrappedValue == "custom" {
                TextField("Command", text: prefs.stringBinding(.diffEditor), prompt: Text("nvim +{line} {file}"))
                    .font(.body.monospaced())
            }
            Picker("Layout", selection: prefs.stringBinding(.diffStyle)) {
                Text("Unified").tag("unified")
                Text("Split").tag("split")
            }
            .settingAnchor("diff.style")
            Toggle("Ignore whitespace", isOn: Binding(
                get: { prefs.string(.diffWhitespace) == "ignore" },
                set: { prefs.set(.diffWhitespace, $0 ? "ignore" : "show") }))
                .settingAnchor("diff.whitespace")
            Toggle("Wrap long lines", isOn: prefs.boolBinding(.diffWrap))
                .settingAnchor("diff.wrap")
            Picker("⌘Return in a comment", selection: prefs.stringBinding(.diffCommentAction)) {
                Text("Send to Agent").tag("send")
                Text("Add Comment").tag("comment")
            }
            .settingAnchor("diff.commentAction")
        }
    }
}
