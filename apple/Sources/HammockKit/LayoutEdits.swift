import Foundation

// Rearranging a tab's split tree as a pane is dragged through it: taken out,
// put beside another pane on one of its sides, or swapped with one. As the
// daemon edits them (internal/daemon/layout.go): weights stay fractions of
// their split that add up to 1, an even split stays even, and the sizes
// panes were dragged to (Split.sizes) stay with them.

extension PaneLayout {
    /// A pane on its own.
    public static func leaf(_ id: String) -> PaneLayout {
        var l = PaneLayout()
        l.paneID = id
        return l
    }

    /// The layout with pane id gone: its share goes to the others of its
    /// split, and a split left with one child becomes that child. Nil when
    /// nothing is left.
    public func removing(_ id: String) -> PaneLayout? {
        switch node {
        case .paneID(let p):
            return p == id ? nil : self
        case .split(var s):
            let w = Self.weights(s), sz = Self.sizes(s)
            var children: [PaneLayout] = [], kept: [Float] = [], sizes: [Float] = []
            for (i, c) in s.children.enumerated() {
                guard let c = c.removing(id) else { continue }
                children.append(c)
                kept.append(w[i])
                sizes.append(sz[i])
            }
            if children.isEmpty { return nil }
            if children.count == 1 { return children[0] }
            s.children = children
            s.weights = Self.normalised(kept)
            s.sizes = Self.compact(sizes)
            var l = self
            l.split = s
            return l
        case nil:
            return nil
        }
    }

    /// The layout with pane id put beside target, on the side `edge` names:
    /// in target's own split when that runs the same way (joining it,
    /// and its panes sharing it out as before, the newcomer an average
    /// share), else in a new split of the two, half each.
    /// Unchanged if target isn't in it.
    public func inserting(_ id: String, beside target: String, direction: SplitDirection, before: Bool) -> PaneLayout {
        switch node {
        case .paneID(let p):
            guard p == target else { return self }
            var s = Hammock_V1_Split()
            s.direction = direction
            s.children = before ? [.leaf(id), self] : [self, .leaf(id)]
            s.weights = [0.5, 0.5]
            var l = PaneLayout()
            l.split = s
            return l
        case .split(var s):
            var w = Self.weights(s)
            if s.direction == direction || (direction == .horizontal && s.direction == .unspecified),
               let i = s.children.firstIndex(where: { if case .paneID(let p) = $0.node { return p == target } else { return false } }) {
                let n = Float(w.count), keep = n / (n + 1)
                var sizes = Self.sizes(s)
                let at = before ? i : i + 1
                w = w.map { $0 * keep }
                w.insert(1 - keep, at: at)
                sizes.insert(0, at: at)
                s.children.insert(.leaf(id), at: at)
                s.weights = Self.normalised(w)
                s.sizes = Self.compact(sizes)
            } else {
                s.children = s.children.map { $0.inserting(id, beside: target, direction: direction, before: before) }
                s.weights = w
            }
            var l = self
            l.split = s
            return l
        case nil:
            return self
        }
    }

    /// The layout with pane id along one whole side of it (before: the left
    /// or top): joining the outermost split when that runs the same way,
    /// else beside all of it, half each.
    public func inserting(_ id: String, along direction: SplitDirection, before: Bool) -> PaneLayout {
        if case .split(var s) = node, s.direction == direction || (direction == .horizontal && s.direction == .unspecified) {
            let w = Self.weights(s), n = Float(w.count), keep = n / (n + 1)
            var weights = w.map { $0 * keep }, sizes = Self.sizes(s)
            let at = before ? 0 : s.children.count
            weights.insert(1 - keep, at: at)
            sizes.insert(0, at: at)
            s.children.insert(.leaf(id), at: at)
            s.weights = Self.normalised(weights)
            s.sizes = Self.compact(sizes)
            var l = self
            l.split = s
            return l
        }
        var s = Hammock_V1_Split()
        s.direction = direction
        s.children = before ? [.leaf(id), self] : [self, .leaf(id)]
        s.weights = [0.5, 0.5]
        var l = PaneLayout()
        l.split = s
        return l
    }

    /// The layout with two panes' places exchanged.
    public func swapping(_ a: String, _ b: String) -> PaneLayout {
        var l = self
        switch node {
        case .paneID(let id): l.paneID = id == a ? b : id == b ? a : id
        case .split(var s):
            s.children = s.children.map { $0.swapping(a, b) }
            l.split = s
        case nil: break
        }
        return l
    }

    private static func weights(_ s: Hammock_V1_Split) -> [Float] {
        let n = s.children.count
        return s.weights.count == n ? s.weights : Array(repeating: 1 / Float(max(n, 1)), count: n)
    }

    /// Each child's dragged size (0: none).
    private static func sizes(_ s: Hammock_V1_Split) -> [Float] {
        s.sizes.count == s.children.count ? s.sizes : Array(repeating: 0, count: s.children.count)
    }

    /// Sizes, or none when none is set.
    private static func compact(_ sizes: [Float]) -> [Float] { sizes.contains { $0 > 0 } ? sizes : [] }

    private static func normalised(_ w: [Float]) -> [Float] {
        let total = w.reduce(0, +)
        return total > 0 ? w.map { $0 / total } : w.map { _ in 1 / Float(max(w.count, 1)) }
    }
}
