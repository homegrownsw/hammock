import StoreKit
import SwiftUI
import UIKit

/// Settings ▸ Tip Jar's tips: consumable in-app purchases, set up in App Store
/// Connect (marketing/appstore/in-app-purchases.md; apple/iOS/Config/Tips.storekit
/// for running from Xcode). Any tip unlocks the other app icons (AppIconScreen).
@MainActor
@Observable
final class TipJar {
    static let shared = TipJar()
    static let productIDs = ["small", "medium", "large"].map { "com.homegrownsw.hammock.tip.\($0)" }
    private static let countKey = "tipCount"

    struct Tip: Identifiable {
        let id: String
        let name: String
        let detail: String
        let price: String
        let product: Product?
    }

    private(set) var tips: [Tip] = []
    private(set) var loaded = false
    /// The tip being paid for.
    private(set) var buying: String?
    /// Shown once a tip goes through, until the screen closes.
    var thanked = false
    /// Goes up with each tip that goes through: the screen celebrates it.
    private(set) var celebration = 0
    var failure: String?
    /// How many tips this iPhone has left.
    private(set) var count = UserDefaults.standard.integer(forKey: TipJar.countKey)
    /// A tip in the App Store's history (SKIncludeConsumableInAppPurchaseHistory):
    /// left before a reinstall, or on another device.
    private(set) var inHistory = false

    /// Whether the app icons are unlocked: by a tip, or a GitHub sponsorship.
    var unlocked: Bool {
        #if DEBUG || HMK_DEV
        switch ProcessInfo.processInfo.environment["HMK_DEBUG_TIPPED"] {
        case "1": return true
        case "0": return GitHubSponsor.shared.verified  // tips left so far don't count: to try the sign-in
        default: break
        }
        #endif
        return count > 0 || inHistory || GitHubSponsor.shared.verified
    }

    private var updates: Task<Void, Never>?

    /// Finishes tips paid for away from the screen (Ask to Buy approved later,
    /// a purchase interrupted): from launch, so none is left unfinished.
    func listen() {
        guard updates == nil else { return }
        updates = Task {
            for await result in Transaction.updates {
                guard case .verified(let t) = result, Self.productIDs.contains(t.productID) else { continue }
                await t.finish()
                thank()
            }
        }
        Task { await refreshHistory() }
    }

    func refreshHistory() async {
        guard !inHistory else { return }
        for await result in Transaction.all {
            if case .verified(let t) = result, Self.productIDs.contains(t.productID), t.revocationDate == nil {
                inHistory = true
                return
            }
        }
    }

    func load() async {
        #if DEBUG || HMK_DEV
        if let debug = ProcessInfo.processInfo.environment["HMK_DEBUG_TIPS"] {
            tips = [("Small Tip", "A small thank-you.", "£1.99"), ("Medium Tip", "A kind thank-you.", "£4.99"),
                    ("Large Tip", "A generous thank-you.", "£9.99")]
                .map { Tip(id: $0.0, name: $0.0, detail: $0.1, price: $0.2, product: nil) }
            loaded = true
            if debug == "thanks" {
                try? await Task.sleep(for: .seconds(1))
                thank()
            }
            return
        }
        #endif
        do {
            tips = try await Product.products(for: Self.productIDs)
                .sorted { $0.price < $1.price }
                .map { Tip(id: $0.id, name: $0.displayName, detail: $0.description, price: $0.displayPrice, product: $0) }
        } catch {
            // The screen says tips aren't available.
        }
        loaded = true
    }

    func buy(_ tip: Tip, with purchase: PurchaseAction) async {
        guard buying == nil else { return }
        guard let product = tip.product else {
            #if DEBUG || HMK_DEV
            // HMK_DEBUG_TIPS's made-up tips: a tap goes through, to try the thanks.
            buying = tip.id
            try? await Task.sleep(for: .seconds(0.6))
            buying = nil
            thank()
            #endif
            return
        }
        buying = tip.id
        defer { buying = nil }
        do {
            switch try await purchase(product) {
            case .success(let result):
                // Unverified or not, it's been paid for: finish it, or it's
                // offered again. Only a verified one is thanked.
                switch result {
                case .verified(let t): await t.finish(); thank()
                case .unverified(let t, _): await t.finish()
                }
            case .pending, .userCancelled: break  // a pending one arrives in listen()
            @unknown default: break
            }
        } catch {
            failure = error.localizedDescription
        }
    }

    private func thank() {
        count += 1
        UserDefaults.standard.set(count, forKey: Self.countKey)
        thanked = true
        celebration += 1
    }
}

/// Settings ▸ Tip Jar.
struct TipJarScreen: View {
    @State private var jar = TipJar.shared
    @Environment(\.purchase) private var purchase
    @Environment(\.phoneTheme) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var confettiStart: Date?

    /// The icons a tip unlocks, a few of them, for the strip.
    private var showcase: [AppIconChoice] {
        ["gold", "pride", "holographic", "ocean", "phosphor", "rose", "trans", "silver"].compactMap { n in AppIconChoice.all.first { $0.name == n } }
    }

    var body: some View {
        List {
            Section {
                VStack(spacing: 10) {
                    Image(systemName: jar.thanked ? "heart.fill" : "heart")
                        .font(.system(size: 44))
                        .foregroundStyle(theme.accent)
                        .contentTransition(.symbolEffect(.replace))
                        .keyframeAnimator(initialValue: 1.0, trigger: jar.celebration) { heart, scale in
                            heart.scaleEffect(scale)
                        } keyframes: { _ in
                            SpringKeyframe(1.6, duration: 0.25, spring: .snappy)
                            SpringKeyframe(0.85, duration: 0.2)
                            SpringKeyframe(1.15, duration: 0.2)
                            SpringKeyframe(1.0, duration: 0.4, spring: .bouncy)
                        }
                    Text(jar.thanked ? "Thank You!" : "Support Hammock")
                        .font(.title2.bold())
                        .contentTransition(.opacity)
                    Text(jar.thanked
                        ? "Your tip helps keep Hammock free and open source. Enjoy the new app icons."
                        : "Hammock is free and open source. A tip supports its development, and unlocks more app icons as a thank-you.")
                        .multilineTextAlignment(.center)
                        .foregroundStyle(.secondary)
                        .contentTransition(.opacity)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 8)
                .listRowBackground(Color.clear)
                .animation(.easeInOut, value: jar.thanked)
            }
            Section {
                if !jar.loaded {
                    ProgressView().frame(maxWidth: .infinity)
                } else if jar.tips.isEmpty {
                    Text("Tips aren't available right now.").foregroundStyle(.secondary)
                } else {
                    ForEach(jar.tips) { tip in
                        HStack {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(tip.name)
                                Text(tip.detail).font(.caption).foregroundStyle(.secondary)
                            }
                            Spacer()
                            Button {
                                Task { await jar.buy(tip, with: purchase) }
                            } label: {
                                if jar.buying == tip.id { ProgressView() } else { Text(tip.price).monospacedDigit() }
                            }
                            .buttonStyle(.borderedProminent)
                            .disabled(jar.buying != nil)
                        }
                    }
                }
            } footer: {
                if jar.count > 0 {
                    Text(jar.count == 1 ? "You've left a tip. Thank you." : "You've left \(jar.count) tips. Thank you.")
                }
            }
            Section {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 12) {
                        ForEach(showcase) { AppIconImage(icon: $0, size: 52) }
                    }
                    .padding(.vertical, 4)
                }
                NavigationLink {
                    AppIconScreen()
                } label: {
                    Label(jar.unlocked ? "Choose an App Icon" : "See the App Icons",
                          systemImage: jar.unlocked ? "app.badge.checkmark" : "lock")
                }
            } header: {
                Text("App Icons")
            } footer: {
                Text(jar.unlocked
                    ? "Unlocked. Thank you!"
                    : "Any tip unlocks \(AppIconChoice.all.count - 1) app icons: one for each theme, special ones like Gold, and pride ones.")
            }
        }
        .themedScreenBackground()
        .navigationTitle("Tip Jar")
        .navigationBarTitleDisplayMode(.inline)
        .overlay {
            if let confettiStart {
                Confetti(start: confettiStart, colors: [theme.accent, theme.accent] + Confetti.festive)
                    .id(confettiStart)
                    .ignoresSafeArea()
                    .allowsHitTesting(false)
            }
        }
        .onChange(of: jar.celebration) {
            Haptics.celebrate()
            guard !reduceMotion else { return }
            let start = Date()
            confettiStart = start
            Task {
                try? await Task.sleep(for: .seconds(Confetti.duration))
                if confettiStart == start { confettiStart = nil }
            }
        }
        .task {
            if !jar.loaded { await jar.load() }
            await jar.refreshHistory()
        }
        .onDisappear { jar.thanked = false }
        .alert("Couldn't Leave a Tip", isPresented: Binding(get: { jar.failure != nil }, set: { if !$0 { jar.failure = nil } })) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(jar.failure ?? "")
        }
    }
}

/// A shower of confetti from the top of the screen, from start, for a few
/// seconds: drawn each frame from the time since, so nothing is kept.
struct Confetti: View {
    let start: Date
    let colors: [Color]
    static let duration = 5.5

    static let festive: [Color] = [0xFF5E5B, 0xFFB13D, 0xFFE15A, 0x4CD787, 0x3FA9F5, 0xB57CFF, 0xFF7EC7]
        .map { Color(red: Double($0 >> 16 & 0xFF) / 255, green: Double($0 >> 8 & 0xFF) / 255, blue: Double($0 & 0xFF) / 255) }

    private struct Piece {
        /// From the heart (a burst up and out) rather than the top of the screen.
        let pop: Bool
        let x, delay, vx, vy, spin, flutter, phase, size: Double
        let shape, color: Int
    }

    /// Where the heart is, from the top of the screen.
    static let heartY = 175.0

    private let pieces: [Piece] = (0..<200).map { i in
        let pop = i < 60
        return Piece(pop: pop, x: pop ? 0.5 : .random(in: -0.05...1.05),
                     delay: pop ? .random(in: 0...0.08) : .random(in: 0.15...0.9),
                     vx: pop ? .random(in: -260...260) : .random(in: -40...40),
                     vy: pop ? .random(in: -420 ... -120) : .random(in: 30...110),
                     spin: .random(in: -9...9), flutter: .random(in: 4...11),
                     phase: .random(in: 0...(2 * .pi)), size: .random(in: 0.7...1.3),
                     shape: .random(in: 0...2), color: .random(in: 0..<64))
    }

    var body: some View {
        TimelineView(.animation) { context in
            Canvas { gc, size in
                let elapsed = context.date.timeIntervalSince(start)
                for p in pieces {
                    let t = elapsed - p.delay
                    guard t > 0 else { continue }
                    // Paper in air: the pop slows quickly, then everything drifts down.
                    let drag = 2.2
                    let slowed = (1 - exp(-drag * t)) / drag
                    let y = (p.pop ? Self.heartY : -20) + p.vy * slowed + 0.5 * 95 * t * t
                    guard y < size.height + 30 else { continue }
                    let x = p.x * size.width + p.vx * slowed + sin(t * p.flutter / 2 + p.phase) * 18
                    let fade = min(1, max(0, (Self.duration - elapsed) / 1.0))
                    var piece = gc
                    piece.opacity = fade
                    piece.translateBy(x: x, y: y)
                    piece.rotate(by: .radians(p.spin * t / 3 + p.phase))
                    // Turning over as it falls: narrower, then wider.
                    piece.scaleBy(x: cos(t * p.flutter + p.phase) * p.size, y: p.size)
                    let rect: CGRect
                    let path: Path
                    switch p.shape {
                    case 0: rect = CGRect(x: -6, y: -3.5, width: 12, height: 7); path = Path(rect)
                    case 1: rect = CGRect(x: -4, y: -4, width: 8, height: 8); path = Path(ellipseIn: rect)
                    default: rect = CGRect(x: -2, y: -7, width: 4, height: 14); path = Path(roundedRect: rect, cornerRadius: 2)
                    }
                    piece.fill(path, with: .color(colors[p.color % colors.count]))
                }
            }
        }
    }
}
