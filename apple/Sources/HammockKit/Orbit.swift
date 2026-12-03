#if !os(watchOS)
import QuartzCore
#endif
import SwiftUI
#if canImport(AppKit)
import AppKit
#else
import UIKit
#endif

/// A mark going round the centre of its frame, clockwise from the top, once
/// every `period` seconds, turned by Core Animation in the render server:
/// SwiftUI isn't asked for a frame, so the window isn't laid out again 30
/// times a second for each agent at work (a `TimelineView` turning it was
/// most of the app's time with a few working). Every orbit of a period is
/// at the same place at the same moment, as the clock decides. Still, the
/// mark is at the top.
struct Orbit: View {
    enum Mark: Equatable {
        /// An arc of the circle `inset` in from the frame's edge, `length`
        /// of the way round, stroked `width` wide with round ends.
        case arc(length: CGFloat, width: CGFloat, inset: CGFloat)
        /// A dot `diameter` across, its centre `radius` from the middle.
        case dot(diameter: CGFloat, radius: CGFloat)
    }

    var mark: Mark
    var color: Color
    var period: Double
    var still = false

    // Only what the colour depends on: the whole environment would draw it
    // again whenever anything in it changed.
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        var environment = EnvironmentValues()
        environment.colorScheme = scheme
        return OrbitLayer(mark: mark, color: color.resolve(in: environment).cgColor, period: still ? nil : period)
    }
}

#if os(watchOS)
// No views to hold a layer on the watch, where one shows at a time: turned
// by SwiftUI, as it was everywhere.
private struct OrbitLayer: View {
    var mark: Orbit.Mark
    var color: CGColor
    var period: Double?

    var body: some View {
        TimelineView(.animation(minimumInterval: 1.0 / 30, paused: period == nil)) { context in
            let t = period.map { context.date.timeIntervalSinceReferenceDate.truncatingRemainder(dividingBy: $0) / $0 } ?? 0
            GeometryReader { g in
                let side = min(g.size.width, g.size.height)
                ZStack {
                switch mark {
                case let .arc(length, width, inset):
                    Circle()
                        .trim(from: 0, to: length)
                        .stroke(Color(cgColor: color), style: StrokeStyle(lineWidth: width, lineCap: .round))
                        .padding(inset)
                        .frame(width: side, height: side)
                        .rotationEffect(.degrees(t * 360 - 90))
                case let .dot(diameter, radius):
                    Circle()
                        .fill(Color(cgColor: color))
                        .frame(width: diameter, height: diameter)
                        .offset(y: -radius)
                        .rotationEffect(.degrees(t * 360))
                }
                }
                .frame(width: g.size.width, height: g.size.height)
            }
        }
    }
}
#else

private struct OrbitLayer {
    var mark: Orbit.Mark
    var color: CGColor
    var period: Double?

    func update(_ view: OrbitPlatformView) {
        view.configure(mark: mark, color: color, period: period)
    }
}

#if canImport(AppKit)
extension OrbitLayer: NSViewRepresentable {
    func makeNSView(context: Context) -> OrbitPlatformView { OrbitPlatformView() }
    func updateNSView(_ view: OrbitPlatformView, context: Context) { update(view) }
}
#else
extension OrbitLayer: UIViewRepresentable {
    func makeUIView(context: Context) -> OrbitPlatformView { OrbitPlatformView() }
    func updateUIView(_ view: OrbitPlatformView, context: Context) { update(view) }
}
#endif

#if canImport(AppKit)
private typealias PlatformView = NSView
#else
private typealias PlatformView = UIView
#endif

private final class OrbitPlatformView: PlatformView {
    private let mark = CAShapeLayer()
    private var shape: Orbit.Mark?
    private var period: Double?
    private var drawn: CGSize = .zero

    #if canImport(AppKit)
    override init(frame: NSRect) {
        super.init(frame: frame)
        wantsLayer = true
        layer?.addSublayer(mark)
    }
    // Top-left origin, as on the iPhone: one path and one turn for both.
    override var isFlipped: Bool { true }
    override func hitTest(_ point: NSPoint) -> NSView? { nil }
    override func layout() {
        super.layout()
        laidOut()
    }
    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        turn()
    }
    #else
    override init(frame: CGRect) {
        super.init(frame: frame)
        isUserInteractionEnabled = false
        layer.addSublayer(mark)
        // Animations are taken off layers in the background.
        NotificationCenter.default.addObserver(self, selector: #selector(foreground), name: UIApplication.willEnterForegroundNotification, object: nil)
    }
    @objc private func foreground() { turn() }
    override func layoutSubviews() {
        super.layoutSubviews()
        laidOut()
    }
    override func didMoveToWindow() {
        super.didMoveToWindow()
        turn()
    }
    #endif

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError() }

    func configure(mark shape: Orbit.Mark, color: CGColor, period: Double?) {
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        switch shape {
        case .arc:
            mark.fillColor = nil
            mark.strokeColor = color
        case .dot:
            mark.fillColor = color
            mark.strokeColor = nil
        }
        CATransaction.commit()
        if shape != self.shape {
            self.shape = shape
            drawn = .zero
            laidOut()
        }
        if period != self.period {
            self.period = period
            mark.removeAnimation(forKey: "turn")
            turn()
        }
    }

    private func laidOut() {
        let size = bounds.size
        guard let shape, size != drawn, size.width > 0, size.height > 0 else { return }
        drawn = size
        let centre = CGPoint(x: size.width / 2, y: size.height / 2)
        let path = CGMutablePath()
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        switch shape {
        case let .arc(length, width, inset):
            let r = min(size.width, size.height) / 2 - inset
            // From the top, clockwise (y runs down).
            path.addArc(center: centre, radius: r, startAngle: -.pi / 2, endAngle: -.pi / 2 + 2 * .pi * length, clockwise: false)
            mark.lineWidth = width
            mark.lineCap = .round
        case let .dot(diameter, radius):
            path.addEllipse(in: CGRect(x: centre.x - diameter / 2, y: centre.y - radius - diameter / 2, width: diameter, height: diameter))
        }
        mark.frame = CGRect(origin: .zero, size: size)
        mark.path = path
        CATransaction.commit()
    }

    /// Starts the turn if it isn't going (and there's a window to show it).
    private func turn() {
        guard let period, window != nil, mark.animation(forKey: "turn") == nil else { return }
        let a = CABasicAnimation(keyPath: "transform.rotation.z")
        a.fromValue = 0
        a.toValue = 2 * Double.pi
        a.duration = period
        a.repeatCount = .infinity
        a.isRemovedOnCompletion = false
        // In step with the clock, so every orbit of a period agrees.
        let now = mark.convertTime(CACurrentMediaTime(), from: nil)
        a.beginTime = now - Date().timeIntervalSinceReferenceDate.truncatingRemainder(dividingBy: period)
        mark.add(a, forKey: "turn")
    }
}
#endif
