import CoreHaptics
import UIKit

/// The taps you feel when an answer goes: on Allow, Deny, letting someone
/// join, a Hammock Key approval and a pairing code read. Imperative rather
/// than `.sensoryFeedback`, since the card answered goes away with the answer.
@MainActor
enum Haptics {
    /// Yes: Allow, Let View or Drive, a key approved, a code recognised.
    static func success() {
        UINotificationFeedbackGenerator().notificationOccurred(.success)
    }

    /// No: Deny, Decline, Don't Allow. A firm tap, not the error buzz:
    /// nothing went wrong.
    static func refuse() {
        UIImpactFeedbackGenerator(style: .rigid).impactOccurred()
    }

    /// A design note's pin dropped.
    static func pin() {
        UIImpactFeedbackGenerator(style: .medium).impactOccurred()
    }

    /// A tip gone through (Tip Jar): a firm thump as the heart pops, then a
    /// patter fading away as the confetti falls. The success tap without
    /// Core Haptics.
    static func celebrate() {
        guard CHHapticEngine.capabilitiesForHardware().supportsHaptics,
              let engine = try? CHHapticEngine() else {
            UINotificationFeedbackGenerator().notificationOccurred(.success)
            return
        }
        func tap(_ time: TimeInterval, _ intensity: Float, _ sharpness: Float) -> CHHapticEvent {
            CHHapticEvent(eventType: .hapticTransient, parameters: [
                CHHapticEventParameter(parameterID: .hapticIntensity, value: intensity),
                CHHapticEventParameter(parameterID: .hapticSharpness, value: sharpness),
            ], relativeTime: time)
        }
        var events = [tap(0, 1, 0.4), tap(0.12, 0.7, 0.8)]
        for i in 0..<10 {
            let t = 0.3 + Double(i) * 0.07 + Double.random(in: 0...0.03)
            events.append(tap(t, 0.5 * Float(10 - i) / 10 + 0.1, Float.random(in: 0.6...1)))
        }
        do {
            celebrationEngine = engine
            try engine.start()
            try engine.makePlayer(with: CHHapticPattern(events: events, parameters: [])).start(atTime: 0)
            engine.notifyWhenPlayersFinished { _ in .stopEngine }
        } catch {
            UINotificationFeedbackGenerator().notificationOccurred(.success)
        }
    }

    /// Kept while it plays: an engine let go stops.
    private static var celebrationEngine: CHHapticEngine?
}
