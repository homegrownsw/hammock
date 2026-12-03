import SwiftUI
#if canImport(AppKit)
import AppKit
#else
import UIKit
#endif

/// An agent at work ("Orbit"): a short indigo arc going round a faint
/// track, once every 2.4 s. Starting is the same, dimmer and at half the
/// speed. Under Reduce Motion the arc stands still at the top.
public struct WorkingDot: View {
    var size: CGFloat
    var starting: Bool
    /// How far along it is, 0–100, when the program says (OSC 7501): the
    /// arc then fills the ring that far instead of going round.
    var progress: Int?
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    public init(size: CGFloat = 15, starting: Bool = false, progress: Int? = nil) {
        self.size = size
        self.starting = starting
        self.progress = progress
    }

    public var body: some View {
        let k = size / 20
        let line = max(1.5, 2.5 * k)
        let period = starting ? 4.8 : 2.4
        ZStack {
            Circle().stroke(StatusPalette.track, lineWidth: line)
            if let progress {
                Circle()
                    .trim(from: 0, to: max(0.02, min(1, Double(progress) / 100)))
                    .stroke(StatusPalette.indigo, style: StrokeStyle(lineWidth: line, lineCap: .round))
                    .rotationEffect(.degrees(-90))
                    .animation(reduceMotion ? nil : .easeOut(duration: 0.3), value: progress)
            } else {
            Orbit(mark: .arc(length: 0.28, width: line, inset: 0), color: StatusPalette.indigo, period: period, still: reduceMotion)
                .opacity(starting ? 0.55 : 1)
            }
        }
        .frame(width: 14.5 * k, height: 14.5 * k)
        .frame(width: size, height: size)
        .accessibilityElement()
        .accessibilityLabel(starting ? "Starting" : progress.map { "Working, \($0)%" } ?? "Working")
    }
}
