import HammockKit
import SwiftUI

/// Tells the Mac which pane is on this screen, while someone can be looking
/// at it: the app active (not the app switcher, nor the phone locked) and
/// not behind Require Face ID or the Mac's screen. A finish there's seen.
struct OnScreen: ViewModifier {
    let model: AppModel
    let paneID: String
    /// The pane in front, not a neighbour a swipe is peeking at.
    let front: Bool
    /// Its agent finished, and hasn't been looked at.
    let unseen: Bool
    @Environment(\.scenePhase) private var phase
    @State private var screen = UUID()
    @State private var appeared = false

    private struct Shown: Equatable {
        let model: ObjectIdentifier
        let pane: String?
    }

    /// (Both of the lock's: back in front, `shut` follows a moment after.)
    private var looking: Bool {
        front && phase == .active && !AppLockState.shared.shut && !AppLock.locked && ScreenShare.shared.state.phase != .open
    }

    /// (Covered for a moment, a screen doesn't always say it's appeared
    /// again: then it's left out, and a finish there is still pushed.)
    private var shown: Shown { Shown(model: ObjectIdentifier(model), pane: appeared && looking ? paneID : nil) }

    func body(content: Content) -> some View {
        content
            .onAppear { appeared = true }
            .onDisappear {
                appeared = false
                model.setOnScreen(nil, by: screen)
            }
            .onChange(of: unseen && looking) { _, look in if look { model.viewed(paneID) } }
            .onChange(of: shown) { was, now in
                model.setOnScreen(now.pane, by: screen)
                // Leaving the app: said before iOS suspends it, or an agent
                // finishing next would count as seen.
                if was.pane != nil, phase != .active { Self.finishSending() }
            }
    }

    private static func finishSending() {
        let time = BackgroundTime("Presence")
        Task {
            try? await Task.sleep(for: .seconds(2))
            time.end()
        }
    }
}
