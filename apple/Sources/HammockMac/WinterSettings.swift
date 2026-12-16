import AppKit
import HammockKit
import QuartzCore
import SwiftUI

// Winter: snow falling past the sidebar, snow settled on tabs (melting
// under the pointer), and a string of lights along the top of the window.
// From 1 December to the first Monday in January, when its Settings pane
// shows; `winter = on` (or `off`) in the config file, unlisted, says
// otherwise all year.

@MainActor
enum Winter {
    /// Its pane shows, and what's turned on in it is drawn.
    static var inSeason: Bool {
        switch AppConfig.shared.winterValue {
        case "on", "true": return true
        case "off", "false": return false
        default: return isWinter(Date())
        }
    }

    /// From 1 December to the end of the first Monday in January.
    nonisolated static func isWinter(_ date: Date, calendar: Calendar = .current) -> Bool {
        let d = calendar.dateComponents([.year, .month, .day], from: date)
        if d.month == 12 { return true }
        guard d.month == 1, let day = d.day, let year = d.year,
              let first = calendar.date(from: DateComponents(year: year, month: 1, day: 1)) else { return false }
        // Sunday is 1, Monday 2.
        let firstMonday = 1 + (9 - calendar.component(.weekday, from: first)) % 7
        return day <= firstMonday
    }

    static var reduceMotion: Bool { NSWorkspace.shared.accessibilityDisplayShouldReduceMotion }
    /// Winter Fun is on, in season.
    static var on: Bool { inSeason && AppConfig.shared.winterFun }
    static var snow: Bool { on && AppConfig.shared.winterSnow }
    /// Snow falling over the whole window, not just the sidebar.
    static var snowEverywhere: Bool { snow && AppConfig.shared.winterSnowWhere == "window" }
    static var snowInSidebar: Bool { snow && AppConfig.shared.winterSnowWhere != "window" }
    /// Only with snow falling: snow settling out of a clear sky is odd.
    static var snowCaps: Bool { snow && AppConfig.shared.winterSnowCaps }
    static var lights: Bool { on && AppConfig.shared.winterLights }
}

struct WinterSettings: View {
    private var config: AppConfig { .shared }
    @AppStorage(SettingsTab.key) private var tab = SettingsTab.winter.rawValue

    var body: some View {
        Form {
            SettingsPaneHeader(tab: .winter)
            Section {
                // Just the switch: what's chosen below stays as it was.
                Toggle("Winter Fun", isOn: Binding(get: { config.winterFun }, set: { config.set("winter-fun", $0 ? "true" : nil) }))
                .settingAnchor("winter.fun")
            }
            Group {
            Section("Snow") {
                Toggle("Snow", isOn: Binding(get: { config.winterSnow }, set: { config.set("winter-snow", $0 ? nil : "false") }))
                    .settingAnchor("winter.snow")
                Picker("Amount", selection: Binding(get: { config.winterSnowAmount }, set: { config.set("winter-snow-amount", $0 == "medium" ? nil : $0) })) {
                    Text("Light").tag("light")
                    Text("Medium").tag("medium")
                    Text("Heavy").tag("heavy")
                }
                .pickerStyle(.segmented)
                .disabled(!config.winterSnow)
                .settingAnchor("winter.amount")
                Picker("Where", selection: Binding(get: { config.winterSnowWhere }, set: { config.set("winter-snow-where", $0 == "window" ? nil : $0) })) {
                    Text("Sidebar").tag("sidebar")
                    Text("Everywhere").tag("window")
                }
                .pickerStyle(.segmented)
                .disabled(!config.winterSnow)
                .settingAnchor("winter.where")
                Toggle("Snow on tabs", isOn: Binding(get: { config.winterSnow && config.winterSnowCaps }, set: { config.set("winter-snow-caps", $0 ? nil : "false") }))
                    .disabled(!config.winterSnow)
                    .settingAnchor("winter.caps")
            }
            Section("Lights") {
                Toggle("Lights", isOn: Binding(get: { config.winterLights }, set: { config.set("winter-lights", $0 ? nil : "false") }))
                    .settingAnchor("winter.lights")
                Picker("Colours", selection: Binding(get: { config.winterLightsColors }, set: { config.set("winter-lights-colors", $0 == "complementary" ? nil : $0) })) {
                    ForEach(LightColors.allCases, id: \.self) { c in
                        HStack(spacing: 3) {
                            ForEach(Array(c.colors.prefix(4).enumerated()), id: \.offset) { _, col in
                                Circle().fill(col).frame(width: 7, height: 7)
                            }
                            Text(c.label)
                        }
                        .tag(c.rawValue)
                    }
                }
                .disabled(!config.winterLights)
                .settingAnchor("winter.colors")
                Picker("Pattern", selection: Binding(get: { config.winterLightsPattern }, set: { config.set("winter-lights-pattern", $0 == "twinkle" ? nil : $0) })) {
                    Text("Steady").tag("steady")
                    Text("Twinkle").tag("twinkle")
                    Text("Chase").tag("chase")
                    Text("Flash").tag("flash")
                }
                .pickerStyle(.segmented)
                .disabled(!config.winterLights)
                .settingAnchor("winter.pattern")
                Toggle("HDR", isOn: Binding(get: { config.winterLightsHDR }, set: { config.set("winter-lights-hdr", $0 ? "true" : nil) }))
                    .disabled(!config.winterLights)
                    .settingAnchor("winter.hdr")
            }
            }
            .disabled(!config.winterFun)
            Section {
                WinterLights(preview: true)
                    .frame(height: 30)
                    .listRowInsets(EdgeInsets())
            } footer: {
                Text("Winter shows from 1 December to the first Monday in January. Add `winter = on` to the config file to have it all year. Hiding it adds `winter = off`: remove that line to bring it back.")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            Section {
                // `winter = off`: the pane goes, and Settings back to General.
                Button("Hide Winter Permanently") {
                    config.set("winter", "off")
                    tab = SettingsTab.general.rawValue
                }
                .frame(maxWidth: .infinity, alignment: .trailing)
                .settingAnchor("winter.hide")
            }
        }
        .formStyle(.grouped)
    }
}

// MARK: Snow

/// Snow falling past the sidebar, over its rows (never taking their
/// clicks). Core Animation's emitter, in the render server.
struct Snowfall: NSViewRepresentable {
    let amount: String
    /// Only this far in from the leading edge shows (the sidebar's width).
    var clipWidth: CGFloat?

    func makeNSView(context: Context) -> SnowView { SnowView() }
    func updateNSView(_ view: SnowView, context: Context) {
        view.amount = amount
        view.clipWidth = clipWidth
    }

    final class SnowView: NSView {
        private let emitter = CAEmitterLayer()
        /// Sows a view's worth of flakes all over it at once, when the snow
        /// starts or changes amount, so it shows straight away.
        private let fill = CAEmitterLayer()
        /// Its flakes are made once: setting the emitter's cells again
        /// throws away every flake falling, so changes after go to the
        /// cells by name (an appearance change came often enough to keep the
        /// snow stuck at the top).
        private struct Layer {
            let name: String
            /// Its part of the flakes.
            let share: Float
            let speed: CGFloat, speedRange: CGFloat
            let scale: CGFloat, scaleRange: CGFloat
            let alpha: Float
            /// How far it sways from side to side, in the flake image's
            /// pixels (so scaled with it: the near ones sway wider).
            let sway: Int
        }
        /// Far, middle and near: small, dim and slow at the back; a few big,
        /// bright, quick ones in front. Each layer's own sizes, speeds and
        /// brightness vary widely too.
        private static let layers = [
            Layer(name: "far", share: 0.5, speed: 38, speedRange: 12, scale: 0.22, scaleRange: 0.1, alpha: 0.45, sway: 25),
            Layer(name: "mid", share: 0.35, speed: 65, speedRange: 18, scale: 0.42, scaleRange: 0.14, alpha: 0.75, sway: 29),
            Layer(name: "near", share: 0.15, speed: 105, speedRange: 28, scale: 0.67, scaleRange: 0.22, alpha: 1, sway: 25),
        ]
        private var dark: Bool?
        /// A new amount shows at once: the snow already falling (which would
        /// take its time to fall away, or to thicken) is swapped for snow at
        /// the new amount, filling the view.
        var amount = "light" { didSet { if amount != oldValue { refilling = true; needsLayout = true } } }
        private var refilling = true
        var clipWidth: CGFloat? { didSet { if clipWidth != oldValue { needsLayout = true } } }
        private let clip = CALayer()

        override init(frame: NSRect) {
            super.init(frame: frame)
            wantsLayer = true
            // Flakes drifting past its edge (the sidebar's) go out of sight.
            layer?.masksToBounds = true
            layer?.addSublayer(fill)
            layer?.addSublayer(emitter)
            make()
        }

        @available(*, unavailable)
        required init?(coder: NSCoder) { fatalError() }

        override func hitTest(_ point: NSPoint) -> NSView? { nil }

        override func viewDidChangeEffectiveAppearance() {
            super.viewDidChangeEffectiveAppearance()
            look()
        }

        override func layout() {
            super.layout()
            if refilling, bounds.width > 0, bounds.height > 0 { return refill() }
            CATransaction.begin()
            CATransaction.setDisableActions(true)
            emitter.frame = bounds
            // Snow in the sidebar is the window's, cut to the sidebar: sized
            // to the sidebar itself, the flakes stayed in its top corner.
            if let w = clipWidth {
                clip.backgroundColor = .black
                clip.frame = CGRect(x: 0, y: 0, width: w, height: bounds.height)
                if layer?.mask !== clip { layer?.mask = clip }
            } else if layer?.mask != nil {
                layer?.mask = nil
            }
            // Just above the top (y runs up), the width of the view.
            emitter.emitterPosition = CGPoint(x: bounds.midX, y: bounds.maxY + 6)
            emitter.emitterSize = CGSize(width: bounds.width * 1.2, height: 1)
            // The emitter's rate multiplies its flakes': as thick a fall however wide.
            emitter.birthRate = Winter.reduceMotion ? 0 : Float(max(bounds.width, 300) / 300)
            lifetimes()
            CATransaction.commit()
        }

        /// Long enough for the slowest flake of each layer to fall past the bottom.
        private func lifetimes() {
            for l in Self.layers {
                set(l.name, "lifetime", Float((bounds.height + 20) / (l.speed - l.speedRange)) + 1)
            }
        }

        /// Throws away the flakes falling and sows, in a moment, as many as
        /// would be in sight at this amount, all over the view. The moment is
        /// timed by Core Animation, not here: a busy main thread mustn't
        /// stretch it.
        private func refill() {
            refilling = false
            make()
            layout()
            guard !Winter.reduceMotion else { return }
            let span = 0.4
            CATransaction.begin()
            CATransaction.setDisableActions(true)
            fill.frame = bounds
            fill.emitterShape = .rectangle
            fill.emitterPosition = CGPoint(x: bounds.midX, y: bounds.midY)
            fill.emitterSize = CGSize(width: bounds.width * 1.2, height: bounds.height)
            // In sight, a flake falls for about height ÷ its speed seconds.
            // The cells sow only for the moment (their own active time, on
            // the fill's clock), a little from now: by then the change has
            // reached the screen even from a busy main thread. Later still, it
            // sows less, never more.
            fill.emitterCells = Self.layers.map { l in
                let c = (emitter.emitterCells?.first { $0.name == l.name }?.copy() as? CAEmitterCell) ?? CAEmitterCell()
                c.birthRate = rate * l.share * Float(bounds.height / l.speed)
                c.beginTime = 0
                c.duration = span
                return c
            }
            fill.beginTime = (fill.superlayer?.convertTime(CACurrentMediaTime(), from: nil) ?? CACurrentMediaTime()) + 0.25
            fill.birthRate = Float(max(bounds.width, 300) / 300) / Float(span)
            CATransaction.commit()
        }

        /// Per 300 points of width, so a window gets as thick a fall as the sidebar.
        private var rate: Float { amount == "heavy" ? 20 : amount == "medium" ? 9 : 3.5 }

        private func set(_ cell: String, _ key: String, _ value: Any) {
            emitter.setValue(value, forKeyPath: "emitterCells.\(cell).\(key)")
        }

        private func make() {
            // A strip, not a .line: a line turns its flakes' heading along
            // itself, which sent them sideways along the top.
            emitter.emitterShape = .rectangle
            fill.birthRate = 0
            let cells = Self.layers.map { l in
                let c = CAEmitterCell()
                c.name = l.name
                c.birthRate = rate * l.share
                c.lifetime = 20
                c.velocity = l.speed
                c.velocityRange = l.speedRange
                // Down (y runs up), give or take a few degrees: any steady
                // sideways pull adds up over the slow ones' long fall.
                c.emissionLongitude = -.pi / 2
                c.emissionRange = .pi / 36
                c.scale = l.scale
                c.scaleRange = l.scaleRange
                c.alphaRange = 0.4
                // The flake sits off the centre of its image (makeFlake), so
                // spinning carries it round in a circle as it falls: a sway
                // from side to side, each flake its own way and pace (a
                // turn in 4 to 12 seconds, or hardly any).
                c.spin = 0
                c.spinRange = 3
                return c
            }
            emitter.emitterCells = cells
            fill.emitterCells = nil
            dark = nil
            look()
        }

        /// White; in the light, with a soft grey rim (rimmedFlake), or it
        /// would vanish against a pale window of any theme.
        private func look() {
            let dark = effectiveAppearance.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua
            guard dark != self.dark else { return }
            self.dark = dark
            for l in Self.layers {
                set(l.name, "contents", Self.flakes[dark ? 0 : 1][l.name] as Any)
                // The far ones fainter, but not lost in the light.
                set(l.name, "color", CGColor(gray: 1, alpha: CGFloat(dark ? l.alpha * 0.9 : 0.35 + 0.65 * l.alpha)))
            }
        }

        /// Each layer's flake: soft and round for the dark, white ringed in
        /// a soft grey for the light (or it would vanish against a pale
        /// window of any theme).
        private static let flakes = [false, true].map { rim in
            Dictionary(uniqueKeysWithValues: layers.map { ($0.name, makeFlake(rim: rim, sway: $0.sway)) })
        }

        /// A flake `sway` pixels right of the image's centre, which it turns about.
        private static func makeFlake(rim: Bool, sway: Int) -> CGImage? {
            let size = 16 + 2 * sway
            let colors = rim
                ? [CGColor(gray: 1, alpha: 1), CGColor(gray: 1, alpha: 1), CGColor(gray: 0.35, alpha: 0.55), CGColor(gray: 0.35, alpha: 0)]
                : [CGColor(gray: 1, alpha: 1), CGColor(gray: 1, alpha: 0.9), CGColor(gray: 1, alpha: 0.4), CGColor(gray: 1, alpha: 0)]
            guard let space = CGColorSpace(name: CGColorSpace.sRGB),
                  let ctx = CGContext(data: nil, width: size, height: 16, bitsPerComponent: 8, bytesPerRow: 0, space: space,
                                      bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue),
                  let g = CGGradient(colorsSpace: space, colors: colors as CFArray, locations: [0, 0.42, 0.62, 1]) else { return nil }
            let c = CGPoint(x: size - 8, y: 8)
            ctx.drawRadialGradient(g, startCenter: c, startRadius: 0, endCenter: c, endRadius: 8, options: [])
            return ctx.makeImage()
        }
    }
}

/// Winter's snow over a window: everywhere, or down its sidebar
/// (`sidebarWidth` from its leading edge; nil: it has none showing). The
/// whole window's snow, cut to the sidebar: sized to the sidebar itself, the
/// flakes stuck in its top corner.
struct WinterSnow: View {
    var sidebarWidth: CGFloat?

    var body: some View {
        if Winter.snow {
            let everywhere = Winter.snowEverywhere
            if everywhere || (sidebarWidth ?? 0) > 0 {
                Snowfall(amount: AppConfig.shared.winterSnowAmount, clipWidth: everywhere ? nil : sidebarWidth)
                    .ignoresSafeArea()
                    .allowsHitTesting(false)
            }
        }
    }
}

/// The workspace window's snow: its sidebar is as wide as it's dragged, and
/// may be hidden.
struct MainWindowSnow: View {
    @AppStorage(SidebarHiding.key) private var hidden = false

    var body: some View {
        WinterSnow(sidebarWidth: hidden ? nil : SidebarModeState.shared.width)
    }
}

/// Snow settled on top of a tab's icon. Under the pointer it melts; it
/// settles again a while after.
struct SnowCap: ViewModifier {
    let size: CGFloat
    let hovered: Bool
    /// On a ring (an agent's status): the snow curves over its top.
    var round = false
    @State private var melted = false
    @Environment(\.colorScheme) private var colorScheme

    func body(content: Content) -> some View {
        content.overlay(alignment: .top) {
            if Winter.snowCaps {
                Group {
                    if round {
                        RingSnowShape().frame(width: size, height: size)
                    } else {
                        SnowCapShape().frame(width: size * 1.15, height: size * 0.5).offset(y: -size * 0.24)
                    }
                }
                .foregroundStyle(Color.white.opacity(colorScheme == .dark ? 0.92 : 1))
                .shadow(color: .black.opacity(colorScheme == .dark ? 0.4 : 0.22), radius: 0.6, y: 0.4)
                .scaleEffect(x: melted ? 0.8 : 1, y: melted ? 0.05 : 1, anchor: round ? .center : .bottom)
                .opacity(melted ? 0 : 1)
                .offset(y: melted ? size * 0.3 : 0)
                .allowsHitTesting(false)
                .accessibilityHidden(true)
            }
        }
        .onChange(of: hovered) { _, on in
            guard on, !melted else { return }
            withAnimation(Winter.reduceMotion ? nil : .easeIn(duration: 0.7)) { melted = true }
        }
        .task(id: melted && !hovered) {
            guard melted, !hovered else { return }
            try? await Task.sleep(for: .seconds(20))
            guard !Task.isCancelled else { return }
            withAnimation(Winter.reduceMotion ? nil : .easeOut(duration: 3)) { melted = false }
        }
    }
}

/// A lump of snow with a lumpy top and a drip or two under it.
struct SnowCapShape: Shape {
    func path(in r: CGRect) -> Path {
        let w = r.width, h = r.height
        func p(_ x: CGFloat, _ y: CGFloat) -> CGPoint { CGPoint(x: r.minX + x * w, y: r.minY + y * h) }
        var path = Path()
        path.move(to: p(0.02, 0.78))
        path.addCurve(to: p(0.3, 0.2), control1: p(0, 0.45), control2: p(0.12, 0.2))
        path.addCurve(to: p(0.62, 0.08), control1: p(0.4, 0.0), control2: p(0.52, 0.0))
        path.addCurve(to: p(0.98, 0.8), control1: p(0.85, 0.12), control2: p(1.02, 0.5))
        // Under it, back along the icon's top, with drips.
        path.addCurve(to: p(0.78, 0.74), control1: p(0.92, 0.88), control2: p(0.84, 0.74))
        path.addCurve(to: p(0.68, 1.0), control1: p(0.74, 0.8), control2: p(0.72, 1.0))
        path.addCurve(to: p(0.58, 0.72), control1: p(0.63, 1.0), control2: p(0.62, 0.74))
        path.addCurve(to: p(0.3, 0.74), control1: p(0.5, 0.66), control2: p(0.38, 0.68))
        path.addCurve(to: p(0.24, 0.9), control1: p(0.27, 0.78), control2: p(0.27, 0.9))
        path.addCurve(to: p(0.16, 0.8), control1: p(0.2, 0.9), control2: p(0.2, 0.8))
        path.addCurve(to: p(0.02, 0.78), control1: p(0.1, 0.8), control2: p(0.05, 0.86))
        path.closeSubpath()
        return path
    }
}

/// Snow lying on the top of a status ring (StatusIcon's 20-point grid: a
/// ring 14.5 across), drawn in the icon's own square: deepest at the top,
/// thinning to nothing down either side, a little lumpy, with a drip.
struct RingSnowShape: Shape {
    func path(in r: CGRect) -> Path {
        let k = r.width / 20
        let c = CGPoint(x: r.midX, y: r.midY)
        // On the ring's outer edge.
        let inner = 7.25 * k + 0.6 * k
        let from = -0.92 * Double.pi, to = -0.08 * Double.pi
        let steps = 40
        var outer: [CGPoint] = [], under: [CGPoint] = []
        for i in 0...steps {
            let u = Double(i) / Double(steps)
            let a = from + (to - from) * u
            // Deepest in the middle, lumpy, nothing at the ends.
            let depth = (2.6 + 0.5 * sin(u * .pi * 5)) * k * CGFloat(sin(u * .pi))
            outer.append(CGPoint(x: c.x + (inner + depth) * cos(a), y: c.y + (inner + depth) * sin(a)))
            under.append(CGPoint(x: c.x + inner * cos(a), y: c.y + inner * sin(a)))
        }
        var p = Path()
        p.move(to: under[0])
        for pt in outer { p.addLine(to: pt) }
        for pt in under.reversed() { p.addLine(to: pt) }
        p.closeSubpath()
        // A drip hanging off the ring, right of the top.
        let a = -0.36 * Double.pi
        let base = CGPoint(x: c.x + inner * cos(a), y: c.y + inner * sin(a))
        p.addEllipse(in: CGRect(x: base.x - 0.9 * k, y: base.y - 0.4 * k, width: 1.8 * k, height: 2.6 * k))
        return p
    }
}

extension View {
    /// Winter's snow on a tab's icon (`size` across), melting when hovered;
    /// `round`: on a status ring.
    func snowCap(size: CGFloat, hovered: Bool, round: Bool = false) -> some View {
        modifier(SnowCap(size: size, hovered: hovered, round: round))
    }
}

// MARK: Lights

enum LightColors: String, CaseIterable {
    case complementary, classic, warm, icy, accent, theme

    var label: String {
        switch self {
        case .classic: "Classic"
        case .warm: "Warm White"
        case .icy: "Icy"
        case .accent: "Accent"
        case .theme: "Theme"
        case .complementary: "Complementary"
        }
    }

    @MainActor var colors: [Color] {
        switch self {
        case .classic:
            [Color(red: 0.96, green: 0.2, blue: 0.22), Color(red: 0.2, green: 0.82, blue: 0.35), Color(red: 1, green: 0.78, blue: 0.2),
             Color(red: 0.25, green: 0.52, blue: 1), Color(red: 1, green: 0.5, blue: 0.12)]
        case .warm:
            [Color(red: 1, green: 0.86, blue: 0.58), Color(red: 1, green: 0.78, blue: 0.46), Color(red: 1, green: 0.9, blue: 0.72)]
        case .icy:
            [Color(red: 0.62, green: 0.9, blue: 1), Color(red: 0.88, green: 0.96, blue: 1), Color(red: 0.42, green: 0.7, blue: 1), .white]
        case .accent:
            // Shades of the theme's accent alone.
            [Color.themeAccent, Color.themeAccent.mix(with: .white, by: 0.45), Color.themeAccent.mix(with: .white, by: 0.2)]
        case .theme:
            // The accent among the terminal theme's own bright colours
            // (red, green, yellow, blue, magenta, cyan), as lit up as the
            // dark one has them.
            [Color.themeAccent] + AppConfig.shared.theme(isDark: true).ansi[9...14].map {
                Color(red: Double($0.r) / 255, green: Double($0.g) / 255, blue: Double($0.b) / 255)
            }
        case .complementary:
            // The accent, the colour opposite it, and the two a third of the
            // way round either side: they contrast with it, and each other.
            Self.around(NSColor(Color.themeAccent), by: [0, 0.5, 1.0 / 3, 2.0 / 3, 1.0 / 6])
        }
    }

    /// `color`'s hue turned by each fraction of the way round, made bright
    /// enough to glow.
    private static func around(_ color: NSColor, by turns: [CGFloat]) -> [Color] {
        let c = color.usingColorSpace(.sRGB) ?? color
        var h: CGFloat = 0, s: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 0
        c.getHue(&h, saturation: &s, brightness: &b, alpha: &a)
        return turns.map { t in
            Color(hue: (h + t).truncatingRemainder(dividingBy: 1), saturation: max(s, 0.55), brightness: max(b, 0.9))
        }
    }
}

/// A string of lights draped along the top of the window, past its
/// buttons. Never takes a click (the toolbar still drags the window).
/// Drawn into a layer of its own, not a Canvas: a Canvas draws into an
/// 8-bit surface, which clips HDR to plain white.
struct WinterLights: View {
    /// In Settings: one short string, to see the choices.
    var preview = false
    /// Leaves a gap over the workspace window's title (TitleArea).
    var titleGap = true
    private var config: AppConfig { .shared }
    /// Some of its window can be seen: out of sight, the lights stand still.
    @State private var windowShown = true

    var body: some View {
        let pattern = Winter.reduceMotion ? "steady" : config.winterLightsPattern
        let colors = (LightColors(rawValue: config.winterLightsColors) ?? .complementary).colors
        let title = preview || !titleGap ? [] : TitleArea.shared.spans
        TimelineView(.animation(minimumInterval: 1.0 / 24, paused: pattern == "steady" || !windowShown)) { tl in
            LightString(frame: .init(t: tl.date.timeIntervalSinceReferenceDate, pattern: pattern, title: title, preview: preview),
                        colors: colors, hdr: config.winterLightsHDR)
        }
        .background(WindowVisibility { windowShown = $0 })
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }
}

/// Says whether any of the window it's in can be seen (its occlusion
/// state), as that changes: for animations to stop while it can't.
struct WindowVisibility: NSViewRepresentable {
    let changed: (Bool) -> Void

    func makeNSView(context: Context) -> Probe { Probe() }
    func updateNSView(_ v: Probe, context: Context) { v.changed = changed }

    final class Probe: NSView {
        var changed: ((Bool) -> Void)?
        private var observer: NSObjectProtocol?
        private var shown = true

        override func hitTest(_ point: NSPoint) -> NSView? { nil }

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            if let observer { NotificationCenter.default.removeObserver(observer) }
            observer = nil
            guard let w = window else { return }
            observer = NotificationCenter.default.addObserver(forName: NSWindow.didChangeOcclusionStateNotification, object: w, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.update() }
            }
            update()
        }

        private func update() {
            let now = window?.occlusionState.contains(.visible) ?? true
            guard now != shown else { return }
            shown = now
            // Not within SwiftUI's update that put it in the window.
            DispatchQueue.main.async { [weak self] in
                guard let self, self.shown == now else { return }
                self.changed?(now)
            }
        }

        deinit {
            if let observer { NotificationCenter.default.removeObserver(observer) }
        }
    }
}

/// What a frame of the lights shows, besides their colours.
private struct LightsFrame: Equatable {
    var t: Double
    var pattern: String
    var title: [ClosedRange<CGFloat>]
    var preview: Bool
}

private struct LightString: NSViewRepresentable {
    let frame: LightsFrame
    let colors: [Color]
    let hdr: Bool

    func makeNSView(context: Context) -> LightsView { LightsView() }
    func updateNSView(_ view: LightsView, context: Context) {
        let env = context.environment
        view.lights.update(frame: frame, colors: colors.map { $0.resolve(in: env) },
                           wire: Color.primary.opacity(0.55).resolve(in: env), hdr: hdr)
    }

    final class LightsView: NSView {
        let lights = LightsLayer()

        override init(frame: NSRect) {
            super.init(frame: frame)
            wantsLayer = true
            layer?.addSublayer(lights)
        }

        @available(*, unavailable)
        required init?(coder: NSCoder) { fatalError() }

        override func hitTest(_ point: NSPoint) -> NSView? { nil }

        override func layout() {
            super.layout()
            CATransaction.begin()
            CATransaction.setDisableActions(true)
            lights.frame = bounds
            CATransaction.commit()
        }

        override func viewDidChangeBackingProperties() {
            super.viewDidChangeBackingProperties()
            lights.contentsScale = window?.backingScaleFactor ?? 2
            lights.setNeedsDisplay()
        }

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            lights.screen = { [weak self] in self?.window?.screen }
            viewDidChangeBackingProperties()
        }
    }
}

/// The lights, drawn with Core Graphics. With HDR, a lit bulb's colour goes
/// up until its brightest channel reaches the display's peak (so it keeps
/// its hue, rather than clipping towards white), its core to the peak's
/// white, and its glow half as far.
private final class LightsLayer: CALayer {
    private var frameInfo = LightsFrame(t: 0, pattern: "steady", title: [], preview: false)
    private var colors: [Color.Resolved] = []
    private var wire = Color.Resolved(red: 0.5, green: 0.5, blue: 0.5)
    private var hdr = false
    /// The headroom the last frame was drawn for.
    private var drawnHeadroom: CGFloat = 1
    private var recheck = false
    var screen: () -> NSScreen? = { nil }

    override init() {
        super.init()
        needsDisplayOnBoundsChange = true
    }

    override init(layer: Any) { super.init(layer: layer) }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError() }

    override func action(forKey event: String) -> CAAction? { nil }

    func update(frame: LightsFrame, colors: [Color.Resolved], wire: Color.Resolved, hdr: Bool) {
        guard frame != frameInfo || colors != self.colors || wire != self.wire || hdr != self.hdr else { return }
        frameInfo = frame
        self.colors = colors
        self.wire = wire
        if hdr != self.hdr {
            self.hdr = hdr
            contentsFormat = hdr ? .RGBA16Float : .RGBA8Uint
            preferredDynamicRange = hdr ? .high : .standard
        }
        setNeedsDisplay()
    }

    /// How much brighter than white the display shows now (it rises once
    /// HDR is on screen, and with the display dimmer), and could.
    private var headroom: (now: CGFloat, potential: CGFloat) {
        guard hdr, let s = screen() else { return (1, 1) }
        return (s.maximumExtendedDynamicRangeColorComponentValue, s.maximumPotentialExtendedDynamicRangeColorComponentValue)
    }

    override func draw(in ctx: CGContext) {
        let room = headroom
        // Asks for all the display has; the colours use what it gives now.
        contentsHeadroom = room.potential > 1 ? room.potential : 0
        drawnHeadroom = room.now
        // The headroom given rises a moment after HDR first shows, and
        // changes with the display's brightness: a still string (Steady)
        // redraws to catch up.
        if hdr, !recheck {
            recheck = true
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) { [weak self] in
                guard let self else { return }
                self.recheck = false
                if self.headroom.now != self.drawnHeadroom { self.setNeedsDisplay() }
            }
        }
        // Top down, as the lights were laid out.
        ctx.translateBy(x: 0, y: bounds.height)
        ctx.scaleBy(x: 1, y: -1)
        draw(ctx, size: bounds.size, headroom: Double(room.now))
    }

    private static let space = CGColorSpace(name: CGColorSpace.extendedSRGB)!

    /// `c` with its light multiplied by `gain` (linear), as extended sRGB.
    private static func cg(_ c: Color.Resolved, gain: Double = 1, opacity: Double = 1) -> CGColor {
        func enc(_ l: Float) -> CGFloat {
            let v = Double(l) * gain
            return CGFloat(v <= 0.0031308 ? 12.92 * v : 1.055 * pow(v, 1 / 2.4) - 0.055)
        }
        let comps = gain == 1
            ? [CGFloat(c.red), CGFloat(c.green), CGFloat(c.blue)]
            : [enc(c.linearRed), enc(c.linearGreen), enc(c.linearBlue)]
        return CGColor(colorSpace: space, components: comps + [CGFloat(Double(c.opacity) * opacity)])!
    }

    private static let white = Color.Resolved(red: 1, green: 1, blue: 1)
    private static let black = Color.Resolved(red: 0, green: 0, blue: 0)

    /// Fills `rect`'s ellipse with a radial gradient from `inner` at
    /// `center` to `outer` at `radius`, and `outer` beyond.
    private static func radial(_ ctx: CGContext, _ rect: CGRect, _ inner: CGColor, _ outer: CGColor,
                               center: CGPoint, from r0: CGFloat, to r1: CGFloat) {
        guard let g = CGGradient(colorsSpace: space, colors: [inner, outer] as CFArray, locations: [0, 1]) else { return }
        ctx.saveGState()
        ctx.addEllipse(in: rect)
        ctx.clip()
        ctx.drawRadialGradient(g, startCenter: center, startRadius: r0, endCenter: center, endRadius: r1, options: [.drawsAfterEndLocation])
        ctx.restoreGState()
    }

    private func draw(_ ctx: CGContext, size: CGSize, headroom: Double) {
        let preview = frameInfo.preview, t = frameInfo.t, title = frameInfo.title
        guard !colors.isEmpty else { return }
        // HDR: each colour's gain, fully lit, to take its brightest channel
        // to the display's peak. 1 without HDR.
        let peaks = colors.map { c in
            headroom > 1 ? max(1, headroom / Double(max(c.linearRed, c.linearGreen, c.linearBlue, 0.01))) : 1
        }
        let start: CGFloat = preview ? 12 : 84 // past the window's buttons
        let end = size.width - (preview ? 12 : 8)
        guard end > start + 40 else { return }
        let span: CGFloat = 150, sag: CGFloat = preview ? 7 : 8, top: CGFloat = preview ? 4 : 1
        let count = max(1, Int(((end - start) / span).rounded()))
        let seg = (end - start) / CGFloat(count)
        func y(_ x: CGFloat) -> CGFloat {
            let u = (x - start).truncatingRemainder(dividingBy: seg) / seg
            return top + sag * sin(.pi * u)
        }
        ctx.beginPath()
        ctx.move(to: CGPoint(x: start, y: top))
        var x = start
        while x < end { x = min(end, x + 3); ctx.addLine(to: CGPoint(x: x, y: y(x))) }
        ctx.setStrokeColor(Self.cg(wire))
        ctx.setLineWidth(1)
        ctx.strokePath()

        let perSeg = 5
        var i = 0
        for s in 0..<count {
            for k in 1...perSeg {
                let bx = start + CGFloat(s) * seg + seg * CGFloat(k) / CGFloat(perSeg + 1)
                let by = y(bx)
                // None over the window's title, which reads through only the wire.
                if title.contains(where: { bx >= $0.lowerBound - 10 && bx <= $0.upperBound + 10 }) {
                    i += 1
                    continue
                }
                let color = colors[i % colors.count]
                let b = Self.brightness(i, t: t, pattern: frameInfo.pattern)
                let peak = peaks[i % colors.count]
                // As bright as it's lit (the glow half as far: a bloom, not a blob).
                let lit = pow(peak, b), halo = pow(peak, b / 2)
                // Hanging square to the wire, swung a touch either way.
                let u = (bx - start).truncatingRemainder(dividingBy: seg) / seg
                let slope = Double(sag * .pi / seg * cos(.pi * u))
                let tilt = atan(slope) + (Double((i * 37) % 13) - 6) * .pi / 180
                ctx.saveGState()
                ctx.translateBy(x: bx, y: by)
                ctx.rotate(by: tilt)
                // Glow, when lit.
                if b > 0.02 {
                    Self.radial(ctx, CGRect(x: -10, y: -2, width: 20, height: 22),
                                Self.cg(color, gain: halo, opacity: 0.6 * b), Self.cg(color, opacity: 0),
                                center: CGPoint(x: 0, y: 8), from: 1, to: 11)
                }
                // Socket.
                ctx.addPath(CGPath(roundedRect: CGRect(x: -2, y: 0, width: 4, height: 3.4), cornerWidth: 0.8, cornerHeight: 0.8, transform: nil))
                ctx.setFillColor(CGColor(colorSpace: Self.space, components: [0.12, 0.12, 0.12, 1])!)
                ctx.fillPath()
                // The bulb: its colour, dim when off; lit, it brightens to a pale core.
                let glass = CGRect(x: -3.3, y: 2.8, width: 6.6, height: 9.6)
                ctx.setFillColor(Self.cg(color, gain: lit, opacity: 0.55 + 0.45 * b))
                ctx.fillEllipse(in: glass)
                ctx.setFillColor(Self.cg(Self.black, opacity: 0.28 * (1 - b)))
                ctx.fillEllipse(in: glass)
                if b > 0.02 {
                    Self.radial(ctx, CGRect(x: -1.8, y: 4.6, width: 3.6, height: 5.4),
                                Self.cg(Self.white, gain: pow(max(headroom, 1), b), opacity: 0.75 * b), Self.cg(color, gain: lit, opacity: 0),
                                center: CGPoint(x: 0, y: 7.2), from: 0, to: 3)
                }
                ctx.setFillColor(Self.cg(Self.white, opacity: 0.2 + 0.3 * b))
                ctx.fillEllipse(in: CGRect(x: -2, y: 4, width: 1.3, height: 3))
                ctx.restoreGState()
                i += 1
            }
        }
    }

    /// How bright bulb i is at time t, 0–1.
    private static func brightness(_ i: Int, t: Double, pattern: String) -> Double {
        switch pattern {
        case "twinkle":
            // Each bulb on its own: mostly resting dim, now and then glowing
            // up and fading back, at its own pace (about half lit at once).
            let period = 3.5 + Double((i * 53) % 17) / 4
            let phase = (t / period + Double((i * 29) % 31) / 31).truncatingRemainder(dividingBy: 1)
            let d = abs(phase - 0.5) / 0.28
            guard d < 1 else { return 0 }
            let x = 1 - d
            return x * x * (3 - 2 * x)
        case "chase":
            // Every third bulb lit, stepping along, softly.
            let pos = t * 5
            let d = (Double(i) - pos).truncatingRemainder(dividingBy: 3)
            let m = abs(d < 0 ? d + 3 : d)
            return max(0, 1 - min(m, 3 - m))
        case "flash":
            // Alternate bulbs, on and off.
            let on = Int(t * 2) % 2 == i % 2
            return on ? 1 : 0
        default:
            return 1
        }
    }
}

/// Where the window's title and subtitle are, across the window (x, in
/// points from its left edge): the lights hang no bulbs there.
@MainActor @Observable
final class TitleArea {
    static let shared = TitleArea()
    var spans: [ClosedRange<CGFloat>] = []
}

/// While the lights hang over the toolbar: the window's title (TabDetailView's,
/// drawn by SwiftUI in the toolbar) tells them where it is, so they hang no
/// bulbs over it.
struct WinterTitle: ViewModifier {
    func body(content: Content) -> some View {
        if Winter.lights {
            // In the window: a toolbar item's "global" is its own.
            content.background(WindowSpan())
        } else {
            content
        }
    }
}

/// Tells TitleArea where it is across the window, as AppKit has it.
private struct WindowSpan: NSViewRepresentable {
    func makeNSView(context: Context) -> SpanView { SpanView() }
    func updateNSView(_ view: SpanView, context: Context) { view.report() }
    static func dismantleNSView(_ view: SpanView, coordinator: ()) { TitleArea.shared.spans = [] }

    final class SpanView: NSView {
        /// Frame changes of the views it sits in: the title slides along the
        /// toolbar (the sidebar hidden or shown) without its own size changing,
        /// so layout() alone misses it.
        private var watching: [NSObjectProtocol] = []

        override func hitTest(_ point: NSPoint) -> NSView? { nil }
        override func layout() {
            super.layout()
            report()
        }
        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            watchAncestors()
            report()
        }
        override func viewDidMoveToSuperview() {
            super.viewDidMoveToSuperview()
            watchAncestors()
        }
        private func watchAncestors() {
            watching.forEach(NotificationCenter.default.removeObserver)
            watching = []
            guard window != nil else { return }
            var view = superview
            while let v = view {
                watching.append(NotificationCenter.default.addObserver(forName: NSView.frameDidChangeNotification, object: v, queue: .main) { [weak self] _ in
                    MainActor.assumeIsolated { self?.report() }
                })
                view = v.superview
            }
        }
        func report() {
            guard window != nil, bounds.width > 0 else { return }
            let r = convert(bounds, to: nil)
            let span = r.minX...r.maxX
            if TitleArea.shared.spans != [span] { TitleArea.shared.spans = [span] }
        }
    }
}
