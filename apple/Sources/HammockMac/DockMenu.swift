import AppKit
import HammockKit

/// The Dock icon's menu, above macOS's own items: the agents that need you,
/// then a new tab.
@MainActor
enum DockMenu {
    /// Kept while macOS shows it: its items run their own closures.
    private static var menu: NSMenu?
    private static let most = 8

    static func make(_ model: AppModel) -> NSMenu {
        let m = NSMenu()
        let needs = NeedsYouView.attention(model).filter { $0.state != .idle && model.panes[$0.paneID] != nil }
        if !needs.isEmpty {
            m.addItem(.sectionHeader(title: "Needs You"))
            for item in needs.prefix(most) {
                let tab = model.panes[item.paneID].flatMap { model.tab(of: $0) }
                let title = [tab.map { model.title(of: $0) } ?? "Agent", model.group(ofPane: item.paneID).map { model.title(of: $0) }]
                    .compactMap { $0 }.joined(separator: " · ")
                m.addItem(ClosureItem(title, key: nil) { WorkspaceWindow.show(); model.reveal(paneID: item.paneID) })
            }
            m.addItem(.separator())
        }
        if let group = model.currentGroup ?? model.groups.first, group.canAddTabs {
            m.addItem(ClosureItem("New Tab", key: nil) { WorkspaceWindow.show(); Task { await model.createTab(in: group.id) } })
            m.addItem(ClosureItem("New Agent Tab…", key: nil) { WorkspaceWindow.show(); AgentLauncher.shared.open(model) })
        }
        menu = m
        return m
    }
}
