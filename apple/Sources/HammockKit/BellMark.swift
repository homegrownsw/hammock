import SwiftUI

/// A tab's mark that a program in it rang the bell while you weren't
/// looking (Pane.bell), until you look.
public struct BellMark: View {
    var size: CGFloat

    public init(size: CGFloat = 11) { self.size = size }

    public var body: some View {
        Image(systemName: "bell.fill")
            .font(.system(size: size, weight: .medium))
            .foregroundStyle(.secondary)
            .accessibilityLabel("Bell rang")
    }
}
