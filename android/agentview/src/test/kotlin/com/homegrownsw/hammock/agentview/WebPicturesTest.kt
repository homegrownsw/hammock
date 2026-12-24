package com.homegrownsw.hammock.agentview

import org.junit.Test
import java.net.URL
import kotlin.test.assertContentEquals
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

class WebPicturesTest {
    @Test
    fun onlyHttpsWithNoNameOrPasswordIsFetched() {
        assertEquals(URL("https://example.com/a.png?q=1"), WebPictures.address("web:https://example.com/a.png?q=1"))
        for (ref in listOf("https://example.com/a.png", "web:http://example.com/a.png", "web:https://me:pw@example.com/a.png", "web:file:///tmp/a.png", "web:https:///a.png", "web:"))
            assertNull(WebPictures.address(ref), ref)
    }

    @Test
    fun aRedirectStaysOnHttpsAndOutOfThisNetwork() {
        val from = URL("https://example.com/a.png")
        assertTrue(WebPictures.follows(from, URL("https://cdn.example.net/a.png")))
        for (to in listOf("http://cdn.example.net/a.png", "https://192.168.1.1/a", "https://[::1]/a", "https://router/a", "https://nas.local/a", "https://localhost./a"))
            assertFalse(WebPictures.follows(from, URL(to)), to)
        // Where you were told it would load from.
        assertTrue(WebPictures.follows(URL("https://nas.local/a"), URL("https://nas.local/b")))
    }

    @Test
    fun onlyAPictureIsTaken() {
        val png = byteArrayOf(0x89.toByte(), 0x50, 0x4E, 0x47, 0x0D, 0x0A) + ByteArray(40_000)
        assertContentEquals(png, WebPictures.read(png.inputStream()))
        assertNull(WebPictures.read("<html>".repeat(10_000).byteInputStream()))
        assertNull(WebPictures.read((png + ByteArray(WebPictures.LIMIT)).inputStream()))
        assertNull(WebPictures.read(ByteArray(0).inputStream()))
    }
}
