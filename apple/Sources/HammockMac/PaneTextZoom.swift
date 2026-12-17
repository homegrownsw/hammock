import HammockKit

/// What View ▸ Bigger, Smaller and Actual Size change: the focused pane's
/// kind's text size. Terminals share one zoom (TerminalFont); the agent view
/// and editors (with diffs, files and logs) their size settings
/// (PaneTextSize). A browser page zooms itself, as the keys reach it first;
/// a simulator has no text to size.
enum PaneTextZoom: Equatable {
    case terminal, agentView, editor, none

    @MainActor static func of(_ paneID: String?, model: AppModel) -> PaneTextZoom {
        guard let paneID, let p = model.panes[paneID] else { return .terminal }
        switch p.kind {
        case .browser, .simulator: return .none
        case .editor, .diff, .files: return .editor
        default: break
        }
        if p.isLog { return LogUI.shared.showsRaw(paneID) ? .terminal : .editor }
        return model.supportsAgentView(p) && AgentModes.shared.showsAgent(paneID) ? .agentView : .terminal
    }

    /// The configured terminal size, which editors follow until they have their own.
    @MainActor static var terminalSize: Double { AppConfig.shared.fontSize ?? 13 }

    /// Bigger (1), Smaller (-1) or Actual Size (0).
    @MainActor func zoom(by delta: Double) {
        switch self {
        case .terminal: TerminalFont.zoom(by: delta)
        case .agentView: PaneTextSize.zoomAgent(by: delta)
        case .editor: PaneTextSize.zoomEditor(by: delta, terminal: Self.terminalSize)
        case .none: break
        }
    }
}
