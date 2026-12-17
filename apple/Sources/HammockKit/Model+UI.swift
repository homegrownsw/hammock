import Foundation

extension Hammock_V1_Group: Identifiable {}
extension Hammock_V1_Tab: Identifiable {}
extension Hammock_V1_Pane: Identifiable {}
extension Hammock_V1_AttentionItem: Identifiable {}
extension Hammock_V1_GrantRequest: Identifiable {}

extension Hammock_V1_AttentionItem {
    /// What a notification about it says, naming what's in its pane as
    /// `who` (its displayName, capitalized): "Claude asks: …", "Claude
    /// needs your input", "Claude: I've fixed the test…" (the start of its
    /// reply, as the daemon cut it) or "Claude finished", "Claude hit an
    /// error". The
    /// daemon's pushes to phones say the same (noticeBody in
    /// internal/daemon/notice.go; testdata/client/vectors.json pins both).
    public func noticeBody(who: String) -> String {
        switch state {
        case .needsInput where question: "\(who) asks: " + summary
        case .needsInput: summary.isEmpty ? "\(who) needs your input" : summary
        case .idle where !summary.isEmpty: "\(who): " + summary // what it says it did
        case .idle: "\(who) finished"
        case .errored: summary.isEmpty ? "\(who) hit an error" : "\(who) \(summary)"
        default: summary
        }
    }
}

extension Hammock_V1_Pane {
    /// Display name for the pane's process: the agent harness if known, else the title.
    public var displayName: String {
        if !name.isEmpty { return name } // named by you or an agent
        if kind == .editor { return editor.name.isEmpty ? "Untitled" : editor.name }
        if hasAgent, !agent.harness.isEmpty { return agent.harness }
        // A program reporting its status (OSC 7501): its label for itself,
        // else its own name, else what's running.
        if isReportingProgram, let name = [agent.title, agent.app, program.first ?? ""].first(where: { !$0.isEmpty }) {
            return name
        }
        return title.isEmpty ? (command.first.map { ($0 as NSString).lastPathComponent } ?? "shell") : title
    }

    /// How far along its agent (or program) is, 0–100, while working or
    /// waiting on you, when it says (OSC 7501).
    public var agentProgress: Int? {
        hasAgent && agent.hasProgress && [.working, .needsInput].contains(agent.state) ? Int(agent.progress) : nil
    }

    /// Its "agent" is another program (brew, a deploy script) reporting what
    /// it's doing with the Program Status Protocol (OSC 7501), not an agent.
    public var isReportingProgram: Bool { hasAgent && agent.reported && agent.harness.isEmpty }

    /// Where the pane's agent session opens on the web (Claude Code's
    /// Remote Control link), when it has one.
    public var sessionURL: URL? {
        guard hasAgent, agent.sessionURL.hasPrefix("https://") else { return nil }
        return URL(string: agent.sessionURL)
    }

    /// Its agent could be put to sleep (SleepPane): a terminal's, at rest
    /// (finished, or ended its turn on an error), not asleep already. The
    /// daemon has the last word (no shells or subagents, a known session),
    /// and says why not.
    public var canSleep: Bool {
        (kind == .terminal || kind == .unspecified) && hasAgent && !exited && !asleep
            && (agent.state == .idle || agent.state == .errored) && !agent.runningCommand
    }

    /// What Copy Path and Reveal in Finder use: an editor's file, a files
    /// pane's selection (or its folder), a diff's repository, a terminal's
    /// current folder. Empty for the rest (a browser, a simulator, a log).
    public var paths: [String] {
        let all: [String]
        switch kind {
        case .editor: all = [editor.path]
        case .files: all = files.selected.isEmpty ? [files.root] : files.selected
        case .diff: all = [diff.repo]
        case .terminal, .unspecified: all = isLog ? [] : [cwd]
        default: all = []
        }
        return all.filter { !$0.isEmpty }
    }

    /// Its program ended (a failed command, an agent that quit) and can
    /// start again in the same pane (RestartPane): a terminal's, not a
    /// log's, nor a scheduled run's (its task runs again instead).
    public var canRunAgain: Bool {
        (kind == .terminal || kind == .unspecified) && exited && !asleep && !isLog && scheduleRunID.isEmpty
    }

    /// Running it again resumes its agent's session (the daemon falls back
    /// to its own command when there's nothing said in it to resume).
    @MainActor public var resumesWhenRunAgain: Bool {
        hasAgent && !agent.sessionID.isEmpty && AgentCatalog.kind(agent.harness)?.canResume == true
    }

    /// How its program ended, for the bar over an ended pane: "Exited 1",
    /// or "Couldn't start" when it never ran (startError says why).
    public var exitedStatusLabel: String {
        startError.isEmpty ? "Exited \(exitStatus)" : "Couldn't start"
    }

    /// Its program ended badly: a non-zero status, a signal (-1), or it
    /// never started. A clean exit (0) isn't a failure.
    public var exitFailed: Bool { exited && (exitStatus != 0 || !startError.isEmpty) }

    /// How its program ended, in a sentence, for a minimised pane's tooltip
    /// and VoiceOver: "Exited with status 1". A signal ends it -1.
    public var exitedDescription: String {
        if !startError.isEmpty { return "Couldn't start" }
        if exitStatus == -1 { return interrupted ? "Stopped" : "Ended by a signal" }
        return "Exited with status \(exitStatus)"
    }

    /// The button that starts it again: Resume for an agent's session.
    @MainActor public var runAgainTitle: String { resumesWhenRunAgain ? "Resume" : "Run Again" }

    /// Its agent stopped at its usage limit and is sent "continue" when the
    /// limit resets (Agent.limitResume): when, in words. Nil when it isn't.
    public func limitResumeLabel(now: Date = Date(), calendar: Calendar = .current) -> String? {
        guard hasAgent, agent.hasLimitResume, agent.state == .errored else { return nil }
        return agent.limitResume.label(now: now, calendar: calendar)
    }

    /// Its agent's state in words: "Asleep" for one put to sleep.
    public var agentStatusLabel: String {
        asleep ? "Asleep" : agent.state.label
    }

    /// The cwd with the home directory abbreviated. HMK_DEBUG_HOME stands in
    /// for the home directory, for the README's demo (`scripts/readme-demo`),
    /// whose made-up projects live in a scratch dir.
    public var shortCwd: String {
        let home = LaunchEnvironment["HMK_DEBUG_HOME"] ?? NSHomeDirectory()
        return cwd.hasPrefix(home) ? "~" + cwd.dropFirst(home.count) : cwd
    }
}

extension Hammock_V1_GrantRequest {
    /// What's asked, in Hammock's words (from the action and the panes); an
    /// older daemon sends only the agent's own description.
    public var headlineText: String {
        headline.isEmpty ? "An agent wants to \(description_p)" : headline
    }

    /// What's asked, short, when its parts come apart (an automation's:
    /// show `details` beneath it); otherwise all of the headline.
    public var titleText: String {
        details.isEmpty || title.isEmpty ? headlineText : title
    }

    /// Whether its parts are shown beneath titleText (GrantDetailsView).
    public var hasDetails: Bool { !details.isEmpty && !title.isEmpty }

    /// Its short parts in one line, for a card with no room for the rest
    /// ("Claude Code · Every day at 02:00 · ~/Developer/app"); nil without.
    public var detailsSummary: String? {
        guard hasDetails else { return nil }
        let short = details.filter { !$0.code && $0.label != "Prompt" && !$0.text.contains("\n") }.map(\.text)
        return short.isEmpty ? nil : short.joined(separator: " · ")
    }

    /// The agent's own words about it, to show quoted beneath the headline
    /// (nil when there are none, or they're all an older daemon sent).
    public var agentNote: String? {
        headline.isEmpty || description_p.isEmpty ? nil : description_p
    }

    /// Where a request to do something only you may do came from ("From
    /// the shell in Web ▸ api", "From hmk run by zsh on ttys004, outside
    /// Hammock"), to show beneath the headline; nil for an agent's.
    public var originText: String? {
        person && !origin.isEmpty ? origin : nil
    }

    /// Whether "Always" may be offered: an agent's requests can be
    /// remembered for its Group; what only you may do is allowed once.
    public var canAllowAlways: Bool { !person && minutes.isEmpty }

    /// A timed grant's choices (an agent asking to use a real device), each
    /// an Allow in place of Allow Once and Always: its minutes, shortest
    /// first, with their labels ("15 min", "1 hour"). Empty when it isn't one.
    public var timedChoices: [(minutes: Int32, label: String)] {
        minutes.filter { $0 > 0 }.map { ($0, Self.lengthLabel($0)) }
    }

    /// "15 min", "1 hour", "4 hours", "1 h 30 min".
    public static func lengthLabel(_ minutes: Int32) -> String {
        if minutes < 60 { return "\(minutes) min" }
        if minutes % 60 != 0 { return "\(minutes / 60) h \(minutes % 60) min" }
        return minutes == 60 ? "1 hour" : "\(minutes / 60) hours"
    }

    /// "15m", "1h", "4h", "1h30": for a narrow row.
    public static func shortLengthLabel(_ minutes: Int32) -> String {
        if minutes < 60 { return "\(minutes)m" }
        if minutes % 60 != 0 { return "\(minutes / 60)h\(minutes % 60)" }
        return "\(minutes / 60)h"
    }

    /// Whether to show all of the headline: a schedule (all of what you'd
    /// allow), and what only you may do.
    public var showsWholeHeadline: Bool { (action == "schedule" && !hasDetails) || person }
}

/// A user key's short fingerprint, as a join card shows it: the user id's
/// hex in fours ("3f2a 91c0 7be4 1d05").
public func keyFingerprint(userID: String) -> String {
    var hex = Substring(userID.hasPrefix("us_") ? String(userID.dropFirst(3)) : userID)
    var parts: [Substring] = []
    while hex.count > 4 { parts.append(hex.prefix(4)); hex = hex.dropFirst(4) }
    return (parts + [hex]).joined(separator: " ")
}

extension Hammock_V1_JoinRequest {
    /// What to beware of in the guest's key, for the join card: a name
    /// that's joined before with another key, or a key never seen.
    public func keyWarning(name: String?) -> String? {
        if unlinkedUnixMs > 0 {
            let on = Date(timeIntervalSince1970: Double(unlinkedUnixMs) / 1000).formatted(date: .abbreviated, time: .omitted)
            return "A computer you unlinked from your computers, on \(on)"
        }
        if nameHasOtherKey { return "\(name ?? "This person") usually joins with a different key" }
        if newKey { return "First time this key has asked to join" }
        return nil
    }
}

extension Hammock_V1_LimitResume {
    /// When the agent is sent "continue", in this device's time: "Continues
    /// at 15:01", "Continues tomorrow at 09:00", "Continues Thursday at
    /// 10:00", "Continues 3 Dec at 10:00"; "Tries again at …" when the
    /// limit's reset isn't known.
    public func label(now: Date = Date(), calendar: Calendar = .current) -> String {
        let at = Date(timeIntervalSince1970: Double(atUnixMs) / 1000)
        let verb = resetKnown ? "Continues" : "Tries again"
        let time = at.formatted(date: .omitted, time: .shortened)
        let days = calendar.dateComponents([.day], from: calendar.startOfDay(for: now), to: calendar.startOfDay(for: at)).day ?? 0
        switch days {
        case ...0: return "\(verb) at \(time)"
        case 1: return "\(verb) tomorrow at \(time)"
        case 2...6: return "\(verb) \(at.formatted(.dateTime.weekday(.wide))) at \(time)"
        default: return "\(verb) \(at.formatted(.dateTime.day().month(.abbreviated))) at \(time)"
        }
    }
}

extension Hammock_V1_AgentState {
    public var label: String {
        switch self {
        case .needsInput: return "Waiting for you"
        case .working: return "Working"
        case .idle: return "Finished"
        case .errored: return "Errored"
        case .starting: return "Starting"
        case .exited: return "Exited"
        default: return ""
        }
    }
}

/// "3m", "1h 4m" style elapsed time.
public func elapsedString(sinceUnixMs ms: Int64, now: Date = Date()) -> String {
    guard ms > 0 else { return "" }
    let s = max(0, Int(now.timeIntervalSince1970 - Double(ms) / 1000))
    if s < 60 { return "\(s)s" }
    if s < 3600 { return "\(s / 60)m" }
    return "\(s / 3600)h \(s % 3600 / 60)m"
}

extension Hammock_V1_Layout {
    /// A stable identity for a split child: its first pane's id.
    public var stableKey: String {
        switch node {
        case .paneID(let id): return id
        case .split(let s): return s.children.first?.stableKey ?? "empty"
        case nil: return "empty"
        }
    }
}

extension Hammock_V1_Agent {
    /// The state to show: a command you ran with ! (after the agent went
    /// idle) shows as work, as it is; one waiting out its usage limit, once
    /// you've seen it stop, as at rest (waitingOnLimit).
    public var shownState: AgentState {
        if waitingOnLimit { return .idle }
        return runningCommand && state == .idle ? .working : state
    }

    /// It stopped at its usage limit, you've seen that, and it carries on
    /// when the limit resets: a calm wait (a clock, "Continues at 18:37"),
    /// not an error, out of Needs You. Unseen, it's still the error.
    public var waitingOnLimit: Bool { state == .errored && hasLimitResume && seen }

    /// At rest with work still going on (shells: background tasks, a
    /// server; subagents that run on after its turn): shown a little
    /// differently from plain rest.
    public var restingWithWork: Bool { state == .idle && !runningCommand && (shells > 0 || subagents > 0) }

    /// At rest with subagents still running: its dot goes round in the
    /// working indigo rather than grey.
    public var restingWithSubagents: Bool { state == .idle && !runningCommand && subagents > 0 }
}

extension Hammock_V1_DeviceDriver {
    /// How long the agent may still use the device: "12 min left",
    /// "1 h 5 min left", "45 s left".
    public func timeLeft(now: Date) -> String {
        let s = max(0, Int(Date(timeIntervalSince1970: Double(expiresUnixMs) / 1000).timeIntervalSince(now)))
        if s >= 3600 { return "\(s / 3600) h \(s % 3600 / 60) min left" }
        if s >= 60 { return "\((s + 59) / 60) min left" }
        return "\(s) s left"
    }
}

extension Hammock_V1_Pane {
    /// Why a Device pane (a real iPhone or iPad) isn't showing its screen,
    /// for a phone: what's wrong with it (not connected, trust, Developer
    /// Mode), else where Hammock Helper's setup is, which happens on the
    /// Mac. Nil for a simulator, or a device that's ready.
    public var deviceStatus: (text: String, waiting: Bool)? {
        guard devicePhysical else { return nil }
        if !deviceNote.isEmpty { return (deviceNote, false) }
        guard hasDeviceSetup else { return nil }
        switch deviceSetup.step {
        case "building", "starting": return ("Setting up on your Mac…", true)
        case "automation":
            return (deviceSetup.detail.isEmpty ? "Enter the passcode on the device to finish setting up" : deviceSetup.detail, true)
        case "team", "error": return ("Finish setting up on your Mac", false)
        default: return nil
        }
    }
}
