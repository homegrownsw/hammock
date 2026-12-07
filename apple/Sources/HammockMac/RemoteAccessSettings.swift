import HammockKit
import SwiftUI

/// Settings ▸ Remote Access: whether your phones, linked computers and
/// guests can reach this Mac, the networks it listens on (Tailscale, a local
/// network, a VPN) and the extra addresses it gives out, and Screen Sharing.
struct RemoteAccessSettings: View {
    let model: AppModel
    @State private var remote = false
    @State private var status = Hammock_V1_Devices()
    @State private var error: String?
    @State private var gate = NetworkGate()
    /// Turning remote access off while computers are linked: asked first.
    @State private var confirmOff = false
    @State private var pairing = false
    private let sample: Bool

    /// sample: what to show without asking the daemon (debug snapshots).
    init(model: AppModel, sample: Hammock_V1_Devices? = nil) {
        self.model = model
        self.sample = sample != nil
        if let sample {
            _status = State(initialValue: sample)
            _remote = State(initialValue: sample.remoteEnabled)
        }
    }

    /// The computers linked with this one, by name: those that take
    /// connections (they'd lose this Mac's Groups), or that connect out only
    /// themselves (the link goes quiet both ways).
    private func linkedNames(outOnly: Bool) -> [String] {
        model.linkedComputers.filter { !$0.needsLinking && $0.outOnly == outOnly }.map(\.name)
    }

    private var confirmOffTitle: String {
        let names = linkedNames(outOnly: false)
        return names.isEmpty ? "Turn off remote access?" : names.formatted(.list(type: .and)) + " will no longer see this Mac's Groups."
    }

    private var confirmOffMessage: String {
        var s = linkedNames(outOnly: false).isEmpty ? "" : "This Mac will still see theirs. "
        let quiet = linkedNames(outOnly: true)
        if !quiet.isEmpty {
            s += quiet.formatted(.list(type: .and)) + " connect\(quiet.count == 1 ? "s" : "") out only too, so neither side reaches the other until one turns remote access on. "
        }
        return s + "Paired devices can't connect, and aren't notified."
    }

    var body: some View {
        Form {
            SettingsPaneHeader(tab: .remoteAccess)
            Section {
                Toggle("Allow paired devices to connect remotely", isOn: $remote)
                    .settingAnchor("devices.remote")
                    // It can't come on without this Mac's identity and certificate.
                    .disabled(!remote && !status.remoteUnavailable.isEmpty)
                    .onChange(of: remote) { _, on in changed(on) }
                // Why it can't be on: this Mac's identity or certificate can't be read.
                if !status.remoteUnavailable.isEmpty {
                    VStack(alignment: .leading, spacing: 4) {
                        Label(status.remoteUnavailable, systemImage: "exclamationmark.triangle.fill")
                            .foregroundStyle(.red)
                        Link("How to Fix This", destination: HammockLinks.damagedIdentity)
                    }
                    .font(.callout)
                }
                // Why it didn't turn on, by the switch.
                if let error, error != status.remoteUnavailable {
                    Label(error, systemImage: "exclamationmark.triangle.fill")
                        .font(.callout)
                        .foregroundStyle(.red)
                }
                if !remote, model.hasLinkedComputers {
                    Text("Linked computers can't see this Mac's Groups.")
                        .font(.callout)
                        .foregroundStyle(.secondary)
                }
                // The next step once it's on: a device to connect with.
                HStack {
                    Spacer()
                    AddDeviceMenu(pairing: $pairing)
                }
                .settingAnchor("remote.add")
            } header: {
                Text("Remote Access")
            }
            // Its own headings: the networks, then extra addresses.
            Section {
                RemoteNetworksSettings(model: model, status: status) { await reload() }
                if let warning = networkWarning {
                    Label(warning, systemImage: "exclamationmark.triangle.fill")
                        .font(.callout)
                        .foregroundStyle(.orange)
                }
            }
            ScreenSharingSection(model: model)
        }
        .formStyle(.grouped)
        .settingsScrollTarget()
        .networkGate(gate, model: model)
        .sheet(isPresented: $pairing, onDismiss: { Task { remote = model.remoteEnabled; await reload() } }) {
            PairingSheet(model: model)
        }
        .alert(confirmOffTitle, isPresented: $confirmOff) {
            Button("Turn Off") {
                Task {
                    do {
                        try await model.setRemoteAccess(false)
                        remote = false
                        error = nil
                    } catch {
                        self.error = error.localizedDescription
                    }
                    await reload()
                }
            }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text(confirmOffMessage)
        }
        .task {
            guard !sample else { return }
            remote = model.remoteEnabled
            // Networks come and go (Wi-Fi, a VPN): keep the list current.
            while !Task.isCancelled {
                await reload()
                try? await Task.sleep(for: .seconds(5))
            }
        }
    }

    private func changed(_ on: Bool) {
        guard !sample, on != model.remoteEnabled else { return }
        if !on, model.hasLinkedComputers {
            // They'd stop seeing this Mac's Groups: asked first.
            remote = true
            confirmOff = true
            return
        }
        Task {
            // The first time: where to listen.
            if on, !(await gate.ensure(model)) {
                remote = false
                await reload()
                return
            }
            do {
                try await model.setRemoteAccess(on)
                error = nil
            } catch {
                self.error = error.localizedDescription
                remote = model.remoteEnabled
            }
            await reload()
        }
    }

    private func reload() async {
        if let s = try? await model.deviceStatus() { status = s }
    }

    /// Another network on this Mac (a VPN such as Cloudflare WARP) with
    /// addresses in Tailscale's range.
    private var networkWarning: String? {
        let otherRange = status.otherTailscaleRange
        if !otherRange.isEmpty {
            return "Another network on this Mac (\(otherRange.joined(separator: ", "))) uses Tailscale’s address range, as VPNs like Cloudflare WARP do. Hammock listens only on Tailscale’s own addresses."
        }
        if status.tailscaleUnknown {
            return "More than one network on this Mac uses Tailscale’s address range, as VPNs like Cloudflare WARP do, and Hammock couldn’t ask Tailscale which is its own, so it listens on all of them."
        }
        return nil
    }
}
