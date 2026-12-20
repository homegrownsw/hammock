import AppKit
import HammockKit
import Observation

/// What each kind of pane wants along a split on the Mac (SplitSizing):
/// a simulator its screen's width at the pane's height and no more, a files
/// pane a sidebar's, a diff two files' side by side, a page a narrow
/// site's. Terminals and the agent view want nothing of their own: they take
/// what the others leave, down to a usable width, and give room up first.
@MainActor
enum PaneSizing {
    /// How many points across a column of terminal text is, and a row high.
    private static var cell: CGSize {
        let size = CGFloat(PaneTextZoom.terminalSize)
        return CGSize(width: (size * 0.6).rounded(), height: (size * 1.25).rounded())
    }

    /// A pane's header, over terminals, editors, simulators and the rest.
    private static let header: CGFloat = 28

    /// The order panes give room up in, short of it.
    private enum Yields: Int {
        case agentView, terminal, text, page, files, device
    }

    /// What pane id wants along a split running side by side (horizontal)
    /// or stacked, cross long the other way.
    static func intent(_ model: AppModel, _ id: String, horizontal: Bool, cross: CGFloat) -> PaneSizeIntent {
        let c = cell
        func cols(_ min: CGFloat, _ want: CGFloat, grows: Bool = true, _ y: Yields) -> PaneSizeIntent {
            PaneSizeIntent(min: min * c.width, want: want * c.width, grows: grows, yields: y.rawValue)
        }
        func rows(_ min: CGFloat, _ want: CGFloat, _ y: Yields) -> PaneSizeIntent {
            PaneSizeIntent(min: min * c.height + header, want: want * c.height + header, grows: true, yields: y.rawValue)
        }
        guard let p = model.panes[id] else { return horizontal ? cols(40, 40, .terminal) : rows(8, 8, .terminal) }
        switch p.kind {
        case .simulator:
            return device(id, p, horizontal: horizontal, cross: cross)
        case .browser:
            return horizontal ? PaneSizeIntent(min: 375, want: 640, grows: true, yields: Yields.page.rawValue)
                : PaneSizeIntent(min: 300, want: 600, grows: true, yields: Yields.page.rawValue)
        case .diff:
            return horizontal ? cols(100, 160, .page) : rows(12, 24, .page)
        case .files:
            return horizontal ? cols(20, 32, grows: false, .files) : rows(6, 12, .files)
        case .editor:
            return horizontal ? cols(50, 80, .text) : rows(8, 16, .text)
        default:
            if p.isLog, !LogUI.shared.showsRaw(id) { return horizontal ? cols(50, 80, .text) : rows(8, 16, .text) }
            if model.supportsAgentView(p), AgentModes.shared.showsAgent(id) {
                return horizontal ? cols(32, 32, .agentView) : rows(8, 8, .agentView)
            }
            return horizontal ? cols(40, 40, .terminal) : rows(8, 8, .terminal)
        }
    }

    /// A simulator or device: its screen, framed, fitted to the pane's other
    /// side, and no more (past that it's only margins).
    private static func device(_ id: String, _ p: Pane, horizontal: Bool, cross: CGFloat) -> PaneSizeIntent {
        let shape = SimulatorShapes.shared.shape(id) ?? SimulatorShapes.guess(p)
        let margin = SimulatorShapes.margin * 2
        let y = Yields.device.rawValue
        guard shape.width > 0, shape.height > 0 else { return PaneSizeIntent(min: 160, want: 400, grows: false, yields: y) }
        if horizontal {
            let fit = max(cross - header - margin, 0) / shape.height * shape.width + margin
            return PaneSizeIntent(min: 160, want: max(fit, 240), grows: false, yields: y, max: max(fit, 240))
        }
        let fit = max(cross - margin, 0) / shape.width * shape.height + margin + header
        return PaneSizeIntent(min: 160, want: max(fit, 240), grows: false, yields: y, max: max(fit, 240))
    }
}

/// Each simulator pane's device as it draws it (its screen, frame and side
/// buttons, in points), told by its view, for PaneSizing.
@MainActor
@Observable
final class SimulatorShapes {
    static let shared = SimulatorShapes()
    /// The margin a simulator pane keeps around its device, each side.
    static let margin: CGFloat = 16
    private var shapes: [String: CGSize] = [:]

    func shape(_ id: String) -> CGSize? { shapes[id] }

    func set(_ id: String, _ size: CGSize) {
        guard shapes[id] != size else { return }
        shapes[id] = size
    }

    /// Before its view has said: an iPhone, or a TV.
    static func guess(_ p: Pane) -> CGSize {
        p.devicePlatform.hasSuffix("TV") ? CGSize(width: 1964, height: 1124) : CGSize(width: 450, height: 902)
    }
}
