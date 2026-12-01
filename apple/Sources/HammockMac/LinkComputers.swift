import AppKit
import HammockKit
import SwiftUI

// Linked computers (ADR-0013) on the Mac: linking one (File ▸ Link a
// Computer…), the code check on both, the footer's switcher, and Settings
// ▸ Devices ▸ Your Computers.

/// What linking sheet is up, from wherever it was asked for.
@MainActor
@Observable
final class LinkUI {
    static let shared = LinkUI()
    /// Link a Computer… is up.
    var showing = false
    /// What linking starts with: an address or hammock://link/ link.
    var link: String?
    /// The link came from outside the app (a URL opened from a web page or a
    /// message): it's asked about before anything is sent.
    var linkFromOutside = false
    /// A computer to unlink, once you confirm, and where it was asked (its
    /// window, or Settings: the confirmation shows there).
    var unlinking: Computer?
    var unlinkingIn: UnlinkPlace = .window
    /// The computer whose icon and colour are being picked (its user id).
    var customising: String?

    func customise(_ c: Computer) {
        customising = c.userID
        NSApp.activate()
    }

    func askUnlink(_ c: Computer, in place: UnlinkPlace = .window) {
        unlinkingIn = place
        unlinking = c
    }

    /// Link a Computer…, starting with `link` (an address, or a hammock://link/
    /// link) when given. `fromOutside` only for a URL opened from elsewhere
    /// (onOpenURL): those ask first; the app's own (Link Again…) start at once.
    func open(link: String? = nil, fromOutside: Bool = false) {
        self.link = link
        linkFromOutside = link != nil && fromOutside
        showing = true
        NSApp.activate()
    }
}

/// Linking another computer of yours: those on your tailnet (your Tailscale
/// user's) and those Bonjour finds on the local networks remote access
/// listens on, or one typed by its address or link; then the code, which the
/// other computer shows too. The first time, where to listen.
struct LinkComputerSheet: View {
    let model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var found: [Hammock_V1_DiscoveredComputer] = []
    @State private var searching = true
    @State private var discoveryError: String?
    @State private var linking: String?        // the computer being linked (its name)
    @State private var linked: String?
    @State private var error: String?
    @State private var showLink = false
    @State private var myLink = ""
    @State private var theirLink = ""
    /// Set when remote access has no network to listen on yet: where to listen, first.
    @State private var choosing: Hammock_V1_Devices?
    /// A hammock://link/ link opened from elsewhere (a web page, a message),
    /// waiting for you to say to link with it: nothing is sent until you do.
    @State private var asking: String?
    /// The link you said to link with.
    @State private var confirmedLink: String?
    /// The found list's own height, so it's only as tall as it needs to be,
    /// up to listMax, then scrolls (a tailnet can have dozens of devices).
    @State private var listHeight: CGFloat = 0
    private let listMax: CGFloat = 360
    /// With remote access off: the computer chosen, asked whether it sees
    /// this Mac's Groups too (turning remote access on) before linking.
    @State private var bothWays: Pick?
    /// Linking it both ways once remote access has a network to listen on.
    @State private var pending: Pick?
    /// The link made is out only (remote access stayed off).
    @State private var linkedOutOnly = false

    struct Pick { let address: String; let name: String }

    /// The code this side shows once both have exchanged nonces.
    private var request: LinkRequest? { model.linkRequests.first { !$0.incoming } }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            if let asking {
                confirmLink(asking)
            } else if let choosing {
                NetworkChooser(model: model, status: choosing) { ok in
                    if ok {
                        self.choosing = nil
                        if let p = pending {
                            pending = nil
                            link(p, outOnly: false)
                        } else {
                            Task { await begin() }
                        }
                    } else {
                        dismiss()
                    }
                }
            } else if let request {
                CodeCheck(model: model, request: request)
            } else if let linked {
                Label("Linked with \(linked)", systemImage: "checkmark.circle.fill")
                    .font(.title3.weight(.semibold))
                    .foregroundStyle(.green)
                Text(linkedOutOnly
                     ? "Its Groups show among yours, with its badge. It can't see or reach this Mac. Use the footer to see one computer at a time."
                     : "Its Groups show among yours, with its badge, and this Mac's show there. Use the footer to see one computer at a time.")
                    .foregroundStyle(.secondary)
                HStack { Spacer(); Button("Done") { dismiss() }.keyboardShortcut(.defaultAction) }
            } else if let bothWays {
                askBothWays(bothWays)
            } else if showLink {
                linkByHand
            } else {
                discovery
            }
        }
        .padding(22)
        .frame(width: 480)
        .task {
            // A link opened from elsewhere: asked about first, before anything
            // (remote access, connecting to it) happens. The app's own (Link
            // Again…, an address) start as they always have.
            let how = LinkStart(link: LinkUI.shared.link, fromOutside: LinkUI.shared.linkFromOutside)
            LinkUI.shared.link = nil
            LinkUI.shared.linkFromOutside = false
            switch how {
            case .ask(let link): asking = link
            case .start(let link): confirmedLink = link; await prepare()
            case .discover: await prepare()
            }
        }
    }

    private func prepare() async {
        // Linking turns remote access on: somewhere to listen, first. (Off,
        // it's asked once a computer is chosen: it may stay off.)
        if model.remoteEnabled, let s = try? await model.deviceStatus(), s.needsNetworkChoice, !s.networks.isEmpty {
            choosing = s
        } else {
            await begin()
        }
    }

    /// "Link with …?" for a link opened from elsewhere. Its name is only what
    /// the link says, so the addresses it would connect to are what's shown.
    @ViewBuilder
    private func confirmLink(_ link: String) -> some View {
        let preview = LinkInvitePreview(link: link)
        VStack(alignment: .leading, spacing: 14) {
            if let preview {
                Text("Link with \(preview.addresses.first.map(hostOnly) ?? "this computer")?").font(.title3.weight(.bold))
                Text("A link asked Hammock to link this Mac with another computer. Link only if you opened it yourself, from a computer of yours: a linked computer sees and drives this Mac's Groups. Nothing is sent until you choose Link.")
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                VStack(alignment: .leading, spacing: 2) {
                    ForEach(preview.addresses, id: \.self) { Text($0).font(.callout.monospaced()) }
                    if !preview.name.isEmpty {
                        Text("It calls itself “\(preview.name)”.").font(.callout)
                    }
                }
                .foregroundStyle(.secondary)
                .textSelection(.enabled)
            } else {
                Text("Link a Computer").font(.title3.weight(.bold))
                Text("That link is damaged; make a new one.").foregroundStyle(.secondary)
            }
            HStack {
                Spacer()
                // Escape cancels; Return does nothing (it mustn't link, and
                // a Cancel that took Return would lose Escape).
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                if preview != nil {
                    Button("Link") {
                        confirmedLink = link
                        asking = nil
                        Task { await prepare() }
                    }
                }
            }
        }
    }

    private func begin() async {
        if let link = confirmedLink {
            confirmedLink = nil
            start(link, name: "the other computer")
        } else {
            await discover()
        }
    }

    private var discovery: some View {
        VStack(alignment: .leading, spacing: 14) {
            VStack(alignment: .leading, spacing: 4) {
                Text("Link a Computer").font(.title3.weight(.bold))
                Text(model.remoteEnabled
                     ? "Your computers running Hammock, on your tailnet and on the local networks this Mac listens on. A linked computer's Groups show here, and this Mac's show there."
                     : "Your computers running Hammock, on your tailnet and local networks. A linked computer's Groups show here.")
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            GroupBox {
                if searching {
                    HStack { ProgressView().controlSize(.small); Text("Looking for your computers…").foregroundStyle(.secondary) }
                        .frame(maxWidth: .infinity, minHeight: 60)
                } else if found.isEmpty {
                    VStack(spacing: 6) {
                        Text("No computers found on your tailnet or the local networks this Mac listens on.")
                        if let discoveryError { Text(discoveryError).font(.callout) }
                        Button("On a VPN? Type its address…") { showLink = true }.buttonStyle(.link)
                    }
                    .multilineTextAlignment(.center)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, minHeight: 60)
                } else {
                    ScrollView {
                        VStack(spacing: 0) {
                            ForEach(Array(found.enumerated()), id: \.offset) { i, d in
                                if i > 0 { Divider() }
                                row(d)
                            }
                        }
                        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { listHeight = $0 }
                    }
                    .scrollBounceBehavior(.basedOnSize)
                    .frame(height: min(max(listHeight, 1), listMax))
                }
            }
            Label(model.remoteEnabled
                  ? "Linking turns on remote access on both computers, on the networks each listens on (Settings ▸ Devices). Your other linked computers link with it too."
                  : "Remote access is off on this Mac: you choose whether the computer you link sees this Mac's Groups too.", systemImage: "info.circle")
                .font(.callout)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            if let error {
                Text(error).foregroundStyle(.red).font(.callout).fixedSize(horizontal: false, vertical: true)
            }
            HStack {
                Button("Not listed? Type its address or use a link…") { showLink = true }
                    .buttonStyle(.link)
                Spacer()
                Button("Search Again") { Task { await discover() } }
                    .disabled(searching || linking != nil)
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
            }
        }
    }

    private func row(_ d: Hammock_V1_DiscoveredComputer) -> some View {
        HStack(spacing: 12) {
            let linkedTo = model.computer(d.linkedUserID)
            Group {
                if let linkedTo {
                    ComputerIcon(linkedTo, size: 20, weight: .regular)
                } else {
                    Image(systemName: d.os.lowercased() == "linux" ? "server.rack" : "desktopcomputer")
                        .font(.system(size: 20))
                        .foregroundStyle(d.answering ? .primary : .secondary)
                }
            }
            .frame(width: 28)
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: 6) {
                    Text(d.name).fontWeight(.semibold)
                    viaBadge(d)
                }
                Text(detail(d)).font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            }
            Spacer()
            if linkedTo != nil {
                Label("Linked", systemImage: "checkmark").foregroundStyle(.green).font(.callout.weight(.semibold))
            } else if d.answering {
                if linking == d.name {
                    ProgressView().controlSize(.small)
                } else {
                    Button("Link") { start(d.addresses.first ?? "", name: d.name) }
                        .disabled(linking != nil)
                }
            }
        }
        .padding(.vertical, 6)
    }

    /// Where it was found: Bonjour on a local network, or Tailscale.
    private func viaBadge(_ d: Hammock_V1_DiscoveredComputer) -> some View {
        let local = d.via == "local"
        return Label(local ? "Local network" : "Tailscale", systemImage: local ? "wifi" : "point.3.connected.trianglepath.dotted")
            .labelStyle(.titleAndIcon)
            .font(.caption)
            .foregroundStyle(.secondary)
            .padding(.horizontal, 6)
            .padding(.vertical, 1)
            .background(Color.secondary.opacity(0.12), in: Capsule())
    }

    private func detail(_ d: Hammock_V1_DiscoveredComputer) -> String {
        let addr = d.addresses.first.map(hostOnly) ?? ""
        switch true {
        case !d.online: return "\(d.os) · offline"
        case !d.answering: return "\(d.via == "local" ? "On your local network" : "On your tailnet"); Hammock isn't answering. Open Hammock there, or turn on remote access."
        default: return "\(d.os) · \(addr)"
        }
    }

    private var linkByHand: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Link by Address or Link").font(.title3.weight(.bold))
            Text("Type the other computer's address: its name or IP, with :port if Hammock there doesn't use its usual one (on a VPN like WireGuard, its address on the VPN). Or open Link a Computer… on the other computer, choose this, and paste its link here (or run hmk link --invite there), or give it this computer's link.")
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            TextField("Address or link", text: $theirLink, prompt: Text("studio.local, 10.0.0.2:7433 or hammock://link/…"))
                .textFieldStyle(.roundedBorder)
                .onSubmit { if typedValid { startTyped() } }
            HStack {
                Text("This computer's link:").foregroundStyle(.secondary)
                Text(myLink.isEmpty ? "…" : myLink).lineLimit(1).truncationMode(.middle).textSelection(.enabled)
                CopyButton(text: myLink)
                    .disabled(myLink.isEmpty)
            }
            .font(.callout)
            if let error {
                Text(error).foregroundStyle(.red).font(.callout).fixedSize(horizontal: false, vertical: true)
            }
            HStack {
                Button("Back") { showLink = false; error = nil }
                Spacer()
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                Button("Link") { startTyped() }
                    .keyboardShortcut(.defaultAction)
                    .disabled(!typedValid || linking != nil)
            }
        }
        .task {
            do { myLink = try await model.linkInvite() } catch { self.error = error.localizedDescription }
        }
    }

    private var typed: String { theirLink.trimmingCharacters(in: .whitespacesAndNewlines) }

    /// A hammock://link/ link, or an address (host or host:port).
    private var typedValid: Bool { !typed.isEmpty && !typed.contains(where: \.isWhitespace) && (typed.hasPrefix("hammock://link/") || !typed.contains("://")) }

    private func startTyped() {
        start(typed, name: typed.hasPrefix("hammock://") ? "the other computer" : hostOnly(typed))
    }

    private func discover() async {
        searching = true
        discoveryError = nil
        defer { searching = false }
        do {
            let r = try await model.discoverComputers()
            // The ones Hammock answers on (linkable, or linked) first, then the
            // rest online, then offline; otherwise in the daemon's order.
            func rank(_ d: Hammock_V1_DiscoveredComputer) -> Int { d.answering ? 0 : d.online ? 1 : 2 }
            found = r.list.enumerated()
                .sorted { (rank($0.element), $0.offset) < (rank($1.element), $1.offset) }
                .map(\.element)
            discoveryError = r.error.isEmpty ? nil : r.error
        } catch {
            discoveryError = error.localizedDescription
        }
    }

    private func start(_ address: String, name: String) {
        guard !address.isEmpty else { return }
        if model.remoteEnabled {
            link(Pick(address: address, name: name), outOnly: false)
        } else {
            bothWays = Pick(address: address, name: name)
        }
    }

    /// "Let Studio see this Mac's Groups too?": yes turns remote access on
    /// (somewhere to listen first, if it has nowhere); no links out only.
    private func askBothWays(_ p: Pick) -> some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("Let \(p.name) see this Mac's Groups too?").font(.title3.weight(.bold))
            Text("This turns on remote access. If not, only this Mac sees the other's Groups, and nothing connects to this Mac.")
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            HStack {
                Button("Cancel") { bothWays = nil }.keyboardShortcut(.cancelAction)
                Spacer()
                Button("No") {
                    bothWays = nil
                    link(p, outOnly: true)
                }
                Button("Yes") {
                    bothWays = nil
                    Task {
                        if let s = try? await model.deviceStatus(), s.needsNetworkChoice, !s.networks.isEmpty {
                            pending = p
                            choosing = s
                        } else {
                            link(p, outOnly: false)
                        }
                    }
                }
            }
        }
    }

    private func link(_ p: Pick, outOnly: Bool) {
        linking = p.name
        error = nil
        Task {
            do {
                try await model.linkComputer(p.address, outOnly: outOnly)
                linkedOutOnly = outOnly
                linked = p.name
            } catch {
                self.error = error.localizedDescription
            }
            linking = nil
        }
    }
}

/// The code a link shows on both computers, and the person's answer.
struct CodeCheck: View {
    let model: AppModel
    let request: LinkRequest

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            VStack(alignment: .leading, spacing: 4) {
                Text(request.incoming ? "\(request.name) wants to link" : "Check the code on \(request.name)")
                    .font(.title3.weight(.bold))
                Text(request.incoming
                     ? (request.outOnly
                        ? "Link only if \(request.name) shows the same code. This Mac's Groups will show there. \(request.name) connects out only, so its Groups won't show here."
                        : "Link only if \(request.name) shows the same code. Its Groups will show here, and this Mac's there.")
                     : "\(request.name) is showing a code too. Link only if they're the same.")
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Text(request.code)
                .font(.system(size: 40, weight: .semibold, design: .monospaced))
                .tracking(6)
                .frame(maxWidth: .infinity)
                .padding(.vertical, 8)
            if let w = request.unlinkedWarning {
                Label(w, systemImage: "exclamationmark.triangle.fill")
                    .foregroundStyle(.orange)
                    .fixedSize(horizontal: false, vertical: true)
            }
            VStack(spacing: 2) {
                if let origin = request.origin {
                    // Who Tailscale says it is (not what it calls itself), or where it came from.
                    Text(origin).font(.callout)
                }
                Text("\(request.name)'s key: \(request.fingerprint)").font(.callout.monospaced())
            }
            .foregroundStyle(.secondary)
            .frame(maxWidth: .infinity)
            HStack {
                if request.acceptedHere {
                    ProgressView().controlSize(.small)
                    Text("Waiting for \(request.name)…").foregroundStyle(.secondary)
                } else if request.acceptedThere {
                    Text("\(request.name) says they match.").foregroundStyle(.secondary)
                }
                Spacer()
                // Neither is the default: Return mustn't say they match
                // without you reading the code.
                Button("They're Different") { model.respondLink(request.id, accept: false) }
                    .keyboardShortcut(.cancelAction)
                    .disabled(request.acceptedHere)
                Button("They Match") { model.respondLink(request.id, accept: true) }
                    .disabled(request.acceptedHere)
            }
        }
    }
}

/// Another computer asking to link, on this one (Needs You).
struct LinkRequestCard: View {
    let model: AppModel
    let request: LinkRequest
    @State private var exit = CardExit.fade

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Image(systemName: "link").foregroundStyle(.blue)
                VStack(alignment: .leading, spacing: 1) {
                    Text("\(request.name) wants to link").fontWeight(.semibold).lineLimit(1)
                    Text("Code \(request.code)").font(.callout.monospaced()).foregroundStyle(.secondary)
                    if let origin = request.origin {
                        Text(origin).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                    }
                    if let w = request.unlinkedWarning {
                        Text(w).font(.caption).foregroundStyle(.orange).lineLimit(2)
                    }
                }
                Spacer(minLength: 4)
            }
            HStack(spacing: 6) {
                if request.acceptedHere {
                    Text("Waiting for \(request.name)…").font(.callout).foregroundStyle(.secondary)
                }
                Spacer()
                // They Match keeps the card (waiting for the other side), so
                // only Different marks how it leaves.
                Button("Different") { CardExit.leave(.denied, $exit) { model.respondLink(request.id, accept: false) } }
                Button("They Match") { model.respondLink(request.id, accept: true) }
                    .buttonStyle(.borderedProminent)
            }
            .controlSize(.small)
            .disabled(request.acceptedHere)
        }
        .padding(10)
        .background(.background, in: RoundedRectangle(cornerRadius: 11))
        .shadow(color: .black.opacity(0.06), radius: 1.5, y: 1)
        .cardMotion(exit, cornerRadius: 11)
    }
}

/// Your computers, in the sidebar's footer: All, then each computer (its
/// badge and whether it's reachable). Clicking one shows only its Groups
/// (and again, or All, shows them all); the chosen one shows its name
/// (`names`). Before another is linked, only this one, to right-click.
/// Its status, key and sharing are in its help and right-click menu.
struct ComputerSwitcher: View {
    @Bindable var model: AppModel
    /// The chosen computer shows its name (when the footer has room).
    var names = true
    /// One pop-up button for them all, when there isn't room for each.
    var collapsed = false
    /// Alone, the whole footer's width: this Mac's name, status and Stop
    /// (when the footer has no Groups | Sessions switch).
    var wide = false
    @State private var confirmStop = false
    var body: some View {
        HStack(spacing: 2) {
            // Only when something's wrong: connected is the normal state, and a
            // green dot beside the computers read as one of theirs. The wide
            // row says so in words.
            if !model.connected, !(wide && !model.hasLinkedComputers) {
                Circle()
                    .fill(Color.orange)
                    .frame(width: 7, height: 7)
                    .padding(.trailing, 4)
                    .accessibilityLabel("Disconnected")
                    .help("Connecting to hmkd…")
            }
            if model.hasLinkedComputers, collapsed {
                popUp
            } else if model.hasLinkedComputers {
                // All, unless every linked computer connects out only: it
                // would show only this one's Groups, as This Mac does.
                if model.choosesAll { chip(nil) }
                ForEach(model.computers, id: \.userID) { c in chip(c) }
            } else if wide {
                aloneWide
            } else {
                alone
            }
        }
        .confirmationDialog("Stop sharing everything?", isPresented: $confirmStop) {
            Button("Stop All Sharing", role: .destructive) { Task { await model.stopSharing(nil) } }
        } message: {
            Text("Everyone is disconnected and every invite link stops working.")
        }
    }

    private func chip(_ c: Computer?) -> some View {
        let on = model.isChosen(c)
        return Button {
            withAnimation(.snappy(duration: 0.25)) {
                // Again shows them all (without All, this one's).
                model.computerFilter = (on && c != nil) ? "" : model.filterID(c)
            }
        } label: {
            HStack(spacing: 5) {
                if let c {
                    ComputerIcon(c, size: 15)
                        // Dimmed while asleep, or when its Groups never show here (out only).
                        .opacity(c.online && !(c.outOnly && !c.thisComputer) ? 1 : 0.5)
                        .overlay(alignment: .bottomTrailing) {
                            Circle()
                                .fill(c.online ? Color.green : Color.clear)
                                .strokeBorder(c.online ? Color.clear : Color.secondary, lineWidth: 1.2)
                                .frame(width: 6, height: 6)
                                .offset(x: 3, y: 2)
                        }
                    if on, names { Text(c.thisComputer ? "This Mac" : c.name).font(.callout.weight(.semibold)).lineLimit(1) }
                } else {
                    Text("All").font(.callout.weight(.semibold))
                }
            }
            .padding(.horizontal, 8)
            .frame(minWidth: 34, minHeight: 28)
            .background(on ? Color.primary.opacity(0.1) : .clear, in: RoundedRectangle(cornerRadius: 7))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(help(c))
        .accessibilityLabel(c.map { "Show only \($0.thisComputer ? "this Mac" : $0.name)" } ?? "Show all computers")
        .accessibilityAddTraits(on ? .isSelected : [])
        .contextMenu { if let c { menu(c) } else { Button("Link a Computer…") { LinkUI.shared.open() } } }
    }

    /// The computer shown (All, or the chosen one's icon), choosing another
    /// from a menu; right-click for the chosen one's menu.
    private var popUp: some View {
        let chosen = model.computers.first { model.isChosen($0) }
        return Menu {
            Picker("Show", selection: Binding(get: { chosen?.userID ?? "" }, set: { id in
                withAnimation(.snappy(duration: 0.25)) {
                    model.computerFilter = id.isEmpty ? "" : model.filterID(model.computer(id))
                }
            })) {
                if model.choosesAll {
                    Text("All Computers").tag("")
                    Divider()
                }
                ForEach(model.computers, id: \.userID) { c in
                    Text(c.thisComputer ? "This Mac" : c.name).tag(c.userID)
                }
            }
            .pickerStyle(.inline)
            Divider()
            Button("Link a Computer…") { LinkUI.shared.open() }
        } label: {
            HStack(spacing: 4) {
                if let chosen {
                    ComputerIcon(chosen, size: 15).opacity(chosen.online ? 1 : 0.5)
                } else {
                    Text("All").font(.callout.weight(.semibold))
                }
                Image(systemName: "chevron.up.chevron.down").font(.system(size: 9, weight: .semibold)).foregroundStyle(.secondary)
            }
            .padding(.horizontal, 8)
            .frame(minHeight: 28)
            .background(Color.primary.opacity(0.1), in: RoundedRectangle(cornerRadius: 7))
            .contentShape(Rectangle())
        }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .menuIndicator(.hidden)
        .fixedSize()
        .help(chosen.map { help($0) } ?? help(nil))
        .accessibilityLabel(chosen.map { "Showing \($0.thisComputer ? "this Mac" : $0.name)" } ?? "Showing all computers")
        .contextMenu { if let chosen { menu(chosen) } else { Button("Link a Computer…") { LinkUI.shared.open() } } }
    }

    /// This computer, the only one: nothing to choose between, so only its
    /// help and right-click menu.
    private var alone: some View {
        Group {
            if let me = model.thisComputer {
                ComputerIcon(me, size: 15)
            } else {
                Image(systemName: "desktopcomputer").foregroundStyle(.secondary)
            }
        }
        .padding(.horizontal, 8)
        .frame(minWidth: 34, minHeight: 28)
        .contentShape(Rectangle())
        .help(model.thisComputer.map(help) ?? "This Mac")
        .accessibilityLabel("This Mac")
        .contextMenu {
            if let me = model.thisComputer {
                menu(me)
            } else {
                Button("Link a Computer…") { LinkUI.shared.open() }
            }
        }
    }

    private var status: String {
        guard model.connected else { return "Connecting to hmkd…" }
        let s = model.sharing
        guard s.groups > 0 else { return "This Mac" }
        let groups = s.groups == 1 ? "1 Group" : "\(s.groups) Groups"
        return s.online > 0 ? "Sharing \(groups) · \(s.online) here" : "Sharing \(groups)"
    }

    private var aloneWide: some View {
        HStack(spacing: 8) {
            Group {
                if let me = model.thisComputer {
                    ComputerIcon(me, size: 13, weight: .regular)
                } else {
                    Image(systemName: "desktopcomputer").foregroundStyle(.secondary)
                }
            }
            VStack(alignment: .leading, spacing: 0) {
                Text(model.hostName.isEmpty ? "This Mac" : model.hostName.replacingOccurrences(of: ".local", with: ""))
                    .font(.callout.weight(.medium))
                Text(status)
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            Spacer(minLength: 0)
            if model.sharing.groups > 0 {
                Button("Stop") { confirmStop = true }
                    .controlSize(.small)
                    .tooltip("Stop all sharing: everyone is disconnected")
            }
        }
        .padding(.horizontal, 6)
        .contentShape(Rectangle())
        .contextMenu {
            if let me = model.thisComputer {
                menu(me)
            } else {
                Button("Link a Computer…") { LinkUI.shared.open() }
            }
        }
    }

    private func help(_ c: Computer?) -> String {
        guard let c else { return "All your computers' Groups" }
        let groups = model.groups.filter { c.thisComputer ? !$0.isOnLinkedComputer : $0.hostUserID == c.userID && $0.isOnLinkedComputer }.count
        var lines = [c.thisComputer ? "\(c.name) (this Mac)" : c.name, c.status, groups == 1 ? "1 Group" : "\(groups) Groups"]
        if c.thisComputer, model.sharing.groups > 0 {
            lines.append(model.sharing.groups == 1 ? "Sharing 1 Group" : "Sharing \(model.sharing.groups) Groups")
        }
        lines.append("Key \(c.fingerprint)")
        return lines.joined(separator: "\n")
    }

    @ViewBuilder
    private func menu(_ c: Computer) -> some View {
        Button(c.thisComputer ? "New Group on This Mac" : "New Group on \(c.name)") { Task { await model.newGroup(on: c.thisComputer ? model.myUserID : c.userID) } }
            .disabled(!c.online)
        NewAgentTabItems(model: model, computerID: c.thisComputer ? "" : c.userID, computerName: c.thisComputer ? "This Mac" : c.name, shortcuts: false)
            .disabled(!c.online)
        Button(c.thisComputer ? "Find Session on This Mac…" : "Find Session on \(c.name)…") { PaletteState.shared.open(.sessions, computer: c.thisComputer ? "" : c.userID) }
            .disabled(!c.online)
        if model.screenComputers.contains(where: { $0.userID == c.userID }) {
            Button(c.thisComputer ? "Show Screen of This Mac" : "Show Screen of \(c.name)") {
                ScreenViewerUI.shared.open(model, computerID: c.userID, name: c.thisComputer ? "This Mac" : c.name)
            }
        }
        Divider()
        Button("Icon…") { LinkUI.shared.customise(c) }
            .disabled(!c.online)
        ColourMenu(model: model, computer: c)
            .disabled(!c.online)
        if c.thisComputer, model.sharing.groups > 0 {
            Button("Stop All Sharing…") { confirmStop = true }
        }
        if c.needsAttention, let addr = c.addresses.first {
            Button("Link \(c.name) Again…") { LinkUI.shared.open(link: addr) }
        }
        if c.needsLinking {
            Button("Remove \(c.name) from This Mac") { Task { await model.unlinkComputer(c.userID, forget: true) } }
            Button("Unlink \(c.name) from All Your Computers…") { LinkUI.shared.askUnlink(c) }
        } else if !c.thisComputer || model.hasLinkedComputers {
            Button(c.thisComputer ? "Unlink This Mac…" : "Unlink \(c.name)…") { LinkUI.shared.askUnlink(c) }
        }
        Divider()
        Button("Link a Computer…") { LinkUI.shared.open() }
    }
}

enum UnlinkPlace { case window, settings }

extension View {
    /// Asks before unlinking LinkUI's computer, when it was asked here
    /// (place): the one confirmation, from the footer, palette or Settings.
    func unlinkConfirmation(_ model: AppModel, in place: UnlinkPlace = .window) -> some View {
        let ui = LinkUI.shared
        return confirmationDialog(ui.unlinking.map { $0.thisComputer ? "Unlink this Mac from your other computers?" : "Unlink \($0.name)?" } ?? "",
                                  isPresented: Binding(get: { ui.unlinking != nil && ui.unlinkingIn == place }, set: { if !$0 { ui.unlinking = nil } })) {
            Button("Unlink", role: .destructive) {
                if let c = ui.unlinking { Task { await model.unlinkComputer(c.userID) } }
            }
        } message: {
            Text(ui.unlinking?.thisComputer == true
                 ? "Your other computers' Groups stop showing here, and this Mac's there."
                 : ui.unlinking?.needsLinking == true
                 ? "For a lost or stolen computer: every computer of yours refuses it for good. To forget it on this Mac only, use Remove from This Mac."
                 : "It's unlinked from all your computers: its Groups stop showing on them, and theirs on it.")
        }
    }
}

/// A computer's icon in Settings ▸ Devices: click it to pick its icon and
/// colour (in a popover).
struct ComputerLookButton: View {
    let model: AppModel
    let computer: Computer
    /// A titled button ("Icon…"), rather than the icon itself.
    var titled = false
    @State private var picking = false

    var body: some View {
        Group {
            if titled {
                Button("Icon…") { picking = true }
            } else {
                Button { picking = true } label: {
                    ComputerIcon(computer, size: 20, weight: .regular)
                        .opacity(computer.online ? 1 : 0.6)
                        .frame(width: 32, height: 32)
                        .background(Color.primary.opacity(picking ? 0.1 : 0), in: RoundedRectangle(cornerRadius: 7))
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }
        }
        .disabled(!computer.online)
        .help(computer.online ? "Its icon, in its colour, on all your computers" : "\(computer.name) is offline: its icon is set there")
        .accessibilityLabel("Icon of \(computer.name)")
        .popover(isPresented: $picking, arrowEdge: .trailing) {
            ComputerLookPicker(model: model, userID: computer.userID)
        }
    }
}

/// A computer's colour, as a menu: each in its colour, the one it has
/// ticked, and those other computers have shown but not offered (each has
/// its own).
struct ColourMenu: View {
    let model: AppModel
    let computer: Computer
    var title = "Colour"

    var body: some View {
        Menu(title) {
            ForEach(computerTints, id: \.self) { t in
                let owner = model.tintOwner(t, except: computer.userID)
                Toggle(isOn: Binding(get: { t.caseInsensitiveCompare(computer.tint) == .orderedSame || (t == neutralTint && computer.tint.isEmpty) },
                                     set: { if $0 { Task { await model.setTint(t, of: computer.userID) } } })) {
                    Label {
                        Text(owner.map { "\(tintName(t)) (\($0.thisComputer ? "this Mac" : $0.name))" } ?? tintName(t))
                    } icon: {
                        Image(nsImage: swatchImage(t))
                    }
                }
                .disabled(owner != nil)
            }
            Divider()
            Button("Other…") { LinkUI.shared.customise(computer) }
        }
    }
}

/// A colour's name in the menu.
func tintName(_ hex: String) -> String {
    if hex == neutralTint { return "Default" }
    return ["#2563EB": "Blue", "#7C3AED": "Purple", "#15803D": "Green", "#C2410C": "Orange", "#DB2777": "Pink",
     "#0891B2": "Teal", "#A16207": "Amber", "#4F46E5": "Indigo"][hex.uppercased()] ?? hex
}

/// Settings ▸ Devices ▸ Your Computers.
struct YourComputersSection: View {
    @Bindable var model: AppModel
    /// Each row's last column (This Mac, Unlink…, Remove), by computer.
    @State private var actionWidths: [String: CGFloat] = [:]
    private var actionWidth: CGFloat {
        model.computers.compactMap { actionWidths[$0.userID] }.max() ?? 0
    }

    var body: some View {
        Section {
            if !model.computersNote.isEmpty {
                Label(model.computersNote, systemImage: "info.circle")
                    .font(.callout)
                    .foregroundStyle(.secondary)
            }
            if !model.hasLinkedComputers && !model.computers.contains(where: { $0.needsAttention }) {
                Text("Linked computers (Macs, or Linux running hmkd) show each other's Groups.")
                    .foregroundStyle(.secondary)
            }
            Group {
                // This Mac always (its icon can be picked before anything's
                // linked); the others once linked.
                ForEach(model.computers.filter { $0.thisComputer || model.hasLinkedComputers || $0.needsAttention }, id: \.userID) { c in
                    HStack(spacing: 12) {
                        ComputerLookButton(model: model, computer: c)
                        VStack(alignment: .leading, spacing: 1) {
                            Text(c.name).fontWeight(.semibold)
                            Text(detail(c)).font(.callout).foregroundStyle(.secondary)
                        }
                        Spacer()
                        Text(c.fingerprint).font(.caption.monospaced()).foregroundStyle(.secondary)
                        ComputerLookButton(model: model, computer: c, titled: true)
                        // The last column is as wide as the widest row's, so
                        // the keys and Icon… buttons line up down the list.
                        HStack(spacing: 12) {
                            if c.thisComputer {
                                Text("This Mac").foregroundStyle(.secondary)
                            } else {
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
                        .fixedSize()
                        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { actionWidths[c.userID] = $0 }
                        .frame(minWidth: actionWidth, alignment: .trailing)
                    }
                }
            }
            HStack {
                Spacer()
                if model.hasLinkedComputers {
                    Button("Unlink This Mac…") { if let me = model.thisComputer { LinkUI.shared.askUnlink(me, in: .settings) } }
                }
                Button("Link a Computer…") { LinkUI.shared.open() }
            }
        } header: {
            Text("Your Computers")
        } footer: {
            Text("Unlinking one here unlinks it everywhere.")
                .font(.caption)
                .foregroundStyle(.secondary)
        }
        .unlinkConfirmation(model, in: .settings)
    }

    private func detail(_ c: Computer) -> String {
        var s = c.status
        if !c.thisComputer, c.linkedUnixMs > 0 {
            s += " · linked " + Date(timeIntervalSince1970: Double(c.linkedUnixMs) / 1000).formatted(date: .abbreviated, time: .omitted)
        }
        return s
    }
}

extension LinkRequest {
    /// "studio · alex@example.com": the Tailscale host and login it came
    /// from (checked to be your own), nil if not known.
    /// "You unlinked it on 3 Nov 2026": a computer you unlinked (lost,
    /// stolen?) asking to be linked again. nil if it never was.
    var unlinkedWarning: String? {
        guard unlinkedUnixMs > 0 else { return nil }
        let on = Date(timeIntervalSince1970: Double(unlinkedUnixMs) / 1000).formatted(date: .abbreviated, time: .omitted)
        let by = unlinkedBy.isEmpty ? "" : ", as \(unlinkedBy) asked"
        return "You unlinked \(name) on \(on)\(by). Link it again only if it's back with you."
    }

    var tailscaleSource: String? {
        guard !tailscaleHost.isEmpty else { return nil }
        return tailscaleLogin.isEmpty ? tailscaleHost : "\(tailscaleHost) · \(tailscaleLogin)"
    }

    /// "On Tailscale: studio · alex@example.com", or, from another network,
    /// "From 192.168.1.30 on Wi-Fi". nil if neither is known.
    var origin: String? {
        if let ts = tailscaleSource { return "On Tailscale: \(ts)" }
        return source.isEmpty ? nil : "From \(source)"
    }
}

/// "studio.local" from "studio.local:7433", "fd00::1" from "[fd00::1]:7433".
func hostOnly(_ address: String) -> String {
    if address.hasPrefix("["), let end = address.firstIndex(of: "]") {
        return String(address[address.index(after: address.startIndex)..<end])
    }
    let parts = address.split(separator: ":", omittingEmptySubsequences: false)
    return parts.count == 2 ? String(parts[0]) : address
}

/// The sidebar with a computer that connects out only chosen in the footer:
/// its Groups never show here, and why.
struct OutOnlyNotice: View {
    let model: AppModel
    let computer: Computer

    var body: some View {
        ContentUnavailableView {
            Label { Text("No Groups from \(computer.name)") } icon: { ComputerIcon(computer, size: 28, weight: .regular) }
        } description: {
            Text(model.outOnlyExplanation(computer, here: "this Mac"))
        }
        .padding(.horizontal, 8)
    }
}
