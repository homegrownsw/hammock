import Testing

@testable import HammockKit

@Suite struct SteppingTests {
    @Test(arguments: [
        ("a", 1, "b"), ("c", 1, "a"), ("a", -1, "c"), ("b", -1, "a"), ("a", 4, "b"), ("a", -4, "c"),
    ])
    func goesAlongAndWraps(here: String, delta: Int, expected: String) {
        #expect(Stepping.next(["a", "b", "c"], from: here, by: delta) == expected)
    }

    @Test func startsAtTheEndItsGoingFrom() {
        #expect(Stepping.next(["a", "b"], from: nil, by: 1) == "a")
        #expect(Stepping.next(["a", "b"], from: "gone", by: -1) == "b")
        #expect(Stepping.next([], from: "a", by: 1) == nil)
    }
}
