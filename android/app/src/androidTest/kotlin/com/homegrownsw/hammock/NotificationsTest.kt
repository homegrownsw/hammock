package com.homegrownsw.hammock

import android.Manifest
import android.app.Notification
import android.app.NotificationManager
import android.content.Intent
import android.os.Bundle
import android.os.SystemClock
import androidx.test.core.app.ActivityScenario
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import androidx.test.rule.GrantPermissionRule
import org.json.JSONObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import java.security.SecureRandom
import java.util.Base64
import javax.crypto.Cipher
import javax.crypto.spec.GCMParameterSpec
import javax.crypto.spec.SecretKeySpec

/**
 * A computer's sealed note, as the daemon seals it (push.go seal), shown as a
 * notification with its actions, taken down by a clear, and ignored when it's
 * from no computer this phone knows or too old.
 */
@RunWith(AndroidJUnit4::class)
class NotificationsTest {
    @get:Rule val notify: GrantPermissionRule = GrantPermissionRule.grant(Manifest.permission.POST_NOTIFICATIONS)

    private val ctx = InstrumentationRegistry.getInstrumentation().targetContext
    private val host = "0f".repeat(32)
    private val nm get() = ctx.getSystemService(NotificationManager::class.java)

    private fun seal(key: ByteArray, note: JSONObject): String {
        val nonce = ByteArray(12).also { SecureRandom().nextBytes(it) }
        val c = Cipher.getInstance("AES/GCM/NoPadding")
        c.init(Cipher.ENCRYPT_MODE, SecretKeySpec(key, "AES"), GCMParameterSpec(128, nonce))
        return Base64.getEncoder().encodeToString(nonce + c.doFinal(note.toString().toByteArray()))
    }

    private fun note(extra: JSONObject.() -> Unit = {}) = JSONObject().put("t", "Claude needs you").put("s", "Web ▸ api")
        .put("b", "Allow Bash: npm test?").put("c", "grant").put("grant", "gr_1").put("host", host).put("id", "c_1")
        .put("at", System.currentTimeMillis() / 1000).put("live", true).apply(extra)

    /** What's shown of this computer's, once it's [count] (Android shows and takes down in its own time). */
    private fun shown(count: Int): List<Notification> {
        val end = SystemClock.uptimeMillis() + 5000
        while (true) {
            val now = nm.activeNotifications.filter { it.tag == "$host/c_1" }
            if (now.size == count || SystemClock.uptimeMillis() > end) return now.map { it.notification }
            Thread.sleep(50)
        }
    }

    @After fun tearDown() {
        nm.cancelAll()
        Push.forget(ctx, host)
        Prefs.of(ctx).edit().remove(Prefs.APP_LOCK).commit()
    }

    /** With Require Unlock on, an answer goes through the app, whose lock asks first; else straight from the shade. */
    @Test fun answersGoThroughTheLock() {
        val key = Push.key(ctx, host)
        for (lock in listOf(true, false)) {
            Prefs.of(ctx).edit().putString(Prefs.APP_LOCK, lock.toString()).commit()
            Notifications.show(ctx, seal(key, note()))
            assertEquals(listOf(lock, lock), shown(1).single().actions.map { it.actionIntent.isActivity })
            nm.cancelAll()
            assertEquals(0, shown(0).size)
        }
    }

    @Test fun showsTakesDownAndRefuses() {
        val key = Push.key(ctx, host)
        Notifications.show(ctx, seal(key, note()))
        val n = shown(1).single()
        assertEquals(Notifications.CH_NEEDS_YOU, n.channelId)
        assertEquals(listOf("Deny", "Allow"), n.actions.map { it.title.toString() })

        // Dealt with elsewhere: the computer's silent clear takes it down.
        Notifications.show(ctx, seal(key, JSONObject().put("host", host).put("id", "c_1").put("clear", true)))
        assertEquals(0, shown(0).size)

        // Sealed with another key, or sent long ago: nothing.
        Notifications.show(ctx, seal(ByteArray(32), note()))
        Notifications.show(ctx, seal(key, note { put("at", System.currentTimeMillis() / 1000 - 7200) }))
        Thread.sleep(500) // long enough for one to have come
        assertTrue(nm.activeNotifications.none { it.tag?.startsWith(host) == true })
    }

    /** With the app open, nothing comes for the pane on screen, until you leave it; another pane's comes. */
    @Test fun leavesOutThePaneOnScreen() {
        val key = Push.key(ctx, host)
        val finished = { pane: String -> seal(key, note { put("c", ""); put("grant", ""); put("k", "finished"); put("pane", pane) }) }
        ActivityScenario.launch<MainActivity>(Intent(ctx, MainActivity::class.java).putExtra("sample", true)).use {
            val app = ctx.applicationContext as HammockApplication
            val end = SystemClock.uptimeMillis() + 10_000
            while (!(app.foreground && app.session.model.value != null) && SystemClock.uptimeMillis() < end) Thread.sleep(50)
            val gone = app.session.model.value!!.show("p1")
            Notifications.show(ctx, finished("p1"))
            Thread.sleep(500) // long enough for it to have come
            assertEquals(0, shown(0).size)
            Notifications.show(ctx, finished("p2"))
            assertEquals(1, shown(1).size)
            nm.cancelAll()
            assertEquals(0, shown(0).size)

            gone()
            Notifications.show(ctx, finished("p1"))
            assertEquals(1, shown(1).size)
        }
    }

    /** The app closed in the background before it could go there: it still does, but answers nothing by then. */
    @Test fun whereToGoIsKeptWithoutItsAnswer() {
        val b = Bundle()
        assertNull(OpenRequest.from(b))
        OpenRequest(host, "p1", answer = NotificationAnswer(Notifications.ACTION_PROMPT_ALLOW, host, "c_1", "p1", "k")).into(b)
        assertEquals(OpenRequest(host, "p1"), OpenRequest.from(b))
        OpenRequest(needsYou = true).into(b)
        assertEquals(OpenRequest(needsYou = true), OpenRequest.from(b))
    }
}
