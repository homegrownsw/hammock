import HammockKit
import SwiftUI

/// The window while it isn't connected to the server: "Connecting…" during
/// an ordinary start, and after a while without it, why (DaemonLauncher's
/// ServerHealth) and what to do about it. Connecting replaces it.
struct ServerConnectingView: View {
    let model: AppModel
    /// How long an ordinary start may take before it's called a failure.
    static let patience: Duration = .seconds(10)
    @State private var waited = false
    @State private var attempt = 0
    /// Bumped coming back to the app (from Login Items, say): what's
    /// asked of macOS there isn't observed.
    @State private var refresh = 0
    private var health: ServerHealth { .shared }

    var body: some View {
        Group {
            if waited {
                failure
            } else {
                // Says it's starting the server only when there was none to
                // reach (the app starts it then: DaemonLauncher).
                ContentUnavailableView {
                    Label("Connecting to the Hammock Server…", systemImage: "bolt.horizontal")
                } description: {
                    if let why = model.lastError ?? (model.unreachable ? "Starting the Hammock Server." : nil) { Text(why) }
                }
            }
        }
        .id(refresh)
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in refresh += 1 }
        .task(id: attempt) {
            waited = false
            try? await Task.sleep(for: Self.patience)
            if !Task.isCancelled { waited = true }
        }
    }

    private var failure: some View {
        ContentUnavailableView {
            Label(health.problem == nil ? "Can't Connect to the Hammock Server" : "Can't Start the Hammock Server",
                  systemImage: "exclamationmark.triangle")
        } description: {
            Text(health.reason)
        } actions: {
            HStack {
                if health.isLoginItems {
                    Button("Open Login Items") { DaemonService.openLoginItems() }
                }
                Button("Show Log") { ServerHealth.showLog() }
                Button("Try Again") {
                    attempt += 1
                    DaemonLauncher.tryAgain(model)
                }
                .keyboardShortcut(.defaultAction)
            }
        }
    }
}
