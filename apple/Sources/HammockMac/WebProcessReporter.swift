import Foundation
import HammockKit

/// Tells the daemon which of the app's WebKit processes draws which pane
/// (WebProcesses), so hmk ls and list_panes can say, for one busy in
/// Activity Monitor. Sent as web views come and change pane, again a moment
/// later (a process starts after its web view), and every half minute (one
/// let go, or started again after a crash): only when it's changed.
@MainActor
final class WebProcessReporter {
    static let shared = WebProcessReporter()
    private static let every: TimeInterval = 30

    private weak var model: AppModel?
    private var timer: Timer?
    private var pending = false
    private var lastSent: Hammock_V1_WebProcesses?

    /// Starts, or (a fresh connection: the daemon forgets on disconnect) says it all again.
    func attach(_ model: AppModel) {
        self.model = model
        lastSent = nil
        WebProcesses.onChange = { WebProcessReporter.shared.soon() }
        if timer == nil {
            timer = Timer.scheduledTimer(withTimeInterval: Self.every, repeats: true) { _ in
                Task { @MainActor in WebProcessReporter.shared.refresh() }
            }
        }
        refresh()
    }

    private func soon() {
        guard !pending else { return }
        pending = true
        for after in [0.5, 3.0] {
            DispatchQueue.main.asyncAfter(deadline: .now() + after) { [self] in
                pending = false
                refresh()
            }
        }
    }

    private func refresh() {
        guard let model, model.connected else { return }
        let msg = Hammock_V1_WebProcesses.with { m in
            m.processes = WebProcesses.current().map { p in .with { $0.pid = p.pid; $0.paneID = p.pane } }
        }
        if msg == lastSent { return }
        lastSent = msg
        model.sendWebProcesses(msg)
    }
}
