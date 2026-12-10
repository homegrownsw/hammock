import Foundation
import Testing
@testable import HammockKit

@Suite struct AgentDebugFileTests {
    @Test func aTemporaryFileIsItsRealPath() {
        #expect(AgentWebBridge.debugFile("/tmp/agent-eval.txt") == "/private/tmp/agent-eval.txt")
        #expect(AgentWebBridge.debugFile(NSTemporaryDirectory() + "agent-eval.txt")?.hasSuffix("/agent-eval.txt") == true)
    }

    @Test func aPathOutOfTheTemporaryFoldersIsRefused() {
        #expect(AgentWebBridge.debugFile("/tmp/../etc/hosts") == nil)
        #expect(AgentWebBridge.debugFile("/private/tmp/../../etc/hosts") == nil)
        #expect(AgentWebBridge.debugFile("/etc/hosts") == nil)
        #expect(AgentWebBridge.debugFile("/tmp") == nil)
        #expect(AgentWebBridge.debugFile("/tmp/no-such-folder/x.txt") == nil)
    }
}
