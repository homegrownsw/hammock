package com.homegrownsw.hammock

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.luminance
import com.homegrownsw.hammock.ui.HammockTheme
import com.homegrownsw.hammock.ui.isDarkBackground
import hammock.v1.Hammock.HostTheme
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test

/** Settings ▸ Theme's choice, the computer's theme and the wallpaper's colours: which one shows. */
class ThemeTest {
    private val wallpaper = HammockTheme(HammockTheme.WALLPAPER, 1L to 2L, 3L to 4L, 5L to 6L, 7L to 8L)
    private val host = HostTheme.newBuilder().setName("Nord").build()

    @Test fun wallpaperWhenPicked() {
        assertSame(wallpaper, HammockTheme.resolve(HammockTheme.WALLPAPER, host, wallpaper))
    }

    @Test fun wallpaperPickedButNoneOnThisPhoneFallsBackToTheComputers() {
        assertEquals("Nord", HammockTheme.resolve(HammockTheme.WALLPAPER, host, null).name)
    }

    @Test fun otherChoicesIgnoreTheWallpaper() {
        assertEquals("Ocean", HammockTheme.resolve("Ocean", host, wallpaper).name)
        assertEquals("Nord", HammockTheme.resolve(HammockTheme.SAME_AS_COMPUTER, host, wallpaper).name)
    }

    @Test fun agentViewSitsOnTheTerminalsBackground() {
        val nord = Color(0xFF2E3440)
        val cs = HammockTheme.default.agentColorScheme(nord)
        assertEquals(nord, cs.surface)
        assertEquals(nord, cs.background)
        // Light text on a dark terminal theme, whatever the app's appearance.
        assertTrue(cs.onSurface.luminance() > 0.5f)
        // Its cards stand off it.
        assertTrue(cs.surfaceContainer.luminance() > nord.luminance())
    }

    @Test fun agentViewOnALightTerminalIsLight() {
        val paper = Color(0xFFFDF6E3)
        val cs = HammockTheme.default.agentColorScheme(paper)
        assertTrue(cs.onSurface.luminance() < 0.2f)
        assertTrue(cs.surfaceContainer.luminance() < paper.luminance())
    }

    @Test fun midTonesSplitWhereTextReadsBest() {
        assertTrue(isDarkBackground(Color(0xFF606060)))
        assertFalse(isDarkBackground(Color(0xFF909090)))
    }
}
