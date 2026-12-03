package com.homegrownsw.hammock.client

import hammock.v1.Hammock
import hammock.v1.Hammock.ClientMessage
import hammock.v1.Hammock.ServerMessage
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeoutOrNull
import org.junit.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull
import kotlin.test.assertTrue

/** A call its caller gives up on (a timeout, a screen closed) leaves nothing waiting on its reply. */
class CancelledCallTest {
    @Test fun cancelledCallIsForgotten(): Unit = runBlocking {
        val daemon = object : DaemonStandIn {
            override fun receive(msg: ClientMessage, reply: (ServerMessage) -> Unit) {} // never answers
        }
        val c = DaemonConnection.standIn(daemon)
        c.connect()
        Thread.sleep(100)
        val r = withTimeoutOrNull(200) { c.call { setReadPane(Hammock.ReadPane.newBuilder().setPaneId("p")) } }
        assertNull(r)
        var waiting = -1
        val read = CountDownLatch(1)
        c.post { waiting = c.waitingCalls; read.countDown() }
        assertTrue(read.await(2, TimeUnit.SECONDS))
        assertEquals(0, waiting)
        c.disconnect()
    }
}
