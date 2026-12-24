import AppKit
import SwiftUI

/// A segmented control of icons, as Picker's is, touched only when what it
/// shows changes. Picker's own, given images, sets itself up and is measured
/// again at every update of its window: with one in each agent pane's header
/// and the sidebar's footer, that was most of what a busy pane cost.
struct IconSegments<Value: Equatable>: NSViewRepresentable {
    struct Segment: Equatable {
        let value: Value
        let symbol: String
        let label: String
    }

    let label: String
    let segments: [Segment]
    let selection: Value
    /// The selected segment's, while the window's active.
    let tint: Color
    let select: (Value) -> Void
    @Environment(\.controlSize) private var controlSize

    init(_ label: String, _ segments: [(Value, symbol: String, label: String)], selection: Value, tint: Color, select: @escaping (Value) -> Void) {
        self.label = label
        self.segments = segments.map { Segment(value: $0.0, symbol: $0.symbol, label: $0.label) }
        self.selection = selection
        self.tint = tint
        self.select = select
    }

    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeNSView(context: Context) -> NSSegmentedControl {
        let c = NSSegmentedControl()
        c.trackingMode = .selectOne
        c.segmentDistribution = .fillEqually
        c.target = context.coordinator
        c.action = #selector(Coordinator.picked(_:))
        c.setAccessibilityLabel(label)
        return c
    }

    func updateNSView(_ c: NSSegmentedControl, context: Context) {
        let co = context.coordinator
        co.select = { [segments, select] i in if segments.indices.contains(i) { select(segments[i].value) } }
        let size: NSControl.ControlSize = controlSize == .small ? .small : .regular
        if co.segments != segments || c.controlSize != size {
            co.segments = segments
            c.controlSize = size
            c.font = .systemFont(ofSize: NSFont.systemFontSize(for: size))
            c.segmentCount = segments.count
            for (i, s) in segments.enumerated() {
                c.setImage(NSImage(systemSymbolName: s.symbol, accessibilityDescription: s.label), forSegment: i)
            }
            co.size = nil
        }
        if co.tint != tint {
            co.tint = tint
            c.selectedSegmentBezelColor = NSColor(tint)
        }
        let i = segments.firstIndex { $0.value == selection } ?? -1
        if c.selectedSegment != i { c.selectedSegment = i }
    }

    func sizeThatFits(_ proposal: ProposedViewSize, nsView c: NSSegmentedControl, context: Context) -> CGSize? {
        let size = context.coordinator.size ?? c.intrinsicContentSize
        context.coordinator.size = size
        return size
    }

    @MainActor final class Coordinator: NSObject {
        var segments: [Segment] = []
        var size: CGSize?
        var tint: Color?
        var select: (Int) -> Void = { _ in }

        @objc func picked(_ sender: NSSegmentedControl) { select(sender.selectedSegment) }
    }
}
