import Testing
@testable import HammockKit

/// The order a phone lists a tab's floats in: where each was, whatever the
/// Mac's stacking order does.
@MainActor
struct ListedFloatsTests {
    /// A tab whose floats stack back to front in this order.
    private func tab(_ ids: [String]) -> WorkspaceTab {
        .with { $0.floating = ids.map { id in .with { $0.paneID = id } } }
    }

    private func listed(_ ids: [String], after previous: [String]) -> [String] {
        AppModel.listedFloats(of: tab(ids), after: previous).map(\.paneID)
    }

    @Test func firstSeenFrontFirst() {
        #expect(listed(["a", "b", "c"], after: []) == ["c", "b", "a"])
    }

    @Test func raisingOneKeepsItsPlace() {
        #expect(listed(["b", "a"], after: ["b", "a"]) == ["b", "a"])
    }

    @Test func newOnesGoAfterAndGoneOnesLeave() {
        #expect(listed(["b", "d", "c"], after: ["a", "b", "c"]) == ["b", "c", "d"])
    }
}
