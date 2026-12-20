import CoreGraphics
import Foundation

/// What a pane, or a part of a layout, wants along a split: the size it
/// works best at, the least it's usable at, whether it puts more room to
/// use, and when it gives room up to the panes beside it. Each app says it
/// for each kind of pane (a simulator wants its screen's width, a terminal
/// a hundred columns); `SplitSizing` shares a split out by it.
public struct PaneSizeIntent: Equatable, Sendable {
    /// The least it's usable at.
    public var min: CGFloat
    /// What it works best at.
    public var want: CGFloat
    /// It puts more room than it wants to use (a terminal does, a
    /// simulator's screen doesn't).
    public var grows: Bool
    /// When it gives room up, short of it: lower first.
    public var yields: Int
    /// The most it can use: a divider stops there (a simulator's screen,
    /// past which it only gets margins).
    public var max: CGFloat?

    public init(min: CGFloat, want: CGFloat, grows: Bool, yields: Int, max: CGFloat? = nil) {
        self.min = min
        self.want = Swift.max(want, min)
        self.grows = grows
        self.yields = yields
        self.max = max.map { Swift.max($0, self.want) }
    }

    /// Dragged to size: it wants that, and keeps it until everything else
    /// beside it is down to its least.
    func dragged(to size: CGFloat) -> PaneSizeIntent {
        var to = Swift.max(size, min)
        if let max { to = Swift.min(to, max) }
        return PaneSizeIntent(min: min, want: to, grows: false, yields: SplitSizing.draggedYields, max: max)
    }
}

/// Shares a split's length out among its children by what each wants
/// (PaneSizeIntent), the room left over going to those that grow by their
/// weights (Split.weights), and a child someone dragged to a size
/// (Split.sizes) keeping it.
///
/// - Every child gets what it wants: one dragged, its size.
/// - Room to spare goes to the children that grow. Weights all equal
///   (splits as made, or after a double-click), each still gets at least
///   what it wants; weights someone dragged apart are shares of their room,
///   down to the least each can have.
/// - Short of room, children give it up toward their least in order
///   (`yields`), one dragged last; short even of that, all shrink alike.
public enum SplitSizing {
    /// When a child dragged to a size gives up room: last.
    static let draggedYields = Int.max

    /// Each child's length along a split of `total` (its gaps left out).
    /// `sizes` are the dragged sizes (0: none); weights and sizes of the
    /// wrong length count as equal, and none.
    public static func lengths(_ intents: [PaneSizeIntent], weights: [CGFloat], sizes: [CGFloat], total: CGFloat) -> [CGFloat] {
        let n = intents.count
        guard n > 0 else { return [] }
        let total = Swift.max(total, 0)
        let w = normalised(weights, n)
        let kids = intents.indices.map { i in
            sizes.count == n && sizes[i] > 0 ? intents[i].dragged(to: sizes[i]) : intents[i]
        }
        let growers = kids.indices.filter { kids[$0].grows }
        let byHand = draggedApart(growers.map { w[$0] })
        // What each starts at: its want, or a grower whose weights were set
        // by hand its least (its share is what it gets).
        var len = kids.map { $0.grows && byHand ? $0.min : $0.want }
        let sum = len.reduce(0, +)
        if sum <= total {
            let spare = total - sum
            if !growers.isEmpty {
                fill(&len, growers, weights: w, total: growers.reduce(spare) { $0 + len[$1] })
            } else {
                // Nothing grows (a files pane beside a simulator): the room
                // goes to those not dragged to a size, by weight.
                let free = kids.indices.filter { kids[$0].yields != draggedYields }
                let to = free.isEmpty ? Array(kids.indices) : free
                let tw = to.reduce(0) { $0 + w[$1] }
                for i in to { len[i] += spare * (tw > 0 ? w[i] / tw : 1 / CGFloat(to.count)) }
            }
            return len
        }
        var excess = sum - total
        for rank in Set(kids.map(\.yields)).sorted() where excess > 0 {
            let group = kids.indices.filter { kids[$0].yields == rank }
            let give = group.reduce(0) { $0 + Swift.max(len[$1] - kids[$1].min, 0) }
            guard give > 0 else { continue }
            let take = Swift.min(excess, give)
            for i in group { len[i] -= Swift.max(len[i] - kids[i].min, 0) * take / give }
            excess -= take
        }
        if excess > 0.5 {
            let all = len.reduce(0, +)
            if all > 0 { len = len.map { $0 * total / all } }
        }
        return len
    }

    /// What a part of a layout wants along a split running one way
    /// (horizontal: side by side), `cross` long the other way, with `gap`
    /// between panes; `leaf` says it for one pane.
    public static func intent(of layout: PaneLayout, horizontal: Bool, cross: CGFloat, gap: CGFloat,
                              leaf: (String, Bool, CGFloat) -> PaneSizeIntent) -> PaneSizeIntent {
        switch layout.node {
        case .paneID(let id):
            return leaf(id, horizontal, cross)
        case .split(let s):
            let n = s.children.count
            guard n > 0 else { return PaneSizeIntent(min: 0, want: 0, grows: true, yields: 0) }
            let gaps = gap * CGFloat(n - 1)
            if (s.direction != .vertical) == horizontal {
                // Along it: one after another.
                let sizes = s.sizes.count == n ? s.sizes.map(CGFloat.init) : []
                let kids = s.children.indices.map { i in
                    let k = intent(of: s.children[i], horizontal: horizontal, cross: cross, gap: gap, leaf: leaf)
                    return sizes.isEmpty || sizes[i] <= 0 ? k : k.dragged(to: sizes[i])
                }
                let max: CGFloat? = kids.allSatisfy { $0.max != nil } ? kids.reduce(gaps) { $0 + $1.max! } : nil
                return PaneSizeIntent(min: kids.reduce(gaps) { $0 + $1.min }, want: kids.reduce(gaps) { $0 + $1.want },
                                      grows: kids.contains { $0.grows }, yields: kids.map(\.yields).min() ?? 0, max: max)
            }
            // Across it: side by side the other way, each its share of cross.
            let w = normalised(s.weights.map(CGFloat.init), n)
            let kids = s.children.indices.map { i in
                intent(of: s.children[i], horizontal: horizontal, cross: Swift.max(cross - gaps, 0) * w[i], gap: gap, leaf: leaf)
            }
            let max: CGFloat? = kids.allSatisfy { $0.max != nil } ? kids.map { $0.max! }.max() : nil
            return PaneSizeIntent(min: kids.map(\.min).max() ?? 0, want: kids.map(\.want).max() ?? 0,
                                  grows: kids.contains { $0.grows }, yields: kids.map(\.yields).min() ?? 0, max: max)
        case nil:
            return PaneSizeIntent(min: 0, want: 0, grows: true, yields: 0)
        }
    }

    /// Weights for n children: these, normalised, or equal when they don't fit.
    static func normalised(_ w: [CGFloat], _ n: Int) -> [CGFloat] {
        let total = w.reduce(0, +)
        guard w.count == n, total > 0, total.isFinite, w.allSatisfy({ $0 > 0 }) else {
            return Array(repeating: 1 / CGFloat(Swift.max(n, 1)), count: n)
        }
        return w.map { $0 / total }
    }

    /// Weights someone dragged apart, rather than equal as splits make them.
    static func draggedApart(_ w: [CGFloat]) -> Bool {
        guard let lo = w.min(), let hi = w.max(), lo > 0 else { return false }
        return hi / lo > 1.01
    }

    /// Shares total among children `of` by weight, none below what it has
    /// already (its floor in len).
    private static func fill(_ len: inout [CGFloat], _ of: [Int], weights w: [CGFloat], total: CGFloat) {
        var open = of, room = total
        let floor = len
        while !open.isEmpty {
            let tw = open.reduce(0) { $0 + w[$1] }
            let per = tw > 0 ? room / tw : 0
            let pinned = open.filter { w[$0] * per < floor[$0] }
            if pinned.isEmpty {
                for i in open { len[i] = w[i] * per }
                return
            }
            for i in pinned {
                len[i] = floor[i]
                room -= floor[i]
            }
            open.removeAll { pinned.contains($0) }
        }
    }
}

/// What a pane shows, for what it wants along a split as the Mac draws it
/// (SplitSizing.intent(_:horizontal:cross:cell:)).
public enum PaneWants: Equatable, Sendable {
    /// A terminal: nothing of its own, it takes what the others leave.
    case terminal
    /// An agent's conversation: as a terminal, and gives room up first.
    case agentView
    /// A file or a log, read as text.
    case text
    /// A web page: a narrow site's width.
    case page
    /// Two files side by side.
    case diff
    /// A sidebar's width, and no more.
    case files
    /// A simulator or device: its screen, framed (its size in points),
    /// fitted to the pane's other side.
    case device(CGSize)
}

extension SplitSizing {
    /// A pane's header, over terminals, editors, simulators and the rest.
    public static let paneHeader: CGFloat = 28
    /// The margin a simulator pane keeps around its device, each side.
    public static let deviceMargin: CGFloat = 16
    /// A Mac window's content, about: for a picture of a tab drawn as the
    /// Mac would, when its own window isn't known (on a phone).
    public static let typicalWindow = CGSize(width: 1400, height: 900)

    /// A column of terminal text across and a row high, in points, at a
    /// text size (the Mac's is 13 unless set).
    public static func cell(textSize: CGFloat = 13) -> CGSize {
        CGSize(width: (textSize * 0.6).rounded(), height: (textSize * 1.25).rounded())
    }

    /// A device's screen and frame before its view has said: an iPhone,
    /// or a TV.
    public static func deviceShape(platform: String) -> CGSize {
        platform.hasSuffix("TV") ? CGSize(width: 1964, height: 1124) : CGSize(width: 450, height: 902)
    }

    /// The order panes give room up in, short of it.
    private enum Yields: Int {
        case agentView, terminal, text, page, files, device
    }

    /// What a pane showing `wants` wants along a split running side by side
    /// (horizontal) or stacked, cross long the other way, with terminal
    /// text `cell` big.
    public static func intent(_ wants: PaneWants, horizontal: Bool, cross: CGFloat, cell c: CGSize = cell()) -> PaneSizeIntent {
        func cols(_ min: CGFloat, _ want: CGFloat, grows: Bool = true, _ y: Yields) -> PaneSizeIntent {
            PaneSizeIntent(min: min * c.width, want: want * c.width, grows: grows, yields: y.rawValue)
        }
        func rows(_ min: CGFloat, _ want: CGFloat, _ y: Yields) -> PaneSizeIntent {
            PaneSizeIntent(min: min * c.height + paneHeader, want: want * c.height + paneHeader, grows: true, yields: y.rawValue)
        }
        switch wants {
        case .terminal:
            return horizontal ? cols(40, 40, .terminal) : rows(8, 8, .terminal)
        case .agentView:
            return horizontal ? cols(32, 32, .agentView) : rows(8, 8, .agentView)
        case .text:
            return horizontal ? cols(50, 80, .text) : rows(8, 16, .text)
        case .page:
            return horizontal ? PaneSizeIntent(min: 375, want: 640, grows: true, yields: Yields.page.rawValue)
                : PaneSizeIntent(min: 300, want: 600, grows: true, yields: Yields.page.rawValue)
        case .diff:
            return horizontal ? cols(100, 160, .page) : rows(12, 24, .page)
        case .files:
            return horizontal ? cols(20, 32, grows: false, .files) : rows(6, 12, .files)
        case .device(let shape):
            let margin = deviceMargin * 2
            let y = Yields.device.rawValue
            guard shape.width > 0, shape.height > 0 else { return PaneSizeIntent(min: 160, want: 400, grows: false, yields: y) }
            let fit = horizontal ? max(cross - paneHeader - margin, 0) / shape.height * shape.width + margin
                : max(cross - margin, 0) / shape.width * shape.height + margin + paneHeader
            return PaneSizeIntent(min: 160, want: max(fit, 240), grows: false, yields: y, max: max(fit, 240))
        }
    }
}
