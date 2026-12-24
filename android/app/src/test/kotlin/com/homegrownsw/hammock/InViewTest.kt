package com.homegrownsw.hammock

import org.junit.Assert.assertEquals
import org.junit.Test

/** With the app open, a notification comes for anything but what's on screen. */
class InViewTest {
    private fun inView(pane: String, category: String = "", asksHere: Boolean = true, onScreen: String? = "p1") =
        Notifications.inView(category, pane, asksHere) { it == onScreen }

    @Test fun thePaneOnScreen() {
        assertEquals(true, inView("p1"))
        assertEquals(false, inView("p2"))
        // Someone asking to join is on no pane.
        assertEquals(false, inView("", category = "join"))
    }

    @Test fun aListOrTheLockOnScreen() {
        assertEquals(false, inView("p1", onScreen = null))
        assertEquals(false, inView("", onScreen = null))
    }

    /** The app asks about its own computer's wherever you are in it, unless it's locked. */
    @Test fun aHammockKeyRequest() {
        assertEquals(true, inView("p2", category = "hammockkey"))
        assertEquals(false, inView("p1", category = "hammockkey", asksHere = false))
    }
}
