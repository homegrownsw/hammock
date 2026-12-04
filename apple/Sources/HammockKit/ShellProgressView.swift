import SwiftUI

public typealias AgentShellStep = Hammock_V1_AgentShellStep
public typealias AgentShellProcess = Hammock_V1_AgentShellProcess

/// Above a background shell's output: its command's steps, which one it's
/// on, and the processes running now (AgentShellProgress).
struct ShellProgressView: View {
    let progress: AgentShellProgress
    @Environment(\.agentFonts) private var fonts

    var body: some View {
        let steps = progress.steps
        let running = steps.first { $0.state == .running }
        if steps.count > 1 || !progress.processes.isEmpty || running.map({ !$0.filters.isEmpty }) == true {
            ScrollView {
                VStack(alignment: .leading, spacing: 4) {
                    if steps.count > 1 {
                        ForEach(steps.indices, id: \.self) { i in
                            StepRow(step: steps[i])
                            if steps[i].state == .running { now(steps[i]) }
                        }
                    } else if let only = steps.first {
                        now(only)
                    }
                }
                .padding(.horizontal, 18).padding(.vertical, 10)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .scrollBounceBehavior(.basedOnSize)
            .frame(maxHeight: 260)
            .fixedSize(horizontal: false, vertical: true)
            .background(.bar)
            .overlay(alignment: .bottom) { Divider() }
        }
    }

    /// Under the running step: what it's running, and whether its output
    /// is held up by a pipe.
    @ViewBuilder
    private func now(_ step: AgentShellStep) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            ForEach(progress.processes.indices, id: \.self) { i in
                ProcessRow(process: progress.processes[i])
            }
            if step.state == .running, !step.filters.isEmpty {
                Text("Piped through \(Self.list(step.filters)), so its output may only show when this step ends.")
                    .font(.caption).foregroundStyle(.secondary)
                    .padding(.top, 2)
            }
        }
        .padding(.leading, 24)
    }

    static func list(_ names: [String]) -> String {
        names.count < 2 ? names.joined() : names.dropLast().joined(separator: ", ") + " and " + names.last!
    }
}

private struct StepRow: View {
    let step: AgentShellStep
    @Environment(\.agentFonts) private var fonts

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            icon.frame(width: 16)
            Text(step.text)
                .font(fonts.code(0.85))
                .foregroundStyle(step.state == .pending ? .tertiary : step.state == .running ? .primary : .secondary)
                .lineLimit(1).truncationMode(.middle)
                .textSelection(.enabled)
            Spacer(minLength: 8)
            if step.state == .running {
                HStack(spacing: 6) {
                    if !step.detail.isEmpty { Text(step.detail) }
                    ElapsedText(sinceUnixMs: step.startedUnixMs)
                }
                .font(.caption).foregroundStyle(.secondary)
            }
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(state), \(step.text)")
    }

    @ViewBuilder
    private var icon: some View {
        switch step.state {
        case .running: ProgressView().controlSize(.mini)
        case .done: Image(systemName: "checkmark.circle.fill").foregroundStyle(.secondary)
        case .failed: Image(systemName: "xmark.circle.fill").foregroundStyle(.red)
        default: Image(systemName: "circle").foregroundStyle(.tertiary)
        }
    }

    private var state: String {
        switch step.state {
        case .running: "Running"
        case .done: "Done"
        case .failed: "Failed"
        default: "Not started"
        }
    }
}

private struct ProcessRow: View {
    let process: AgentShellProcess
    @Environment(\.agentFonts) private var fonts

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            Text(process.count > 1 ? "\(process.command) ×\(process.count)" : process.command)
                .font(fonts.code(0.8))
                .foregroundStyle(.secondary)
                .lineLimit(1).truncationMode(.tail)
                .textSelection(.enabled)
            Spacer(minLength: 8)
            HStack(spacing: 6) {
                Text("\(process.cpuPercent)%").monospacedDigit()
                ElapsedText(sinceUnixMs: process.startedUnixMs)
            }
            .font(.caption2).foregroundStyle(.tertiary)
            .help("Processor use (of one core) and how long it's been running")
        }
        .padding(.leading, CGFloat(process.depth) * 12)
    }
}

/// A made-up background shell part way through, as its view shows it
/// (HMK_DEBUG_SHELL_PROGRESS, DebugSnapshot).
public struct ShellProgressSample: View {
    public init() {}

    public var body: some View {
        let now = Int64(Date().timeIntervalSince1970 * 1000)
        var shell = AgentShell()
        shell.id = "b1"
        shell.description_p = "Tidy up, test and build every app"
        shell.command = "git worktree remove -f .claude/worktrees/spike && grep -c TODO docs/plan.md; { swift test 2>&1 | grep -E 'passed|failed' | cut -c1-200; for r in build-ios build-mac build-tv; do just $r; done; }"
        var p = AgentShellProgress()
        func step(_ text: String, _ state: AgentShellStep.State, _ edit: (inout AgentShellStep) -> Void = { _ in }) -> AgentShellStep {
            var s = AgentShellStep()
            s.text = text
            s.state = state
            edit(&s)
            return s
        }
        p.steps = [
            step("git worktree remove -f .claude/worktrees/spike", .done),
            step("grep -c TODO docs/plan.md", .done),
            step("swift test 2>&1 | grep -E 'passed|failed' | cut -c1-200", .running) {
                $0.startedUnixMs = now - 94_000
                $0.filters = ["grep", "cut"]
            },
            step("for r in build-ios build-mac build-tv; do just $r; done", .pending),
        ]
        func proc(_ command: String, _ depth: Int32, _ cpu: Int32, _ ago: Int64, count: Int32 = 1) -> AgentShellProcess {
            var x = AgentShellProcess()
            x.command = command
            x.depth = depth
            x.cpuPercent = cpu
            x.startedUnixMs = now - ago
            x.count = count
            return x
        }
        p.processes = [
            proc("swift test", 0, 0, 94_000),
            proc("swift-build --build-tests", 1, 12, 93_000),
            proc("swift-frontend", 2, 640, 8_000, count: 8),
            proc("grep -E 'passed|failed'", 0, 0, 94_000),
            proc("cut -c1-200", 0, 0, 94_000),
        ]
        return VStack(spacing: 0) {
            ShellHeader(shell: shell) {}
            ShellProgressView(progress: p)
            Text("0").font(.system(.body, design: .monospaced))
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                .padding(.horizontal, 18).padding(.vertical, 12)
        }
    }
}
