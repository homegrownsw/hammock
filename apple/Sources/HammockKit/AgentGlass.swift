import SwiftUI

// The agent view's floating controls in Liquid Glass: the message box, the
// status pill, prompt cards, jump to latest. The conversation scrolls
// beneath them; content itself stays plain, as Apple's apps do.

extension View {
    /// Glass in shape, tinted and answering touches if asked (a material on a
    /// Mac before macOS 26: the Mac app still runs on 15, the phone needs 26).
    @ViewBuilder
    func agentGlass<S: Shape>(in shape: S, tint: Color? = nil, interactive: Bool = false) -> some View {
        if #available(macOS 26.0, iOS 26.0, *) {
            glassEffect(Self.glass(tint: tint, interactive: interactive), in: shape)
        } else {
            background(tint.map { AnyShapeStyle($0) } ?? AnyShapeStyle(.regularMaterial), in: shape)
                .overlay { shape.stroke(Color.primary.opacity(0.08), lineWidth: 0.5) }
        }
    }

    @available(macOS 26.0, iOS 26.0, *)
    private static func glass(tint: Color?, interactive: Bool) -> Glass {
        var g = Glass.regular
        if let tint { g = g.tint(tint) }
        if interactive { g = g.interactive() }
        return g
    }

    /// A glass button (prominent: tinted), or a bordered one before 26.
    @ViewBuilder
    func agentGlassButton(prominent: Bool = false) -> some View {
        if #available(macOS 26.0, iOS 26.0, *) {
            if prominent { buttonStyle(.glassProminent) } else { buttonStyle(.glass) }
        } else {
            if prominent { buttonStyle(.borderedProminent) } else { buttonStyle(.bordered) }
        }
    }

    /// Filled with the deeper shade of the colour (agentBubble), so its white
    /// label reads.
    public func prominentButton() -> some View { modifier(ProminentButton()) }

    /// Soft edges under floating controls (26 and later).
    @ViewBuilder
    func agentSoftEdges() -> some View {
        if #available(macOS 26.0, iOS 26.0, *) {
            scrollEdgeEffectStyle(.soft, for: .all)
        } else {
            self
        }
    }
}

private struct ProminentButton: ViewModifier {
    @Environment(\.agentBubble) private var fill
    func body(content: Content) -> some View { content.buttonStyle(.borderedProminent).tint(fill) }
}
