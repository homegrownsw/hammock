import CoreImage.CIFilterBuiltins
import HammockKit
import SwiftUI

/// Add a Device ▸ Pair a Phone… or Link a Computer…: in Settings ▸ Your
/// Devices and Remote Access.
struct AddDeviceMenu: View {
    @Binding var pairing: Bool

    var body: some View {
        Menu("Add a Device") {
            Button("Pair a Phone…") { pairing = true }
            Button("Link a Computer…") { LinkUI.shared.open() }
        }
        .fixedSize()
    }
}

/// Pairing a phone from anywhere (File ▸ Pair a Device…, the palette, `hmk
/// pair`, or Settings' Add a Device ▸ Pair a Phone…): where to listen first if
/// nothing's chosen, turning remote access on if it's off, then the code, and
/// the phone once it has paired.
struct PairingSheet: View {
    let model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var pairing: Pairing?
    @State private var error: String?
    @State private var remote = true
    /// Set when remote access has no network to listen on yet: where to listen, first.
    @State private var choosing: Hammock_V1_Devices?
    /// The phones paired before the code showed, and the one that just has.
    @State private var known: Set<String>?
    @State private var paired: Hammock_V1_Device?
    /// Made-up state for HMK_DEBUG_PAIRING snapshots: no daemon asked.
    private let sample: Bool

    init(model: AppModel, sample: Pairing? = nil, paired: Hammock_V1_Device? = nil) {
        self.model = model
        self.sample = sample != nil || paired != nil
        _pairing = State(initialValue: sample)
        _paired = State(initialValue: paired)
    }

    var body: some View {
        Group {
            if let choosing {
                NetworkChooser(model: model, status: choosing) { ok in
                    if ok {
                        self.choosing = nil
                        Task { await start() }
                    } else {
                        dismiss()
                    }
                }
                .padding(24)
            } else {
                content
            }
        }
        .frame(width: 560)
        .task {
            guard !sample else { return }
            if let s = try? await model.deviceStatus(), s.needsNetworkChoice, !s.networks.isEmpty {
                choosing = s
            } else {
                await start()
            }
        }
        // The phone that pairs while the code shows.
        .task(id: pairing?.secret) {
            guard !sample, pairing != nil else { return }
            while !Task.isCancelled, paired == nil {
                if let devices = try? await model.devices() {
                    if let known {
                        paired = devices.first { !known.contains($0.id) }
                    } else {
                        known = Set(devices.map(\.id))
                    }
                }
                try? await Task.sleep(for: .seconds(1))
            }
        }
    }

    private var hostName: String {
        let name = pairing?.hostName ?? ""
        return name.hasSuffix(".local") ? String(name.dropLast(6)) : name
    }

    @ViewBuilder private var content: some View {
        VStack(alignment: .leading, spacing: 20) {
            header
            if let paired {
                PairedView(device: paired)
            } else if !remote {
                remoteOff
            } else {
                PairingCodeView(pairing: pairing) { await load() }
            }
            if let error {
                Label(error, systemImage: "exclamationmark.triangle.fill")
                    .foregroundStyle(.orange)
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack {
                if paired == nil, remote, let url = pairing?.url {
                    CopyButton(title: "Copy Link", text: url.absoluteString, systemImage: "link")
                        .help("Copy the pairing link, to open on your phone")
                }
                Spacer()
                Button("Done") { dismiss() }.keyboardShortcut(.defaultAction).themeTint()
            }
        }
        .padding(24)
    }

    private var header: some View {
        HStack(spacing: 14) {
            Image(systemName: "iphone.gen3.radiowaves.left.and.right")
                .font(.system(size: 22, weight: .medium))
                .foregroundStyle(.white)
                .frame(width: 44, height: 44)
                .background(Color.themeAccent.gradient, in: RoundedRectangle(cornerRadius: 11, style: .continuous))
            VStack(alignment: .leading, spacing: 2) {
                Text(hostName.isEmpty ? "Pair a Phone" : "Pair a Phone with \(hostName)")
                    .font(.title2.weight(.semibold))
                Text("Follow and answer your agents, and use your panes, from your iPhone or Android phone.")
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private var remoteOff: some View {
        VStack(spacing: 12) {
            Image(systemName: "network.slash")
                .font(.system(size: 32))
                .foregroundStyle(.secondary)
            Text("Remote access is off, so your phone can't reach this Mac.")
                .multilineTextAlignment(.center)
            Button("Turn On Remote Access") {
                Task {
                    do {
                        try await model.setRemoteAccess(true)
                        remote = true
                        error = nil
                        await load()
                    } catch { self.error = error.localizedDescription }
                }
            }
            .themeTint()
        }
        .frame(maxWidth: .infinity, minHeight: 220)
        .background(.quaternary.opacity(0.5), in: RoundedRectangle(cornerRadius: 14, style: .continuous))
    }

    private func start() async {
        remote = model.remoteEnabled
        if remote { await load() }
    }

    private func load() async {
        do {
            pairing = try await model.createPairing()
            error = nil
        } catch { self.error = error.localizedDescription }
    }
}

/// The pairing code (nil while it's made): its QR beside the steps to scan
/// it, and when it runs out. A new one replaces it then, while it's showing.
struct PairingCodeView: View {
    let pairing: Pairing?
    let renew: () async -> Void

    private var expires: Date? {
        guard let pairing, pairing.expiresUnixMs > 0 else { return nil }
        return Date(timeIntervalSince1970: Double(pairing.expiresUnixMs) / 1000)
    }

    var body: some View {
        HStack(alignment: .center, spacing: 24) {
            VStack(spacing: 10) {
                QRTile(text: pairing?.url?.absoluteString)
                TimelineView(.periodic(from: .now, by: 1)) { t in
                    Label(Self.expiry(expires.map { $0.timeIntervalSince(t.date) }), systemImage: "clock")
                        .font(.caption)
                        .monospacedDigit()
                        .foregroundStyle(.secondary)
                }
            }
            VStack(alignment: .leading, spacing: 16) {
                Step(number: 1, title: "Open Hammock on your phone",
                     detail: "Get it for [iPhone](\(HammockLinks.installIPhone.absoluteString)) or [Android](\(HammockLinks.installAndroid.absoluteString)).")
                Step(number: 2, title: "Tap Add Computer",
                     detail: "In the Devices tab. The first time, Hammock opens there.")
                Step(number: 3, title: "Scan this code",
                     detail: "Or copy the link and open it on your phone.")
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        // A new code when this one runs out (while it's showing).
        .task(id: pairing?.secret) {
            guard let expires else { return }
            try? await Task.sleep(for: .seconds(max(expires.timeIntervalSinceNow, 0) + 0.5))
            guard !Task.isCancelled else { return }
            await renew()
        }
    }

    /// "Works once · new code in 9:41", or "New code…" once it has run out.
    static func expiry(_ left: TimeInterval?) -> String {
        guard let left else { return "Making a code…" }
        guard left > 0 else { return "New code…" }
        let s = Int(left.rounded(.up))
        return String(format: "Works once · new code in %d:%02d", s / 60, s % 60)
    }

    private struct Step: View {
        let number: Int
        let title: String
        /// Markdown, for its links.
        let detail: String

        var body: some View {
            HStack(alignment: .firstTextBaseline, spacing: 10) {
                Text("\(number)")
                    .font(.callout.weight(.semibold))
                    .monospacedDigit()
                    .foregroundStyle(.white)
                    .frame(width: 22, height: 22)
                    .background(Color.themeAccent, in: Circle())
                    .alignmentGuide(.firstTextBaseline) { $0[VerticalAlignment.center] + 5 }
                VStack(alignment: .leading, spacing: 2) {
                    Text(title).font(.body.weight(.medium))
                    Text((try? AttributedString(markdown: detail)) ?? AttributedString(detail))
                        .font(.callout)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
    }
}

/// The code on white with its quiet zone, as scanners need it, in dark mode too.
private struct QRTile: View {
    let text: String?

    var body: some View {
        ZStack {
            RoundedRectangle(cornerRadius: 16, style: .continuous)
                .fill(.white)
                .shadow(color: .black.opacity(0.12), radius: 8, y: 2)
            RoundedRectangle(cornerRadius: 16, style: .continuous)
                .strokeBorder(.black.opacity(0.08))
            if let text, let image = QRCodeView.render(text) {
                Image(decorative: image, scale: 1)
                    .interpolation(.none)
                    .resizable()
                    .padding(16)
                    .accessibilityLabel("Pairing QR code")
            } else {
                ProgressView().controlSize(.small).colorScheme(.light)
            }
        }
        .frame(width: 208, height: 208)
    }
}

/// A QR code, drawn without smoothing.
struct QRCodeView: View {
    let text: String

    var body: some View {
        if let image = Self.render(text) {
            Image(decorative: image, scale: 1)
                .interpolation(.none)
                .resizable()
                .accessibilityLabel("Pairing QR code")
        }
    }

    private static let context = CIContext(options: [.workingColorSpace: NSNull(), .outputColorSpace: NSNull()])

    static func render(_ text: String) -> CGImage? {
        let f = CIFilter.qrCodeGenerator()
        f.message = Data(text.utf8)
        f.correctionLevel = "M"
        // Sharp edges: scaled up by whole pixels, each module solid black or white.
        guard let out = f.outputImage?.samplingNearest().transformed(by: CGAffineTransform(scaleX: 12, y: 12)) else { return nil }
        return context.createCGImage(out, from: out.extent)
    }
}

/// The phone that just paired.
private struct PairedView: View {
    let device: Hammock_V1_Device

    var body: some View {
        VStack(spacing: 12) {
            ZStack(alignment: .bottomTrailing) {
                Image(systemName: DevicesSettings.symbol(device))
                    .font(.system(size: 44))
                    .foregroundStyle(.secondary)
                Image(systemName: "checkmark.circle.fill")
                    .font(.system(size: 22))
                    .foregroundStyle(.white, .green)
                    .background(Circle().fill(.background).padding(2))
                    .offset(x: 8, y: 4)
            }
            Text("\(device.name) is paired").font(.title3.weight(.semibold))
            Text("It's in Settings ▸ Your Devices.").foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity, minHeight: 240)
        .background(.quaternary.opacity(0.5), in: RoundedRectangle(cornerRadius: 14, style: .continuous))
    }
}
