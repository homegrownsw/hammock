package com.homegrownsw.hammock

import android.content.Context

/**
 * This phone's registration with the push relay (relay/push): its id and
 * secret there, and the relay's address. Made once FCM gives the app a
 * token (HammockMessagingService), kept in the no-backup files.
 */
data class PushRegistration(val relayURL: String, val relayID: String, val secret: String) {
    companion object {
        private const val FILE = "push"

        fun current(ctx: Context): PushRegistration? {
            val p = ctx.getSharedPreferences(FILE, Context.MODE_PRIVATE)
            val id = p.getString("relayID", null) ?: return null
            return PushRegistration(p.getString("relayURL", BuildConfig.PUSH_RELAY)!!, id, p.getString("secret", "")!!)
        }

        /** [token]: the FCM token it was registered with, now ([atMs]): the next start needn't register again for a while (isRecent). */
        fun save(ctx: Context, r: PushRegistration?, token: String = "", atMs: Long = 0) {
            val e = ctx.getSharedPreferences(FILE, Context.MODE_PRIVATE).edit()
            if (r == null) e.clear() else e.putString("relayURL", r.relayURL).putString("relayID", r.relayID).putString("secret", r.secret)
                .putString("token", token).putLong("registeredMs", atMs)
            e.apply()
        }

        /** Whether [token] was registered with [relay] less than [REREGISTER_MS] ago (as of [nowMs]), so the relay still has it. */
        fun isRecent(ctx: Context, token: String, relay: String, nowMs: Long): Boolean {
            val p = ctx.getSharedPreferences(FILE, Context.MODE_PRIVATE)
            if (p.getString("relayID", null) == null) return false
            return isRecent(p.getString("token", "")!!, p.getString("relayURL", "")!!, p.getLong("registeredMs", 0), token, relay, nowMs)
        }

        internal fun isRecent(lastToken: String, lastRelay: String, lastMs: Long, token: String, relay: String, nowMs: Long): Boolean =
            lastToken.isNotEmpty() && lastToken == token && lastRelay == relay && nowMs - lastMs in 0 until REREGISTER_MS

        /** How often a phone registers again though nothing changed: the relay forgets one unused for 60 days. */
        const val REREGISTER_MS = 7 * 24 * 3600 * 1000L
    }
}
