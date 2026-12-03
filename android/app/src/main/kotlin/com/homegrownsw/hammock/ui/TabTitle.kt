package com.homegrownsw.hammock.ui

import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.tween
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.style.TextOverflow
import com.homegrownsw.hammock.client.Workspace
import hammock.v1.Hammock.Tab

/**
 * A tab's title that types itself in when Hammock names the tab on its own (an agent's session title, a
 * branch): each letter fades in, left to right. Only a change seen while it's on screen animates, not
 * opening the list or a name someone gave the tab. Off with the system's animations (Compose scales them).
 */
@Composable
fun TabTitle(w: Workspace, tab: Tab, style: TextStyle, modifier: Modifier = Modifier) {
    val title = w.title(tab)
    val progress = remember { Animatable(1f) }
    var last by remember { mutableStateOf(tab.id to tab.autoName) }
    LaunchedEffect(tab.id, tab.autoName) {
        val old = last
        last = tab.id to tab.autoName
        if (old.first == tab.id && old.second != tab.autoName && tab.autoName.isNotEmpty() && title == tab.autoName) {
            progress.snapTo(0f)
            progress.animateTo(1f, tween((title.length * 40).coerceIn(350, 1100), easing = LinearEasing))
        }
    }
    val base = style.color.takeOrElse(LocalContentColor.current)
    Text(typed(title, progress.value, base), modifier, style = style, maxLines = 1, overflow = TextOverflow.Ellipsis)
}

/** How many letters the fade spans. */
private const val EDGE = 5f

private fun Color.takeOrElse(other: Color) = if (this != Color.Unspecified) this else other

/** `text` with the letters before `progress` (0 to 1 along it) shown, those at its edge fading in. */
private fun typed(text: String, progress: Float, color: Color): AnnotatedString {
    if (progress >= 1f) return AnnotatedString(text)
    val head = progress * (text.length + EDGE)
    return buildAnnotatedString {
        append(text)
        text.indices.forEach { i ->
            val shown = ((head - i) / EDGE).coerceIn(0f, 1f)
            if (shown < 1f) addStyle(SpanStyle(color = color.copy(alpha = color.alpha * shown)), i, i + 1)
        }
    }
}
