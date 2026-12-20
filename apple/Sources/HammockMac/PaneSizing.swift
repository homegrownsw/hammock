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
    /// What pane id wants along a split running side by side (horizontal)
    /// or stacked, cross long the other way.
    static func intent(_ model: AppModel, _ id: String, horizontal: Bool, cross: CGFloat) -> PaneSizeIntent {
        SplitSizing.intent(wants(model, id), horizontal: horizontal, cross: cross,
                           cell: SplitSizing.cell(textSize: CGFloat(PaneTextZoom.terminalSize)))
    }

    private static func wants(_ model: AppModel, _ id: String) -> PaneWants {
        guard let p = model.panes[id] else { return .terminal }
        switch p.kind {
        case .simulator: return .device(SimulatorShapes.shared.shape(id) ?? SimulatorShapes.guess(p))
        case .browser: return .page
        case .diff: return .diff
        case .files: return .files
        case .editor: return .text
        default:
            if p.isLog, !LogUI.shared.showsRaw(id) { return .text }
            if model.supportsAgentView(p), AgentModes.shared.showsAgent(id) { return .agentView }
            return .terminal
        }
    }
}

/// Each simulator pane's device as it draws it (its screen, frame and side
/// buttons, in points), told by its view, for PaneSizing.
@MainActor
@Observable
final class SimulatorShapes {
    static let shared = SimulatorShapes()
    /// The margin a simulator pane keeps around its device, each side.
    static let margin = SplitSizing.deviceMargin
    private var shapes: [String: CGSize] = [:]

    func shape(_ id: String) -> CGSize? { shapes[id] }

    func set(_ id: String, _ size: CGSize) {
        guard shapes[id] != size else { return }
        shapes[id] = size
    }

    /// Before its view has said: an iPhone, or a TV.
    static func guess(_ p: Pane) -> CGSize { SplitSizing.deviceShape(platform: p.devicePlatform) }
}
