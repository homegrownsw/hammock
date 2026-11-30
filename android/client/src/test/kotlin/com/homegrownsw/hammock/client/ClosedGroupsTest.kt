package com.homegrownsw.hammock.client

import hammock.v1.Hammock.ClosedGroup
import hammock.v1.Hammock.Group
import hammock.v1.Hammock.StateUpdate
import org.junit.Assert.assertEquals
import org.junit.Test

/** Closed Groups from the daemon's updates: kept newest first, as on the Mac and the iPhone. */
class ClosedGroupsTest {
    private fun closed(id: String, at: Long): ClosedGroup =
        ClosedGroup.newBuilder().setGroup(Group.newBuilder().setId(id).setName(id.uppercase())).setClosedUnixMs(at).build()

    private fun ids(l: List<ClosedGroup>) = l.map { it.group.id }

    @Test fun theyAreKeptNewestFirst() {
        var l = mergeClosedGroups(emptyList(), StateUpdate.newBuilder().setFull(true).addClosedGroups(closed("a", 1)).addClosedGroups(closed("b", 2)).build())
        assertEquals(listOf("b", "a"), ids(l))
        l = mergeClosedGroups(l, StateUpdate.newBuilder().addClosedGroups(closed("c", 3)).addForgottenClosedGroupIds("b").build())
        assertEquals(listOf("c", "a"), ids(l))
        // Closed again: it moves to the top.
        l = mergeClosedGroups(l, StateUpdate.newBuilder().addClosedGroups(closed("a", 4)).build())
        assertEquals(listOf("a", "c"), ids(l))
        assertEquals(emptyList<String>(), ids(mergeClosedGroups(l, StateUpdate.newBuilder().setFull(true).build())))
    }
}
