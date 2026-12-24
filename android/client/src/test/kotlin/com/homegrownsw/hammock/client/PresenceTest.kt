package com.homegrownsw.hammock.client

import hammock.v1.Hammock
import hammock.v1.Hammock.ClientMessage
import hammock.v1.Hammock.ServerMessage
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertTrue

/** What the computer is told of the phone's screen: whether the app's on it, and which pane, on every connection. */
class PresenceTest {
    private class Daemon : DaemonStandIn {
        val told = LinkedBlockingQueue<Hammock.Presence>()
        override fun receive(msg: ClientMessage, reply: (ServerMessage) -> Unit) {
            when (msg.msgCase) {
                ClientMessage.MsgCase.HELLO -> reply(ServerMessage.newBuilder().setReplyTo(msg.id).setHelloReply(Hammock.HelloReply.getDefaultInstance()).build())
                ClientMessage.MsgCase.SUBSCRIBE ->
                    reply(ServerMessage.newBuilder().setReplyTo(msg.id).setState(Hammock.StateUpdate.newBuilder().setFull(true)).build())
                ClientMessage.MsgCase.PRESENCE -> told.add(msg.presence)
                else -> {}
            }
        }
        /** The next one told: whether the app's on screen, its panes, and the one in front. */
        fun next(): Triple<Boolean, List<String>, String>? =
            told.poll(3, TimeUnit.SECONDS)?.let { Triple(it.foreground, it.visiblePaneIdsList.toList(), it.focusedPaneId) }
    }

    /** Known at once, connected or not: a notification can arrive as you change panes. */
    @Test fun knowsWhatItShows() {
        val m = AppModel.standIn(Daemon())
        assertFalse(m.isShowing("p1"))
        val gone = m.show("p1")
        assertTrue(m.isShowing("p1"))
        val again = m.show("p1") // the same pane on the next screen, before the last has gone
        gone()
        assertTrue(m.isShowing("p1"))
        m.show("p2")
        again()
        assertFalse(m.isShowing("p1"))
        assertTrue(m.isShowing("p2"))
    }

    @Test fun followsTheScreen(): Unit = runBlocking {
        val d = Daemon()
        val m = AppModel.standIn(d)
        m.setForeground(true)
        m.start()
        withTimeout(5_000) { m.link.first { it == Link.Connected } }
        assertEquals(Triple(true, emptyList<String>(), ""), d.next())

        val gone = m.show("p1")
        assertEquals(Triple(true, listOf("p1"), "p1"), d.next())
        // The next screen comes before the last one's gone (a transition).
        m.show("p2")
        assertEquals(Triple(true, listOf("p1", "p2"), "p2"), d.next())
        gone()
        assertEquals(Triple(true, listOf("p2"), "p2"), d.next())

        // Away, no pane's being looked at; back, the one left open is.
        m.setForeground(false)
        assertEquals(Triple(false, emptyList<String>(), ""), d.next())
        m.setForeground(true)
        assertEquals(Triple(true, listOf("p2"), "p2"), d.next())

        // Connected again: told again.
        m.dropLink()
        assertEquals(Triple(true, listOf("p2"), "p2"), d.next())
        m.stop().join()
    }
}
