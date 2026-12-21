import HammockKit
import SwiftUI

/// The iPhone's theme: the Mac's (Settings ▸ Appearance there, sent by its
/// daemon) unless Settings ▸ Theme here picks one of the curated ones. It
/// colours the app's tint, the agent view, and the terminal.
///
/// Two are equal when they come from the same place (a curated theme's name,
/// or what the Mac sent for its Custom), not by their colours: each is built
/// once and kept, so SwiftUI's onChange and the terminals only hear of a
/// real change.
struct PhoneTheme: Equatable, Sendable {
    /// Where a theme comes from: what makes it the same one.
    enum Source: Hashable, Sendable {
        case curated(String)
        case mac(Hammock_V1_HostTheme)
    }

    let source: Source
    /// What Settings shows: a curated theme's name, or "Custom" (the Mac's own).
    let name: String
    /// Buttons and the like, lighter in the dark; your messages' colour.
    let accent: Color
    let bubble: Color
    let light: TerminalTheme
    let dark: TerminalTheme
    /// Hammock's own green: the lock screen keeps its mesh.
    let isHammock: Bool
    /// The Mac sidebar's tint over its glass (nil: Native, the glass alone):
    /// Exposé is the same colour and glass.
    let sidebar: Color?

    static func == (a: PhoneTheme, b: PhoneTheme) -> Bool { a.source == b.source }

    func terminal(dark isDark: Bool) -> TerminalTheme { isDark ? dark : light }

    /// Behind screens of grouped rows (themedScreenBackground): the sidebar's
    /// tint, fading down the screen. Native: none.
    var screenWash: AnyShapeStyle? {
        sidebar.map { AnyShapeStyle(LinearGradient(colors: [$0.opacity(0.55), $0.opacity(0.3)], startPoint: .top, endPoint: .bottom)) }
    }

    /// The terminal's background, in light and dark.
    var terminalBackground: Color { AppTheme.dynamic(AppTheme.hex(light.background), AppTheme.hex(dark.background)) }
    var terminalForeground: Color { AppTheme.dynamic(AppTheme.hex(light.foreground), AppTheme.hex(dark.foreground)) }

    /// UserDefaults: "" (the Mac's) or a curated theme's name.
    static let prefKey = "app.theme"
    /// The last theme a Mac sent, so the app opens in it before connecting.
    private static let lastMacKey = "app.theme.lastMac"

    /// Each curated theme, built once.
    private static let curatedThemes: [String: PhoneTheme] =
        Dictionary(uniqueKeysWithValues: AppTheme.all.map { ($0.name, PhoneTheme(curated: $0)) })

    static func curated(_ t: AppTheme) -> PhoneTheme { curatedThemes[t.name] ?? PhoneTheme(curated: t) }

    static let hammock = curated(AppTheme.named(AppTheme.defaultName)!)

    /// The theme in effect: the pick here, else the Mac's (or the last one
    /// a Mac sent), else Hammock's.
    @MainActor static func resolve(pref: String, host: Hammock_V1_HostTheme?) -> PhoneTheme {
        if !pref.isEmpty, let t = AppTheme.named(pref) { return curated(t) }
        guard let host = host ?? lastMac else { return hammock }
        return mac(host)
    }

    /// A Mac's theme, as it draws it.
    @MainActor static func mac(_ host: Hammock_V1_HostTheme) -> PhoneTheme {
        if host.name.caseInsensitiveCompare(AppTheme.custom) == .orderedSame { return custom(host) }
        return AppTheme.named(host.name).map(curated) ?? hammock
    }

    /// The accent the Live Activities draw with for a pick here (Native and
    /// Hammock: the iPhone's green, as the app); nil for the Mac's.
    static func liveAccent(pref: String) -> LiveAccent? {
        guard !pref.isEmpty, let t = AppTheme.named(pref) else { return nil }
        let own = t.name == AppTheme.native || t.name == AppTheme.defaultName
        guard let pair = own ? AppTheme.named(AppTheme.defaultName)?.accent : t.accent else { return nil }
        func hex(_ v: UInt32) -> String { String(format: "#%06X", v) }
        return LiveAccent(light: hex(pair.light), dark: hex(pair.dark))
    }

    /// Remembers what the Mac sent, for the next launch.
    @MainActor static func remember(_ host: Hammock_V1_HostTheme?) {
        guard let host, host != lastMac, let data = try? host.serializedBytes() as Data else { return }
        UserDefaults.standard.set(data, forKey: lastMacKey)
        storedMac = host
    }

    @MainActor static var lastMac: Hammock_V1_HostTheme? {
        if let storedMac { return storedMac }
        storedMac = UserDefaults.standard.data(forKey: lastMacKey).flatMap { try? Hammock_V1_HostTheme(serializedBytes: $0) }
        return storedMac
    }

    /// lastMac, read once (the body asks often).
    @MainActor private static var storedMac: Hammock_V1_HostTheme?

    private init(source: Source, name: String, accent: Color, bubble: Color, light: TerminalTheme, dark: TerminalTheme, isHammock: Bool,
                 sidebar: Color?) {
        self.source = source; self.name = name; self.accent = accent; self.bubble = bubble
        self.light = light; self.dark = dark; self.isHammock = isHammock; self.sidebar = sidebar
    }

    /// A curated theme. Native and Hammock take the iPhone's own green (its
    /// AccentColor), as the app has always looked.
    private init(curated t: AppTheme) {
        let own = t.name == AppTheme.native || t.name == AppTheme.defaultName
        self.init(source: .curated(t.name), name: t.name,
                  accent: own ? Self.hammockAccent : (t.accent?.color ?? Self.hammockAccent),
                  bubble: own ? Self.hammockBubble : (t.bubble?.color ?? Self.hammockBubble),
                  light: t.light, dark: t.dark, isHammock: own, sidebar: t.sidebar?.color)
    }

    /// The Mac's own choices: its terminal themes (the file it sent, which
    /// beats a curated copy of the same name, else the one the app has by
    /// that name) and its agent colour, built once for what it sent.
    @MainActor private static func custom(_ host: Hammock_V1_HostTheme) -> PhoneTheme {
        if let t = customThemes[host] { return t }
        // The agent colour as the Mac resolves it (AppConfig.agentColors):
        // agent-color, else the window theme's colour, else (Native, Match
        // Terminal) the system's accent, which here is Hammock's green.
        let agent = agentColors(host.agentColor) ?? agentColors(windowTint(host.windowTheme)) ?? (hammockAccent, hammockBubble, true)
        let t = PhoneTheme(source: .mac(host), name: "Custom", accent: agent.color, bubble: agent.bubble,
                           light: terminal(host.lightTerminal, file: host.lightTerminalFile, base: .light),
                           dark: terminal(host.darkTerminal, file: host.darkTerminalFile, base: .dark), isHammock: agent.own,
                           sidebar: AppTheme.named(windowTint(host.windowTheme))?.sidebar?.color)
        if customThemes.count > 8 { customThemes.removeAll() }
        customThemes[host] = t
        return t
    }

    /// Custom themes already built.
    @MainActor private static var customThemes: [Hammock_V1_HostTheme: PhoneTheme] = [:]

    /// An `agent-color` value's colours, as the Mac reads it: an AgentColor's,
    /// a curated theme's, or a colour given (its light one is your messages',
    /// deep enough for white text). Hammock's are the iPhone's green.
    private static func agentColors(_ value: String) -> (color: Color, bubble: Color, own: Bool)? {
        guard !value.isEmpty else { return nil }
        if let a = AgentColor.named(value), let b = AgentColor.bubble(value) { return (a, b, value == AppTheme.defaultName) }
        if let t = AppTheme.named(value), t.accent != nil {
            let c = curated(t)
            return (c.accent, c.bubble, c.isHammock)
        }
        if let p = AppTheme.parsePair(value) { return (p.color, AppTheme.color(p.light), false) }
        return nil
    }

    /// The Mac's window themes with a colour of their own, each an
    /// AgentColor of the same name (WindowTheme.builtIn, without Native).
    private static let windowTints = ["Graphite", "Hammock", "Ocean", "Lagoon", "Rose", "Lavender", "Sand", "Apricot", "Cocoa"]

    /// A `window-theme` value's AgentColor name (any case, as the Mac reads
    /// it), "" for Native, Match Terminal or one it doesn't know.
    private static func windowTint(_ value: String) -> String {
        let v = value.trimmingCharacters(in: .whitespaces)
        return windowTints.first { $0.caseInsensitiveCompare(v) == .orderedSame } ?? ""
    }

    @MainActor private static func terminal(_ name: String, file: String, base: TerminalTheme) -> TerminalTheme {
        if !file.isEmpty {
            if let t = parsed[file] { return t }
            let t = TerminalTheme(ghosttyTheme: file, base: base)
            if parsed.count > 16 { parsed.removeAll() }
            parsed[file] = t
            return t
        }
        switch name {
        case TerminalTheme.builtInLight: return .light
        case TerminalTheme.builtInDark: return .dark
        default: return AppTheme.terminal(named: name) ?? base
        }
    }

    /// Theme files already read.
    @MainActor private static var parsed: [String: TerminalTheme] = [:]

    // The iPhone's Hammock green (AgentColor's, as its AccentColor).
    private static let hammockAccent = AgentColor.named("Hammock") ?? .accentColor // system accent: unreachable fallback
    private static let hammockBubble = AgentColor.bubble("Hammock") ?? .accentColor // system accent: unreachable fallback

    // MARK: The terminal (UIKit)

    /// The theme in effect, for the terminal view (set by the app's root).
    @MainActor static var current = hammock {
        didSet { if current != oldValue { NotificationCenter.default.post(name: changed, object: nil) } }
    }
    static let changed = Notification.Name("PhoneTheme.changed")

    // MARK: Migration

    /// The agent colour picked here before themes (Settings ▸ Agent View ▸
    /// Colour) becomes the theme of that name (Blue, which has none, Ocean),
    /// once. Hammock's green (or none) was the default: it stays the Mac's.
    static func migrate() {
        let d = UserDefaults.standard
        guard let old = d.string(forKey: AgentViewPrefs.color) else { return }
        d.removeObject(forKey: AgentViewPrefs.color)
        guard !old.isEmpty, old != AppTheme.defaultName, d.string(forKey: prefKey) == nil else { return }
        let name = old == "Blue" ? "Ocean" : old
        if let t = AppTheme.named(name) { d.set(t.name, forKey: prefKey) }
    }
}

private struct PhoneThemeKey: EnvironmentKey { static let defaultValue = PhoneTheme.hammock }

extension EnvironmentValues {
    /// The app's theme (PhoneTheme), set at the root.
    var phoneTheme: PhoneTheme {
        get { self[PhoneThemeKey.self] }
        set { self[PhoneThemeKey.self] = newValue }
    }
}

extension View {
    /// Themes everything below: the tint, the agent view's colours and background, and (for
    /// UIKit) the terminal's.
    func phoneTheme(_ t: PhoneTheme) -> some View {
        tint(t.accent)
            .environment(\.phoneTheme, t)
            .environment(\.agentBubble, t.bubble)
            .environment(\.agentAutomaticColor, t.accent)
            .environment(\.agentAutomaticBubble, t.bubble)
            .environment(\.agentBackground, AgentBackground(light: t.light.background, dark: t.dark.background))
            .environment(\.themedScreenWash, t.screenWash)
            .onChange(of: t, initial: true) { PhoneTheme.current = t }
    }
}

// MARK: Settings

/// A theme's look in a small tile: its terminal's background, with its
/// accent in a dot.
struct ThemeSwatch: View {
    let theme: PhoneTheme

    var body: some View {
        RoundedRectangle(cornerRadius: 6, style: .continuous)
            .fill(theme.terminalBackground)
            .overlay(alignment: .bottomTrailing) {
                Circle().fill(theme.accent).frame(width: 11, height: 11).padding(4)
            }
            .overlay(RoundedRectangle(cornerRadius: 6, style: .continuous).strokeBorder(.separator, lineWidth: 0.5))
            .frame(width: 30, height: 22)
            .accessibilityHidden(true)
    }
}


/// A theme as the iPhone draws it, small: a screen's bar in its tint, then
/// a conversation on its terminal's background (your message in its bubble,
/// the agent's reply, some terminal output in its colours) and the
/// composer's send button in its accent. In the appearance it's shown in.
struct ThemePreview: View {
    let theme: PhoneTheme
    @Environment(\.colorScheme) private var scheme

    private let shape = RoundedRectangle(cornerRadius: 12, style: .continuous)

    var body: some View {
        let t = theme.terminal(dark: scheme == .dark)
        VStack(spacing: 0) {
            bar
            conversation(t)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
                .background(AppTheme.color(AppTheme.hex(t.background)))
        }
        .clipShape(shape)
        .overlay(shape.strokeBorder(.separator, lineWidth: 0.5))
        .accessibilityHidden(true)
    }

    /// The top of a screen: the grouped screens' wash, a back button and a title.
    private var bar: some View {
        HStack(spacing: 0) {
            Image(systemName: "chevron.left").font(.system(size: 7, weight: .bold)).foregroundStyle(theme.accent)
            Spacer(minLength: 0)
            Capsule().fill(Color.primary.opacity(0.6)).frame(width: 28, height: 3)
            Spacer(minLength: 0)
            Circle().fill(theme.accent).frame(width: 5, height: 5)
        }
        .padding(.horizontal, 7)
        .frame(height: 18)
        .background {
            ZStack {
                Color(.systemGroupedBackground)
                if let sidebar = theme.sidebar { sidebar.opacity(0.55) }
            }
        }
    }

    private func conversation(_ t: TerminalTheme) -> some View {
        // Its text light or dark as the terminal's background is (AgentBackdrop).
        let ink: Color = AgentBackground.isDark(t.background) ? .white : .black
        func c(_ rgb: RGB) -> Color { AppTheme.color(AppTheme.hex(rgb)) }
        // Terminal output: an ANSI colour's index (-1: the foreground) and a width.
        let output: [[(Int, CGFloat)]] = [[(2, 8), (-1, 22)], [(4, 12), (-1, 10), (5, 8)], [(1, 10), (-1, 16)], [(3, 6), (-1, 20)]]
        return VStack(alignment: .leading, spacing: 4) {
            HStack {
                Spacer(minLength: 0)
                RoundedRectangle(cornerRadius: 5, style: .continuous).fill(theme.bubble)
                    .frame(width: 46, height: 12)
                    .overlay(Capsule().fill(.white.opacity(0.85)).frame(width: 30, height: 2.5))
            }
            Capsule().fill(ink.opacity(0.55)).frame(width: 54, height: 2.5)
            Capsule().fill(ink.opacity(0.4)).frame(width: 40, height: 2.5)
            VStack(alignment: .leading, spacing: 3) {
                ForEach(output.indices, id: \.self) { i in
                    HStack(spacing: 2) {
                        ForEach(output[i].indices, id: \.self) { j in
                            let (n, w) = output[i][j]
                            Capsule().fill(n < 0 ? c(t.foreground).opacity(0.75) : c(t.ansi[n])).frame(width: w, height: 2.5)
                        }
                    }
                }
            }
            .padding(5)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(ink.opacity(0.07), in: RoundedRectangle(cornerRadius: 4, style: .continuous))
            Capsule().fill(ink.opacity(0.4)).frame(width: 46, height: 2.5)
            Spacer(minLength: 0)
            Capsule().strokeBorder(ink.opacity(0.25), lineWidth: 0.5)
                .frame(height: 12)
                .overlay(alignment: .trailing) { Circle().fill(theme.accent).frame(width: 8, height: 8).padding(2) }
        }
        .padding(6)
    }
}

/// Settings ▸ Theme: the Mac's, or one of the curated ones, each drawn as
/// it looks.
struct ThemePicker: View {
    @Binding var selection: String
    /// The Mac's theme (Hammock's until it says).
    let mac: PhoneTheme
    @Environment(\.phoneTheme) private var theme

    private let columns = [GridItem(.adaptive(minimum: 80, maximum: 120), spacing: 12)]

    var body: some View {
        List {
            Section {
                grid([(tag: "", title: "Same as Mac", detail: mac.name, theme: mac)])
            } footer: {
                Text("Your Mac's theme, from Settings ▸ Appearance there.")
            }
            Section {
                grid(AppTheme.all.map { (tag: $0.name, title: $0.name, detail: nil, theme: PhoneTheme.curated($0)) })
            }
        }
        .themedScreenBackground()
        .navigationTitle("Theme")
        .navigationBarTitleDisplayMode(.inline)
    }

    private func grid(_ choices: [(tag: String, title: String, detail: String?, theme: PhoneTheme)]) -> some View {
        LazyVGrid(columns: columns, alignment: .leading, spacing: 18) {
            ForEach(choices, id: \.tag) { card($0.tag, title: $0.title, detail: $0.detail, theme: $0.theme) }
        }
        .padding(.vertical, 10)
    }

    private func isSelected(_ tag: String) -> Bool {
        selection == tag || (tag.isEmpty && AppTheme.named(selection) == nil)
    }

    /// How far the selection ring's outer edge is from the picture's.
    private let ring: CGFloat = 4

    private func card(_ tag: String, title: String, detail: String?, theme: PhoneTheme) -> some View {
        let selected = isSelected(tag)
        return Button {
            withAnimation(.snappy) { selection = tag }
        } label: {
            VStack(spacing: 6) {
                ThemePreview(theme: theme)
                    .aspectRatio(0.66, contentMode: .fit)
                    .overlay {
                        // Concentric with the picture: its radius plus the gap.
                        RoundedRectangle(cornerRadius: 12 + ring, style: .continuous)
                            .strokeBorder(self.theme.accent, lineWidth: 2.5)
                            .padding(-ring)
                            .opacity(selected ? 1 : 0)
                    }
                    .padding(ring)
                VStack(spacing: 1) {
                    Text(title)
                        .font(.footnote.weight(selected ? .semibold : .regular))
                        .foregroundStyle(.primary)
                    if let detail { Text(detail).font(.caption2).foregroundStyle(.secondary) }
                }
                .lineLimit(1)
                .minimumScaleFactor(0.8)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(detail.map { "\(title), \($0)" } ?? title)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}
