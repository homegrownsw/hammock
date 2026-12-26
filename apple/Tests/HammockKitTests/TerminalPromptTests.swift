import Foundation
import Testing
@testable import HammockKit

@Suite struct TerminalPromptTests {
    /// Commands as a shell that marks its prompts (OSC 133) writes them,
    /// then a prompt with one being typed.
    private func terminal(_ commands: [(String, String)], typing: String = "") -> TerminalEngine {
        let t = TerminalEngine(cols: 20, rows: 4)
        for (command, output) in commands {
            t.write(Data("\u{1b}]133;A\u{7}$ \u{1b}]133;B\u{7}\(command)\r\n\u{1b}]133;C\u{7}\(output)\u{1b}]133;D;0\u{7}".utf8))
        }
        t.write(Data("\u{1b}]133;A\u{7}$ \u{1b}]133;B\u{7}\(typing)".utf8))
        return t
    }

    private func top(_ t: TerminalEngine) -> String {
        String(t.text().prefix { $0 != "\n" }).trimmingCharacters(in: .whitespaces)
    }

    @Test func goesFromCommandToCommand() {
        let long = String(repeating: "output\r\n", count: 8)
        let t = terminal([("one", long), ("two", long)])
        #expect(t.hasPrompts)
        t.scrollToPrompt(.previous)
        #expect(top(t) == "$ two")
        t.scrollToPrompt(.previous)
        #expect(top(t) == "$ one")
        t.scrollToPrompt(.previous)
        #expect(top(t) == "$ one")
        t.scrollToPrompt(.next)
        #expect(top(t) == "$ two")
        t.scrollToPrompt(.next)
        #expect(t.screenText()?.hasSuffix("$") == true)
    }

    @Test func nextGoesToTheEndWithNoPromptAfter() {
        let t = terminal([("one", "")])
        t.write(Data("\r\n\u{1b}]133;C\u{7}".utf8))
        for i in 1 ... 12 { t.write(Data("line \(i)\r\n".utf8)) }
        t.scrollToPrompt(.previous)
        #expect(top(t) == "$")
        t.scrollToPrompt(.next)
        #expect(t.screenText()?.contains("line 12") == true)
    }

    @Test func aShellWithoutMarksHasNoPrompts() {
        let t = TerminalEngine(cols: 20, rows: 4)
        for i in 1 ... 12 { t.write(Data("$ echo \(i)\r\n\(i)\r\n".utf8)) }
        let shown = t.text()
        t.scrollToPrompt(.previous)
        #expect(!t.hasPrompts)
        #expect(t.text() == shown)
        #expect(t.lastOutput() == nil)
    }

    @Test func aFullScreenProgramStaysWhereItIs() {
        let t = terminal([("one", "out\r\n")])
        t.write(Data("\u{1b}[?1049h\u{1b}[Hediting".utf8))
        t.scrollToPrompt(.previous)
        #expect(top(t) == "editing")
        #expect(t.lastOutput() == nil)
    }

    @Test func aSnapshotStartsAgain() {
        let t = terminal([("one", "out\r\n")])
        t.reset(cols: 20, rows: 4)
        #expect(!t.hasPrompts)
    }

    @Test func copiesTheLastCommandsOutput() {
        let t = terminal([("one", "first\r\n"), ("two", "a\r\n\r\n  b\r\n")], typing: "thr")
        #expect(t.lastOutput() == "a\n\n  b")
    }

    @Test func aLongLineCopiesAsOne() {
        let line = String(repeating: "abcdefghij", count: 5)
        #expect(terminal([("one", line + "\r\n")]).lastOutput() == line)
    }

    @Test func aCommandThatWroteNothingIsPassedOver() {
        #expect(terminal([("one", "first\r\n"), ("cd", "")]).lastOutput() == "first")
    }

    @Test func whatARunningCommandHasWrittenSoFar() {
        let t = terminal([("one", "first\r\n")], typing: "make")
        t.write(Data("\r\n\u{1b}]133;C\u{7}building\r\n".utf8))
        #expect(t.lastOutput() == "building")
    }

    /// A command typed over several lines, only its first marked as the
    /// prompt's (as Nushell's are).
    @Test func aCommandOverSeveralLinesIsNotItsOutput() {
        let t = terminal([("one", "first\r\n")], typing: "for x in 1..2 {")
        t.write(Data("\u{1b}[2;1H\u{1b}[J\u{1b}]133;A\u{7}$ \u{1b}]133;B\u{7}for {\u{1b}[3;1H  print\u{1b}[4;1H}\r\n\u{1b}]133;C\u{7}1\r\n2\r\n\u{1b}]133;D;0\u{7}\u{1b}]133;A\u{7}$ \u{1b}]133;B\u{7}".utf8))
        #expect(t.lastOutput() == "1\n2")
    }
}
