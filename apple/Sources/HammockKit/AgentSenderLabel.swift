import Foundation

/// Who a message another agent sent is shown as from: what its pane is
/// called now, or was when it sent it if it has closed since, and the agent
/// in it ("": not known, or gone).
struct AgentSenderLabel: Equatable {
    var name: String
    var harness = ""

    @MainActor init(_ from: Hammock_V1_AgentSender, in model: AppModel?) {
        let pane = model?.panes[from.paneID]
        let tab = pane.flatMap { model?.tabs[$0.tabID] }
        if let pane, pane.hasAgent { harness = pane.agent.harness }
        name = [pane?.name, tab?.name, tab?.autoName, from.name].lazy.compactMap { $0 }.first { !$0.isEmpty }
            ?? (harness.isEmpty ? "another agent" : AgentCatalog.shortName(of: harness))
    }
}
