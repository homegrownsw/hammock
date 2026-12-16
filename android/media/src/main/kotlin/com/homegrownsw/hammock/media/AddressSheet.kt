package com.homegrownsw.hammock.media

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Checkbox
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.homegrownsw.hammock.client.AppModel
import com.homegrownsw.hammock.client.isRemote
import hammock.v1.Hammock
import kotlinx.coroutines.launch

// A browser pane's address bar on the phone, shown when asked for (the
// page's Address button): its address to change, the Group's pages you
// visit most, and as you type, those you've been to that match, the first
// filled in. As the iPhone's (AddressSheet.swift, BrowserHistory.swift).

/** The pages in a Group's history matching [text], best first ("": the most visited); none if it can't be asked. */
suspend fun AppModel.browserHistory(groupID: String, text: String, limit: Int = 8): List<Hammock.BrowserHistoryEntry> = try {
    call { setBrowserHistoryQuery(Hammock.BrowserHistoryQuery.newBuilder().setGroupId(groupID).setText(text).setLimit(limit)) }
        .browserHistory.entriesList
} catch (_: Exception) {
    emptyList()
}

/** Clears a Group's browsing data; throws the daemon's reason. */
suspend fun AppModel.clearBrowsingData(groupID: String, history: Boolean, cookies: Boolean, cache: Boolean) {
    call { setClearBrowsingData(Hammock.ClearBrowsingData.newBuilder().setGroupId(groupID).setHistory(history).setCookies(cookies).setCache(cache)) }
}

object AddressCompletion {
    /** A page's address as the address bar completes and shows it: without its scheme and www. */
    fun display(url: String): String {
        var s = url
        for (p in listOf("https://", "http://", "file://")) if (s.startsWith(p)) { s = s.removePrefix(p); break }
        return s.removePrefix("www.")
    }

    /**
     * What the address bar shows for [typed]: it, then the rest of the first address of [urls]
     * that starts with it, up to the end of its site until that's typed. Null when none does,
     * or [typed] is words (a search).
     */
    fun complete(typed: String, urls: List<String>): String? {
        if (typed.isEmpty() || typed.any { it.isWhitespace() }) return null
        for (u in urls) {
            for (c in listOf(display(u), u)) {
                if (!c.startsWith(typed, ignoreCase = true)) continue
                var candidate = c
                val site = candidate.indexOf("://").let { if (it < 0) 0 else it + 3 }
                val slash = candidate.indexOf('/', site)
                if (slash >= typed.length) candidate = candidate.substring(0, slash + 1)
                if (candidate.length <= typed.length) return null
                return typed + candidate.substring(typed.length)
            }
        }
        return null
    }

    /** The address to go to for [text] when it's a page of [urls] or its site (as complete fills it in), with its own scheme. */
    fun url(text: String, urls: List<String>): String? {
        for (u in urls) {
            val d = display(u)
            if (d.equals(text, ignoreCase = true) || (text.endsWith("/") && d.startsWith(text, ignoreCase = true))) {
                return u.substring(0, u.length - d.length) + text
            }
        }
        return null
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AddressSheet(model: AppModel, pane: Hammock.Pane, onDismiss: () -> Unit) {
    val group = remember(pane.id) { model.workspace.value.groupOfPane(pane.id) }
    val pageURL = if (pane.url == "about:blank") "" else pane.url
    var field by remember { mutableStateOf(TextFieldValue(pageURL, TextRange(0, pageURL.length))) }
    var typed by remember { mutableStateOf("") } // what was typed, not filled in
    var grew by remember { mutableStateOf(false) } // added to (not deleted from): filled in once found
    var entries by remember { mutableStateOf(emptyList<Hammock.BrowserHistoryEntry>()) }
    var clearing by remember { mutableStateOf(false) }
    val focus = remember { FocusRequester() }

    fun go(url: String) {
        if (url.isBlank()) return
        model.navigate(pane.id, "load", url)
        onDismiss()
    }

    // Looked up as it's typed; the first match filled in, selected, when it grew.
    LaunchedEffect(typed) {
        val found = group?.let { model.browserHistory(it.id, typed) } ?: emptyList()
        entries = found
        if (grew && field.text == typed) {
            AddressCompletion.complete(typed, found.map { it.url })?.let { field = TextFieldValue(it, TextRange(typed.length, it.length)) }
        }
    }
    LaunchedEffect(Unit) { focus.requestFocus() }

    ModalBottomSheet(onDismissRequest = onDismiss, sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)) {
        Column(Modifier.imePadding()) {
            Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp), verticalAlignment = Alignment.CenterVertically) {
                OutlinedTextField(
                    value = field,
                    onValueChange = { v ->
                        if (v.text != field.text) {
                            // Deleting (the part filled in, say) isn't filled in again.
                            grew = v.text.length > typed.length && v.text.startsWith(typed, ignoreCase = true)
                            typed = v.text
                        }
                        field = v
                    },
                    placeholder = { Text("Search or enter address") },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, imeAction = ImeAction.Go, autoCorrectEnabled = false),
                    keyboardActions = KeyboardActions(onGo = { go(AddressCompletion.url(field.text, entries.map { it.url }) ?: field.text) }),
                    modifier = Modifier.weight(1f).focusRequester(focus),
                )
            }
            Text(
                if (typed.isEmpty()) "Frequently visited" else "Suggestions",
                style = MaterialTheme.typography.labelLarge,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(start = 24.dp, top = 16.dp, bottom = 4.dp),
            )
            LazyColumn {
                items(entries) { e ->
                    val address = AddressCompletion.display(e.url)
                    Column(Modifier.fillMaxWidth().clickable { go(e.url) }.padding(horizontal = 24.dp, vertical = 10.dp)) {
                        Text(e.title.ifEmpty { address }, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        if (e.title.isNotEmpty()) {
                            Text(address, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
                                maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                    }
                }
            }
            if (group != null && !group.isRemote) {
                TextButton(onClick = { clearing = true }, modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp)) {
                    Text("Clear browsing data…")
                }
            }
        }
    }
    if (clearing && group != null) ClearBrowsingDataDialog(model, group.id) { clearing = false }
}

/** What of a Group's browsing data to clear, and Clear. */
@Composable
fun ClearBrowsingDataDialog(model: AppModel, groupID: String, onDismiss: () -> Unit) {
    var history by remember { mutableStateOf(true) }
    var cookies by remember { mutableStateOf(true) }
    var cache by remember { mutableStateOf(true) }
    var busy by remember { mutableStateOf(false) }
    var failure by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    @Composable
    fun option(label: String, on: Boolean, set: (Boolean) -> Unit) {
        Row(Modifier.fillMaxWidth().clickable(enabled = !busy) { set(!on) }, verticalAlignment = Alignment.CenterVertically) {
            Checkbox(on, set, enabled = !busy)
            Text(label)
        }
    }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("Clear browsing data") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                option("History", history) { history = it }
                option("Cookies and site data", cookies) { cookies = it }
                option("Cached images and files", cache) { cache = it }
                if (cookies) Text("Signs you out of websites in this Group.", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                failure?.let { Text(it, color = MaterialTheme.colorScheme.error) }
            }
        },
        confirmButton = {
            TextButton(enabled = !busy && (history || cookies || cache), onClick = {
                busy = true
                failure = null
                scope.launch {
                    try {
                        model.clearBrowsingData(groupID, history, cookies, cache)
                        model.showToast("Browsing data cleared")
                        onDismiss()
                    } catch (e: Exception) {
                        failure = e.message
                        busy = false
                    }
                }
            }) { Text("Clear") }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel") } },
    )
}
