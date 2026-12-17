import AppKit
import Foundation
import HammockKit
import Observation

/// Starts the bundled hmkd when the app can't reach one. The daemon
/// runs in its own session so it outlives the app. (Onboarding will register
/// it as a login item via SMAppService instead.)
enum DaemonLauncher {
    private static var lastAttempt = Date.distantPast
    /// When launchd was last asked to start the login item. Its kickstart
    /// succeeds even when the job can't spawn (after an update, until
    /// macOS takes the new build's signature), so still unreachable after
    /// one, start the daemon directly.
    private static var kickstartedAt = Date.distantPast
    /// The login item was registered again this run (see launchIfNeeded).
    private static var repaired = false

    static func daemonPath() -> String? {
        let env = ProcessInfo.processInfo.environment
        if let p = env["HMK_DAEMON"], FileManager.default.isExecutableFile(atPath: p) { return p }
        let candidates = [
            Bundle.main.bundleURL.appendingPathComponent("Contents/MacOS/hmkd").path,
            Bundle.main.executableURL?.deletingLastPathComponent().appendingPathComponent("hmkd").path,
        ].compactMap { $0 }
        return candidates.first { FileManager.default.isExecutableFile(atPath: $0) }
    }

    /// Where launchIfNeeded's work is done, one at a time: off the main
    /// thread, as asking launchd waits for it.
    private static let queue = DispatchQueue(label: "hammock.daemon-launcher", qos: .userInitiated)

    static func launchIfNeeded() {
        queue.async { launch() }
    }

    /// Starts it now, without waiting out the pause between tries, and
    /// dials it again (the window's Try Again).
    @MainActor static func tryAgain(_ model: AppModel) {
        queue.async {
            lastAttempt = .distantPast
            launch()
            DispatchQueue.main.async { MainActor.assumeIsolated { model.reconnectNow() } }
        }
    }

    /// Set while restart waits for the old server to go: the link dropping
    /// mustn't start another meanwhile (it would find the old one's lock).
    private static var restarting = false

    /// Restart Server: the running server is asked to exit (a hung one, that
    /// the app can't reach, is sent SIGTERM), and once it has, a new one is
    /// started. Pane holders keep running, so panes come back as they were.
    @MainActor static func restart(_ model: AppModel) {
        let connected = model.connected
        queue.async {
            restarting = true
            let old = DaemonUpdater.daemonPID()
            if connected {
                DispatchQueue.main.sync { MainActor.assumeIsolated { model.shutdownDaemon() } }
            } else if let old, isDaemon(old) {
                kill(old, SIGTERM)
            }
            // It saves every pane's screen first: give it a few seconds.
            if let old {
                let deadline = Date().addingTimeInterval(8)
                while isDaemon(old), Date() < deadline { usleep(100_000) }
            } else {
                usleep(500_000)
            }
            restarting = false
            lastAttempt = .distantPast
            kickstartedAt = .distantPast
            launch()
            DispatchQueue.main.async { MainActor.assumeIsolated { model.reconnectNow() } }
        }
    }

    /// Whether pid is an hmkd (a stale lock file's pid may since be another program's).
    private static func isDaemon(_ pid: pid_t) -> Bool {
        var buf = [CChar](repeating: 0, count: 4 * Int(MAXPATHLEN))
        guard proc_pidpath(pid, &buf, UInt32(buf.count)) > 0 else { return false }
        return (String(cString: buf) as NSString).lastPathComponent == "hmkd"
    }

    private static func launch() {
        guard !restarting, Date().timeIntervalSince(lastAttempt) > 10 else { return }
        guard let path = daemonPath() else {
            ServerHealth.report(.missing)
            return
        }
        lastAttempt = Date()
        // Asked launchd a moment ago and still no daemon: the login item may
        // point at a copy of the app that's gone (a moved or deleted build,
        // launchd saying "Could not find … Contents/MacOS/hmkd" forever).
        // Register it again from this copy, once per run; it starts at load.
        // Not from a copy that's run from outside Applications (AppMover).
        if DaemonService.isEnabled, !repaired, !AppMover.provisional, Date().timeIntervalSince(kickstartedAt) < 60 {
            repaired = true
            NSLog("Hammock: the daemon's login item didn't start it; registering it again from %@", Bundle.main.bundlePath)
            try? DaemonService.service.unregister()
            if (try? DaemonService.service.register()) != nil {
                kickstartedAt = Date()
                ServerHealth.report(.loginItem)
                return
            }
        }
        // The login item only restarts after a crash, not a clean exit (hammock
        // stop, an update): start it through launchd so launchd keeps it.
        if DaemonService.isEnabled, Date().timeIntervalSince(kickstartedAt) > 60,
           let label = Bundle.main.object(forInfoDictionaryKey: "HammockAgentLabel") as? String {
            let p = Process()
            p.executableURL = URL(fileURLWithPath: "/bin/launchctl")
            p.arguments = ["kickstart", "gui/\(getuid())/\(label)"]
            p.standardOutput = FileHandle.nullDevice
            p.standardError = FileHandle.nullDevice
            if (try? p.run()) != nil {
                p.waitUntilExit()
                if p.terminationStatus == 0 {
                    kickstartedAt = Date()
                    ServerHealth.report(.loginItem)
                    return
                }
            }
        }
        let dir = ((DaemonConnection.defaultSocketPath as NSString).deletingLastPathComponent as NSString).deletingLastPathComponent
        try? FileManager.default.createDirectory(atPath: dir + "/logs", withIntermediateDirectories: true)

        var attr: posix_spawnattr_t?
        posix_spawnattr_init(&attr)
        posix_spawnattr_setflags(&attr, Int16(POSIX_SPAWN_SETSID))
        var actions: posix_spawn_file_actions_t?
        posix_spawn_file_actions_init(&actions)
        let log = dir + "/logs/hmkd.log"
        posix_spawn_file_actions_addopen(&actions, 0, "/dev/null", O_RDONLY, 0)
        posix_spawn_file_actions_addopen(&actions, 1, log, O_WRONLY | O_CREAT | O_APPEND, 0o600)
        posix_spawn_file_actions_adddup2(&actions, 1, 2)

        let args = [path, "--dir", dir]
        var cargs = args.map { strdup($0) } + [nil]
        var pid: pid_t = 0
        let spawned = posix_spawn(&pid, path, &actions, &attr, &cargs, environ)
        cargs.forEach { free($0) }
        posix_spawn_file_actions_destroy(&actions)
        posix_spawnattr_destroy(&attr)
        // Reap it when it exits: unreaped, it stays a zombie child of the
        // app, which kill(pid, 0) still finds, so `hmk stop` and
        // DaemonUpdater would think it's still running.
        guard spawned == 0, pid > 0 else {
            NSLog("Hammock: couldn't start %@: %s", path, strerror(spawned))
            ServerHealth.report(.spawnFailed(spawned))
            return
        }
        ServerHealth.report(nil)
        let started = Date()
        Thread.detachNewThread {
            var status: Int32 = 0
            while waitpid(pid, &status, 0) == -1 && errno == EINTR {}
            // Gone within seconds of starting: it couldn't run (its log says why).
            if Date().timeIntervalSince(started) < 5 { ServerHealth.report(.exited) }
        }
    }
}

/// Why the app last couldn't start the server, for the window's failure
/// state (ServerFailureView) once it's been trying a while.
enum ServerProblem: Equatable {
    /// No hmkd in the bundle.
    case missing
    /// posix_spawn failed, with this errno.
    case spawnFailed(Int32)
    /// It started, then exited within seconds.
    case exited
    /// launchd was asked to start the login item (and, still unreachable, didn't).
    case loginItem
}

@MainActor @Observable
final class ServerHealth {
    static let shared = ServerHealth()
    private(set) var problem: ServerProblem?

    /// From any thread, in the order they happen.
    nonisolated static func report(_ problem: ServerProblem?) {
        DispatchQueue.main.async { MainActor.assumeIsolated { shared.problem = problem } }
    }

    /// The reason, in a sentence.
    var reason: String {
        switch problem {
        case .missing: "This copy of Hammock is missing its server. Reinstall Hammock to fix it."
        case .spawnFailed(let e): "The Hammock Server couldn't start: \(String(cString: strerror(e)).lowercased())."
        case .exited: "The Hammock Server stopped as soon as it started. Its log says why."
        case .loginItem where DaemonService.needsApproval, nil where DaemonService.needsApproval:
            "The Hammock Server is waiting for you to allow it in System Settings ▸ General ▸ Login Items."
        case .loginItem: "macOS didn't start the Hammock Server's login item."
        case nil: "Hammock can't reach its server."
        }
    }

    /// Whether Login Items in System Settings is where it's fixed.
    var isLoginItems: Bool { problem == .loginItem || DaemonService.needsApproval }

    static var logURL: URL {
        let dir = ((DaemonConnection.defaultSocketPath as NSString).deletingLastPathComponent as NSString).deletingLastPathComponent
        return URL(fileURLWithPath: dir).appendingPathComponent("logs/hmkd.log")
    }

    /// Opens hmkd.log (in Console), or shows its folder when there's none yet.
    static func showLog() {
        let log = logURL
        if FileManager.default.fileExists(atPath: log.path) {
            NSWorkspace.shared.open(log)
        } else {
            let dir = log.deletingLastPathComponent().deletingLastPathComponent()
            NSWorkspace.shared.selectFile(nil, inFileViewerRootedAtPath: dir.path)
        }
    }
}

/// Keeps the running daemon the one this app bundles: after an app update the
/// old daemon is still running, so it's asked to exit and the bundled one is
/// started by DaemonLauncher (through launchd for the login item). Panes survive.
@MainActor
enum DaemonUpdater {
    private static var attempted: String?

    /// The bundled hmkd's version and the running daemon's pid are found
    /// off the main thread: each may run a program and wait for it.
    static func check(running: String, model: AppModel) {
        Task.detached(priority: .utility) {
            let bundled = bundledVersion
            await MainActor.run {
                guard let bundled, !bundled.isEmpty, running != bundled, attempted != bundled else { return }
                attempted = bundled // once per bundled version, so a mismatch can't loop
                NSLog("Hammock: daemon %@ differs from bundled %@; restarting it", running, bundled)
                Task.detached(priority: .utility) {
                    let old = daemonPID()
                    await MainActor.run {
                        model.shutdownDaemon()
                        // Daemons older than ShutdownDaemon ignore it: stop that same process
                        // the ordinary way if it's still there (never a replacement).
                        DispatchQueue.main.asyncAfter(deadline: .now() + 2) {
                            if let old, kill(old, 0) == 0 { kill(old, SIGTERM) }
                        }
                    }
                }
            }
        }
    }

    /// The running daemon's pid: written to its lock file by current daemons,
    /// else whoever holds the lock file open.
    nonisolated static func daemonPID() -> pid_t? {
        let lock = ((DaemonConnection.defaultSocketPath as NSString).deletingLastPathComponent as NSString).appendingPathComponent("daemon.lock")
        if let s = try? String(contentsOfFile: lock, encoding: .utf8), let pid = pid_t(s.trimmingCharacters(in: .whitespacesAndNewlines)) {
            return pid
        }
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/usr/sbin/lsof")
        p.arguments = ["-t", lock]
        let out = Pipe()
        p.standardOutput = out
        p.standardError = FileHandle.nullDevice
        guard (try? p.run()) != nil else { return nil }
        p.waitUntilExit()
        return String(decoding: out.fileHandleForReading.readDataToEndOfFile(), as: UTF8.self)
            .split(separator: "\n").first.flatMap { pid_t($0) }
    }

    /// `hmkd --version` from the app bundle.
    nonisolated static let bundledVersion: String? = {
        guard let path = Bundle.main.executableURL?.deletingLastPathComponent().appendingPathComponent("hmkd").path,
              FileManager.default.isExecutableFile(atPath: path) else { return nil }
        let p = Process()
        p.executableURL = URL(fileURLWithPath: path)
        p.arguments = ["--version"]
        let out = Pipe()
        p.standardOutput = out
        p.standardError = FileHandle.nullDevice
        guard (try? p.run()) != nil else { return nil }
        p.waitUntilExit()
        return String(decoding: out.fileHandleForReading.readDataToEndOfFile(), as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
    }()
}
