import SwiftUI

/// What the agent view sits on: the terminal theme's background, in light
/// and dark, so a pane looks the same in either view. Its text, cards and
/// controls take light or dark from the colour itself, not the app's
/// appearance: a dark theme picked for both stays readable in light mode.
public struct AgentBackground: Equatable, Sendable {
    public var light: RGB
    public var dark: RGB

    public init(light: RGB, dark: RGB) {
        self.light = light
        self.dark = dark
    }

    /// The colour for the app's appearance.
    public func rgb(dark isDark: Bool) -> RGB { isDark ? dark : light }

    /// Whether `c` wants light text: darker than where black and white text
    /// read equally well on it (a relative luminance of about 0.18).
    public static func isDark(_ c: RGB) -> Bool {
        func lin(_ v: UInt8) -> Double {
            let s = Double(v) / 255
            return s <= 0.04045 ? s / 12.92 : pow((s + 0.055) / 1.055, 2.4)
        }
        return 0.2126 * lin(c.r) + 0.7152 * lin(c.g) + 0.0722 * lin(c.b) < 0.18
    }
}

extension EnvironmentValues {
    /// The terminal theme's background for the agent view (each app sets
    /// it); nil: the platform's own, light or dark as the app is.
    @Entry public var agentBackground: AgentBackground?
}

/// The agent view's backdrop and scheme, from `agentBackground` and the
/// app's appearance (`outer`: the colour scheme around the agent view).
struct AgentBackdrop {
    let color: Color
    let scheme: ColorScheme

    init(_ background: AgentBackground?, outer: ColorScheme) {
        if let background {
            let c = background.rgb(dark: outer == .dark)
            color = Color(.sRGB, red: Double(c.r) / 255, green: Double(c.g) / 255, blue: Double(c.b) / 255)
            scheme = AgentBackground.isDark(c) ? .dark : .light
        } else {
            #if os(macOS)
            color = Color(nsColor: .textBackgroundColor)
            #else
            color = Color(uiColor: .systemBackground)
            #endif
            scheme = outer
        }
    }
}
