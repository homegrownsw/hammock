import XCTest
@testable import HammockKit

final class LayoutEditsTests: XCTestCase {
    private func split(_ d: SplitDirection, _ children: [PaneLayout], _ w: [Float]? = nil) -> PaneLayout {
        var s = Hammock_V1_Split()
        s.direction = d
        s.children = children
        s.weights = w ?? children.map { _ in 1 / Float(children.count) }
        var l = PaneLayout()
        l.split = s
        return l
    }

    /// The tree as text: a|b side by side, (a/b) stacked, weights to two places.
    private func shape(_ l: PaneLayout?) -> String {
        guard let l else { return "-" }
        switch l.node {
        case .paneID(let id): return id
        case .split(let s):
            let sep = s.direction == .vertical ? "/" : "|"
            let w = s.weights.map { String(format: "%.2f", $0) }.joined(separator: ",")
            return "(" + s.children.map(shape).joined(separator: sep) + " " + w + ")"
        case nil: return "?"
        }
    }

    func testRemovingGivesItsShareToTheRest() {
        let l = split(.horizontal, [.leaf("a"), .leaf("b"), .leaf("c")], [0.5, 0.25, 0.25])
        XCTAssertEqual(shape(l.removing("a")), "(b|c 0.50,0.50)")
        XCTAssertEqual(shape(l.removing("b")), "(a|c 0.67,0.33)")
    }

    func testRemovingFromATwoPaneSplitLeavesTheOther() {
        let l = split(.horizontal, [.leaf("a"), split(.vertical, [.leaf("b"), .leaf("c")])])
        XCTAssertEqual(shape(l.removing("c")), "(a|b 0.50,0.50)")
        XCTAssertNil(PaneLayout.leaf("a").removing("a"))
    }

    func testInsertingAcrossASplitMakesANewOne() {
        // Beside b, below it: b's place becomes b over a.
        let l = split(.horizontal, [.leaf("b"), .leaf("c")])
        XCTAssertEqual(shape(l.inserting("a", beside: "b", direction: .vertical, before: false)), "((b/a 0.50,0.50)|c 0.50,0.50)")
        XCTAssertEqual(shape(PaneLayout.leaf("b").inserting("a", beside: "b", direction: .horizontal, before: true)), "(a|b 0.50,0.50)")
    }

    func testInsertingAlongASplitSharesItOut() {
        // An even split stays even.
        let even = split(.horizontal, [.leaf("b"), .leaf("c")])
        XCTAssertEqual(shape(even.inserting("a", beside: "c", direction: .horizontal, before: false)), "(b|c|a 0.33,0.33,0.33)")
        // One resized keeps its proportions, the newcomer an average share.
        let l = split(.horizontal, [.leaf("b"), .leaf("c")], [0.6, 0.4])
        XCTAssertEqual(shape(l.inserting("a", beside: "b", direction: .horizontal, before: true)), "(a|b|c 0.33,0.40,0.27)")
    }

    func testDraggedSizesStayWithTheirPanes() {
        var l = split(.horizontal, [.leaf("a"), .leaf("b"), .leaf("c")])
        l.split.sizes = [0, 300, 0]
        XCTAssertEqual(l.removing("a")?.split.sizes, [300, 0])
        XCTAssertEqual(l.removing("b")?.split.sizes, [])
        XCTAssertEqual(l.inserting("d", beside: "b", direction: .horizontal, before: true).split.sizes, [0, 0, 300, 0])
    }

    func testMovingAPaneToAnotherSide() {
        // a|b, a dragged to b's bottom edge: b over a.
        let l = split(.horizontal, [.leaf("a"), .leaf("b")])
        let moved = l.removing("a")!.inserting("a", beside: "b", direction: .vertical, before: false)
        XCTAssertEqual(shape(moved), "(b/a 0.50,0.50)")
    }

    func testInsertingAlongAWholeSide() {
        // Stacked panes, one put down the left: the whole height.
        let stacked = split(.vertical, [.leaf("b"), .leaf("c")])
        XCTAssertEqual(shape(stacked.inserting("a", along: .horizontal, before: true)), "(a|(b/c 0.50,0.50) 0.50,0.50)")
        // Side by side already: it joins them, evenly.
        let row = split(.horizontal, [.leaf("b"), .leaf("c")])
        XCTAssertEqual(shape(row.inserting("a", along: .horizontal, before: false)), "(b|c|a 0.33,0.33,0.33)")
    }

    func testSwapping() {
        let l = split(.horizontal, [.leaf("a"), split(.vertical, [.leaf("b"), .leaf("c")])], [0.3, 0.7])
        XCTAssertEqual(shape(l.swapping("a", "c")), "(c|(b/a 0.50,0.50) 0.30,0.70)")
    }
}
