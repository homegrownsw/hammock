import XCTest
@testable import HammockKit

final class PaneTextSizeTests: XCTestCase {
    func testStepsWithinRange() {
        XCTAssertEqual(PaneTextSize.step(14, by: 1, in: 9...28), 15)
        XCTAssertEqual(PaneTextSize.step(14, by: -1, in: 9...28), 13)
    }

    func testStopsAtTheEnds() {
        XCTAssertEqual(PaneTextSize.step(28, by: 1, in: 9...28), 28)
        XCTAssertEqual(PaneTextSize.step(9, by: -1, in: 9...28), 9)
    }

    /// A size set outside the range by hand isn't pushed further out, and
    /// steps back in one at a time.
    func testOutsideTheRangeOnlyMovesBackIn() {
        XCTAssertEqual(PaneTextSize.step(40, by: 1, in: 6...36), 40)
        XCTAssertEqual(PaneTextSize.step(40, by: -1, in: 6...36), 39)
        XCTAssertEqual(PaneTextSize.step(4, by: -1, in: 6...36), 4)
        XCTAssertEqual(PaneTextSize.step(4, by: 1, in: 6...36), 5)
    }
}
