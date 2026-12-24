import Testing
@testable import HammockKit

@Suite struct StartAgentTests {
    /// The daemon's rule for a new worktree's name (checkWorktreeName).
    @Test func worktreeNames() {
        for n in ["fix-login", "me/fix.login_2", "7", String(repeating: "a", count: 100)] {
            #expect(AppModel.canNameWorktree(n), "\(n)")
        }
        for n in ["", "fix login", "-x", "/x", "x/", "a..b", "a//b", "x.lock", "café", "x\n", String(repeating: "a", count: 101)] {
            #expect(!AppModel.canNameWorktree(n), "\(n)")
        }
    }

    /// Agents that couldn't start while another message was typed: each message comes back in turn.
    @Test func failedStartsKeepTheirMessages() {
        var d = FirstMessageDraft()
        d.failed("One")
        #expect(d.text == "One")
        d.sent()
        d.text = "Typed since"
        d.failed("One")
        d.failed("Two")
        d.failed("")
        #expect(d.text == "Typed since")
        d.sent()
        #expect(d.text == "One")
        d.put("A task's") // back from several
        #expect(d.text == "A task's")
        d.sent()
        #expect(d.text == "One")
        d.text = "" // cleared, and the sheet opened again
        d.offerNext()
        #expect(d.text == "Two")
        d.sent()
        #expect(d.text.isEmpty)
    }
}
