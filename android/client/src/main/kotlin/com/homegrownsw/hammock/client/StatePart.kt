package com.homegrownsw.hammock.client

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.stateIn

/**
 * A part of a state, as a state of its own: it changes only when that part
 * does. The workspace changes with every pane's state anywhere: a view that
 * shows one part of it collects that part (`remember(model) { model.workspace.part(model.scope) { … } }`).
 */
fun <T, R> StateFlow<T>.part(scope: CoroutineScope, of: (T) -> R): StateFlow<R> =
    map(of).distinctUntilChanged().stateIn(scope, SharingStarted.WhileSubscribed(), of(value))
