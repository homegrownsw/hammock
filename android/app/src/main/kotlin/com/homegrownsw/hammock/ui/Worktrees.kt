package com.homegrownsw.hammock.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.CallMerge
import androidx.compose.material.icons.automirrored.filled.CallSplit
import androidx.compose.material.icons.filled.Cancel
import androidx.compose.material3.Icon
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import com.homegrownsw.hammock.client.checks
import com.homegrownsw.hammock.client.summary
import hammock.v1.Hammock.PullRequestChecks
import hammock.v1.Hammock.TabGit

/**
 * A tab's git mark: its branch's pull request (open green, merged purple,
 * closed red, as GitHub shows them), or a branch for a worktree; a badge while
 * the pull request's checks fail (a cross) or run (a dot). Status colours, not the theme's: they mean the same as on GitHub whatever the theme.
 */
@Composable
fun GitMark(git: TabGit, quiet: Color) {
    val pr = git.hasPr() && git.pr.number > 0
    val tint = when (if (pr) git.pr.state else "") {
        "open" -> Color(0xFF2DA44E)
        "merged" -> Color(0xFF8250DF)
        "closed" -> ErrorColor
        else -> quiet.copy(alpha = 0.6f)
    }
    val icon = if (pr && git.pr.state == "merged") Icons.AutoMirrored.Filled.CallMerge else Icons.AutoMirrored.Filled.CallSplit
    Box(Modifier.size(14.dp)) {
        Icon(icon, git.summary, Modifier.size(14.dp), tint = tint)
        when (git.checks?.state) {
            PullRequestChecks.State.STATE_FAILING -> Icon(Icons.Default.Cancel, null, tint = ErrorColor,
                modifier = Modifier.align(Alignment.BottomEnd).offset(3.dp, 2.dp).size(9.dp).background(Color.White, CircleShape))
            PullRequestChecks.State.STATE_RUNNING -> Box(Modifier.align(Alignment.BottomEnd).offset(2.dp, 2.dp).size(6.dp).background(Color(0xFFFF9500), CircleShape))
            else -> {}
        }
    }
}
