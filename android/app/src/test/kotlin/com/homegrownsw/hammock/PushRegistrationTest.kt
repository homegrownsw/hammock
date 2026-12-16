package com.homegrownsw.hammock

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/** When a start registers with the relay again: a new token or relay, or a week on. */
class PushRegistrationTest {
    private val relay = "https://push.example.com"
    private val day = 24 * 3600 * 1000L

    @Test fun sameTokenWithinAWeekIsRecent() {
        assertTrue(PushRegistration.isRecent("t1", relay, 0, "t1", relay, 6 * day))
    }

    @Test fun aWeekOnRegistersAgain() {
        assertFalse(PushRegistration.isRecent("t1", relay, 0, "t1", relay, PushRegistration.REREGISTER_MS))
    }

    @Test fun anotherTokenOrRelayRegistersAgain() {
        assertFalse(PushRegistration.isRecent("t1", relay, 0, "t2", relay, day))
        assertFalse(PushRegistration.isRecent("t1", relay, 0, "t1", "https://other.example.com", day))
    }

    @Test fun neverRecordedRegistersAgain() {
        // Registered before tokens were recorded, or the clock went back.
        assertFalse(PushRegistration.isRecent("", relay, 0, "", relay, day))
        assertFalse(PushRegistration.isRecent("t1", relay, 2 * day, "t1", relay, day))
    }
}
