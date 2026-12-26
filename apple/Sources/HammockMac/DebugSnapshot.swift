import AppKit
import HammockKit
import ScreenCaptureKit
import SwiftUI

/// Dev aid: with HMK_DEBUG_SNAPSHOT=/path/prefix the app renders its
/// main window to PNGs (light and dark) a few seconds after launch, so UI
/// changes can be checked without screen-recording permission.
enum DebugSnapshot {
    /// A snapshot or recording is of the window, so there must be one: macOS
    /// opens the app with the windows it had when it last quit, none if they
    /// were closed, and every β is one app to it (they share a bundle id).
    /// Before the app has launched.
    static func openWithWindow() {
        let env = ProcessInfo.processInfo.environment
        guard env["HMK_DEBUG_SNAPSHOT"] != nil || env["HMK_DEBUG_RECORD"] != nil else { return }
        let d = UserDefaults.standard
        let args = d.volatileDomain(forName: UserDefaults.argumentDomain)
        d.removeVolatileDomain(forName: UserDefaults.argumentDomain) // (setting one that's there raises)
        d.setVolatileDomain(args.merging(["ApplePersistenceIgnoreState": true]) { $1 }, forName: UserDefaults.argumentDomain)
    }

    /// The app's window, waited for a while (a busy Mac is slow to open it).
    @MainActor static func window() async -> NSWindow? {
        for _ in 0..<100 {
            if let w = NSApp.windows.first(where: { $0.isVisible && $0.contentView != nil }) { return w }
            try? await Task.sleep(for: .milliseconds(200))
        }
        return nil
    }

    /// Why there's no window to draw.
    static var noWindow: String { screenBlocker() ?? "the app has no window open" }

    @MainActor static func scheduleIfRequested() {
        let env = ProcessInfo.processInfo.environment
        // HMK_DEBUG_NOTICES=1: a few of the window's notification cards, for the snapshot.
        if env["HMK_DEBUG_NOTICES"] == "1" {
            DispatchQueue.main.asyncAfter(deadline: .now() + 1) {
                InAppNotices.shared.post(InAppNotice(id: "debug-1", icon: .agent(.needsInput), title: "Fix the login flow", subtitle: "🚀 Hammock",
                                                     body: "Claude asks: Should I also update the tests for the new session API?"))
                InAppNotices.shared.post(InAppNotice(id: "debug-2", icon: .agent(.idle), title: "Release notes", subtitle: "", body: "Codex finished"))
                InAppNotices.shared.post(InAppNotice(id: "debug-3", icon: .agent(.errored), title: "Migrate settings", subtitle: "🚀 Hammock", body: "Claude hit an error"))
            }
        }
        // HMK_DEBUG_SETTINGS=notifications|about|keyboard|ssh|appearance|agentview|workspace (onboarding's drawing)|sharing|devices|remoteaccess|activity (with HMK_DEBUG_SNAPSHOT):
        // that Settings pane rendered to <prefix>-settings-<light|dark>.png;
        // window: the whole Settings window, sidebar and all, on the pane last
        // shown (pick one with --args -settingsTab <name>);
        // HMK_DEBUG_SETTINGS_QUERY searches the keyboard one, or the window's sidebar;
        // HMK_DEBUG_SSH=key|none shows the SSH one with a made-up Hammock Key
        // (and 1Password not yet routed), or none.
        // HMK_DEBUG_SETTINGS_SAMPLE=1: Sharing, Your Devices, Remote Access and
        // Activity (and the window) with made-up people, devices and events
        // (SettingsSample), not this daemon's.
        if let pane = env["HMK_DEBUG_SETTINGS"], ["notifications", "keyboard", "ssh", "appearance", "agentview", "workspace", "sharing", "devices", "remoteaccess", "activity", "editor", "tools", "window", "about"].contains(pane), let prefix = env["HMK_DEBUG_SNAPSHOT"] {
            // Your Devices, Remote Access and Activity ask the daemon first, once
            // it's connected (their own .task can't run while this renders).
            let asks = ["devices", "remoteaccess", "activity"].contains(pane)
            let sample = SettingsSample.shared
            Task { @MainActor in
                try? await Task.sleep(for: .seconds(asks && sample == nil ? 6 : 2))
                guard let live = AppModelRegistry.shared else { return }
                let model = sample?.model ?? live
                var devices = sample?.devices
                var events = sample?.events
                if asks, sample == nil {
                    do { devices = try await model.deviceStatus() } catch { NSLog("Hammock: debug snapshot: devices: %@", "\(error)") }
                    events = await model.listAudit(limit: 1000)
                }
                // Rendered off this task (it spins the run loop, which an async context mustn't).
                DispatchQueue.main.async { MainActor.assumeIsolated {
                let content = pane == "window"
                    ? AnyView(SettingsView(model: model, initialQuery: env["HMK_DEBUG_SETTINGS_QUERY"] ?? ""))
                    : pane == "keyboard"
                    ? AnyView(KeyboardSettings(initialQuery: env["HMK_DEBUG_SETTINGS_QUERY"] ?? ""))
                    : pane == "ssh"
                    ? AnyView(SSHSettings(model: model, sample: SSHSettings.Sample(env["HMK_DEBUG_SSH"] ?? "key")))
                    : pane == "appearance"
                    ? AnyView(AppearanceSettings())
                    : pane == "editor"
                    ? AnyView(EditorSettings())
                    : pane == "tools"
                    ? AnyView(ToolsSettings())
                    : pane == "agentview"
                    ? AnyView(AgentViewSettings())
                    : pane == "workspace"
                    ? AnyView(MiniWorkspaceDebug())
                    : pane == "sharing"
                    ? AnyView(SharingSettings(model: model))
                    : pane == "devices"
                    ? AnyView(DevicesSettings(model: model, sample: devices))
                    : pane == "remoteaccess"
                    ? AnyView(RemoteAccessSettings(model: model, sample: devices))
                    : pane == "activity"
                    ? AnyView(ActivitySettings(model: model, sample: events))
                    : pane == "about"
                    ? AnyView(AboutSettings(model: model))
                    : AnyView(NotificationSettings(model: model))
                // Appearance is long: all of it, to see its middle sections.
                let height: CGFloat = pane == "appearance" ? (AppConfig.shared.isCustomTheme ? 2900 : 2000) : pane == "workspace" ? 480 : pane == "devices" || pane == "remoteaccess" || pane == "ssh" ? 1400 : pane == "sharing" || pane == "activity" ? 1000 : pane == "about" ? 1150 : pane == "window" ? 720 : pane == "notifications" ? 1100 : 640
                let width: CGFloat = pane == "workspace" ? 1200 : pane == "window" ? 920 : 680
                let host = NSHostingView(rootView: content.frame(width: width, height: height).background(Color(nsColor: .windowBackgroundColor)))
                let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: width, height: height), styleMask: [.titled], backing: .buffered, defer: false)
                window.isReleasedWhenClosed = false // ARC owns it; AppKit releasing it too crashes
                window.contentView = host
                window.orderFront(nil)
                for (name, appearance) in [("light", NSAppearance.Name.aqua), ("dark", .darkAqua)] {
                    window.appearance = NSAppearance(named: appearance)
                    host.layoutSubtreeIfNeeded()
                    host.displayIfNeeded()
                    RunLoop.main.run(until: Date().addingTimeInterval(1))
                    guard let rep = host.bitmapImageRepForCachingDisplay(in: host.bounds) else { continue }
                    host.cacheDisplay(in: host.bounds, to: rep)
                    try? rep.representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: "\(prefix)-settings-\(name).png"))
                }
                window.close()
                } }
            }
        }
        // HMK_DEBUG_NEEDS_YOU=<n> (with HMK_DEBUG_SNAPSHOT): the sidebar's
        // Needs You and Finished, on a model of their own with n made-up
        // agents waiting and 8 finished, to <prefix>-needs-you-<light|dark>.png.
        if let n = env["HMK_DEBUG_NEEDS_YOU"].flatMap(Int.init), let prefix = env["HMK_DEBUG_SNAPSHOT"] {
            DispatchQueue.main.asyncAfter(deadline: .now() + 1) { MainActor.assumeIsolated {
                let model = AppModel(socketPath: "/nonexistent", clientKind: "debug")
                let names = ["Fix the login flow", "Release notes", "Migrate settings", "Flaky tests", "Docs pass", "Bump deps",
                             "Search index", "Onboarding copy", "Crash on launch", "Dark mode", "Sync conflicts", "Export CSV"]
                let total = n + 8
                let now = Int64(Date().timeIntervalSince1970 * 1000)
                model.debugApply(.with {
                    $0.full = true
                    $0.groups = [.with { $0.id = "gp_debug"; $0.name = "Work"; $0.tabIds = (0..<total).map { "tb_\($0)" } }]
                    $0.tabs = (0..<total).map { i in .with { $0.id = "tb_\(i)"; $0.groupID = "gp_debug"; $0.name = names[i % names.count]; $0.focusedPaneID = "pn_\(i)" } }
                    $0.panes = (0..<total).map { i in .with { $0.id = "pn_\(i)"; $0.tabID = "tb_\(i)" } }
                    $0.attention = (0..<total).map { i in .with {
                        $0.id = "at_\(i)"; $0.paneID = "pn_\(i)"; $0.createdUnixMs = now - Int64(i) * 60_000
                        $0.state = i < n ? (i % 3 == 2 ? .errored : .needsInput) : .idle
                        $0.question = i % 3 == 1
                        $0.summary = i >= n ? "Claude finished" : i % 3 == 2 ? "Claude hit an error" : i % 3 == 1 ? "Claude asks: Which branch?" : "Bash: npm test"
                    } }
                    if n > 0 { $0.grants = [.debugAutomation(pane: "pn_\(total - 1)")] } // an automation asked for, under the agents
                })
                let size = NSSize(width: 272, height: 900) // the sidebar's ideal width
                let host = NSHostingView(rootView: VStack { NeedsYouView(model: model); Spacer(minLength: 0) }
                    .frame(width: size.width, height: size.height).background(Color(nsColor: .windowBackgroundColor)))
                let window = NSWindow(contentRect: NSRect(origin: .zero, size: size), styleMask: [.titled], backing: .buffered, defer: false)
                window.isReleasedWhenClosed = false
                window.contentView = host
                window.orderFront(nil)
                for (name, appearance) in [("light", NSAppearance.Name.aqua), ("dark", .darkAqua)] {
                    window.appearance = NSAppearance(named: appearance)
                    host.layoutSubtreeIfNeeded()
                    host.displayIfNeeded()
                    RunLoop.main.run(until: Date().addingTimeInterval(1))
                    guard let rep = host.bitmapImageRepForCachingDisplay(in: host.bounds) else { continue }
                    host.cacheDisplay(in: host.bounds, to: rep)
                    try? rep.representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: "\(prefix)-needs-you-\(name).png"))
                }
                window.close()
            } }
        }
        // HMK_DEBUG_FOOTER=1 (with HMK_DEBUG_SNAPSHOT): the sidebar's footer
        // (Groups | Sessions and the computers) with 0, 1, 3 and 5 made-up
        // linked computers, at the sidebar's narrowest, ideal and widest, with
        // all shown and with one chosen, to <prefix>-footer-<light|dark>.png.
        if env["HMK_DEBUG_FOOTER"] != nil, let prefix = env["HMK_DEBUG_SNAPSHOT"] {
            DispatchQueue.main.asyncAfter(deadline: .now() + 1) { MainActor.assumeIsolated {
                let kinds = [("Studio", "studio"), ("MacBook", "laptop"), ("Server", "server"), ("Mini", "mini"), ("Tower", "tower")]
                // outOnly: the first linked one connects out only (its remote access off).
                @MainActor func model(_ n: Int, chosen: Bool, outOnly: Bool = false) -> AppModel {
                    let m = AppModel(socketPath: "/nonexistent", clientKind: "debug")
                    m.debugApply(.with {
                        $0.full = true
                        $0.computers = .with {
                            $0.list = [.with { $0.userID = "us_here"; $0.name = "This Mac"; $0.kind = "laptop"; $0.os = "macos"; $0.thisComputer = true; $0.online = true }]
                                + kinds.prefix(n).enumerated().map { i, k in .with {
                                    $0.userID = "us_\(i)"; $0.name = k.0; $0.kind = k.1; $0.os = k.1 == "server" ? "linux" : "macos"; $0.online = i != 2
                                    $0.outOnly = outOnly && i == 0
                                } }
                        }
                    })
                    // The filter is kept in defaults: chosen only while drawn.
                    m.computerFilter = chosen && n > 0 ? "us_0" : ""
                    return m
                }
                let saved = UserDefaults.standard.string(forKey: "computerFilter")
                defer { UserDefaults.standard.set(saved, forKey: "computerFilter") }
                var rows: [(String, AppModel, CGFloat)] = [0, 1, 3, 5].flatMap { n in
                    [false, true].filter { !$0 || n > 0 }.flatMap { chosen in
                        [CGFloat(220), 272, 380].map { w in ("\(n) linked\(chosen ? ", one chosen" : ""), \(Int(w))pt", model(n, chosen: chosen), w) }
                    }
                }
                for n in [1, 3] {
                    for chosen in [false, true] {
                        rows.append(("\(n) linked, Studio out only\(chosen ? ", chosen" : ""), 272pt", model(n, chosen: chosen, outOnly: true), 272))
                    }
                }
                let outOnly = model(1, chosen: true, outOnly: true)
                let content = VStack(alignment: .leading, spacing: 10) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text("Out only chosen: the sidebar, 272pt").font(.caption).foregroundStyle(.secondary)
                        OutOnlyNotice(model: outOnly, computer: outOnly.computer("us_0")!)
                            .frame(width: 272, height: 260)
                            .overlay(Rectangle().stroke(Color.red.opacity(0.5), lineWidth: 1))
                    }
                    ForEach(Array(rows.enumerated()), id: \.offset) { _, r in
                        VStack(alignment: .leading, spacing: 2) {
                            Text(r.0).font(.caption).foregroundStyle(.secondary)
                            HostFooter(model: r.1)
                                .frame(width: r.2)
                                .background(Color.primary.opacity(0.04))
                                .overlay(Rectangle().stroke(Color.red.opacity(0.5), lineWidth: 1))
                        }
                    }
                }
                .padding(12)
                .frame(width: 420, alignment: .leading)
                .background(Color(nsColor: .windowBackgroundColor))
                let host = NSHostingView(rootView: content)
                host.setFrameSize(host.fittingSize)
                let window = NSWindow(contentRect: NSRect(origin: .zero, size: host.fittingSize), styleMask: [.titled], backing: .buffered, defer: false)
                window.isReleasedWhenClosed = false
                window.contentView = host
                window.orderFront(nil)
                for (name, appearance) in [("light", NSAppearance.Name.aqua), ("dark", .darkAqua)] {
                    window.appearance = NSAppearance(named: appearance)
                    host.layoutSubtreeIfNeeded()
                    host.displayIfNeeded()
                    RunLoop.main.run(until: Date().addingTimeInterval(1))
                    guard let rep = host.bitmapImageRepForCachingDisplay(in: host.bounds) else { continue }
                    host.cacheDisplay(in: host.bounds, to: rep)
                    try? rep.representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: "\(prefix)-footer-\(name).png"))
                }
                window.close()
            } }
        }
        // HMK_DEBUG_ISLAND=1 (with HMK_DEBUG_SNAPSHOT): Hammock Island in a
        // window of its own, captured as it's drawn (RealityKit isn't in a
        // layer render) every half second, to <prefix>-island-NN.png; with
        // HMK_DEBUG_ISLAND_PLAY=1 it swings and drops coconuts by itself.
        // (HMK_DEBUG_ISLAND also opens it in Settings ▸ About.)
        if env["HMK_DEBUG_ISLAND"] != nil, let prefix = env["HMK_DEBUG_SNAPSHOT"] {
            Task { @MainActor in
                try? await Task.sleep(for: .seconds(1))
                let size = NSSize(width: 640, height: 400)
                let window = NSWindow(contentRect: NSRect(origin: NSPoint(x: 200, y: 200), size: size), styleMask: [.titled], backing: .buffered, defer: false)
                window.isReleasedWhenClosed = false
                window.contentView = NSHostingView(rootView: HammockIslandView(icon: NSApp.applicationIconImage.cgImage(forProposedRect: nil, context: nil, hints: nil)).frame(width: size.width, height: size.height))
                window.orderFrontRegardless()
                try? await Task.sleep(for: .seconds(1))
                for n in 0..<12 {
                    if let image = await grabWindow(window) {
                        try? NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:])?
                            .write(to: URL(fileURLWithPath: String(format: "%@-island-%02d.png", prefix, n)))
                    }
                    try? await Task.sleep(for: .milliseconds(500))
                }
                // Open a while longer, to capture from outside (screencapture -l)
                // when this copy has no Screen Recording permission.
                try? await Task.sleep(for: .seconds(30))
                window.close()
            }
        }
        // HMK_DEBUG_ACKNOWLEDGEMENTS=1, or a component's name, or chromium-credits:
        // the Acknowledgements window opened (on that one); with
        // HMK_DEBUG_SNAPSHOT also rendered to <prefix>-acknowledgements-<light|dark>.png.
        if let which = env["HMK_DEBUG_ACKNOWLEDGEMENTS"] {
            Task { @MainActor in
                try? await Task.sleep(for: .seconds(1))
                AcknowledgementsUI.shared.show()
                guard let prefix = env["HMK_DEBUG_SNAPSHOT"] else { return }
                render(AcknowledgementsView(initial: which == "1" ? nil : which), size: NSSize(width: 860, height: 600), to: "\(prefix)-acknowledgements")
            }
        }
        // HMK_DEBUG_SCHEDULES=list, edit or new: the Automations window
        // opened (editing the first automation, or a new one); with
        // HMK_DEBUG_SNAPSHOT also captured as drawn to
        // <prefix>-schedules-<light|dark>.png (ScreenCaptureKit, else a
        // snapshot of its content without the toolbar).
        if let which = env["HMK_DEBUG_SCHEDULES"] {
            Task { @MainActor in
                // Once the daemon's state (and its automations) is in.
                for _ in 0..<40 {
                    try? await Task.sleep(for: .milliseconds(100))
                    if AppModelRegistry.shared?.schedules.isEmpty == false { break }
                }
                guard let model = AppModelRegistry.shared else { return }
                if env["HMK_DEBUG_SCHEDULES_SAMPLE"] != nil {
                    let samples = ScheduleSamples.all()
                    model.showSampleSchedules(samples)
                    ScheduleUI.shared.selected = samples[0].id
                    TriggerEditorRow.debugWebhook = ScheduleSamples.webhook
                    model.showSampleSlack(ScheduleSamples.slack)
                }
                // HMK_DEBUG_SLACK=connect|connected: the Connect Slack sheet
                // over the window (connected: as it shows a made-up workspace).
                if let s = env["HMK_DEBUG_SLACK"] {
                    if s == "connected" { SlackConnectSheet.debugConnected = ScheduleSamples.slack }
                    Task { @MainActor in
                        try? await Task.sleep(for: .milliseconds(600))
                        SlackUI.shared.connect(on: "")
                    }
                    // The sheet on its own too: a capture of the window leaves its sheet out.
                    if let prefix = env["HMK_DEBUG_SNAPSHOT"] {
                        render(SlackConnectSheet(model: model, request: .init(computerID: "")).themeTint(),
                               size: NSSize(width: 500, height: s == "connected" ? 230 : 400), to: "\(prefix)-slack-connect")
                    }
                }
                if let id = env["HMK_DEBUG_SCHEDULES_SELECT"] { ScheduleUI.shared.selected = id }
                ScheduleUI.shared.openDebug(model)
                guard let window = ScheduleUI.shared.window else { return }
                let tall = env["HMK_DEBUG_SCHEDULES_HEIGHT"].flatMap(Double.init) ?? 740
                window.setContentSize(NSSize(width: 1040, height: tall))
                window.center()
                guard let prefix = env["HMK_DEBUG_SNAPSHOT"] else { return }
                await captureAutomations(window, prefix: prefix)
                // The list's rows on their own too: a snapshot draws the sidebar's List blank.
                render(VStack(alignment: .leading, spacing: 8) {
                    ForEach(model.sortedSchedules, id: \.id) { ScheduleListRow(model: model, schedule: $0) }
                    Spacer()
                }.padding(12), size: NSSize(width: 290, height: 420), to: "\(prefix)-schedules-list")
            }
        }
        // HMK_DEBUG_START_AGENT=1: the Start an Agent sheet opened on the
        // current Group; with HMK_DEBUG_SNAPSHOT also rendered on its own to
        // <prefix>-start-agent-<light|dark>.png. several: with made-up tasks,
        // drawn whole; failed: once one of them couldn't start.
        if let kind = env["HMK_DEBUG_START_AGENT"] {
            Task { @MainActor in
                // Once the daemon's state (and its Groups) is in.
                for _ in 0..<40 {
                    try? await Task.sleep(for: .milliseconds(100))
                    if AppModelRegistry.shared?.groups.isEmpty == false { break }
                }
                guard let model = AppModelRegistry.shared else { return }
                if kind == "several" || kind == "failed" { await sampleTasks(model.agentTasks, failing: kind == "failed") }
                AgentLauncher.shared.open(model)
                guard let prefix = env["HMK_DEBUG_SNAPSHOT"], let request = AgentLauncher.shared.request else { return }
                // Its Groups' pictures, fetched as the sheet shows them.
                try? await Task.sleep(for: .seconds(3))
                let height: CGFloat = model.agentTasks.isEmpty ? 600 : 1000
                await render(StartAgentSheet(model: model, request: request, height: height), size: NSSize(width: 520, height: height), to: "\(prefix)-start-agent",
                             after: .seconds(3)) // its folder, and whether that's in a repository
            }
        }
        // HMK_DEBUG_PAIRING=code|paired: the Pair a Phone sheet with a
        // made-up code (or the phone that has just paired), rendered to
        // <prefix>-pairing-<light|dark>.png.
        if let kind = env["HMK_DEBUG_PAIRING"], let prefix = env["HMK_DEBUG_SNAPSHOT"] {
            Task { @MainActor in
                try? await Task.sleep(for: .seconds(1))
                guard let model = AppModelRegistry.shared else { return }
                let code = Pairing.with {
                    $0.hostName = "Studio.local"
                    $0.addresses = ["100.64.0.2:7443"]
                    $0.certSha256 = String(repeating: "ab", count: 32)
                    $0.secret = Data(repeating: 7, count: 32)
                    $0.expiresUnixMs = Int64((Date().timeIntervalSince1970 + 588) * 1000)
                    $0.remoteEnabled = true
                }
                let phone = kind == "paired" ? Hammock_V1_Device.with { $0.name = "Sam's iPhone"; $0.platform = "ios" } : nil
                render(PairingSheet(model: model, sample: code, paired: phone).themeTint(), size: NSSize(width: 560, height: 420), to: "\(prefix)-pairing")
            }
        }
        // HMK_DEBUG_HERDR_IMPORT=1: File ▸ Import from herdr…'s sheet opened.
        if env["HMK_DEBUG_HERDR_IMPORT"] != nil {
            Task { @MainActor in
                try? await Task.sleep(for: .seconds(1))
                HerdrImportUI.shared.show()
            }
        }
        // HMK_DEBUG_OPEN_DIFF=1: the Open a Diff sheet beside the focused
        // pane; with HMK_DEBUG_SNAPSHOT also rendered on its own to
        // <prefix>-open-diff-<light|dark>.png.
        if env["HMK_DEBUG_OPEN_DIFF"] != nil {
            Task { @MainActor in
                for _ in 0..<40 {
                    try? await Task.sleep(for: .milliseconds(100))
                    if AppModelRegistry.shared?.selectedTab != nil { break }
                }
                guard let model = AppModelRegistry.shared, let pane = model.selectedTab?.focusedPaneID else { return }
                DiffLauncher.shared.split(model, pane, .horizontal)
                guard let prefix = env["HMK_DEBUG_SNAPSHOT"], let request = DiffLauncher.shared.request else { return }
                try? await Task.sleep(for: .seconds(3))
                render(OpenDiffSheet(model: model, request: request), size: NSSize(width: 520, height: 560), to: "\(prefix)-open-diff")
            }
        }
        // HMK_DEBUG_PROMPT=plain|other|preview|tasks|review|grant: the agent view's question
        // card with a made-up question (PromptCardSample; grant: Hammock's permission card), rendered to
        // <prefix>-prompt-<light|dark>.png.
        if let kind = env["HMK_DEBUG_PROMPT"], let prefix = env["HMK_DEBUG_SNAPSHOT"] {
            Task { @MainActor in
                try? await Task.sleep(for: .seconds(1))
                guard let model = AppModelRegistry.shared else { return }
                render(PromptCardSample(model: model, kind: kind), size: NSSize(width: 520, height: kind == "preview" ? 640 : kind == "tasks" ? 640 : 460), to: "\(prefix)-prompt")
            }
        }
        // HMK_DEBUG_SHELL_PROGRESS=1: a made-up background shell's view part
        // way through (ShellProgressSample), to <prefix>-shell-progress-<light|dark>.png.
        if env["HMK_DEBUG_SHELL_PROGRESS"] == "1", let prefix = env["HMK_DEBUG_SNAPSHOT"] {
            Task { @MainActor in
                try? await Task.sleep(for: .seconds(1))
                render(ShellProgressSample(), size: NSSize(width: 760, height: 340), to: "\(prefix)-shell-progress")
            }
        }
        // HMK_DEBUG_COMPOSER=<text>: the composer with <text> typed
        // (ComposerSample: start it with "!" for a shell command), to
        // <prefix>-composer-<light|dark>.png.
        // With HMK_DEBUG_DICTATION=1, being dictated: after a "|", not settled.
        // HMK_DEBUG_COMPOSER_WIDTH=<pt> renders it that wide (560 by default).
        if let typed = env["HMK_DEBUG_COMPOSER"], let prefix = env["HMK_DEBUG_SNAPSHOT"] {
            let width = env["HMK_DEBUG_COMPOSER_WIDTH"].flatMap(Double.init) ?? 560
            Task { @MainActor in
                try? await Task.sleep(for: .seconds(1))
                guard let model = AppModelRegistry.shared else { return }
                render(ComposerSample(model: model, text: typed, dictating: env["HMK_DEBUG_DICTATION"] == "1"),
                       size: NSSize(width: width, height: 700), to: "\(prefix)-composer")
            }
        }
        // HMK_DEBUG_COMPUTER_LOOK=symbols|emoji[:search]: the icon and colour
        // picker for this computer (the first linked one, if any), on that
        // tab, rendered to <prefix>-look-<light|dark>.png.
        if let which = env["HMK_DEBUG_COMPUTER_LOOK"], let prefix = env["HMK_DEBUG_SNAPSHOT"] {
            Task { @MainActor in
                for _ in 0..<40 {
                    try? await Task.sleep(for: .milliseconds(100))
                    if AppModelRegistry.shared?.computers.isEmpty == false { break }
                }
                guard let model = AppModelRegistry.shared, let c = model.linkedComputers.first ?? model.thisComputer else { return }
                let parts = which.split(separator: ":", maxSplits: 1).map(String.init)
                render(ComputerLookPicker(model: model, userID: c.userID, done: {}, kind: parts[0] == "emoji" ? .emoji : .symbols, query: parts.count > 1 ? parts[1] : ""),
                       size: NSSize(width: 400, height: 580), to: "\(prefix)-look")
            }
        }
        if let name = ProcessInfo.processInfo.environment["HMK_DEBUG_TAB"] {
            DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) {
                if let m = AppModelRegistry.shared, let t = m.orderedTabs.first(where: { $0.name == name || m.title(of: $0) == name }) {
                    m.selectedTabID = t.id
                    // HMK_DEBUG_ZOOM=N: zoom the tab's Nth pane (from 1).
                    if let n = ProcessInfo.processInfo.environment["HMK_DEBUG_ZOOM"].flatMap(Int.init) {
                        let ids = AppModel.paneIDs(t.layout)
                        if n >= 1, n <= ids.count { PaneZoom.shared.toggle(ids[n - 1], model: m) }
                    }
                }
            }
        }
        guard let prefix = ProcessInfo.processInfo.environment["HMK_DEBUG_SNAPSHOT"] else { return }
        let delay = Double(ProcessInfo.processInfo.environment["HMK_DEBUG_DELAY"] ?? "") ?? 4
        Task { @MainActor in
            try? await Task.sleep(for: .seconds(delay))
            guard let window = await window() else { return failed("HMK_DEBUG_SNAPSHOT: nothing rendered", noWindow, to: "\(prefix)-error.txt") }
            let width = Double(ProcessInfo.processInfo.environment["HMK_DEBUG_WINDOW_WIDTH"] ?? "") ?? 1280
            window.setContentSize(NSSize(width: width, height: 800))
            for (name, appearance) in [("light", NSAppearance.Name.aqua), ("dark", .darkAqua)] {
                NSApp.appearance = NSAppearance(named: appearance)
                window.displayIfNeeded()
                RunLoop.main.run(until: Date().addingTimeInterval(1))
                guard let view = window.contentView?.superview ?? window.contentView else { continue }
                view.wantsLayer = true
                guard let layer = view.layer else { continue }
                let scale = window.backingScaleFactor
                let size = view.bounds.size
                guard let ctx = CGContext(data: nil, width: Int(size.width * scale), height: Int(size.height * scale), bitsPerComponent: 8, bytesPerRow: 0,
                                          space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { continue }
                ctx.scaleBy(x: scale, y: scale)
                if !view.isFlipped { } 
                // Panes Metal draws show their CoreGraphics drawing instead
                // while the layers render: a layer render can't see Metal.
                var panes: [TerminalNSView] = []
                @MainActor func find(_ v: NSView) {
                    if let t = v as? TerminalNSView, t.metal != nil, !t.isHiddenOrHasHiddenAncestor { panes.append(t) }
                    v.subviews.forEach(find)
                }
                find(view)
                panes.forEach { $0.beginSnapshot(scale: scale) }
                layer.render(in: ctx)
                panes.forEach { $0.endSnapshot() }
                // The same through AppKit's drawing, which gets the sidebar's
                // list (inside its glass) that the layer render leaves out.
                if ProcessInfo.processInfo.environment["HMK_DEBUG_CACHED"] == "1", let rep = view.bitmapImageRepForCachingDisplay(in: view.bounds) {
                    view.cacheDisplay(in: view.bounds, to: rep)
                    try? rep.representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: "\(prefix)-cached-\(name).png"))
                }
                guard let image = ctx.makeImage() else { continue }
                let rep = NSBitmapImageRep(cgImage: image)
                try? rep.representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: "\(prefix)-\(name).png"))
            }
            NSApp.appearance = nil
            // HMK_DEBUG_CAPTURE=1: the window as it's really drawn (glass,
            // the sidebar, live layers), captured by the app itself with its
            // own Screen Recording permission, to <prefix>-window-<light|dark>.png.
            // HMK_DEBUG_CAPTURE_ZOOM=N then zooms the tab's Nth pane (and
            // back) and captures frames as it animates, <prefix>-zoom-NN.png;
            // HMK_DEBUG_CAPTURE_SPLIT=N splits it right (down, with
            // HMK_DEBUG_CAPTURE_SPLIT_DOWN=1) and closes the new pane,
            // to <prefix>-split-NN.png.
            if ProcessInfo.processInfo.environment["HMK_DEBUG_CAPTURE"] == "1" {
                Task { @MainActor in await captureWindow(window, prefix: prefix) }
            }
            var lines: [String] = []
            @MainActor func walk(_ v: NSView, _ depth: Int) {
                let r = v.convert(v.bounds, to: nil)
                if let b = v as? BrowserPaneNSView {
                    lines.append(String(repeating: "  ", count: depth) + "BrowserPaneNSView \(Int(r.minX)),\(Int(r.minY)) \(Int(r.width))x\(Int(r.height)) \(b.debugDescription)")
                }
                // The window's frame around the panes: split columns, divider, titlebar.
                let cls = "\(type(of: v))"
                if v is NSSplitView || v.superview is NSSplitView || cls.contains("Titlebar") || cls.contains("Toolbar") {
                    let extra = (v as? NSSplitView).map { " divider=\($0.dividerThickness)" } ?? ""
                    lines.append(String(repeating: "  ", count: depth) + "\(cls) x=\(r.minX) w=\(r.width) y=\(r.minY) h=\(r.height)\(extra)")
                }
                if let g = v as? NSGlassEffectView {
                    // Its private state too, to match ColumnGlass to the sidebar's.
                    let state = ["_variant", "_subvariant", "_subduedState", "_scrimState", "_contentLensing", "_adaptiveAppearance", "_tintOpacityReduced",
                                 "_groupIdentifier", "_backdropGroupName", "tintColor"]
                        .filter { g.responds(to: NSSelectorFromString($0)) }
                        .map { "\($0)=\(g.value(forKey: $0).map { "\($0)" } ?? "nil")" }.joined(separator: " ")
                    lines.append(String(repeating: "  ", count: depth) + "\(cls) x=\(r.minX) w=\(r.width) y=\(r.minY) h=\(r.height) style=\(g.style.rawValue) radius=\(g.cornerRadius) key=\(window.isKeyWindow) \(state)")
                }
                // The glass: which material where, blending with what.
                if let e = v as? NSVisualEffectView {
                    lines.append(String(repeating: "  ", count: depth) + "\(cls) x=\(r.minX) w=\(r.width) y=\(r.minY) h=\(r.height) material=\(e.material.rawValue) blending=\(e.blendingMode == .behindWindow ? "behind" : "within") hidden=\(e.isHidden) alpha=\(e.alphaValue)")
                }
                if v is TerminalNSView || depth < 3 {
                    let renderer = (v as? TerminalNSView).map { $0.metal == nil ? " renderer=coretext" : " renderer=metal" } ?? ""
                    lines.append(String(repeating: "  ", count: depth) + "\(type(of: v)) \(Int(r.minX)),\(Int(r.minY)) \(Int(r.width))x\(Int(r.height)) hidden=\(v.isHidden)\(renderer)")
                    if let t = v as? TerminalNSView, let s = t.session { lines.append(s.engine.text().split(separator: "\n").suffix(4).joined(separator: "\n")) }
                }
                v.subviews.forEach { walk($0, depth + 1) }
            }
            if let root = window.contentView?.superview ?? window.contentView { walk(root, 0) }
            // What a click in the toolbar's empty middle lands on, and whether
            // it drags the window from there.
            if let frame = window.contentView?.superview {
                for x in [frame.bounds.midX, frame.bounds.maxX - 300] {
                    let p = NSPoint(x: x, y: frame.bounds.maxY - 20)
                    let hit = frame.hitTest(p)
                    lines.append("toolbar click at \(p): \(hit.map { "\(type(of: $0))" } ?? "nil") movesWindow=\(hit?.mouseDownCanMoveWindow ?? false)")
                }
            }
            try? lines.joined(separator: "\n").write(toFile: prefix + "-views.txt", atomically: true, encoding: .utf8)
        }
    }
}

extension DebugSnapshot {
    /// Start an Agent's made-up tasks; failing: the second couldn't start.
    @MainActor private static func sampleTasks(_ tasks: AgentTaskList, failing: Bool) async {
        tasks.begin(message: "Fix the login redirect", branch: nil)
        tasks.add()
        for (item, message) in zip(tasks.items.dropFirst(), ["Add a dark theme to Settings", "Speed up the search index"]) {
            tasks.setMessage(message, of: item.id)
        }
        guard failing else { return }
        await tasks.start(worktrees: true) { task in
            task.message.contains("dark") ? .failure(.init("“add-dark-theme-to-settings” is already checked out")) : .success(())
        }
    }

    /// Renders a view in a window of its own, light then dark, to <path>-<light|dark>.png.
    @MainActor static func render(_ view: some View, size: NSSize, to path: String) {
        draw(renderWindow(view, size: size), to: path)
    }

    /// render, for a view that asks the daemon for what it shows: drawn after a while.
    @MainActor static func render(_ view: some View, size: NSSize, to path: String, after wait: Duration) async {
        let window = renderWindow(view, size: size)
        try? await Task.sleep(for: wait)
        draw(window, to: path)
    }

    @MainActor private static func renderWindow(_ view: some View, size: NSSize) -> NSWindow {
        // A sheet's own background (a hosting view alone paints none).
        let host = NSHostingView(rootView: view.frame(width: size.width, height: size.height).background(Color(nsColor: .windowBackgroundColor)))
        let window = NSWindow(contentRect: NSRect(origin: .zero, size: size), styleMask: [.titled], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false // ARC owns it; AppKit releasing it too crashes
        window.contentView = host
        window.orderFront(nil)
        return window
    }

    @MainActor private static func draw(_ window: NSWindow, to path: String) {
        guard let host = window.contentView else { return }
        for (name, appearance) in [("light", NSAppearance.Name.aqua), ("dark", .darkAqua)] {
            window.appearance = NSAppearance(named: appearance)
            host.layoutSubtreeIfNeeded()
            host.displayIfNeeded()
            RunLoop.main.run(until: Date().addingTimeInterval(1))
            guard let rep = host.bitmapImageRepForCachingDisplay(in: host.bounds) else { continue }
            host.cacheDisplay(in: host.bounds, to: rep)
            try? rep.representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: "\(path)-\(name).png"))
        }
        window.close()
    }

    /// Dev aid: with HMK_DEBUG_KEYS=1, types a few synthetic key
    /// events into the first terminal view (x, ⌥3, ⌃C) to exercise input.
    @MainActor static func typeIfRequested() {
        guard ProcessInfo.processInfo.environment["HMK_DEBUG_KEYS"] == "1" else { return }
        DispatchQueue.main.asyncAfter(deadline: .now() + 3) {
            guard let window = NSApp.windows.first(where: { $0.isVisible }),
                  let view = findTerminal(window.contentView) else { return }
            window.makeKeyAndOrderFront(nil)
            window.makeFirstResponder(view)
            let keys: [(String, String, UInt16, NSEvent.ModifierFlags)] = [
                ("e", "e", 0x0E, []), ("c", "c", 0x08, []), ("h", "h", 0x04, []), ("o", "o", 0x1F, []), (" ", " ", 0x31, []),
                ("x", "x", 0x07, []), ("£", "3", 0x14, .option), ("\r", "\r", 0x24, []),
            ]
            for (chars, raw, code, mods) in keys {
                if let ev = NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: mods, timestamp: 0, windowNumber: window.windowNumber,
                                             context: nil, characters: chars, charactersIgnoringModifiers: raw, isARepeat: false, keyCode: code) {
                    view.keyDown(with: ev)
                }
            }
        }
    }

    @MainActor private static func findTerminal(_ v: NSView?) -> TerminalNSView? {
        guard let v else { return nil }
        if let t = v as? TerminalNSView { return t }
        for s in v.subviews { if let t = findTerminal(s) { return t } }
        return nil
    }

    /// One window as it's drawn on screen, with the app's own Screen Recording permission.
    @MainActor static func grabWindow(_ window: NSWindow) async -> CGImage? {
        guard let content = try? await SCShareableContent.excludingDesktopWindows(false, onScreenWindowsOnly: true),
              let w = content.windows.first(where: { $0.windowID == CGWindowID(window.windowNumber) }) else { return nil }
        let config = SCStreamConfiguration()
        config.width = Int(w.frame.width * window.backingScaleFactor)
        config.height = Int(w.frame.height * window.backingScaleFactor)
        config.showsCursor = false
        return try? await SCScreenshotManager.captureImage(contentFilter: SCContentFilter(desktopIndependentWindow: w), configuration: config)
    }

    /// Why a capture can't work now, or nil: said up front rather than writing nothing, so whoever asked
    /// (often an agent) stops and asks the person instead of retrying or working blind.
    private static func captureBlocker() -> String? {
        if let screen = screenBlocker() { return screen }
        if !CGPreflightScreenCaptureAccess() {
            return "this app hasn't Screen Recording permission (System Settings ▸ Privacy & Security ▸ Screen & System Audio Recording)"
        }
        return nil
    }

    private static func screenBlocker() -> String? {
        if let session = CGSessionCopyCurrentDictionary() as? [String: Any],
           (session["CGSSessionScreenIsLocked"] as? Bool) == true {
            return "the screen is locked: unlock it and try again"
        }
        if CGDisplayIsAsleep(CGMainDisplayID()) != 0 {
            return "the display is asleep: wake it (caffeinate -u -t 2) and try again"
        }
        return nil
    }

    private static func captureFailed(_ reason: String, prefix: String) {
        failed("HMK_DEBUG_CAPTURE: can't capture", reason, to: "\(prefix)-capture-error.txt")
    }

    private static func failed(_ what: String, _ reason: String, to path: String) {
        FileHandle.standardError.write(Data("\(what): \(reason)\n".utf8))
        try? "\(reason)\n".write(toFile: path, atomically: true, encoding: .utf8)
    }

    /// The Automations window, light and dark, as drawn (HMK_DEBUG_SCHEDULES).
    @MainActor private static func captureAutomations(_ window: NSWindow, prefix: String) async {
        let blocker = captureBlocker()
        if let blocker { captureFailed(blocker, prefix: prefix) }
        for (name, appearance) in [("light", NSAppearance.Name.aqua), ("dark", .darkAqua)] {
            window.appearance = NSAppearance(named: appearance)
            window.makeKeyAndOrderFront(nil)
            try? await Task.sleep(for: .seconds(1.5))
            let path = "\(prefix)-schedules-\(name).png"
            if blocker == nil, let image = await grabWindow(window) {
                try? NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: path))
            } else if let view = window.contentView, let rep = view.bitmapImageRepForCachingDisplay(in: view.bounds) {
                view.cacheDisplay(in: view.bounds, to: rep)
                try? rep.representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: path))
            }
        }
        window.appearance = nil
    }

    @MainActor private static func captureWindow(_ window: NSWindow, prefix: String) async {
        if let reason = captureBlocker() {
            captureFailed(reason, prefix: prefix)
            return
        }
        func grab() async -> CGImage? {
            guard let content = try? await SCShareableContent.excludingDesktopWindows(false, onScreenWindowsOnly: true),
                  let w = content.windows.first(where: { $0.windowID == CGWindowID(window.windowNumber) }) else { return nil }
            let config = SCStreamConfiguration()
            config.width = Int(w.frame.width * window.backingScaleFactor)
            config.height = Int(w.frame.height * window.backingScaleFactor)
            config.showsCursor = false
            return try? await SCScreenshotManager.captureImage(contentFilter: SCContentFilter(desktopIndependentWindow: w), configuration: config)
        }
        func write(_ image: CGImage?, _ name: String) {
            guard let image else { return }
            try? NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: "\(prefix)-\(name).png"))
        }
        let env = ProcessInfo.processInfo.environment
        for (name, appearance) in [("light", NSAppearance.Name.aqua), ("dark", .darkAqua)] {
            NSApp.appearance = NSAppearance(named: appearance)
            try? await Task.sleep(for: .seconds(1))
            let image = await grab()
            if image == nil {
                captureFailed("ScreenCaptureKit gave no image of the window (off screen, or on another Space?)", prefix: prefix)
            }
            write(image, "window-\(name)")
        }
        // Filmed in dark, as the window was left, or light.
        if env["HMK_DEBUG_CAPTURE_LIGHT"] != nil { NSApp.appearance = NSAppearance(named: .aqua) }
        if let n = env["HMK_DEBUG_CAPTURE_SPLIT"].flatMap(Int.init), let m = AppModelRegistry.shared,
           let tab = m.selectedTabID.flatMap({ m.tabs[$0] }) {
            let ids = AppModel.paneIDs(tab.layout)
            guard n >= 1, n <= ids.count else { return }
            var frame = 0
            func film() async {
                let start = Date()
                while Date().timeIntervalSince(start) < PaneMotion.duration + 1 {
                    write(await grab(), String(format: "split-%02d", frame))
                    frame += 1
                }
            }
            let down = env["HMK_DEBUG_CAPTURE_SPLIT_DOWN"] != nil
            guard let new = await m.split(ids[n - 1], direction: down ? .vertical : .horizontal) else { return }
            await film()
            Task { await m.closePane(new) } // filmed from before the daemon answers
            await film()
            return
        }
        if let n = env["HMK_DEBUG_CAPTURE_FLOAT"].flatMap(Int.init), let m = AppModelRegistry.shared,
           let tab = m.selectedTabID.flatMap({ m.tabs[$0] }) {
            let ids = AppModel.paneIDs(tab.layout)
            guard n >= 1, n <= ids.count else { return }
            var frame = 0
            func film() async {
                let start = Date()
                while Date().timeIntervalSince(start) < PaneMotion.duration + 1 {
                    write(await grab(), String(format: "float-%02d", frame))
                    frame += 1
                }
            }
            FloatMotion.shared.float(m, ids[n - 1])
            await film()
            FloatMotion.shared.dock(m, ids[n - 1])
            await film()
            return
        }
        guard let n = env["HMK_DEBUG_CAPTURE_ZOOM"].flatMap(Int.init), let m = AppModelRegistry.shared,
              let tab = m.selectedTabID.flatMap({ m.tabs[$0] }) else { return }
        let ids = AppModel.paneIDs(tab.layout)
        guard n >= 1, n <= ids.count else { return }
        var frame = 0
        for target in [ids[n - 1], ids[n - 1]] { // zoom, then unzoom
            PaneZoom.shared.toggle(target, model: m)
            let start = Date()
            while Date().timeIntervalSince(start) < PaneMotion.duration + 1.2 {
                write(await grab(), String(format: "zoom-%02d", frame))
                frame += 1
            }
        }
    }
}
