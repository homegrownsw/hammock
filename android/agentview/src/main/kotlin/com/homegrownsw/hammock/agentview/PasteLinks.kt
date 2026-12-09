package com.homegrownsw.hammock.agentview

import android.content.ClipboardManager as PlatformClipboard
import android.text.Html
import android.text.Spanned
import android.text.style.URLSpan
import androidx.compose.ui.platform.ClipboardManager
import androidx.compose.ui.text.AnnotatedString

/**
 * Rich text with links in it (a document's title copied from a browser or a
 * chat) as the message should have it: each link written in Markdown,
 * `[title](address)`, or as its address when that's what it says, so the
 * agent gets the link and not only its words. The Mac's and iPhone's
 * composers do the same (ComposerTextController.linkedText).
 */
object PasteLinks {
    /**
     * [text] with [links] (ranges of it, and their addresses) written in, or
     * null with none. [plain] is the clip's plain text: when it doesn't end a
     * line, neither does this (HTML's paragraphs add some).
     */
    fun markdown(text: String, links: List<Pair<IntRange, String>>, plain: String? = null): String? {
        val sorted = links.filter { !it.first.isEmpty() && it.first.last < text.length }.sortedBy { it.first.first }
        if (sorted.isEmpty()) return null
        val out = StringBuilder()
        var at = 0
        for ((r, url) in sorted) {
            if (r.first < at) continue
            out.append(text, at, r.first)
            out.append(link(text.substring(r), url))
            at = r.last + 1
        }
        out.append(text, at, text.length)
        var s = out.toString().replace("￼", "")
        if (plain != null && !plain.endsWith("\n")) s = s.trimEnd('\n')
        return s
    }

    private fun link(text: String, url: String): String {
        val title = text.trim()
        val lead = text.takeWhile { it.isWhitespace() }
        val trail = if (title.isEmpty()) "" else text.takeLastWhile { it.isWhitespace() }
        fun bare(s: String) = listOf("https://", "http://", "mailto:").fold(s) { a, p -> a.removePrefix(p) }.removeSuffix("/")
        if (title.isEmpty() || bare(title) == bare(url)) return lead + url + trail
        val escaped = title.replace("\\", "\\\\").replace("[", "\\[").replace("]", "\\]").lines().joinToString(" ")
        val target = url.replace(" ", "%20").replace("(", "%28").replace(")", "%29")
        return "$lead[$escaped]($target)$trail"
    }

    /** The links in a clip's first item: its own spans, or its HTML's. */
    fun fromClip(cm: PlatformClipboard): String? {
        val item = cm.primaryClip?.takeIf { it.itemCount > 0 }?.getItemAt(0) ?: return null
        val plain = item.text?.toString()
        val spanned = (item.text as? Spanned)?.takeIf { it.getSpans(0, it.length, URLSpan::class.java).isNotEmpty() }
            ?: item.htmlText?.let { Html.fromHtml(it, Html.FROM_HTML_MODE_COMPACT) }
            ?: return null
        val links = spanned.getSpans(0, spanned.length, URLSpan::class.java)
            .map { spanned.getSpanStart(it) until spanned.getSpanEnd(it) to it.url }
        return markdown(spanned.toString(), links, plain)
    }
}

/** The composer's clipboard: pastes links as PasteLinks has them. */
internal class LinkPastingClipboard(private val base: ClipboardManager, private val platform: PlatformClipboard) : ClipboardManager by base {
    override fun getText(): AnnotatedString? = PasteLinks.fromClip(platform)?.let(::AnnotatedString) ?: base.getText()
}
