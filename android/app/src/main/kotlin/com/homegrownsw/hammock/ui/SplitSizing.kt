package com.homegrownsw.hammock.ui

import androidx.compose.ui.geometry.Rect
import com.homegrownsw.hammock.client.AgentCatalog
import com.homegrownsw.hammock.client.Workspace
import com.homegrownsw.hammock.client.isLog
import hammock.v1.Hammock.AgentState
import hammock.v1.Hammock.Layout
import hammock.v1.Hammock.PaneKind
import hammock.v1.Hammock.Split

// How the computer shares a split out among its panes, by what each kind wants, for the phone's pictures of a tab: the
// Mac's SplitSizing and PaneWants (HammockKit, which say why), and the TUI's sizing.go. Keep the three alike.

/**
 * What a pane, or a part of a layout, wants along a split, in points: the least it's usable at, what it works best at,
 * whether it puts more room to use, when it gives room up (lower first), and the most it can use.
 */
data class PaneSizeIntent(val min: Float, val want: Float, val grows: Boolean, val yields: Int, val max: Float? = null) {
    companion object {
        fun of(min: Float, want: Float, grows: Boolean, yields: Int, max: Float? = null): PaneSizeIntent {
            val w = maxOf(want, min)
            return PaneSizeIntent(min, w, grows, yields, max?.let { maxOf(it, w) })
        }
    }

    /** Dragged to size: it wants that, and keeps it until everything else beside it is down to its least. */
    fun dragged(size: Float): PaneSizeIntent {
        var to = maxOf(size, min)
        if (max != null) to = minOf(to, max)
        return of(min, to, false, SplitSizing.DRAGGED_YIELDS, max)
    }
}

/** What a pane shows, for what it wants along a split as the computer draws it. */
sealed interface PaneWants {
    data object Terminal : PaneWants
    data object AgentView : PaneWants
    data object Text : PaneWants
    data object Page : PaneWants
    data object Diff : PaneWants
    data object Files : PaneWants
    /** A simulator or device: its screen, framed (its size in points), fitted to the pane's other side. */
    data class Device(val width: Float, val height: Float) : PaneWants
}

object SplitSizing {
    const val DRAGGED_YIELDS = Int.MAX_VALUE
    const val PANE_HEADER = 28f
    const val DEVICE_MARGIN = 16f
    /** A Mac window's content, about: the computer's own isn't known here. */
    const val TYPICAL_WIDTH = 1400f
    const val TYPICAL_HEIGHT = 900f
    /** The Mac's gap between panes. */
    const val FULL_GAP = 6f

    /** A column of terminal text across and a row high, in points, at the Mac's default text size. */
    private const val CELL_W = 8f
    private const val CELL_H = 16f

    private const val AGENT_VIEW = 0
    private const val TERMINAL = 1
    private const val TEXT = 2
    private const val PAGE = 3
    private const val FILES = 4
    private const val DEVICE = 5

    /** A device's screen and frame before its view has said: an iPhone, or a TV. */
    fun deviceShape(platform: String): PaneWants.Device =
        if (platform.endsWith("TV")) PaneWants.Device(1964f, 1124f) else PaneWants.Device(450f, 902f)

    /** What a pane showing [wants] wants along a split running side by side ([horizontal]) or stacked, [cross] long the other way. */
    fun intent(wants: PaneWants, horizontal: Boolean, cross: Float): PaneSizeIntent {
        fun cols(min: Float, want: Float, y: Int, grows: Boolean = true) = PaneSizeIntent.of(min * CELL_W, want * CELL_W, grows, y)
        fun rows(min: Float, want: Float, y: Int) = PaneSizeIntent.of(min * CELL_H + PANE_HEADER, want * CELL_H + PANE_HEADER, true, y)
        return when (wants) {
            PaneWants.Terminal -> if (horizontal) cols(40f, 40f, TERMINAL) else rows(8f, 8f, TERMINAL)
            PaneWants.AgentView -> if (horizontal) cols(32f, 32f, AGENT_VIEW) else rows(8f, 8f, AGENT_VIEW)
            PaneWants.Text -> if (horizontal) cols(50f, 80f, TEXT) else rows(8f, 16f, TEXT)
            PaneWants.Page -> if (horizontal) PaneSizeIntent.of(375f, 640f, true, PAGE) else PaneSizeIntent.of(300f, 600f, true, PAGE)
            PaneWants.Diff -> if (horizontal) cols(100f, 160f, PAGE) else rows(12f, 24f, PAGE)
            PaneWants.Files -> if (horizontal) cols(20f, 32f, FILES, grows = false) else rows(6f, 12f, FILES)
            is PaneWants.Device -> {
                val margin = DEVICE_MARGIN * 2
                if (wants.width <= 0f || wants.height <= 0f) PaneSizeIntent.of(160f, 400f, false, DEVICE)
                else {
                    val fit = if (horizontal) maxOf(cross - PANE_HEADER - margin, 0f) / wants.height * wants.width + margin
                    else maxOf(cross - margin, 0f) / wants.width * wants.height + margin + PANE_HEADER
                    PaneSizeIntent.of(160f, maxOf(fit, 240f), false, DEVICE, maxOf(fit, 240f))
                }
            }
        }
    }

    /**
     * Each child's length along a split of [total] (its gaps left out). [sizes] are the dragged sizes (0: none); weights
     * and sizes of the wrong length count as equal, and none.
     */
    fun lengths(intents: List<PaneSizeIntent>, weights: List<Float>, sizes: List<Float>, total: Float): List<Float> {
        val n = intents.size
        if (n == 0) return emptyList()
        val room = maxOf(total, 0f)
        val w = normalised(weights, n)
        val kids = intents.indices.map { i -> if (sizes.size == n && sizes[i] > 0f) intents[i].dragged(sizes[i]) else intents[i] }
        val growers = kids.indices.filter { kids[it].grows }
        val byHand = draggedApart(growers.map { w[it] })
        // What each starts at: its want, or a grower whose weights were set by hand its least (its share is what it gets).
        val len = kids.map { if (it.grows && byHand) it.min else it.want }.toMutableList()
        val sum = len.sum()
        if (sum <= room) {
            val spare = room - sum
            if (growers.isNotEmpty()) {
                fill(len, growers, w, growers.fold(spare) { a, i -> a + len[i] })
            } else {
                // Nothing grows (a files pane beside a simulator): the room goes to those not dragged to a size, by weight.
                val free = kids.indices.filter { kids[it].yields != DRAGGED_YIELDS }
                val to = free.ifEmpty { kids.indices.toList() }
                val tw = to.sumOf { w[it].toDouble() }.toFloat()
                for (i in to) len[i] += spare * (if (tw > 0f) w[i] / tw else 1f / to.size)
            }
            return len
        }
        var excess = sum - room
        for (rank in kids.map { it.yields }.toSortedSet()) {
            if (excess <= 0f) break
            val group = kids.indices.filter { kids[it].yields == rank }
            val give = group.sumOf { maxOf(len[it] - kids[it].min, 0f).toDouble() }.toFloat()
            if (give <= 0f) continue
            val take = minOf(excess, give)
            for (i in group) len[i] -= maxOf(len[i] - kids[i].min, 0f) * take / give
            excess -= take
        }
        if (excess > 0.5f) {
            val all = len.sum()
            if (all > 0f) for (i in len.indices) len[i] = len[i] * room / all
        }
        return len
    }

    /**
     * What a part of a layout wants along a split running one way ([horizontal]: side by side), [cross] long the other
     * way, with [gap] between panes; [leaf] says it for one pane.
     */
    fun intent(layout: Layout, horizontal: Boolean, cross: Float, gap: Float, leaf: (String, Boolean, Float) -> PaneSizeIntent): PaneSizeIntent =
        when (layout.nodeCase) {
            Layout.NodeCase.PANE_ID -> leaf(layout.paneId, horizontal, cross)
            Layout.NodeCase.SPLIT -> {
                val s = layout.split
                val n = s.childrenCount
                if (n == 0) PaneSizeIntent(0f, 0f, true, 0) else {
                    val gaps = gap * (n - 1)
                    if ((s.direction != Split.Direction.DIRECTION_VERTICAL) == horizontal) {
                        // Along it: one after another.
                        val sizes = if (s.sizesCount == n) s.sizesList else emptyList()
                        val kids = s.childrenList.mapIndexed { i, c ->
                            val k = intent(c, horizontal, cross, gap, leaf)
                            if (sizes.isEmpty() || sizes[i] <= 0f) k else k.dragged(sizes[i])
                        }
                        val max = if (kids.all { it.max != null }) kids.fold(gaps) { a, k -> a + k.max!! } else null
                        PaneSizeIntent.of(kids.fold(gaps) { a, k -> a + k.min }, kids.fold(gaps) { a, k -> a + k.want },
                            kids.any { it.grows }, kids.minOf { it.yields }, max)
                    } else {
                        // Across it: side by side the other way, each its share of cross.
                        val w = normalised(s.weightsList, n)
                        val kids = s.childrenList.mapIndexed { i, c -> intent(c, horizontal, maxOf(cross - gaps, 0f) * w[i], gap, leaf) }
                        val max = if (kids.all { it.max != null }) kids.maxOf { it.max!! } else null
                        PaneSizeIntent.of(kids.maxOf { it.min }, kids.maxOf { it.want }, kids.any { it.grows }, kids.minOf { it.yields }, max)
                    }
                }
            }
            else -> PaneSizeIntent(0f, 0f, true, 0)
        }

    /** Weights for n children: these, normalised, or equal when they don't fit. */
    fun normalised(w: List<Float>, n: Int): List<Float> {
        val total = w.sum()
        if (w.size != n || total <= 0f || !total.isFinite() || w.any { it <= 0f }) return List(n) { 1f / maxOf(n, 1) }
        return w.map { it / total }
    }

    /** Weights someone dragged apart, rather than equal as splits make them. */
    private fun draggedApart(w: List<Float>): Boolean {
        val lo = w.minOrNull() ?: return false
        val hi = w.max()
        return lo > 0f && hi / lo > 1.01f
    }

    /** Shares total among children [of] by weight, none below what it has already (its floor in len). */
    private fun fill(len: MutableList<Float>, of: List<Int>, w: List<Float>, total: Float) {
        val open = of.toMutableList()
        var room = total
        val floor = len.toList()
        while (open.isNotEmpty()) {
            val tw = open.sumOf { w[it].toDouble() }.toFloat()
            val per = if (tw > 0f) room / tw else 0f
            val pinned = open.filter { w[it] * per < floor[it] }
            if (pinned.isEmpty()) {
                for (i in open) len[i] = w[i] * per
                return
            }
            for (i in pinned) {
                len[i] = floor[i]
                room -= floor[i]
            }
            open.removeAll(pinned)
        }
    }
}

/**
 * Each pane's rectangle in [rect], [gap] apart, in the proportions the layout gives them at [fullWidth] by [fullHeight]
 * with panes [fullGap] apart (SplitSizing, each pane's wants from [leaf]).
 */
fun Layout.sizedRects(
    rect: Rect, gap: Float, fullWidth: Float = SplitSizing.TYPICAL_WIDTH, fullHeight: Float = SplitSizing.TYPICAL_HEIGHT,
    fullGap: Float = SplitSizing.FULL_GAP, leaf: (String, Boolean, Float) -> PaneSizeIntent,
): List<Pair<String, Rect>> = sized(rect, gap, Rect(0f, 0f, fullWidth, fullHeight), fullGap, leaf)

private fun Layout.sized(rect: Rect, gap: Float, full: Rect, fullGap: Float, leaf: (String, Boolean, Float) -> PaneSizeIntent): List<Pair<String, Rect>> =
    when (nodeCase) {
        Layout.NodeCase.PANE_ID -> listOf(paneId to rect)
        Layout.NodeCase.SPLIT -> {
            val s = split
            val n = s.childrenCount
            if (n == 0) emptyList() else {
                val side = s.direction != Split.Direction.DIRECTION_VERTICAL
                val fullSpan = (if (side) full.width else full.height) - fullGap * (n - 1)
                val intents = s.childrenList.map { SplitSizing.intent(it, side, if (side) full.height else full.width, fullGap, leaf) }
                val lengths = SplitSizing.lengths(intents, s.weightsList, s.sizesList, fullSpan)
                val sum = lengths.sum()
                val span = maxOf((if (side) rect.width else rect.height) - gap * (n - 1), 0f)
                var at = if (side) rect.left else rect.top
                var fullAt = if (side) full.left else full.top
                val out = ArrayList<Pair<String, Rect>>()
                s.childrenList.forEachIndexed { i, child ->
                    val len = span * (if (sum > 0f) lengths[i] / sum else 1f / n)
                    val r = if (side) Rect(at, rect.top, at + len, rect.bottom) else Rect(rect.left, at, rect.right, at + len)
                    val f = if (side) Rect(fullAt, full.top, fullAt + lengths[i], full.bottom) else Rect(full.left, fullAt, full.right, fullAt + lengths[i])
                    out += child.sized(r, gap, f, fullGap, leaf)
                    at += len + gap
                    fullAt += lengths[i] + fullGap
                }
                out
            }
        }
        else -> emptyList()
    }

/** What a pane shows, as the computer would size it: the phone can't know its own (its text size, a device's frame). */
fun Workspace.paneWants(id: String): PaneWants {
    val p = panes[id] ?: return PaneWants.Terminal
    return when (p.kind) {
        PaneKind.PANE_KIND_SIMULATOR -> SplitSizing.deviceShape(p.devicePlatform)
        PaneKind.PANE_KIND_BROWSER -> PaneWants.Page
        PaneKind.PANE_KIND_DIFF -> PaneWants.Diff
        PaneKind.PANE_KIND_FILES -> PaneWants.Files
        PaneKind.PANE_KIND_EDITOR -> PaneWants.Text
        else -> when {
            p.isLog -> PaneWants.Text
            p.hasAgent() && AgentCatalog.hasAgentView(p.agent.harness, kinds) && p.agent.state != AgentState.AGENT_STATE_EXITED -> PaneWants.AgentView
            else -> PaneWants.Terminal
        }
    }
}

/** Each pane of a layout as a computer's window of the typical size places them, in [rect]: the phone's picture of a tab. */
fun Workspace.macRects(layout: Layout, rect: Rect, gap: Float): List<Pair<String, Rect>> =
    layout.sizedRects(rect, gap) { id, horizontal, cross -> SplitSizing.intent(paneWants(id), horizontal, cross) }
