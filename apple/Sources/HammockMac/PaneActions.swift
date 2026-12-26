import AppKit
import HammockKit

/// Pane actions the menu bar, the palette and the pane menus share, each
/// for whatever pane it's given (the focused one, or the one right-clicked).
@MainActor
enum PaneActions {
    // MARK: Copy Path, Reveal in Finder

    /// The pane's paths (Pane.paths): a terminal's folder, an editor's file,
    /// a files pane's selection or folder, a diff's repository.
    static func paths(_ model: AppModel, _ paneID: String?) -> [String] {
        paneID.flatMap { model.panes[$0] }?.paths ?? []
    }

    static func canCopyPath(_ model: AppModel, _ paneID: String?) -> Bool { !paths(model, paneID).isEmpty }

    static func copyPath(_ model: AppModel, _ paneID: String?) {
        let p = paths(model, paneID)
        guard !p.isEmpty else { return }
        copy(p.joined(separator: "\n"))
    }

    static func copy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }

    /// A terminal showing its screen (not its agent view, nor a log's list).
    static func canCopyScreen(_ model: AppModel, _ paneID: String?) -> Bool {
        guard let paneID, let p = model.panes[paneID], p.kind == .terminal, model.hasScreen(paneID) else { return false }
        if p.isLog { return LogUI.shared.showsRaw(paneID) }
        return !(model.supportsAgentView(p) && AgentModes.shared.showsAgent(paneID))
    }

    static func copyScreen(_ model: AppModel, _ paneID: String?) {
        guard let paneID, let text = model.screenText(paneID) else { return }
        copy(text)
    }

    /// Only for files on this Mac, not a guest's or a linked computer's.
    static func canReveal(_ model: AppModel, _ paneID: String?) -> Bool {
        guard let paneID, !paths(model, paneID).isEmpty else { return false }
        return FilesUI.isLocal(model, paneID)
    }

    static func reveal(_ model: AppModel, _ paneID: String?) {
        guard canReveal(model, paneID) else { return }
        NSWorkspace.shared.activateFileViewerSelecting(paths(model, paneID).map { URL(fileURLWithPath: $0) })
    }

    // MARK: Scrolling a terminal

    /// A terminal showing its screen (not its agent view, nor a log's list).
    static func canScroll(_ model: AppModel, _ paneID: String?) -> Bool {
        guard let paneID, let p = model.panes[paneID], p.kind == .terminal, model.hasScreen(paneID) else { return false }
        if p.isLog { return LogUI.shared.showsRaw(paneID) }
        return !(model.supportsAgentView(p) && AgentModes.shared.showsAgent(paneID))
    }

    static func scroll(_ paneID: String?, to place: TerminalNSView.ScrollTo) {
        paneID.flatMap(TerminalDrivers.shown)?.scroll(to: place)
    }

    // MARK: Agents

    /// An agent running in it, to send Esc to.
    static func canInterrupt(_ model: AppModel, _ paneID: String?) -> Bool {
        guard let p = paneID.flatMap({ model.panes[$0] }) else { return false }
        return p.hasAgent && !p.exited && !p.asleep
    }

    /// Esc, as the agent's own key to stop what it's doing.
    static func interrupt(_ model: AppModel, _ paneID: String?) {
        guard let paneID, canInterrupt(model, paneID) else { return }
        model.send(paneID, Data([0x1B]))
    }

    /// The agent its session continues in by default (Claude Code's in
    /// Codex, any other's in Claude Code), if it can.
    static func otherAgent(_ model: AppModel, _ paneID: String?) -> String? {
        guard let p = paneID.flatMap({ model.panes[$0] }), p.hasAgent, AgentCatalog.canSwitch(p.agent.harness),
              let other = AgentCatalog.other(of: p.agent.harness), other != p.agent.harness else { return nil }
        return other
    }

    static func continueInOtherAgentTitle(_ model: AppModel, _ paneID: String?) -> String {
        otherAgent(model, paneID).map { "Continue in \(AgentCatalog.shortName(of: $0))" } ?? "Continue in Other Agent"
    }

    static func continueInOtherAgent(_ model: AppModel, _ paneID: String?) {
        guard let paneID, let other = otherAgent(model, paneID) else { return }
        model.switchAgent(paneID, to: other)
    }

    // MARK: Taking a pane over from agents

    /// A browser or simulator on this Mac (AgentPresenceOverlay's badge has the same).
    static func canHold(_ model: AppModel, _ paneID: String?) -> Bool {
        guard let paneID, let p = model.panes[paneID] else { return false }
        return (p.kind == .browser || p.kind == .simulator) && model.group(ofPane: paneID)?.isRemote != true
    }

    static func holdTitle(_ model: AppModel, _ paneID: String?) -> String {
        paneID.flatMap { model.panes[$0] }?.agentHeld == true ? "Hand Back to Agents" : "Take Over from Agents"
    }

    static func toggleHold(_ model: AppModel, _ paneID: String?) {
        guard let paneID, canHold(model, paneID), let p = model.panes[paneID] else { return }
        model.holdPane(paneID, !p.agentHeld)
    }

    // MARK: Design notes

    static func hasNotes(_ model: AppModel, _ paneID: String?) -> Bool {
        guard let paneID else { return false }
        return model.canPin(paneID) && !model.pins(paneID).isEmpty
    }
}
