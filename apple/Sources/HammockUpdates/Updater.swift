import AppKit
import Observation
import Sparkle

/// In-app updates for the Mac app, through Sparkle. Its own module so the
/// SwiftPM build (HammockMac) and the Xcode project's HammockMacApp target both
/// link Sparkle the same way.
///
/// Only release builds carry a feed (SUFeedURL and SUPublicEDKey, added by
/// `UPDATES=1 scripts/build-mac-app.sh`, which `just release-mac` sets); local
/// and β builds have none and everything here is inert. Checks run daily
/// and ask before installing; after an update DaemonUpdater swaps in the new
/// daemon and panes survive.
@MainActor
@Observable
public final class Updater {
    public static let shared = Updater()

    /// Which updates are offered: releases, or the alphas between them too
    /// (scripts/mac-alpha), whose feed moves on to each release.
    public enum Channel: String, Sendable { case release, alpha }
    /// The person's choice, read at every check: the app says where it's kept.
    public static var channel: () -> Channel = { .release }

    /// False while a check is already running (Sparkle's own rule).
    public private(set) var canCheck = false
    @ObservationIgnored private let controller: SPUStandardUpdaterController?
    @ObservationIgnored private let feed = Feed()
    @ObservationIgnored private var observation: NSKeyValueObservation?

    public var isAvailable: Bool { controller != nil }

    public var checksAutomatically = false {
        didSet { controller?.updater.automaticallyChecksForUpdates = checksAutomatically }
    }

    /// "0.1.212 (212)"
    public var version: String {
        let info = Bundle.main.infoDictionary ?? [:]
        let short = info["CFBundleShortVersionString"] as? String ?? "?"
        let build = info["CFBundleVersion"] as? String ?? "?"
        return short == build ? short : "\(short) (\(build))"
    }

    private init() {
        guard Bundle.main.object(forInfoDictionaryKey: "SUFeedURL") != nil else {
            controller = nil
            return
        }
        let c = SPUStandardUpdaterController(startingUpdater: true, updaterDelegate: feed, userDriverDelegate: nil)
        controller = c
        checksAutomatically = c.updater.automaticallyChecksForUpdates
        observation = c.updater.observe(\.canCheckForUpdates, options: [.initial, .new]) { [weak self] updater, _ in
            let can = updater.canCheckForUpdates
            Task { @MainActor in self?.canCheck = can }
        }
    }

    public func checkForUpdates() {
        controller?.checkForUpdates(nil)
    }

    /// The channel was changed: a check that's due looks at its feed.
    public func channelChanged() {
        controller?.updater.resetUpdateCycleAfterShortDelay()
    }
}

/// Gives Sparkle the alphas' feed: alpha/appcast.xml beside the releases'
/// appcast.xml (SUFeedURL).
private final class Feed: NSObject, SPUUpdaterDelegate {
    func feedURLString(for updater: SPUUpdater) -> String? {
        MainActor.assumeIsolated {
            guard Updater.channel() == .alpha,
                  let releases = (Bundle.main.object(forInfoDictionaryKey: "SUFeedURL") as? String).flatMap(URL.init(string:))
            else { return nil }
            return releases.deletingLastPathComponent().appendingPathComponent("alpha").appendingPathComponent(releases.lastPathComponent).absoluteString
        }
    }
}
