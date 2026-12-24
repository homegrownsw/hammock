package com.homegrownsw.hammock.client

import hammock.v1.Hammock
import hammock.v1.Hammock.ClientMessage
import hammock.v1.Hammock.ServerMessage
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.async
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertFalse
import kotlin.test.assertNull

/** A request that fails says why; one its caller gave up on (a sheet dismissed) isn't a failure. */
class RequestTest {
    /** Signs in, and never answers a ReadPane. */
    private class Daemon : DaemonStandIn {
        override fun receive(msg: ClientMessage, reply: (ServerMessage) -> Unit) {
            when (msg.msgCase) {
                ClientMessage.MsgCase.HELLO -> reply(ServerMessage.newBuilder().setReplyTo(msg.id).setHelloReply(Hammock.HelloReply.getDefaultInstance()).build())
                ClientMessage.MsgCase.SUBSCRIBE ->
                    reply(ServerMessage.newBuilder().setReplyTo(msg.id).setState(Hammock.StateUpdate.newBuilder().setFull(true)).build())
                else -> {}
            }
        }
    }

    @Test fun givenUpOn(): Unit = runBlocking {
        val m = AppModel.standIn(Daemon())
        m.start()
        withTimeout(5_000) { m.link.first { it == Link.Connected } }
        var carriedOn = false
        val call = async {
            m.request { setReadPane(Hammock.ReadPane.newBuilder().setPaneId("p")) }
            carriedOn = true
        }
        delay(100)
        call.cancel()
        assertFailsWith<CancellationException> { call.await() }
        assertFalse(carriedOn)
        assertNull(m.lastError)
        m.stop().join()
    }

    @Test fun notConnected(): Unit = runBlocking {
        val m = AppModel.standIn(Daemon())
        assertNull(m.request { setReadPane(Hammock.ReadPane.newBuilder().setPaneId("p")) })
        assertEquals("Not connected", m.lastError)
        m.stop().join()
    }
}
