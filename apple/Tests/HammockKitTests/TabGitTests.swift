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

    @Test func hasNoneWithoutAPullRequest() {
        #expect(git("https://github.com/acme/widgets/pull/0", number: 0).pullRequestURL == nil)
        #expect(Hammock_V1_TabGit().pullRequestURL == nil)
    }
}
