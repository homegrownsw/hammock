import WebKit

/// The web views' WebKit processes (agent views, editor, diff and files
/// pages): on the Mac, each is named for Activity Monitor by what it draws
/// ("Hammock Agent View", not "Hammock Web Content"), and the app tells the
/// daemon which pane each draws (WebProcessReporter), for hmk ls. A name is
/// fixed when its process starts, and agent views start before they know
/// their pane (one is loaded ahead), so the name says only what kind it is.
@MainActor
public enum WebProcesses {
    enum Kind: String {
        case agentView = "Agent View", editor = "Editor", diff = "Diff", files = "Files"
    }

    private struct Tracked {
        weak var view: WKWebView?
        let pane: @MainActor () -> String?
    }
    private static var tracked: [Tracked] = []

    /// A web view was made, or shows another pane.
    public static var onChange: (@MainActor () -> Void)?

    /// Names the process of the web view made with conf.
    static func name(_ conf: WKWebViewConfiguration, _ kind: Kind) {
        #if os(macOS)
        // WebKit SPI (as Safari names its pages' processes), when it's there.
        guard conf.responds(to: NSSelectorFromString("_setProcessDisplayName:")) else { return }
        let app = Bundle.main.object(forInfoDictionaryKey: "CFBundleName") as? String ?? "Hammock"
        conf.setValue("\(app) \(kind.rawValue)", forKey: "processDisplayName")
        #endif
    }

    /// Follows view's process, drawing the pane pane() says ("" or nil: none now).
    static func track(_ view: WKWebView, pane: @escaping @MainActor () -> String?) {
        tracked.removeAll { $0.view == nil }
        tracked.append(Tracked(view: view, pane: pane))
        changed()
    }

    static func changed() { onChange?() }

    /// Each web view's process and the pane it draws (ones with no pane, or
    /// whose process hasn't started, left out), by process ID.
    public static func current() -> [(pid: Int32, pane: String)] {
        tracked.removeAll { $0.view == nil }
        return tracked.compactMap { t in
            guard let v = t.view, let pane = t.pane(), !pane.isEmpty, let pid = pid(of: v), pid > 0 else { return nil }
            return (pid, pane)
        }
        .sorted { ($0.pid, $0.pane) < ($1.pid, $1.pane) }
    }

    private static func pid(of v: WKWebView) -> Int32? {
        #if os(macOS)
        guard v.responds(to: NSSelectorFromString("_webProcessIdentifier")) else { return nil }
        return (v.value(forKey: "_webProcessIdentifier") as? NSNumber)?.int32Value
        #else
        return nil
        #endif
    }
}

extension AppModel {
    /// Which of the app's WebKit processes draws which pane (WebProcessReporter).
    public func sendWebProcesses(_ m: Hammock_V1_WebProcesses) {
        connection?.send { $0.webProcesses = m }
    }
}
