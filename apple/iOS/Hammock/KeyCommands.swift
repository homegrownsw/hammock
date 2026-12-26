import GameController
import HammockKit
import SwiftUI
import UIKit

/// What a hardware keyboard's shortcut asks for (the iPad's menu bar too).
/// The screen it's about does it: the app's tab, the list, the tab of
/// several panes or the pane that's in front.
@MainActor
@Observable
final class KeyCommands {
    static let shared = KeyCommands()

    enum Command: Equatable {
        case show(String)
        case tab(by: Int)
        case tabNumber(Int)
        case pane(by: Int)
        case needsYou(by: Int)
        case agentView
        case newTab
        case newAgent
    }

    struct Request: Equatable {
        let id = UUID()
        let command: Command
    }

    private(set) var request: Request?

    /// Nothing's done behind the lock, or a Mac's screen.
    func send(_ command: Command) {
        guard !AppLockState.shared.shut, !AppLock.locked, ScreenShare.shared.state.phase != .open, !covered else { return }
        request = Request(command: command)
        switch command {
        case .tab, .tabNumber, .pane, .needsYou, .agentView: takeKeyboard()
        default: break
        }
    }

    /// A sheet or a full-screen cover is up: the screens under it stay put.
    private var covered: Bool {
        UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.flatMap(\.windows)
            .contains { $0.windowLevel == .normal && $0.rootViewController?.presentedViewController != nil }
    }

    private var taking: Task<Void, Never>?

    /// With a hardware keyboard, the terminal a shortcut brought up is typed
    /// in straight away, as on the Mac.
    func takeKeyboard() {
        taking?.cancel()
        guard GCKeyboard.coalesced != nil else { return }
        taking = Task {
            // Once it's slid in.
            try? await Task.sleep(for: .milliseconds(600))
            guard !Task.isCancelled,
                  let window = UIApplication.shared.connectedScenes.lazy.compactMap({ ($0 as? UIWindowScene)?.keyWindow }).first,
                  let pane = Push.shared.visiblePane?.pane else { return }
            Self.terminal(paneID: pane, in: window)?.becomeFirstResponder()
        }
    }

    private static func terminal(paneID: String, in view: UIView) -> TerminalUIView? {
        guard !view.isHidden, view.alpha > 0.01 else { return nil }
        if let t = view as? TerminalUIView, !t.preview, !t.exited, t.active, t.session?.paneID == paneID { return t }
        for v in view.subviews { if let t = terminal(paneID: paneID, in: v) { return t } }
        return nil
    }
}

/// The shortcuts, the Mac's own for each: held ⌘ lists them, and an iPad
/// has them in its menu bar.
struct HammockCommands: Commands {
    let session: Session

    var body: some Commands {
        // On a Mac's screen they're that Mac's.
        let off = session.model == nil || ScreenShare.shared.state.phase == .open || AppLockState.shared.shut
        CommandGroup(replacing: .appSettings) {
            item("Settings…", ",", .command, .show("settings")).disabled(off)
        }
        CommandGroup(replacing: .newItem) {
            Group {
                item("New Tab", "new_tab", .newTab)
                item("New Agent Tab…", "new_agent_tab", .newAgent)
            }
            .disabled(off)
        }
        CommandMenu("Go") {
            Group {
                item("Groups", "show_groups", .show("groups"))
                item("Sessions", "show_sessions", .show("sessions"))
                Divider()
                item("Next Tab", "next_tab", .tab(by: 1))
                item("Previous Tab", "previous_tab", .tab(by: -1))
                item("Next Pane", "next_pane", .pane(by: 1))
                item("Previous Pane", "previous_pane", .pane(by: -1))
                Divider()
                item("Next Agent That Needs You", "next_needs_you", .needsYou(by: 1))
                item("Previous Agent That Needs You", "previous_needs_you", .needsYou(by: -1))
                Divider()
                item("Toggle Agent View", "toggle_agent_view", .agentView)
                Menu("Tab") {
                    ForEach(1..<10) { n in
                        item("Tab \(n)", KeyEquivalent(Character("\(n)")), .command, .tabNumber(n))
                    }
                }
            }
            .disabled(off)
        }
    }

    private func item(_ title: LocalizedStringKey, _ key: KeyEquivalent, _ modifiers: EventModifiers, _ command: KeyCommands.Command) -> some View {
        Button(title) { KeyCommands.shared.send(command) }.keyboardShortcut(key, modifiers: modifiers)
    }

    /// With the default shortcut of the Mac's action of that name (Keybinds).
    private func item(_ title: LocalizedStringKey, _ action: String, _ command: KeyCommands.Command) -> some View {
        Button(title) { KeyCommands.shared.send(command) }.keyboardShortcut(Self.shortcut(action))
    }

    private static func shortcut(_ action: String) -> KeyboardShortcut? {
        guard let chord = Keybinds.byID[action]?.defaultChord, let key = chord.keyCharacter else { return nil }
        var m: EventModifiers = []
        if chord.modifiers.contains(.command) { m.insert(.command) }
        if chord.modifiers.contains(.shift) { m.insert(.shift) }
        if chord.modifiers.contains(.option) { m.insert(.option) }
        if chord.modifiers.contains(.control) { m.insert(.control) }
        return KeyboardShortcut(KeyEquivalent(key), modifiers: m)
    }
}

extension View {
    /// Does what a shortcut asks, while this screen's app tab is in front.
    func onKeyCommand(_ perform: @escaping (KeyCommands.Command) -> Void) -> some View {
        modifier(OnKeyCommand(perform: perform))
    }
}

private struct OnKeyCommand: ViewModifier {
    let perform: (KeyCommands.Command) -> Void
    @Environment(\.cockpitTab) private var tab

    func body(content: Content) -> some View {
        content.onChange(of: KeyCommands.shared.request) { _, r in
            guard let r, tab.isEmpty || AgentStarter.shared.shownTab == tab else { return }
            perform(r.command)
        }
    }
}
