package com.homegrownsw.hammock.client

import hammock.v1.Hammock.DiffInfo
import hammock.v1.Hammock.EditorInfo
import hammock.v1.Hammock.FilesInfo
import hammock.v1.Hammock.Pane
import hammock.v1.Hammock.PaneKind
import org.junit.Assert.assertEquals
import org.junit.Test

/** What Copy Path uses for each kind of pane, as on the Mac and the iPhone. */
class PanePathsTest {
    private fun pane(kind: PaneKind, edit: Pane.Builder.() -> Unit = {}): Pane =
        Pane.newBuilder().setId("p").setKind(kind).setCwd("/Users/me").apply(edit).build()

    @Test fun eachKindHasItsOwnPath() {
        assertEquals(listOf("/Users/me"), pane(PaneKind.PANE_KIND_TERMINAL).paths)
        assertEquals(listOf("/Users/me/app/a.go"), pane(PaneKind.PANE_KIND_EDITOR) { editor = EditorInfo.newBuilder().setPath("/Users/me/app/a.go").build() }.paths)
        assertEquals(listOf("/Users/me/app"), pane(PaneKind.PANE_KIND_DIFF) { diff = DiffInfo.newBuilder().setRepo("/Users/me/app").build() }.paths)
        assertEquals(emptyList<String>(), pane(PaneKind.PANE_KIND_BROWSER).paths)
        assertEquals(emptyList<String>(), pane(PaneKind.PANE_KIND_EDITOR).paths)
    }

    @Test fun aFilesPaneHasItsSelectionElseItsFolder() {
        assertEquals(listOf("/Users/me/app"), pane(PaneKind.PANE_KIND_FILES) { files = FilesInfo.newBuilder().setRoot("/Users/me/app").build() }.paths)
        val picked = pane(PaneKind.PANE_KIND_FILES) { files = FilesInfo.newBuilder().setRoot("/Users/me/app").addSelected("/Users/me/app/a").addSelected("/Users/me/app/b").build() }
        assertEquals(listOf("/Users/me/app/a", "/Users/me/app/b"), picked.paths)
    }
}
