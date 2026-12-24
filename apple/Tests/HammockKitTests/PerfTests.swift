import Foundation
import Testing
@testable import HammockKit

@Test func framePerformance() {
    let t = TerminalEngine(cols: 220, rows: 60)
    var s = ""
    for row in 0..<60 {
        for col in 0..<220 { s += "\u{1b}[38;5;\((row + col) % 256)m\(Character(UnicodeScalar(65 + (col % 26))!))" }
        s += "\r\n"
    }
    t.write(Data(s.utf8))
    // The fastest frame: the others also time whatever else the machine is doing (other suites, on CI).
    let ms = (0..<50).map { _ in
        let start = Date()
        _ = t.frame()
        return Date().timeIntervalSince(start) * 1000
    }.min()!
    print("frame() 220x60 styled: \(String(format: "%.2f", ms)) ms")
    // A frame at 60 Hz here; CI's shared runners are slower.
    let budget: Double = ProcessInfo.processInfo.environment["CI"] == nil ? 16 : 32
    #expect(ms < budget)
}
