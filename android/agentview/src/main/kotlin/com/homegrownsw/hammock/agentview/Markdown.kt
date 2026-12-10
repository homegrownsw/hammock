package com.homegrownsw.hammock.agentview

import androidx.compose.runtime.Immutable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle

/** The colours code is highlighted with (from the theme). */
@Immutable
data class MdStyle(
    val secondary: Color = Color.Gray,
    val string: Color = Color(0xFFC4543D),
    val number: Color = Color(0xFF1C85AD),
    val keyword: Color = Color(0xFF9E40B3),
)

/** A tiny syntax highlighter: comments, strings, numbers and common keywords. */
object CodeHighlight {
    private val keywords = setOf(
        "func", "let", "var", "if", "else", "for", "while", "return", "import", "package", "type", "struct", "class", "enum", "case", "switch",
        "const", "def", "fn", "pub", "use", "go", "defer", "interface", "public", "private", "static", "final", "async", "await", "try", "catch",
        "throw", "throws", "guard", "in", "of", "new", "this", "self", "nil", "null", "true", "false", "none", "None", "True", "False", "export",
        "from", "default", "break", "continue", "extension", "protocol", "range", "map", "select", "chan", "echo", "then", "fi", "do", "done",
        "fun", "val", "object", "when", "is", "override",
    )
    private val token = Regex(
        "(//[^\\n]*|#[^\\n]*|--[^\\n]*)|(\"(?:[^\"\\\\\\n]|\\\\.)*\"|'(?:[^'\\\\\\n]|\\\\.)*'|`[^`]*`)|\\b(\\d[\\d_.xXa-fA-F]*)\\b|\\b([A-Za-z_][A-Za-z0-9_]*)\\b",
    )
    private val hashLanguages = setOf("sh", "bash", "zsh", "shell", "python", "py", "ruby", "rb", "yaml", "yml", "toml", "make", "makefile", "just", "conf", "dockerfile")

    fun highlighted(code: String, language: String, style: MdStyle): AnnotatedString =
        RenderCache.get("hl|$language|${style.hashCode()}|$code") { build(code, language, style) }

    private fun build(code: String, language: String, style: MdStyle): AnnotatedString {
        val lang = language.lowercase()
        if (lang in setOf("", "text", "txt", "plain", "output", "log") || code.length >= 40_000) return AnnotatedString(code)
        val hash = lang in hashLanguages
        val b = AnnotatedString.Builder(code)
        for (m in token.findAll(code)) {
            val r = m.range
            val color = when {
                m.groups[1] != null -> {
                    val t = m.groups[1]!!.value
                    if (t.startsWith("#") && !hash) continue
                    if (t.startsWith("--") && lang !in setOf("sql", "lua", "haskell", "hs")) continue
                    style.secondary
                }
                m.groups[2] != null -> style.string
                m.groups[3] != null -> style.number
                m.groups[4] != null && m.groups[4]!!.value in keywords -> style.keyword
                else -> continue
            }
            b.addStyle(SpanStyle(color = color), r.first, r.last + 1)
        }
        return b.toAnnotatedString()
    }
}

/** Highlighted code by what it was made from, so a row coming back into view skips the work. */
object RenderCache {
    private val map = object : LinkedHashMap<String, Any>(256, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, Any>?) = size > 600
    }

    @Suppress("UNCHECKED_CAST")
    fun <T : Any> get(key: String, make: () -> T): T {
        synchronized(map) { map[key]?.let { return it as T } }
        val v = make()
        synchronized(map) { map[key] = v }
        return v
    }
}
