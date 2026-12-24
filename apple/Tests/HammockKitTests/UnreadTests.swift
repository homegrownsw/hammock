import Foundation
import Testing
@testable import HammockKit

/// Mark as Unread and Remind Me: what's offered for an agent, the times,
/// and the pane you're in staying unread until you come back to it.
@MainActor
@Suite(.serialized) struct UnreadTests {
    private func model(_ state: AgentState, seen: Bool = false, card: Bool = false, group: (inout WorkspaceGroup) -> Void = { _ in }) -> AppModel {
        let m = AppModel(socketPath: "/nonexistent", clientKind: "test")
        var g = WorkspaceGroup.with { $0.id = "gp"; $0.name = "G"; $0.tabIds = ["tb_a", "tb_b"] }
        group(&g)
        m.apply(.with {
            $0.full = true
            $0.groups = [g]
            $0.tabs = ["a", "b"].map { n in .with { $0.id = "tb_" + n; $0.groupID = "gp"; $0.focusedPaneID = "pn_" + n } }
            $0.panes = ["a", "b"].map { n in .with {
                $0.id = "pn_" + n; $0.tabID = "tb_" + n
                $0.agent = .with { $0.harness = "claude"; $0.state = state; $0.seen = seen; $0.stateSinceUnixMs = 5 }
            } }
            if card { $0.attention = [.with { $0.id = "at_pn_a"; $0.paneID = "pn_a"; $0.state = state }] }
        })
        return m
    }

    @Test func whatMarkingDoes() {
        #expect(model(.idle, card: true).unreadMark("pn_a") == .read)
        #expect(model(.idle).unreadMark("pn_a") == .read) // its card dismissed: still in the phone's Finished
        #expect(model(.idle, seen: true).unreadMark("pn_a") == .unread)
        #expect(model(.errored, card: true).unreadMark("pn_a") == .read)
        #expect(model(.errored).unreadMark("pn_a") == .unread)
        #expect(model(.needsInput, card: true).unreadMark("pn_a") == nil)
        #expect(model(.needsInput, card: true).canRemind("pn_a"))
        #expect(model(.working).unreadMark("pn_a") == nil)
        #expect(!model(.working).canRemind("pn_a"))
    }

    @Test func groupsSharedWithYou() {
        let driving = model(.idle) { $0.hostUserID = "us_b"; $0.myRole = .driver }
        #expect(driving.unreadMark("pn_a") == .read)
        #expect(!driving.canRemind("pn_a"))
        #expect(model(.idle) { $0.hostUserID = "us_b"; $0.myRole = .viewer }.unreadMark("pn_a") == nil)
        #expect(model(.idle) { $0.hostUserID = "us_b"; $0.myRole = .owner }.canRemind("pn_a"))
    }

    @Test func staysUnreadUntilYouComeBack() {
        let m = model(.idle, seen: true)
        m.reveal(paneID: "pn_a")
        m.mark("pn_a", as: .unread)
        m.interacted("pn_a")
        m.focus("pn_a")
        #expect(m.isKeptUnread("pn_a"))
        m.reveal(paneID: "pn_b")
        m.reveal(paneID: "pn_a")
        #expect(!m.isKeptUnread("pn_a"))

        // Its card, or a notification, brings you to it; so does another app's window.
        m.mark("pn_a", as: .unread)
        m.reveal(paneID: "pn_a")
        #expect(!m.isKeptUnread("pn_a"))
        m.mark("pn_a", as: .unread)
        m.leftPane()
        #expect(!m.isKeptUnread("pn_a"))

        // One you aren't in needs no keeping.
        m.mark("pn_b", as: .unread)
        #expect(!m.isKeptUnread("pn_b"))
    }

    @Test func movingOnEndsIt() {
        let m = model(.idle, seen: true)
        m.reveal(paneID: "pn_a")
        m.mark("pn_a", as: .unread)
        var p = m.panes["pn_a"]!
        p.agent.stateSinceUnixMs = 9
        m.apply(.with { $0.panes = [p] })
        #expect(!m.isKeptUnread("pn_a"))
    }

    @Test func aBackgroundTasksTurnDoesNot() {
        let m = model(.idle, seen: true)
        m.reveal(paneID: "pn_a")
        m.mark("pn_a", as: .unread)
        var p = m.panes["pn_a"]!
        p.agent.stateSinceUnixMs = 9
        m.apply(.with { $0.panes = [p]; $0.attention = [.with { $0.id = "at_pn_a"; $0.paneID = "pn_a"; $0.state = .idle; $0.putBack = true }] })
        #expect(m.isKeptUnread("pn_a"))
    }

    @Test func remindTimes() throws {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = try #require(TimeZone(identifier: "Europe/London"))
        func at(_ y: Int, _ mo: Int, _ d: Int, _ h: Int, _ mi: Int = 0) -> Date {
            c.date(from: DateComponents(year: y, month: mo, day: d, hour: h, minute: mi))!
        }
        // The clocks go back that night.
        #expect(RemindTime.options(now: at(2026, 10, 24, 14, 30), calendar: c)
            == [.init(id: .hour, at: at(2026, 10, 24, 15, 30)), .init(id: .evening, at: at(2026, 10, 24, 18)), .init(id: .tomorrow, at: at(2026, 10, 25, 9))])
        #expect(RemindTime.options(now: at(2026, 12, 31, 18), calendar: c)
            == [.init(id: .hour, at: at(2026, 12, 31, 19)), .init(id: .tomorrow, at: at(2027, 1, 1, 9))])
    }
}
