import SwiftUI
import UIKit

/// One of the app's icons: AppIcons/AppIcons.json, made with the icons by
/// `just app-icons` from apple/iOS/Icons/variants.json.
struct AppIconChoice: Decodable, Identifiable, Hashable {
    let name: String
    let title: String
    let group: String
    var id: String { name }
    /// What UIApplication calls it: nil for the primary icon.
    var alternateName: String? { name == "default" ? nil : name }
    var preview: UIImage? { UIImage(named: "AppIconPreview-\(name)") }

    static let all: [AppIconChoice] = {
        guard let url = Bundle.main.url(forResource: "AppIcons", withExtension: "json"),
              let data = try? Data(contentsOf: url) else { return [] }
        return (try? JSONDecoder().decode([AppIconChoice].self, from: data)) ?? []
    }()

    /// The groups, in the list's order.
    static var groups: [(String, [AppIconChoice])] {
        var order: [String] = []
        for icon in all where !order.contains(icon.group) { order.append(icon.group) }
        return order.map { g in (g, all.filter { $0.group == g }) }
    }

    @MainActor static var current: AppIconChoice? {
        let name = UIApplication.shared.alternateIconName ?? "default"
        return all.first { $0.name == name }
    }
}

/// An icon's picture, with the iPhone's corner shape.
struct AppIconImage: View {
    let icon: AppIconChoice
    var size: CGFloat = 60

    /// The corner of iOS's icon mask, as a continuous rounded rectangle's
    /// radius over the icon's width: fitted to the previews ictool draws
    /// (rounder than the old 0.225).
    static let cornerFraction: CGFloat = 0.258

    var body: some View {
        Group {
            if let image = icon.preview { Image(uiImage: image).resizable() } else { Color.secondary.opacity(0.2) }
        }
        .frame(width: size, height: size)
        .clipShape(RoundedRectangle(cornerRadius: size * Self.cornerFraction, style: .continuous))
    }
}

/// Settings ▸ App Icon: the Hammock icon, and, once you've left a tip, one
/// for each theme, special ones like Gold, and pride ones.
struct AppIconScreen: View {
    @State private var jar = TipJar.shared
    @State private var selected = AppIconChoice.current?.name ?? "default"
    @State private var showTipJar = false
    @State private var showSponsorSignIn = false
    @Environment(\.phoneTheme) private var theme

    private let columns = [GridItem(.adaptive(minimum: 76), spacing: 12)]
    /// How far the selection ring's outer edge is from the icon's.
    private let ring: CGFloat = 5

    var body: some View {
        List {
            if !jar.unlocked {
                Section {
                    Button { showTipJar = true } label: {
                        Label("Leave a tip to unlock every icon", systemImage: "heart")
                    }
                    // For sponsors only: never a way to sponsor (GitHubSponsor).
                    if GitHubSponsor.available {
                        Button { showSponsorSignIn = true } label: {
                            Label("Already a GitHub Sponsor? Sign In", systemImage: "person.crop.circle.badge.checkmark")
                        }
                    }
                }
            }
            ForEach(AppIconChoice.groups, id: \.0) { group, icons in
                Section(group) {
                    LazyVGrid(columns: columns, spacing: 16) {
                        ForEach(icons) { cell($0) }
                    }
                    .padding(.vertical, 8)
                }
            }
        }
        .themedScreenBackground()
        .navigationTitle("App Icon")
        .navigationBarTitleDisplayMode(.inline)
        .navigationDestination(isPresented: $showTipJar) { TipJarScreen() }
        .sheet(isPresented: $showSponsorSignIn) { GitHubSponsorSheet() }
        .task { await jar.refreshHistory() }
    }

    private func cell(_ icon: AppIconChoice) -> some View {
        let locked = icon.alternateName != nil && !jar.unlocked
        return Button {
            if locked {
                Haptics.refuse()
                showTipJar = true
            } else {
                choose(icon)
            }
        } label: {
            VStack(spacing: 6) {
                AppIconImage(icon: icon)
                    .opacity(locked ? 0.45 : 1)
                    .overlay {
                        // Concentric with the icon: its radius plus the gap.
                        RoundedRectangle(cornerRadius: 60 * AppIconImage.cornerFraction + ring, style: .continuous)
                            .strokeBorder(theme.accent, lineWidth: 3)
                            .padding(-ring)
                            .opacity(selected == icon.name ? 1 : 0)
                    }
                    .overlay(alignment: .bottomTrailing) {
                        if locked {
                            Image(systemName: "lock.fill")
                                .font(.caption2.bold())
                                .foregroundStyle(.white)
                                .padding(5)
                                .background(.black.opacity(0.6), in: Circle())
                                .offset(x: 4, y: 4)
                        }
                    }
                Text(icon.title)
                    .font(.caption)
                    .foregroundStyle(locked ? .secondary : .primary)
                    .lineLimit(1)
                    .minimumScaleFactor(0.8)
            }
        }
        .buttonStyle(.plain)
        .accessibilityLabel(locked ? "\(icon.title), locked" : icon.title)
        .accessibilityAddTraits(selected == icon.name ? .isSelected : [])
    }

    private func choose(_ icon: AppIconChoice) {
        guard icon.name != selected else { return }
        let previous = selected
        selected = icon.name
        Task {
            do {
                try await UIApplication.shared.setAlternateIconName(icon.alternateName)
            } catch {
                selected = previous
            }
        }
    }
}
