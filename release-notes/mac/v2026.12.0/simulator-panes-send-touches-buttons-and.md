tag: INTERNAL
date: 2026-11-30
Simulator panes send touches, buttons and keys through the device's own digitizer service (dtuhidd, as Xcode 27's DeviceHub does), falling back to Indigo; foldables' two-finger touches are replayed by the XCTest runner.
