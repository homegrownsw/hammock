import HammockKit
import SwiftUI

struct TabDetailView: View {
    let model: AppModel
    let tab: WorkspaceTab

    @AppStorage(SidebarHiding.key) private var storedSidebarHidden = false
    @Environment(\.windowScope) private var scope
    /// No sidebar beside the panes: hidden, or a window of its own without one.
    private var sidebarHidden: Bool { scope.map { !$0.showsSidebar } ?? storedSidebarHidden }
    /// The title dims in a window in the background, as the system's does.
    @Environment(\.appearsActive) private var windowActive

    var body: some View {
        VStack(spacing: 0) {
            TabPanes(model: model, tab: tab, focusedPaneID: currentFocus)
            .onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: { PaneDrag.shared.areas[tab.id] = $0 }
            // Spacious spacing: the panes stand off the window's edges (right,
            // bottom, and left with the sidebar hidden), not the toolbar's or
            // the sidebar's: those meet them, as compact's do. With the title
            // bar hidden, they go up under the toolbar, as far from the
            // window's top as from its bottom.
            .padding(EdgeInsets(top: hideTitle ? PaneLook.inset : 0, leading: sidebarHidden ? PaneLook.inset : 0, bottom: PaneLook.inset, trailing: PaneLook.inset))
            // A pane floating: the splits close up around it as its card grows out.
            // (Only then: an animation(nil) here would take the pane
            // animation off panes opening and closing.)
            .transaction(value: tab.layout) { t in
                if FloatMotion.shared.animatesLayout, let a = PaneMotion.when(PaneDrag.shuffle) { t.animation = a }
            }
            // Floating panes over the splits, in the same space.
            .overlay { FloatLayer(model: model, tab: tab, focusedPaneID: currentFocus) }
            .coordinateSpace(paneSpace)
            FloatShelf(model: model, tab: tab, sidebarHidden: sidebarHidden)
        }
        .ignoresSafeArea(.container, edges: hideTitle ? .top : [])
        // The window's buttons over the top-left pane (no sidebar for them
        // to sit over): its header makes room for them.
        .environment(\.paneHeaderClearance, hideTitle && sidebarHidden ? PaneLook.windowButtonsWidth : 0)
        .coordinateSpace(tabSpace)
        .animation(PaneMotion.when(PaneMotion.lively), value: tab.floating.filter(\.minimised).count)
        // Moving focus to another pane (⌘]) zooms that one instead.
        .onChange(of: model.focusedPaneID) { _, id in if let id { PaneZoom.shared.follow(id, in: tab) } }
            // Compact: the hairlines between panes. Spacious: the panes sit
            // on the tab's background (HammockApp's detail: an empty Group's).
            // Not under the toolbar, which shows that background either way.
            .background(PaneLook.spacious ? Color.clear : Color(nsColor: .separatorColor), ignoresSafeAreaEdges: [])
            .navigationTitle(model.title(of: tab))
            .navigationSubtitle(subtitle)
            // The window's own title stays (the Window menu, Mission Control),
            // but the toolbar draws ours, so it can type itself in as the
            // sidebar's row does (TabTitleText).
            .toolbar(removing: .title)
            .toolbar {
                if !hideTitle {
                ToolbarItem(placement: .navigation) {
                    VStack(alignment: .leading, spacing: 1) {
                        TabTitleText(model: model, tab: tab)
                            .font(.headline)
                            .foregroundStyle(windowActive ? .primary : .tertiary)
                            .lineLimit(1)
                        if !subtitle.isEmpty {
                            Text(subtitle)
                                .font(.subheadline)
                                .foregroundStyle(windowActive ? .secondary : .tertiary)
                                .lineLimit(1)
                                .truncationMode(.middle)
                        }
                    }
                    .modifier(WinterTitle())
                    .padding(.leading, 15) // where the system's title sits
                    .allowsHitTesting(false) // the window still drags (and zooms) from it
                }
                .sharedBackgroundVisibility(.hidden)
                // The buttons stay at the trailing edge, as with the system's title.
                ToolbarSpacer(.flexible)
                ToolbarItemGroup(placement: .primaryAction) {
                    // Each opens a menu of what to open: a terminal, browser or simulator.
                    Menu {
                        SplitMenuItems(model: model, focusedIn: tab.id, direction: .horizontal)
                    } label: { Label("Split Right", systemImage: "rectangle.split.2x1") }
                        .help(Keys.hint("Split Right", "split_right", for: "a terminal"))
                    Menu {
                        SplitMenuItems(model: model, focusedIn: tab.id, direction: .vertical)
                    } label: { Label("Split Down", systemImage: "rectangle.split.1x2") }
                        .help(Keys.hint("Split Down", "split_down", for: "a terminal"))
                }
                ToolbarItem(placement: .primaryAction) {
                    if let group = model.group(of: tab), let c = model.computer(of: group) {
                        // On another of your computers.
                        Menu {
                            Text("On \(c.name) · \(c.status)")
                            Divider()
                            Button("Show Only \(c.name)") { model.computerFilter = c.userID }
                        } label: { Label { Text("On \(c.name)") } icon: { ComputerIcon(c, size: 13) } }
                        .help("This tab runs on \(c.name)")
                    } else if let group = model.group(of: tab), group.isRemote {
                        Menu {
                            Text("Shared by \(model.hostLabel(of: group))")
                            Text(group.canDrive ? "You can drive" : "You can view")
                            Divider()
                            Button("Leave Group", role: .destructive) { CloseGuard.leave(model, group: group) }
                        } label: { Label("Shared Group", systemImage: "person.2.fill") }
                        .help("Shared with you")
                    } else if let group = model.group(of: tab), SharingUI.canShare(group) {
                        Button { SharingUI.shared.shareGroup = tab.groupID } label: {
                            Label("Share Group", systemImage: model.group(of: tab)?.isShared == true ? "person.2.fill" : "person.2")
                        }
                        .help("Share this Group…")
                    }
                }
                }
            }
    }

    /// Hide Title Bar: no title or buttons over the panes, which go up to the top.
    private var hideTitle: Bool { AppConfig.shared.hideTitleBar }

    private var currentFocus: String {
        if let f = model.focusedPaneID, model.panes[f]?.tabID == tab.id { return f }
        return tab.focusedPaneID
    }

    private var subtitle: String {
        let group = model.group(of: tab).map { model.title(of: $0) } ?? ""
        let cwd = model.panes[currentFocus].map { $0.kind == .browser ? (URL(string: $0.url)?.host() ?? "") : $0.shortCwd } ?? ""
        return cwd.isEmpty ? group : "\(group) — \(cwd)"
    }
}

/// The tab's splits, as LayoutView draws them: a view of its own, so a
/// pane dragged through the tab (the layout it would make, at each turn)
/// and zooming are read here, not by the tab, whose toolbar's menus AppKit
/// builds again each time the tab's body runs.
private struct TabPanes: View {
    let model: AppModel
    let tab: WorkspaceTab
    let focusedPaneID: String

    var body: some View {
        LayoutView(model: model, layout: PaneDrag.shared.layout(for: tab.id) ?? tab.layout, focusedPaneID: focusedPaneID,
                   zoomed: PaneZoom.shared.zoomed(in: tab)) { newLayout in
            model.setLayout(tab.id, newLayout)
        }
    }
}

/// Renders a tab's split tree, flat: every pane is one view, keyed by its
/// id, put where the tree (`PanePlan`) places it. A pane keeps its view
/// whatever happens to the tree around it (split beside, its neighbour
/// closed, swapped, zoomed), so its place animates from where it was to where
/// it goes, and its terminal is never built again. `update` receives an
/// edited copy of the layout (new weights after a divider drag).
struct LayoutView: View {
    let model: AppModel
    let layout: PaneLayout
    let focusedPaneID: String
    /// The tab's zoomed pane, if any (see PanePlan).
    var zoomed: String? = nil
    let update: (PaneLayout) -> Void
    /// A divider being dragged: its split, and the weights then and now.
    @State private var drag: PanePlan.Drag?
    /// Panes opening and closing, and drawing again as they go.
    @State private var openClose = OpenCloseMotion()
    @State private var redraws = 0
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.paneHeaderClearance) private var clearance
    @AppStorage(SidebarHiding.key) private var storedSidebarHidden = false
    @Environment(\.windowScope) private var scope
    private var sidebarHidden: Bool { scope.map { !$0.showsSidebar } ?? storedSidebarHidden }

    var body: some View {
        GeometryReader { geo in
            let area = CGRect(origin: .zero, size: geo.size)
            let _ = redraws
            let (plan, ghosts) = openClose.plan(layout, in: area, zoomed: zoomed, gap: PaneLook.gap, drag: drag, intent: intent) { redraws &+= 1 }
            let dragged = PaneDrag.shared.hidden
            let tiles = plan.tiles + ghosts + parked(dragged, placed: plan.tiles)
            ZStack(alignment: .topLeading) {
                // Compact: the panes' own background under them, and the
                // hairlines between them drawn on it, each moving with its
                // pane. Spacious: the tab's background (an empty Group's).
                if PaneLook.spacious {
                    Color.clear.allowsHitTesting(false)
                } else {
                    PaneLook.background(dark: colorScheme == .dark).allowsHitTesting(false)
                    ForEach(PanePlan.lines(tiles: tiles, bars: plan.bars, in: area, gap: PaneLook.gap)) { line in
                        Rectangle().fill(Color(nsColor: .separatorColor))
                            .frame(width: line.rect.width, height: line.rect.height)
                            .offset(x: line.rect.minX, y: line.rect.minY)
                            .allowsHitTesting(false)
                    }
                }
                // In order, explicitly: a pane leaving stays over the background
                // (SwiftUI draws a removed view of a ZStack at the back otherwise).
                // Where a dragged pane will go: its place, empty.
                if let dragged, let t = plan.tiles.first(where: { $0.id == dragged }) {
                    PaneDropWell(rect: t.clip, shape: shape(at: t.clip, in: area)).zIndex(0.5)
                }
                ForEach(tiles) { t in
                    // Dragged, it's the card (PaneDragLayer): here, out of
                    // sight, at the size it was picked up at. While a pane's
                    // dragged, none is hit (or hovered: each would work out
                    // its hover again as the panes move under the pointer).
                    tile(t.id == dragged ? held(t) : t, in: area).opacity(t.id == dragged ? 0 : 1).allowsHitTesting(dragged == nil).zIndex(1)
                }
                ForEach(tiles.filter { !$0.folded && $0.id != dragged }) { t in
                    PaneFocusRing(rect: t.clip, on: t.id == focusedPaneID && sharesTab(t.id) && AppConfig.shared.activePaneBorder,
                                  outlined: PaneLook.spacious, flushLeading: flushWithSidebar(t.clip, in: area),
                                  shape: shape(at: t.clip, in: area))
                        .zIndex(1.5)
                }
                ForEach(plan.bars) { bar($0, in: area).zIndex(2) }
                ForEach(plan.dividers) { DividerHandle(d: $0, drag: $drag, layout: layout, update: update).zIndex(3) }
                    .allowsHitTesting(PaneDrag.shared.drag == nil)
            }
            // A hairline beside a pane of no size at the tab's edge stays in it.
            // Spacious, the border's outer half at the tab's edge shows.
            .clipShape(Rectangle().inset(by: PaneLook.spacious ? -PaneLook.borderWidth : 0))
        }
        .onReceive(NotificationCenter.default.publisher(for: PaneMotion.settled)) { _ in
            if openClose.settled() { redraws &+= 1 }
        }
    }

    /// What each pane wants along a split (PaneSizing).
    private var intent: PanePlan.Intent {
        { [model] id, horizontal, cross in PaneSizing.intent(model, id, horizontal: horizontal, cross: cross) }
    }

    /// The dragged pane, at the size it had when picked up (PaneDrag.heldSize).
    private func held(_ t: PanePlan.Tile) -> PanePlan.Tile {
        guard let size = PaneDrag.shared.heldSize else { return t }
        let r = CGRect(origin: t.rect.origin, size: size)
        return PanePlan.Tile(id: t.id, rect: r, clip: r, folded: t.folded, horizontal: t.horizontal)
    }

    /// The dragged pane, out of the splits (over the sidebar): kept where it
    /// was, out of sight, so its view (and its terminal's size) stays.
    private func parked(_ id: String?, placed: [PanePlan.Tile]) -> [PanePlan.Tile] {
        guard let id, !placed.contains(where: { $0.id == id }), let r = PaneDrag.shared.parked,
              let tab = PaneDrag.shared.drag?.tabID, placed.contains(where: { model.panes[$0.id]?.tabID == tab }) else { return [] }
        return [PanePlan.Tile(id: id, rect: r, clip: r, folded: false)]
    }

    /// A pane against the sidebar, which would cut off the outer half of a
    /// line on its edge.
    private func flushWithSidebar(_ rect: CGRect, in area: CGRect) -> Bool {
        PaneLook.spacious && !sidebarHidden && rect.minX <= area.minX + 0.5
    }

    /// A pane's shape here (PaneLook.shape(at:in:sidebarHidden:)).
    private func shape(at rect: CGRect, in area: CGRect) -> UnevenRoundedRectangle {
        PaneLook.shape(at: rect, in: area, sidebarHidden: sidebarHidden)
    }

    private func tile(_ t: PanePlan.Tile, in area: CGRect) -> some View {
        let shape = shape(at: t.clip, in: area)
        return PaneView(model: model, paneID: t.id, isFocused: t.id == focusedPaneID)
            .environment(\.paneHeaderClearance, t.clip.minX <= area.minX + 0.5 && t.clip.minY <= area.minY + 0.5 ? clearance : 0)
            // Panes making room for a dragged one: what's in it goes to its
            // new size at once, its box moving (PaneMotion.BoxesOnly).
            .transaction { if $0[PaneMotion.BoxesOnly.self] { $0.animation = nil } }
            .frame(width: t.rect.width, height: t.rect.height, alignment: .topLeading)
            .geometryGroup()
            .clipShape(shape.inset(by: PaneLook.contentInset))
            .modifier(PaneFocusLook(isFocused: t.id == focusedPaneID, among: sharesTab(t.id), shape: shape))
            .environment(\.paneFolded, t.folded)
            .allowsHitTesting(!t.folded)
            // Folded under a zoomed pane: at its own size, clipped to its
            // bar, so unzooming uncovers it and its terminal never shrinks
            // to a sliver.
            .frame(width: t.rect.width, height: t.rect.height)
            .offset(x: t.rect.minX - t.clip.minX, y: t.rect.minY - t.clip.minY)
            .frame(width: t.clip.width, height: t.clip.height, alignment: .topLeading)
            .clipShape(shape.inset(by: PaneLook.contentInset))
            .offset(x: t.clip.minX, y: t.clip.minY)
            // Opened or closed, it grows from or shrinks to no size at its
            // neighbour's edge (OpenCloseMotion); floated or docked, its card
            // covers where it goes or went.
            .transition(PaneMotion.Fade(id: t.id))
    }

    private func bar(_ b: PanePlan.Bar, in area: CGRect) -> some View {
        FoldedPanes(model: model, layout: b.layout, vertical: b.vertical)
            .frame(width: b.rect.width, height: b.rect.height)
            .clipShape(shape(at: b.rect, in: area))
            .offset(x: b.rect.minX, y: b.rect.minY)
            .transition(.opacity)
    }

    /// Whether the pane has company in its tab (split or floating), so
    /// which one's focused is worth showing.
    private func sharesTab(_ id: String) -> Bool {
        guard let tab = model.panes[id].flatMap({ model.tabs[$0.tabID] }) else { return false }
        return AppModel.paneIDs(tab.layout).count > 1 || !tab.floating.isEmpty
    }

}

/// An invisible, wider hit area over the hairline between two children of a
/// split, to drag: it shows itself, in the theme's colour, under the pointer
/// and while dragged. A double-click makes the two sides the same size.
private struct DividerHandle: View {
    let d: PanePlan.Divider
    @Binding var drag: PanePlan.Drag?
    let layout: PaneLayout
    let update: (PaneLayout) -> Void
    @State private var cursor = ResizeCursor()
    @State private var hovered = false
    @State private var dragging = false
    /// The divider as it was when the drag began: the drag moves it from
    /// there, so it stays under the pointer.
    @State private var start: PanePlan.Divider?

    var body: some View {
        Rectangle()
            .fill(Color.clear)
            .frame(width: d.rect.width, height: d.rect.height)
            .contentShape(Rectangle())
            .overlay {
                Capsule()
                    .fill(Color.themeAccent.opacity(0.7))
                    .frame(width: d.horizontal ? 3 : nil, height: d.horizontal ? nil : 3)
                    .padding(d.horizontal ? .vertical : .horizontal, 4)
                    // Not while a pane's dragged over it: it'd light up as the
                    // pointer crosses it, and morph as the panes move.
                    .opacity((hovered && PaneDrag.shared.drag == nil) || dragging ? 1 : 0)
                    .animation(.easeOut(duration: 0.12), value: hovered || dragging)
                    .allowsHitTesting(false)
            }
            .onHover { inside in
                hovered = inside
                cursor.hover(0, inside, resizeCursor)
            }
            .onDisappear { cursor.gone() }
            .gesture(
                DragGesture(minimumDistance: 1, coordinateSpace: .global)
                    .onChanged { g in
                        dragging = true
                        cursor.drag(resizeCursor)
                        let from = start ?? d
                        start = from
                        let delta = from.horizontal ? g.translation.width : g.translation.height
                        drag = from.dragged(by: delta)
                    }
                    .onEnded { _ in
                        dragging = false
                        start = nil
                        cursor.ended()
                        if let drag {
                            var l = layout
                            PanePlan.setSizing(&l, at: drag.path[...], weights: drag.weights, sizes: drag.sizes)
                            update(l)
                        }
                        drag = nil
                    }
            )
            .onTapGesture(count: 2) { equalise() }
            .accessibilityHidden(true)
            .offset(x: d.rect.minX, y: d.rect.minY)
    }

    private var resizeCursor: NSCursor { d.horizontal ? .resizeLeftRight : .resizeUpDown }

    /// The split sized by its panes again: the sizes either side was dragged
    /// to let go, and the panes that grow sharing evenly.
    private func equalise() {
        guard let (w, sizes) = d.automatic() else { return }
        var l = layout
        withAnimation(PaneMotion.when(.snappy(duration: 0.2))) {
            PanePlan.setSizing(&l, at: d.path[...], weights: w, sizes: sizes)
            update(l)
        }
    }
}

/// Where a tab's panes go: each pane's place, the bars panes fold to under a
/// zoomed one, and the dividers between a split's children.
///
/// A pane zoomed: the child of each split holding it takes the space, and
/// the others fold to bars where they are (a strip beside it in a
/// side-by-side split, a bar above or below in a stacked one). Folded
/// children are laid out as they were, at their own size, against the far
/// side of their bar (as if the zoomed pane slid over them), and clipped to
/// it. Only the zoomed child resizes.
@MainActor
struct PanePlan {
    struct Tile: Identifiable {
        let id: String
        /// The pane's own place.
        let rect: CGRect
        /// What shows of it: its place, or less, folded under a bar.
        let clip: CGRect
        let folded: Bool
        /// Which way its split runs (nil: alone in its tab).
        var horizontal: Bool? = nil
    }
    struct Bar: Identifiable {
        let id: String
        let layout: PaneLayout
        let rect: CGRect
        let vertical: Bool
    }
    struct Divider: Identifiable {
        var id: String { path.map(String.init).joined(separator: ".") + ":\(index)" }
        /// The split's place in the tree: child indexes from the root.
        let path: [Int]
        /// Between children index and index + 1.
        let index: Int
        let rect: CGRect
        let horizontal: Bool
        /// The split's length along it, less its gaps.
        let total: CGFloat
        let weights: [CGFloat]
        /// Its children's dragged sizes (0: none), one each.
        let sizes: [CGFloat]
        /// Its children's lengths, as placed, and what each wants.
        let lengths: [CGFloat]
        let intents: [PaneSizeIntent]

        /// The split with this divider moved by delta points, within what
        /// the two sides can be: between two panes that grow, their shares
        /// change (every grower's set to its length, so the others stay
        /// put); a side that doesn't grow is dragged to its new size.
        func dragged(by delta: CGFloat) -> Drag {
            let i = index, j = index + 1
            var len = lengths, w = weights, sz = sizes
            guard j < len.count else { return Drag(path: path, weights: w, sizes: sz) }
            let pair = len[i] + len[j]
            let lo = max(intents[i].min, pair - (intents[j].max ?? .infinity))
            let hi = min(intents[i].max ?? .infinity, pair - intents[j].min)
            if lo <= hi {
                len[i] = min(max(len[i] + delta, lo), hi)
                len[j] = pair - len[i]
            }
            let grows = intents.indices.map { intents[$0].grows && sz[$0] <= 0 }
            if grows[i], grows[j] {
                let growers = intents.indices.filter { grows[$0] }
                let had = growers.reduce(0) { $0 + w[$1] }, long = growers.reduce(0) { $0 + len[$1] }
                for g in growers where long > 0 { w[g] = had * len[g] / long }
            } else {
                if !grows[i] { sz[i] = len[i] }
                if !grows[j] { sz[j] = len[j] }
            }
            return Drag(path: path, weights: w, sizes: sz)
        }

        /// Its split sized by its panes again (a double-click): no dragged
        /// sizes either side, and equal weights; nil when it already is.
        func automatic() -> ([CGFloat], [CGFloat])? {
            var sz = sizes
            if index + 1 < sz.count { sz[index] = 0; sz[index + 1] = 0 }
            let w = Array(repeating: 1 / CGFloat(weights.count), count: weights.count)
            let same = zip(w, weights).allSatisfy { abs($0 - $1) < 0.0005 } && sz == sizes
            return same ? nil : (w, sz)
        }
    }
    /// The gap between two children of a split.
    struct Line: Identifiable {
        let id: String
        let rect: CGRect
    }
    /// A divider being dragged: its split's weights and sizes, as they'd be.
    struct Drag: Equatable {
        let path: [Int]
        var weights: [CGFloat]
        var sizes: [CGFloat]
    }
    /// What a pane wants along a split running side by side (true) or
    /// stacked, the given length the other way (PaneSizing).
    typealias Intent = (String, Bool, CGFloat) -> PaneSizeIntent

    private(set) var tiles: [Tile] = []
    private(set) var bars: [Bar] = []
    private(set) var dividers: [Divider] = []
    private let zoomed: String?
    private let gap: CGFloat
    private let drag: Drag?
    private let intent: Intent

    init(_ layout: PaneLayout, in rect: CGRect, zoomed: String?, gap: CGFloat, drag: Drag? = nil, intent: @escaping Intent) {
        self.zoomed = zoomed
        self.gap = gap
        self.drag = drag
        self.intent = intent
        place(layout, in: rect, clip: nil, path: [])
    }

    private mutating func place(_ layout: PaneLayout, in r: CGRect, clip: CGRect?, path: [Int], horizontal along: Bool? = nil) {
        switch layout.node {
        case .paneID(let id):
            let shown = clip.map { $0.intersection(r) }.map { $0.isNull ? CGRect(origin: r.origin, size: .zero) : $0 }
            tiles.append(Tile(id: id, rect: r, clip: shown ?? r, folded: clip != nil, horizontal: along))
        case .split(let s):
            let n = s.children.count
            guard n > 0 else { return }
            let horizontal = s.direction != .vertical
            let total = (horizontal ? r.width : r.height) - gap * CGFloat(n - 1)
            let w = weights(s, path), sizes = sizes(s, path)
            let cross = horizontal ? r.height : r.width
            let intents = s.children.map {
                SplitSizing.intent(of: $0, horizontal: horizontal, cross: cross, gap: gap, leaf: intent)
            }
            let lengths = SplitSizing.lengths(intents, weights: w, sizes: sizes, total: total)
            let zi = zoomed.flatMap { z in s.children.firstIndex { AppModel.paneIDs($0).contains(z) } }
            let barLength: CGFloat = horizontal ? 28 : 24
            var at = horizontal ? r.minX : r.minY
            for (i, child) in s.children.enumerated() {
                let natural = lengths[i]
                let length = zi.map { $0 == i ? total - barLength * CGFloat(n - 1) : barLength } ?? natural
                let slot = horizontal ? CGRect(x: at, y: r.minY, width: length, height: r.height)
                    : CGRect(x: r.minX, y: at, width: r.width, height: length)
                if let zi, zi != i {
                    // At its own size, against the side away from the zoomed child.
                    let before = i < zi
                    var content = slot
                    if horizontal {
                        content.size.width = natural
                        if !before { content.origin.x = slot.maxX - natural }
                    } else {
                        content.size.height = natural
                        if !before { content.origin.y = slot.maxY - natural }
                    }
                    place(child, in: content, clip: clip.map { $0.intersection(slot) } ?? slot, path: path + [i])
                    if clip == nil {
                        bars.append(Bar(id: "fold." + child.stableKey, layout: child, rect: slot, vertical: horizontal))
                    }
                } else {
                    place(child, in: slot, clip: clip, path: path + [i], horizontal: horizontal)
                }
                if zi == nil, clip == nil, i < n - 1 {
                    // Centred on the gap after child i.
                    let hit = max(8, gap + 4)
                    let mid = at + length + gap / 2
                    let rect = horizontal ? CGRect(x: mid - hit / 2, y: r.minY, width: hit, height: r.height)
                        : CGRect(x: r.minX, y: mid - hit / 2, width: r.width, height: hit)
                    dividers.append(Divider(path: path, index: i, rect: rect, horizontal: horizontal, total: total, weights: w,
                                            sizes: sizes, lengths: lengths, intents: intents))
                }
                at += length + gap
            }
        case nil:
            break
        }
    }

    private func weights(_ s: Hammock_V1_Split, _ path: [Int]) -> [CGFloat] {
        let n = s.children.count
        if let drag, drag.path == path, drag.weights.count == n { return drag.weights }
        return s.weights.count == n ? s.weights.map(CGFloat.init) : Array(repeating: 1 / CGFloat(n), count: n)
    }

    /// A split's dragged sizes, one a child (0: none).
    private func sizes(_ s: Hammock_V1_Split, _ path: [Int]) -> [CGFloat] {
        let n = s.children.count
        if let drag, drag.path == path, drag.sizes.count == n { return drag.sizes }
        return s.sizes.count == n ? s.sizes.map(CGFloat.init) : Array(repeating: 0, count: n)
    }

    /// The hairlines between panes (compact): each pane's and bar's along
    /// its leading and top edges, wherever another is beside it, so each
    /// moves with its own pane. A leading one reaches up over the gap above
    /// too, where it meets a top one.
    static func lines(tiles: [Tile], bars: [Bar], in area: CGRect, gap: CGFloat) -> [Line] {
        let shown = tiles.filter { !$0.folded }.map { ($0.id, $0.clip) } + bars.map { ($0.id, $0.rect) }
        var lines: [Line] = []
        for (id, r) in shown {
            let top = r.minY > area.minY + 0.5, leading = r.minX > area.minX + 0.5
            if leading {
                lines.append(Line(id: "l." + id, rect: CGRect(x: r.minX - gap, y: r.minY - (top ? gap : 0), width: gap, height: r.height + (top ? gap : 0))))
            }
            if top {
                lines.append(Line(id: "t." + id, rect: CGRect(x: r.minX, y: r.minY - gap, width: r.width, height: gap)))
            }
        }
        return lines
    }

    /// Sets the weights and dragged sizes of the split at path.
    static func setSizing(_ layout: inout PaneLayout, at path: ArraySlice<Int>, weights: [CGFloat], sizes: [CGFloat]) {
        guard case .split(var s) = layout.node else { return }
        if let i = path.first {
            guard s.children.indices.contains(i) else { return }
            setSizing(&s.children[i], at: path.dropFirst(), weights: weights, sizes: sizes)
        } else {
            guard weights.count == s.children.count, sizes.count == s.children.count else { return }
            s.weights = weights.map(Float.init)
            s.sizes = sizes.contains { $0 > 0 } ? sizes.map { Float(($0).rounded()) } : []
        }
        layout.split = s
    }
}

private extension View {
    /// A pane showing the agent view or log console has no terminal to take
    /// the keyboard, which is what tells the daemon a pane is focused (and
    /// so acknowledges a finished agent). Tell it here instead: when the pane
    /// becomes its tab's focused one, or appears as it (the tab selected).
    func focusesWhenTarget(_ isFocused: Bool, paneID: String, model: AppModel) -> some View {
        onChange(of: isFocused, initial: true) { _, focused in
            if focused { model.focus(paneID) }
        }
    }
}

struct PaneView: View {
    let model: AppModel
    let paneID: String
    let isFocused: Bool
    @Environment(\.colorScheme) private var colorScheme

    /// Closed and fading out of its place: as it was (PaneMotion.openClose).
    private var pane: Pane? { model.panes[paneID] ?? PaneMotion.shared.departing[paneID] }
    private var agentCapable: Bool { pane.map(model.supportsAgentView) ?? false }
    private var showsAgent: Bool { agentCapable && AgentModes.shared.showsAgent(paneID) }
    private var isLog: Bool { pane?.isLog == true }
    private var needsInput: Bool { pane?.hasAgent == true && pane?.agent.state == .needsInput }
    private var asleep: Bool { pane?.asleep == true }
    /// Find in the terminal, or the agent view (Edit ▸ Find).
    @State private var find = FindState()

    /// The terminal theme's background, so the header and gaps match the terminal.
    private var themeBackground: Color { PaneLook.background(dark: colorScheme == .dark) }

    var body: some View {
        Group {
            if pane?.kind == .browser {
                BrowserPaneView(model: model, paneID: paneID, isFocused: isFocused)
            } else if pane?.kind == .simulator {
                SimulatorPaneView(model: model, paneID: paneID, isFocused: isFocused)
            } else if pane?.kind == .editor {
                EditorPaneView(model: model, paneID: paneID, isFocused: isFocused)
            } else if pane?.kind == .diff {
                DiffPaneView(model: model, paneID: paneID, isFocused: isFocused)
            } else if pane?.kind == .files {
                FilesPaneView(model: model, paneID: paneID, isFocused: isFocused)
            } else {
                VStack(spacing: 0) {
                    PaneHeader(model: model, paneID: paneID, isFocused: isFocused)
                        .paneHeaderHandle(paneID, model: model)
                    Group {
                        if isLog, !LogUI.shared.showsRaw(paneID) {
                            LogConsoleView(model: model, paneID: paneID)
                                .environment(\.logFontSize, PaneTextSize.editorSize(terminal: PaneTextZoom.terminalSize) - PaneTextSize.logInset)
                                .background(Color(nsColor: .textBackgroundColor))
                                .simultaneousGesture(TapGesture().onEnded { model.focus(paneID) })
                                .focusesWhenTarget(isFocused, paneID: paneID, model: model)
                        } else if showsAgent {
                            AgentPaneView(model: model, paneID: paneID)
                                .environment(\.agentFind, find)
                                .simultaneousGesture(TapGesture().onEnded { model.focus(paneID) })
                                .focusesWhenTarget(isFocused, paneID: paneID, model: model)
                                .paneFindBar(find, paneID: paneID, nextIsUp: true)
                        } else {
                            TerminalView(paneID: paneID, model: model, isFocused: isFocused, find: find)
                                .paneFindBar(find, paneID: paneID, floating: true, nextIsUp: true)
                                // Its program ended: Run Again (or Resume) and
                                // Close, the last output kept in view above.
                                .safeAreaInset(edge: .bottom, spacing: 0) {
                                    if let pane, pane.canRunAgain, model.group(ofPane: paneID)?.canDrive != false {
                                        ExitedPaneBar(model: model, pane: pane)
                                    }
                                }
                                // Hammock asking you on its agent's behalf: the whole request.
                                .overlay { GrantPromptOverlay(model: model, paneID: paneID) }
                        }
                    }
                    // Its agent stopped at its usage limit: when it
                    // continues, with Cancel.
                    .safeAreaInset(edge: .top, spacing: 0) {
                        if let pane, pane.limitResumeLabel() != nil {
                            LimitResumeBar(model: model, pane: pane, canCancel: model.group(ofPane: paneID)?.canDrive != false)
                        }
                    }
                    // Its agent asleep: faded, with a button to wake it
                    // (focusing it doesn't). Under the header, which still
                    // drags, zooms and has its menus.
                    .overlay {
                        if asleep {
                            SleepingPaneOverlay(backdrop: themeBackground, fill: AgentAutomatic.bubble, tint: AgentAutomatic.color) { model.sleepPane(paneID, wake: true) }
                                .transition(.opacity)
                        }
                    }
                    .animation(PaneMotion.when(.easeInOut(duration: 0.25)), value: asleep)
                    // The terminal and the agent view each find for themselves.
                    .onChange(of: showsAgent) { find.close() }
                    .modifier(PaneContentHold(paneID: paneID))
                }
            }
        }
        .background(themeBackground)
        .modifier(ToolbarPassThrough.Region())
        .panePlace(paneID)
        .overlay {
            if needsInput {
                PaneLook.shape.strokeBorder(Color.orange.opacity(0.6), lineWidth: 2)
            }
        }
    }

}

/// A terminal pane's header: what runs there, its folder, its agent's
/// state and its buttons. Also the dragged card's (PaneDragCard), so the
/// card lifts off as the pane looks.
struct PaneHeader: View {
    let model: AppModel
    let paneID: String
    let isFocused: Bool
    @Environment(\.colorScheme) private var colorScheme
    /// The header's name as wide as it would be, to keep some of it (headerTitleMin).
    @State private var titleWidth: CGFloat = 0
    /// How much of the name the header keeps before its controls give way.
    private static let headerTitleMin: CGFloat = 80

    private var pane: Pane? { model.panes[paneID] ?? PaneMotion.shared.departing[paneID] }
    private var agentCapable: Bool { pane.map(model.supportsAgentView) ?? false }
    private var isLog: Bool { pane?.isLog == true }

    var body: some View { header }

    /// The header's name: a running agent's short name ("Claude"), else the
    /// pane's own.
    private func headerName(_ p: Pane) -> String {
        p.hasAgent && !p.agent.harness.isEmpty && !p.exited && p.agent.state != .exited
            ? AgentCatalog.shortName(of: p.agent.harness) : p.displayName
    }

    private var header: some View {
        HStack(spacing: 8) {
            // What runs here: an agent's logo, else the program's icon.
            if let pane, pane.hasAgent, !pane.exited, pane.agent.state != .exited {
                ProgramIcon(agent: pane.agent.harness, size: 14)
            } else if let pane {
                ProgramIcon(program: pane.exited ? [] : pane.program, size: 14)
            }
            PaneKindMenu(model: model, paneID: paneID) {
                Text(pane.map(headerName) ?? "").fontWeight(.semibold).lineLimit(1)
            }
            .background {
                // Measured untruncated (with room for the menu's arrow), for
                // its minimum: the menu's own label isn't laid out as a view.
                Text(pane.map(headerName) ?? "").fontWeight(.semibold).fixedSize().hidden()
                    .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { titleWidth = $0 + 16 }
            }
            .frame(minWidth: min(titleWidth, Self.headerTitleMin), alignment: .leading)
            .layoutPriority(1) // the folder gives way first
            Text(pane?.shortCwd ?? "")
                .foregroundStyle(.secondary)
                .lineLimit(1)
                .truncationMode(.head)
            Spacer(minLength: 6)
            let here = model.presence(inPane: paneID)
            if let typist = here.first(where: { $0.0.typing }) {
                Text("\(typist.1.name.split(separator: " ").first.map(String.init) ?? typist.1.name) is typing…")
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            AvatarStack(here, size: 18)
            if model.group(ofPane: paneID)?.canDrive == false {
                Text("View only")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, 7).padding(.vertical, 2)
                    .background(.quaternary, in: Capsule())
                    .help("You can watch this Group; its host hasn't let you type")
            }
            // As much as fits, after the name keeps headerTitleMin: in a thin
            // pane the agent's state becomes its icon, then Float and Zoom go
            // (they're in the pane's menu and the Pane menu), then the toggle.
            FirstThatFits {
                HStack(spacing: 8) { state(compact: false); viewToggle; ZoomButton(model: model, paneID: paneID); PaneCloseButton(model: model, paneID: paneID) }
                    .firstThatFitsChoice()
                Group {
                    HStack(spacing: 8) { state(compact: true); viewToggle; ZoomButton(model: model, paneID: paneID); PaneCloseButton(model: model, paneID: paneID) }
                    HStack(spacing: 8) { state(compact: true); viewToggle; PaneCloseButton(model: model, paneID: paneID) }
                    HStack(spacing: 8) { state(compact: true); PaneCloseButton(model: model, paneID: paneID) }
                }
                // VoiceOver finds the first's, whichever shows.
                .firstThatFitsChoice()
                .accessibilityHidden(true)
            }
            .layoutPriority(2)
        }
        .font(.callout)
        // The header's icon lines up with the window title above.
        .padding(.leading, 15)
        .padding(.trailing, 12)
        // Narrower than even that: the name is cut off, not Close.
        .frame(minWidth: 0, maxWidth: .infinity, minHeight: 28, maxHeight: 28, alignment: .trailing)
        .background(isFocused ? Color.themeAccent.opacity(0.06) : Color.clear)
        // On the terminal's background: its text light or dark as that is.
        .environment(\.colorScheme, PaneLook.backgroundScheme(dark: colorScheme == .dark))
    }

    /// The pane's state, before the buttons so they stay put as it comes and
    /// goes. Compact, an agent's is only its icon.
    @ViewBuilder private func state(compact: Bool) -> some View {
        if let pane, pane.exited {
            Text("Exited \(pane.exitStatus)")
                .foregroundStyle(.secondary)
        } else if let pane, pane.asleep {
            SleepBadge(model: model, paneID: paneID)
        } else if let pane, pane.hasAgent, pane.agent.waitingOnLimit {
            // Its usage limit, seen: a calm wait (LimitResumeBar says when).
            HStack(spacing: 5) {
                StatusIcon(state: nil, size: 12, waiting: true)
                if !compact { Text("Waiting for limit") }
            }
            .foregroundStyle(.secondary)
            .tooltip(compact ? "Waiting for limit" : "")
        } else if let pane, pane.hasAgent, pane.agent.state != .unspecified, !(pane.agent.shownState == .idle && pane.agent.seen) {
            let label = pane.agent.runningCommand ? "Running a command"
                : pane.limitResumeLabel() != nil ? "Usage limit"
                : pane.agent.state.label + (pane.agentProgress.map { " \($0)%" } ?? "")
            HStack(spacing: 5) {
                StatusIcon(state: pane.agent.shownState, size: 12, progress: pane.agentProgress)
                if !compact { Text(label) }
            }
            .foregroundStyle(pane.agent.state == .needsInput ? Color.orange : .secondary)
            .fontWeight(pane.agent.state == .needsInput ? .semibold : .regular)
            .tooltip(compact ? label : "")
        }
    }

    @ViewBuilder private var viewToggle: some View {
        if agentCapable {
            AgentViewToggle(paneID: paneID)
        } else if isLog {
            LogViewToggle(paneID: paneID)
        }
    }
}

/// A pane header's mark for an agent asleep (its process ended to free
/// memory): a moon and "Asleep". Clicking it wakes the agent, as the
/// pane's Wake Agent button does (SleepingPaneOverlay).
private struct SleepBadge: View {
    let model: AppModel
    let paneID: String
    @State private var hover = false

    var body: some View {
        Button { model.sleepPane(paneID, wake: true) } label: {
            HStack(spacing: 5) {
                SleepMark(size: 12)
                Text("Asleep")
            }
            .foregroundStyle(hover ? .primary : .secondary)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .tooltip("Asleep, to free its memory: click to wake it")
        .accessibilityLabel("Asleep")
    }
}

/// ViewThatFits, for the pane header's buttons: the first child whose
/// width fits, measured once (and again only when a child changes) rather
/// than each time the header's width does, which while a pane's dragged is
/// at every spot tried, for every header at once. The others are there at
/// no size, cut off (firstThatFitsChoice).
struct FirstThatFits: Layout {
    struct Cache { var ideal: [CGSize] }

    func makeCache(subviews: Subviews) -> Cache {
        Cache(ideal: subviews.map { $0.sizeThatFits(.unspecified) })
    }

    private func choice(_ width: CGFloat?, _ cache: Cache) -> Int {
        guard let width, !cache.ideal.isEmpty else { return 0 }
        return cache.ideal.firstIndex { $0.width <= width + 0.5 } ?? cache.ideal.count - 1
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout Cache) -> CGSize {
        guard !cache.ideal.isEmpty else { return .zero }
        return cache.ideal[choice(proposal.width, cache)]
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout Cache) {
        // What it's given, not what it was asked about: a stack asks its
        // children about more room than it then gives them.
        let c = choice(bounds.width, cache)
        for (i, s) in subviews.enumerated() {
            let size = i == c ? cache.ideal[i] : .zero
            s.place(at: CGPoint(x: bounds.minX, y: bounds.midY), anchor: .leading, proposal: ProposedViewSize(size))
        }
    }
}

extension View {
    /// A child of FirstThatFits: its own size when it's the one shown,
    /// none (and cut off) when it isn't.
    func firstThatFitsChoice() -> some View {
        frame(minWidth: 0, maxWidth: .infinity, minHeight: 0, maxHeight: .infinity, alignment: .leading).clipped()
    }
}
