package com.homegrownsw.hammock.agentview

import org.junit.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull

class PasteLinksTest {
    @Test
    fun linksBecomeMarkdown() {
        val title = "Personal Media 2026: Year in Review (Draft)"
        assertEquals("[$title](https://example.com/doc?id=1)", PasteLinks.markdown(title, listOf(title.indices to "https://example.com/doc?id=1")))
        assertEquals("See [the plan](https://example.com/a) first", PasteLinks.markdown("See the plan first", listOf(4..11 to "https://example.com/a")))
    }

    @Test
    fun aLinkThatSaysItsAddressIsJustTheAddress() {
        assertEquals("https://example.com/a", PasteLinks.markdown("example.com/a/", listOf(0..13 to "https://example.com/a")))
    }

    @Test
    fun bracketsParenthesesAndSpaces() {
        assertEquals("""[\[Draft\] notes](https://example.com/wiki/A_%28b%29)""", PasteLinks.markdown("[Draft] notes", listOf(0..12 to "https://example.com/wiki/A_(b)")))
        assertEquals(" [Doc](https://example.com) ", PasteLinks.markdown(" Doc ", listOf(0..4 to "https://example.com")))
    }

    @Test
    fun aParagraphsNewlinesGoWhenThePlainTextHasNone() {
        assertEquals("[Doc](https://example.com)", PasteLinks.markdown("Doc\n\n", listOf(0..2 to "https://example.com"), plain = "Doc"))
    }

    @Test
    fun noLinksPastesAsUsual() {
        assertNull(PasteLinks.markdown("Just words", emptyList()))
    }
}
