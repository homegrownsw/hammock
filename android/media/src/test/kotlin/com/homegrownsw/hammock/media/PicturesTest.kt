package com.homegrownsw.hammock.media

import org.junit.Assert.assertEquals
import org.junit.Test

class PicturesTest {
    @Test fun anIPadScreenshotInAPhonesPaneIsHalved() {
        // 2064×2752 px fitted into 1000×1600: shown at about 0.48, so half is still big enough.
        assertEquals(2, sampleSize(2064, 2752, 1000, 1600))
    }

    @Test fun aSmallViewTakesAQuarter() {
        assertEquals(4, sampleSize(2064, 2752, 400, 600))
    }

    @Test fun neverSmallerThanItsShown() {
        // Shown at 0.6: half would be blurry.
        assertEquals(1, sampleSize(1000, 2000, 600, 1600))
    }

    @Test fun theNarrowerFitDecides() {
        // Wide box, short: the height decides (shown at 0.25).
        assertEquals(4, sampleSize(1000, 2000, 5000, 500))
    }

    @Test fun fullSizeUntilTheViewIsMeasured() {
        assertEquals(1, sampleSize(2064, 2752, 0, 0))
        assertEquals(1, sampleSize(0, 0, 1000, 1000))
    }
}
