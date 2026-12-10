import Foundation
import Testing
@testable import HammockKit

/// Settings' edits to the config file: as hammockconfig's tests (Go) for
/// SetAll and SetRepeated.
struct ConfigLinesTests {
    /// The file after setting keys (no values removes one).
    private func edited(_ file: String, _ changes: [(String, [String])]) -> String {
        var lines = ConfigLines.lines(Data(file.utf8))
        for (key, values) in changes { ConfigLines.replace(key, values, in: &lines) }
        return String(decoding: ConfigLines.data(lines), as: UTF8.self)
    }

    private let file = "# app-theme = x\nfont-size = 14\napp-theme = Ocean\nappearance = dark\napp-theme = Rose\n"

    @Test func replacesWhereTheFirstWasAndDropsRepeats() {
        #expect(edited(file, [("app-theme", ["Tokyo Night"])])
            == "# app-theme = x\nfont-size = 14\napp-theme = Tokyo Night\nappearance = dark\n")
    }

    @Test func appendsANewKeyBeforeTheFinalNewline() {
        #expect(edited("font-size = 14\n", [("theme", ["dark:Nord,light:Nord Light"])])
            == "font-size = 14\ntheme = dark:Nord,light:Nord Light\n")
    }

    @Test func appendsToAFileWithoutAFinalNewline() {
        #expect(edited("font-size = 14", [("theme", ["Nord"])]) == "font-size = 14\ntheme = Nord")
    }

    @Test func noValuesRemovesEveryLine() {
        #expect(edited(file, [("app-theme", [])]) == "# app-theme = x\nfont-size = 14\nappearance = dark\n")
        #expect(edited("font-size = 14\n", [("app-theme", [])]) == "font-size = 14\n")
    }

    /// The commented-out key in the header isn't the key.
    @Test func commentsAreLeftAlone() {
        #expect(edited("# app-theme = x\n  #app-theme = y\n", [("app-theme", ["Nord"])])
            == "# app-theme = x\n  #app-theme = y\napp-theme = Nord\n")
    }

    /// Only the key itself, however it's spaced, not one it's the start of.
    @Test func matchesTheWholeKeyHoweverSpaced() {
        #expect(edited("  app-theme=Ocean\napp-theme-light = Rose\n", [("app-theme", ["Nord"])])
            == "app-theme = Nord\napp-theme-light = Rose\n")
    }

    @Test func severalKeysAtOnce() {
        #expect(edited("font-size = 14\n", [("app-theme", ["Nord"]), ("font-size", [])]) == "app-theme = Nord\n")
    }

    /// A repeatable key's lines all go where its first one was.
    @Test func repeatedKeyLinesGoTogether() {
        let before = "keybind = a\nfont-size = 14\nkeybind = b\n"
        #expect(edited(before, [("keybind", ["x", "y", "z"])]) == "keybind = x\nkeybind = y\nkeybind = z\nfont-size = 14\n")
    }

    /// A line that isn't UTF-8 is written back byte for byte, and is still
    /// its key's to replace.
    @Test func linesThatArentUTF8AreKept() {
        let latin1 = Data("comment = caf".utf8) + Data([0xE9]) + Data("\nfont-size = 1".utf8) + Data([0xFF]) + Data("\n".utf8)
        var lines = ConfigLines.lines(latin1)
        #expect(ConfigLines.data(lines) == latin1)
        ConfigLines.replace("font-size", ["14"], in: &lines)
        #expect(ConfigLines.data(lines) == Data("comment = caf".utf8) + Data([0xE9]) + Data("\nfont-size = 14\n".utf8))
    }

    @Test func emptyFile() {
        #expect(edited("", [("app-theme", ["Nord"])]) == "app-theme = Nord\n")
    }
}
