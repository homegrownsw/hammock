import HammockKit
import SwiftUI

// Real devices (Device panes) away from their panes: Settings ▸ Your Devices'
// list of them, with whether agents can ask to use each, and the menu bar's
// and palette's devices an agent is using now.

/// A device the daemon lists (device_list): an iPhone or iPad paired with
/// this Mac, or an Android device it sees.
struct RealDevice: Decodable, Identifiable, Hashable {
    /// "ios:UDID", "adb:SERIAL".
    let id: String
    /// Its UDID or serial: what the config file's device-agents lists.
    let udid: String
    let name: String
    let model: String?
    let platform: String?
    let connected: Bool?
    let connection: String?
    let paneID: String?
    let usedBy: String?
    /// When the agent's use ends (ms since 1970).
    let untilMs: Int64?

    enum CodingKeys: String, CodingKey {
        case id, udid, name, model, platform, connected, connection
        case paneID = "pane_id", usedBy = "used_by", untilMs = "until_ms"
    }

    /// How the config file's device-agents names it: an iPhone by its bare
    /// UDID, an Android device by its full id ("adb:SERIAL").
    var agentsEntry: String { id.hasPrefix("adb:") ? id : udid }

    var symbol: String { platform == "tvOS" ? "appletv" : platform?.lowercased().contains("ipad") == true || model?.contains("iPad") == true ? "ipad" : id.hasPrefix("adb:") ? "candybarphone" : "iphone" }
}

enum DevicesInUse {
    /// The Device panes an agent is using now, by name.
    @MainActor static func panes(_ model: AppModel) -> [Pane] {
        model.panes.values.filter { $0.devicePhysical && $0.hasDeviceDriver }
            .sorted { ($0.title, $0.id) < ($1.title, $1.id) }
    }

    static func name(_ p: Pane) -> String { p.title.isEmpty ? "Device" : p.title }

    /// "iPhone — used by Claude in Web ▸ api (12 min left)".
    static func title(_ p: Pane, now: Date) -> String {
        "\(name(p)) — used by \(p.deviceDriver.who) (\(p.deviceDriver.timeLeft(now: now)))"
    }

    @MainActor static func show(_ model: AppModel, _ paneID: String) {
        NSApp.activate()
        model.reveal(paneID: paneID)
    }
}

/// Ticks while the app runs, so the menu bar's "N min left" keeps up (menus
/// rebuild when what they read changes).
@MainActor @Observable
final class DeviceUseClock {
    static let shared = DeviceUseClock()
    private(set) var now = Date()

    private init() {
        let t = Timer(timeInterval: 30, repeats: true) { _ in
            MainActor.assumeIsolated { DeviceUseClock.shared.now = Date() }
        }
        RunLoop.main.add(t, forMode: .common)
    }
}

/// The Window menu's devices in use: each shows its pane, or ends the
/// agent's use. Nothing while no agent uses one.
struct DevicesInUseMenu: View {
    let model: AppModel

    var body: some View {
        let panes = DevicesInUse.panes(model)
        if !panes.isEmpty {
            let now = DeviceUseClock.shared.now
            Section("Devices in Use") {
                ForEach(panes, id: \.id) { p in
                    Menu(DevicesInUse.title(p, now: now)) {
                        Button("Show \(DevicesInUse.name(p))") { DevicesInUse.show(model, p.id) }
                        Button("End") { DeviceAccess.end(model, p.id) }
                    }
                }
            }
            Divider()
        }
    }
}

/// Settings ▸ Your Devices: the real devices this Mac sees, each with whether
/// agents can ask to use it, and the agent using it now, with End.
struct DeviceAgentsSection: View {
    let model: AppModel
    @State private var devices: [RealDevice] = []
    @State private var loaded = false

    var body: some View {
        Section("Agents Can Ask to Use") {
            if devices.isEmpty {
                Text(loaded ? "No devices" : "Looking for devices…").foregroundStyle(.secondary)
                    .settingAnchor("devices.deviceagents")
            }
            ForEach(Array(devices.enumerated()), id: \.element.id) { i, d in
                if i == 0 {
                    row(d).settingAnchor("devices.deviceagents")
                } else {
                    row(d)
                }
            }
        }
        .task {
            // Listing asks Xcode's devicectl: every 10 s while this shows.
            while !Task.isCancelled {
                if let json = await model.realDevicesJSON() {
                    devices = (try? JSONDecoder().decode([RealDevice].self, from: json)) ?? devices
                    loaded = true
                }
                try? await Task.sleep(for: .seconds(10))
            }
        }
    }

    private func row(_ d: RealDevice) -> some View {
        HStack(alignment: .center, spacing: 10) {
            Image(systemName: d.symbol).frame(width: 18)
            VStack(alignment: .leading, spacing: 2) {
                Text(d.name)
                Text(details(d)).font(.caption).foregroundStyle(.secondary)
                if let use = use(d) {
                    TimelineView(.periodic(from: .now, by: 30)) { ctx in
                        Text(use(ctx.date)).font(.caption).foregroundStyle(Color.themeAccent)
                    }
                }
            }
            Spacer()
            if let paneID = d.paneID, use(d) != nil {
                Button("End") {
                    DeviceAccess.end(model, paneID)
                    Task {
                        try? await Task.sleep(for: .milliseconds(300))
                        await reload()
                    }
                }
                .controlSize(.small)
            }
            Toggle("Agents can ask to use \(d.name)", isOn: Binding(
                get: { AppConfig.shared.deviceAgents.contains(d.agentsEntry) },
                set: { AppConfig.shared.setDeviceAgents(d.agentsEntry, $0) }
            ))
            .labelsHidden()
            .toggleStyle(.switch)
        }
    }

    private func reload() async {
        if let json = await model.realDevicesJSON(), let list = try? JSONDecoder().decode([RealDevice].self, from: json) {
            devices = list
        }
    }

    /// "iPhone 16 Pro · USB", "Pixel 9 · Not connected".
    private func details(_ d: RealDevice) -> String {
        let how = d.connected == true ? (d.connection?.isEmpty == false ? d.connection! : "Connected") : "Not connected"
        return [d.model ?? "", how].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    /// "Used by <who> until 3:04 PM (12 min left)": from its pane, kept
    /// current, else as the list said.
    private func use(_ d: RealDevice) -> ((Date) -> String)? {
        if let id = d.paneID, let p = model.panes[id], p.hasDeviceDriver {
            let dr = p.deviceDriver
            let until = Date(timeIntervalSince1970: Double(dr.expiresUnixMs) / 1000)
            return { now in "Used by \(dr.who) until \(until.formatted(date: .omitted, time: .shortened)) (\(dr.timeLeft(now: now)))" }
        }
        guard let who = d.usedBy, !who.isEmpty else { return nil }
        let until = d.untilMs.map { " until \(Date(timeIntervalSince1970: Double($0) / 1000).formatted(date: .omitted, time: .shortened))" } ?? ""
        return { _ in "Used by \(who)\(until)" }
    }
}
