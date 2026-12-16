import HammockKit
import SwiftUI

// A Device pane's own parts (a real iPhone or iPad in a simulator pane:
// internal/daemon/device.go): setting up Hammock Helper, which touches and
// types on it; the agent using it, and until when; whether agents may ask.

enum DeviceAccess {
    /// Turns "Agents Can Ask to Use This Device" on or off.
    static func setAgents(_ model: AppModel, _ paneID: String, _ on: Bool) {
        Task { _ = await model.simulatorCall(paneID, "agents", ["on": on]) }
    }

    /// Ends the agent's use of the device now.
    static func end(_ model: AppModel, _ paneID: String) {
        Task { _ = await model.simulatorCall(paneID, "end_grant") }
    }
}

/// Under a Device pane's header while an agent uses the device: who, how
/// long it has left, and End.
struct DeviceDriverBar: View {
    let model: AppModel
    let paneID: String
    let driver: Hammock_V1_DeviceDriver

    var body: some View {
        TimelineView(CountdownSchedule(end: Date(timeIntervalSince1970: Double(driver.expiresUnixMs) / 1000))) { ctx in
            HStack(spacing: 8) {
                Image(systemName: "sparkles").foregroundStyle(Color.themeAccent)
                Text("\(driver.who) is using this device")
                    .lineLimit(1).truncationMode(.middle)
                Text(Self.left(until: driver.expiresUnixMs, now: ctx.date))
                    .monospacedDigit().foregroundStyle(.secondary)
                Spacer(minLength: 4)
                Button("End") { DeviceAccess.end(model, paneID) }
                    .controlSize(.small)
                    .tooltip("Stop the agent using this device (it asks you again if it wants it back)")
            }
            .font(.caption)
            .padding(.horizontal, 15)
            .frame(height: 26)
            .background(Color.themeAccent.opacity(0.1))
        }
    }

    /// "12 min left", "45 s left".
    static func left(until ms: Int64, now: Date) -> String {
        let s = max(0, Int(Date(timeIntervalSince1970: Double(ms) / 1000).timeIntervalSince(now)))
        if s >= 3600 { return "\(s / 3600) h \(s % 3600 / 60) min left" }
        if s >= 60 { return "\((s + 59) / 60) min left" }
        return "\(s) s left"
    }
}

/// When `DeviceDriverBar.left` changes: each minute until the last one,
/// then each second, until `end`.
struct CountdownSchedule: TimelineSchedule {
    let end: Date

    func entries(from startDate: Date, mode: TimelineScheduleMode) -> Entries {
        Entries(upcoming: startDate, end: end)
    }

    struct Entries: Sequence, IteratorProtocol {
        var upcoming: Date?
        let end: Date

        mutating func next() -> Date? {
            guard let date = upcoming else { return nil }
            upcoming = CountdownSchedule.following(date, end: end)
            return date
        }
    }

    /// The first moment after `date` the text shows something new: just past
    /// the next whole minute (whole second, in the last minute) before `end`;
    /// nil once it's reached.
    static func following(_ date: Date, end: Date) -> Date? {
        let left = end.timeIntervalSince(date)
        guard left > 0 else { return nil }
        let step: TimeInterval = left > 60 ? 60 : 1
        let n = (left / step).rounded(.up) - 1
        return end.addingTimeInterval(-step * n + 0.001)
    }
}

/// Over a Device pane's screen while there's something to do or wait for:
/// connecting it, choosing a team, Hammock Helper building or starting.
struct DeviceSetupCard: View {
    let model: AppModel
    let paneID: String
    let pane: Pane

    /// Whether there's a card to show (else the screen shows as it is).
    static func shows(_ p: Pane) -> Bool {
        if p.hasDeviceSetup { return ["team", "building", "starting", "automation", "error"].contains(p.deviceSetup.step) }
        return !p.deviceNote.isEmpty
    }

    /// A word in the header: what it's doing.
    static func status(_ p: Pane?) -> String? {
        guard let p else { return nil }
        if p.hasDeviceSetup {
            switch p.deviceSetup.step {
            case "building": return "Setting up Hammock Helper…"
            case "starting": return "Starting Hammock Helper…"
            case "automation": return "Waiting for you on the device"
            case "team", "error": return "Needs setting up"
            default: break
            }
        }
        if !p.deviceNote.isEmpty || !p.deviceBooted { return "Not connected" }
        return nil
    }

    private var name: String { pane.title.isEmpty ? "this device" : pane.title }

    var body: some View {
        let s = pane.deviceSetup
        if !pane.hasDeviceSetup {
            Image(systemName: "iphone.slash").font(.system(size: 26)).foregroundStyle(.secondary)
            Text(pane.deviceNote).font(.headline).multilineTextAlignment(.center).frame(maxWidth: 320)
        } else {
            switch s.step {
            case "team":
                Image(systemName: "person.badge.key").font(.system(size: 26)).foregroundStyle(.secondary)
                if s.teams.isEmpty {
                    Text("Sign in to Xcode").font(.headline)
                    Text("To control \(name), Hammock installs a helper app on it, signed with an Apple developer certificate. Sign in to Xcode with your Apple Account (Xcode ▸ Settings ▸ Accounts; a free account works), then try again.")
                        .multilineTextAlignment(.center).foregroundStyle(.secondary).frame(maxWidth: 340)
                    Button("Try Again") { retry() }.buttonStyle(.borderedProminent)
                } else {
                    Text("Set Up Hammock Helper").font(.headline)
                    Text("To control \(name), Hammock installs a helper app on it, signed with your Apple developer certificate. Choose the team to sign it with.")
                        .multilineTextAlignment(.center).foregroundStyle(.secondary).frame(maxWidth: 340)
                    ForEach(s.teams, id: \.id) { t in
                        Button(t.name.isEmpty ? t.id : t.name) {
                            Task { _ = await model.simulatorCall(paneID, "setup_team", ["team": t.id]) }
                        }
                        .buttonStyle(.bordered)
                    }
                }
            case "building":
                ProgressView().controlSize(.regular)
                Text("Building Hammock Helper…").font(.headline)
                Text("Xcode is building the helper app and signing it for \(name). The first time takes a minute or two.")
                    .multilineTextAlignment(.center).foregroundStyle(.secondary).frame(maxWidth: 340)
            case "starting":
                ProgressView().controlSize(.regular)
                Text("Starting Hammock Helper on \(name)…").font(.headline)
                Text("Keep \(name) unlocked. It may ask for its passcode to allow UI Automation.")
                    .multilineTextAlignment(.center).foregroundStyle(.secondary).frame(maxWidth: 340)
            case "automation":
                Image(systemName: "lock.iphone").font(.system(size: 26)).foregroundStyle(.secondary)
                Text(s.detail).font(.headline).multilineTextAlignment(.center).frame(maxWidth: 320)
            default: // error
                Image(systemName: "exclamationmark.triangle").font(.system(size: 26)).foregroundStyle(.secondary)
                Text("Hammock Helper couldn't start").font(.headline)
                Text(s.detail).multilineTextAlignment(.center).foregroundStyle(.secondary).frame(maxWidth: 360).textSelection(.enabled)
                Button("Try Again") { retry() }.buttonStyle(.borderedProminent)
            }
        }
    }

    private func retry() {
        Task { _ = await model.simulatorCall(paneID, "setup_retry") }
    }
}
