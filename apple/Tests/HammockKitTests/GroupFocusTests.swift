import Foundation
import Testing
@testable import HammockKit

/// Focus: the sidebar shows one Group. Next/Previous Tab stay in it,
/// Next/Previous Group move it, a Group you make takes it, and going
/// anywhere else turns it off.
@MainActor
@Suite(.serialized) struct GroupFocusTests {
    private func model() -> AppModel {
        let m = AppModel(socketPath: "/nonexistent", clientKind: "test")
        m.focusedGroupID = nil
        m.apply(.with {
            $0.full = true
            $0.groups = [
                .with { $0.id = "gp_a"; $0.name = "A"; $0.order = 0; $0.tabIds = ["tb_a1", "tb_a2"] },
                .with { $0.id = "gp_b"; $0.name = "B"; $0.order = 1; $0.tabIds = ["tb_b1"] },
                .with { $0.id = "gp_c"; $0.name = "C"; $0.order = 2; $0.tabIds = ["tb_c1"] },
            ]
            $0.tabs = [
                .with { $0.id = "tb_a1"; $0.groupID = "gp_a" }, .with { $0.id = "tb_a2"; $0.groupID = "gp_a" },
                .with { $0.id = "tb_b1"; $0.groupID = "gp_b" }, .with { $0.id = "tb_c1"; $0.groupID = "gp_c" },
            ]
            $0.panes = [.with { $0.id = "pn_a1"; $0.tabID = "tb_a1" }, .with { $0.id = "pn_b1"; $0.tabID = "tb_b1" }]
        })
        m.selectedTabID = "tb_a1"
        return m
    }

    @Test func togglingFocusesTheCurrentGroup() {
        let m = model()
        defer { m.focusedGroupID = nil }
        m.toggleFocus()
        #expect(m.focusedGroup?.id == "gp_a")
        m.toggleFocus()
        #expect(m.focusedGroup == nil)
    }

    @Test func focusingAnotherGroupSelectsIt() {
        let m = model()
        defer { m.focusedGroupID = nil }
        m.setFocus("gp_b")
        #expect(m.focusedGroup?.id == "gp_b")
        #expect(m.selectedTabID == "tb_b1")
    }

    @Test func nextTabStaysInTheGroup() {
        let m = model()
        defer { m.focusedGroupID = nil }
        m.setFocus("gp_a")
        m.cycleTab(by: 1)
        #expect(m.selectedTabID == "tb_a2")
        m.cycleTab(by: 1)
        #expect(m.selectedTabID == "tb_a1")
        #expect(m.focusedGroup?.id == "gp_a")
    }

    @Test func nextGroupMovesFocus() {
        let m = model()
        defer { m.focusedGroupID = nil }
        m.setFocus("gp_a")
        m.cycleGroup(by: 1)
        #expect(m.focusedGroup?.id == "gp_b")
        #expect(m.selectedTabID == "tb_b1")
        m.cycleGroup(by: -2)
        #expect(m.focusedGroup?.id == "gp_c")
    }

    @Test func goingElsewhereTurnsItOff() {
        let m = model()
        defer { m.focusedGroupID = nil }
        m.setFocus("gp_a")
        m.selectedTabID = "tb_a2"
        #expect(m.focusedGroup?.id == "gp_a")
        m.reveal(paneID: "pn_b1") // a notification, Needs You
        #expect(m.focusedGroup == nil)
        #expect(m.selectedTabID == "tb_b1")
    }

    @Test func aGroupYouMakeTakesFocus() {
        let m = model()
        defer { m.focusedGroupID = nil }
        m.setFocus("gp_a")
        m.carryFocus(to: "gp_d")
        m.apply(.with {
            $0.groups = [.with { $0.id = "gp_d"; $0.name = "D"; $0.order = 3; $0.tabIds = ["tb_d1"] }]
            $0.tabs = [.with { $0.id = "tb_d1"; $0.groupID = "gp_d" }]
        })
        m.selectedTabID = "tb_d1"
        #expect(m.focusedGroup?.id == "gp_d")
    }

    @Test func itsGroupClosingTurnsItOff() {
        let m = model()
        defer { m.focusedGroupID = nil }
        m.setFocus("gp_b")
        m.apply(.with { $0.deletedGroupIds = ["gp_b"]; $0.deletedTabIds = ["tb_b1"] })
        #expect(m.focusedGroupID == nil)
    }

    @Test func outsideFocus() {
        let m = model()
        defer { m.focusedGroupID = nil }
        #expect(!m.outsideFocus(paneID: "pn_b1"))
        m.setFocus("gp_a")
        #expect(m.outsideFocus(paneID: "pn_b1"))
        #expect(!m.outsideFocus(paneID: "pn_a1"))
        #expect(!m.outsideFocus(paneID: "pn_unknown"))
        #expect(!m.outsideFocus(tabID: ""))
    }
}
