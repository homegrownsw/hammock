import Foundation
import Testing
@testable import HammockKit

@MainActor
@Suite struct AgentTaskListTests {
    private func list(_ messages: String...) -> AgentTaskList {
        let t = AgentTaskList()
        t.begin(message: messages[0], branch: nil)
        for m in messages.dropFirst() {
            let blank = t.items.last!.message.isEmpty ? t.items.last!.id : t.add()!
            t.setMessage(m, of: blank)
        }
        return t
    }

    // MARK: Branches

    @Test(arguments: [
        ("Fix the login redirect", "fix-login-redirect"),
        ("  Don't crash: “empty” lists (again)!! ", "dont-crash-empty-lists-again"),
        ("\n\n- Tidy up\nthen everything else", "tidy-up"),
        ("Bump yarn.lock", "bump-yarn-lock"),
        ("../../etc/passwd", "etc-passwd"),
        ("--force", "force"),
        ("the", "the"),
        ("Café für Straße", "cafe-fur-strasse"),
        ("Исправить вход", "ispravit-vhod"),
        ("修复登录", "xiu-fu-deng-lu"),
        ("Fix https://github.com/acme/widgets/issues/42?x=1#top", "fix-issues-42"),
        ("🎉🎉", ""),
        ("…", ""),
        ("", ""),
    ])
    func branchFromMessage(message: String, branch: String) {
        #expect(AgentTaskList.branch(from: message) == branch)
        #expect(branch.isEmpty || AppModel.canNameWorktree(branch))
    }

    @Test func branchesStopAtAWholeWord() {
        let long = AgentTaskList.branch(from: "Rewrite authentication middleware validation handling everywhere")
        #expect(long == "rewrite-authentication-middleware")
        #expect(AgentTaskList.branch(from: String(repeating: "x", count: 500)) == String(repeating: "x", count: 40))
    }

    @Test func branchesDiffer() {
        let t = list("Fix login", "Fix the login!", "fix LOGIN", "Fix signup")
        #expect(t.branches == ["fix-login", "fix-login-2", "fix-login-3", "fix-signup"])
        // One typed keeps its name, and the others go round it; me/x and me-x share a folder.
        t.setBranch("Fix/Login", of: t.items[2].id)
        #expect(t.branches == ["fix-login-2", "fix-login-3", "Fix/Login", "fix-signup"])
        t.noteTaken(["fix-signup"])
        #expect(t.branches[3] == "fix-signup-2")
        #expect(t.branchProblems == [nil, nil, nil, nil])
    }

    @Test func branchProblems() {
        let t = list("One", "Two", "Three", "🎉")
        t.setBranch("one", of: t.items[0].id)
        t.setBranch("ONE", of: t.items[1].id)
        t.setBranch("three.lock", of: t.items[2].id)
        #expect(t.branchProblems == [nil, .repeated, .invalid, .missing])
        #expect(!t.canStart(worktrees: true))
        #expect(t.canStart(worktrees: false))
    }

    // MARK: The list

    @Test func addingAndRemoving() {
        let t = AgentTaskList()
        t.begin(message: "One", branch: "mine")
        #expect(t.items.map(\.message) == ["One", ""])
        #expect(t.branches == ["mine", ""])
        while t.canAdd { t.add() }
        #expect(t.items.count == AgentTaskList.limit)
        #expect(t.add() == nil)
        #expect(t.takeLast() == nil)
        for item in t.items.dropFirst() { t.remove(item.id) }
        let last = t.takeLast()
        #expect(last?.message == "One")
        #expect(last?.branch == "mine")
        #expect(t.isEmpty)
    }

    // MARK: Starting

    @Test func startsInOrderOneAtATime() async {
        let t = list(" One ", "Two", "Three")
        var started: [AgentTaskList.Start] = [], running = 0
        await t.start(worktrees: true) { task in
            running += 1
            #expect(running == 1)
            #expect(t.isRunning && !t.canAdd)
            await Task.yield()
            running -= 1
            started.append(task)
            return .success(())
        }
        #expect(started == [.init(message: "One", branch: "one", isFirst: true), .init(message: "Two", branch: "two", isFirst: false),
                            .init(message: "Three", branch: "three", isFirst: false)])
        #expect(t.isEmpty && !t.isRunning)
        #expect(t.taken == ["one", "two", "three"])
    }

    @Test func withoutWorktreesNoBranchIsGiven() async {
        let t = list("🎉", "")
        var branches: [String] = []
        await t.start(worktrees: false) { branches.append($0.branch); return .success(()) }
        #expect(branches == ["", ""])
    }

    @Test func oneThatFailsStaysAndTheRestCarryOn() async {
        let t = list("One", "Two", "Three")
        var firsts: [Bool] = []
        await t.start(worktrees: true) { task in
            firsts.append(task.isFirst)
            return task.message == "One" ? .failure(.init("no room")) : .success(())
        }
        #expect(firsts == [true, true, false]) // the first that starts is the one shown
        #expect(t.items.map(\.message) == ["One"])
        #expect(t.items.first?.state == .failed("no room"))
        // Tried again, it's for the same worktree, which may have been made.
        t.setMessage("Something else", of: t.items[0].id)
        var again: [AgentTaskList.Start] = []
        await t.start(worktrees: true) { again.append($0); return .success(()) }
        #expect(again == [.init(message: "Something else", branch: "one", isFirst: true)])
        #expect(t.isEmpty)
    }

    @Test func everyOneThatFailsKeepsItsMessage() async {
        let t = list("One", "Two", "Three", "Four")
        await t.start(worktrees: true) { task in
            // Nothing typed while they start can take a failed one's place.
            t.setMessage("Typed since", of: t.items[0].id)
            if task.message == "Three" { t.stop() }
            return task.message == "Two" ? .success(()) : .failure(.init("no room"))
        }
        #expect(t.items.map(\.message) == ["One", "Three", "Four"])
        #expect(t.items.map(\.state) == [.failed("no room"), .failed("no room"), .ready])
    }

    @Test func stoppingKeepsTheRest() async {
        let t = list("One", "Two", "Three", "Four")
        var tried: [String] = []
        await t.start(worktrees: true) { task in
            tried.append(task.message)
            if task.message == "Two" {
                t.stop()
                #expect(t.items.map(\.state) == [.started, .starting, .ready, .ready])
            }
            return .success(())
        }
        #expect(tried == ["One", "Two"])
        #expect(t.stopped && !t.isRunning)
        #expect(t.items.map(\.message) == ["Three", "Four"])
        #expect(t.items.map(\.branch) == [nil, nil])
        #expect(t.canStart(worktrees: true))
    }

    @Test func stoppingAsOneFailsKeepsItToo() async {
        let t = list("One", "Two")
        await t.start(worktrees: true) { _ in
            t.stop()
            return .failure(.init("no room"))
        }
        #expect(t.items.map(\.state) == [.failed("no room"), .ready])
    }
}
