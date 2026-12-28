package com.homegrownsw.hammock.client

import hammock.v1.Hammock.Agent
import hammock.v1.Hammock.AgentKind
import hammock.v1.Hammock.Pane
import kotlin.test.Test
import kotlin.test.assertFalse
import kotlin.test.assertTrue

class AgentViewOfferedTest {
    private val kinds = listOf(AgentKind.newBuilder().setId("claude").setAgentView(true).build())
    private fun pane(agent: Agent.Builder) = Pane.newBuilder().setAgent(agent).build()

    @Test fun notDuringFirstRunSetup() {
        assertTrue(AgentCatalog.hasAgentView(pane(Agent.newBuilder().setHarness("claude")), kinds))
        assertFalse(AgentCatalog.hasAgentView(pane(Agent.newBuilder().setHarness("claude").setSettingUp(true)), kinds))
        assertFalse(AgentCatalog.hasAgentView(Pane.getDefaultInstance(), kinds))
    }
}
