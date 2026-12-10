import HammockKit
import SwiftUI

/// A simulator pane on the phone: the Mac's simulator as live video
/// (MediaStream, H.264 over QUIC), with screenshots a few times a second
/// until the video plays or while it's down, driven by taps, swipes, typing
/// and its Home and Lock buttons.
struct SimulatorScreen: View {
    let model: AppModel
    let paneID: String
    let active: Bool
    /// View only (a shared Group without Drive): shown, not driven.
    var canDrive = true

    @State private var image: UIImage?
    @State private var points = CGSize(width: 402, height: 874) // the device's screen

    /// Each pane's last screenshot (and its screen's size) this run: shown
    /// at once when the pane comes back (a swipe or a tap on its pill
    /// slides it in), until its video or a new screenshot comes.
    @MainActor private static var lastShot: [String: (image: UIImage, points: CGSize)] = [:]

    init(model: AppModel, paneID: String, active: Bool, canDrive: Bool = true) {
        self.model = model
        self.paneID = paneID
        self.active = active
        self.canDrive = canDrive
        if let last = MainActor.assumeIsolated({ Self.lastShot[paneID] }) {
            _image = State(initialValue: last.image)
            _points = State(initialValue: last.points)
        }
    }
    @State private var failed = false
    @State private var typing = false
    @State private var text = ""
    @State private var dragStart: Date?
    @State private var stream: MediaStream?
    @State private var playing = false
    @State private var videoPixels: CGSize?
    @State private var pinch: (start: Date, anchor: UnitPoint, scale: CGFloat)?
    @State private var pinched = false // the drag that came with a pinch isn't a swipe
    @State private var shot: SimulatorShot? // a screenshot to share
    @State private var shooting = false
    /// The device filling the phone, the app's bars and the status bar
    /// hidden; a touch with three fingers shows its controls for a moment.
    @State private var fullScreen = false
    @State private var controls = false
    @State private var controlsUsed = 0 // a press keeps the controls up a little longer
    @State private var hint = false
    @State private var threeFingered = false // nor is it a pinch

    private var pane: Pane? { model.panes[paneID] }
    /// An Apple TV: no touch screen. A tap is its remote's Select, a swipe
    /// moves focus, and its remote's buttons are in the bars.
    private var isTV: Bool { model.isTVSimulator(paneID) }
    private var isAndroidPhone: Bool { model.isAndroidPhone(paneID) }
    @Environment(\.inPaneStrip) private var inStrip
    @Environment(\.paneChrome) private var chrome
    @Environment(\.paneTabMenu) private var tabMenu
    @Environment(\.phoneTheme) private var theme
    /// A real iPhone or iPad (a Device pane), not a simulator.
    private var physical: Bool { pane?.devicePhysical == true }
    /// What it's called to people: a Device pane's never a simulator.
    private var noun: String { physical ? "Device" : "Simulator" }

    var body: some View {
        VStack(spacing: 12) {
            if let driver = pane?.deviceDriver, pane?.hasDeviceDriver == true { driverBar(driver) }
            // Left empty while full screen has the video: the stream's
            // layer can be in only one view, and comes back to a new one.
            if fullScreen { Color.clear } else { surface.pinNotes(model: model, paneID: paneID) }
            // With the pane strip: the buttons above it, not in the
            // system's bar under it.
            if inStrip {
                InlinePaneControls { Group { deviceButtons }.disabled(!canDrive) }
            }
        }
        .padding(.horizontal)
        .preference(key: PaneLoading.self, value: !playing && image == nil && !failed && pane?.deviceStatus == nil)
        .background { if chrome { Color.clear.navigationTitle(pane.map { $0.title.isEmpty ? noun : $0.title } ?? noun) } }
        // The system's bar, not one of our own: at the bottom of an iPhone,
        // down the side of iPhone Duo (where it leaves the device its
        // height, and keeps out of the fold).
        .toolbar {
            if !inStrip {
                ToolbarItemGroup(placement: .bottomBar) { Group { deviceButtons }.disabled(!canDrive) }
            }
        }
        // Full screen, and a screenshot to share.
        .toolbar {
            if chrome {
                ToolbarItemGroup(placement: .topBarTrailing) {
                    Button("Full Screen", systemImage: "arrow.up.left.and.arrow.down.right") { enterFullScreen() }
                    PinNotesButton(paneID: paneID)
                    screenshotButton
                    // The tab's … menu, after these (PaneScreen leaves it to us),
                    // with a Device pane's own first.
                    if tabMenu != nil || physical {
                        Menu {
                            if physical {
                                Toggle("Agents Can Ask to Use This Device", systemImage: "sparkles", isOn: Binding(
                                    get: { pane?.deviceAgents == true },
                                    set: { on in Task { _ = await model.simulatorCall(paneID, "agents", ["on": on]) } }))
                                if tabMenu != nil { Divider() }
                            }
                            tabMenu
                        } label: { Image(systemName: "ellipsis.circle") }
                            .accessibilityLabel(tabMenu != nil ? "Tab Actions" : "Device Actions")
                    }
                }
            }
        }
        // Presented over everything, not this screen made bigger: a pushed
        // screen can't hide the status bar.
        .fullScreenCover(isPresented: $fullScreen) {
            surface
                .ignoresSafeArea()
                .background(Color.black.ignoresSafeArea())
                .gesture(ThreeFingerTouch(began: threeFingers, ended: { settle() }))
                .overlay(alignment: .bottom) { fullScreenControls }
                // Shaking the phone shows them too.
                .onReceive(NotificationCenter.default.publisher(for: UIWindow.didShake)) { _ in
                    guard !controls else { return }
                    withAnimation { controls = true }
                    controlsUsed += 1
                }
                .task(id: controlsUsed) {
                    guard controls else { return }
                    try? await Task.sleep(for: .seconds(hint ? 5 : 4))
                    withAnimation { controls = false; hint = false }
                }
                .statusBarHidden()
                .persistentSystemOverlays(.hidden)
                // A swipe up from the bottom is the device's own (its
                // Home), not this app's: iOS's needs a second.
                .defersSystemGestures(on: .all)
                .modifier(Prompts(screen: self, inCover: true))
        }
        .modifier(Prompts(screen: self, inCover: false))
        .onChange(of: isTV) { sizeFromVideo() }
        .onChange(of: pane?.deviceScale) { sizeFromVideo() }
        .whileShown(active) {
            await withTaskGroup(of: Void.self) { g in
                g.addTask { await watchVideo() }
                g.addTask { await watch() }
            }
        }
    }

    /// The device: its video, else its screenshots.
    private var surface: some View {
        GeometryReader { geo in
            let fit = fitted(in: geo.size)
            ZStack {
                if let stream, playing {
                    MediaView(stream: stream)
                        .frame(width: fit.width, height: fit.height)
                        .clipShape(RoundedRectangle(cornerRadius: corner(fit), style: .continuous))
                        .contentShape(Rectangle())
                        .takesOwnDrags()
                        .gesture(magnify(fit).simultaneously(with: drag(fit)), isEnabled: canDrive && !isTV)
                        .gesture(remote(fit), isEnabled: canDrive && isTV)
                } else if let image {
                    Image(uiImage: image)
                        .resizable()
                        .frame(width: fit.width, height: fit.height)
                        .clipShape(RoundedRectangle(cornerRadius: corner(fit), style: .continuous))
                        .takesOwnDrags()
                        .gesture(magnify(fit).simultaneously(with: drag(fit)), isEnabled: canDrive && !isTV)
                        .gesture(remote(fit), isEnabled: canDrive && isTV)
                } else if let status = pane?.deviceStatus {
                    ContentUnavailableView {
                        Label(status.text, systemImage: status.waiting ? "hourglass" : "iphone.slash")
                    } description: {
                        if status.waiting { ProgressView() }
                    }
                } else if failed {
                    ContentUnavailableView("Can’t See This \(noun)", systemImage: "iphone.slash",
                                           description: Text(physical ? "Its Mac isn't answering, or the device isn't connected."
                                                                      : "Its Mac isn't answering, or it's still booting."))
                } else {
                    ProgressView()
                }
                // Design notes' pins, on the screen as it's drawn.
                if stream != nil || image != nil {
                    PinLayer(model: model, paneID: paneID,
                             area: CGRect(x: (geo.size.width - fit.width) / 2, y: (geo.size.height - fit.height) / 2,
                                          width: fit.width, height: fit.height))
                }
                // An emulator that isn't showing (starting, stopped, or in Android
                // Studio on the Mac), or a real device (unplugged, setting up): its
                // old picture, dimmed, under why.
                if let status = pane?.deviceStatus, stream != nil || image != nil {
                    RoundedRectangle(cornerRadius: corner(fit), style: .continuous)
                        .fill(Color.black.opacity(0.6))
                        .frame(width: fit.width, height: fit.height)
                        .allowsHitTesting(false)
                    VStack(spacing: 8) {
                        if status.waiting { ProgressView() }
                        Text(status.text).font(.headline).multilineTextAlignment(.center)
                    }
                    .padding(.horizontal, 20).padding(.vertical, 14)
                    .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                    .padding(.horizontal, 24)
                    .allowsHitTesting(false)
                } else if model.isAndroid(paneID), pane?.deviceBooted == false || pane?.deviceElsewhere == true, stream != nil || image != nil {
                    RoundedRectangle(cornerRadius: corner(fit), style: .continuous)
                        .fill(Color.black.opacity(0.6))
                        .frame(width: fit.width, height: fit.height)
                        .allowsHitTesting(false)
                    VStack(spacing: 8) {
                        if pane?.deviceElsewhere != true { ProgressView() }
                        Text(pane?.deviceNote.isEmpty == false ? pane!.deviceNote : "Starting…").font(.headline)
                    }
                    .padding(.horizontal, 20).padding(.vertical, 14)
                    .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                    .allowsHitTesting(false)
                }
            }
            .frame(width: geo.size.width, height: geo.size.height)
        }
    }

    /// Typing and sharing a screenshot: from whichever is showing, the
    /// screen or full screen over it (the screen can't present while
    /// covered).
    private struct Prompts: ViewModifier {
        let screen: SimulatorScreen

        let inCover: Bool

        func body(content: Content) -> some View {
            let s = screen
            content
                .sheet(item: Binding(get: { s.fullScreen == inCover ? s.shot : nil }, set: { s.shot = $0 })) {
                    ActivitySheet(items: [$0.image]).ignoresSafeArea()
                }
                .alert("Type on the \(s.noun)", isPresented: Binding(get: { s.typing && s.fullScreen == inCover }, set: { s.typing = $0 })) {
                    TextField("Text", text: s.$text)
                    Button("Send") {
                        let t = s.text
                        s.text = ""
                        Task { _ = await s.model.simulatorCall(s.paneID, "text", ["text": t]) }
                    }
                    Button("Cancel", role: .cancel) { s.text = "" }
                }
        }
    }

    /// Home, Lock, rotation, typing and folding: in the bottom bar, and in
    /// full screen's controls. An Apple TV's are its remote's.
    @ViewBuilder private var deviceButtons: some View {
        if isTV { remoteButtons } else if isAndroidPhone { androidButtons } else { phoneButtons }
    }

    /// Type: tap to type; touch and hold for `more` (the device's own) and
    /// its clipboard, both ways: this iPhone's text onto it (not pasted), or
    /// its text onto this iPhone's. In its menu, not a button of its own, so
    /// the bar still fits a foldable's or a TV's buttons. An Apple TV has no
    /// clipboard: with nothing more, just the button.
    @ViewBuilder private func typeButton(@ViewBuilder more: () -> some View = { EmptyView() }, hasMore: Bool = false) -> some View {
        let clipboard = model.simulatorHasClipboard(paneID)
        if clipboard || hasMore {
            Menu {
                more()
                if clipboard {
                    Button("Send Clipboard to Device", systemImage: "arrow.up.doc.on.clipboard") { model.sendClipboardToSimulator(paneID) }
                    Button("Copy Device Clipboard", systemImage: "arrow.down.doc") { model.copySimulatorClipboard(paneID) }
                }
            } label: {
                Label("Type", systemImage: "keyboard")
            } primaryAction: {
                typing = true
            }
        } else {
            Button("Type", systemImage: "keyboard") { typing = true }
        }
    }

    /// An Apple TV's remote: Back, TV and Play/Pause; volume (touch and hold
    /// for down, mute and Siri); typing, for its text fields.
    @ViewBuilder private var remoteButtons: some View {
        Button("Back", systemImage: "chevron.left") { model.pressRemote(paneID, "menu") }
        Button("TV", systemImage: "tv") { model.pressRemote(paneID, "home") }
        Button("Play/Pause", systemImage: "playpause.fill") { model.pressRemote(paneID, "play_pause") }
        Menu {
            Button("Volume Up", systemImage: "speaker.plus") { model.pressRemote(paneID, "volume_up") }
            Button("Volume Down", systemImage: "speaker.minus") { model.pressRemote(paneID, "volume_down") }
            Button("Mute", systemImage: "speaker.slash") { model.pressRemote(paneID, "mute") }
            if model.isAppleTV(paneID) {
                Button("Siri", systemImage: "mic") { model.pressRemote(paneID, "siri") }
            }
        } label: {
            Label("Volume", systemImage: "speaker.wave.2")
        } primaryAction: {
            model.pressRemote(paneID, "volume_up")
        }
        typeButton()
    }

    /// An Android phone's: Back, Home and Recents; rotation; typing; folding.
    @ViewBuilder private var androidButtons: some View {
        Button("Back", systemImage: "chevron.backward") { model.pressSimulatorButton(paneID, "back") }
        Button("Home", systemImage: "circle") { model.pressSimulatorButton(paneID, "home") }
        Button("Recents", systemImage: "square") { model.pressSimulatorButton(paneID, "recents") }
        Menu {
            Button("Rotate Left", systemImage: "rotate.left") { model.rotateSimulator(paneID, "left") }
            Button("Rotate Right", systemImage: "rotate.right") { model.rotateSimulator(paneID, "right") }
            Button("Power", systemImage: "power") { model.pressSimulatorButton(paneID, "power") }
            Button("Volume Up", systemImage: "speaker.plus") { model.pressSimulatorButton(paneID, "volume_up") }
            Button("Volume Down", systemImage: "speaker.minus") { model.pressSimulatorButton(paneID, "volume_down") }
            if pane?.deviceFoldable == true {
                let open = (pane?.deviceHinge ?? 0) > 120
                Button(open ? "Close Phone" : "Open Phone", systemImage: open ? "book.closed" : "book") { model.toggleFold(paneID) }
            }
        } label: {
            Label("More", systemImage: "ellipsis.circle")
        }
        typeButton()
    }

    @ViewBuilder private var phoneButtons: some View {
        Button("Home", systemImage: "house") { button("home") }
        Button("Lock", systemImage: "lock") { button("lock") }
        Button("Rotate Left", systemImage: "rotate.left") { model.rotateSimulator(paneID, "left") }
        Button("Rotate Right", systemImage: "rotate.right") { model.rotateSimulator(paneID, "right") }
        // Tap to type; hold for the software keyboard (a simulator's: a real
        // device's shows when a field wants it) and the clipboard.
        if physical {
            typeButton()
        } else {
            typeButton(more: {
                Button("Toggle Software Keyboard", systemImage: "keyboard.chevron.compact.down") { model.pressSimulatorButton(paneID, "keyboard") }
            }, hasMore: true)
        }
        if pane?.deviceFoldable == true {
            // Tap to open or close; hold for half open.
            let open = (pane?.deviceHinge ?? 0) > 120
            Menu {
                Button("Open Phone", systemImage: "book") { model.foldSimulator(paneID, "open") }
                Button("Half Open Phone", systemImage: "laptopcomputer") { model.foldSimulator(paneID, "half") }
                Button("Close Phone", systemImage: "book.closed") { model.foldSimulator(paneID, "closed") }
            } label: {
                Label(open ? "Close Phone" : "Open Phone", systemImage: open ? "book.closed" : "book")
            } primaryAction: {
                model.toggleFold(paneID)
            }
        }
    }

    /// A screenshot in the device's pixels, to save to Photos, copy or send.
    private var screenshotButton: some View {
        Button("Share Screenshot", systemImage: "camera") {
            shooting = true
            Task {
                if let png = await model.simulatorScreenshot(paneID), let img = UIImage(data: png) { shot = SimulatorShot(image: img) }
                shooting = false
            }
        }
        .disabled(shooting)
    }

    /// Full screen's controls, floating over the device while shown: the
    /// way out, then what the bars had.
    @ViewBuilder private var fullScreenControls: some View {
        if controls {
            VStack(spacing: 10) {
                if hint {
                    Text("Touch with three fingers, or shake your iPhone, to show these again.")
                        .font(.footnote)
                        .multilineTextAlignment(.center)
                        .padding(.horizontal, 14).padding(.vertical, 7)
                        .glassEffect(.regular.interactive(), in: Capsule())
                        // Read it, tap it away.
                        .onTapGesture { withAnimation { hint = false } }
                        .accessibilityAddTraits(.isButton)
                        .accessibilityHint("Hides this")
                }
                HStack(spacing: 4) {
                    Button("Exit Full Screen", systemImage: "arrow.down.right.and.arrow.up.left") {
                        withAnimation { fullScreen = false; controls = false; hint = false }
                    }
                    Divider().frame(height: 24).padding(.horizontal, 2)
                    Group { deviceButtons }.disabled(!canDrive)
                    screenshotButton
                }
                .labelStyle(TargetIconLabelStyle())
                .font(.title3)
                .buttonStyle(.borderless)
                .padding(.horizontal, 8).padding(.vertical, 4)
                .glassEffect(.regular.interactive(), in: Capsule())
                .simultaneousGesture(TapGesture().onEnded { controlsUsed += 1 })
            }
            .padding(.bottom, 24)
            .padding(.horizontal, 12)
            .transition(.opacity.combined(with: .move(edge: .bottom)))
        }
    }

    private func enterFullScreen() {
        // Full screen draws pins but doesn't take them (no Send bar there).
        PinMode.shared.set(paneID, false)
        fullScreen = true
        controls = true
        hint = true
        controlsUsed += 1
    }

    /// Three fingers down shows or hides full screen's controls; the touch
    /// that came with them isn't a tap on the device.
    private func threeFingers() {
        pinched = true
        threeFingered = true
        withAnimation { controls.toggle(); hint = false }
        controlsUsed += 1
    }

    private func settle() {
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) { pinched = false; threeFingered = false }
    }

    /// Video while this pane is showing; a stream that fails is replaced.
    private func watchVideo() async {
        while !Task.isCancelled {
            guard let s = model.videoStream(for: paneID) else {
                try? await Task.sleep(for: .seconds(1))
                continue
            }
            let states = AsyncStream<MediaStream.State> { cont in
                s.onState = { cont.yield($0) }
            }
            s.onSize = { px in
                videoPixels = px
                sizeFromVideo()
            }
            stream = s
            s.start()
            for await st in states {
                if st == .playing { playing = true }
                if case .failed = st { break }
                if Task.isCancelled { break }
            }
            s.stop()
            playing = false
            stream = nil
            if Task.isCancelled { break }
            try? await Task.sleep(for: .seconds(2))
        }
        stream?.stop()
        stream = nil
        playing = false
    }

    /// The screen's size in points from the video's pixels. Phones and
    /// tablets are 3x or 2x (as the simulator host decides); an Apple TV is
    /// 1920 points wide (2x at 4K, 1x at 1080p), which the pane may only say
    /// after the first frame.
    private func sizeFromVideo() {
        guard let px = videoPixels, px.width > 0 else { return }
        var scale: CGFloat = isTV ? max(px.width, px.height) / 1920 : px.width >= 1000 ? 3 : 2
        // The Mac says it (an emulator's is its density, which can't be guessed).
        if let s = pane?.deviceScale, s > 0 { scale = s }
        points = CGSize(width: px.width / scale, height: px.height / scale)
    }

    /// Screenshots, one after another, while this pane is showing and the
    /// video isn't playing.
    private func watch() async {
        while !Task.isCancelled {
            if playing {
                try? await Task.sleep(for: .milliseconds(500))
                continue
            }
            if let r = await model.simulatorCall(paneID, "screenshot", ["format": "jpeg"]), let img = UIImage(data: r.data) {
                image = img
                failed = false
                if let w = (r.json["width"] as? NSNumber)?.doubleValue, let h = (r.json["height"] as? NSNumber)?.doubleValue, w > 0, h > 0 {
                    points = CGSize(width: w, height: h)
                }
                Self.lastShot[paneID] = (img, points)
            } else if image == nil {
                failed = true
            }
            try? await Task.sleep(for: .milliseconds(250))
        }
    }

    /// The screen's corners: about 55pt on the device (an iPhone's), whatever
    /// its shape (a Duo opened is wide), scaled to the view.
    private func corner(_ fit: CGSize) -> CGFloat {
        if isTV { return 6 * fit.width / max(points.width, 1) } // a TV's screen is square-cornered
        if model.isAndroid(paneID) { return min(points.width * 0.03, 20) * fit.width / max(points.width, 1) } // so is an emulator's
        let device = min(55, min(points.width, points.height) * 0.137)
        return device * fit.width / max(points.width, 1)
    }

    private func fitted(in size: CGSize) -> CGSize {
        guard size.width > 0, size.height > 0 else { return .zero }
        let s = min(size.width / points.width, size.height / points.height)
        return CGSize(width: points.width * s, height: points.height * s)
    }

    /// A short touch taps; a longer move swipes, at the speed you moved.
    private func drag(_ fit: CGSize) -> some Gesture {
        DragGesture(minimumDistance: 0)
            .onChanged { _ in if dragStart == nil { dragStart = .now } }
            .onEnded { g in
                if pinched {
                    dragStart = nil
                    return
                }
                let k = points.width / max(fit.width, 1)
                let a = CGPoint(x: g.startLocation.x * k, y: g.startLocation.y * k)
                let b = CGPoint(x: g.location.x * k, y: g.location.y * k)
                let ms = Int((Date.now.timeIntervalSince(dragStart ?? .now)) * 1000)
                dragStart = nil
                Task {
                    if hypot(b.x - a.x, b.y - a.y) < 8 {
                        _ = await model.simulatorCall(paneID, "tap", ["x": a.x, "y": a.y])
                    } else {
                        _ = await model.simulatorCall(paneID, "swipe", ["x": a.x, "y": a.y, "x2": b.x, "y2": b.y, "ms": min(max(ms, 120), 1500)])
                    }
                }
            }
    }

    /// An Apple TV's picture as its remote's touch surface: a tap is Select,
    /// a touch and hold a long Select, and a swipe moves focus that way, the
    /// further the more (sent as presses).
    private func remote(_ fit: CGSize) -> some Gesture {
        DragGesture(minimumDistance: 0)
            .onChanged { _ in if dragStart == nil { dragStart = .now } }
            .onEnded { g in
                let ms = Int(Date.now.timeIntervalSince(dragStart ?? .now) * 1000)
                dragStart = nil
                let dx = g.location.x - g.startLocation.x, dy = g.location.y - g.startLocation.y
                let length = hypot(dx, dy)
                if length < 12 {
                    model.simulatorInput(paneID, "remote", ["name": "select", "holdms": ms >= 500 ? min(ms, 3000) : 60])
                    return
                }
                let direction = abs(dx) > abs(dy) ? (dx > 0 ? "right" : "left") : (dy > 0 ? "down" : "up")
                let share = length / max(min(fit.width, fit.height), 1)
                model.swipeRemote(paneID, direction, distance: share < 0.25 ? "short" : share < 0.6 ? "medium" : "long")
            }
    }

    /// Two fingers: a pinch on the device, played once you let go (the
    /// device's XCTest runner synthesizes whole gestures).
    private func magnify(_ fit: CGSize) -> some Gesture {
        MagnifyGesture()
            .onChanged { g in
                pinched = true
                if pinch == nil { pinch = (.now, g.startAnchor, 1) }
                pinch?.scale = g.magnification
            }
            .onEnded { g in
                defer {
                    pinch = nil
                    // Past the drag's own end, whichever comes first.
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) { pinched = false }
                }
                guard let p = pinch, !threeFingered, abs(g.magnification - 1) > 0.05 else { return }
                let ms = Int(Date.now.timeIntervalSince(p.start) * 1000)
                Task {
                    _ = await model.simulatorCall(paneID, "pinch", ["x": p.anchor.x * points.width, "y": p.anchor.y * points.height,
                                                                     "scale": g.magnification, "ms": min(max(ms, 250), 800)])
                }
            }
    }

    /// While an agent uses a real device: who, how long it has left, and
    /// End, which stops it (it asks again if it wants it back).
    private func driverBar(_ driver: Hammock_V1_DeviceDriver) -> some View {
        TimelineView(.periodic(from: .now, by: 1)) { ctx in
            HStack(spacing: 8) {
                Image(systemName: "sparkles").foregroundStyle(theme.accent)
                Text("\(driver.who) is using this device · \(driver.timeLeft(now: ctx.date))")
                    .lineLimit(1).truncationMode(.middle)
                    .monospacedDigit()
                Spacer(minLength: 4)
                Button("End") { Task { _ = await model.simulatorCall(paneID, "end_grant") } }
                    .buttonStyle(.bordered).controlSize(.small)
                    .accessibilityHint("Stops the agent using this device")
            }
            .font(.footnote)
            .padding(.leading, 12).padding(.trailing, 6).padding(.vertical, 4)
            .background(theme.accent.opacity(0.12), in: Capsule())
        }
    }

    private func button(_ name: String) {
        Task { _ = await model.simulatorCall(paneID, "button", ["name": name]) }
    }

}

/// An icon alone, in a touch target's 44 points (a little less if that's all
/// there's room for: a foldable's extra button): full screen's controls
/// spaced as the system's bars space theirs.
private struct TargetIconLabelStyle: LabelStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.icon.frame(minWidth: 34, maxWidth: 44, minHeight: 44).contentShape(Rectangle())
    }
}

/// Three fingers touching (not lifted): a UIKit recognizer, since SwiftUI's
/// own gestures don't count fingers. Recognized alongside the device's tap,
/// swipe and pinch, which it marks to be ignored.
private struct ThreeFingerTouch: UIGestureRecognizerRepresentable {
    let began: () -> Void
    let ended: () -> Void

    func makeUIGestureRecognizer(context: Context) -> UILongPressGestureRecognizer {
        let g = UILongPressGestureRecognizer()
        g.numberOfTouchesRequired = 3
        g.minimumPressDuration = 0
        g.allowableMovement = 40
        g.cancelsTouchesInView = false
        g.delegate = context.coordinator
        return g
    }

    func handleUIGestureRecognizerAction(_ g: UILongPressGestureRecognizer, context: Context) {
        switch g.state {
        case .began: began()
        case .ended, .cancelled, .failed: ended()
        default: break
        }
    }

    func makeCoordinator(converter: CoordinateSpaceConverter) -> Coordinator { Coordinator() }

    final class Coordinator: NSObject, UIGestureRecognizerDelegate {
        func gestureRecognizer(_ g: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer) -> Bool { true }
    }
}

extension UIWindow {
    /// The phone was shaken: posted by every window, whatever's first
    /// responder (a shake goes up the responder chain to its window).
    static let didShake = Notification.Name("HammockWindowDidShake")

    override open func motionEnded(_ motion: UIEvent.EventSubtype, with event: UIEvent?) {
        if motion == .motionShake { NotificationCenter.default.post(name: UIWindow.didShake, object: self) }
        super.motionEnded(motion, with: event)
    }
}

/// A simulator screenshot waiting to be shared.
struct SimulatorShot: Identifiable {
    let id = UUID()
    let image: UIImage
}

/// The system share sheet (Save Image, Copy, AirDrop…).
struct ActivitySheet: UIViewControllerRepresentable {
    let items: [Any]

    func makeUIViewController(context: Context) -> UIActivityViewController {
        UIActivityViewController(activityItems: items, applicationActivities: nil)
    }

    func updateUIViewController(_ vc: UIActivityViewController, context: Context) {}
}
