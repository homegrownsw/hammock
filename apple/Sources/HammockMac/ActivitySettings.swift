import HammockKit
import SwiftUI

/// Settings ▸ Activity: the audit log (as `hmk audit`), in words: what you,
/// your phones and other computers, guests and agents did through Hammock,
/// the permissions asked and given, and failed sign-ins, with runs of the
/// same thing as one row. Filtered by who acted.
struct ActivitySettings: View {
    let model: AppModel
    @State private var events: [Hammock_V1_AuditEvent] = []
    @State private var filter = Who.everyone
    @State private var shown = 50
    private let sample: Bool

    /// sample: the events to show without asking the daemon (debug snapshots).
    init(model: AppModel, sample: [Hammock_V1_AuditEvent]? = nil) {
        self.model = model
        self.sample = sample != nil
        if let sample { _events = State(initialValue: sample) }
    }

    /// Who acted, by the daemon's kinds (activity.go: auditWho).
    enum Who: String, CaseIterable, Identifiable {
        case everyone = "Everyone", you = "You", devices = "Your Devices", agents = "Agents", guests = "Guests", security = "Security"
        var id: String { rawValue }

        var kinds: Set<String> {
            switch self {
            case .everyone: []
            // hmk run outside a pane: a program of yours.
            case .you: ["you", "program"]
            case .devices: ["device", "computer"]
            case .agents: ["agent"]
            case .guests: ["guest"]
            case .security: ["security"]
            }
        }
    }

    private var filtered: [Hammock_V1_AuditEvent] {
        filter == .everyone ? events : events.filter { filter.kinds.contains($0.kind) }
    }

    var body: some View {
        Form {
            SettingsPaneHeader(tab: .activity)
            Section {
                Picker("Who", selection: $filter) {
                    ForEach(Who.allCases) { Text($0.rawValue).tag($0) }
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .themeTint()
                .settingAnchor("activity.log")
                let rows = filtered
                if rows.isEmpty {
                    Text(events.isEmpty ? "Nothing yet" : "Nothing by \(filter == .you ? "you" : filter.rawValue.lowercased()) yet").foregroundStyle(.secondary)
                }
                ForEach(Array(rows.prefix(shown).enumerated()), id: \.offset) { _, e in
                    ActivityRow(event: e)
                }
                if rows.count > shown {
                    Button("Show More") { shown += 50 }
                }
            } footer: {
                Text("Also in `hmk audit`.")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        }
        .formStyle(.grouped)
        .settingsScrollTarget()
        .onChange(of: filter) { shown = 50 }
        .task {
            guard !sample else { return }
            while !Task.isCancelled {
                events = await model.listAudit(limit: 1000)
                try? await Task.sleep(for: .seconds(3))
            }
        }
    }
}

private struct ActivityRow: View {
    let event: Hammock_V1_AuditEvent

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Image(systemName: symbol)
                .foregroundStyle(tint)
                .frame(width: 18)
            VStack(alignment: .leading, spacing: 2) {
                (Text(event.who).fontWeight(.medium) + Text(" " + event.summary))
                    .lineLimit(3)
                    .textSelection(.enabled)
                Text(when)
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        }
        .help(raw)
    }

    private var symbol: String {
        switch event.kind {
        case "agent": "sparkles"
        case "device": "iphone"
        case "computer": "desktopcomputer"
        case "program": "terminal"
        case "guest": "person.2"
        case "security": "exclamationmark.shield"
        default: "person.crop.circle"
        }
    }

    private var tint: Color {
        switch event.kind {
        case "agent": .orange
        case "device", "computer": .blue
        case "guest": .green
        case "security": .red
        default: .secondary
        }
    }

    private var when: String {
        let last = Date(timeIntervalSince1970: Double(event.timeUnixMs) / 1000)
        var s = last.formatted(.relative(presentation: .named))
        if event.count > 1 {
            let first = Date(timeIntervalSince1970: Double(event.firstUnixMs) / 1000)
            s = "\(event.count) times, \(first.formatted(date: .omitted, time: .shortened))–\(last.formatted(date: .omitted, time: .shortened)) · " + s
        }
        return s
    }

    /// The raw event, for a hover.
    private var raw: String {
        [event.actor, event.action, event.target, event.detail].filter { !$0.isEmpty }.joined(separator: " · ")
    }
}
