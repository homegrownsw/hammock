import AppKit
import HammockKit
import SwiftUI

/// Edit ▸ Find, Find Next and Find Previous, and the palette's, for the
/// focused pane, whatever it is: a browser's find in page, an editor's own
/// find, a files pane's filter, and the find bar terminals, the agent view
/// and diffs have (FindBar).
@MainActor
enum PaneFind {
    enum Target {
        case browser, editor, files
        /// A terminal, the agent view or a diff: the find bar.
        case bar
    }

    /// What Find does in the pane, nil when it has nothing to find in (a
    /// simulator, a log's console, a page on another computer).
    static func target(_ model: AppModel, _ id: String?) -> Target? {
        guard let id, let p = model.panes[id] else { return nil }
        switch p.kind {
        case .browser: return model.group(ofPane: id)?.isRemote == true ? nil : .browser
        case .editor: return .editor
        case .files: return .files
        case .diff: return .bar
        case .terminal, .unspecified:
            // A log's console filters itself; its raw output is a terminal.
            if p.isLog, !LogUI.shared.showsRaw(id) { return nil }
            return .bar
        default: return nil
        }
    }

    /// Find's name in the menu for the pane.
    static func title(_ model: AppModel, _ id: String?) -> String {
        switch target(model, id) {
        case .browser: "Find in Page…"
        case .files: "Filter Files…"
        default: "Find…"
        }
    }

    /// Whether Find Next and Find Previous do anything (a filter has no next).
    static func steps(_ model: AppModel, _ id: String?) -> Bool {
        switch target(model, id) {
        case .browser, .editor, .bar: true
        case .files, nil: false
        }
    }

    /// Find (0), Find Next (1) or Find Previous (-1) in the pane.
    static func run(_ model: AppModel, _ id: String?, step: Int) {
        guard let id else { return }
        switch target(model, id) {
        case .browser: (step == 0 ? BrowserCommand.find : step > 0 ? .findNext : .findPrevious).post()
        case .editor: EditorUI.shared.run(model, id, step == 0 ? "find" : step > 0 ? "findNext" : "findPrevious")
        case .files: if step == 0 { model.filesSession(id)?.command("filter") }
        case .bar: post(step, pane: id)
        case nil: break
        }
    }

    /// The director's `find` (HMK_DEBUG_DIRECTOR): the pane's find bar
    /// looking for text, or its Next ("next"), Previous ("previous") or Done ("close").
    static func debug(_ pane: String, _ what: String) {
        switch what {
        case "next": post(1, pane: pane)
        case "previous": post(-1, pane: pane)
        case "close": NotificationCenter.default.post(name: debugText, object: nil, userInfo: ["pane": pane])
        default:
            post(0, pane: pane)
            NotificationCenter.default.post(name: debugText, object: nil, userInfo: ["pane": pane, "text": what])
        }
    }
    static let debugText = Notification.Name("HammockPaneFindDebug")

    /// To the find bar of the pane, in the window you're in (one of its own, or the main one).
    static let notification = Notification.Name("HammockPaneFind")
    private static func post(_ step: Int, pane: String) {
        NotificationCenter.default.post(name: notification, object: nil,
                                        userInfo: ["step": step, "pane": pane, "window": DetachedWindows.shared.keyScope?.id.uuidString ?? ""])
    }
}

extension View {
    /// The pane's find bar over its top (pushing what's under it down, or
    /// floating over a terminal's top right, which mustn't change size), and
    /// Edit ▸ Find's way to it. nextIsUp: the next match is further up
    /// (a terminal's, going back through its scrollback).
    func paneFindBar(_ find: FindState, paneID: String, floating: Bool = false, nextIsUp: Bool = false) -> some View {
        modifier(PaneFindBarHost(find: find, paneID: paneID, floating: floating, nextIsUp: nextIsUp))
    }
}

private struct PaneFindBarHost: ViewModifier {
    let find: FindState
    let paneID: String
    let floating: Bool
    let nextIsUp: Bool
    @Environment(\.windowScope) private var windowScope

    func body(content: Content) -> some View {
        Group {
            if floating {
                content.overlay(alignment: .topTrailing) {
                    if find.open {
                        FindBar(find: find, floating: true, nextIsUp: nextIsUp)
                            .padding(.top, 6)
                            .padding(.trailing, 14)
                            .transition(.move(edge: .top).combined(with: .opacity))
                    }
                }
            } else {
                VStack(spacing: 0) {
                    if find.open {
                        FindBar(find: find, floating: false, nextIsUp: nextIsUp)
                            .transition(.move(edge: .top).combined(with: .opacity))
                    }
                    content
                }
            }
        }
        .animation(.snappy(duration: 0.18), value: find.open)
        .onReceive(NotificationCenter.default.publisher(for: PaneFind.notification)) { n in
            // Only in the window it was meant for (the pane may show in two).
            guard (n.userInfo?["window"] as? String ?? "") == (windowScope?.id.uuidString ?? ""),
                  n.userInfo?["pane"] as? String == paneID, let step = n.userInfo?["step"] as? Int else { return }
            if step == 0 {
                find.show()
                FindBar.focus(find)
            } else {
                find.step(step)
            }
        }
        .onChange(of: find.text) { _, t in if find.open { find.search?(t, 0) } }
        .onReceive(NotificationCenter.default.publisher(for: PaneFind.debugText)) { n in
            guard n.userInfo?["pane"] as? String == paneID else { return }
            if let t = n.userInfo?["text"] as? String { find.text = t } else { find.close() }
        }
    }
}

/// A find bar: what to look for, how many matches and which is current,
/// Previous, Next and Done. Return finds the next, ⇧Return the previous,
/// Esc closes it, giving the pane the keyboard back.
struct FindBar: View {
    let find: FindState
    var floating = false
    var nextIsUp = false
    @FocusState private var focused: Bool

    /// Edit ▸ Find with the bar already open: its field takes the keyboard again.
    static let refocus = Notification.Name("HammockFindBarFocus")
    static func focus(_ find: FindState) {
        NotificationCenter.default.post(name: refocus, object: ObjectIdentifier(find))
    }

    var body: some View {
        @Bindable var find = find
        HStack(spacing: 6) {
            Image(systemName: "magnifyingglass").font(.system(size: 11, weight: .medium)).foregroundStyle(.secondary)
            TextField("Find", text: $find.text)
                .textFieldStyle(.plain)
                .font(.callout)
                .focused($focused)
                .onSubmit { find.step(NSEvent.modifierFlags.contains(.shift) ? -1 : 1); focused = true }
                .onKeyPress(.escape) { close(); return .handled }
                .frame(minWidth: 80)
            if !find.text.isEmpty {
                Text(find.matches == 0 ? (find.searching ? "Searching…" : "Not found") : find.current == 0 ? "\(find.matches)" : "\(find.current) of \(find.matches)")
                    .font(.caption)
                    .monospacedDigit()
                    .foregroundStyle(find.matches == 0 && !find.searching ? Color.red.opacity(0.8) : .secondary)
                    .lineLimit(1)
                    .fixedSize()
            }
            let up = nextIsUp ? 1 : -1
            button("chevron.up", up > 0 ? Keys.hint("Next", "find_next") : Keys.hint("Previous", "find_previous"),
                   label: up > 0 ? "Next Match" : "Previous Match") { find.step(up) }
            button("chevron.down", up > 0 ? Keys.hint("Previous", "find_previous") : Keys.hint("Next", "find_next"),
                   label: up > 0 ? "Previous Match" : "Next Match") { find.step(-up) }
            Button("Done") { close() }
                .buttonStyle(.borderless)
                .font(.callout)
                .padding(.leading, 2)
        }
        .padding(.leading, floating ? 10 : 15)
        .padding(.trailing, 8)
        .frame(height: 30)
        .modifier(FindBarBackground(floating: floating))
        .onAppear { DispatchQueue.main.async { focused = true } }
        .onReceive(NotificationCenter.default.publisher(for: Self.refocus)) { n in
            if n.object as? ObjectIdentifier == ObjectIdentifier(find) { DispatchQueue.main.async { focused = true } }
        }
    }

    private func close() {
        focused = false
        find.close()
        NotificationCenter.default.post(name: TerminalNSView.refocus, object: nil)
    }

    private func button(_ symbol: String, _ help: String, label: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: symbol)
                .font(.system(size: 12, weight: .medium))
                .frame(width: 24, height: 22)
                .contentShape(Rectangle())
        }
        .buttonStyle(.borderless)
        .disabled(find.matches == 0)
        .tooltip(help, label: label)
    }
}

private struct FindBarBackground: ViewModifier {
    let floating: Bool
    func body(content: Content) -> some View {
        if floating {
            content
                .frame(width: 340)
                .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(Color.primary.opacity(0.12)))
                .shadow(color: .black.opacity(0.18), radius: 8, y: 3)
        } else {
            content
                .background(Color.primary.opacity(0.04))
                .overlay(alignment: .bottom) { Divider() }
        }
    }
}
