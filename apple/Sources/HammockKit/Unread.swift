import Foundation

/// Mark as Unread, Mark as Read and Remind Me: whether you've seen what an
/// agent finished, set without going to its pane (MarkAgent; the daemon's
/// unread.go).

/// A time Remind Me offers, in this device's time.
public struct RemindTime: Identifiable, Equatable, Sendable {
    public enum ID: String, Sendable { case hour, evening, tomorrow }

    public let id: ID
    public let at: Date

    public var title: String {
        switch id {
        case .hour: "In 1 Hour"
        case .evening: "This Evening"
        case .tomorrow: "Tomorrow Morning"
        }
    }

    /// In an hour, this evening (18:00, until then) and tomorrow morning (09:00).
    public static func options(now: Date = Date(), calendar: Calendar = .current) -> [RemindTime] {
        var out = [RemindTime(id: .hour, at: now.addingTimeInterval(3600))]
        if let evening = calendar.date(bySettingHour: 18, minute: 0, second: 0, of: now), evening > now {
            out.append(.init(id: .evening, at: evening))
        }
        if let day = calendar.date(byAdding: .day, value: 1, to: calendar.startOfDay(for: now)),
           let morning = calendar.date(bySettingHour: 9, minute: 0, second: 0, of: day) {
            out.append(.init(id: .tomorrow, at: morning))
        }
        return out
    }
}

/// Which way an agent can be marked now.
public enum UnreadMark: Sendable {
    case read, unread

    public var title: String { self == .read ? "Mark as Read" : "Mark as Unread" }
    public var symbol: String { self == .read ? "envelope.open" : "envelope.badge" }
}

/// The pane you're in, marked as unread, and when its agent's state then
/// began: it stays unread until you leave it and come back.
struct KeptUnread: Equatable {
    let paneID: String
    let since: Int64
}

extension AppModel {
    /// What marking the pane's agent does: as read while it's in Finished
    /// or Needs You, else as unread. Nil while it's at work, for one waiting
    /// for you already in Needs You (that goes once it's answered), and in a
    /// Group you only watch.
    public func unreadMark(_ paneID: String) -> UnreadMark? {
        guard let p = markable(paneID) else { return nil }
        let listed = attention.contains { $0.paneID == paneID }
        switch p.agent.state {
        case .idle: return listed || !p.agent.seen ? .read : .unread
        case .errored: return listed ? .read : .unread
        default: return listed ? nil : .unread
        }
    }

    /// Whether you can be reminded of the pane's agent: not of one on
    /// someone else's computer, whose reminders are theirs.
    public func canRemind(_ paneID: String) -> Bool {
        guard markable(paneID) != nil, let g = group(ofPane: paneID) else { return false }
        return !g.isRemote || g.isOnLinkedComputer
    }

    /// "Cancel Reminder (tomorrow at 09:00)", for an agent with one.
    public func cancelReminderTitle(_ paneID: String, now: Date = Date()) -> String? {
        guard canRemind(paneID), let a = panes[paneID]?.agent, a.hasReminder else { return nil }
        return "Cancel Reminder (\(whenLabel(unixMs: a.reminder.atUnixMs, now: now)))"
    }

    private func markable(_ paneID: String) -> Pane? {
        guard let p = panes[paneID], p.hasAgent, let g = group(ofPane: paneID), g.canDrive, !g.offline else { return nil }
        switch p.agent.state {
        case .idle, .errored: return p
        case .needsInput: return p.exited ? nil : p
        default: return nil
        }
    }

    public func mark(_ paneID: String, as mark: UnreadMark) {
        if mark == .unread, paneID == focusedPaneID ?? selectedTab?.focusedPaneID, let a = panes[paneID]?.agent {
            keptUnread = .init(paneID: paneID, since: a.stateSinceUnixMs)
        }
        sendMark(paneID, seen: mark == .read)
    }

    /// Puts the pane's agent away until then, when it's back with a
    /// notification, unless it has moved on.
    public func remind(_ paneID: String, at time: Date) {
        sendMark(paneID, seen: true, at: time)
    }

    public func cancelReminder(_ paneID: String) { sendMark(paneID, seen: true) }

    private func sendMark(_ paneID: String, seen: Bool, at time: Date? = nil) {
        Task {
            guard await run({
                $0.markAgent = .with {
                    $0.paneID = paneID
                    $0.seen = seen
                    if let time { $0.remindAtUnixMs = Int64(time.timeIntervalSince1970 * 1000) }
                }
            }) != nil else {
                if keptUnread?.paneID == paneID { keptUnread = nil }
                let why = lastError ?? "unknown error"
                showToast(why == "unsupported message" ? "Update Hammock on that computer first" : "Couldn't do that: \(why)")
                return
            }
            if let time { showToast("Reminding you \(whenLabel(time))") }
        }
    }

    /// Whether the pane is the one you marked as unread and haven't left,
    /// its agent still where it was.
    func isKeptUnread(_ paneID: String) -> Bool {
        guard let kept = keptUnread, kept.paneID == paneID, let p = panes[paneID] else { return false }
        // (Its item stays through a background task's turn, a new state.)
        return kept.since == p.agent.stateSinceUnixMs || attention.contains { $0.paneID == paneID && $0.putBack }
    }

    /// The pane's item, if it's back because you put it there or asked to be
    /// reminded: having its pane on screen as it comes isn't seeing it.
    public func broughtBack(_ paneID: String) -> AttentionItem? {
        attention.first { $0.paneID == paneID && ($0.putBack || $0.reminder) }
    }

    /// You left the pane you're in (another app, another screen): coming
    /// back to it is seeing it.
    public func leftPane() { keptUnread = nil }
}

/// A time to come, in this device's time: "at 15:01", "tomorrow at 09:00",
/// "Thursday at 10:00", "3 Dec at 10:00".
public func whenLabel(_ at: Date, now: Date = Date(), calendar: Calendar = .current) -> String {
    let time = at.formatted(date: .omitted, time: .shortened)
    let days = calendar.dateComponents([.day], from: calendar.startOfDay(for: now), to: calendar.startOfDay(for: at)).day ?? 0
    switch days {
    case ...0: return "at \(time)"
    case 1: return "tomorrow at \(time)"
    case 2...6: return "\(at.formatted(.dateTime.weekday(.wide))) at \(time)"
    default: return "\(at.formatted(.dateTime.day().month(.abbreviated))) at \(time)"
    }
}

func whenLabel(unixMs: Int64, now: Date = Date()) -> String {
    whenLabel(Date(timeIntervalSince1970: Double(unixMs) / 1000), now: now)
}
