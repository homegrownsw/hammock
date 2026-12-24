import CryptoKit
import HammockKit
import Network
import SwiftUI

@main
struct HammockIOSApp: App {
    @UIApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @State private var session: Session
    @AppStorage("appearance") private var appearance = "system"
    @AppStorage(PhoneTheme.prefKey) private var themePref = ""

    init() {
        BundledFonts.register()
        PhoneTheme.migrate()
        let s = Session()
        _session = State(initialValue: s)
        // Here, not in a view: a notification's answer can launch the app in
        // the background, where no window comes up, and needs it all the same.
        Push.shared.session = s
        // The watch's asks wake the app in the background too (WatchBridge).
        WatchBridge.shared.session = s
        // A conversation page loaded ahead, for the first agent view opened.
        Task { @MainActor in AgentViewWarmup.start() }
        // Tips paid for away from Settings ▸ Tip Jar are finished whenever they arrive.
        Task { @MainActor in TipJar.shared.listen() }
    }

    var body: some Scene {
        WindowGroup {
            RootView(session: session)
                .appLock()  // Settings ▸ Privacy
                .hammockAppearance(appearance)
                // A link could come from anywhere: ask before pairing.
                .onOpenURL { url in
                    // A Live Activity's or the Needs You widget's: what it shows.
                    if let target = HammockURL.target(url) { session.open(target) } else { session.offer(url.absoluteString) }
                }
                .sheet(item: $session.offered) { PairConfirmSheet(session: session, offer: $0) }
                // Settings ▸ Theme (by default, the Mac's) colours the whole app.
                .phoneTheme(PhoneTheme.resolve(pref: themePref, host: session.model?.hostTheme))
                .onChange(of: !session.hosts.isEmpty, initial: true) { _, paired in QuickActions.shared.offer(paired) }
                .onChange(of: session.model?.hostTheme) { PhoneTheme.remember($1) }
                // The Live Activities' too, even those the Mac starts by push.
                .onChange(of: themePref, initial: true) {
                    if LiveAccent.save(PhoneTheme.liveAccent(pref: $1)) { LiveActivities.shared.redraw() }
                }
        }
    }
}

/// Owns the paired Macs (this device's key for each) and the live model of
/// the one being shown.
@MainActor
@Observable
final class Session {
    private(set) var model: AppModel?
    private(set) var host: StoredHost?
    private(set) var hosts: [StoredHost] = []
    /// A Mac being paired while another is shown: it takes over once paired
    /// if pendingSwitches, else it's only added to the list.
    private(set) var pending: AppModel?
    private var pendingSwitches = true
    var pairingError: String?
    /// A pairing link opened from outside the app, waiting for a yes.
    var offered: PairOffer?

    init() {
        #if DEBUG
        // Dev aid: straight into the demo (DemoMac), nothing paired or stored.
        if DemoMac.launchedInto {
            startDemo()
            return
        }
        #endif
        let stored = IdentityStore.load()
        hosts = stored.hosts
        if let h = hosts.first(where: { $0.id == stored.active }) ?? hosts.first {
            host = h
            model = connect(h, secret: nil)
        } else if let code = ProcessInfo.processInfo.environment["HMK_PAIR_CODE"] {
            // Dev aid: simctl launch with SIMCTL_CHILD_HMK_PAIR_CODE=… pairs
            // without the system "Open in Hammock?" prompt.
            pair(with: code)
        }
    }

    /// A `hammock://pair/…` link opened from elsewhere: asks first (see
    /// PairConfirmSheet).
    func offer(_ code: String) {
        guard let p = Pairing(code: code) else {
            pairingError = "That doesn't look like a Hammock pairing code."
            return
        }
        offered = PairOffer(code: code, pairing: p)
    }

    /// Pairs using a `hammock://pair/…` link or code from the Mac. With a Mac
    /// already shown, it stays until the new one has paired, and then only
    /// gives way to it if switching.
    func pair(with code: String, switching: Bool = true) {
        guard let p = Pairing(code: code) else {
            pairingError = "That doesn't look like a Hammock pairing code."
            return
        }
        guard !p.addresses.isEmpty else {
            pairingError = "The computer didn't include an address. Is remote access on there, with a network chosen (Hammock ▸ Settings ▸ Remote Access on a Mac, hmk remote networks on a server)?"
            return
        }
        cancelPairing() // the last code's, refused or not answering
        pairingError = p.remoteEnabled ? nil
            : "Turn on “Allow paired devices to connect” in Hammock ▸ Settings ▸ Remote Access on your Mac (on a server: hmk remote on), then try again."
        // The code lists every address the Mac listens on; pair over the
        // first this phone can reach (a local network's only while on it).
        let candidates = RemoteCandidates.ordered(p.addresses, lanSubnets: p.lanSubnets, lastWorked: nil,
                                                  localIPs: RemoteCandidates.interfaceAddresses())
        let token = UUID()
        probe = token
        Task {
            let address = await Self.firstReachable(candidates)
            guard probe == token else { return } // cancelled, or another code since
            probe = nil
            guard let address else {
                pairingError = "Can't reach the computer. Is remote access on there, and is this iPhone on one of its networks (the same Wi‑Fi, Tailscale or your VPN)?"
                return
            }
            pair(p, address: address, switching: switching)
        }
    }

    /// The pairing still finding a reachable address, if any.
    private var probe: UUID?

    /// The pairing begun last, until it's finished.
    private var unfinished: AppModel? { pending ?? (host?.deviceID == nil ? model : nil) }

    /// Why it hasn't: its code refused (used, or out of date), or the
    /// computer not answering.
    var pairingProblem: String? {
        guard probe == nil, let m = unfinished else { return nil }
        return m.lastError ?? m.linkError ?? (m.unreachable ? "The computer isn't answering." : nil)
    }

    /// One's being tried, with nothing wrong so far: another code waits for it.
    var isPairing: Bool { probe != nil || (unfinished != nil && pairingProblem == nil) }

    private func pair(_ p: Pairing, address: String, switching: Bool) {
        let h = StoredHost(hostName: p.hostName, address: address, certSHA256: p.certSha256,
                           deviceID: nil, privateKey: Curve25519.Signing.PrivateKey().rawRepresentation,
                           addresses: p.addresses, lanSubnets: p.lanSubnets)
        pending?.stop()
        if model == nil {
            host = h
            model = connect(h, secret: p.secret)
        } else {
            pendingSwitches = switching
            pending = connect(h, secret: p.secret)
        }
    }

    /// The first of `addresses` ("host:port") to take a connection, tried
    /// at once (each a moment after the last, in order), each given a few
    /// seconds.
    private static func firstReachable(_ addresses: [String]) async -> String? {
        await withTaskGroup(of: String?.self) { group in
            for (i, a) in addresses.enumerated() {
                group.addTask {
                    if i > 0 { try? await Task.sleep(for: .milliseconds(250 * i)) }
                    if Task.isCancelled { return nil }
                    return await reachable(a) ? a : nil
                }
            }
            for await a in group {
                if let a {
                    group.cancelAll()
                    return a
                }
            }
            return nil
        }
    }

    private static func reachable(_ address: String) async -> Bool {
        guard let u = URL(string: "tcp://\(address)"), let host = u.host, let port = u.port.flatMap({ NWEndpoint.Port(rawValue: UInt16($0)) })
        else { return false }
        let conn = NWConnection(host: NWEndpoint.Host(host), port: port, using: .tcp)
        let q = DispatchQueue(label: "hammock.probe")
        final class Once: @unchecked Sendable { var done = false } // touched only on q
        let once = Once()
        return await withCheckedContinuation { cont in
            let finish: @Sendable (Bool) -> Void = { ok in
                guard !once.done else { return }
                once.done = true
                conn.cancel()
                cont.resume(returning: ok)
            }
            conn.stateUpdateHandler = { state in
                switch state {
                case .ready: finish(true)
                case .failed, .waiting, .cancelled: finish(false)
                default: break
                }
            }
            conn.start(queue: q)
            q.asyncAfter(deadline: .now() + 4) { finish(false) }
        }
    }

    /// Stops a pairing that hasn't finished.
    func cancelPairing() {
        probe = nil
        if let pending {
            pending.stop()
            self.pending = nil
        } else if let model, host?.deviceID == nil {
            model.stop()
            self.model = nil
            host = nil
        }
    }

    /// Shows another paired Mac.
    /// What this iPhone calls itself to its Macs (Devices ▸ Name): iOS only
    /// tells apps "iPhone", so it's yours to set.
    static var deviceName: String {
        get { UserDefaults.standard.string(forKey: "deviceName").flatMap { $0.isEmpty ? nil : $0 } ?? UIDevice.current.name }
        set { UserDefaults.standard.set(newValue.trimmingCharacters(in: .whitespacesAndNewlines), forKey: "deviceName") }
    }

    /// The Mac shown says what kind it is: kept for its icon in the list.
    func noteKind(_ kind: String) {
        guard !kind.isEmpty, let h = host, h.kind != kind, let i = hosts.firstIndex(where: { $0.id == h.id }) else { return }
        hosts[i].kind = kind
        host?.kind = kind
        persist()
    }

    /// The demo is shown (DemoMac): a made-up Mac, nothing paired or stored.
    var isDemo: Bool { model?.standIn != nil }

    /// The Mac shown, by name ("Studio", not "Studio.local").
    var hostShortName: String {
        let n = host?.hostName.replacingOccurrences(of: ".local", with: "") ?? ""
        return n.isEmpty ? "your Mac" : n
    }

    /// Shows the demo, in place of any Mac shown.
    func startDemo() {
        model?.stop()
        host = StoredHost(hostName: "MacBook", address: "", certSHA256: "demo", deviceID: "sample", privateKey: Data())
        let demo = DemoMac()
        let m = AppModel(standIn: demo, clientKind: "ios")
        #if DEBUG
        DemoMac.debugLink(demo, m)
        #endif
        m.start()
        model = m
    }

    /// Leaves the demo: for a paired Mac if there is one, else pairing.
    func endDemo() {
        guard isDemo else { return }
        model?.stop()
        model = nil
        host = nil
        if let next = hosts.first { show(next) }
    }

    /// Renamed: the Mac shown hears it now (it's sent as the phone signs in).
    func renamed() {
        guard let h = host, h.deviceID != nil, pending == nil, !isDemo else { return }
        model?.stop()
        model = connect(h, secret: nil)
    }

    /// A hammock:// link into the app (a Live Activity, the Needs You
    /// widget): its Mac shown, and its pane or Needs You opened.
    func open(_ target: HammockURL.Target) {
        let host: String
        switch target {
        case .pane(let h, _), .needsYou(let h): host = h
        }
        if let h = hosts.first(where: { $0.id.lowercased() == host.lowercased() }) { show(h) }
        switch target {
        case .pane(_, let pane): Push.shared.openPane = pane
        case .needsYou: Push.shared.openNeedsYou = true
        }
    }

    func show(_ h: StoredHost) {
        guard h.id != host?.id else { return }
        model?.stop()
        host = h
        model = connect(h, secret: nil)
        persist()
    }

    /// Forgets a Mac (it can be paired again with a new code).
    func forget(_ h: StoredHost) {
        // The relay turns it away, as the Mac may not hear (stopPushes).
        if let tag = PushKeys.senderTag(for: h.id) { Push.shared.turnAway(tag) }
        PushKeys.forget(h.id) // it can't send this phone anything readable now
        let shown = h.id == host?.id ? model : nil
        hosts.removeAll { $0.id == h.id }
        if h.id == host?.id {
            model = nil // stopped once it's told the Mac (stopPushes)
            host = nil
            if let next = hosts.first { show(next) }
        }
        persist()
        stopPushes(from: h, over: shown)
    }

    /// Asks a Mac being forgotten to stop pushing to this phone (it would
    /// go on sending notifications nothing here can read), over the
    /// connection to it if it was shown, else a brief one of its own. Only
    /// if it can be reached soon: forgetting doesn't wait for it. One out
    /// of reach is turned away by the relay instead (Push.turnAway).
    private func stopPushes(from h: StoredHost, over shown: AppModel?) {
        guard h.deviceID != nil, shown?.standIn == nil else {
            shown?.stop()
            return
        }
        let m = shown ?? AppModel(remote: identity(h, secret: nil), clientKind: "ios")
        if shown == nil { m.start() }
        Task {
            for _ in 0..<50 where !m.connected { try? await Task.sleep(for: .milliseconds(200)) }
            if m.connected { await Push.shared.unregister(m) }
            m.stop()
        }
    }

    /// A connection of its own to a paired Mac, not shown (to answer its
    /// notification from the lock screen without changing the Mac shown).
    /// The caller stops it.
    func briefConnection(to h: StoredHost) -> AppModel? {
        guard h.deviceID != nil else { return nil }
        let m = AppModel(remote: identity(h, secret: nil), clientKind: "ios")
        m.onResolved = { ids in Push.shared.withdraw(ids, host: h.id) }
        m.start()
        return m
    }

    private func persist() { IdentityStore.save(StoredHosts(hosts: hosts, active: host?.id)) }

    private func identity(_ h: StoredHost, secret: Data?) -> RemoteIdentity {
        RemoteIdentity(address: h.address, addresses: h.addresses ?? [h.address], lanSubnets: h.lanSubnets ?? [],
                       certSHA256: h.certSHA256, deviceID: h.deviceID, privateKey: h.privateKey,
                       pairingSecret: secret, deviceName: Self.deviceName, platform: "ios")
    }

    private func connect(_ h: StoredHost, secret: Data?) -> AppModel {
        let m = AppModel(remote: identity(h, secret: secret), clientKind: "ios")
        m.onPaired = { [weak self, weak m] deviceID in
            // Cancelled just as it was answered: not taken up.
            guard let self, let m, self.pending === m || self.model === m else { return }
            var paired = h
            paired.deviceID = deviceID
            self.hosts.removeAll { $0.id == paired.id }
            self.hosts.append(paired)
            self.pairingError = nil
            if self.pending === m {
                self.pending = nil
                guard self.pendingSwitches else {
                    // Added to the list; the Mac shown stays shown. It
                    // learns where to push first, while still connected
                    // (a Mac shown learns as it connects: RootView).
                    self.persist()
                    Task {
                        await Push.shared.register(m, host: paired.id)
                        m.stop()
                    }
                    return
                }
                self.model?.stop()
                self.model = m
            }
            self.host = paired
            self.persist()
        }
        // Dealt with (here, on the Mac or anywhere else): its notification
        // goes from Notification Center, as on the Mac. While the app isn't
        // running a silent push does it, when iOS lets it through
        // (DeliveredNotes.clear); otherwise reconciling on connect does.
        m.onResolved = { ids in Push.shared.withdraw(ids, host: h.id) }
        m.onFullState = { [weak m] in
            guard let m else { return }
            Push.shared.reconcile(m, host: h.id)
        }
        // Renamed on the Mac (Settings ▸ Sharing): the list and title follow.
        m.onHostName = { [weak self] name in
            guard let self, let i = self.hosts.firstIndex(where: { $0.id == h.id }), self.hosts[i].hostName != name else { return }
            self.hosts[i].hostName = name
            if self.host?.id == h.id { self.host?.hostName = name }
            self.persist()
        }
        // Where the Mac is now: kept, so the next connection finds it
        // even if its local network's address has changed since.
        m.onRemoteAddresses = { [weak self] id in
            guard let self, let i = self.hosts.firstIndex(where: { $0.id == h.id }) else { return }
            var updated = self.hosts[i]
            updated.address = id.address
            updated.addresses = id.addresses
            updated.lanSubnets = id.lanSubnets
            guard updated != self.hosts[i] else { return }
            self.hosts[i] = updated
            if self.host?.id == h.id {
                self.host?.address = id.address
                self.host?.addresses = id.addresses
                self.host?.lanSubnets = id.lanSubnets
            }
            self.persist()
        }
        m.start()
        return m
    }
}

/// A Hammock Key request, for .sheet(item:).
struct PendingKeyRequest: Identifiable {
    let request: HammockKeyRequest
    var id: String { request.id }
}

/// A pairing link waiting for a yes.
struct PairOffer: Identifiable {
    let code: String
    let pairing: Pairing
    var id: String { code }
    var name: String { pairing.hostName.replacingOccurrences(of: ".local", with: "") }
}

/// Asks before pairing with a Mac from a link opened outside the app (one
/// you didn't scan or paste here), showing which Mac it is.
struct PairConfirmSheet: View {
    let session: Session
    let offer: PairOffer
    @Environment(\.dismiss) private var dismiss
    @State private var started = false

    /// This device's id on that Mac: a new one once pairing has finished.
    private var deviceID: String? { session.hosts.first { $0.id == offer.pairing.certSha256 }?.deviceID }
    @State private var deviceIDBefore: String?
    private var paired: Bool { started && deviceID != nil && deviceID != deviceIDBefore }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    VStack(spacing: 8) {
                        Image(systemName: "desktopcomputer").font(.system(size: 40)).foregroundStyle(.tint)
                        Text("Pair with \(offer.name.isEmpty ? "this computer" : offer.name)?").font(.title3.bold()).multilineTextAlignment(.center)
                        Text("This iPhone will connect to it to show its terminals and agents.")
                            .font(.callout).foregroundStyle(.secondary).multilineTextAlignment(.center)
                    }
                    .frame(maxWidth: .infinity)
                    .listRowBackground(Color.clear)
                }
                Section {
                    LabeledContent("Address", value: offer.pairing.addresses.first ?? "None")
                    LabeledContent("Certificate") {
                        Text(offer.pairing.shortFingerprint).font(.system(.body, design: .monospaced))
                    }
                } footer: {
                    Text("Only pair if you just asked this computer for a pairing code.")
                }
                if started {
                    Section {
                        if let error = session.pairingError ?? (session.pending ?? session.model)?.lastError {
                            Text(error).foregroundStyle(.red)
                        } else {
                            Label("Pairing…", systemImage: "antenna.radiowaves.left.and.right").foregroundStyle(.secondary)
                        }
                    }
                }
            }
            .themedScreenBackground()
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") {
                        if started, !paired { session.cancelPairing() }
                        dismiss()
                    }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Pair") {
                        deviceIDBefore = deviceID
                        started = true
                        // Added to your Macs; shown only if none was.
                        session.pair(with: offer.code, switching: false)
                    }
                    .disabled(started)
                }
            }
        }
        .presentationDetents([.medium, .large])
        .interactiveDismissDisabled(started && !paired)
        .onChange(of: deviceID) { if paired { dismiss() } }
    }
}

/// The Needs You widget and the watch, following the Mac shown. A view of
/// its own, drawing nothing: what they read (every pane) changes several
/// times a second while agents work, and only this view is evaluated again
/// for it, not the root's.
private struct ShownMacFollowers: View {
    let model: AppModel
    let session: Session

    var body: some View {
        Color.clear
            .frame(width: 0, height: 0)
            .accessibilityHidden(true)
            .onChange(of: model.needsYouItems(host: session.host?.id.lowercased() ?? ""), initial: true) { _, items in
                guard let h = session.host, model.connected, !session.isDemo else { return }
                let badge = model.badgeCount
                NeedsYouStore.update { s in
                    var s = s.replacing(host: h.id.lowercased(), with: items)
                    s.badge = badge
                    return s
                }
            }
            // The watch's complications and list follow the agents' states
            // (with Hammock on a paired watch only).
            .onChange(of: WatchBridge.shared.watchAppInstalled ? WatchSnapshots.signature(model) : [], initial: true) { _, _ in
                guard model.connected, !session.isDemo else { return }
                WatchBridge.shared.shownMacChanged()
            }
    }
}

struct RootView: View {
    let session: Session
    @Environment(\.scenePhase) private var scenePhase

    /// The Hammock Key request to show: one waiting, if this phone may approve
    /// it and you haven't closed its sheet.
    private func keyRequest(_ model: AppModel) -> PendingKeyRequest? {
        guard let me = session.host?.deviceID, model.hammockKey.approvers.contains(where: { $0.deviceID == me }) else { return nil }
        return model.hammockKeyRequests.first { !Push.shared.keyDismissed.contains($0.id) }.map(PendingKeyRequest.init)
    }

    var body: some View {
        // Removed on the Mac: it stopped trying; pair again (it gives way
        // to the new connection once paired).
        if let model = session.model, model.unpaired {
            RemovedView(session: session)
        } else if let model = session.model, session.host?.deviceID != nil || model.connected {
            CockpitView(model: model, session: session)
                .renamePaneAlert(model: model)
                // In the demo, what would change the Mac says it needs one.
                .alert("This Needs Your Mac", isPresented: Binding(
                    get: { session.isDemo && model.lastError == DemoMac.needsMac },
                    set: { if !$0 { model.lastError = nil } }
                )) {
                    Button("Pair Your Mac") { session.endDemo() }
                    Button("OK", role: .cancel) {}
                } message: {
                    Text("This is a demo with a made-up Mac. Pair your own to start agents, open tabs and run tasks.")
                }
                // Suspended a while, or moved networks meanwhile: the link
                // may look up but be dead. Checked, and redialled if so.
                .onChange(of: scenePhase) { _, phase in
                    model.setAway(phase == .background)
                    if phase == .active { model.checkConnection() }
                }
                // Panes' video goes on a while with the app away.
                .onChange(of: scenePhase, initial: true) { _, phase in VideoGrace.shared.phase(phase) }
                // Each Mac learns where to push when it's shown, and this
                // phone's approval key for its Hammock Key.
                // Live Activities (with Hammock open: the Mac starts them by
                // push otherwise), and the Needs You widget.
                .onChange(of: model.liveActivity, initial: true) { _, c in
                    guard let h = session.host, model.connected, !session.isDemo else { return }
                    LiveActivities.shared.apply(c, host: h.id, mac: h.hostName)
                }
                .background { ShownMacFollowers(model: model, session: session) }
                .onChange(of: model.connected, initial: true) { _, on in
                    guard on else { return }
                    Task { await Push.shared.registerWithMac() }
                    if let key = ApprovalKey.publicKey() { model.sendApprovalKey(key) }
                    DemoMac.reportSettled()
                    #if DEBUG
                    DemoDirector.start(model)
                    #endif
                }
                .sheet(item: Binding(get: { keyRequest(model) }, set: { r in
                    // Closed without an answer: not shown again (the one on screen).
                    if r == nil, let id = Push.shared.keyShown { Push.shared.keyDismissed.insert(id) }
                })) { r in
                    HammockKeyApprovalSheet(model: model, request: r.request, hostName: session.host?.hostName ?? "your Mac",
                                         approveNow: Push.shared.approveKey == r.id)
                        .onAppear {
                            Push.shared.keyShown = r.id
                            if Push.shared.approveKey == r.id { Push.shared.approveKey = nil }
                        }
                }
        } else {
            PairingView(session: session)
        }
    }
}
