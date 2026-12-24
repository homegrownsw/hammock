package com.homegrownsw.hammock.client

/**
 * A hardware keyboard's dead keys (´ then e: é), for views that take its keys
 * themselves. [combine] is KeyCharacterMap.getDeadChar: 0 when the two don't
 * make a character.
 */
class DeadKeys(private val combine: (accent: Int, c: Int) -> Int) {
    private var accent = 0

    /** An accent's been typed, and waits for its letter. */
    val waiting: Boolean get() = accent != 0

    fun forget() { accent = 0 }

    /** What typing [unicode] (KeyEvent.getUnicodeChar's, not 0) comes to: null for an accent, which waits for the next key. */
    fun type(unicode: Int): String? {
        val before = accent
        accent = 0
        if (unicode and COMBINING_ACCENT != 0) {
            val a = unicode and COMBINING_ACCENT.inv()
            if (before == 0) { accent = a; return null }
            return if (before == a) alone(a) else alone(before) + alone(a)
        }
        if (before == 0) return string(unicode)
        if (unicode == ' '.code) return alone(before)
        val c = combine(before, unicode)
        return if (c != 0) string(c) else alone(before) + string(unicode)
    }

    /** An accent on its own: ^, ~ and ` as they're typed in a shell, not the modifier letters Android has for them. */
    private fun alone(a: Int): String = when (a) {
        0x02CB -> "`"
        0x02C6 -> "^"
        0x02DC -> "~"
        else -> string(a)
    }

    private fun string(c: Int) = String(Character.toChars(c))

    companion object {
        /** KeyCharacterMap.COMBINING_ACCENT: set on what a dead key types. */
        const val COMBINING_ACCENT = Int.MIN_VALUE
    }
}
