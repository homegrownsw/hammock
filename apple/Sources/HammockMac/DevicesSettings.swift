import CoreImage.CIFilterBuiltins
import HammockKit
import SwiftUI

/// Settings ▸ Your Devices: this Mac (its name, as Sharing's), then your
/// other computers and the phones paired with this Mac in one list, adding
/// one of either, and the real devices agents can ask to use.
struct DevicesSettings: View {
    @Bindable var model: AppModel
    @State private var status = Hammock_V1_Devices()
    @State private var pairing = false
    @State private var removing: Hammock_V1_Device?
    @State private var error: String?
    /// Each row's last column (Unlink…, Remove…), so they line up.
    @State private var actionWidths: [String: CGFloat] = [:]
    /// Made-up state for HMK_DEBUG_SETTINGS snapshots: no daemon asked.
    private let sample: Bool

    /// sample: the paired phones to show without asking the daemon (debug snapshots).
    init(model: AppModel, sample: Hammock_V1_Devices? = nil) {
        self.model = model
        self.sample = sample != nil
        if let sample { _status = State(initialValue: sample) }
    }

    /// A computer of yours or a phone paired with this Mac: one list.
    private enum Row: Identifiable {
        case computer(Computer)
        case phone(Hammock_V1_Device)

        var id: String {
            switch self {
            case .computer(let c): "c/" + c.userID
            case .phone(let d): "p/" + d.id
            }
        }

        var name: String {
            switch self {
            case .computer(let c): c.name
            case .phone(let d): d.name
            }
        }
    }

    /// Linked computers (and any whose link needs you), and paired phones, by name.
    private var rows: [Row] {
        let computers = model.computers.filter { !$0.thisComputer && (model.hasLinkedComputers || $0.needsAttention) }.map(Row.computer)
        return (computers + status.devices.map(Row.phone))
            .sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
    }

    private var actionWidth: CGFloat { rows.compactMap { actionWidths[$0.id] }.max() ?? 0 }

    var body: some View {
        Form {
            SettingsPaneHeader(tab: .devices)
            Section("This Mac") {
                thisMac.settingAnchor("devices.thismac")
            }
            Section("Your Devices") {
                if !model.computersNote.isEmpty {
                    Label(model.computersNote, systemImage: "info.circle")
                        .font(.callout)
                        .foregroundStyle(.secondary)
                }
                let rows = rows
                // Search jumps to the first row (an anchor on each would
                // give them all one id).
                if rows.isEmpty {
                    Text("None yet").foregroundStyle(.secondary).settingAnchor("devices.list")
                }
                ForEach(Array(rows.enumerated()), id: \.element.id) { i, r in
                    if i == 0 { row(r).settingAnchor("devices.list") } else { row(r) }
                }
                if let error {
                    Label(error, systemImage: "exclamationmark.triangle.fill")
                        .font(.callout)
                        .foregroundStyle(.red)
                }
                HStack {
                    Spacer()
                    if model.hasLinkedComputers {
                        Button("Unlink This Mac…") { if let me = model.thisComputer { LinkUI.shared.askUnlink(me, in: .settings) } }
                    }
                    Menu("Add a Device") {
                        Button("Pair a Phone…") { pairing = true }
                        Button("Link a Computer…") { LinkUI.shared.open() }
                    }
                    .fixedSize()
                }
                .settingAnchor("devices.add")
            }
            DeviceAgentsSection(model: model)
        }
        .formStyle(.grouped)
        .settingsScrollTarget()
        .unlinkConfirmation(model, in: .settings)
        .sheet(isPresented: $pairing, onDismiss: { Task { await reload() } }) {
            PairingSheet(model: model)
        }
        .confirmationDialog(removing.map { "Remove “\($0.name)”?" } ?? "", isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }),
                            presenting: removing) { d in
            Button("Remove", role: .destructive) {
                Task {
                    do {
                        try await model.revoke(d.id)
                        error = nil
                    } catch {
                        self.error = error.localizedDescription
                    }
                    await reload()
                }
            }
        } message: { _ in
            Text("It can't reach this Mac until it's paired again.")
        }
        .task {
            guard !sample else { return }
            // A phone pairs, or is seen: keep the list current.
            while !Task.isCancelled {
                await reload()
                try? await Task.sleep(for: .seconds(5))
            }
        }
    }

    // MARK: Rows

    @ViewBuilder private func row(_ r: Row) -> some View {
        switch r {
        case .computer(let c): computerRow(c)
        case .phone(let d): phoneRow(d)
        }
    }

    /// This Mac: its icon and name, both changed here (the name is
    /// Sharing's too).
    @ViewBuilder private var thisMac: some View {
        HStack(spacing: 12) {
            if let me = model.thisComputer {
                ComputerLookButton(model: model, computer: me)
            } else {
                Image(systemName: "desktopcomputer").font(.title3).frame(width: 32, height: 32)
            }
            VStack(alignment: .leading, spacing: 3) {
                MacNameField(model: model)
                    .labelsHidden()
                    .textFieldStyle(.roundedBorder)
                    .frame(maxWidth: 260)
                if let me = model.thisComputer {
                    Text(me.status).font(.callout).foregroundStyle(.secondary)
                }
            }
            Spacer()
            if let me = model.thisComputer {
                Text(me.fingerprint).font(.caption.monospaced()).foregroundStyle(.secondary)
                ComputerLookButton(model: model, computer: me, titled: true)
            }
        }
    }

    private func computerRow(_ c: Computer) -> some View {
        HStack(spacing: 12) {
            ComputerLookButton(model: model, computer: c)
            VStack(alignment: .leading, spacing: 1) {
                Text(c.name).fontWeight(.semibold)
                Text(detail(c)).font(.callout).foregroundStyle(.secondary)
            }
            Spacer()
            Text(c.fingerprint).font(.caption.monospaced()).foregroundStyle(.secondary)
            ComputerLookButton(model: model, computer: c, titled: true)
            actions(Row.computer(c).id) {
                if c.needsAttention, let addr = c.addresses.first {
                    // Link again: the code check, on both (it confirms
                    // a changed certificate too).
                    Button("Link Again…") { LinkUI.shared.open(link: addr) }
                }
                if c.needsLinking {
                    // Forget it here only; or, for a lost or stolen
                    // one, unlink it from all of them (asked first).
                    Menu("Remove") {
                        Button("Remove from This Mac") { Task { await model.unlinkComputer(c.userID, forget: true) } }
                        Button("Unlink from All Your Computers…") { LinkUI.shared.askUnlink(c, in: .settings) }
                    }
                    .fixedSize()
                    .help(c.suspect
                          ? "Removed, it isn't linked again by an introduction: only Link Again (its code checked) brings it back."
                          : "Remove forgets it on this Mac only.")
                } else {
                    Button("Unlink…") { LinkUI.shared.askUnlink(c, in: .settings) }
                }
            }
        }
    }

    private func phoneRow(_ d: Hammock_V1_Device) -> some View {
        HStack(spacing: 12) {
            Image(systemName: Self.symbol(d))
                .font(.system(size: 20))
                .frame(width: 32, height: 32)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 1) {
                Text(d.name).fontWeight(.semibold)
                Text(detail(d)).font(.callout).foregroundStyle(.secondary)
            }
            Spacer()
            actions(Row.phone(d).id) {
                Button("Remove…") { removing = d }
            }
        }
    }

    /// A row's last column, as wide as the widest row's, so the buttons
    /// line up down the list.
    private func actions(_ id: String, @ViewBuilder _ content: () -> some View) -> some View {
        HStack(spacing: 12) { content() }
            .fixedSize()
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { actionWidths[id] = $0 }
            .frame(minWidth: actionWidth, alignment: .trailing)
    }

    /// "Mac Studio · online · linked 3 Nov 2026".
    private func detail(_ c: Computer) -> String {
        var s = c.status
        if c.linkedUnixMs > 0 {
            s += " · linked " + Date(timeIntervalSince1970: Double(c.linkedUnixMs) / 1000).formatted(date: .abbreviated, time: .omitted)
        }
        return s
    }

    /// "iPhone · last seen 5 minutes ago".
    private func detail(_ d: Hammock_V1_Device) -> String {
        let kind = switch d.platform {
        case "ios": "iPhone"
        case "android": "Android phone"
        default: "Phone"
        }
        guard d.lastSeenUnixMs > 0 else { return kind }
        return kind + " · last seen " + Date(timeIntervalSince1970: Double(d.lastSeenUnixMs) / 1000).formatted(.relative(presentation: .named))
    }

    static func symbol(_ d: Hammock_V1_Device) -> String {
        switch d.platform {
        case "ios": "iphone"
        case "android": "candybarphone"
        default: "laptopcomputer"
        }
    }

    private func reload() async {
        if let s = try? await model.deviceStatus() { status = s }
    }
}

/// This Mac's name, as your devices, linked computers and the people you
/// share with see it: one setting (profile.device in the daemon), changed
/// in Settings ▸ Sharing or ▸ Your Devices. Empty: the name in System Settings.
struct MacNameField: View {
    let model: AppModel
    @State private var name = ""
    @FocusState private var focused: Bool

    var body: some View {
        TextField("This Mac's name", text: $name, prompt: Text(Host.current().localizedName ?? "This Mac"))
            .focused($focused)
            .onSubmit(save)
            .onAppear { name = saved }
            // Changed in the other pane, or on another computer of yours.
            .onChange(of: model.me?.deviceName) { _, _ in if !focused { name = saved } }
            .onChange(of: focused) { _, on in if !on { save() } }
            .onDisappear(perform: save)
    }

    private var saved: String { model.me?.deviceName ?? "" }

    private func save() {
        let n = name.trimmingCharacters(in: .whitespaces)
        guard n != saved else { return }
        Task { await model.setProfile(name: model.me?.name ?? NSFullUserName(), avatar: model.me?.avatar, deviceName: n) }
    }
}

extension Hammock_V1_Device: Identifiable {}

/// A pairing code: the QR, and its link to copy. It counts down to when it
/// expires, then `renew` makes a new one in its place.
struct PairingCodeView: View {
    let pairing: Pairing
    let renew: () async -> Void

    private var expires: Date { Date(timeIntervalSince1970: Double(pairing.expiresUnixMs) / 1000) }

    var body: some View {
        if let url = pairing.url {
            HStack(alignment: .top, spacing: 16) {
                QRCodeView(text: url.absoluteString)
                    .frame(width: 160, height: 160)
                VStack(alignment: .leading, spacing: 8) {
                    Text("Scan with Hammock on your phone, or open this link on it:")
                        .font(.callout)
                    Text(url.absoluteString)
                        .font(.system(.caption2, design: .monospaced))
                        .textSelection(.enabled)
                        .lineLimit(4)
                    TimelineView(.periodic(from: .now, by: 1)) { t in
                        Text("Single use · \(Self.expiry(expires.timeIntervalSince(t.date)))")
                            .font(.caption)
                            .monospacedDigit()
                            .foregroundStyle(.secondary)
                    }
                    CopyButton(title: "Copy Link", text: url.absoluteString)
                }
            }
            // A new code when this one runs out (while it's showing).
            .task(id: pairing.secret) {
                guard pairing.expiresUnixMs > 0 else { return }
                try? await Task.sleep(for: .seconds(max(expires.timeIntervalSinceNow, 0) + 0.5))
                guard !Task.isCancelled else { return }
                await renew()
            }
        }
    }

    /// "expires in 9:41", or "renewing…" once it has.
    static func expiry(_ left: TimeInterval) -> String {
        guard left > 0 else { return "renewing…" }
        let s = Int(left.rounded(.up))
        return String(format: "expires in %d:%02d", s / 60, s % 60)
    }
}

/// Copy (or Copy Link): copies text, then says "Copied" for a moment.
struct CopyButton: View {
    var title = "Copy"
    let text: String
    @State private var copied = false
    @State private var reset: Task<Void, Never>?

    var body: some View {
        Button(copied ? "Copied" : title) {
            NSPasteboard.general.clearContents()
            NSPasteboard.general.setString(text, forType: .string)
            copied = true
            reset?.cancel()
            reset = Task {
                try? await Task.sleep(for: .seconds(1.5))
                if !Task.isCancelled { copied = false }
            }
        }
        .accessibilityValue(copied ? "Copied" : "")
    }
}

/// Pairing a device from anywhere (File ▸ Pair a Device…, the palette, or
/// `hmk pair`): the same code as Settings ▸ Your Devices ▸ Add a Device, over the window.
struct PairingSheet: View {
    let model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var pairing: Pairing?
    @State private var error: String?
    @State private var remote = true
    /// Set when remote access has no network to listen on yet: where to listen, first.
    @State private var choosing: Hammock_V1_Devices?

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            if let choosing {
                NetworkChooser(model: model, status: choosing) { ok in
                    if ok {
                        self.choosing = nil
                        Task { await start() }
                    } else {
                        dismiss()
                    }
                }
            } else {
                pairingView
            }
        }
        .padding(20)
        .frame(width: 520)
        .task {
            if let s = try? await model.deviceStatus(), s.needsNetworkChoice, !s.networks.isEmpty {
                choosing = s
            } else {
                await start()
            }
        }
    }

    @ViewBuilder private var pairingView: some View {
        Text("Pair a Device").font(.title3.weight(.semibold))
        if !remote {
            Text("Remote access is off, so your phone can't reach this Mac yet.")
                .foregroundStyle(.secondary)
            Button("Turn On Remote Access") {
                Task {
                    do {
                        try await model.setRemoteAccess(true)
                        remote = true
                        await load()
                    } catch { self.error = error.localizedDescription }
                }
            }
        } else if let pairing {
            PairingCodeView(pairing: pairing) { await load() }
        } else if error == nil {
            ProgressView().frame(maxWidth: .infinity)
        }
        if let error {
            Label(error, systemImage: "exclamationmark.triangle.fill").foregroundStyle(.orange)
        }
        HStack {
            Spacer()
            Button("Done") { dismiss() }.keyboardShortcut(.defaultAction).themeTint()
        }
    }

    private func start() async {
        remote = model.remoteEnabled
        if remote { await load() }
    }

    private func load() async {
        do { pairing = try await model.createPairing() } catch { self.error = error.localizedDescription }
    }
}

struct QRCodeView: View {
    let text: String

    var body: some View {
        if let image = Self.render(text) {
            Image(nsImage: image)
                .interpolation(.none)
                .resizable()
                .accessibilityLabel("Pairing QR code")
        }
    }

    static func render(_ text: String) -> NSImage? {
        let f = CIFilter.qrCodeGenerator()
        f.message = Data(text.utf8)
        f.correctionLevel = "M"
        guard let out = f.outputImage?.transformed(by: CGAffineTransform(scaleX: 8, y: 8)) else { return nil }
        let rep = NSCIImageRep(ciImage: out)
        let img = NSImage(size: rep.size)
        img.addRepresentation(rep)
        return img
    }
}
