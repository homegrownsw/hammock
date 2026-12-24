package com.homegrownsw.hammock.ui

import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.MarkEmailRead
import androidx.compose.material.icons.outlined.MarkEmailUnread
import androidx.compose.material.icons.outlined.NotificationsNone
import androidx.compose.material.icons.outlined.NotificationsOff
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.vector.ImageVector
import com.homegrownsw.hammock.client.AppModel
import com.homegrownsw.hammock.client.UnreadMark
import com.homegrownsw.hammock.client.Workspace
import com.homegrownsw.hammock.client.canRemind
import com.homegrownsw.hammock.client.cancelReminderTitle
import com.homegrownsw.hammock.client.remindTimes
import com.homegrownsw.hammock.client.unreadMark

val UnreadMark.icon: ImageVector get() = if (this == UnreadMark.READ) Icons.Outlined.MarkEmailRead else Icons.Outlined.MarkEmailUnread

/** Mark as Unread (or Read) and Remind Me, for a pane's agent, in its menu and its tab's. None while it's at work. */
@Composable
fun UnreadMenuItems(model: AppModel, w: Workspace, paneID: String, icons: Boolean, close: () -> Unit) {
    fun icon(i: ImageVector): (@Composable () -> Unit)? = if (icons) ({ Icon(i, null) }) else null
    w.unreadMark(paneID)?.let { mark ->
        DropdownMenuItem(text = { Text(mark.title) }, leadingIcon = icon(mark.icon), onClick = { close(); model.mark(paneID, mark) })
    }
    if (!w.canRemind(paneID)) return
    // (No submenus in Material's menus.)
    for (t in remindTimes()) {
        DropdownMenuItem(text = { Text("Remind Me ${if (t.title == "In 1 Hour") "in 1 Hour" else t.title}") }, leadingIcon = icon(Icons.Outlined.NotificationsNone),
            onClick = {
                close()
                // (Its time afresh: a menu can be older than its tap.)
                remindTimes().firstOrNull { it.title == t.title }?.let { model.remind(paneID, it.at.toInstant().toEpochMilli()) }
            })
    }
    w.cancelReminderTitle(paneID)?.let { cancel ->
        DropdownMenuItem(text = { Text(cancel) }, leadingIcon = icon(Icons.Outlined.NotificationsOff), onClick = { close(); model.cancelReminder(paneID) })
    }
}
