import Testing

@testable import HammockKit

@Suite struct TabGitTests {
    private func git(_ url: String, number: Int32 = 42) -> Hammock_V1_TabGit {
        .with { $0.branch = "pricing"; $0.pr = .with { $0.number = number; $0.url = url } }
    }

    @Test func opensThePullRequestsPage() {
        #expect(git("https://github.com/acme/widgets/pull/42").pullRequestURL?.absoluteString == "https://github.com/acme/widgets/pull/42")
    }

    @Test(arguments: ["", "file:///etc/passwd", "tel:123", "https://", "hammock://pair/x"])
    func opensOnlyWebPages(url: String) {
        #expect(git(url).pullRequestURL == nil)
    }

    @Test func saysHowItsChecksGo() {
        var g = git("https://github.com/acme/widgets/pull/42")
        g.pr.state = "open"
        #expect(g.checks == nil)
        #expect(g.summary == "On pricing · Pull request #42, open")
        g.pr.checks = .with { $0.state = .failing; $0.failed = 7; $0.running = 1; $0.failing = [.with { $0.name = "lint" }, .with { $0.name = "test" }] }
        #expect(g.summary == "On pricing · Pull request #42, open · 7 checks failing: lint, test and 5 more")
        g.pr.checks = .with { $0.state = .running; $0.running = 1; $0.passed = 3 }
        #expect(g.summary == "On pricing · Pull request #42, open · 1 check running")
        g.pr.checks = .with { $0.state = .passing; $0.passed = 3 }
        #expect(g.summary == "On pricing · Pull request #42, open · Checks passing")
    }

    @Test func failuresGoToATabsAgent() {
        func pane(_ id: String, _ harness: String?, _ state: AgentState = .idle, seen: Bool = true) -> Pane {
            .with { $0.id = id; if let harness { $0.agent = .with { $0.harness = harness; $0.state = state; $0.seen = seen } } }
        }
        let shell = pane("sh", nil), program = pane("prog", "", .working), claude = pane("a", "claude"), codex = pane("b", "codex", .working)
        func agent(_ panes: [Pane], _ focused: String) -> String? { AppModel.failuresAgent(in: panes, focused: focused)?.id }
        #expect(agent([shell, claude, codex], "a") == "b") // the one its row shows
        #expect(agent([shell, program, claude], "sh") == "a") // not a program that reports its state
        #expect(agent([shell, program], "sh") == nil)
        #expect(agent([pane("a", "claude", .exited)], "a") == nil)
    }

    @Test func hasNoneWithoutAPullRequest() {
        #expect(git("https://github.com/acme/widgets/pull/0", number: 0).pullRequestURL == nil)
        #expect(Hammock_V1_TabGit().pullRequestURL == nil)
    }
}
