package com.homegrownsw.hammock

import org.junit.Assert.assertEquals
import org.junit.Test

/** The tag a computer sends the relay with each push, made here as the daemon makes it (senderTag, push.go: TestSenderTagMatchesPhones). */
class SenderTagTest {
    @Test fun matchesTheComputers() {
        assertEquals("3a73cc74d49f981290c90e24ccdc4e40", Push.senderTag(ByteArray(32) { it.toByte() }))
    }
}
