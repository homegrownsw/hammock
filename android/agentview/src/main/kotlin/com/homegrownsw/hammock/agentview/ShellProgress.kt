package com.homegrownsw.hammock.agentview

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Cancel
import androidx.compose.material.icons.filled.CheckCircle
import androidx.compose.material.icons.outlined.Circle
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.homegrownsw.hammock.client.elapsedString
import hammock.v1.Hammock.AgentShellProcess
import hammock.v1.Hammock.AgentShellProgress
import hammock.v1.Hammock.AgentShellStep
import kotlinx.coroutines.delay

/** Above a background shell's output: its command's steps, which one it's on, and the processes running now. */
@Composable
internal fun ShellProgressView(progress: AgentShellProgress) {
    val steps = progress.stepsList
    val running = steps.firstOrNull { it.state == AgentShellStep.State.STATE_RUNNING }
    if (steps.size < 2 && progress.processesCount == 0 && running?.filtersCount?.let { it > 0 } != true) return
    // Ticks each second, for the times shown.
    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(Unit) { while (true) { delay(1000); now = System.currentTimeMillis() } }
    Surface(tonalElevation = 2.dp, modifier = Modifier.fillMaxWidth()) {
        Column {
            Column(
                Modifier.heightIn(max = 260.dp).verticalScroll(rememberScrollState()).padding(horizontal = 18.dp, vertical = 10.dp),
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                if (steps.size > 1) {
                    steps.forEach { s ->
                        StepRow(s, now)
                        if (s.state == AgentShellStep.State.STATE_RUNNING) Now(progress, s, now)
                    }
                } else steps.firstOrNull()?.let { Now(progress, it, now) }
            }
            HorizontalDivider()
        }
    }
}

@Composable
private fun StepRow(step: AgentShellStep, now: Long) {
    val c = LocalAgentColors.current
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Box(Modifier.size(16.dp), contentAlignment = Alignment.Center) {
            when (step.state) {
                AgentShellStep.State.STATE_RUNNING -> CircularProgressIndicator(Modifier.size(12.dp), strokeWidth = 1.5.dp)
                AgentShellStep.State.STATE_DONE -> Icon(Icons.Filled.CheckCircle, "Done", tint = c.secondary, modifier = Modifier.size(14.dp))
                AgentShellStep.State.STATE_FAILED -> Icon(Icons.Filled.Cancel, "Failed", tint = c.removed, modifier = Modifier.size(14.dp))
                else -> Icon(Icons.Outlined.Circle, "Not started", tint = c.tertiary, modifier = Modifier.size(14.dp))
            }
        }
        val color = when (step.state) {
            AgentShellStep.State.STATE_PENDING -> c.tertiary
            AgentShellStep.State.STATE_RUNNING -> MaterialTheme.colorScheme.onSurface
            else -> c.secondary
        }
        Text(step.text, style = codeTextStyle(0.85f), color = color, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
        if (step.state == AgentShellStep.State.STATE_RUNNING) {
            val time = elapsedString(step.startedUnixMs, now)
            Text(listOf(step.detail, time).filter { it.isNotEmpty() }.joinToString("  "), style = MaterialTheme.typography.labelSmall, color = c.secondary, maxLines = 1)
        }
    }
}

/** Under the running step: what it's running, and whether its output is held up by a pipe. */
@Composable
private fun Now(progress: AgentShellProgress, step: AgentShellStep, now: Long) {
    val c = LocalAgentColors.current
    Column(Modifier.padding(start = 24.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
        progress.processesList.forEach { ProcessRow(it, now) }
        if (step.state == AgentShellStep.State.STATE_RUNNING && step.filtersCount > 0) {
            Text(
                "Piped through ${pipedList(step.filtersList)}, so its output may only show when this step ends.",
                style = MaterialTheme.typography.bodySmall, color = c.secondary, modifier = Modifier.padding(top = 2.dp),
            )
        }
    }
}

@Composable
private fun ProcessRow(p: AgentShellProcess, now: Long) {
    val c = LocalAgentColors.current
    Row(Modifier.padding(start = (12 * p.depth).dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        Text(
            if (p.count > 1) "${p.command} ×${p.count}" else p.command,
            style = codeTextStyle(0.8f), color = c.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f),
        )
        Text("${p.cpuPercent}%  ${elapsedString(p.startedUnixMs, now)}", style = MaterialTheme.typography.labelSmall, color = c.tertiary, maxLines = 1)
    }
}

internal fun pipedList(names: List<String>): String =
    if (names.size < 2) names.joinToString("") else names.dropLast(1).joinToString(", ") + " and " + names.last()
