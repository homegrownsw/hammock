import AppKit
import SwiftUI

// Hide Title Bar puts the panes under the window's title bar and toolbar,
// which are still there (the sidebar's buttons are in it), unseen. Their
// empty space took every click and moved the window from it, so the headers
// of the panes along the top couldn't be clicked or dragged. Over each pane,
// a view in the title bar marks the place as not for moving the window, and
// gives its clicks to the pane; the title bar's buttons, and the space
// between and beside the panes, still work as before. (Neither a view under
// the title bar saying so, nor the title bar's own hit test, does it: the
// window asks the title bar's views.)

@MainActor
enum ToolbarPassThrough {
    /// Keeps a pane's place out of the title bar's, with the title bar hidden.
    struct Region: ViewModifier {
        func body(content: Content) -> some View {
            content.background { if AppConfig.shared.hideTitleBar { Tracker() } }
        }
    }

    /// Follows the pane's place, and keeps its Blocker in the title bar over it.
    private struct Tracker: NSViewRepresentable {
        func makeNSView(context: Context) -> TrackerView { TrackerView() }
        func updateNSView(_ view: TrackerView, context: Context) { view.place() }
        static func dismantleNSView(_ view: TrackerView, coordinator: ()) { view.blocker.removeFromSuperview() }
    }

    final class TrackerView: NSView {
        let blocker = Blocker()

        override func hitTest(_ point: NSPoint) -> NSView? { nil }
        override func viewDidMoveToWindow() { place() }
        override func setFrameOrigin(_ p: NSPoint) { super.setFrameOrigin(p); place() }
        override func setFrameSize(_ s: NSSize) { super.setFrameSize(s); place() }

        /// The title bar's container: where its views are, above the window's content.
        private var titlebar: NSView? {
            window?.contentView?.superview?.subviews.first { "\(type(of: $0))" == "NSTitlebarContainerView" }
        }

        func place() {
            guard let bar = titlebar else { return blocker.removeFromSuperview() }
            if blocker.superview !== bar { bar.addSubview(blocker) }
            blocker.frame = convert(bounds, to: bar)
        }
    }

    /// Not for moving the window from: a click on it goes to what's under
    /// it in the window, the pane, as if the title bar weren't there, unless
    /// it's on one of the title bar's own buttons.
    final class Blocker: NSView {
        override var mouseDownCanMoveWindow: Bool { false }

        /// The title bar's views with nothing on them where they're clicked.
        private static let empty: Set<String> = ["NSToolbarView", "NSTitlebarView", "NSTitlebarContainerView", "NSTitlebarBackgroundView"]

        override func hitTest(_ point: NSPoint) -> NSView? {
            guard frame.contains(point), let bar = superview, let content = window?.contentView,
                  let frameView = content.superview else { return nil }
            for v in bar.subviews.reversed() where !(v is Blocker) {
                if let hit = v.hitTest(point), !Self.empty.contains("\(type(of: hit))") { return hit }
            }
            return content.hitTest(frameView.convert(point, from: bar))
        }
    }
}
