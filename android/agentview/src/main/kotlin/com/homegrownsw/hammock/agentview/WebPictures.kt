package com.homegrownsw.hammock.agentview

import java.io.ByteArrayOutputStream
import java.io.InputStream
import java.net.HttpURLConnection
import java.net.URL
import java.util.concurrent.TimeUnit

/**
 * Pictures on the web that a message shows, each fetched only when you ask
 * for it (AgentWebView), and kept, up to a point, while the app runs. The
 * message is an agent's, repeating what it read: a fetch says nothing but
 * that somebody wants the picture (no cookies, sign-ins or referrer, and
 * nothing kept on disk), goes only where the box said it would or to a
 * public name it's sent on to, and never in the clear. As WebPictures.swift.
 */
internal object WebPictures {
    /** How the page names one: "web:" and its address. */
    const val PREFIX = "web:"
    /** As the daemon's for a file (agentFileLimit). */
    const val LIMIT = 30 shl 20
    /** The most kept: the longest unused go. */
    private const val KEPT = 32 shl 20
    private const val REDIRECTS = 5
    /** The longest one may take in all, however slowly it comes. */
    private const val SECONDS = 60L

    private val pictures = LinkedHashMap<String, ByteArray>(16, 0.75f, true)

    /** One already loaded. */
    @Synchronized fun picture(ref: String): ByteArray? = pictures[ref]

    /** Fetches one, unless it's here: null when it can't be, or isn't a picture. Blocks. */
    fun load(ref: String): ByteArray? {
        picture(ref)?.let { return it }
        val url = address(ref) ?: return null
        val data = try { fetch(url) } catch (e: Exception) { null } ?: return null
        keep(ref, data)
        return data
    }

    @Synchronized private fun keep(ref: String, data: ByteArray) {
        pictures[ref] = data
        val oldest = pictures.entries.iterator()
        var size = pictures.values.sumOf { it.size }
        while (size > KEPT && pictures.size > 1 && oldest.hasNext()) {
            size -= oldest.next().value.size
            oldest.remove()
        }
    }

    /** A ref's address: https, with a host and no name or password. */
    fun address(ref: String): URL? =
        if (ref.startsWith(PREFIX)) runCatching { URL(ref.substring(PREFIX.length)) }.getOrNull()?.takeIf(::allowed) else null

    private fun allowed(url: URL) = url.protocol.equals("https", ignoreCase = true) && url.host.isNotEmpty() && url.userInfo == null

    /** Whether a request from [from] may be sent on to [to]: https still, and not from another host into this network. */
    fun follows(from: URL, to: URL): Boolean = allowed(to) && (from.host.equals(to.host, ignoreCase = true) || !isPrivate(to.host))

    /** A host by an address, or by a name that's only ever a local network's or this phone's. */
    fun isPrivate(host: String): Boolean {
        val h = host.lowercase().trim('[', ']', '.')
        // Any address by number (its last part is one): what's on the web has a name.
        val last = h.substringAfterLast('.')
        if (':' in h || last.all { it.isDigit() } || last.startsWith("0x")) return true
        return '.' !in h || last in setOf("localhost", "local", "internal", "lan", "home", "arpa")
    }

    private fun fetch(first: URL): ByteArray? {
        val until = System.nanoTime() + TimeUnit.SECONDS.toNanos(SECONDS)
        var url = first
        repeat(REDIRECTS + 1) {
            val c = url.openConnection() as HttpURLConnection
            try {
                c.instanceFollowRedirects = false
                c.useCaches = false
                c.connectTimeout = 20_000
                c.readTimeout = 20_000
                c.setRequestProperty("Accept", "image/*")
                c.setRequestProperty("User-Agent", "Hammock")
                when (c.responseCode) {
                    200 -> return if (c.contentLengthLong > LIMIT) null else c.inputStream.use { read(it, until) }
                    301, 302, 303, 307, 308 -> {
                        val to = URL(url, c.getHeaderField("Location") ?: return null)
                        if (!follows(url, to)) return null
                        url = to
                    }
                    else -> return null
                }
            } finally {
                c.disconnect()
            }
        }
        return null
    }

    /** A picture, by how it starts, of [LIMIT] bytes at most; null for anything else, or once it's past [until] (System.nanoTime). */
    fun read(stream: InputStream, until: Long = System.nanoTime() + TimeUnit.SECONDS.toNanos(SECONDS)): ByteArray? {
        val out = ByteArrayOutputStream()
        val some = ByteArray(64 shl 10)
        var known = false
        while (true) {
            val n = stream.read(some)
            if (n < 0) break
            out.write(some, 0, n)
            if (out.size() > LIMIT || until - System.nanoTime() < 0) return null
            if (!known && out.size() >= 16 shl 10) {
                if (!AgentWebBridge.mediaType(out.toByteArray()).startsWith("image/")) return null
                known = true
            }
        }
        return out.toByteArray().takeIf { AgentWebBridge.mediaType(it).startsWith("image/") }
    }
}
