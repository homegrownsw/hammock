import Foundation

/// A tab with an agent, represented by its most pressing agent pane: one
/// row of Sessions (the phones' tab, the Mac sidebar's view).
public struct SessionEntry: Identifiable {
    public let tab: WorkspaceTab
    public let pane: Pane
    public var id: String { tab.id }

    public init(tab: WorkspaceTab, pane: Pane) {
        self.tab = tab
        self.pane = pane
    }
}

/// Agent sessions, most pressing first: waiting for you (or failed),
/// working (then at rest with subagents still running), finished and not
/// yet looked at, then at rest. Each newest change first.
public struct SessionSections {
    public var needsYou: [SessionEntry] = []
    public var working: [SessionEntry] = []
    public var finished: [SessionEntry] = []
    public var recent: [SessionEntry] = []

    public init(needsYou: [SessionEntry] = [], working: [SessionEntry] = [], finished: [SessionEntry] = [], recent: [SessionEntry] = []) {
        self.needsYou = needsYou
        self.working = working
        self.finished = finished
        self.recent = recent
    }

    public var isEmpty: Bool { needsYou.isEmpty && working.isEmpty && finished.isEmpty && recent.isEmpty }

    /// Every section's sessions, in order.
    public var all: [SessionEntry] { needsYou + working + finished + recent }

    /// Recent as shown: the last 48 hours', the rest on asking (`all`), and
    /// all of them when none are that new; and whether there are more to
    /// ask for (Show More, or Show Less).
    public func shownRecent(all: Bool, now: Date) -> (rows: [SessionEntry], more: Bool) {
        let cutoff = Int64((now.timeIntervalSince1970 - 48 * 3600) * 1000)
        let fresh = recent.filter { $0.pane.agent.stateSinceUnixMs >= cutoff }
        return (all || fresh.isEmpty ? recent : fresh, !fresh.isEmpty && fresh.count < recent.count)
    }

    /// Without these panes' rows at rest (a scheduled run shown on its own).
    public func without(panes: Set<String>) -> SessionSections {
        guard !panes.isEmpty else { return self }
        return SessionSections(needsYou: needsYou, working: working, finished: finished.filter { !panes.contains($0.pane.id) },
                               recent: recent.filter { !panes.contains($0.pane.id) })
    }
}

extension AppModel {
    /// The agent sessions in these Groups' tabs, one per tab, sorted into
    /// Needs You, Working, Finished (not yet looked at) and Recent.
    public func sessionSections(in groups: [WorkspaceGroup]) -> SessionSections {
        var out = SessionSections()
        // At rest with subagents still running: Working, after those at it.
        var delegating: [SessionEntry] = []
        let rank: [AgentState: Int] = [.needsInput: 0, .errored: 1, .working: 2, .starting: 2, .idle: 3]
        for group in groups {
            for tab in tabs(in: group) {
                let agents = panes(in: tab).filter { $0.hasAgent && !$0.exited && rank[$0.agent.shownState] != nil }
                guard let p = agents.min(by: { rank[$0.agent.shownState]! < rank[$1.agent.shownState]! }) else { continue }
                let row = SessionEntry(tab: tab, pane: p)
                switch p.agent.shownState {
                case .needsInput, .errored: out.needsYou.append(row)
                case .working, .starting: out.working.append(row)
                // Waiting out a usage limit is at rest, seen or not.
                case .idle where !p.agent.seen && !p.agent.waitingOnLimit: out.finished.append(row)
                case .idle where p.agent.restingWithSubagents: delegating.append(row)
                default: out.recent.append(row)
                }
            }
        }
        // Newest change first.
        for k in [\SessionSections.needsYou, \SessionSections.working, \SessionSections.finished, \SessionSections.recent] {
            out[keyPath: k].sort { $0.pane.agent.stateSinceUnixMs > $1.pane.agent.stateSinceUnixMs }
        }
        out.working += delegating.sorted { $0.pane.agent.stateSinceUnixMs > $1.pane.agent.stateSinceUnixMs }
        return out
    }
}
