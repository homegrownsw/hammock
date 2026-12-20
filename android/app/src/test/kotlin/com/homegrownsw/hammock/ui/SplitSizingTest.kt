package com.homegrownsw.hammock.ui

import androidx.compose.ui.geometry.Rect
import hammock.v1.Hammock.Layout
import hammock.v1.Hammock.Split
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Test
import kotlin.math.roundToInt

/** The computer's split sizing, for the phone's pictures of a tab: the same cases as HammockKit's SplitSizingTests. */
class SplitSizingTest {
    private val agent = PaneSizeIntent.of(300f, 650f, true, 0)
    private val terminal = PaneSizeIntent.of(580f, 720f, true, 1)
    private val diff = PaneSizeIntent.of(720f, 1300f, true, 3)
    private val files = PaneSizeIntent.of(150f, 230f, false, 4)
    private val sim = PaneSizeIntent.of(160f, 400f, false, 5, max = 400f)

    private fun lengths(i: List<PaneSizeIntent>, total: Float, weights: List<Float> = emptyList(), sizes: List<Float> = emptyList()) =
        SplitSizing.lengths(i, weights, sizes, total).map { (it * 10).roundToInt() / 10f }

    @Test fun aSimulatorTakesItsWidthAndTheTerminalTheRest() {
        assertEquals(listOf(850f, 400f), lengths(listOf(terminal, sim), 1250f))
        // A wider window: only the terminal grows.
        assertEquals(listOf(1600f, 400f), lengths(listOf(terminal, sim), 2000f))
    }

    @Test fun panesThatGrowShareTheRestEvenly() {
        assertEquals(listOf(800f, 800f, 400f), lengths(listOf(terminal, terminal, sim), 2000f))
        // Each still gets what it wants: the diff its width, the agent the rest.
        assertEquals(listOf(1100f, 1300f), lengths(listOf(agent, diff), 2400f))
        assertEquals(listOf(1500f, 1500f), lengths(listOf(agent, diff), 3000f))
    }

    @Test fun shortOfRoomTheAgentGivesWayFirstThenTheTerminal() {
        // The diff keeps its width while the agent can still give.
        assertEquals(listOf(350f, 1300f), lengths(listOf(agent, diff), 1650f))
        // Down to its least, the diff gives the rest.
        assertEquals(listOf(300f, 1200f), lengths(listOf(agent, diff), 1500f))
        // A plain terminal stops at its least before the diff gives.
        assertEquals(listOf(580f, 1300f), lengths(listOf(terminal, diff), 1880f))
        // The simulator gives way last.
        assertEquals(listOf(580f, 320f), lengths(listOf(terminal, sim), 900f))
        // Short even of everyone's least: all shrink alike.
        assertEquals(listOf(290f, 80f), lengths(listOf(terminal, sim), 370f))
    }

    @Test fun weightsDraggedApartAreShares() {
        assertEquals(listOf(580f, 1420f), lengths(listOf(terminal, terminal), 2000f, weights = listOf(0.25f, 0.75f)))
        assertEquals(listOf(800f, 2400f), lengths(listOf(terminal, terminal), 3200f, weights = listOf(0.25f, 0.75f)))
    }

    @Test fun aDraggedSizeIsKeptUntilItWouldSqueezeOthers() {
        assertEquals(listOf(1000f, 500f), lengths(listOf(terminal, files), 1500f, sizes = listOf(0f, 500f)))
        // The terminal gives way to its least first...
        assertEquals(listOf(580f, 420f), lengths(listOf(terminal, files), 1000f, sizes = listOf(0f, 500f)))
        // A simulator can't be dragged past what it can use.
        assertEquals(listOf(1100f, 400f), lengths(listOf(terminal, sim), 1500f, sizes = listOf(0f, 900f)))
    }

    @Test fun withNothingToGrowTheRoomGoesToWhatWasntDragged() {
        assertEquals(listOf(415f, 585f), lengths(listOf(files, sim), 1000f))
        assertEquals(listOf(300f, 700f), lengths(listOf(files, sim), 1000f, sizes = listOf(300f, 0f)))
    }

    private fun pane(id: String) = Layout.newBuilder().setPaneId(id).build()

    private fun split(direction: Split.Direction, vararg ids: String) = Layout.newBuilder().setSplit(
        Split.newBuilder().setDirection(direction).addAllChildren(ids.map(::pane)).addAllWeights(ids.map { 1f / ids.size }),
    ).build()

    @Test fun aPartOfALayoutWantsWhatItsPanesDo() {
        val tree = split(Split.Direction.DIRECTION_VERTICAL, "sim", "files")
        val leaf = { id: String, _: Boolean, _: Float -> if (id == "sim") sim else files }
        // Stacked, across a side-by-side split: as wide as the widest, and it doesn't grow.
        val across = SplitSizing.intent(tree, horizontal = true, cross = 1000f, gap = 1f, leaf = leaf)
        assertEquals(400f, across.want)
        assertFalse(across.grows)
        // Along a stacked split: the two one after the other.
        val along = SplitSizing.intent(tree, horizontal = false, cross = 1000f, gap = 1f, leaf = leaf)
        assertEquals(631f, along.want)
        assertEquals(311f, along.min)
    }

    @Test fun anIPhoneSimulatorWantsItsScreenFittedToThePanesHeight() {
        val phone = SplitSizing.intent(SplitSizing.deviceShape("iOS"), horizontal = true, cross = 900f)
        // 900 high, less the header and margins: 840 of a 902-point-high device, 450 wide, and the margins back.
        assertEquals(840f / 902f * 450f + 32f, phone.want, 0.01f)
        assertEquals(phone.want, phone.max!!, 0.001f)
        assertFalse(phone.grows)
        assertEquals(320f, SplitSizing.intent(PaneWants.Terminal, horizontal = true, cross = 900f).want)
    }

    @Test fun aPictureOfATabHasTheSharesTheComputerGivesItsPanes() {
        val tree = split(Split.Direction.DIRECTION_HORIZONTAL, "term", "sim")
        val leaf = { id: String, horizontal: Boolean, cross: Float ->
            SplitSizing.intent(if (id == "sim") SplitSizing.deviceShape("iOS") else PaneWants.Terminal, horizontal, cross)
        }
        // At 1400 by 900, 6 apart, the simulator takes its screen's width and the terminal the rest; drawn 144 wide, 4 apart.
        val rects = tree.sizedRects(Rect(0f, 0f, 144f, 90f), 4f, leaf = leaf).toMap()
        val simWidth = (840f / 902f * 450f + 32f) / 1394f * 140f
        assertEquals(simWidth, rects.getValue("sim").width, 0.01f)
        assertEquals(140f - simWidth, rects.getValue("term").width, 0.01f)
        assertEquals(140f - simWidth + 4f, rects.getValue("sim").left, 0.01f)
        assertEquals(90f, rects.getValue("sim").height, 0.001f)
    }
}
