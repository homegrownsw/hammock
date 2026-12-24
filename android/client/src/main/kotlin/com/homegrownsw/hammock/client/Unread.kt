package com.homegrownsw.hammock.client

import hammock.v1.Hammock.AgentState
import hammock.v1.Hammock.AttentionItem
import hammock.v1.Hammock.Pane
import java.time.Instant
import java.time.LocalTime
import java.time.ZonedDateTime
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.time.temporal.ChronoUnit
import java.util.Locale

// Mark as Unread, Mark as Read and Remind Me: whether you've seen what an agent finished, set
// without going to its pane (MarkAgent; the daemon's unread.go). As HammockKit's Unread.swift.

/** A time Remind Me offers, in this phone's time. */
data class RemindTime(val title: String, val at: ZonedDateTime)

/** In an hour, this evening (18:00, until then) and tomorrow morning (09:00). */
fun remindTimes(now: ZonedDateTime = ZonedDateTime.now()): List<RemindTime> = listOfNotNull(
    RemindTime("In 1 Hour", now.plusHours(1)),
    now.toLocalDate().atTime(18, 0).atZone(now.zone).takeIf { it.isAfter(now) }?.let { RemindTime("This Evening", it) },
    RemindTime("Tomorrow Morning", now.toLocalDate().plusDays(1).atTime(LocalTime.of(9, 0)).atZone(now.zone)),
)

/** Which way an agent can be marked now. */
enum class UnreadMark(val title: String, val short: String) { READ("Mark as Read", "Read"), UNREAD("Mark as Unread", "Unread") }

/**
 * What marking the pane's agent does: as read while it's in Finished or Needs You, else as unread.
 * Null while it's at work, for one waiting for you already in Needs You (that goes once it's
 * answered), and in a Group you only watch.
 */
fun Workspace.unreadMark(paneID: String): UnreadMark? {
    val p = markable(paneID) ?: return null
    val listed = attention.any { it.paneId == paneID }
    return when (p.agent.state) {
        AgentState.AGENT_STATE_IDLE -> if (listed || !p.agent.seen) UnreadMark.READ else UnreadMark.UNREAD
        AgentState.AGENT_STATE_ERRORED -> if (listed) UnreadMark.READ else UnreadMark.UNREAD
        else -> if (listed) null else UnreadMark.UNREAD
    }
}

/** Whether you can be reminded of the pane's agent: not of one on someone else's computer, whose reminders are theirs. */
fun Workspace.canRemind(paneID: String): Boolean =
    markable(paneID) != null && groupOfPane(paneID)?.let { !it.isRemote || it.isOnLinkedComputer } == true

/** "Cancel Reminder (tomorrow at 09:00)", for an agent with one. */
fun Workspace.cancelReminderTitle(paneID: String, now: ZonedDateTime = ZonedDateTime.now(), locale: Locale = Locale.getDefault()): String? {
    val a = panes[paneID]?.agent ?: return null
    if (!a.hasReminder() || !canRemind(paneID)) return null
    return "Cancel Reminder (${whenLabel(a.reminder.atUnixMs, now, locale)})"
}

private fun Workspace.markable(paneID: String): Pane? {
    val p = panes[paneID]?.takeIf { it.hasAgent() } ?: return null
    val g = groupOfPane(paneID) ?: return null
    if (!g.canDrive || g.offline) return null
    return when (p.agent.state) {
        AgentState.AGENT_STATE_IDLE, AgentState.AGENT_STATE_ERRORED -> p
        AgentState.AGENT_STATE_NEEDS_INPUT -> p.takeIf { !it.exited }
        else -> null
    }
}

/** A time to come, in this phone's time: "at 15:01", "tomorrow at 09:00", "Thursday at 10:00", "3 Dec at 10:00". */
fun whenLabel(unixMs: Long, now: ZonedDateTime = ZonedDateTime.now(), locale: Locale = Locale.getDefault()): String {
    val at = Instant.ofEpochMilli(unixMs).atZone(now.zone)
    val time = at.format(DateTimeFormatter.ofLocalizedTime(FormatStyle.SHORT).withLocale(locale))
    val days = ChronoUnit.DAYS.between(now.toLocalDate(), at.toLocalDate())
    return when {
        days <= 0 -> "at $time"
        days == 1L -> "tomorrow at $time"
        days <= 6 -> "${at.format(DateTimeFormatter.ofPattern("EEEE", locale))} at $time"
        else -> "${at.format(DateTimeFormatter.ofPattern("d MMM", locale))} at $time"
    }
}

/** What a pane's notices call its agent or program, as HammockKit's do. */
internal val Pane?.who: String get() =
    this?.displayName?.replace(Regex("['’]?\\p{L}+")) { it.value.lowercase().replaceFirstChar(Char::uppercase) } ?: "Agent"

/** What a notice about an agent says, as the daemon's pushes do (internal/daemon/notice.go). */
internal fun AttentionItem.noticeBody(who: String): String = (if (reminder) "Reminder: " else "") + when (state) {
    AgentState.AGENT_STATE_NEEDS_INPUT -> if (question) "$who asks: $summary" else summary.ifEmpty { "$who needs your input" }
    AgentState.AGENT_STATE_IDLE -> if (summary.isEmpty()) "$who finished" else "$who: $summary"
    AgentState.AGENT_STATE_ERRORED -> if (summary.isEmpty()) "$who hit an error" else "$who $summary"
    else -> summary
}
