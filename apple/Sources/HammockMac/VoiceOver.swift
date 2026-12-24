import AppKit
import HammockKit
import SwiftUI

/// What VoiceOver says of things that only show (a card fading in, a row
/// highlighted from the search field), and what it reads of rows drawn as
/// plain views (the sidebar's tabs and Groups, the tab strip's pills).
@MainActor
enum VoiceOver {
    /// VoiceOver is on: announcements are made only then.
    static var isRunning: Bool { NSWorkspace.shared.isVoiceOverEnabled }

    /// When each announcement about something (`about`) was last made.
    private static var recent: [String: Date] = [:]

    /// Says text, politely: after what VoiceOver is saying, without
    /// interrupting it. `about` names what it's about (an agent's attention
    /// item, a card), so one thing told twice in a moment (its notice card
    /// after the announcement it needs you) is said once.
    static func announce(_ text: String, about key: String? = nil) {
        let text = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard isRunning, !text.isEmpty else { return }
        if let key {
            let now = Date()
            if let last = recent[key], now.timeIntervalSince(last) < 10 { return }
            recent = recent.filter { now.timeIntervalSince($0.value) < 10 }
            recent[key] = now
        }
        let element: Any = NSApp.mainWindow ?? NSApp.keyWindow ?? NSApp as Any
        NSAccessibility.post(element: element, notification: .announcementRequested, userInfo: [
            .announcement: text,
            .priority: NSAccessibilityPriorityLevel.medium.rawValue,
        ])
    }

    /// A tab as VoiceOver reads it: its name, then what its agent is doing
    /// (as its row's icon shows), and anything else its row marks.
    static func label(_ model: AppModel, tab: WorkspaceTab) -> String {
        var parts = [model.title(of: tab)]
        let panes = model.panes(in: tab)
        if !panes.isEmpty, panes.allSatisfy(\.exited) {
            parts.append("exited")
        } else if model.hasAgentWaitingOnLimit(tab) {
            parts.append("waiting for its usage limit")
        } else if model.hasSleepingAgent(tab) {
            parts.append("asleep")
        } else if let state = model.agentState(of: tab), let said = said(state) {
            parts.append(said)
        }
        if model.hasBell(tab) { parts.append("bell rang") }
        if model.schedule(of: tab) != nil { parts.append("automation run") }
        if panes.count > 1 { parts.append("\(panes.count) panes") }
        return parts.joined(separator: ", ")
    }

    /// An agent's state, as a tab's icon shows it. The finished state a
    /// tab shows only until you've looked (AppModel.agentState) is unread.
    static func said(_ state: AgentState) -> String? {
        switch state {
        case .needsInput: "needs you"
        case .working: "agent working"
        case .starting: "agent starting"
        case .idle: "finished, unread"
        case .errored: "errored"
        case .exited: "exited"
        default: nil
        }
    }

    /// A Group's header as VoiceOver reads it: its name, whose computer
    /// it's on, and collapsed, what its hidden tabs' agents are doing.
    static func label(_ model: AppModel, group: WorkspaceGroup, collapsed: Bool, summary: AgentState?) -> String {
        var parts = ["\(model.title(of: group)), Group"]
        if let c = model.computer(of: group) {
            parts.append(c.name)
        } else if group.isRemote {
            parts.append(model.hostLabel(of: group))
        } else if group.isShared {
            parts.append("shared")
        }
        if group.offline { parts.append(group.isOnLinkedComputer ? "asleep" : "offline") }
        if collapsed {
            let n = group.tabIds.count
            parts.append(n == 1 ? "1 tab" : "\(n) tabs")
            if let summary, let said = said(summary) { parts.append(said) }
        }
        return parts.joined(separator: ", ")
    }
}

/// A tab's row or pill as one VoiceOver element: what it is (VoiceOver.label),
/// whether it's the selected tab, a button that selects it, and its row's
/// common actions, the rest being in its context menu.
struct TabAccessibility: ViewModifier {
    let model: AppModel
    let tab: WorkspaceTab
    let selected: Bool
    let select: () -> Void

    func body(content: Content) -> some View {
        content
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(VoiceOver.label(model, tab: tab))
            .accessibilityAddTraits(selected ? [.isButton, .isSelected] : .isButton)
            .accessibilityAction { select() }
            .accessibilityActions {
                Button("Rename Tab…") { TabSheets.shared.rename(tab) }
                if model.canRemoveWorktree(tab) {
                    Button("Remove Worktree…") { WorktreeUI.remove(model, tab) }
                }
                Button("Close Tab") { CloseGuard.confirm(model, tab: tab) { Task { await model.closeTab(tab.id) } } }
            }
    }
}
