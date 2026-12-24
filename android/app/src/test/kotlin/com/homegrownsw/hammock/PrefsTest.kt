package com.homegrownsw.hammock

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class PrefsTest {
    @Test fun aSwitchIsItsDefaultUntilSet() {
        assertTrue(Prefs.flag(null, true))
        assertFalse(Prefs.flag(null, false))
        assertTrue(Prefs.flag("true", false))
        assertFalse(Prefs.flag("false", true))
    }
}
