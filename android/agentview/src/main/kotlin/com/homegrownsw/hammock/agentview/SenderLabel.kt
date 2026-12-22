package com.homegrownsw.hammock.agentview

import com.homegrownsw.hammock.client.AgentCatalog
import com.homegrownsw.hammock.client.Workspace
import hammock.v1.Hammock.AgentSender

/**
 * Who a message another agent sent is shown as from: what its pane is called
 * now, or was when it sent it if it has closed since, and the agent in it
 * ("": not known, or gone).
 */
internal data class SenderLabel(val name: String, val harness: String) {
    companion object {
        fun of(from: AgentSender, w: Workspace): SenderLabel {
            val pane = w.panes[from.paneId]
            val tab = pane?.let { w.tabs[it.tabId] }
            val harness = pane?.takeIf { it.hasAgent() }?.agent?.harness ?: ""
            val name = listOfNotNull(pane?.name, tab?.name, tab?.autoName, from.name).firstOrNull { it.isNotEmpty() }
                ?: if (harness.isEmpty()) "another agent" else AgentCatalog.shortName(harness, w.kinds)
            return SenderLabel(name, harness)
        }
    }
}
