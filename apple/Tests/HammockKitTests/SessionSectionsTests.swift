import Foundation
import Testing
@testable import HammockKit

/// Sessions (the phones' tab, the Mac sidebar's view): one row a tab, for
/// its most pressing agent, in Needs You, Working and Recent, newest first.
@MainActor
@Suite(.serialized) struct SessionSectionsTests {
    private func agent(_ state: Hammock_V1_AgentState, since: Int64, seen: Bool = true, subagents: Int32 = 0) -> Hammock_V1_Agent {
        .with { $0.harness = "claude"; $0.state = state; $0.stateSinceUnixMs = since; $0.seen = seen; $0.subagents = subagents }
    }

    private func model() -> AppModel {
        let m = AppModel(socketPath: "/nonexistent", clientKind: "test")
        m.apply(.with {
            $0.full = true
            $0.groups = [
                .with { $0.id = "gp_a"; $0.name = "A"; $0.order = 0; $0.tabIds = ["tb_ask", "tb_old", "tb_two", "tb_shell"] },
                .with { $0.id = "gp_b"; $0.name = "B"; $0.order = 1; $0.tabIds = ["tb_new", "tb_work", "tb_done"] },
            ]
            $0.tabs = [("tb_ask", "gp_a"), ("tb_old", "gp_a"), ("tb_shell", "gp_a"), ("tb_new", "gp_b"), ("tb_work", "gp_b"), ("tb_done", "gp_b")]
                .map { t in .with { $0.id = t.0; $0.groupID = t.1; $0.layout = .with { $0.paneID = "pn_" + t.0.dropFirst(3) } } }
                + [.with {
                    $0.id = "tb_two"; $0.groupID = "gp_a"
                    $0.layout = .with { $0.split = .with { $0.children = [.with { $0.paneID = "pn_two_rest" }, .with { $0.paneID = "pn_two_err" }] } }
                }]
            $0.panes = [
                .with { $0.id = "pn_ask"; $0.tabID = "tb_ask"; $0.agent = agent(.needsInput, since: 100) },
                .with { $0.id = "pn_old"; $0.tabID = "tb_old"; $0.agent = agent(.idle, since: 10) },
                // A tab of two agents is one session: the one that needs you.
                .with { $0.id = "pn_two_rest"; $0.tabID = "tb_two"; $0.agent = agent(.idle, since: 50) },
                .with { $0.id = "pn_two_err"; $0.tabID = "tb_two"; $0.agent = agent(.errored, since: 40) },
                // No agent: not a session.
                .with { $0.id = "pn_shell"; $0.tabID = "tb_shell" },
                // Finished, not yet looked at.
                .with { $0.id = "pn_done"; $0.tabID = "tb_done"; $0.agent = agent(.idle, since: 95, seen: false) },
                .with { $0.id = "pn_new"; $0.tabID = "tb_new"; $0.agent = agent(.idle, since: 90) },
                .with { $0.id = "pn_work"; $0.tabID = "tb_work"; $0.agent = agent(.working, since: 70) },
            ]
        })
        return m
    }

    @Test func sortsTabsBySectionNewestFirst() {
        let m = model()
        let s = m.sessionSections(in: m.groups)
        #expect(s.needsYou.map(\.pane.id) == ["pn_ask", "pn_two_err"])
        #expect(s.working.map(\.pane.id) == ["pn_work"])
        #expect(s.recent.map(\.pane.id) == ["pn_new", "pn_old"])
        #expect(s.finished.map(\.pane.id) == ["pn_done"])
    }

    @Test func onlyTheGroupsGiven() {
        let m = model()
        let s = m.sessionSections(in: m.groups.filter { $0.id == "gp_b" })
        #expect(s.needsYou.isEmpty)
        #expect(s.working.map(\.tab.id) == ["tb_work"])
        #expect(s.recent.map(\.tab.id) == ["tb_new"])
    }

    @Test func startingIsWorkingAndExitedIsGone() {
        let m = model()
        m.apply(.with {
            $0.panes = [
                .with { $0.id = "pn_work"; $0.tabID = "tb_work"; $0.agent = agent(.starting, since: 75) },
                .with { $0.id = "pn_new"; $0.tabID = "tb_new"; $0.exited = true; $0.agent = agent(.idle, since: 90) },
            ]
        })
        let s = m.sessionSections(in: m.groups)
        #expect(s.working.map(\.pane.id) == ["pn_work"])
        #expect(!s.recent.contains { $0.pane.id == "pn_new" })
    }

    @Test func restingWithSubagentsIsWorkingAfterThoseAtIt() {
        let m = model()
        m.apply(.with {
            $0.panes = [
                // Newer than pn_work, but only its subagents are at it.
                .with { $0.id = "pn_new"; $0.tabID = "tb_new"; $0.agent = agent(.idle, since: 90, subagents: 2) },
                // Not yet looked at: still Finished.
                .with { $0.id = "pn_done"; $0.tabID = "tb_done"; $0.agent = agent(.idle, since: 95, seen: false, subagents: 1) },
            ]
        })
        let s = m.sessionSections(in: m.groups)
        #expect(s.working.map(\.pane.id) == ["pn_work", "pn_new"])
        #expect(s.finished.map(\.pane.id) == ["pn_done"])
        #expect(s.recent.map(\.pane.id) == ["pn_old"])
    }

    @Test func recentShowsTheLast48HoursThenMore() {
        let now = Date(timeIntervalSince1970: 1_000_000)
        let ms = { (hoursAgo: Double) in Int64((now.timeIntervalSince1970 - hoursAgo * 3600) * 1000) }
        let pane = { (id: String, h: Double) -> SessionEntry in
            SessionEntry(tab: .with { $0.id = "tb_" + id }, pane: .with { $0.id = "pn_" + id; $0.agent = agent(.idle, since: ms(h)) })
        }
        let s = SessionSections(recent: [pane("a", 1), pane("b", 47), pane("c", 49)])
        #expect(s.shownRecent(all: false, now: now).rows.map(\.pane.id) == ["pn_a", "pn_b"])
        #expect(s.shownRecent(all: false, now: now).more)
        #expect(s.shownRecent(all: true, now: now).rows.count == 3)
        // None that new: all of them, nothing more to ask for.
        let old = SessionSections(recent: [pane("c", 49), pane("d", 72)])
        #expect(old.shownRecent(all: false, now: now).rows.count == 2)
        #expect(!old.shownRecent(all: false, now: now).more)
    }

    @Test func withoutDropsOnlyRecentRows() {
        let m = model()
        let s = m.sessionSections(in: m.groups).without(panes: ["pn_new", "pn_ask"])
        #expect(s.recent.map(\.pane.id) == ["pn_old"])
        #expect(s.needsYou.count == 2)
    }
}
