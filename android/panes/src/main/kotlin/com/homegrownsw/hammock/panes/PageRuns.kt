package com.homegrownsw.hammock.panes

import android.os.SystemClock
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue

/** How many times a page has been made: again when it stops, but not over and over for one that always does. */
class PageRuns {
    var current by mutableIntStateOf(0)
        private set
    private val restarts = ArrayDeque<Long>()

    /** Starts it again, unless it has been twice in the last minute ([now] in ms). */
    fun again(now: Long): Boolean {
        while (restarts.isNotEmpty() && now - restarts.first() >= 60_000) restarts.removeFirst()
        if (restarts.size >= 2) return false
        restarts.addLast(now)
        current++
        return true
    }
}

/**
 * [make]'s page for [key], made again when its renderer goes (Android takes
 * one back for memory while the app's away): the session sends a page that
 * says it's ready everything it shows. With the app out of sight, once it's back.
 */
@Composable
fun <T> rememberPage(key: Any, page: (T) -> PageBridge, make: () -> T): T {
    val runs = remember(key) { PageRuns() }
    val made = remember(key, runs.current) { make() }
    val stopped = page(made).stopped
    LaunchedEffect(made, stopped) { if (stopped) runs.again(SystemClock.elapsedRealtime()) }
    return made
}
