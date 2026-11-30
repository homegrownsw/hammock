package com.homegrownsw.hammock

import android.content.Context
import com.homegrownsw.hammock.client.AppModel
import org.json.JSONObject
import java.io.File
import java.net.HttpURLConnection
import java.net.URL
import java.security.SecureRandom
import java.util.Base64
import javax.crypto.Mac
import javax.crypto.spec.SecretKeySpec

/**
 * Notifications from a computer while the app isn't open: each paired
 * computer gets its own AES-256 key, sent to it with this phone's relay
 * registration (RegisterPush), and seals what it pushes with it, so the
 * relay and Google only ever carry ciphertext (internal/daemon/push.go).
 * The keys live in the app's no-backup files.
 */
object Push {
    /** What a computer notifies about, by default all of it (Settings ▸ Notify Me When). */
    val allEvents = listOf("join", "needs_input", "finished", "errored", "program_needs_input", "program_finished", "program_errored")

    private fun keysFile(ctx: Context) = File(ctx.noBackupFilesDir, "push-keys.json")

    @Synchronized
    private fun keys(ctx: Context): JSONObject = runCatching { JSONObject(keysFile(ctx).readText()) }.getOrDefault(JSONObject())

    @Synchronized
    fun key(ctx: Context, hostID: String): ByteArray {
        val all = keys(ctx)
        all.optString(hostID).takeIf { it.isNotEmpty() }?.let { return Base64.getDecoder().decode(it) }
        val k = ByteArray(32).also { SecureRandom().nextBytes(it) }
        all.put(hostID, Base64.getEncoder().encodeToString(k))
        keysFile(ctx).writeText(all.toString())
        return k
    }

    /** Every computer's key, by its id (for opening a push). */
    fun allKeys(ctx: Context): Map<String, ByteArray> {
        val all = keys(ctx)
        return all.keys().asSequence().associateWith { Base64.getDecoder().decode(all.getString(it)) }
    }

    /**
     * What a computer calls itself to the relay with each push (the daemon's
     * senderTag): a hash keyed by the key it has for this phone, so the relay
     * can turn that computer away once it's forgotten, and can't match it
     * across phones. Null with no key (nothing was pushed from it).
     */
    fun senderTag(ctx: Context, hostID: String): String? = keys(ctx).optString(hostID).takeIf { it.isNotEmpty() }?.let { senderTag(Base64.getDecoder().decode(it)) }

    fun senderTag(key: ByteArray): String {
        fun hmac(k: ByteArray, s: String) = Mac.getInstance("HmacSHA256").run { init(SecretKeySpec(k, "HmacSHA256")); doFinal(s.toByteArray()) }
        return hmac(hmac(key, "hammock push tag"), "sender\u0000mac").take(16).joinToString("") { "%02x".format(it) }
    }

    /**
     * Computers this phone forgot (their sender tags), for the relay to turn
     * away: one that was off or out of reach when it was forgotten never
     * heard, and would go on pushing what this phone can't read. Kept until
     * the relay answers, to try again when the app next starts (PushSetup).
     */
    private fun forgotten(ctx: Context) = ctx.getSharedPreferences("push-forgotten", Context.MODE_PRIVATE)

    @Synchronized
    fun turnAway(ctx: Context, tag: String) {
        val tags = (forgotten(ctx).getString("tags", "")!!.split(",").filter { it.isNotEmpty() && it != tag } + tag).takeLast(64) // as many as the relay keeps
        forgotten(ctx).edit().putString("tags", tags.joinToString(",")).apply()
    }

    /** Asks the relay to turn each forgotten computer away. Blocking: off the main thread. */
    fun turnAwayForgotten(ctx: Context) {
        val reg = PushRegistration.current(ctx) ?: return
        for (tag in forgotten(ctx).getString("tags", "")!!.split(",").filter { it.isNotEmpty() }) {
            // The secret inside turn_away: a relay from before it answers 404
            // rather than forgetting this phone.
            val body = JSONObject().put("id", reg.relayID).put("turn_away", JSONObject().put("sender", tag).put("secret", reg.secret))
            val done = try {
                val c = URL("${reg.relayURL}/unregister").openConnection() as HttpURLConnection
                c.requestMethod = "POST"
                c.doOutput = true
                c.connectTimeout = 15_000
                c.readTimeout = 15_000
                c.setRequestProperty("Content-Type", "application/json")
                c.outputStream.use { it.write(body.toString().toByteArray()) }
                when (c.responseCode) {
                    200 -> JSONObject(c.inputStream.bufferedReader().readText()).optBoolean("turned_away")
                    400 -> true // a tag it'll never take
                    else -> false
                }
            } catch (e: Exception) {
                false
            }
            // Otherwise (a relay from before turn_away, or this id gone until
            // it's registered again) next time.
            if (done) synchronized(this) {
                val left = forgotten(ctx).getString("tags", "")!!.split(",").filter { it.isNotEmpty() && it != tag }
                forgotten(ctx).edit().putString("tags", left.joinToString(",")).apply()
            }
        }
    }

    @Synchronized
    fun forget(ctx: Context, hostID: String) {
        val all = keys(ctx)
        all.remove(hostID)
        keysFile(ctx).writeText(all.toString())
    }

    /**
     * Tells a connected computer where to push to this phone: the relay's
     * registration (PushRegistration, once FCM has given a token) and this
     * computer's key. Does nothing until notifications are set up.
     */
    fun register(ctx: Context, model: AppModel, hostID: String) {
        val reg = PushRegistration.current(ctx) ?: return
        // "badge": notifications carry the count (the computer sends it).
        // "live": Live Activities, sent in the encrypted pushes (LiveNotification).
        val events = NotifyPrefs.events(ctx) + "badge" + (if (LiveNotification.enabled(ctx)) listOf("live") else emptyList())
        model.registerPush(reg.relayURL, reg.relayID, key(ctx, hostID), events)
    }
}
