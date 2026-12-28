import SwiftUI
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

#if os(macOS)
/// The layouts that don't show aren't there to click: a pane header's
/// narrowest is only its Close button, which starts where Minimise does.
@MainActor @Test func firstThatFitsClicksOnlyWhatShows() async throws {
    _ = NSApplication.shared
    var clicked: [String] = []
    func button(_ name: String) -> some View {
        Button { clicked.append(name) } label: { Color.gray.frame(width: 22, height: 20).contentShape(Rectangle()) }
            .buttonStyle(.borderless)
    }
    func click(width: CGFloat, at x: CGFloat) async throws {
        let row = FirstThatFits {
            HStack(spacing: 8) { button("minimise"); button("close") }.firstThatFitsChoice()
            button("only close").firstThatFitsChoice()
        }
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: width, height: 28), styleMask: .borderless, backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = NSHostingView(rootView: row.frame(width: width, height: 28, alignment: .leading))
        // SwiftUI's buttons take clicks only in a window that's on screen.
        window.alphaValue = 0
        window.orderFrontRegardless()
        defer { window.orderOut(nil) }
        try await Task.sleep(for: .milliseconds(200))
        for type in [NSEvent.EventType.leftMouseDown, .leftMouseUp] {
            window.sendEvent(try #require(NSEvent.mouseEvent(
                with: type, location: NSPoint(x: x, y: 14), modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                windowNumber: window.windowNumber, context: nil, eventNumber: 0, clickCount: 1, pressure: 1)))
            try await Task.sleep(for: .milliseconds(100))
        }
    }
    try await click(width: 100, at: 11)
    try await click(width: 100, at: 41)
    try await click(width: 30, at: 11)
    #expect(clicked == ["minimise", "close", "only close"])
}
#endif
