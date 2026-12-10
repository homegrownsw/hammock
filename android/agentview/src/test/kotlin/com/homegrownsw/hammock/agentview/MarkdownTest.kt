package com.homegrownsw.hammock.agentview

import org.junit.Test
import kotlin.test.assertEquals
import kotlin.test.assertTrue

class MarkdownTest {
    @Test
    fun highlighting() {
        val style = MdStyle()
        val h = CodeHighlight.highlighted("let s = \"hi\" // note\nreturn 42", "swift", style)
        fun colour(t: String) = h.spanStyles.first { h.text.substring(it.start, it.end) == t }.item.color
        assertEquals(style.keyword, colour("let"))
        assertEquals(style.string, colour("\"hi\""))
        assertEquals(style.secondary, colour("// note"))
        assertEquals(style.number, colour("42"))
        // A # isn't a comment in Swift, and plain text isn't highlighted.
        assertTrue(CodeHighlight.highlighted("# not", "swift", style).spanStyles.none { it.item.color == style.secondary })
        assertTrue(CodeHighlight.highlighted("let x", "text", style).spanStyles.isEmpty())
    }
}
