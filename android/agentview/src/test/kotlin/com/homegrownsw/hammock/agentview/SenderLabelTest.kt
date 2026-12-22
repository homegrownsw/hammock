package com.homegrownsw.hammock.agentview

import com.homegrownsw.hammock.client.Workspace
import hammock.v1.Hammock.Agent
import hammock.v1.Hammock.AgentSender
import hammock.v1.Hammock.Pane
import hammock.v1.Hammock.Tab
import org.junit.Test
import kotlin.test.assertEquals

class SenderLabelTest {
    private fun from(name: String) = AgentSender.newBuilder().setPaneId("p2").setName(name).build()

    private fun open(pane: String = "", tab: String = "", auto: String = "") = Workspace(
        tabs = mapOf("t1" to Tab.newBuilder().setId("t1").setName(tab).setAutoName(auto).build()),
        panes = mapOf("p2" to Pane.newBuilder().setId("p2").setTabId("t1").setName(pane).setAgent(Agent.newBuilder().setHarness("claude")).build()),
    )

    @Test
    fun goesByWhatThePaneIsCalledNow() {
        assertEquals(SenderLabel("Rescue", "claude"), SenderLabel.of(from("Old"), open(pane = "Rescue", tab = "Work")))
        assertEquals("Work", SenderLabel.of(from("Old"), open(tab = "Work", auto = "Fix the build")).name)
        assertEquals("Fix the build", SenderLabel.of(from("Old"), open(auto = "Fix the build")).name)
        assertEquals("Old", SenderLabel.of(from("Old"), open()).name)
        assertEquals("Claude", SenderLabel.of(from(""), open()).name)
    }

    @Test
    fun aClosedPaneKeepsTheNameItHad() {
        assertEquals(SenderLabel("Rescue", ""), SenderLabel.of(from("Rescue"), Workspace()))
        assertEquals(SenderLabel("another agent", ""), SenderLabel.of(from(""), Workspace()))
    }
}
