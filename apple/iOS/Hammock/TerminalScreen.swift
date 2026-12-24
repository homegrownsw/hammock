import HammockKit
import Metal
import QuartzCore
import SwiftUI
import UIKit

struct TerminalScreen: View {
    let model: AppModel
    let paneID: String
    /// The pane on screen (not a neighbour the pager keeps loaded): it sizes
    /// the PTY to fit.
    var active = true
    @Environment(\.phoneTheme) private var theme
    @Environment(\.inPaneStrip) private var inStrip
    @Environment(\.linkDown) private var linkDown

    /// Its program ended and you can start it again (not in a Group you
    /// can only watch): the bar saying so takes the key bar's place.
    private var ended: Pane? {
        guard let p = model.panes[paneID], p.canRunAgain else { return nil }
        if let g = model.group(ofPane: paneID), g.isRemote, !g.canDrive || g.offline { return nil }
        return p
    }

    var body: some View {
        let ended = ended
        VStack(spacing: 0) {
            TerminalRepresentable(model: model, paneID: paneID, active: active, linkUp: model.connected, offline: linkDown, exited: ended != nil)
                // Down to the screen's bottom edge, but not under the pane
                // strip: its rows there were hidden (and counted in the size
                // the pane was given). Nor under the bar of an ended pane.
                .ignoresSafeArea(.container, edges: inStrip || ended != nil ? [] : .bottom)
            if let ended {
                ExitedPaneBar(model: model, pane: ended)
                    .transition(.move(edge: .bottom).combined(with: .opacity))
            }
        }
        .animation(.easeInOut(duration: 0.2), value: ended != nil)
        .background(theme.terminalBackground)
    }
}

struct TerminalRepresentable: UIViewRepresentable {
    let model: AppModel
    let paneID: String
    let active: Bool
    /// Connected to the computer: typing goes nowhere without it, so it's
    /// blocked (not kept to send later).
    var linkUp = true
    /// The link's been down a moment (the connection bar shows): the key
    /// bar says Offline.
    var offline = false
    /// Its program ended (ExitedPaneBar shows): no keyboard, nothing to type to.
    var exited = false
    /// A picture of the pane (Exposé's tile): drawn, never driven. It
    /// takes no touches and has nowhere to send input, focus or a size,
    /// so it can't resize the pane on the Mac.
    var preview = false
    /// Between the view's edges and its text (a preview's; the font fits
    /// inside it): a touch and hold's large one keeps it off the corners.
    var inset: CGFloat = 4

    func makeUIView(context: Context) -> TerminalUIView {
        let v = TerminalUIView()
        let s = model.acquireSession(paneID)
        v.session = s
        v.preview = preview
        v.padding = inset
        v.release = { [model] id in model.releaseSession(id) }
        if preview {
            v.isUserInteractionEnabled = false
            return v
        }
        v.onInput = { [model, paneID] data in model.send(paneID, data) }
        v.onFocus = { [model, paneID] in model.focus(paneID) }
        v.onResize = { [model, paneID] cols, rows in model.resize(paneID, cols: cols, rows: rows) }
        v.onReconnect = { [model] in model.reconnectNow() }
        v.exited = exited
        v.linkUp = linkUp
        v.offline = offline
        v.active = active
        return v
    }

    func updateUIView(_ v: TerminalUIView, context: Context) {
        guard !preview else { return }
        v.linkUp = linkUp
        v.exited = exited
        v.offline = offline
        v.active = active
    }

    static func dismantleUIView(_ v: TerminalUIView, coordinator: ()) {
        if let s = v.session {
            v.session = nil
            MainActor.assumeIsolated { v.release?(s.paneID) }
        }
    }
}

/// The terminal's font, from Settings.
enum TerminalPrefs {
    static let fontName = "terminalFontName"
    static let fontSize = "terminalFontSize"
    /// Extra row height, a percentage of the font's line height (negative: tighter).
    static let lineSpacing = "terminalLineSpacing"
    static let defaultSize = 11.0

    /// Font families with a monospaced regular face, and the bundled ones
    /// (BundledFonts; Obel Mono doesn't say it's monospaced).
    static var monospacedFamilies: [String] {
        let mono = UIFont.familyNames.filter { family in
            UIFont(descriptor: UIFontDescriptor(fontAttributes: [.family: family]), size: 12)
                .fontDescriptor.symbolicTraits.contains(.traitMonoSpace)
        }
        return Set(mono + BundledFonts.families).subtracting([BundledFonts.symbolsFamily])
            .sorted { $0.localizedStandardCompare($1) == .orderedAscending }
    }

    /// The chosen family, for the editor and diff pages.
    static var family: String {
        let name = UserDefaults.standard.string(forKey: fontName) ?? ""
        return name.isEmpty ? "SF Mono" : name
    }

    /// The chosen font (SF Mono when none is), with Nerd Font icons after it.
    static func font(size: CGFloat, bold: Bool) -> UIFont {
        let name = UserDefaults.standard.string(forKey: fontName) ?? ""
        let font: UIFont
        if name.isEmpty {
            font = .monospacedSystemFont(ofSize: size, weight: bold ? .bold : .regular)
        } else {
            var d = UIFontDescriptor(fontAttributes: [.family: name])
            if bold, let b = d.withSymbolicTraits(.traitBold) { d = b }
            font = UIFont(descriptor: d, size: size)
        }
        return BundledFonts.withSymbols(font) as UIFont
    }
}

/// Draws a pane from its TerminalEngine and takes software-keyboard input.
/// Drag to scroll (or to send the wheel to programs that track the mouse),
/// tap to click in those programs, touch and hold to select text (handles
/// extend it; the edit menu copies, selects the screen and pastes), pinch
/// to change the font size (Settings ▸ Terminal ▸ Size, for every terminal).
final class TerminalUIView: UIView, UITextInput, UIEditMenuInteractionDelegate {
    var session: PaneSession? {
        didSet {
            oldValue?.unobserve(self)
            if oldValue !== session { metal?.forgetImages() }
            if oldValue !== session, selectionShown { handleDrag = nil; placeHandles() }
            session?.observe(self) { [weak self] in self?.setNeedsDisplay() }
            applyTheme()
            setNeedsDisplay()
        }
    }
    var onInput: ((Data) -> Void)?
    var onResize: ((Int, Int) -> Void)?
    var onFocus: (() -> Void)?
    var onReconnect: (() -> Void)?
    var release: ((String) -> Void)?
    /// Connected: while it isn't, keys are blocked rather than kept, since
    /// what they'd do depends on a screen that may have moved on.
    var linkUp = true
    /// Down long enough to say so (LinkStatus's pause): the key bar shows
    /// Offline, which tries again when tapped.
    var offline = false {
        didSet { if offline != oldValue { accessory.offline = offline } }
    }
    /// Its program ended: the keyboard goes (and a tap doesn't bring it
    /// back), the bar over it (ExitedPaneBar) where the key bar was.
    var exited = false {
        didSet { if exited { letGoOfKeyboard() } }
    }
    /// Showing on screen: fit the PTY to the view, now and whenever the
    /// view changes size (the keyboard opening or closing).
    var active = false {
        didSet {
            if active, !oldValue {
                reportGrid(force: true)
                if redrawWhenBack { redrawWhenBack = false; setNeedsDisplay() }
            }
            // Hidden behind the agent view.
            if !active { letGoOfKeyboard() }
        }
    }
    /// After SwiftUI's update, which sets `exited` and `active`: giving up
    /// first responder has UIKit ask SwiftUI's own view whether it can take
    /// it, and asking that inside the update is a cycle it never leaves.
    private func letGoOfKeyboard() {
        guard isFirstResponder else { return }
        DispatchQueue.main.async { [weak self] in
            guard let self, exited || !active, isFirstResponder else { return }
            _ = resignFirstResponder()
        }
    }

    /// A picture (TerminalRepresentable's preview): the font fits the
    /// width only, no smaller than 4 points, and a grid taller than the
    /// view shows its bottom rows, where the prompt and the latest output are.
    var preview = false

    /// Around the grid: the font fits inside it. A preview may ask for more
    /// (TerminalRepresentable's inset), to keep its text off rounded corners.
    var padding: CGFloat = 4 {
        didSet { if padding != oldValue { setNeedsDisplay() } }
    }
    private var ctrlLatched = false
    /// ⌥ from the key bar: the next key goes with Esc first (meta).
    private var altLatched = false
    /// Hardware keys held down, repeating (arrows, backspace).
    fileprivate var hardwareRepeats: [UIKeyboardHIDUsage: KeyRepeater] = [:]
    /// Where the cursor was last drawn (the keyboard asks, as a text view's caret).
    fileprivate var cursorRect = CGRect.zero
    /// What's been typed on this line (for the keyboard's document): dictation
    /// revises what it typed by reading it back, and replacing parts.
    fileprivate var typed: [Character] = []
    private var lastGrid = (0, 0)
    /// Where the last frame was drawn, for turning touches into cells.
    private var drawn = (origin: CGPoint.zero, cw: CGFloat(1), ch: CGFloat(1))
    private var scrollAccumulator: CGFloat = 0
    private var momentum: CGFloat = 0
    private var momentumLink: CADisplayLink?
    private lazy var editMenu = UIEditMenuInteraction(delegate: self)

    override init(frame: CGRect) {
        super.init(frame: frame)
        isOpaque = true
        contentMode = .redraw
        addGestureRecognizer(UITapGestureRecognizer(target: self, action: #selector(tapped)))
        let pan = UIPanGestureRecognizer(target: self, action: #selector(panned))
        // One finger scrolls; two pinch.
        pan.maximumNumberOfTouches = 1
        addGestureRecognizer(pan)
        addGestureRecognizer(UIPinchGestureRecognizer(target: self, action: #selector(pinched)))
        addGestureRecognizer(UILongPressGestureRecognizer(target: self, action: #selector(longPressed)))
        addInteraction(editMenu)
        NotificationCenter.default.addObserver(self, selector: #selector(prefsChanged), name: UserDefaults.didChangeNotification, object: nil)
        NotificationCenter.default.addObserver(self, selector: #selector(themeChanged), name: PhoneTheme.changed, object: nil)
        NotificationCenter.default.addObserver(self, selector: #selector(cameBack), name: UIApplication.willEnterForegroundNotification, object: nil)
    }

    @objc private func cameBack() {
        if redrawWhenBack { redrawWhenBack = false; setNeedsDisplay() }
    }

    required init?(coder: NSCoder) { fatalError() }

    override var canBecomeFirstResponder: Bool { true }

    /// The font settings last drawn with: any default changing posts the
    /// notification (the agent view's draft, saved as you type there), and
    /// redrawing the grid for each one lagged the keyboard.
    private var drawnPrefs = TerminalUIView.fontPrefs

    private static var fontPrefs: String {
        let d = UserDefaults.standard
        return "\(d.string(forKey: TerminalPrefs.fontName) ?? "")|\(d.double(forKey: TerminalPrefs.fontSize))|\(d.double(forKey: TerminalPrefs.lineSpacing))"
    }

    @objc private func prefsChanged() {
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            let now = Self.fontPrefs
            guard now != drawnPrefs else { return }
            drawnPrefs = now
            reportGrid(force: false)
            setNeedsDisplay()
        }
    }

    @objc private func tapped(_ g: UITapGestureRecognizer) {
        stopMomentum()
        // A tap puts a selection away, and does nothing else.
        if selectionShown || session?.engine.selectionBounds() != nil {
            clearSelection()
            return
        }
        // Nothing to type to, nor to click in.
        if exited { return }
        // Programs that track the mouse get the tap as a click.
        if let engine = session?.engine, engine.mouseTracking {
            sendMouse(.press, button: .left, at: g.location(in: self))
            sendMouse(.release, button: .left, at: g.location(in: self))
            if !isFirstResponder { becomeFirstResponder() }
            return
        }
        if isFirstResponder { resignFirstResponder() } else { becomeFirstResponder() }
    }

    // MARK: Touch

    private func sendMouse(_ action: MouseAction, button: MouseButton, at p: CGPoint) {
        guard linkUp, let engine = session?.engine else { return }
        let o = CGPoint(x: drawn.origin.x - padding, y: drawn.origin.y - padding)
        let g = MouseGeometry(width: Float(bounds.width - o.x), height: Float(bounds.height - o.y),
                              cellWidth: Float(drawn.cw), cellHeight: Float(drawn.ch), padding: Float(padding),
                              scale: Float(window?.screen.scale ?? 3))
        if let d = engine.encodeMouse(action, button: button, x: Float(p.x - o.x), y: Float(p.y - o.y), mods: [], geometry: g) {
            onInput?(d)
        }
    }

    /// Only vertical drags: sideways ones page between the tab's panes.
    /// Asked of every gesture starting on this view, those of views around
    /// it too: only its own scrolling is held to that, or a sideways drag
    /// couldn't swipe back either.
    override func gestureRecognizerShouldBegin(_ g: UIGestureRecognizer) -> Bool {
        guard let pan = g as? UIPanGestureRecognizer, pan.view === self else { return super.gestureRecognizerShouldBegin(g) }
        let v = pan.velocity(in: self)
        return abs(v.y) > abs(v.x)
    }

    @objc private func panned(_ g: UIPanGestureRecognizer) {
        switch g.state {
        case .began:
            stopMomentum()
            scrollAccumulator = 0
            editMenu.dismissMenu()
        case .changed:
            scroll(by: g.translation(in: self).y)
            g.setTranslation(.zero, in: self)
        case .ended:
            momentum = g.velocity(in: self).y
            if abs(momentum) > 200 {
                let link = CADisplayLink(target: self, selector: #selector(glide))
                link.add(to: .main, forMode: .common)
                momentumLink = link
            } else if selectionShown {
                showEditMenu(at: nil)
            }
        default:
            break
        }
    }

    @objc private func glide(_ link: CADisplayLink) {
        let dt = CGFloat(link.targetTimestamp - link.timestamp)
        scroll(by: momentum * dt)
        momentum *= pow(0.12, dt) // decays like a scroll view's fling
        if abs(momentum) < 40 {
            stopMomentum()
            if selectionShown { showEditMenu(at: nil) }
        }
    }

    private func stopMomentum() {
        momentumLink?.invalidate()
        momentumLink = nil
    }

    // MARK: Pinch

    /// A pinch under way, or just ended: the font size it picked (the
    /// setting's), and what it started from, as set and as drawn (shrunk to
    /// fit a pane sized by the Mac). Drawn at once, at the size it picks,
    /// before the pane is resized to fit: that's sent only when the pinch
    /// ends, so the Mac isn't resized on every frame.
    private var pinch: (startSetting: CGFloat, startDrawn: CGFloat, size: CGFloat)?
    /// The pane's grid as the pinch ended: drawn at the size it picked
    /// until the pane takes its new grid (or a moment passes), so the text
    /// doesn't shrink back meanwhile.
    private var pinchHeldGrid: (cols: Int, rows: Int)?
    /// The font size last drawn, after shrinking to fit.
    private var drawnSize: CGFloat = 0
    private lazy var sizeBubble = SizeBubbleView()
    private let pinchHaptic = UISelectionFeedbackGenerator()

    @objc private func pinched(_ g: UIPinchGestureRecognizer) {
        switch g.state {
        case .began:
            stopMomentum()
            editMenu.dismissMenu()
            pinchHeldGrid = nil
            let base = baseSize
            pinch = (base, drawnSize > 0 ? drawnSize : base, base)
            pinchHaptic.prepare()
            showSizeBubble(base)
        case .changed:
            guard var p = pinch else { return }
            let size = CGFloat(TerminalFontSize.pinched(from: Double(p.startSetting), scale: Double(g.scale)))
            guard size != p.size else { return }
            p.size = size
            pinch = p
            pinchHaptic.selectionChanged()
            showSizeBubble(size)
            setNeedsDisplay()
        case .ended, .cancelled, .failed:
            hideSizeBubble()
            guard let p = pinch else { return }
            guard g.state == .ended, p.size != p.startSetting, let engine = session?.engine else {
                pinch = nil
                setNeedsDisplay()
                return
            }
            // The setting: every terminal takes it, and this one resizes its
            // pane to fit (prefsChanged, reportGrid).
            pinchHeldGrid = (engine.cols, engine.rows)
            UserDefaults.standard.set(Double(p.size), forKey: TerminalPrefs.fontSize)
            DispatchQueue.main.asyncAfter(deadline: .now() + 1) { [weak self] in
                guard let self, pinchHeldGrid != nil else { return }
                endPinch()
            }
        default:
            break
        }
    }

    private func endPinch() {
        pinch = nil
        pinchHeldGrid = nil
        setNeedsDisplay()
    }

    /// The size to draw at: while pinching, what the pinch picked (scaled
    /// from what was drawn when it began); else nil, to fit as usual.
    private func pinchedSize(cols: Int, rows: Int) -> CGFloat? {
        guard let p = pinch else { return nil }
        if let held = pinchHeldGrid, held != (cols, rows) {
            // The pane took its new grid: fit it as usual from now on.
            pinch = nil
            pinchHeldGrid = nil
            return nil
        }
        return max(5, p.startDrawn * p.size / p.startSetting)
    }

    private func showSizeBubble(_ size: CGFloat) {
        if sizeBubble.superview == nil {
            sizeBubble.translatesAutoresizingMaskIntoConstraints = false
            addSubview(sizeBubble)
            NSLayoutConstraint.activate([
                sizeBubble.centerXAnchor.constraint(equalTo: safeAreaLayoutGuide.centerXAnchor),
                sizeBubble.topAnchor.constraint(equalTo: safeAreaLayoutGuide.topAnchor, constant: 16),
            ])
        }
        sizeBubble.text = "\(Int(size)) pt"
        sizeBubble.accessibilityLabel = "\(Int(size)) points"
        if sizeBubble.alpha < 1 {
            UIView.animate(withDuration: 0.15) { self.sizeBubble.alpha = 1 }
        }
    }

    private func hideSizeBubble() {
        guard sizeBubble.superview != nil else { return }
        UIView.animate(withDuration: 0.25, delay: 0.3) { self.sizeBubble.alpha = 0 }
    }

    /// Scrolls like the Mac's wheel: a finger moving down shows earlier lines.
    private func scroll(by dy: CGFloat) {
        guard let engine = session?.engine else { return }
        scrollAccumulator += dy
        let lines = Int(scrollAccumulator / drawn.ch)
        guard lines != 0 else { return }
        scrollAccumulator -= CGFloat(lines) * drawn.ch
        if engine.mouseTracking {
            // The program wants wheel events.
            let at = CGPoint(x: bounds.midX, y: bounds.midY)
            for _ in 0..<abs(lines) { sendMouse(.press, button: lines > 0 ? .wheelUp : .wheelDown, at: at) }
        } else if engine.isAlternateScreen {
            // Full-screen apps without mouse support: scroll with arrow keys.
            guard linkUp else { return }
            let key: UInt16 = lines > 0 ? 0x7E : 0x7D
            for _ in 0..<abs(lines) {
                if let d = engine.encodeKey(macKeyCode: key, mods: [], text: nil, unshifted: 0) { onInput?(d) }
            }
        } else {
            engine.scroll(by: -lines)
            selectionChanged() // the selection scrolls with the text
        }
    }

    // MARK: Selection

    /// The grid as last drawn, for turning touches into cells.
    private var touchGrid: TerminalTouchGrid {
        TerminalTouchGrid(origin: drawn.origin, cellWidth: drawn.cw, cellHeight: drawn.ch,
                          cols: session?.engine.cols ?? 1, rows: session?.engine.rows ?? 1)
    }

    private lazy var startHandle = makeHandle(.start)
    private lazy var endHandle = makeHandle(.end)
    /// The handle being dragged: which end it moves now (it swaps on
    /// passing the other), and how far the finger is from its caret.
    private var handleDrag: (edge: SelectionEdge, offset: CGPoint)?
    /// Where the finger is while it selects (a touch and hold's drag, or a
    /// handle's caret), for scrolling on past the screen's edge.
    private var selectPoint: CGPoint?
    private var autoscroll: Timer?
    private let selectionHaptic = UIImpactFeedbackGenerator(style: .medium)
    /// Handles are showing (the engine has a selection on the screen).
    private var selectionShown = false

    private func makeHandle(_ edge: SelectionEdge) -> SelectionHandleView {
        let h = SelectionHandleView(edge: edge)
        h.color = UIColor(PhoneTheme.current.accent)
        h.isHidden = true
        let pan = UIPanGestureRecognizer(target: self, action: #selector(handlePanned))
        pan.maximumNumberOfTouches = 1
        h.addGestureRecognizer(pan)
        addSubview(h)
        return h
    }

    /// Touch and hold: selects the word under the finger, and dragging on
    /// selects more, a word at a time; letting go shows Copy and Paste.
    @objc private func longPressed(_ g: UILongPressGestureRecognizer) {
        guard let engine = session?.engine else { return }
        let p = g.location(in: self)
        switch g.state {
        case .began:
            stopMomentum()
            editMenu.dismissMenu()
            let c = touchGrid.cell(at: p)
            engine.selectWord(x: c.x, y: c.y)
            selectionHaptic.impactOccurred()
            selectPoint = p
            selectionChanged()
        case .changed:
            selectPoint = p
            extendWordSelection(at: p)
            updateAutoscroll(at: p)
        case .ended, .cancelled, .failed:
            stopAutoscroll()
            selectPoint = nil
            showEditMenu(at: p)
        default:
            break
        }
    }

    private func extendWordSelection(at p: CGPoint) {
        guard let engine = session?.engine else { return }
        let c = touchGrid.cell(at: p)
        engine.extendWordSelection(toX: c.x, y: c.y)
        selectionChanged()
    }

    /// A handle dragged: moves its end of the selection, a cell at a time.
    @objc private func handlePanned(_ g: UIPanGestureRecognizer) {
        guard session != nil, let handle = g.view as? SelectionHandleView else { return }
        let p = g.location(in: self)
        switch g.state {
        case .began:
            stopMomentum()
            editMenu.dismissMenu()
            let caret = handle.caret
            handleDrag = (handle.edge, CGPoint(x: p.x - caret.midX, y: p.y - caret.midY))
            selectionHaptic.prepare()
        case .changed:
            guard let drag = handleDrag else { return }
            let at = CGPoint(x: p.x - drag.offset.x, y: p.y - drag.offset.y)
            selectPoint = at
            moveHandle(to: at)
            updateAutoscroll(at: at)
        case .ended, .cancelled, .failed:
            stopAutoscroll()
            handleDrag = nil
            selectPoint = nil
            showEditMenu(at: nil)
        default:
            break
        }
    }

    private func moveHandle(to p: CGPoint) {
        guard let engine = session?.engine, let drag = handleDrag else { return }
        let c = touchGrid.handleCell(at: p, edge: drag.edge)
        handleDrag?.edge = engine.moveSelection(drag.edge, toX: c.x, y: c.y)
        selectionChanged()
    }

    /// Selecting past the screen's top or bottom scrolls back or forward,
    /// a row at a time, while the finger stays there (not in full-screen
    /// programs, which have no scrollback here).
    private func updateAutoscroll(at p: CGPoint) {
        guard let engine = session?.engine, !engine.isAlternateScreen, touchGrid.overscroll(at: p.y) != 0 else { return stopAutoscroll() }
        guard autoscroll == nil else { return }
        let t = Timer(timeInterval: 0.07, repeats: true) { [weak self] _ in
            MainActor.assumeIsolated { self?.autoscrollTick() }
        }
        RunLoop.main.add(t, forMode: .common)
        autoscroll = t
    }

    private func autoscrollTick() {
        guard let engine = session?.engine, let p = selectPoint else { return stopAutoscroll() }
        let over = touchGrid.overscroll(at: p.y)
        guard over != 0 else { return stopAutoscroll() }
        engine.scroll(by: over < 0 ? -1 : 1)
        if handleDrag != nil { moveHandle(to: p) } else { extendWordSelection(at: p) }
        setNeedsDisplay()
    }

    private func stopAutoscroll() {
        autoscroll?.invalidate()
        autoscroll = nil
    }

    /// The selection changed: redraw it, and put the handles where it is.
    /// A key typed: back from the scrollback to where it's going, drawn now
    /// (one that prints nothing brings no output to draw).
    private func backToTyping() {
        session?.engine.scrollToBottom()
        selectionChanged()
    }

    private func selectionChanged() {
        setNeedsDisplay()
        placeHandles()
    }

    /// Puts the handles at the selection's ends (hidden when an end is off
    /// the screen), or hides them when there's none: output can clear it.
    private func placeHandles() {
        guard let engine = session?.engine, let b = engine.selectionBounds() else {
            if selectionShown {
                selectionShown = false
                stopAutoscroll()
                editMenu.dismissMenu()
            }
            startHandle.isHidden = true
            endHandle.isHidden = true
            return
        }
        selectionShown = true
        let accent = UIColor(PhoneTheme.current.accent)
        startHandle.color = accent
        endHandle.color = accent
        let g = touchGrid
        startHandle.place(caret: g.caret(b.start, edge: .start), shown: g.shows(b.start))
        endHandle.place(caret: g.caret(b.end, edge: .end), shown: g.shows(b.end))
    }

    private func clearSelection() {
        guard selectionShown || session?.engine.selectionBounds() != nil else { return }
        session?.engine.clearSelection()
        handleDrag = nil
        stopAutoscroll()
        editMenu.dismissMenu()
        selectionChanged()
    }

    /// Shows the edit menu over the selection, or at a point without one.
    private func showEditMenu(at p: CGPoint?) {
        let rect = selectionRect
        guard let at = rect.map({ CGPoint(x: $0.midX, y: $0.minY) }) ?? p else { return }
        editMenu.presentEditMenu(with: UIEditMenuConfiguration(identifier: nil, sourcePoint: at))
    }

    /// What the selection covers on the screen, if any of it shows.
    private var selectionRect: CGRect? {
        guard let b = session?.engine.selectionBounds() else { return nil }
        return touchGrid.rect(from: b.start, to: b.end)
    }

    func editMenuInteraction(_ interaction: UIEditMenuInteraction, menuFor configuration: UIEditMenuConfiguration,
                             suggestedActions: [UIMenuElement]) -> UIMenu? {
        var items: [UIMenuElement] = []
        if session?.engine.selectionBounds() != nil {
            items.append(UIAction(title: "Copy", image: UIImage(systemName: "doc.on.doc")) { [weak self] _ in self?.copy(nil) })
        }
        items.append(UIAction(title: "Select All", image: UIImage(systemName: "selection.pin.in.out")) { [weak self] _ in self?.selectAll(nil) })
        if UIPasteboard.general.hasStrings {
            items.append(UIAction(title: "Paste", image: UIImage(systemName: "doc.on.clipboard")) { [weak self] _ in self?.paste(nil) })
        }
        return UIMenu(children: items)
    }

    func editMenuInteraction(_ interaction: UIEditMenuInteraction, targetRectFor configuration: UIEditMenuConfiguration) -> CGRect {
        selectionRect ?? CGRect(origin: configuration.sourcePoint, size: .zero)
    }

    override func canPerformAction(_ action: Selector, withSender sender: Any?) -> Bool {
        switch action {
        case #selector(paste(_:)): UIPasteboard.general.hasStrings
        case #selector(copy(_:)): session?.engine.selectionBounds() != nil
        case #selector(selectAll(_:)): session != nil
        default: super.canPerformAction(action, withSender: sender)
        }
    }

    /// Copies the selection as plain text: trailing spaces trimmed and
    /// wrapped lines joined, as the Mac copies.
    override func copy(_ sender: Any?) {
        guard let text = session?.engine.selectionText() else { return }
        UIPasteboard.general.string = text
    }

    /// Selects the screen as it shows (the Mac's Select All).
    override func selectAll(_ sender: Any?) {
        guard let engine = session?.engine else { return }
        engine.selectScreen()
        selectionChanged()
        showEditMenu(at: nil)
    }

    // To VoiceOver, the screen as one element, read as text: a double tap
    // brings the keyboard up (or puts it away), as a tap does, and a
    // three-finger swipe scrolls a screen at a time.
    override var isAccessibilityElement: Bool { get { !preview } set {} }
    override var accessibilityLabel: String? { get { "Terminal" } set {} }
    override var accessibilityValue: String? {
        get { session?.engine.screenText()?.trimmingCharacters(in: .whitespacesAndNewlines) }
        set {}
    }

    override func accessibilityActivate() -> Bool {
        if exited { return false }
        return isFirstResponder ? resignFirstResponder() : becomeFirstResponder()
    }

    override func accessibilityScroll(_ direction: UIAccessibilityScrollDirection) -> Bool {
        guard let engine = session?.engine, direction == .up || direction == .down else { return false }
        let page = CGFloat(max(engine.rows - 1, 1)) * drawn.ch
        scrollAccumulator = 0
        scroll(by: direction == .down ? page : -page)
        setNeedsDisplay()
        UIAccessibility.post(notification: .pageScrolled, argument: nil)
        return true
    }

    override var accessibilityCustomActions: [UIAccessibilityCustomAction]? {
        get {
            var actions: [UIAccessibilityCustomAction] = []
            if session?.engine.selectionBounds() != nil {
                actions.append(UIAccessibilityCustomAction(name: "Copy") { [weak self] _ in self?.copy(nil); return true })
            }
            actions.append(UIAccessibilityCustomAction(name: "Copy Screen") { [weak self] _ in
                guard let text = self?.session?.engine.screenText() else { return false }
                UIPasteboard.general.string = text
                return true
            })
            return actions
        }
        set {}
    }

    override func paste(_ sender: Any?) {
        guard linkUp, let text = UIPasteboard.general.string, !text.isEmpty, let engine = session?.engine else { return }
        engine.scrollToBottom()
        onInput?(engine.encodePaste(text))
    }

    override func becomeFirstResponder() -> Bool {
        let ok = super.becomeFirstResponder()
        onFocus?()
        // Typing from the phone makes it the pane's driver: size the PTY to fit.
        reportGrid(force: true)
        return ok
    }

    override func traitCollectionDidChange(_ previous: UITraitCollection?) {
        super.traitCollectionDidChange(previous)
        applyTheme()
    }

    @objc private func themeChanged() { applyTheme() }

    /// Settings ▸ Theme's terminal colours (by default, the Mac's), light or dark.
    private func applyTheme() {
        session?.engine.theme = PhoneTheme.current.terminal(dark: traitCollection.userInterfaceStyle == .dark)
        setNeedsDisplay()
    }

    // MARK: Geometry

    private var baseSize: CGFloat {
        let v = UserDefaults.standard.double(forKey: TerminalPrefs.fontSize)
        return v > 0 ? v : TerminalPrefs.defaultSize
    }

    /// `inset` is how far text sits below its row's top: line spacing is
    /// shared above and below it.
    private func metrics(size: CGFloat) -> Metrics {
        let d = UserDefaults.standard
        let pct = d.double(forKey: TerminalPrefs.lineSpacing)
        let key = MetricsKey(font: d.string(forKey: TerminalPrefs.fontName) ?? "", spacing: pct, size: size)
        if let m = Self.measured[key] { return m }
        let font = TerminalPrefs.font(size: size, bold: false)
        let bold = TerminalPrefs.font(size: size, bold: true)
        let cw = ("M" as NSString).size(withAttributes: [.font: font]).width
        let natural = ceil(font.lineHeight) + 1
        let ch = max((natural * (1 + pct / 100)).rounded(), ceil(size * 0.5))
        let m = Metrics(font: font, bold: bold, cw: cw, ch: ch, inset: ((ch - natural) / 2).rounded(.down))
        if Self.measured.count > 32 { Self.measured.removeAll() }
        Self.measured[key] = m
        return m
    }

    private struct Metrics {
        let font: UIFont, bold: UIFont
        let cw: CGFloat, ch: CGFloat, inset: CGFloat
    }

    private struct MetricsKey: Hashable {
        let font: String, spacing: Double, size: CGFloat
    }

    /// Fonts made and measured, by the settings they're for: every draw asks
    /// twice (the font set, and as shrunk to fit).
    private static var measured: [MetricsKey: Metrics] = [:]

    override func layoutSubviews() {
        super.layoutSubviews()
        if let metalLayer, metalLayer.frame != bounds { metalLayer.frame = bounds }
        reportGrid(force: false)
        setNeedsDisplay()
    }

    override func safeAreaInsetsDidChange() {
        super.safeAreaInsetsDidChange()
        reportGrid(force: false)
        setNeedsDisplay()
    }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if window != nil, active { reportGrid(force: true) }
        #if DEBUG
        // Dev aid (the App Store screenshots): HMK_DEBUG_KEYBOARD=1 types into the terminal as it opens, keyboard up.
        if window != nil, active, ProcessInfo.processInfo.environment["HMK_DEBUG_KEYBOARD"] == "1" {
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) { [weak self] in _ = self?.becomeFirstResponder() }
        }
        // HMK_DEBUG_SELECT=<col>,<row> selects the word there once the screen's drawn, as a touch and hold does, menu and all.
        if window != nil, active, let spot = ProcessInfo.processInfo.environment["HMK_DEBUG_SELECT"] {
            let n = spot.split(separator: ",").compactMap { Int($0) }
            DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) { [weak self] in
                guard let self, n.count == 2, let engine = session?.engine else { return }
                engine.selectWord(x: n[0], y: n[1])
                selectionHaptic.impactOccurred()
                selectionChanged()
                showEditMenu(at: touchGrid.caret(TerminalCellPoint(x: n[0], y: n[1]), edge: .start).origin)
            }
        }
        #endif
    }

    /// The grid this view could show at the base font size.
    private func reportGrid(force: Bool) {
        guard (active || isFirstResponder || force), window != nil, bounds.width > 0, bounds.height > 0 else { return }
        let m = metrics(size: baseSize)
        let usable = bounds.inset(by: safeAreaInsets)
        let cols = max(Int((usable.width - padding * 2) / m.cw), 10)
        let rows = max(Int((usable.height - padding * 2) / m.ch), 4)
        if (cols, rows) != lastGrid || force {
            lastGrid = (cols, rows)
            onResize?(cols, rows)
        }
    }

    // MARK: Drawing

    // Metal draws the pane (TerminalMetalRenderer, from TerminalLineLayout's
    // rows, as on the Mac; #18): setNeedsDisplay ends up in display(_:),
    // which draws into a Metal sublayer. draw(_:), CoreGraphics, is what's
    // left where Metal can't start.
    private let metal = TerminalMetalRenderer()
    private var redrawWhenBack = false
    private var layout: TerminalLineLayout?
    /// The fonts and cell size the layout was made for.
    private var layoutKey = ""

    private lazy var metalLayer: CAMetalLayer? = metal.map { metal in
        let l = CAMetalLayer()
        l.device = metal.device
        l.pixelFormat = TerminalMetalRenderer.pixelFormat
        l.colorspace = CGColorSpace(name: CGColorSpace.sRGB)
        l.framebufferOnly = true
        l.isOpaque = true
        l.presentsWithTransaction = true // in step with the keyboard's animation
        l.maximumDrawableCount = 2
        l.actions = ["bounds": NSNull(), "position": NSNull(), "frame": NSNull(), "contents": NSNull()]
        l.zPosition = -1
        l.frame = bounds
        layer.addSublayer(l)
        return l
    }

    override func display(_ layer: CALayer) {
        // Output and scrolling move a selection: its handles follow, once drawn.
        if selectionShown { DispatchQueue.main.async { [weak self] in self?.placeHandles() } }
        guard let metal, let metalLayer else {
            // No Metal: CoreGraphics, into the layer.
            let image = UIGraphicsImageRenderer(bounds: bounds).image { _ in draw(bounds) }
            layer.contents = image.cgImage
            return
        }
        // Behind the agent view, nobody sees it: drawn when it's shown again.
        guard active || preview else { redrawWhenBack = true; return }
        // iOS refuses GPU work from the background: drawn on the way back.
        guard UIApplication.shared.applicationState != .background else { redrawWhenBack = true; return }
        let scale = window?.screen.scale ?? traitCollection.displayScale
        let size = CGSize(width: (bounds.width * scale).rounded(), height: (bounds.height * scale).rounded())
        guard size.width >= 1, size.height >= 1, let scene = scene(scale: scale) else { return }
        metalLayer.contentsScale = scale
        if metalLayer.drawableSize != size { metalLayer.drawableSize = size }
        guard let drawable = metalLayer.nextDrawable() else { return }
        let cb = metal.render(scene, to: drawable.texture)
        cb?.waitUntilScheduled()
        drawable.present()
    }

    /// The same as draw(_:), as a scene for Metal: the font shrunk so a
    /// wider pane (sized by the Mac) still fits, the cells, Kitty images,
    /// and the cursor (filled while you type, else an underline).
    private func scene(scale: CGFloat) -> TerminalMetalRenderer.Scene? {
        guard let session else { return nil }
        var f = session.engine.frame()
        let theme = session.engine.theme
        guard f.cols > 0 else {
            return TerminalMetalRenderer.Scene(size: bounds.size, scale: scale, thicken: false, background: f.background, padding: 0, cellHeight: 1)
        }
        let usable = bounds.inset(by: safeAreaInsets)
        var size = baseSize
        let base = metrics(size: size)
        let needW = CGFloat(f.cols) * base.cw + padding * 2
        let needH = CGFloat(f.rows) * base.ch + padding * 2
        let shrink = preview ? min(1, usable.width / needW) : min(1, usable.width / needW, usable.height / needH)
        if shrink < 1 { size = max(preview ? 4 : 5, size * shrink) }
        if let pinched = pinchedSize(cols: f.cols, rows: f.rows) { size = pinched }
        drawnSize = size
        let m = metrics(size: size)
        let origin = gridOrigin(usable: usable, rows: f.rows, cursor: f.cursorVisible ? f.cursorY : nil, cellHeight: m.ch)
        drawn = (origin, m.cw, m.ch)

        let key = "\(m.font.fontName)|\(size)|\(m.cw)|\(m.ch)|\(m.inset)|\(scale)"
        let palette = TerminalPalette(foreground: f.foreground, background: f.background,
                                      selection: theme.selection, selectionForeground: theme.selectionForeground)
        if layout == nil || key != layoutKey {
            func italic(_ font: UIFont) -> UIFont {
                font.fontDescriptor.withSymbolicTraits(font.fontDescriptor.symbolicTraits.union(.traitItalic)).map { UIFont(descriptor: $0, size: font.pointSize) } ?? font
            }
            let fonts = TerminalFonts(regular: m.font as CTFont, bold: m.bold as CTFont, italic: italic(m.font) as CTFont, boldItalic: italic(m.bold) as CTFont,
                                      cellWidth: m.cw, cellHeight: m.ch, baseline: m.inset + m.font.ascender, scale: scale)
            if let layout { layout.setFonts(fonts) } else { layout = TerminalLineLayout(fonts: fonts, palette: palette) }
            layoutKey = key
        }
        guard let layout else { return nil }
        layout.setPalette(palette)
        layout.capacity = max(f.rows * 2, 48)
        metal?.capacity = layout.capacity
        // Kitty images are sized by the cell, in pixels; nothing else here
        // tells the engine (the Mac's pane does, in reportGrid). Known only
        // now, with the font sized to fit: when it's new, read the screen
        // again, or its images aren't placed until the next draw (the first
        // draw had none, and Claude Code's images stayed blank until you
        // scrolled).
        if session.engine.setCellPixels(width: Int((m.cw * scale).rounded()), height: Int((m.ch * scale).rounded())) {
            f = session.engine.frame()
        }

        var scene = TerminalMetalRenderer.Scene(size: bounds.size, scale: scale, thicken: false, background: f.background,
                                                padding: origin.x, cellHeight: m.ch)
        for (y, row) in f.cells.enumerated() {
            let top = origin.y + CGFloat(y) * m.ch
            if top > bounds.maxY { break }
            if !showsRow(at: top, height: m.ch, in: usable) { continue }
            scene.rows.append((top, layout.line(row)))
        }
        for img in session.engine.images() {
            let rect = CGRect(x: origin.x + CGFloat(img.col) * m.cw + img.offsetX / scale,
                              y: origin.y + CGFloat(img.row) * m.ch + img.offsetY / scale,
                              width: img.width / scale, height: img.height / scale)
            scene.images.append(.init(key: img.key, source: img.source, sourceRect: img.sourceRect, rect: rect, layer: img.layer))
        }
        if f.cursorVisible {
            let r = CGRect(x: origin.x + CGFloat(f.cursorX) * m.cw, y: origin.y + CGFloat(f.cursorY) * m.ch, width: m.cw, height: m.ch)
            cursorRect = r
            let c = TerminalColor(f.cursorColor ?? theme.cursor, alpha: isFirstResponder ? 0.7 : 0.35)
            scene.overlay.append(.init(rect: isFirstResponder ? r : CGRect(x: r.minX, y: r.maxY - 2, width: r.width, height: 2), color: c, copy: false))
        }
        return scene
    }

    /// Where the grid's top left goes: inside the padding, except that a
    /// preview whose rows down to the cursor (all of them, with the cursor
    /// hidden) don't fit shows them ending at its bottom.
    private func gridOrigin(usable: CGRect, rows: Int, cursor: Int?, cellHeight: CGFloat) -> CGPoint {
        var origin = CGPoint(x: usable.minX + padding, y: usable.minY + padding)
        let height = CGFloat(min(cursor.map { $0 + 1 } ?? rows, rows)) * cellHeight
        if preview, height + padding * 2 > usable.height { origin.y = usable.maxY - padding - height }
        return origin
    }

    /// Whether the row at `top` is drawn: any of it on screen, or for a
    /// preview, all of it inside the padding (a row cut by the edge ran into
    /// the rounded corners).
    private func showsRow(at top: CGFloat, height: CGFloat, in usable: CGRect) -> Bool {
        guard preview else { return top + height >= bounds.minY }
        return top >= usable.minY + padding - 0.5 && top + height <= usable.maxY - padding + 0.5
    }

    private func color(_ c: RGB, alpha: CGFloat = 1) -> UIColor {
        UIColor(red: CGFloat(c.r) / 255, green: CGFloat(c.g) / 255, blue: CGFloat(c.b) / 255, alpha: alpha)
    }

    override func draw(_ rect: CGRect) {
        guard let session else { return }
        let f = session.engine.frame()
        let theme = session.engine.theme
        color(f.background).setFill()
        UIRectFill(bounds)
        guard f.cols > 0 else { return }
        // Shrink the font so a wider pane (sized by the Mac) still fits.
        let usable = bounds.inset(by: safeAreaInsets)
        var size = baseSize
        let base = metrics(size: size)
        // Fit both dimensions so the prompt (usually the bottom row) stays visible.
        let needW = CGFloat(f.cols) * base.cw + padding * 2
        let needH = CGFloat(f.rows) * base.ch + padding * 2
        let scale = preview ? min(1, usable.width / needW) : min(1, usable.width / needW, usable.height / needH)
        if scale < 1 { size = max(preview ? 4 : 5, size * scale) }
        if let pinched = pinchedSize(cols: f.cols, rows: f.rows) { size = pinched }
        drawnSize = size
        let m = metrics(size: size)
        let origin = gridOrigin(usable: usable, rows: f.rows, cursor: f.cursorVisible ? f.cursorY : nil, cellHeight: m.ch)
        drawn = (origin, m.cw, m.ch)

        for (y, row) in f.cells.enumerated() {
            let top = origin.y + CGFloat(y) * m.ch
            if top > bounds.maxY { break }
            if !showsRow(at: top, height: m.ch, in: usable) { continue }
            for (x, c) in row.enumerated() {
                let bg = c.selected ? theme.selection : (c.inverse ? (c.fg ?? f.foreground) : c.bg)
                if let bg {
                    color(bg).setFill()
                    UIRectFill(CGRect(x: origin.x + CGFloat(x) * m.cw, y: top, width: m.cw * (c.wide ? 2 : 1), height: m.ch))
                }
            }
            for (x, c) in row.enumerated() where !c.text.isEmpty && !c.spacer && !c.invisible {
                let fg = c.inverse ? (c.bg ?? f.background) : (c.fg ?? f.foreground)
                var attrs: [NSAttributedString.Key: Any] = [.font: c.bold ? m.bold : m.font, .foregroundColor: color(fg, alpha: c.faint ? 0.6 : 1)]
                if c.underline { attrs[.underlineStyle] = NSUnderlineStyle.single.rawValue }
                (c.text as NSString).draw(at: CGPoint(x: origin.x + CGFloat(x) * m.cw, y: top + m.inset), withAttributes: attrs)
            }
        }
        if f.cursorVisible {
            let r = CGRect(x: origin.x + CGFloat(f.cursorX) * m.cw, y: origin.y + CGFloat(f.cursorY) * m.ch, width: m.cw, height: m.ch)
            cursorRect = r
            color(f.cursorColor ?? theme.cursor, alpha: isFirstResponder ? 0.7 : 0.35).setFill()
            UIRectFill(isFirstResponder ? r : CGRect(x: r.minX, y: r.maxY - 2, width: r.width, height: 2))
        }
    }

    // MARK: Keyboard

    var hasText: Bool { true }
    var autocorrectionType: UITextAutocorrectionType { get { .no } set {} }
    var autocapitalizationType: UITextAutocapitalizationType { get { .none } set {} }
    var smartQuotesType: UITextSmartQuotesType { get { .no } set {} }
    var smartDashesType: UITextSmartDashesType { get { .no } set {} }
    var spellCheckingType: UITextSpellCheckingType { get { .no } set {} }
    var keyboardType: UIKeyboardType { get { .asciiCapable } set {} }
    var smartInsertDeleteType: UITextSmartInsertDeleteType { get { .no } set {} }
    // For UITextInput (below): the composition in progress (IME, dictation).
    fileprivate var marked = ""
    var markedTextStyle: [NSAttributedString.Key: Any]?
    weak var inputDelegate: UITextInputDelegate?
    lazy var tokenizer: UITextInputTokenizer = UITextInputStringTokenizer(textInput: self)

    func insertText(_ text: String) {
        guard linkUp else { return }
        var t = text.replacingOccurrences(of: "\n", with: "\r")
        if ctrlLatched, let code = PhoneTerminalKeys.control(t) {
            t = String(decoding: code, as: UTF8.self)
            setLatched(.ctrl, false)
        }
        backToTyping()
        let meta = takeAlt()
        if meta { forgetTyped() } // Esc first: the line's moved on
        let d = Data(t.utf8)
        onInput?(meta ? PhoneTerminalKeys.meta(d) : d)
        if meta || t.contains("\r") || t.unicodeScalars.contains(where: { $0.value < 0x20 }) {
            forgetTyped() // a new line, or a control key: the line's someone else's now
        } else {
            typed.append(contentsOf: t)
            if typed.count > 400 { typed.removeFirst(typed.count - 400) }
        }
    }

    func deleteBackward() {
        guard linkUp else { return }
        if takeAlt() {
            // ⌥⌫: Esc and delete, a word back in a shell.
            forgetTyped()
            backToTyping()
            onInput?(PhoneTerminalKeys.meta(Data([0x7F])))
            return
        }
        if !typed.isEmpty { typed.removeLast() }
        backToTyping()
        onInput?(Data([0x7F]))
    }

    /// Forget what was typed (the cursor may have moved), and tell the
    /// keyboard its document changed.
    fileprivate func forgetTyped() {
        guard !typed.isEmpty || !marked.isEmpty else { return }
        inputDelegate?.textWillChange(self)
        typed = []
        marked = ""
        inputDelegate?.textDidChange(self)
    }

    private lazy var accessory: KeyAccessoryView = {
        let v = KeyAccessoryView()
        v.onKey = { [weak self] key in self?.accessoryKey(key) }
        v.onOffline = { [weak self] in self?.onReconnect?() }
        v.offline = offline
        return v
    }()

    override var inputAccessoryView: UIView? { accessory }

    private func setLatched(_ key: KeyAccessoryView.Key, _ on: Bool) {
        if key == .ctrl { ctrlLatched = on } else { altLatched = on }
        accessory.setLatched(key, on)
    }

    /// Whether ⌥ was latched for this key (it lets go once used).
    private func takeAlt() -> Bool {
        guard altLatched else { return false }
        setLatched(.alt, false)
        return true
    }

    private func accessoryKey(_ key: KeyAccessoryView.Key) {
        guard let engine = session?.engine else { return }
        if !linkUp, key != .hide { return }
        let mac: UInt16
        switch key {
        case .esc: mac = 0x35
        case .tab: mac = 0x30
        case .up: mac = 0x7E
        case .down: mac = 0x7D
        case .left: mac = 0x7B
        case .right: mac = 0x7C
        case .home: mac = 0x73
        case .end: mac = 0x77
        case .text(let t):
            // As if typed: ctrl and ⌥ apply.
            insertText(t)
            return
        case .backspace:
            deleteBackward()
            return
        case .hide:
            resignFirstResponder()
            return
        case .ctrl:
            setLatched(.ctrl, !ctrlLatched)
            return
        case .alt:
            setLatched(.alt, !altLatched)
            return
        }
        forgetTyped()
        // Home and End, as the arrows, follow the program's cursor key mode.
        guard let d = engine.encodeKey(macKeyCode: mac, mods: [], text: nil, unshifted: 0) else { return }
        backToTyping()
        onInput?(takeAlt() ? PhoneTerminalKeys.meta(d) : d)
    }
}

/// The keys a phone's keyboard lacks, above it, on two pages to swipe
/// between (dots under them say which, and switch too): esc, tab, a sticky
/// ctrl and ⌥, the arrows and delete; then symbols a shell wants, Home and
/// End. A button to put the keyboard away stays at the end of both.
final class KeyAccessoryView: UIInputView, UIScrollViewDelegate {
    enum Key: Hashable { case esc, tab, ctrl, alt, up, down, left, right, backspace, hide, home, end, text(String) }
    /// Held, these go again and again, as on a keyboard.
    static let repeating: Set<Key> = [.up, .down, .left, .right, .backspace]
    /// Each page's keys: a title (or a symbol's name) and what it says to VoiceOver.
    static let pages: [[(title: String, key: Key, label: String)]] = [
        [("esc", .esc, "Escape"), ("tab", .tab, "Tab"), ("ctrl", .ctrl, "Control"), ("⌥", .alt, "Option"),
         ("arrow.left", .left, "Left arrow"), ("arrow.down", .down, "Down arrow"), ("arrow.up", .up, "Up arrow"),
         ("arrow.right", .right, "Right arrow"), ("delete.left", .backspace, "Delete")],
        [("|", .text("|"), "Vertical bar"), ("~", .text("~"), "Tilde"), ("/", .text("/"), "Slash"), ("-", .text("-"), "Hyphen"),
         ("_", .text("_"), "Underscore"), ("\\", .text("\\"), "Backslash"), ("`", .text("`"), "Backtick"),
         ("arrow.left.to.line", .home, "Home"), ("arrow.right.to.line", .end, "End")],
    ]
    private static let spacing: CGFloat = 5

    private var repeater: KeyRepeater?
    private let haptic = UIImpactFeedbackGenerator(style: .light)
    var onKey: ((Key) -> Void)?
    /// The Offline pill tapped: try again now.
    var onOffline: (() -> Void)?
    private var latchButtons: [Key: UIButton] = [:]
    private let scroll = UIScrollView()
    private let dots = PageDots(count: KeyAccessoryView.pages.count)
    private let offlinePill = UIButton(configuration: .filled())

    /// The link's down: keys are blocked, and a pill over them says so.
    var offline = false {
        didSet {
            guard offline != oldValue else { return }
            scroll.isUserInteractionEnabled = !offline
            scroll.alpha = offline ? 0.35 : 1
            dots.isEnabled = !offline
            if offline { repeater = nil }
            offlinePill.configuration?.baseBackgroundColor = UIColor(PhoneTheme.current.accent)
            UIView.animate(withDuration: 0.2) { self.offlinePill.alpha = self.offline ? 1 : 0 }
            offlinePill.isUserInteractionEnabled = offline
            offlinePill.accessibilityElementsHidden = !offline
            if offline { UIAccessibility.post(notification: .layoutChanged, argument: offlinePill) }
        }
    }

    /// Shows a sticky key (ctrl, ⌥) held for the next key, or not.
    func setLatched(_ key: Key, _ on: Bool) {
        latchButtons[key]?.isSelected = on
    }

    init() {
        super.init(frame: CGRect(x: 0, y: 0, width: 320, height: 52), inputViewStyle: .keyboard)
        allowsSelfSizing = true

        scroll.isPagingEnabled = true
        scroll.showsHorizontalScrollIndicator = false
        scroll.alwaysBounceVertical = false
        scroll.clipsToBounds = true
        scroll.delegate = self
        scroll.translatesAutoresizingMaskIntoConstraints = false
        addSubview(scroll)

        var constraints: [NSLayoutConstraint] = []
        var previous: UIView?
        for (i, items) in Self.pages.enumerated() {
            let page = UIStackView()
            page.axis = .horizontal
            page.distribution = .fillEqually
            page.spacing = Self.spacing
            page.translatesAutoresizingMaskIntoConstraints = false
            page.accessibilityContainerType = .semanticGroup
            page.accessibilityLabel = i == 0 ? "Keys" : "Symbols"
            for item in items { page.addArrangedSubview(button(item.title, item.key, label: item.label)) }
            scroll.addSubview(page)
            constraints += [
                page.widthAnchor.constraint(equalTo: scroll.frameLayoutGuide.widthAnchor),
                page.heightAnchor.constraint(equalTo: scroll.frameLayoutGuide.heightAnchor),
                page.topAnchor.constraint(equalTo: scroll.contentLayoutGuide.topAnchor),
                page.bottomAnchor.constraint(equalTo: scroll.contentLayoutGuide.bottomAnchor),
                page.leadingAnchor.constraint(equalTo: previous?.trailingAnchor ?? scroll.contentLayoutGuide.leadingAnchor),
            ]
            previous = page
        }
        if let previous { constraints.append(previous.trailingAnchor.constraint(equalTo: scroll.contentLayoutGuide.trailingAnchor)) }

        // Hide stays put at the end, a key's width: one more slot after the page's.
        let hide = button("keyboard.chevron.compact.down", .hide, label: "Hide keyboard")
        hide.translatesAutoresizingMaskIntoConstraints = false
        addSubview(hide)

        dots.translatesAutoresizingMaskIntoConstraints = false
        dots.onSelect = { [weak self] page in self?.show(page: page) }
        addSubview(dots)
        setUpOfflinePill()

        let slots = CGFloat(Self.pages[0].count)
        constraints += [
            scroll.leadingAnchor.constraint(equalTo: layoutMarginsGuide.leadingAnchor),
            scroll.topAnchor.constraint(equalTo: topAnchor, constant: 6),
            scroll.heightAnchor.constraint(equalToConstant: 34),
            hide.leadingAnchor.constraint(equalTo: scroll.trailingAnchor, constant: Self.spacing),
            hide.trailingAnchor.constraint(equalTo: layoutMarginsGuide.trailingAnchor),
            hide.topAnchor.constraint(equalTo: scroll.topAnchor),
            hide.heightAnchor.constraint(equalTo: scroll.heightAnchor),
            hide.widthAnchor.constraint(equalTo: scroll.widthAnchor, multiplier: 1 / slots, constant: -Self.spacing * (slots - 1) / slots),
            dots.centerXAnchor.constraint(equalTo: scroll.centerXAnchor),
            dots.topAnchor.constraint(equalTo: scroll.bottomAnchor, constant: 1),
            dots.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -1),
            offlinePill.centerXAnchor.constraint(equalTo: centerXAnchor),
            offlinePill.centerYAnchor.constraint(equalTo: scroll.centerYAnchor),
        ]
        NSLayoutConstraint.activate(constraints)
    }

    private func button(_ title: String, _ key: Key, label: String) -> UIButton {
        let b = UIButton(configuration: .gray())
        // Narrow insets and no wrapping, so "esc" stays on one line.
        b.configuration?.contentInsets = NSDirectionalEdgeInsets(top: 6, leading: 0, bottom: 6, trailing: 0)
        b.configuration?.titleLineBreakMode = .byClipping
        if UIImage(systemName: title) != nil, title.contains(".") {
            b.setImage(UIImage(systemName: title), for: .normal)
        } else {
            let font: UIFont = if case .text = key { .monospacedSystemFont(ofSize: 17, weight: .regular) } else { .systemFont(ofSize: 15) }
            b.configuration?.attributedTitle = AttributedString(title, attributes: AttributeContainer([.font: font]))
        }
        b.accessibilityLabel = label
        b.configurationUpdateHandler = { btn in
            var c = btn.configuration
            c?.baseBackgroundColor = btn.isSelected ? .tintColor : nil
            c?.baseForegroundColor = btn.isSelected ? .white : .label
            btn.configuration = c
        }
        if key == .ctrl || key == .alt {
            latchButtons[key] = b
            b.accessibilityTraits.insert(.button)
        }
        if Self.repeating.contains(key) {
            // Down at once, and again while held.
            b.addAction(UIAction { [weak self] _ in
                guard let self else { return }
                self.haptic.prepare()
                self.repeater = KeyRepeater { [weak self] in
                    self?.onKey?(key)
                    // A light tick each time, as the keyboard's own keys give.
                    self?.haptic.impactOccurred(intensity: 0.55)
                }
            }, for: .touchDown)
            b.addAction(UIAction { [weak self] _ in self?.repeater = nil }, for: [.touchUpInside, .touchUpOutside, .touchCancel, .touchDragExit])
        } else {
            b.addAction(UIAction { [weak self] _ in self?.onKey?(key) }, for: .touchUpInside)
        }
        return b
    }

    private func show(page: Int) {
        let x = CGFloat(page) * scroll.bounds.width
        scroll.setContentOffset(CGPoint(x: x, y: 0), animated: !UIAccessibility.isReduceMotionEnabled)
        dots.current = page
        haptic.impactOccurred(intensity: 0.4)
        UIAccessibility.post(notification: .layoutChanged, argument: nil)
    }

    func scrollViewDidScroll(_ scrollView: UIScrollView) {
        // A swipe away from a held key lets go of it.
        if scrollView.isDragging { repeater = nil }
        guard scrollView.bounds.width > 0 else { return }
        dots.current = Int((scrollView.contentOffset.x / scrollView.bounds.width).rounded())
    }

    override func layoutSubviews() {
        let page = dots.current
        super.layoutSubviews()
        // Rotating: stay on the page.
        let x = CGFloat(page) * scroll.bounds.width
        if !scroll.isDragging, !scroll.isDecelerating, scroll.contentOffset.x != x { scroll.contentOffset.x = x }
    }

    /// "Offline", in the connection bar's colour, over the keys: tapping it
    /// tries again now, as the bar's Try Again does.
    private func setUpOfflinePill() {
        var c = UIButton.Configuration.filled()
        c.cornerStyle = .capsule
        c.baseForegroundColor = .white
        c.baseBackgroundColor = UIColor(PhoneTheme.current.accent)
        c.contentInsets = NSDirectionalEdgeInsets(top: 5, leading: 14, bottom: 5, trailing: 14)
        c.attributedTitle = AttributedString("Offline", attributes: AttributeContainer([.font: UIFont.systemFont(ofSize: 14, weight: .semibold)]))
        offlinePill.configuration = c
        offlinePill.translatesAutoresizingMaskIntoConstraints = false
        offlinePill.alpha = 0
        offlinePill.isUserInteractionEnabled = false
        offlinePill.accessibilityElementsHidden = true
        offlinePill.accessibilityHint = "Connects again now"
        offlinePill.addAction(UIAction { [weak self] _ in
            self?.haptic.impactOccurred()
            self?.onOffline?()
        }, for: .touchUpInside)
        addSubview(offlinePill)
    }

    required init?(coder: NSCoder) { fatalError() }
}

/// The key bar's page dots: which page shows, and tapping switches to the
/// other. To VoiceOver, one control that's adjusted to change page.
final class PageDots: UIControl {
    let count: Int
    var onSelect: ((Int) -> Void)?
    var current = 0 {
        didSet {
            guard current != oldValue else { return }
            setNeedsDisplay()
            accessibilityValue = value
        }
    }
    private static let size: CGFloat = 5
    private static let gap: CGFloat = 6

    init(count: Int) {
        self.count = count
        super.init(frame: .zero)
        isOpaque = false
        contentMode = .redraw
        isAccessibilityElement = true
        accessibilityLabel = "Key bar page"
        accessibilityTraits = .adjustable
        accessibilityValue = value
        addAction(UIAction { [weak self] _ in
            guard let self else { return }
            self.onSelect?((self.current + 1) % self.count)
        }, for: .touchUpInside)
    }

    required init?(coder: NSCoder) { fatalError() }

    private var value: String { current == 0 ? "Keys" : "Symbols" }

    override var intrinsicContentSize: CGSize {
        // Taller and wider than it draws, to be easy to tap.
        CGSize(width: CGFloat(count) * (Self.size + Self.gap) + 40, height: Self.size + 6)
    }

    override func draw(_ rect: CGRect) {
        let width = CGFloat(count) * Self.size + CGFloat(count - 1) * Self.gap
        var x = (bounds.width - width) / 2
        let y = (bounds.height - Self.size) / 2
        for i in 0..<count {
            (i == current ? UIColor.label : UIColor.tertiaryLabel).setFill()
            UIBezierPath(ovalIn: CGRect(x: x, y: y, width: Self.size, height: Self.size)).fill()
            x += Self.size + Self.gap
        }
    }

    override func accessibilityIncrement() { if current < count - 1 { onSelect?(current + 1) } }
    override func accessibilityDecrement() { if current > 0 { onSelect?(current - 1) } }
}

// MARK: Hardware keyboard

extension TerminalUIView {
    override func pressesBegan(_ presses: Set<UIPress>, with event: UIPressesEvent?) {
        // Offline: what's typed goes on to insertText, which drops it.
        guard linkUp else { return super.pressesBegan(presses, with: event) }
        var handled = false
        for press in presses {
            guard let key = press.key, let engine = session?.engine else { continue }
            let mac = PhoneTerminalKeys.macKeyCode(hidUsage: key.keyCode.rawValue)
            var mods: KeyMods = []
            if key.modifierFlags.contains(.shift) { mods.insert(.shift) }
            if key.modifierFlags.contains(.control) { mods.insert(.ctrl) }
            if key.modifierFlags.contains(.alternate) { mods.insert(.alt) }
            if let mac {
                // Backspace with a modifier deletes more than a character (⌥: a word).
                let backspace = mac == 0x33 && mods.isEmpty
                if !backspace { forgetTyped() }
                if let d = engine.encodeKey(macKeyCode: mac, mods: mods, text: nil, unshifted: 0) {
                    backToTyping()
                    if PhoneTerminalKeys.repeats(macKeyCode: mac) {
                        // UIKit doesn't repeat keys an app takes itself: held, these go
                        // again until let go. Each backspace takes a character off
                        // what was typed, so dictation's revisions still line up.
                        hardwareRepeats[key.keyCode] = KeyRepeater { [weak self] in
                            guard let self else { return }
                            if backspace, !self.typed.isEmpty { self.typed.removeLast() }
                            self.onInput?(d)
                        }
                    } else {
                        onInput?(d)
                    }
                }
                handled = true
            } else if key.modifierFlags.contains(.control),
                      let d = PhoneTerminalKeys.control(characters: key.characters, ignoringModifiers: key.charactersIgnoringModifiers,
                                                        shift: key.modifierFlags.contains(.shift)) {
                forgetTyped()
                backToTyping()
                onInput?(d)
                handled = true
            } else if key.modifierFlags.contains(.alternate), key.modifierFlags.isDisjoint(with: [.command, .control]),
                      let d = PhoneTerminalKeys.optionLetter(characters: key.characters, ignoringModifiers: key.charactersIgnoringModifiers,
                                                             shift: key.modifierFlags.contains(.shift)) {
                // ⌥ and a letter: meta, as a Mac terminal with ⌥ as Esc+ sends it.
                forgetTyped()
                backToTyping()
                onInput?(d)
                handled = true
            }
        }
        if !handled { super.pressesBegan(presses, with: event) }
    }

    override func pressesEnded(_ presses: Set<UIPress>, with event: UIPressesEvent?) {
        for p in presses { if let k = p.key { hardwareRepeats[k.keyCode] = nil } }
        super.pressesEnded(presses, with: event)
    }

    override func pressesCancelled(_ presses: Set<UIPress>, with event: UIPressesEvent?) {
        for p in presses { if let k = p.key { hardwareRepeats[k.keyCode] = nil } }
        super.pressesCancelled(presses, with: event)
    }
}

/// The font size while pinching a terminal ("14 pt"), in a capsule over it.
final class SizeBubbleView: UIView {
    private let label = UILabel()

    var text: String? {
        get { label.text }
        set { label.text = newValue }
    }

    init() {
        super.init(frame: .zero)
        alpha = 0
        isUserInteractionEnabled = false
        let blur = UIVisualEffectView(effect: UIBlurEffect(style: .systemMaterial))
        blur.translatesAutoresizingMaskIntoConstraints = false
        blur.layer.cornerCurve = .continuous
        blur.clipsToBounds = true
        addSubview(blur)
        label.font = .monospacedDigitSystemFont(ofSize: 15, weight: .semibold)
        label.textColor = .label
        label.translatesAutoresizingMaskIntoConstraints = false
        blur.contentView.addSubview(label)
        NSLayoutConstraint.activate([
            blur.leadingAnchor.constraint(equalTo: leadingAnchor),
            blur.trailingAnchor.constraint(equalTo: trailingAnchor),
            blur.topAnchor.constraint(equalTo: topAnchor),
            blur.bottomAnchor.constraint(equalTo: bottomAnchor),
            label.leadingAnchor.constraint(equalTo: blur.contentView.leadingAnchor, constant: 14),
            label.trailingAnchor.constraint(equalTo: blur.contentView.trailingAnchor, constant: -14),
            label.topAnchor.constraint(equalTo: blur.contentView.topAnchor, constant: 7),
            label.bottomAnchor.constraint(equalTo: blur.contentView.bottomAnchor, constant: -7),
        ])
        isAccessibilityElement = true
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        subviews.first?.layer.cornerRadius = bounds.height / 2
    }

    required init?(coder: NSCoder) { fatalError() }
}

/// A key held down: fire once now, then after a pause again and again, as a
/// keyboard repeats, until released (dropped).
final class KeyRepeater {
    private var timer: Timer?

    init(_ fire: @escaping () -> Void) {
        fire()
        timer = Timer.scheduledTimer(withTimeInterval: 0.4, repeats: false) { [weak self] _ in
            self?.timer = Timer.scheduledTimer(withTimeInterval: 0.06, repeats: true) { _ in fire() }
        }
    }

    deinit { timer?.invalidate() }
}

// MARK: UITextInput

// The software keyboard repeats its delete key (and offers dictation and
// IME) only for views that are UITextInput, not just UIKeyInput. So the
// terminal is one, over a stand-in document that never changes: a run of
// underscores with the caret at its end (never spaces, or two spaces
// would trigger the full-stop shortcut). The keyboard deletes from it as
// from any text, and each delete goes to the terminal as a backspace.

final class StandInPosition: UITextPosition {
    let i: Int
    init(_ i: Int) { self.i = i }
}

final class StandInRange: UITextRange {
    let a: Int, b: Int
    init(_ a: Int, _ b: Int) { (self.a, self.b) = (min(a, b), max(a, b)) }
    override var start: UITextPosition { StandInPosition(a) }
    override var end: UITextPosition { StandInPosition(b) }
    override var isEmpty: Bool { a == b }
}

extension TerminalUIView {
    private static let standIn = String(repeating: "_", count: 64)
    private var docLength: Int { Self.standIn.count + typed.count + marked.count }
    private var doc: [Character] { Array(Self.standIn) + typed + Array(marked) }
    private func idx(_ p: UITextPosition) -> Int { (p as? StandInPosition)?.i ?? docLength }

    var selectedTextRange: UITextRange? {
        get { StandInRange(docLength, docLength) }
        set {}
    }

    var markedTextRange: UITextRange? {
        marked.isEmpty ? nil : StandInRange(Self.standIn.count + typed.count, docLength)
    }

    var beginningOfDocument: UITextPosition { StandInPosition(0) }
    var endOfDocument: UITextPosition { StandInPosition(docLength) }

    func text(in range: UITextRange) -> String? {
        guard let r = range as? StandInRange else { return nil }
        let d = doc
        let a = max(0, min(r.a, d.count)), b = max(a, min(r.b, d.count))
        return String(d[a..<b])
    }

    /// The keyboard replacing text (dictation revising what it typed, or a
    /// word deleted at once while delete repeats): back to where the range
    /// starts, then the new text and what came after the range, typed again.
    func replace(_ range: UITextRange, withText text: String) {
        guard linkUp, let r = range as? StandInRange else { return }
        let base = Self.standIn.count
        let end = base + typed.count
        let a = min(max(r.a, 0), end), b = min(max(r.b, a), end)
        let tail = b > base ? Array(typed[(b - base)...]) : typed
        let back = end - a
        if back > 0 { onInput?(Data(repeating: 0x7F, count: back)) }
        typed = a > base ? Array(typed[..<(a - base)]) : []
        let again = text + String(tail)
        if !again.isEmpty { insertText(again) }
    }

    func setMarkedText(_ markedText: String?, selectedRange: NSRange) {
        marked = markedText ?? ""
    }

    func unmarkText() {
        let t = marked
        marked = ""
        if !t.isEmpty { insertText(t) }
    }

    func textRange(from fromPosition: UITextPosition, to toPosition: UITextPosition) -> UITextRange? {
        StandInRange(idx(fromPosition), idx(toPosition))
    }

    func position(from position: UITextPosition, offset: Int) -> UITextPosition? {
        let i = idx(position) + offset
        return (0...docLength).contains(i) ? StandInPosition(i) : nil
    }

    func position(from position: UITextPosition, in direction: UITextLayoutDirection, offset: Int) -> UITextPosition? {
        switch direction {
        case .left, .up: self.position(from: position, offset: -offset)
        default: self.position(from: position, offset: offset)
        }
    }

    func compare(_ position: UITextPosition, to other: UITextPosition) -> ComparisonResult {
        let a = idx(position), b = idx(other)
        return a < b ? .orderedAscending : a > b ? .orderedDescending : .orderedSame
    }

    func offset(from: UITextPosition, to toPosition: UITextPosition) -> Int { idx(toPosition) - idx(from) }

    func position(within range: UITextRange, farthestIn direction: UITextLayoutDirection) -> UITextPosition? {
        guard let r = range as? StandInRange else { return nil }
        return StandInPosition(direction == .left || direction == .up ? r.a : r.b)
    }

    func characterRange(byExtending position: UITextPosition, in direction: UITextLayoutDirection) -> UITextRange? {
        let i = idx(position)
        return direction == .left || direction == .up ? StandInRange(max(0, i - 1), i) : StandInRange(i, min(docLength, i + 1))
    }

    func baseWritingDirection(for position: UITextPosition, in direction: UITextStorageDirection) -> NSWritingDirection { .leftToRight }
    func setBaseWritingDirection(_ writingDirection: NSWritingDirection, for range: UITextRange) {}

    /// Where the keyboard puts things near the caret: the terminal's cursor.
    func caretRect(for position: UITextPosition) -> CGRect { cursorRect }
    func firstRect(for range: UITextRange) -> CGRect { cursorRect }
    func selectionRects(for range: UITextRange) -> [UITextSelectionRect] { [] }
    func closestPosition(to point: CGPoint) -> UITextPosition? { endOfDocument }
    func closestPosition(to point: CGPoint, within range: UITextRange) -> UITextPosition? { range.end }
    func characterRange(at point: CGPoint) -> UITextRange? { nil }
}

/// One of a terminal selection's two handles, as a text view's: a line
/// the height of a row at the selection's edge, with a knob above it (the
/// start) or below it (the end). Its frame is bigger than it looks, so
/// it's easy to catch with a finger.
final class SelectionHandleView: UIView {
    let edge: SelectionEdge
    /// The line it draws, in its superview's coordinates.
    private(set) var caret = CGRect.zero
    var color: UIColor = .label {
        didSet { if color != oldValue { stem.fillColor = color.cgColor; knob.fillColor = color.cgColor } }
    }
    private let stem = CAShapeLayer()
    private let knob = CAShapeLayer()
    private static let reach: CGFloat = 22
    private static let knobRadius: CGFloat = 5.5

    init(edge: SelectionEdge) {
        self.edge = edge
        super.init(frame: .zero)
        layer.addSublayer(stem)
        layer.addSublayer(knob)
        isAccessibilityElement = true
        accessibilityLabel = edge == .start ? "Selection start" : "Selection end"
    }

    required init?(coder: NSCoder) { fatalError() }

    func place(caret c: CGRect, shown: Bool) {
        isHidden = !shown
        guard shown, c != caret || stem.path == nil else { return }
        caret = c
        let r = Self.reach
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        frame = CGRect(x: c.minX - r, y: c.minY - r, width: r * 2, height: c.height + r * 2)
        stem.path = UIBezierPath(rect: CGRect(x: r - 1, y: r, width: 2, height: c.height)).cgPath
        let k = Self.knobRadius
        let cy = edge == .start ? r - k + 1 : r + c.height + k - 1
        knob.path = UIBezierPath(ovalIn: CGRect(x: r - k, y: cy - k, width: k * 2, height: k * 2)).cgPath
        stem.fillColor = color.cgColor
        knob.fillColor = color.cgColor
        CATransaction.commit()
    }

    /// Only its own drag: not the terminal's scrolling, nor the pager's swipe.
    override func gestureRecognizerShouldBegin(_ g: UIGestureRecognizer) -> Bool {
        g.view === self
    }
}
