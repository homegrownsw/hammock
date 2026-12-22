import Testing
@testable import HammockKit

@MainActor @Suite struct AgentSenderLabelTests {
    private func label(sent: String = "", pane: String = "", tab: String = "", auto: String = "", open: Bool = true) -> AgentSenderLabel {
        let m = AppModel(socketPath: "/nonexistent", clientKind: "test")
        if open {
            m.apply(.with {
                $0.full = true
                $0.tabs = [.with { $0.id = "t1"; $0.name = tab; $0.autoName = auto }]
                $0.panes = [.with { $0.id = "p2"; $0.tabID = "t1"; $0.name = pane; $0.agent.harness = "claude" }]
            })
        }
        return AgentSenderLabel(.with { $0.paneID = "p2"; $0.name = sent }, in: m)
    }

    @Test func goesByWhatThePaneIsCalledNow() {
        #expect(label(sent: "Old", pane: "Rescue", tab: "Work").name == "Rescue")
        #expect(label(sent: "Old", tab: "Work", auto: "Fix the build").name == "Work")
        #expect(label(sent: "Old", auto: "Fix the build").name == "Fix the build")
        #expect(label(sent: "Old").name == "Old")
        #expect(label().name == "Claude")
        #expect(label().harness == "claude")
    }

    @Test func aClosedPaneKeepsTheNameItHad() {
        #expect(label(sent: "Rescue", open: false).name == "Rescue")
        #expect(label(open: false).name == "another agent")
        #expect(label(open: false).harness == "")
    }

    @Test func theComposersHistoryIsOnlyYours() {
        let s = AgentSession(paneID: "p1", model: AppModel(socketPath: "/nonexistent", clientKind: "test"))
        s.apply(.with {
            $0.replace = true
            $0.blocks = [
                .with { $0.id = "u1"; $0.kind = .user; $0.text = "Fix it" },
                .with { $0.id = "u2"; $0.kind = .user; $0.text = "Done"; $0.from.paneID = "p2" },
            ]
        })
        #expect(s.sentMessages == ["Fix it"])
    }
}
