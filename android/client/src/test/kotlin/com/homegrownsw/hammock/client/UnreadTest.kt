package com.homegrownsw.hammock.client

import hammock.v1.Hammock.Agent
import hammock.v1.Hammock.AgentReminder
import hammock.v1.Hammock.AgentState
import hammock.v1.Hammock.AttentionItem
import hammock.v1.Hammock.ClientMessage
import hammock.v1.Hammock.ClientMessage.MsgCase
import hammock.v1.Hammock.Group
import hammock.v1.Hammock.HelloReply
import hammock.v1.Hammock.Ok
import hammock.v1.Hammock.Pane
import hammock.v1.Hammock.Role
import hammock.v1.Hammock.ServerMessage
import hammock.v1.Hammock.StateUpdate
import hammock.v1.Hammock.Tab
import java.time.ZoneId
import java.time.ZonedDateTime
import java.util.Locale
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout

class UnreadTest {
    private val now = ZonedDateTime.of(2026, 10, 24, 14, 30, 0, 0, ZoneId.of("Europe/London"))

    private fun workspace(state: AgentState, seen: Boolean = false, card: Boolean = false, host: String = "", role: Role = Role.ROLE_UNSPECIFIED,
                          remindAt: ZonedDateTime? = null): Workspace {
        val agent = Agent.newBuilder().setHarness("claude").setState(state).setSeen(seen)
        remindAt?.let { agent.setReminder(AgentReminder.newBuilder().setAtUnixMs(it.toInstant().toEpochMilli())) }
        return Workspace(
            groups = listOf(Group.newBuilder().setId("g").addTabIds("t").setHostUserId(host).setMyRole(role).build()),
            tabs = mapOf("t" to Tab.newBuilder().setId("t").setGroupId("g").setFocusedPaneId("p").build()),
            panes = mapOf("p" to Pane.newBuilder().setId("p").setTabId("t").setAgent(agent).build()),
            attention = if (card) listOf(AttentionItem.newBuilder().setId("at_p").setPaneId("p").setState(state).build()) else emptyList(),
        )
    }

    @Test fun whatMarkingDoes() {
        assertEquals(UnreadMark.READ, workspace(AgentState.AGENT_STATE_IDLE).unreadMark("p"))
        assertEquals(UnreadMark.UNREAD, workspace(AgentState.AGENT_STATE_IDLE, seen = true).unreadMark("p"))
        assertEquals(UnreadMark.READ, workspace(AgentState.AGENT_STATE_ERRORED, card = true).unreadMark("p"))
        assertEquals(UnreadMark.UNREAD, workspace(AgentState.AGENT_STATE_ERRORED).unreadMark("p"))
        val asking = workspace(AgentState.AGENT_STATE_NEEDS_INPUT, card = true)
        assertNull(asking.unreadMark("p"))
        assertTrue(asking.canRemind("p"))
        assertNull(workspace(AgentState.AGENT_STATE_WORKING).unreadMark("p"))
        assertFalse(workspace(AgentState.AGENT_STATE_WORKING).canRemind("p"))
    }

    @Test fun groupsSharedWithYou() {
        val driving = workspace(AgentState.AGENT_STATE_IDLE, host = "us_b", role = Role.ROLE_DRIVER)
        assertEquals(UnreadMark.READ, driving.unreadMark("p"))
        assertFalse(driving.canRemind("p"))
        assertNull(workspace(AgentState.AGENT_STATE_IDLE, host = "us_b", role = Role.ROLE_VIEWER).unreadMark("p"))
        assertTrue(workspace(AgentState.AGENT_STATE_IDLE, host = "us_b", role = Role.ROLE_OWNER).canRemind("p"))
    }

    @Test fun times() {
        fun at(day: Int, hour: Int, minute: Int = 0) = ZonedDateTime.of(2026, 10, day, hour, minute, 0, 0, now.zone)
        // The clocks go back that night.
        assertEquals(listOf(RemindTime("In 1 Hour", at(24, 15, 30)), RemindTime("This Evening", at(24, 18)), RemindTime("Tomorrow Morning", at(25, 9))), remindTimes(now))
        assertEquals(listOf("In 1 Hour", "Tomorrow Morning"), remindTimes(at(24, 18)).map { it.title })
    }

    @Test fun cancelling() {
        val w = workspace(AgentState.AGENT_STATE_IDLE, seen = true, remindAt = now.plusDays(1).withHour(9).withMinute(0))
        assertEquals("Cancel Reminder (tomorrow at 09:00)", w.cancelReminderTitle("p", now, Locale.UK))
        assertNull(workspace(AgentState.AGENT_STATE_IDLE).cancelReminderTitle("p", now, Locale.UK))
    }

    /** A computer with one pane, "p", its agent finished; what it's told of the pane is in sent. */
    private inner class Computer : DaemonStandIn {
        val sent = LinkedBlockingQueue<MsgCase>()
        lateinit var say: (ServerMessage) -> Unit
        fun next(): MsgCase? = sent.poll(3, TimeUnit.SECONDS)

        override fun receive(msg: ClientMessage, reply: (ServerMessage) -> Unit) {
            say = reply
            val w = workspace(AgentState.AGENT_STATE_IDLE)
            val r = ServerMessage.newBuilder().setReplyTo(msg.id)
            when (msg.msgCase) {
                MsgCase.HELLO -> reply(r.setHelloReply(HelloReply.getDefaultInstance()).build())
                MsgCase.SUBSCRIBE -> reply(r.setState(StateUpdate.newBuilder().setFull(true)
                    .addAllGroups(w.groups).addAllTabs(w.tabs.values).addAllPanes(w.panes.values)).build())
                MsgCase.MARK_AGENT -> { sent.add(msg.msgCase); reply(r.setOk(Ok.getDefaultInstance()).build()) }
                MsgCase.FOCUS, MsgCase.PRESENCE -> sent.add(msg.msgCase)
                else -> {}
            }
        }
    }

    /** Marked as unread on screen, it stays unread until you leave it and come back. */
    @Test fun keptUnreadUntilYouComeBack(): Unit = runBlocking {
        val c = Computer()
        fun next() = c.next()
        val m = AppModel.standIn(c)
        m.setForeground(true)
        m.start()
        withTimeout(5_000) { m.link.first { it == Link.Connected } }
        assertEquals(MsgCase.PRESENCE, next())
        val gone = m.show("p")
        assertEquals(MsgCase.PRESENCE, next())

        m.mark("p", UnreadMark.UNREAD)
        assertEquals(MsgCase.MARK_AGENT, next())
        m.focus("p") // still on it: nothing's sent
        m.setForeground(false)
        assertEquals(MsgCase.PRESENCE, next())
        m.setForeground(true)
        assertEquals(listOf(MsgCase.PRESENCE, MsgCase.FOCUS), listOf(next(), next()))

        m.mark("p", UnreadMark.UNREAD)
        assertEquals(MsgCase.MARK_AGENT, next())
        gone()
        assertEquals(MsgCase.PRESENCE, next())
        m.focus("p")
        assertEquals(MsgCase.FOCUS, next())
        m.stop().join()
    }

    /** One due for the pane on screen is said there, where its notification isn't shown; another pane's isn't. */
    @Test fun aReminderDueOnScreen(): Unit = runBlocking {
        val c = Computer()
        val m = AppModel.standIn(c)
        m.setForeground(true)
        m.start()
        withTimeout(5_000) { m.link.first { it == Link.Connected } }
        fun due(at: Long) = c.say(ServerMessage.newBuilder().setState(StateUpdate.newBuilder().addAttention(
            AttentionItem.newBuilder().setId("at_p").setPaneId("p").setState(AgentState.AGENT_STATE_IDLE).setReminder(true).setCreatedUnixMs(at))).build())
        due(1)
        withTimeout(5_000) { m.workspace.first { w -> w.attention.any { it.createdUnixMs == 1L } } }
        assertNull(m.toast.value)
        m.show("p")
        due(2)
        assertEquals("Reminder: Claude finished", withTimeout(5_000) { m.toast.first { it != null } }?.text)
        m.stop().join()
    }
}
