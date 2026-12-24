package com.homegrownsw.hammock.client

import org.junit.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull
import kotlin.test.assertTrue

/** A dead key waits for its letter; alone (Space, or twice), it's itself, as a shell reads it. */
class DeadKeysTest {
    private val acute = 0xB4
    private val tilde = 0x02DC
    private fun dead(accent: Int) = accent or DeadKeys.COMBINING_ACCENT
    private val keys = DeadKeys { a, c -> if (a == acute && c == 'e'.code) 'é'.code else 0 }

    @Test fun makesAnAccentedLetter() {
        assertEquals("e", keys.type('e'.code))
        assertNull(keys.type(dead(acute)))
        assertTrue(keys.waiting)
        assertEquals("é", keys.type('e'.code))
        assertEquals("e", keys.type('e'.code))
    }

    @Test fun onItsOwn() {
        keys.type(dead(tilde))
        assertEquals("~", keys.type(' '.code))
        keys.type(dead(tilde))
        assertEquals("~", keys.type(dead(tilde)))
        // With a letter it doesn't go on: both.
        keys.type(dead(tilde))
        assertEquals("~x", keys.type('x'.code))
        keys.type(dead(acute))
        keys.forget()
        assertEquals("e", keys.type('e'.code))
    }
}
