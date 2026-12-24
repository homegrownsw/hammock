package com.homegrownsw.hammock.ui

import androidx.compose.runtime.saveable.SaverScope
import com.homegrownsw.hammock.client.Workspace
import hammock.v1.Hammock
import org.junit.Assert.assertEquals
import org.junit.Test

/** Where the app is, through being killed in the background: kept, but for what's closed since. */
class NavTest {
    @Test fun keptAndRestored() {
        val nav = Nav(Dest.Groups)
        nav.open("tab:t1")
        nav.push("schedule:s1")
        val kept = with(Nav.Saver) { SaverScope { true }.save(nav) }!!
        val back = Nav.Saver.restore(kept)!!
        assertEquals(Dest.Groups, back.dest)
        assertEquals(listOf("tab:t1", "schedule:s1"), back.stack.toList())
    }

    @Test fun closedPlacesGo() {
        val w = Workspace(
            tabs = mapOf("t1" to Hammock.Tab.newBuilder().setId("t1").build()),
            panes = mapOf("p1" to Hammock.Pane.newBuilder().setId("p1").build()),
        )
        val nav = Nav(Dest.Sessions, listOf("schedules", "schedule:gone", "tab:t1", "tab:gone", "pane:p1", "pane:gone"))
        nav.prune(w)
        assertEquals(listOf("schedules", "tab:t1", "pane:p1"), nav.stack.toList())
    }
}
