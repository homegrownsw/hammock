import AppKit
import HammockKit
import SwiftUI
import WebKit

// Dragging a split pane by its header. It lifts out of its place as a card
// that hangs from where you hold it, trailing the pointer on a spring and
// swinging as it goes (PaneCardMotion). The tab's other panes make room as it
// moves: over another pane's middle the two swap places; near one of its
// edges it goes beside it on that side, which turns the split that way.
// Into the sidebar, the card becomes a row among the tabs, which opens a gap
// where it would go: let go there and the pane is a tab of its own, in that
// Group. Back over the panes, it's a card again. Let go over the panes and
// the card settles into its place; Escape puts everything back.
//
// Everything is in the window's coordinates (SwiftUI's .global: y down from
// the top of its content), followed from the app's mouse events once the
// header's gesture starts it: the header it started on moves away.

/// The tab's pane area: where the panes' places and the floats' frames are
/// measured, so they agree.
let paneSpace = NamedCoordinateSpace.named("hammock.panes")

@MainActor @Observable
final class PaneDrag {
    static let shared = PaneDrag()

    /// Each split pane's place in its tab's pane area (paneSpace), for
    /// floats docking (FloatDrag) and floating out (FloatMotion). Not
    /// observed: each pane writes its own at every frame it moves, and
    /// nothing draws from it (a dock's highlight follows `dock`).
    @ObservationIgnored var frames: [String: CGRect] = [:]
    /// Each tab's pane area, in the window.
    @ObservationIgnored var areas: [String: CGRect] = [:]
    /// The sidebar's list, in the window it's in (SidebarView), when it
    /// can take a pane.
    @ObservationIgnored var sidebars: [ObjectIdentifier: CGRect] = [:]

    struct Drag {
        let paneID: String
        let tabID: String
        let groupID: String
        /// The tab's layout when it started: Escape goes back to it.
        let original: PaneLayout
        /// Where in the pane it's held, as fractions of its size.
        let grab: CGPoint
        weak var window: NSWindow?
        /// Alone in its tab's splits: it can only go to the sidebar (as its tab).
        let alone: Bool
    }

    /// The drag under way, or landing (let go, settling into its place).
    private(set) var drag: Drag?
    /// Let go: the card is settling, nothing changes any more.
    private(set) var landing = false
    /// The pointer, in the window. Not watched: it changes at each move,
    /// and the window would lay itself out again each time.
    @ObservationIgnored private(set) var point: CGPoint = .zero
    /// The tab's edges the drag began beside (a header along the top is in
    /// the top one): they don't count until the pointer has left them, or
    /// picking a pane up would put it beside everything there at once.
    @ObservationIgnored private var startedBeside: Set<Edge> = []
    /// The pointer while the card's over the sidebar, as a row (SidebarView
    /// follows it to open the gap it'd go in).
    private(set) var sidebarPoint: CGPoint?
    /// The tab's layout as it would be dropped now (nil: as it is).
    private(set) var preview: PaneLayout?
    /// Over the sidebar, as a row.
    private(set) var overSidebar = false
    /// Where in the sidebar it would go, and that gap's place in the window
    /// (SidebarView, while it's over it).
    var sidebarDrop: (groupID: String, index: Int)?
    var rowSlot: CGRect?
    /// Dropped into the sidebar: the Group its tab is on its way to, until
    /// the tab is there (SidebarView keeps the gap open till then).
    private(set) var arriving: (paneID: String, groupID: String, index: Int)?
    /// Where the pane sat when the card left the splits, so its view stays
    /// as it was while it's out of them.
    private(set) var parked: CGRect?

    let card = PaneCardMotion()
    @ObservationIgnored private var monitor: Any?
    @ObservationIgnored fileprivate weak var model: AppModel?

    /// The pane whose view is hidden under the card.
    var hidden: String? { drag?.paneID ?? flying }
    /// The dragged pane's size when it was picked up: it keeps it, out of
    /// sight, until it's let go, so its program isn't resized at each spot
    /// tried, nor the card's picture of it redrawn at that size.
    private(set) var heldSize: CGSize?
    /// Each pane's content (under its header) as big as it is: kept as the
    /// drag begins, for `heldContent`. Not observed: written as panes move.
    @ObservationIgnored var contentSizes: [String: CGSize] = [:]
    /// While a pane's dragged, what's in the others stays the size it was
    /// (PaneContentHold): only their boxes and headers follow the layout
    /// tried at each spot, and each lays out at its new size once, as the
    /// pane's let go. Laid out again at every spot, their terminals, agents'
    /// conversations and composers, all of them at once, took longer than
    /// a frame.
    private(set) var heldContent: [String: CGSize]?
    /// A split pane flying off the shelf as the card: hidden in its place
    /// until the card lands there.
    private(set) var flying: String?
    /// Where split panes are in their window (.global), for the card's flights.
    @ObservationIgnored var globalFrames: [String: CGRect] = [:]

    /// The window the card flies over: the one in front.
    private static var frontWindow: NSWindow? {
        NSApp.keyWindow ?? NSApp.mainWindow ?? NSApp.orderedWindows.first { $0.isVisible && !($0 is NSPanel) }
    }

    /// A split pane minimised: the card lifts off it, flies to the shelf
    /// and dives into its chip, as commit takes the pane out of the splits.
    func flyToShelf(_ paneID: String, model: AppModel, commit: @escaping () -> Void) {
        guard PaneMotion.enabled, drag == nil, flying == nil, let from = globalFrames[paneID],
              let window = Self.frontWindow else { return commit() }
        let mid = CGPoint(x: from.midX, y: from.midY)
        FloatMotion.shared.flying.insert(paneID)
        self.model = model
        card.lift(paneID, from: from, grab: CGPoint(x: 0.5, y: 0.5), to: Self.cardSize(for: from.size), at: mid, in: window)
        PaneDragPanel.shared.show(over: window, model: model)
        commit()
        // Up off the splits for a moment, then into its chip.
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.12) {
            guard let chip = FloatMotion.shared.chipsGlobal[paneID] else {
                FloatMotion.shared.landed(paneID)
                return self.card.fade()
            }
            self.card.land(at: chip, keepFace: true) {
                FloatMotion.shared.landed(paneID)
                self.card.fade()
            }
        }
    }

    /// A split pane back off the shelf: the card springs out of its chip
    /// and lands where the pane goes back in the splits.
    func flyFromShelf(_ paneID: String, model: AppModel, commit: @escaping () -> Void) {
        guard PaneMotion.enabled, drag == nil, flying == nil, let chip = FloatMotion.shared.chipsGlobal[paneID],
              let window = Self.frontWindow else { return commit() }
        let face = globalFrames[paneID]?.size ?? CGSize(width: 600, height: 400)
        flying = paneID
        self.model = model
        card.lift(paneID, from: chip, grab: CGPoint(x: 0.5, y: 0.5), to: Self.cardSize(for: face), at: CGPoint(x: chip.midX, y: chip.midY - 40),
                  in: window, face: face)
        PaneDragPanel.shared.show(over: window, model: model)
        commit()
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.1) {
            guard let to = self.globalFrames[paneID] else { self.flying = nil; return self.card.fade() }
            self.card.land(at: to) {
                var t = Transaction()
                t.disablesAnimations = true
                withTransaction(t) { self.flying = nil }
                self.card.fade()
            }
        }
    }

    /// The layout to draw for a tab: the one being tried, while dragging in it.
    func layout(for tabID: String) -> PaneLayout? { drag?.tabID == tabID ? preview : nil }

    // MARK: Lifting

    /// The header's drag began (the event that began it says where). Split
    /// panes only: a float moves as a float (FloatDrag).
    func begin(_ paneID: String, model: AppModel) {
        guard let e = NSApp.currentEvent, let p = Self.point(e) else { return }
        start(paneID, model: model, at: p, in: e.window, following: true)
    }

    /// Lifts the pane, held at p in window; following, from the app's
    /// mouse events (else the caller moves it: the debug director).
    func start(_ paneID: String, model: AppModel, at p: CGPoint, in window: NSWindow?, following: Bool) {
        guard drag == nil, monitor == nil, let tab = model.panes[paneID].flatMap({ model.tabs[$0.tabID] }),
              let group = model.group(of: tab), group.canDrive, !group.offline,
              PaneZoom.shared.zoomed(in: tab) == nil,
              let area = areas[tab.id], let from = place(of: paneID, in: tab.layout, area: area) else { return }
        let splits = AppModel.paneIDs(tab.layout)
        guard splits.contains(paneID) else { return }
        self.model = model
        let grab = CGPoint(x: (p.x - from.minX) / max(from.width, 1), y: (p.y - from.minY) / max(from.height, 1))
        drag = Drag(paneID: paneID, tabID: tab.id, groupID: group.id, original: tab.layout, grab: grab, window: window,
                    alone: splits.count < 2)
        landing = false
        point = p
        preview = nil
        overSidebar = false
        parked = nil
        heldSize = from.size
        heldContent = contentSizes
        startedBeside = Set(Self.edges(near: p, in: area).map(\.0))
        card.lift(paneID, from: from, grab: grab, to: Self.cardSize(for: from.size), at: p, in: window)
        PaneDragPanel.shared.show(over: window, model: model)
        bump()
        guard following else { return }
        NSCursor.closedHand.push()
        monitor = NSEvent.addLocalMonitorForEvents(matching: [.leftMouseDragged, .leftMouseUp, .keyDown]) { [weak self] e in
            guard let self else { return e }
            switch e.type {
            case .leftMouseUp:
                self.drop()
            case .keyDown where e.keyCode == 53: // Escape
                self.cancel()
                return nil
            case .leftMouseDragged:
                if let q = Self.point(e) { self.move(to: q) }
                // Kept from the window: the header's drag gesture has
                // nothing more to do, and each event it saw laid the tab
                // out again. Letting go still reaches it, and ends it.
                return nil
            default: break
            }
            return e
        }
    }

    /// The card's size: the pane, smaller, held in the hand.
    static func cardSize(for s: CGSize) -> CGSize {
        // In proportion, so its face only shrinks (PaneDragCard).
        let w = max(s.width, 1), h = max(s.height, 1)
        let k = min(1, max(min(0.62, 320 / w, 380 / h), 180 / w, 120 / h))
        return CGSize(width: w * k, height: h * k)
    }

    // MARK: Moving

    func move(to p: CGPoint) {
        guard let d = drag, !landing else { return }
        point = p
        card.follow(p)
        let sidebar = d.window.flatMap { sidebars[ObjectIdentifier($0)] }
        let inSidebar = sidebar?.contains(p) == true
        if inSidebar != overSidebar {
            overSidebar = inSidebar
            card.becomeRow(inSidebar, sidebar: sidebar)
            bump()
            if inSidebar {
                // Out of the splits: the others close up behind it.
                show((preview ?? d.original).removing(d.paneID), parking: true)
            } else {
                sidebarDrop = nil
                rowSlot = nil
            }
        }
        if inSidebar {
            sidebarPoint = p
            card.keepRow(in: sidebar)
            return
        }
        if sidebarPoint != nil { sidebarPoint = nil }
        guard let area = areas[d.tabID], area.contains(p) else { return }
        // Read against the tab as it was when the pane was picked up, not
        // the layout being tried: that one moves under the pointer, so what
        // a spot did would depend on the way you came to it, and a pane
        // could stick where it was however far you went. Over its own place:
        // back there.
        let plan = plan(d.original, in: area)
        let local = CGPoint(x: p.x - area.minX, y: p.y - area.minY)
        // Along the tab's own edges: beside everything, the whole height or
        // width of the tab. Not one it started beside until it's left it.
        let near = Self.edges(near: p, in: area)
        startedBeside.formIntersection(near.map(\.0))
        if let (edge, _) = near.filter({ !startedBeside.contains($0.0) }).min(by: { $0.1 < $1.1 }),
           let base = d.original.removing(d.paneID) {
            return show(base.inserting(d.paneID, along: edge == .leading || edge == .trailing ? .horizontal : .vertical,
                                       before: edge == .leading || edge == .top), parking: false)
        }
        guard let over = plan.tiles.first(where: { !$0.folded && $0.rect.contains(local) }) else { return }
        if over.id == d.paneID { return show(d.original, parking: false) }
        let r = over.rect
        // Near an edge (a quarter of the way in, at most 120 points): beside
        // it on that side. In the middle: the two swap.
        let ex = min(r.width * 0.25, 120), ey = min(r.height * 0.25, 120)
        let sides: [(Edge, CGFloat)] = [
            (.leading, (local.x - r.minX) / ex), (.trailing, (r.maxX - local.x) / ex),
            (.top, (local.y - r.minY) / ey), (.bottom, (r.maxY - local.y) / ey),
        ]
        let nearest = sides.min { $0.1 < $1.1 }!
        var next: PaneLayout
        if nearest.1 < 1 {
            // From the tab as it was, the pane taken out: built on the last
            // try, each would halve a pane again, and it would shrink away.
            let base = d.original.removing(d.paneID) ?? d.original
            let edge = nearest.0
            next = base.inserting(d.paneID, beside: over.id, direction: edge == .leading || edge == .trailing ? .horizontal : .vertical,
                                  before: edge == .leading || edge == .top)
        } else {
            next = d.original.swapping(d.paneID, over.id)
        }
        show(next, parking: false)
    }

    /// The tab's edges p is near enough to go beside everything along, and
    /// how near (area and p in the window).
    private static func edges(near p: CGPoint, in area: CGRect) -> [(Edge, CGFloat)] {
        let band = min(48, area.width * 0.06, area.height * 0.06)
        let x = p.x - area.minX, y = p.y - area.minY
        let all: [(Edge, CGFloat)] = [(.leading, x), (.trailing, area.width - x), (.top, y), (.bottom, area.height - y)]
        return all.filter { $0.1 < band }
    }

    /// Shows the layout the pane would make, the panes moving to it.
    private func show(_ next: PaneLayout?, parking: Bool) {
        guard let d = drag, let next, next != (preview ?? d.original) else { return }
        if parking, let area = areas[d.tabID] {
            parked = place(of: d.paneID, in: preview ?? d.original, area: area)?.offsetBy(dx: -area.minX, dy: -area.minY)
        }
        bump()
        PaneMotion.shared.animate(Self.shuffle, boxesOnly: true) { preview = next == d.original ? nil : next }
    }

    /// The panes making room: quick, with a little give.
    static let shuffle = Animation.snappy(duration: 0.32, extraBounce: 0.08)

    // MARK: Letting go

    func drop() {
        stopFollowing()
        guard let d = drag, !landing, let model else { return }
        landing = true
        if overSidebar {
            guard let (group, index) = sidebarDrop, let slot = rowSlot else { return putBack() }
            arriving = (d.paneID, group, index)
            card.land(at: slot) { [weak self] in self?.card.fade() }
            Task { [weak self] in
                let ok: Bool
                if d.alone {
                    model.moveTab(d.tabID, to: group, index: index)
                    ok = true
                } else {
                    ok = await model.breakOut(d.paneID, into: group, at: index, show: false) != nil
                }
                self?.arrived(ok)
            }
            return
        }
        let layout = preview ?? d.original
        guard let area = areas[d.tabID], let slot = place(of: d.paneID, in: layout, area: area) else { return finish() }
        // Its own size there, now, under the card: the card lands drawn at
        // that shape, its terminal's picture redrawn to it.
        heldSize = nil
        heldContent = nil
        card.land(at: slot) { [weak self] in
            guard let self else { return }
            if layout != d.original { self.model?.setLayout(d.tabID, layout) }
            self.finish()
        }
    }

    /// Escape: everything as it was, the card back in its place.
    func cancel() {
        stopFollowing()
        guard drag != nil, !landing else { return }
        landing = true
        putBack()
    }

    private func putBack() {
        guard let d = drag else { return }
        overSidebar = false
        sidebarDrop = nil
        rowSlot = nil
        card.becomeRow(false, sidebar: nil)
        PaneMotion.shared.animate(Self.shuffle, boxesOnly: true) { preview = nil }
        guard let area = areas[d.tabID], let slot = place(of: d.paneID, in: d.original, area: area) else { return finish() }
        card.land(at: slot) { [weak self] in self?.finish() }
    }

    /// The tab's made (or the move refused: the pane goes back).
    private func arrived(_ ok: Bool) {
        guard ok else {
            arriving = nil
            landing = false
            return putBack()
        }
        // The pane's gone from the tab: the others take its place from the
        // preview, as they are.
        withAnimation(Self.shuffle) {
            arriving = nil
            preview = nil
            drag = nil
            sidebarPoint = nil
            heldContent = nil
        }
        parked = nil
        overSidebar = false
        sidebarDrop = nil
        rowSlot = nil
        landing = false
    }

    /// The card's in its place: the pane shows again, the card goes.
    private func finish() {
        var t = Transaction()
        t.disablesAnimations = true
        withTransaction(t) {
            preview = nil
            drag = nil
            sidebarPoint = nil
            parked = nil
            heldSize = nil
            heldContent = nil
        }
        overSidebar = false
        sidebarDrop = nil
        rowSlot = nil
        landing = false
        card.fade()
    }

    private func stopFollowing() {
        if let monitor {
            NSEvent.removeMonitor(monitor)
            NSCursor.pop()
        }
        monitor = nil
    }

    // MARK: Helpers

    /// Pane id's place in the window, laid out as `layout` in `area`.
    private func place(of id: String, in layout: PaneLayout, area: CGRect) -> CGRect? {
        plan(layout, in: area)
            .tiles.first { $0.id == id }?.rect.offsetBy(dx: area.minX, dy: area.minY)
    }

    /// Layout laid out in a tab of area's size, each pane at the size it
    /// wants (PaneSizing), as LayoutView lays it out.
    private func plan(_ layout: PaneLayout, in area: CGRect) -> PanePlan {
        let model = model
        return PanePlan(layout, in: CGRect(origin: .zero, size: area.size), zoomed: nil, gap: PaneLook.gap) { id, horizontal, cross in
            guard let model else { return PaneSizeIntent(min: 0, want: 0, grows: true, yields: 0) }
            return PaneSizing.intent(model, id, horizontal: horizontal, cross: cross)
        }
    }

    private func bump() {
        NSHapticFeedbackManager.defaultPerformer.perform(.alignment, performanceTime: .now)
    }

    /// An event's place in its window's content (y down from the top).
    static func point(_ e: NSEvent) -> CGPoint? {
        guard let view = e.window?.contentView else { return nil }
        return CGPoint(x: e.locationInWindow.x, y: view.bounds.height - e.locationInWindow.y)
    }
}

// MARK: - The card's motion

/// The dragged card, moved by springs stepped on each frame of the display:
/// its point (where it's held) trails the pointer, a little loosely; it
/// swings about that point as it's moved sideways, settling straight when it
/// stops; and its size, the point it's held by and how much it's a sidebar
/// row each spring to theirs, so lifting, becoming a row and settling into
/// place all have the same give.
@MainActor @Observable
final class PaneCardMotion: NSObject {
    /// Where it's held, in the window. Not watched, nor the angle or where
    /// it's held: they change at every frame, and the card's window moves
    /// and turns its face with them (moved), without laying it out again.
    @ObservationIgnored private(set) var at: CGPoint = .zero
    /// The card's size: its face is laid out again as it changes (lifting,
    /// landing, becoming a row), not while it's carried.
    private(set) var size: CGSize = .zero
    /// The pane's own size: the card's face is drawn at it, then scaled.
    private(set) var face: CGSize = .zero
    /// The pane it is.
    private(set) var paneID: String?
    /// A picture of a pane drawn by a web page (files, editor, diff), taken
    /// as it lifts, and where it was in the pane: its tile is only a sketch.
    var picture: NSImage?
    var pictureRect: CGRect = .zero
    /// Where in the card it's held, as fractions.
    @ObservationIgnored private(set) var grab: CGPoint = .zero
    /// Degrees, clockwise.
    @ObservationIgnored private(set) var angle: Double = 0
    /// Told at each frame, after the springs have moved (PaneDragPanel).
    @ObservationIgnored var moved: (() -> Void)?
    /// 0 a card, 1 a sidebar row.
    private(set) var row: Double = 0
    /// Lifted off the panes: its shadow.
    private(set) var lift: Double = 0
    private(set) var opacity: Double = 0
    /// Showing, in this window.
    private(set) weak var window: NSWindow?
    private(set) var shown = false

    @ObservationIgnored private var x = Spring()
    @ObservationIgnored private var y = Spring()
    @ObservationIgnored private var w = Spring()
    @ObservationIgnored private var h = Spring()
    @ObservationIgnored private var gx = Spring()
    @ObservationIgnored private var gy = Spring()
    @ObservationIgnored private var tilt = Spring()
    @ObservationIgnored private var rowness = Spring()
    @ObservationIgnored private var lifted = Spring()
    @ObservationIgnored private var alpha = Spring()
    @ObservationIgnored private var cardSize: CGSize = .zero
    @ObservationIgnored private var cardGrab: CGPoint = .zero
    @ObservationIgnored private var link: CADisplayLink?
    @ObservationIgnored private var last: CFTimeInterval = 0
    @ObservationIgnored private var landed: (() -> Void)?
    @ObservationIgnored private var settling = false
    @ObservationIgnored private var since: CFTimeInterval = 0

    /// How the springs feel: the card's point trails the pointer with a
    /// little overshoot; its swing is looser.
    private enum Feel {
        static let follow = (stiffness: 420.0, damping: 0.66)
        static let shape = (stiffness: 300.0, damping: 0.72)
        static let swing = (stiffness: 240.0, damping: 0.42)
        static let morph = (stiffness: 380.0, damping: 0.9)
        /// Degrees per point a second sideways, and the most it leans.
        static let lean = 0.0075, maxLean = 9.0
    }

    static let rowHeight: CGFloat = 32

    /// Starts as the pane, where it is, and lifts to the card's size.
    func lift(_ paneID: String, from frame: CGRect, grab g: CGPoint, to size: CGSize, at p: CGPoint, in window: NSWindow?, face: CGSize? = nil) {
        self.window = window
        self.paneID = paneID
        picture = nil
        if face == nil { snap(paneID, frame: frame) }
        self.face = face ?? frame.size
        cardSize = size
        cardGrab = g
        x.reset(p.x); y.reset(p.y)
        w.reset(frame.width); h.reset(frame.height)
        gx.reset(g.x); gy.reset(g.y)
        tilt.reset(0); rowness.reset(0); lifted.reset(0); alpha.reset(1)
        w.target = size.width; h.target = size.height
        lifted.target = 1
        landed = nil
        settling = false
        shown = true
        publish()
        start()
    }

    /// Takes the picture of a web-drawn pane: its page, as WebKit draws it
    /// (a files, editor or diff pane's, or an agent's conversation).
    private func snap(_ paneID: String, frame: CGRect) {
        guard let window, let model = PaneDrag.shared.model, let pane = model.panes[paneID],
              [.files, .editor, .diff].contains(pane.kind) || PaneDragCard.showsAgent(model, pane),
              let content = window.contentView else { return }
        func webViews(_ v: NSView) -> [WKWebView] { (v as? WKWebView).map { [$0] } ?? v.subviews.flatMap(webViews) }
        let height = content.bounds.height
        for web in webViews(content) where !web.isHidden && web.window === window {
            let r = web.convert(web.bounds, to: nil)
            let down = CGRect(x: r.minX, y: height - r.maxY, width: r.width, height: r.height)
            guard frame.insetBy(dx: -2, dy: -2).contains(down), down.width > 40, down.height > 40 else { continue }
            web.takeSnapshot(with: nil) { [weak self] image, _ in
                guard let self, let image, self.paneID == paneID else { return }
                self.pictureRect = down.offsetBy(dx: -frame.minX, dy: -frame.minY)
                self.picture = image
            }
            return
        }
    }

    func follow(_ p: CGPoint) {
        x.target = p.x
        y.target = p.y
    }

    /// Into the sidebar as a row (as wide as its rows, held near its
    /// leading edge), or back out as the card.
    func becomeRow(_ on: Bool, sidebar: CGRect?) {
        rowness.target = on ? 1 : 0
        if on, let s = sidebar {
            w.target = max(s.width - 16, 120); h.target = Self.rowHeight
            gx.target = 0.14; gy.target = 0.5
        } else {
            w.target = cardSize.width; h.target = cardSize.height
            gx.target = cardGrab.x; gy.target = cardGrab.y
        }
    }

    /// A row stays inside the sidebar, whatever the pointer does sideways.
    func keepRow(in s: CGRect?) {
        guard let s else { return }
        let lo = s.minX + 8 + gx.target * w.target, hi = s.maxX - 8 - (1 - gx.target) * w.target
        x.target = min(max(x.target, lo), max(lo, hi))
    }

    /// Settles into `frame`, then calls done.
    func land(at frame: CGRect, keepFace: Bool = false, done: @escaping () -> Void) {
        // Drawn as the pane will be there (it takes that size as it's let
        // go), so it arrives looking it; a picture of a page can't be redrawn,
        // so it's scaled whole.
        if rowness.target < 0.5, picture == nil, !keepFace { face = frame.size }
        x.target = frame.minX + gx.target * frame.width
        y.target = frame.minY + gy.target * frame.height
        w.target = frame.width; h.target = frame.height
        lifted.target = 0
        landed = done
        settling = true
        since = CACurrentMediaTime()
        start()
    }

    /// Gone, quickly (the pane or row it became shows in its place).
    func fade() {
        alpha.target = 0
        landed = { [weak self] in
            self?.shown = false
            self?.publish()
            PaneDragPanel.shared.hide()
        }
        settling = true
        since = CACurrentMediaTime()
        start()
    }

    private func start() {
        guard link == nil, let view = window?.contentView ?? NSApp.keyWindow?.contentView else { return }
        let l = view.displayLink(target: self, selector: #selector(tick(_:)))
        l.add(to: .main, forMode: .common)
        link = l
        last = CACurrentMediaTime()
    }

    private func stop() {
        link?.invalidate()
        link = nil
    }

    @objc private func tick(_ l: CADisplayLink) {
        let now = CACurrentMediaTime()
        var dt = min(now - last, 1 / 20)
        last = now
        // Small steps: a stiff spring stepped a whole frame at a time can blow up.
        while dt > 0 {
            let s = min(dt, 1 / 240)
            step(s)
            dt -= s
        }
        publish()
        guard settling else { return }
        let still = [x, y, w, h, alpha, rowness].allSatisfy { $0.settled } && abs(tilt.value) < 0.3
        if still || now - since > 0.9 {
            settling = false
            let done = landed
            landed = nil
            done?()
            // Gone, and done didn't start it settling again: no more frames
            // (else it'd be stepped at every one until the next drag).
            if !shown, !settling { stop() }
        }
    }

    private func step(_ dt: Double) {
        x.step(dt, Feel.follow); y.step(dt, Feel.follow)
        w.step(dt, Feel.shape); h.step(dt, Feel.shape)
        gx.step(dt, Feel.shape); gy.step(dt, Feel.shape)
        rowness.step(dt, Feel.morph); lifted.step(dt, Feel.morph)
        alpha.step(dt, (stiffness: 600, damping: 1))
        // Hanging from where it's held: moving right, its far side trails
        // left. A row hardly swings; settling, it straightens.
        let lean = settling ? 0 : max(-Feel.maxLean, min(Feel.maxLean, x.velocity * Feel.lean)) * (1 - rowness.value * 0.8)
        tilt.target = lean
        tilt.step(dt, Feel.swing)
    }

    private func publish() {
        at = CGPoint(x: x.value, y: y.value)
        grab = CGPoint(x: gx.value, y: gy.value)
        angle = tilt.value
        // Only what's changed: each one set, even to what it was, would
        // lay the face out again.
        func set<T: Equatable>(_ path: ReferenceWritableKeyPath<PaneCardMotion, T>, _ v: T) { if self[keyPath: path] != v { self[keyPath: path] = v } }
        // Rounded: a spring never quite stops.
        func r(_ v: Double, _ step: Double) -> Double { (v / step).rounded() * step }
        set(\.size, CGSize(width: r(max(w.value, 1), 0.25), height: r(max(h.value, 1), 0.25)))
        set(\.row, r(min(max(rowness.value, 0), 1), 0.002))
        set(\.lift, r(min(max(lifted.value, 0), 1.2), 0.002))
        set(\.opacity, r(min(max(alpha.value, 0), 1), 0.002))
        moved?()
    }

    /// A damped spring: stiffness, and damping as a fraction of critical
    /// (under 1 overshoots).
    private struct Spring {
        var value = 0.0, velocity = 0.0, target = 0.0
        var settled: Bool { abs(value - target) < 0.5 && abs(velocity) < 8 || abs(value - target) < 0.002 && abs(velocity) < 0.05 }
        mutating func reset(_ v: Double) { value = v; target = v; velocity = 0 }
        mutating func step(_ dt: Double, _ feel: (stiffness: Double, damping: Double)) {
            let c = 2 * feel.damping * feel.stiffness.squareRoot()
            let a = feel.stiffness * (target - value) - c * velocity
            velocity += a * dt
            value += velocity * dt
        }
    }
}

// MARK: - The card

/// The dragged card's own window: clear, over the window the drag is in
/// (sidebar, panes and toolbar alike: in that window, an overlay is drawn
/// under the columns' own views), the pointer passing through it.
@MainActor
final class PaneDragPanel {
    static let shared = PaneDragPanel()
    private var panel: NSPanel?

    func show(over window: NSWindow?, model: AppModel) {
        guard let window else { return }
        let p = panel ?? make(model)
        p.setFrame(window.frame, display: false)
        if p.parent !== window {
            p.parent?.removeChildWindow(p)
            window.addChildWindow(p, ordered: .above)
        }
        p.orderFront(nil)
    }

    func hide() {
        guard let p = panel else { return }
        p.parent?.removeChildWindow(p)
        p.orderOut(nil)
    }

    private func make(_ model: AppModel) -> NSPanel {
        let p = NSPanel(contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: true)
        p.isOpaque = false
        p.backgroundColor = .clear
        p.hasShadow = false
        p.ignoresMouseEvents = true
        p.isReleasedWhenClosed = false
        p.animationBehavior = .none
        p.collectionBehavior = [.transient, .ignoresCycle, .fullScreenAuxiliary]
        // As the window it's over draws: the theme's colour, and active
        // (this window never is: it never takes the keyboard).
        let host = NSHostingView(rootView: PaneDragLayer(model: model).themeTint().environment(\.appearsActive, true))
        host.sizingOptions = []
        host.wantsLayer = true
        let space = FlippedView()
        space.wantsLayer = true
        space.addSubview(host)
        p.contentView = space
        self.host = host
        PaneDrag.shared.card.moved = { [weak self] in self?.place() }
        panel = p
        return p
    }

    private weak var host: NSView?

    /// Room around the card for its shadow.
    static let margin: CGFloat = 48

    /// The card where its springs have it: its face moved and turned as a
    /// layer, at each frame, without SwiftUI laying it out again.
    private func place() {
        let card = PaneDrag.shared.card
        guard let host, let layer = host.layer else { return }
        let m = Self.margin, size = card.size
        let bounds = CGSize(width: size.width + m * 2, height: size.height + m * 2)
        // Laid out again only when its size changes; it moves by its
        // transform alone, in the frame's own transaction (a transaction of
        // its own here was a second commit to the window server each frame,
        // and a frame moved has AppKit work out the view's scale again).
        if host.frame.size != bounds {
            layer.transform = CATransform3DIdentity
            host.frame = CGRect(origin: .zero, size: bounds)
        }
        let origin = CGPoint(x: card.at.x - card.grab.x * size.width - m, y: card.at.y - card.grab.y * size.height - m)
        // Turned about where it's held, clockwise (y runs down here).
        let pivot = CGPoint(x: m + card.grab.x * size.width, y: m + card.grab.y * size.height)
        let anchor = CGPoint(x: layer.anchorPoint.x * layer.bounds.width, y: layer.anchorPoint.y * layer.bounds.height)
        var t = CATransform3DMakeTranslation(origin.x + pivot.x - anchor.x, origin.y + pivot.y - anchor.y, 0)
        t = CATransform3DRotate(t, card.angle * .pi / 180, 0, 0, 1)
        t = CATransform3DTranslate(t, anchor.x - pivot.x, anchor.y - pivot.y, 0)
        layer.transform = t
    }
}

/// Top-left first, as the window's SwiftUI frames are.
private final class FlippedView: NSView {
    override var isFlipped: Bool { true }
}

/// The dragged card, in its window (PaneDragPanel), which lies exactly
/// over the drag's: the pane small and live, or the row it becomes over
/// the sidebar.
private struct PaneDragLayer: View {
    let model: AppModel
    /// The pane the card was for, as it fades after the drag's done.
    @State private var lastPane: String?
    private var drag: PaneDrag { .shared }

    var body: some View {
        // Where it is and how it leans aren't read here: the panel moves
        // and turns this view's layer (PaneDragPanel.place).
        let card = drag.card
        ZStack {
            Color.clear
            if card.shown, let id = card.paneID ?? drag.hidden ?? lastPane {
                PaneDragCard(model: model, paneID: id, row: card.row, size: card.size, face: card.face,
                             picture: card.picture, pictureRect: card.pictureRect)
                    .frame(width: card.size.width, height: card.size.height)
                    .shadow(color: .black.opacity(0.10 + 0.16 * card.lift), radius: 4 + 22 * card.lift, y: 2 + 12 * card.lift)
                    .opacity(card.opacity)
                    .onAppear { lastPane = id }
                    .onChange(of: id) { lastPane = id }
            }
        }
        .ignoresSafeArea()
        .allowsHitTesting(false)
    }
}

/// The card's face: the pane's header and contents, live; over the
/// sidebar, a row like a tab's. Each fades into the other as it changes.
private struct PaneDragCard: View {
    let model: AppModel
    let paneID: String
    let row: Double
    /// The card's size now, and the pane's: its face is the pane drawn at
    /// its own size and scaled down whole, so it shrinks as a picture
    /// does, its contents never cropped differently as it changes size.
    let size: CGSize
    let face: CGSize
    var picture: NSImage?
    var pictureRect: CGRect = .zero
    @Environment(\.colorScheme) private var scheme

    private var pane: Pane? { model.panes[paneID] }
    /// Focused, as its header showed it in its place.
    private var focused: Bool {
        if let f = model.focusedPaneID { return f == paneID }
        return pane.flatMap { model.tabs[$0.tabID] }?.focusedPaneID == paneID
    }
    static func showsAgent(_ model: AppModel, _ pane: Pane) -> Bool {
        model.supportsAgentView(pane) && AgentModes.shared.showsAgent(pane.id)
    }

    private var isTerminal: Bool { pane.map { ![.browser, .simulator, .editor, .diff, .files].contains($0.kind) } ?? false }

    var body: some View {
        // A sidebar pill's corners (SidebarPill), card or row.
        let radius: CGFloat = 10
        ZStack {
            VStack(spacing: 0) {
                // The pane's own header, as it was in its place: lifting
                // off, it's the pane itself getting smaller.
                if isTerminal {
                    PaneHeader(model: model, paneID: paneID, isFocused: focused)
                } else {
                    HStack(spacing: 8) {
                        icon(14)
                        Text(name).fontWeight(.semibold).lineLimit(1)
                        Spacer(minLength: 0)
                    }
                    .font(.callout)
                    .padding(.leading, 15).padding(.trailing, 12)
                    .frame(height: 28)
                    .background(focused ? Color.themeAccent.opacity(0.06) : .clear)
                    .environment(\.colorScheme, PaneLook.backgroundScheme(dark: scheme == .dark))
                }
                // An agent's conversation: only its picture (its page's
                // clear, over the backdrop), not a tab preview's, laid out
                // at another size, under it.
                if pane.map({ Self.showsAgent(model, $0) }) == true {
                    Color.clear
                } else {
                    PaneTile(model: model, paneID: paneID, focused: false, open: nil, plain: true)
                }
            }
            // The page itself, where it was, over its sketch.
            .overlay(alignment: .topLeading) {
                if let picture {
                    Image(nsImage: picture).resizable()
                        .frame(width: pictureRect.width, height: pictureRect.height)
                        .offset(x: pictureRect.minX, y: pictureRect.minY)
                }
            }
            .background(PaneLook.background(dark: scheme == .dark))
            .frame(width: max(face.width, 1), height: max(face.height, 1))
            // The same both ways, never stretched: filling the card, what
            // doesn't fit cut off at its right or bottom.
            .scaleEffect(max(size.width / max(face.width, 1), size.height / max(face.height, 1)), anchor: .topLeading)
            .frame(width: size.width, height: size.height, alignment: .topLeading)
            .clipped()
            .opacity(1 - row)
            // As the selected tab's row: its pill, its icon where a tab
            // row's is, so it settles into the sidebar as one.
            HStack(spacing: 8) {
                icon(15)
                Text(name).lineLimit(1)
                Spacer(minLength: 0)
            }
            .padding(.leading, 20).padding(.trailing, 10)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(scheme == .dark ? Color.white.opacity(0.16) : Color.white.opacity(0.92))
            .opacity(row)
        }
        .clipShape(RoundedRectangle(cornerRadius: radius, style: .continuous))
        .overlay {
            RoundedRectangle(cornerRadius: radius, style: .continuous)
                .strokeBorder(Color.primary.opacity(0.14), lineWidth: 0.5)
        }
    }

    private var name: String {
        guard let p = pane else { return "Pane" }
        if p.hasAgent, !p.agent.harness.isEmpty, !p.exited, p.agent.state != .exited { return AgentCatalog.shortName(of: p.agent.harness) }
        if p.kind == .browser || p.kind == .simulator { return p.title.isEmpty ? p.displayName : p.title }
        return p.displayName
    }

    @ViewBuilder private func icon(_ size: CGFloat) -> some View {
        if let p = pane {
            switch p.kind {
            case .browser: Image(systemName: "globe").font(.system(size: size - 2))
            case .simulator: Image(systemName: "iphone").font(.system(size: size - 2))
            case .editor: Image(systemName: "doc.text").font(.system(size: size - 2))
            case .diff: Image(systemName: "plusminus").font(.system(size: size - 2))
            case .files: Image(systemName: "folder").font(.system(size: size - 2))
            default:
                if p.hasAgent, !p.exited, p.agent.state != .exited {
                    ProgramIcon(agent: p.agent.harness, size: size)
                } else {
                    ProgramIcon(program: p.exited ? [] : p.program, size: size)
                }
            }
        }
    }
}

/// Where the dragged pane will go, among the others: an empty place.
struct PaneDropWell: View {
    let rect: CGRect
    var shape = UnevenRoundedRectangle(cornerRadii: .init(), style: .continuous)

    var body: some View {
        shape.fill(Color.primary.opacity(0.045))
            .overlay { shape.strokeBorder(Color.themeAccent.opacity(0.35), style: StrokeStyle(lineWidth: 1.5, dash: [5, 4])) }
            .padding(PaneLook.spacious ? 0 : 3)
            .frame(width: rect.width, height: rect.height)
            .offset(x: rect.minX, y: rect.minY)
            .allowsHitTesting(false)
    }
}

/// Tells its view's window, as it changes.
struct WindowReader: NSViewRepresentable {
    let found: (NSWindow?) -> Void

    func makeNSView(context: Context) -> NSView { Probe(found) }
    func updateNSView(_ v: NSView, context: Context) {}

    private final class Probe: NSView {
        let found: (NSWindow?) -> Void
        init(_ found: @escaping (NSWindow?) -> Void) {
            self.found = found
            super.init(frame: .zero)
        }
        required init?(coder: NSCoder) { nil }
        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            let w = window
            DispatchQueue.main.async { self.found(w) }
        }
    }
}

extension View {
    /// Makes a pane's header its handle: a click focuses the pane, a
    /// right-click anywhere on it opens the pane's menu, and dragging it
    /// moves the pane (PaneDrag; a float moves as a float, FloatDrag).
    func paneHeaderHandle(_ paneID: String, model: AppModel) -> some View {
        modifier(PaneHeaderHandle(paneID: paneID, model: model))
    }

    /// Records a split pane's place, for floats docking beside it.
    func panePlace(_ paneID: String) -> some View {
        modifier(PanePlace(paneID: paneID))
    }
}

private struct PaneHeaderHandle: ViewModifier {
    let paneID: String
    let model: AppModel
    @Environment(\.paneHeaderClearance) private var clearance

    func body(content: Content) -> some View {
        // All of it, before the menu: an unfocused header's background is
        // clear, and SwiftUI only hit-tests what's drawn.
        content
            .contentShape(Rectangle())
            .contextMenu { PaneMenuItems(model: model, paneID: paneID) }
            .onTapGesture { model.focus(paneID) }
            .simultaneousGesture(
                DragGesture(minimumDistance: model.floating(paneID) == nil ? 6 : 4, coordinateSpace: paneSpace)
                    .onChanged { g in
                        if model.floating(paneID) != nil {
                            FloatDrag.shared.drag(paneID, g, model: model)
                        } else if PaneDrag.shared.drag == nil {
                            PaneDrag.shared.begin(paneID, model: model)
                        }
                    }
                    .onEnded { _ in
                        if FloatDrag.shared.moving == paneID { FloatDrag.shared.end(model: model) }
                    }
            )
            // Under the window's buttons (Hide Title Bar, no sidebar): room
            // for them, which drags the window as its title bar would.
            .padding(.leading, clearance)
            .overlay(alignment: .leading) {
                if clearance > 0 {
                    Color.clear.frame(width: clearance).contentShape(Rectangle()).gesture(WindowDragGesture())
                }
            }
    }
}

/// A pane's content while another's dragged: the size it was, pinned to the
/// top left and cut off at its box (PaneDrag.heldContent).
struct PaneContentHold: ViewModifier {
    let paneID: String

    func body(content: Content) -> some View {
        let held = PaneDrag.shared.heldContent?[paneID]
        content
            .frame(width: held?.width, height: held?.height, alignment: .topLeading)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .clipped()
            .onGeometryChange(for: CGSize.self) { $0.size } action: { PaneDrag.shared.contentSizes[paneID] = $0 }
    }
}

private struct PanePlace: ViewModifier {
    let paneID: String
    @Environment(\.paneFolded) private var folded

    func body(content: Content) -> some View {
        content
            // Not cleared when the view goes: after a swap the pane's new
            // view records its place before its old one disappears. A pane
            // folded under a zoomed one has no place you could drop on.
            .onGeometryChange(for: CGRect.self) { $0.frame(in: paneSpace) } action: { if !folded { PaneDrag.shared.frames[paneID] = $0 } }
            .onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: { if !folded { PaneDrag.shared.globalFrames[paneID] = $0 } }
            .onChange(of: folded) { _, f in if f { PaneDrag.shared.frames[paneID] = nil } }
    }
}

