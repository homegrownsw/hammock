package com.homegrownsw.hammock.client

import hammock.v1.Hammock.DeviceDriver
import hammock.v1.Hammock.DeviceSetup
import hammock.v1.Hammock.GrantRequest
import hammock.v1.Hammock.Pane
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

class DevicePaneTest {
    @Test fun lengths() {
        assertEquals("15 min", durationText(15))
        assertEquals("1 hour", durationText(60))
        assertEquals("4 hours", durationText(240))
        assertEquals("1 hr 30 min", durationText(90))
        assertEquals("Allow for 15 min", allowForText(15))
    }

    @Test fun timedGrants() {
        assertFalse(GrantRequest.getDefaultInstance().isTimed)
        assertTrue(GrantRequest.newBuilder().addAllMinutes(listOf(15, 60, 240)).build().isTimed)
    }

    @Test fun driver() {
        val now = 1_000_000L
        assertNull(Pane.getDefaultInstance().driverText(now))
        val driven = Pane.newBuilder().setDevicePhysical(true)
            .setDeviceDriver(DeviceDriver.newBuilder().setWho("Claude in Web ▸ api").setExpiresUnixMs(now + 11 * 60_000 + 5_000)).build()
        assertEquals("Claude in Web ▸ api is using this device · 12 min left", driven.driverText(now))
        // Past its time (until the computer says it's over): still a minute, never none or less.
        assertEquals("Claude in Web ▸ api is using this device · 1 min left", driven.driverText(now + 20 * 60_000))
    }

    @Test fun status() {
        assertNull(Pane.newBuilder().setDevicePhysical(true).build().deviceStatusText)
        assertEquals("Not connected", Pane.newBuilder().setDeviceNote("Not connected").setDeviceSetup(DeviceSetup.newBuilder().setStep("error")).build().deviceStatusText)
        for (step in listOf("team", "building", "starting", "error")) {
            assertEquals("Setting up on your Mac…", Pane.newBuilder().setDeviceSetup(DeviceSetup.newBuilder().setStep(step).setDetail("x")).build().deviceStatusText)
        }
        assertEquals("Enter your passcode", Pane.newBuilder().setDeviceSetup(DeviceSetup.newBuilder().setStep("automation").setDetail("Enter your passcode")).build().deviceStatusText)
    }
}
