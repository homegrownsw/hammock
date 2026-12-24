import HammockKit
import LocalAuthentication
import SwiftUI

// Settings ▸ Privacy ▸ Require Face ID (off by default): the whole app
// behind Face ID (or the passcode), from launch and each time it comes
// back from the background. While it's not in front, a cover hides it
// (the app switcher's picture too). The cover is a window of its own, above
// the app's, so nothing it presents (a sheet, the Mac's screen) shows through.

enum AppLock {
    static let key = "requireFaceID"

    /// What this phone unlocks with, for the setting's name.
    static var method: String {
        let ctx = LAContext()
        _ = ctx.canEvaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, error: nil)
        switch ctx.biometryType {
        case .faceID: return "Face ID"
        case .touchID: return "Touch ID"
        case .opticID: return "Optic ID"
        default: return "Passcode"
        }
    }

    /// Its symbol, for the button.
    static var symbol: String {
        switch method {
        case "Face ID": return "faceid"
        case "Touch ID": return "touchid"
        case "Optic ID": return "opticid"
        default: return "lock"
        }
    }

    /// Settings ▸ Privacy ▸ Lock After: seconds away before it locks (0: at once).
    static let afterKey = "lockAfter"
    static let afterChoices: [(Int, String)] = [(0, "Immediately"), (60, "1 Minute"), (300, "5 Minutes"), (900, "15 Minutes"), (3600, "1 Hour")]
    private static let awayKey = "lockAwayAt"

    /// The app's gone to the background: when, kept (iOS may quit it meanwhile).
    static func wentAway() { UserDefaults.standard.set(Date().timeIntervalSince1970, forKey: awayKey) }

    /// Away for longer than Lock After (or never seen leaving).
    static var due: Bool {
        let at = UserDefaults.standard.double(forKey: awayKey)
        guard at > 0 else { return true }
        return Date().timeIntervalSince1970 - at >= Double(UserDefaults.standard.integer(forKey: afterKey))
    }

    /// Unlocked since the app last went to the background (by Face ID, or
    /// back before Lock After was up), kept by the cover. What a
    /// notification's answer checks, rather than whether the app is active:
    /// the app can be active with its cover still up, and a warm app opened
    /// by an action may be active before the cover has locked.
    @MainActor static var open = false

    /// The app's lock would stop you now: required, not unlocked since it
    /// went away, and away long enough (or never seen leaving).
    @MainActor static var locked: Bool { UserDefaults.standard.bool(forKey: key) && !open && due }

    /// Locked as it opens: required, and away long enough.
    static var dueOnLaunch: Bool { UserDefaults.standard.bool(forKey: key) && due }

    /// Whether it can ask at all (a passcode is set).
    static var available: Bool { LAContext().canEvaluatePolicy(.deviceOwnerAuthentication, error: nil) }

    static func unlock(_ reason: String) async -> Bool {
        let ctx = LAContext()
        ctx.localizedFallbackTitle = "Use Passcode"
        guard ctx.canEvaluatePolicy(.deviceOwnerAuthentication, error: nil) else { return true }  // nothing to ask with
        return (try? await ctx.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: reason)) ?? false
    }
}

private struct AppLockCover: ViewModifier {
    @AppStorage(AppLock.key) private var required = false
    @Environment(\.scenePhase) private var phase
    @State private var locked = AppLock.dueOnLaunch
    @State private var asking = false
    @State private var opening = false  // unlocked: the lock opens, then the cover goes
    // Ask by itself once per return (launch, or back from the background):
    // the prompt makes the app inactive, so cancelling it comes back here.
    @State private var askOnReturn = true
    // Just unlocked: Face ID's checkmark keeps the app inactive for a
    // second more, and the cover needn't wait for it.
    @State private var justUnlocked = false

    @Environment(\.phoneTheme) private var theme

    func body(content: Content) -> some View {
        // Due as well as locked: coming back, the first frame is drawn
        // before onChange(of: phase) locks, and it mustn't show the app.
        let covered = required && (locked || (phase != .active && !justUnlocked) || (askOnReturn && AppLock.due))
        content
            // In case the cover's window isn't up yet (the scene's first frame).
            .overlay { if covered { Color.black.ignoresSafeArea() } }
            // The cover itself, in a window above the app's: over its sheets,
            // full-screen covers and alerts too, which an overlay here isn't.
            .background {
                CoverWindow(covered: covered, locked: locked,
                            cover: LockScreen(covered: covered, asking: asking, opening: opening, showButton: locked && phase == .active && !asking && !opening) { ask() }
                                .phoneTheme(theme))
            }
            .onChange(of: locked, initial: true) { _, now in AppLockState.shared.shut = now }
            .onChange(of: phase, initial: true) { _, p in
                guard required else {
                    if p == .active { askOnReturn = false }  // off: nothing to ask on the next return either
                    return
                }
                switch p {
                case .background:
                    AppLock.wentAway()
                    AppLock.open = false
                    askOnReturn = true
                    justUnlocked = false
                    opening = false  // the next time it covers, it's shut
                    // Locks at once: what's live (the Mac's screen) stops now,
                    // not on the way back in.
                    if UserDefaults.standard.integer(forKey: AppLock.afterKey) == 0 { AppLockState.shared.shut = true }
                case .active:
                    justUnlocked = false  // in front: covered again whenever it isn't
                    if !locked { settle() }
                    if !locked, askOnReturn, AppLock.due { locked = true }
                    if locked, askOnReturn { ask() }
                    askOnReturn = false
                    if !locked { AppLock.open = true }  // back within Lock After
                default: break
                }
            }
            .onChange(of: required) {
                // Turned on just now, with Face ID: that was the check, and
                // the prompt closing isn't a return. (Off: nothing's locked.)
                locked = false
                askOnReturn = false
                justUnlocked = required  // and no cover while its prompt closes
                AppLock.open = true
                AppLockState.shared.shut = false
            }
            .onChange(of: locked) { _, now in if !now { settle() } }
    }

    /// Unlocked and in front: once the cover's faded, its lock is shut again
    /// for the next time it covers (the app switcher, a pull-down).
    private func settle() {
        guard opening else { return }
        Task {
            try? await Task.sleep(for: .milliseconds(450))
            if !locked { opening = false }
        }
    }

    private func ask() {
        guard !asking, !opening else { return }
        asking = true
        Task {
            let ok = await AppLock.unlock("Unlock Hammock")
            asking = false
            guard ok else { return }
            // The lock opens, then the cover goes (once Face ID's own sheet
            // has: till then the app isn't active and the cover stays, open).
            withAnimation(.spring(duration: 0.25)) { opening = true }
            try? await Task.sleep(for: .milliseconds(200))
            justUnlocked = true
            AppLock.open = true
            locked = false
        }
    }
}

/// The cover: the app's colour drifting behind a glass lock.
private struct LockScreen: View {
    let covered: Bool
    let asking: Bool
    let opening: Bool
    let showButton: Bool
    let unlock: () -> Void

    var body: some View {
        ZStack {
            Backdrop(moving: covered).ignoresSafeArea()
            VStack(spacing: 0) {
                Spacer()
                Image(systemName: opening ? "lock.open.fill" : "lock.fill")
                    .font(.system(size: 46, weight: .semibold))
                    .foregroundStyle(.white)
                    .contentTransition(.symbolEffect(.replace))
                    .symbolEffect(.pulse, options: .repeating, isActive: asking)
                    .frame(width: 128, height: 128)
                    .glassEffect(.regular.tint(.white.opacity(0.06)), in: Circle())
                    .shadow(color: .black.opacity(0.25), radius: 24, y: 12)
                    .scaleEffect(opening ? 1.08 : 1)
                Text("Hammock")
                    .font(.system(size: 40, weight: .bold, design: .rounded))
                    .foregroundStyle(.white)
                    .padding(.top, 28)
                // Locked goes without saying; unlocking, a welcome (its room
                // kept, so nothing moves as it shows).
                Text("Welcome back")
                    .font(.title3.weight(.medium))
                    .foregroundStyle(.white.opacity(0.75))
                    .opacity(opening ? 1 : 0)
                    .padding(.top, 4)
                Spacer()
                Button(action: unlock) {
                    Label("Unlock with \(AppLock.method)", systemImage: AppLock.symbol)
                        .font(.headline)
                        .padding(.horizontal, 22)
                        .padding(.vertical, 14)
                }
                .buttonStyle(.glass)
                .foregroundStyle(.white)
                .opacity(showButton ? 1 : 0)
                .animation(.easeOut(duration: 0.2), value: showButton)
                .padding(.bottom, 40)
            }
            .padding(.horizontal, 24)
            // Its own window's: ask()'s withAnimation doesn't reach it.
            .animation(.spring(duration: 0.25), value: opening)
        }
        .preferredColorScheme(.dark)
    }
}

/// Whether the lock's shut (it wants Face ID before anything's used): what's
/// live behind it (the Mac's screen) stops meanwhile, and starts again once
/// it's unlocked.
@MainActor
@Observable
final class AppLockState {
    static let shared = AppLockState()
    var shut = AppLock.dueOnLaunch
}

/// Shows the cover in a window of its own, above the scene's other windows
/// and whatever they present, and takes the keyboard from them while it's up.
private struct CoverWindow<Cover: View>: UIViewRepresentable {
    let covered: Bool
    let locked: Bool
    let cover: Cover

    func makeCoordinator() -> CoverWindowController { CoverWindowController() }

    func makeUIView(context: Context) -> WindowProbe {
        let v = WindowProbe()
        v.isUserInteractionEnabled = false
        let c = context.coordinator
        v.onWindow = { [weak c] w in c?.attach(to: w) }
        return v
    }

    func updateUIView(_ v: WindowProbe, context: Context) {
        context.coordinator.update(covered: covered, locked: locked, cover: AnyView(cover))
    }

    static func dismantleUIView(_ v: WindowProbe, coordinator: CoverWindowController) { coordinator.tearDown() }
}

/// The cover's dark, whatever the app's appearance: so is the status bar on it.
private final class CoverHost: UIHostingController<AnyView> {
    override var preferredStatusBarStyle: UIStatusBarStyle { .lightContent }
}

/// Says which window (and so which scene) it's in.
final class WindowProbe: UIView {
    var onWindow: ((UIWindow?) -> Void)?
    override func didMoveToWindow() {
        super.didMoveToWindow()
        onWindow?(window)
    }
}

/// One scene's cover window. Shown as SwiftUI says, and also straight away as
/// the scene leaves the front, before SwiftUI has redrawn, so the app
/// switcher's picture is of the cover.
@MainActor
final class CoverWindowController {
    private var window: UIWindow?
    private var host: UIHostingController<AnyView>?
    private weak var appWindow: UIWindow?
    private var cover = AnyView(EmptyView())
    private var covered = false
    private var locked = false
    private var observers: [NSObjectProtocol] = []
    /// Bumped on each show: a fade that's been overtaken doesn't hide it.
    private var generation = 0

    func attach(to w: UIWindow?) {
        guard let w, w !== window, let scene = w.windowScene else { return }
        appWindow = w
        if window?.windowScene !== scene { build(in: scene) }
        if covered { show() }
        if locked { takeKeyboard() }
    }

    func update(covered: Bool, locked: Bool, cover: AnyView) {
        self.cover = cover
        host?.rootView = cover
        if locked != self.locked {
            self.locked = locked
            if locked { takeKeyboard() }
        }
        guard covered != self.covered else { return }
        self.covered = covered
        if covered { show() } else { hide() }
    }

    func tearDown() {
        for o in observers { NotificationCenter.default.removeObserver(o) }
        observers = []
        window?.isHidden = true
        window = nil
        host = nil
    }

    private func build(in scene: UIWindowScene) {
        tearDown()
        let host = CoverHost(rootView: cover)
        host.view.backgroundColor = .black
        let window = UIWindow(windowScene: scene)
        window.windowLevel = .alert + 1
        window.rootViewController = host
        window.isHidden = true
        self.host = host
        self.window = window
        for name in [UIScene.willDeactivateNotification, UIScene.didEnterBackgroundNotification] {
            let background = name == UIScene.didEnterBackgroundNotification
            observers.append(NotificationCenter.default.addObserver(forName: name, object: scene, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.leaving(background: background) }
            })
        }
    }

    /// Going from the front: covered now, whatever SwiftUI gets round to.
    private func leaving(background: Bool) {
        guard UserDefaults.standard.bool(forKey: AppLock.key) else { return }
        show()
        // Locks at once: the keyboard goes too (it's drawn above any window).
        if background, UserDefaults.standard.integer(forKey: AppLock.afterKey) == 0 { takeKeyboard() }
    }

    private func show() {
        guard let window, let host else { return }
        generation += 1
        window.layer.removeAllAnimations()
        host.view.layer.removeAllAnimations()
        window.alpha = 1
        host.view.transform = .identity
        if !window.isKeyWindow || window.isHidden { window.makeKeyAndVisible() }
        window.layoutIfNeeded()
    }

    private func hide() {
        guard let window, let host, !window.isHidden else { return }
        let g = generation
        appWindow?.makeKey()
        UIView.animate(withDuration: 0.25, delay: 0, options: [.curveEaseOut]) {
            window.alpha = 0
            host.view.transform = CGAffineTransform(scaleX: 1.04, y: 1.04)
        } completion: { [weak self] _ in
            guard let self, self.generation == g, !self.covered else { return }
            window.isHidden = true
            window.alpha = 1
            host.view.transform = .identity
        }
    }

    /// Nothing behind the lock keeps the keyboard (a pane's, the Mac's
    /// screen's): ended, rather than left to type into what's covered.
    private func takeKeyboard() {
        guard let scene = appWindow?.windowScene else { return }
        for w in scene.windows where w !== window { w.endEditing(true) }
    }
}

/// A slow mesh of the theme's colour (Settings ▸ Theme; Hammock's forest
/// greens by default), still under Reduce Motion, and while the cover
/// isn't up (its window is kept, hidden).
private struct Backdrop: View {
    let moving: Bool
    @Environment(\.accessibilityReduceMotion) private var still
    @Environment(\.phoneTheme) private var theme

    private static let hammock: [Color] = [
        Color(red: 0.04, green: 0.13, blue: 0.09), Color(red: 0.09, green: 0.33, blue: 0.23), Color(red: 0.05, green: 0.16, blue: 0.11),
        Color(red: 0.12, green: 0.43, blue: 0.3), Color(red: 0.3, green: 0.76, blue: 0.56), Color(red: 0.1, green: 0.39, blue: 0.27),
        Color(red: 0.03, green: 0.09, blue: 0.06), Color(red: 0.07, green: 0.27, blue: 0.19), Color(red: 0.04, green: 0.1, blue: 0.07),
    ]

    /// Hammock's mesh, shade for shade, in another colour: its brightest point
    /// is the colour's dark-mode shade, the rest that much darker as Hammock's are.
    private var colors: [Color] {
        guard !theme.isHammock else { return Self.hammock }
        var (r, g, b): (CGFloat, CGFloat, CGFloat) = (0, 0, 0)
        UIColor(theme.accent).resolvedColor(with: UITraitCollection(userInterfaceStyle: .dark)).getRed(&r, green: &g, blue: &b, alpha: nil)
        // Graphite's near-white would leave the white text unreadable: dimmed
        // to about as bright as the others (they're all under 0.7).
        let lightness = 0.2126 * r + 0.7152 * g + 0.0722 * b
        if lightness > 0.7 { (r, g, b) = (r * 0.5 / lightness, g * 0.5 / lightness, b * 0.5 / lightness) }
        return [0.19, 0.49, 0.23, 0.64, 1, 0.58, 0.12, 0.4, 0.14].map { k in
            Color(red: r * k, green: g * k, blue: b * k)
        }
    }

    var body: some View {
        TimelineView(.animation(minimumInterval: 1 / 30, paused: still || !moving)) { t in
            let s = still ? 0 : t.date.timeIntervalSinceReferenceDate
            let w = { (k: Double, a: Double) in Float(sin(s * k) * a) }
            MeshGradient(width: 3, height: 3, points: [
                [0, 0], [0.5 + w(0.21, 0.08), 0], [1, 0],
                [0, 0.5 + w(0.17, 0.07)], [0.5 + w(0.13, 0.12), 0.5 + w(0.19, 0.1)], [1, 0.5 + w(0.23, 0.07)],
                [0, 1], [0.5 + w(0.11, 0.08), 1], [1, 1],
            ], colors: colors)
        }
    }
}

extension View {
    /// The app behind Face ID when Settings ▸ Privacy says so.
    func appLock() -> some View { modifier(AppLockCover()) }
}

/// Settings' rows for it: the switch (turning it on asks first, so it's
/// known to work) and, when on, how long away before it locks.
struct AppLockSettings: View {
    @Environment(\.phoneTheme) private var theme
    @AppStorage(AppLock.key) private var required = false
    @AppStorage(AppLock.afterKey) private var after = 0

    var body: some View {
        Toggle("Require \(AppLock.method)", isOn: Binding(get: { required }, set: { on in
            guard on else { required = false; return }
            Task {
                if await AppLock.unlock("Require \(AppLock.method) to open Hammock") {
                    AppLock.wentAway()  // just unlocked: not due again until it's been away
                    required = true
                }
            }
        }))
        .disabled(!AppLock.available && !required)
        // Notifications' answers open the app (and its lock) while it's on.
        .onChange(of: required) { Push.shared.setCategories() }
        if required {
            Picker("Lock After", selection: $after) {
                ForEach(AppLock.afterChoices, id: \.0) { Text($0.1).tag($0.0) }
            }
            .tint(theme.accent)
            .id(theme.name) // as Settings' other menu picker
        }
    }
}
