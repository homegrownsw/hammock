import Foundation
import Observation
import Testing
@testable import HammockKit

/// Who a pane's change wakes: what reads that pane, or goes through them all.
@MainActor
@Suite(.serialized) struct PaneTableTests {
    private func pane(_ id: String, title: String = "") -> Pane { .with { $0.id = id; $0.tabID = "tb_a"; $0.title = title } }

    private func model() -> AppModel {
        let m = AppModel(socketPath: "/nonexistent", clientKind: "test")
        m.apply(.with {
            $0.full = true
            $0.groups = [.with { $0.id = "gp_a"; $0.tabIds = ["tb_a"] }]
            $0.tabs = [.with { $0.id = "tb_a"; $0.groupID = "gp_a" }]
            $0.panes = [pane("pn_a"), pane("pn_b")]
        })
        return m
    }

    private func wakes(_ m: AppModel, reading: (AppModel) -> Void, _ update: Hammock_V1_StateUpdate) -> Bool {
        nonisolated(unsafe) var told = false
        withObservationTracking { reading(m) } onChange: { told = true }
        m.apply(update)
        return told
    }

    @Test func aPaneWakesItsOwnReaders() {
        let m = model()
        let change = Hammock_V1_StateUpdate.with { $0.panes = [pane("pn_b", title: "vim")] }
        #expect(!wakes(m, reading: { _ = $0.panes["pn_a"] }, change))
        #expect(m.panes["pn_b"]?.title == "vim")
        #expect(wakes(m, reading: { _ = $0.panes["pn_b"] }, .with { $0.panes = [pane("pn_b", title: "top")] }))
        #expect(wakes(m, reading: { _ = $0.panes.values }, .with { $0.panes = [pane("pn_b", title: "zsh")] }))
        #expect(!wakes(m, reading: { _ = $0.panes.keys }, .with { $0.panes = [pane("pn_b", title: "ls")] }))
    }

    @Test func comingAndGoing() {
        let m = model()
        #expect(wakes(m, reading: { _ = $0.panes["pn_c"] }, .with { $0.panes = [pane("pn_c")] }))
        #expect(wakes(m, reading: { _ = $0.panes.keys }, .with { $0.deletedPaneIds = ["pn_c"] }))
        #expect(m.panes["pn_c"] == nil)
        // Read again once gone: it can come back.
        #expect(wakes(m, reading: { _ = $0.panes["pn_c"] }, .with { $0.panes = [pane("pn_c")] }))
        #expect(wakes(m, reading: { _ = $0.panes["pn_a"] }, .with { $0.full = true; $0.panes = [pane("pn_b")] }))
        #expect(Set(m.panes.keys) == ["pn_b"])
    }

    @Test func devicesAndAgentsWakeOnlyWhenTheyChange() {
        let m = model()
        let working = Hammock_V1_StateUpdate.with { $0.panes = [.with { $0.id = "pn_a"; $0.tabID = "tb_a"; $0.agent.harness = "claude" }] }
        #expect(!m.hasAgentPane)
        #expect(wakes(m, reading: { _ = $0.hasAgentPane }, working))
        #expect(m.hasAgentPane)
        #expect(!wakes(m, reading: { _ = $0.hasAgentPane; _ = $0.devicesInUse }, .with { $0.panes = [pane("pn_b", title: "make")] }))
        let device = Hammock_V1_StateUpdate.with { $0.panes = [.with { $0.id = "pn_b"; $0.devicePhysical = true; $0.deviceDriver.who = "Claude" }] }
        #expect(wakes(m, reading: { _ = $0.devicesInUse }, device))
        #expect(m.devicesInUse == ["pn_b"])
    }
}
