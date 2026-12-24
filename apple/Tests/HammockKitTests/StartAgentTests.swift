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
}
