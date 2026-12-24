package com.homegrownsw.hammock.panes

import org.junit.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertTrue

/** A page that stops starts again, but one that keeps stopping is left to say so. */
class PageRunsTest {
    @Test fun twiceAMinute() {
        val r = PageRuns()
        assertTrue(r.again(0))
        assertTrue(r.again(10_000))
        assertFalse(r.again(20_000))
        assertEquals(2, r.current)
        assertTrue(r.again(60_000))
        assertFalse(r.again(65_000))
        assertTrue(r.again(200_000))
    }
}
