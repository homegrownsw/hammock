import SwiftUI
import Testing
@testable import HammockKit

@Suite struct AgentBackgroundTests {
    @Test func eachThemeKeepsTheAppsAppearance() {
        // The agent view on a theme's own terminal backgrounds is light in
        // light mode and dark in dark, as the rest of the window is.
        for t in AppTheme.all {
            let bg = AgentBackground(light: t.light.background, dark: t.dark.background)
            #expect(AgentBackdrop(bg, outer: .light).scheme == .light, "\(t.name) light")
            #expect(AgentBackdrop(bg, outer: .dark).scheme == .dark, "\(t.name) dark")
        }
    }

    @Test func darkThemeInLightModeIsDark() {
        // One dark terminal theme for both appearances: light text on it.
        let nord = RGB(r: 0x2E, g: 0x34, b: 0x40)
        #expect(AgentBackdrop(AgentBackground(light: nord, dark: nord), outer: .light).scheme == .dark)
        let paper = RGB(r: 0xFD, g: 0xF6, b: 0xE3)
        #expect(AgentBackdrop(AgentBackground(light: paper, dark: paper), outer: .dark).scheme == .light)
    }

    @Test func midTonesSplitWhereTextReadsBest() {
        #expect(AgentBackground.isDark(RGB(r: 0x60, g: 0x60, b: 0x60)))
        #expect(!AgentBackground.isDark(RGB(r: 0x90, g: 0x90, b: 0x90)))
    }

    @Test func withoutOneFollowsTheApp() {
        #expect(AgentBackdrop(nil, outer: .light).scheme == .light)
        #expect(AgentBackdrop(nil, outer: .dark).scheme == .dark)
    }
}
