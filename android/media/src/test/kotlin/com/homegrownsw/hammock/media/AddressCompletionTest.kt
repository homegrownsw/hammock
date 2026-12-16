package com.homegrownsw.hammock.media

import org.junit.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull

/** The address bar filling in an address from the Group's history (as the iPhone's AddressCompletionTests). */
class AddressCompletionTest {
    private val history = listOf("https://www.github.com/acme/widgets", "https://example.com/docs", "http://localhost:3000/api", "file:///Users/me/a.html")

    @Test fun completesToTheSiteUntilItsTyped() {
        assertEquals("github.com/", AddressCompletion.complete("git", history))
        assertEquals("github.com/acme/widgets", AddressCompletion.complete("github.com/a", history))
        assertEquals("GitHub.com/", AddressCompletion.complete("GitH", history))
        assertEquals("https://example.com/", AddressCompletion.complete("https://ex", history))
        assertEquals("/Users/me/a.html", AddressCompletion.complete("/Users/me/", history))
    }

    @Test fun leavesSearchesAndUnknownsAlone() {
        assertNull(AddressCompletion.complete("git hub", history))
        assertNull(AddressCompletion.complete("nothing", history))
        assertNull(AddressCompletion.complete("example.com/docs", history))
    }

    @Test fun goesToTheSiteWithItsOwnScheme() {
        assertEquals("http://localhost:3000/", AddressCompletion.url("localhost:3000/", history))
        assertEquals("https://www.github.com/acme/widgets", AddressCompletion.url("github.com/acme/widgets", history))
        assertNull(AddressCompletion.url("github.com/acme", history))
    }
}
