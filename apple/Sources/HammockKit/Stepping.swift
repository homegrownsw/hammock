import Foundation

/// Going to the next or the previous of a list, wrapping.
public enum Stepping {
    /// The one `delta` along from `here`; from anywhere else, the first
    /// going on, or the last going back. Nil when there are none.
    public static func next(_ ids: [String], from here: String?, by delta: Int) -> String? {
        guard !ids.isEmpty else { return nil }
        guard let i = here.flatMap({ ids.firstIndex(of: $0) }) else { return delta > 0 ? ids.first : ids.last }
        return ids[((i + delta) % ids.count + ids.count) % ids.count]
    }
}

extension AppModel {
    /// The tab a screen opened for `id` (a tab, or a pane) shows.
    public func tab(shownBy id: String) -> WorkspaceTab? {
        tabs[id] ?? panes[id].flatMap { tab(of: $0) }
    }

    /// The panes of the agents that need you, in Needs You's order, once each.
    public var needsYouPaneIDs: [String] {
        var seen = Set<String>()
        return needsYou.map(\.paneID).filter { panes[$0] != nil && seen.insert($0).inserted }
    }
}
