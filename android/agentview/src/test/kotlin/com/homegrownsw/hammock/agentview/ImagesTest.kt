package com.homegrownsw.hammock.agentview

import org.junit.Test
import kotlin.test.assertEquals
import kotlin.test.assertTrue

class ImagesTest {
    @Test
    fun picturesAreScaledToWithinTheirLimits() {
        assertEquals(1f, ImageCodec.scale(1000, 500, null, null))
        assertEquals(1f, ImageCodec.scale(1000, 500, 1000, 12_000_000))
        assertEquals(0.5f, ImageCodec.scale(1000, 2000, 1000, null))
        // A long page's screenshot: small enough to draw (Android's limit is 100 MB, 8 bytes a pixel at most).
        val s = ImageCodec.scale(2880, 10_000, null, ImageCodec.VIEWER_PIXELS)
        assertTrue((2880 * s).toInt().toLong() * (10_000 * s).toInt() * 8 <= 100L * 1024 * 1024)
        assertTrue(s > 0.6f, "$s")
    }
}
