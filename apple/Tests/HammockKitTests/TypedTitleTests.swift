import XCTest
@testable import HammockKit

final class TypedTitleTests: XCTestCase {
    private func key(_ tab: String, _ auto: String) -> TypedTitle.Key { .init(tabID: tab, autoName: auto) }

    func testTypesWhenTheTabIsNamedAutomatically() {
        XCTAssertTrue(TypedTitle.types(from: key("t1", ""), to: key("t1", "Fix login"), showing: "Fix login"))
        XCTAssertTrue(TypedTitle.types(from: key("t1", "main"), to: key("t1", "Fix login"), showing: "Fix login"))
    }

    func testDoesNotTypeOtherwise() {
        // Another tab shown in the same place.
        XCTAssertFalse(TypedTitle.types(from: key("t1", "main"), to: key("t2", "Fix login"), showing: "Fix login"))
        // A name someone gave it is shown instead.
        XCTAssertFalse(TypedTitle.types(from: key("t1", "main"), to: key("t1", "Fix login"), showing: "Mine"))
        // Unchanged, or cleared.
        XCTAssertFalse(TypedTitle.types(from: key("t1", "main"), to: key("t1", "main"), showing: "main"))
        XCTAssertFalse(TypedTitle.types(from: key("t1", "main"), to: key("t1", ""), showing: "Tab 1"))
    }

    func testDuration() {
        XCTAssertEqual(TypedTitle.duration(of: "ab"), 0.35)
        XCTAssertEqual(TypedTitle.duration(of: String(repeating: "a", count: 100)), 1.1)
    }
}
