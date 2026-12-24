import CoreGraphics
import Testing
@testable import HammockKit

@MainActor @Test func firstThatFitsShowsTheWidestThatFits() {
    let widths: [CGFloat] = [200, 120, 60]
    #expect(FirstThatFits.choice(250, count: 3) { widths[$0] } == 0)
    #expect(FirstThatFits.choice(200, count: 3) { widths[$0] } == 0)
    #expect(FirstThatFits.choice(199, count: 3) { widths[$0] } == 1)
    #expect(FirstThatFits.choice(60, count: 3) { widths[$0] } == 2)
    // Narrower than them all: the last, cut off. Asked for its ideal: the first.
    #expect(FirstThatFits.choice(10, count: 3) { widths[$0] } == 2)
    #expect(FirstThatFits.choice(nil, count: 3) { widths[$0] } == 0)
}
