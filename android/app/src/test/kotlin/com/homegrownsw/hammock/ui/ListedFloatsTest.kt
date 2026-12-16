package com.homegrownsw.hammock.ui

import hammock.v1.Hammock
import org.junit.Assert.assertEquals
import org.junit.Test

/** The order the strip lists a tab's floats in: where each was, whatever the computer's stacking order does. */
class ListedFloatsTest {
    /** Floats stacked back to front in this order, listed after [previous]. */
    private fun listed(stacked: List<String>, previous: List<String>) =
        listedFloats(stacked.map { Hammock.FloatingPane.newBuilder().setPaneId(it).build() }, previous).map { it.paneId }

    @Test fun firstSeenFrontFirst() = assertEquals(listOf("c", "b", "a"), listed(listOf("a", "b", "c"), emptyList()))

    @Test fun raisingOneKeepsItsPlace() = assertEquals(listOf("b", "a"), listed(listOf("b", "a"), listOf("b", "a")))

    @Test fun newOnesGoAfterAndGoneOnesLeave() = assertEquals(listOf("b", "c", "d"), listed(listOf("b", "d", "c"), listOf("a", "b", "c")))
}
