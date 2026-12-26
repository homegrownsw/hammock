import Foundation
import SwiftUI

/// Git worktrees (the daemon's worktrees.go): a tab knows its branch and
/// the branch's pull request, and once that's merged, Remove Worktree is
/// offered for a tab in a linked worktree.
extension AppModel {
    /// Whether name can be a new worktree's (and its branch's): the daemon's
    /// rule (checkWorktreeName), so a sheet can say before it's refused.
    public nonisolated static func canNameWorktree(_ name: String) -> Bool {
        name.wholeMatch(of: #/[A-Za-z0-9][A-Za-z0-9._/\-]*/#) != nil && name.utf8.count <= 100 && !name.contains("..") && !name.contains("//")
            && !name.hasSuffix("/") && !name.hasSuffix(".lock")
    }

    /// Remove Worktree is offered for the tab: its worktree's branch was
    /// merged a while ago, in a Group on one of your computers (a Group
    /// shared with you is its host's to clean up).
    public func canRemoveWorktree(_ tab: WorkspaceTab) -> Bool {
        guard tab.hasGit, tab.git.removable, let g = group(of: tab) else { return false }
        return !g.isRemote || g.isOnLinkedComputer
    }

    /// Removes the tab's worktree the repository's own way; the tabs in it
    /// close. force: even with uncommitted changes (asked first).
    @discardableResult
    public func removeWorktree(_ tabID: String, force: Bool) async -> Bool {
        if await run({ $0.removeWorktree = .with { $0.tabID = tabID; $0.force = force } }) != nil { return true }
        showToast("Couldn't remove the worktree: \(lastError ?? "unknown error")")
        return false
    }

    /// The panes of the tabs in the tab's worktree (they close with it).
    public func panesInWorktree(of tab: WorkspaceTab) -> [Pane] {
        tabs.values.filter { $0.hasGit && $0.git.worktree == tab.git.worktree }.flatMap { panes(in: $0) }
    }

    /// The agent in the tab that its pull request's failing checks go to (the
    /// one its row stands for, else the focused one, else the first), while
    /// some fail: nil without one, or in a Group shared with you.
    public func failuresAgent(of tab: WorkspaceTab) -> Pane? {
        guard tab.hasGit, tab.git.checks?.state == .failing, let g = group(of: tab), !g.isRemote || g.isOnLinkedComputer, !g.offline else { return nil }
        return Self.failuresAgent(in: panes(in: tab), focused: tab.focusedPaneID)
    }

    nonisolated static func failuresAgent(in panes: [Pane], focused: String) -> Pane? {
        let agents = panes.filter { $0.hasAgent && !$0.agent.harness.isEmpty && !$0.exited && $0.agent.state != .exited }
        let shown = shownAgentPane(in: panes, focused: focused)?.id
        return agents.first { $0.id == shown } ?? agents.first { $0.id == focused } ?? agents.first
    }

    /// Tells an agent of its tab's pull request's failing checks, in the
    /// daemon's words (prchecks.go): now, or once it can take it.
    public func sendFailures(to agent: Pane) {
        let name = agent.displayName.prefix(1).uppercased() + agent.displayName.dropFirst()
        Task {
            guard let r = await run({ $0.sendPullRequestFailures = .with { $0.paneID = agent.id } }) else {
                showToast("Couldn't send the failures: \(lastError ?? "unknown error")")
                return
            }
            showToast(r.pullRequestFailuresReply.queued ? "\(name) gets the failures once it can take them" : "Sent the failures to \(name)")
        }
    }

    /// What Remove Worktree's confirmation says: the command that runs,
    /// what closes and what's lost (warnBusy: as closing a tab would warn of
    /// agents at work). canRemove false: it has uncommitted changes the
    /// repository's own command won't drop, so there's nothing to confirm.
    public func removeWorktreeQuestion(_ tab: WorkspaceTab, warnBusy: Bool = true) -> (title: String, message: String, canRemove: Bool) {
        let g = tab.git
        if g.needsClean {
            return ("“\(g.worktreeName)” has uncommitted changes",
                    "Commit or discard them first: \(g.removeWith) won't remove it with them.", false)
        }
        var lines = [(g.pr.state == "closed" ? "Its pull request was closed." : "Its branch is merged.") + " The tabs in it close."]
        if g.dirty { lines.append("It has uncommitted changes, which are lost.") }
        if let busy = closeWarning(panesInWorktree(of: tab), warnBusy: warnBusy) { lines.append(busy) }
        lines.append("Runs: \(g.removeWith)")
        return ("Remove the worktree “\(g.worktreeName)”?", lines.joined(separator: "\n\n"), true)
    }
}

extension Hammock_V1_TabGit {
    /// The worktree's folder's name ("pricing").
    public var worktreeName: String { (worktree as NSString).lastPathComponent }

    /// The tab's git state in words, for a tooltip or VoiceOver:
    /// "Worktree on pricing · Pull request #42, open · 2 checks failing: lint, test".
    public var summary: String {
        var parts: [String] = []
        if !branch.isEmpty {
            parts.append((worktree.isEmpty ? "On " : jj ? "Workspace on " : "Worktree on ") + branch)
        } else if !worktree.isEmpty {
            parts.append((jj ? "Workspace " : "Worktree ") + worktreeName) // (a jj workspace is on no branch)
        }
        if hasPr, pr.number > 0 {
            parts.append("Pull request #\(pr.number), \(pr.state)" + (pr.title.isEmpty ? "" : ": \(pr.title)"))
        }
        if let c = checks?.summary { parts.append(c) }
        return parts.joined(separator: " · ")
    }

    /// Its open pull request's checks, if it has any.
    public var checks: Hammock_V1_PullRequestChecks? {
        hasPr && pr.number > 0 && pr.hasChecks ? pr.checks : nil
    }

    /// Its pull request's page, to open or copy: a web address only (a
    /// Group shared with you says what its host's `gh` found).
    public var pullRequestURL: URL? {
        guard hasPr, pr.number > 0, let u = URL(string: pr.url), u.scheme?.lowercased() == "https", u.host()?.isEmpty == false else { return nil }
        return u
    }

    /// Whether the tab shows a git mark: a linked worktree, or a pull request.
    public var shown: Bool { !worktree.isEmpty || (hasPr && pr.number > 0) }

    /// Its mark's symbol: the pull request's state, else a branch.
    public var symbol: String {
        guard hasPr, pr.number > 0 else { return "arrow.triangle.branch" }
        return pr.state == "merged" ? "arrow.triangle.merge" : "arrow.triangle.pull"
    }

    /// Its mark's colour: a pull request's state as GitHub shows it (open
    /// green, merged purple, closed red); a draft or a bare branch quiet.
    /// Status colours, not the theme's accent: they mean the same as on
    /// GitHub whatever the theme.
    public var tint: Color? {
        guard hasPr, pr.number > 0 else { return nil }
        switch pr.state {
        case "open": return .green
        case "merged": return .purple
        case "closed": return .red
        default: return nil
        }
    }
}

extension Hammock_V1_PullRequestChecks {
    /// "2 checks failing: lint, test", "3 checks running", "Checks passing".
    public var summary: String? {
        func count(_ n: Int32) -> String { n == 1 ? "1 check" : "\(n) checks" }
        switch state {
        case .failing:
            let names = failing.map(\.name), more = Int(failed) - names.count
            return "\(count(failed)) failing" + (names.isEmpty ? "" : ": " + names.joined(separator: ", ") + (more > 0 ? " and \(more) more" : ""))
        case .running: return "\(count(running)) running"
        case .passing: return "Checks passing"
        default: return nil
        }
    }
}

/// A tab's git mark: its pull request's state, or a branch for a worktree,
/// with a badge while the pull request's checks fail (a cross) or run (a dot).
public struct GitMark: View {
    let git: Hammock_V1_TabGit
    var size: CGFloat

    public init(_ git: Hammock_V1_TabGit, size: CGFloat = 11) {
        self.git = git
        self.size = size
    }

    public var body: some View {
        Image(systemName: git.symbol)
            .font(.system(size: size, weight: .medium))
            .foregroundStyle(git.tint.map { AnyShapeStyle($0) } ?? AnyShapeStyle(.tertiary))
            .overlay(alignment: .bottomTrailing) { badge.offset(x: size * 0.3, y: size * 0.2) }
            .accessibilityLabel(git.summary)
    }

    /// Status colours, as the mark's own.
    @ViewBuilder
    private var badge: some View {
        switch git.checks?.state {
        case .failing:
            Image(systemName: "xmark.circle.fill")
                .font(.system(size: size * 0.7, weight: .bold))
                .symbolRenderingMode(.palette)
                .foregroundStyle(.white, .red)
        case .running:
            Circle().fill(.orange).frame(width: size * 0.45, height: size * 0.45)
        default: EmptyView()
        }
    }
}

/// Why closing panes needs a yes, if it does: an agent at work (unless
/// warnBusy is off), or programs other than an agent at rest still running.
@MainActor
public func closeWarning(_ panes: [Pane], warnBusy: Bool) -> String? {
    let busy = warnBusy ? panes.filter { p in
        p.hasAgent && !p.exited && ([.working, .needsInput, .starting].contains(p.agent.shownState) || p.agent.subagents > 0)
    } : []
    if busy.count > 1 { return "\(busy.count) agents are still at work. Closing stops them." }
    if let p = busy.first {
        let a = p.agent
        let doing = a.shownState == .needsInput ? "is waiting for you" : a.runningCommand ? "is running a command"
            : a.shownState == .idle ? "has \(a.subagents == 1 ? "a subagent" : "\(a.subagents) subagents") still running" : "is still working"
        return "\(p.displayName.capitalized) \(doing). Closing stops it."
    }
    var names: [String] = []
    for p in panes {
        for n in p.processes where !(p.hasAgent && n.lowercased() == p.agent.harness.lowercased()) && !names.contains(n) { names.append(n) }
    }
    guard !names.isEmpty else { return nil }
    return ListFormatter.localizedString(byJoining: names) + (names.count == 1 ? " is" : " are") + " still running in it and will be stopped."
}
