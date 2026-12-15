import StoreKit
import SwiftUI

/// Settings ▸ Tip Jar's tips: consumable in-app purchases that unlock
/// nothing, set up in App Store Connect (marketing/appstore/in-app-purchases.md;
/// apple/iOS/Config/Tips.storekit for running from Xcode).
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
    var failure: String?
    /// How many tips this iPhone has left.
    private(set) var count = UserDefaults.standard.integer(forKey: TipJar.countKey)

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
    }

    func load() async {
        #if DEBUG
        if let debug = ProcessInfo.processInfo.environment["HMK_DEBUG_TIPS"] {
            tips = [("Small Tip", "A small thank-you.", "£1.99"), ("Medium Tip", "A kind thank-you.", "£4.99"),
                    ("Large Tip", "A generous thank-you.", "£9.99")]
                .map { Tip(id: $0.0, name: $0.0, detail: $0.1, price: $0.2, product: nil) }
            thanked = debug == "thanks"
            loaded = true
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
        guard let product = tip.product, buying == nil else { return }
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
    }
}

/// Settings ▸ Tip Jar.
struct TipJarScreen: View {
    @State private var jar = TipJar.shared
    @Environment(\.purchase) private var purchase
    @Environment(\.phoneTheme) private var theme

    var body: some View {
        List {
            Section {
                VStack(spacing: 10) {
                    Image(systemName: jar.thanked ? "heart.fill" : "heart")
                        .font(.system(size: 44))
                        .foregroundStyle(theme.accent)
                        .contentTransition(.symbolEffect(.replace))
                    Text(jar.thanked ? "Thank You!" : "Support Hammock")
                        .font(.title2.bold())
                    Text(jar.thanked
                        ? "Your tip helps keep Hammock free and open source."
                        : "Hammock is free and open source. A tip supports its development, and doesn't unlock anything: every feature is already yours.")
                        .multilineTextAlignment(.center)
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 8)
                .listRowBackground(Color.clear)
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
        }
        .themedScreenBackground()
        .navigationTitle("Tip Jar")
        .navigationBarTitleDisplayMode(.inline)
        .task { if !jar.loaded { await jar.load() } }
        .onDisappear { jar.thanked = false }
        .alert("Couldn't Leave a Tip", isPresented: Binding(get: { jar.failure != nil }, set: { if !$0 { jar.failure = nil } })) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(jar.failure ?? "")
        }
    }
}
