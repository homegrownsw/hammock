import SwiftUI

/// ViewThatFits, for a row of controls (a pane header's buttons, the message
/// box's model and context): the first child whose width fits, each measured
/// only once it's needed (and again only when a child changes) rather than
/// at every layout around it. ViewThatFits measures its children each time:
/// menus and buttons, at each key typed in the message box, were most of
/// what typing cost. The others are there at no size, cut off
/// (firstThatFitsChoice).
public struct FirstThatFits: Layout {
    /// Each child's own size, once it's been asked for.
    public struct Cache { var ideal: [CGSize?] }

    public init() {}

    public func makeCache(subviews: Subviews) -> Cache {
        Cache(ideal: Array(repeating: nil, count: subviews.count))
    }

    /// Which of `count` shows in `width`: the first that fits, else the last.
    static func choice(_ width: CGFloat?, count: Int, ideal: (Int) -> CGFloat) -> Int {
        guard let width, count > 0 else { return 0 }
        return (0..<count - 1).first { ideal($0) <= width + 0.5 } ?? count - 1
    }

    private func size(_ i: Int, _ subviews: Subviews, _ cache: inout Cache) -> CGSize {
        if let s = cache.ideal[i] { return s }
        let s = subviews[i].sizeThatFits(.unspecified)
        cache.ideal[i] = s
        return s
    }

    public func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout Cache) -> CGSize {
        guard !subviews.isEmpty else { return .zero }
        let c = Self.choice(proposal.width, count: subviews.count) { size($0, subviews, &cache).width }
        return size(c, subviews, &cache)
    }

    /// None of its own. The default asks every child for theirs, measuring
    /// the ones that don't show.
    public func explicitAlignment(of guide: VerticalAlignment, in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout Cache) -> CGFloat? { nil }
    public func explicitAlignment(of guide: HorizontalAlignment, in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout Cache) -> CGFloat? { nil }


    public func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout Cache) {
        // What it's given, not what it was asked about: a stack asks its
        // children about more room than it then gives them.
        let c = Self.choice(bounds.width, count: subviews.count) { size($0, subviews, &cache).width }
        for (i, s) in subviews.enumerated() {
            let size = i == c ? size(i, subviews, &cache) : .zero
            s.place(at: CGPoint(x: bounds.minX, y: bounds.midY), anchor: .leading, proposal: ProposedViewSize(size))
        }
    }
}

extension View {
    /// A child of FirstThatFits: its own size when it's the one shown,
    /// none (and cut off) when it isn't. Clipping cuts off only what's
    /// drawn: the content shape keeps clicks off its buttons too, which lie
    /// over those of the one that shows.
    public func firstThatFitsChoice() -> some View {
        frame(minWidth: 0, maxWidth: .infinity, minHeight: 0, maxHeight: .infinity, alignment: .leading)
            .clipShape(UnlessEmpty())
            .contentShape(UnlessEmpty())
    }
}

/// All of a view, what it draws just past its bounds too (a ring's stroke),
/// or none of one at no size.
private struct UnlessEmpty: Shape {
    func path(in rect: CGRect) -> Path {
        rect.width < 1 || rect.height < 1 ? Path() : Path(rect.insetBy(dx: -4, dy: -4))
    }
}
