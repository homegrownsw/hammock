import AppKit
import HammockKit
import UserNotifications

/// Which events notify, set in Settings ▸ Notifications (the config file).
enum NotifyPrefs {
    static let needsInput = Pref("notify-needs-input", defaults: "notify.needsInput", true)
    static let grants = Pref("notify-permission", defaults: "notify.grants", true)
    static let finished = Pref("notify-finished", defaults: "notify.finished", true)
    static let errored = Pref("notify-error", defaults: "notify.errored", true)
    /// An agent answering your comments on a diff (off: an agent fixing ten
    /// comments would send ten, and you hear when it finishes anyway).
    static let reviewReplies = Pref("notify-review-replies", defaults: "notify.reviewReplies", false)
    /// Other programs reporting what they're doing (OSC 7501: brew, a
    /// deploy script), apart from agents.
    static let programNeedsInput = Pref("notify-program-needs-input", defaults: "notify.program.needsInput", true)
    static let programFinished = Pref("notify-program-finished", defaults: "notify.program.finished", true)
    static let programErrored = Pref("notify-program-error", defaults: "notify.program.errored", true)
    /// Retired: off, AppConfig sets each kind's sound to none instead
    /// (migrateSoundSwitch). Still read from UserDefaults (Pref.mac) and the
    /// config file for that.
    static let sound = Pref("notify-sound", defaults: "notify.sound", true)
    /// Also for the tab you're looking at.
    static let whenVisible = Pref("notify-current-tab", defaults: "notify.whenVisible", false)
    /// The count on the Dock icon.
    static let badge = Pref("dock-badge", defaults: "notify.badge", true)
    /// How long the Mac goes untouched before notifications go to paired
    /// phones: a duration hmkd reads ("5m").
    static let phoneAfter = Pref("notify-phone-after", defaults: "notify.phoneAfter", .string, "5m")
    /// Where they show: a NotifyStyle.
    static let style = Pref("notify-style", defaults: "notify.style", .string, NotifyStyle.auto.rawValue, renamed: ["inApp": NotifyStyle.inApp.rawValue])

    /// The sound each kind of notification plays: an AlertSound's name.
    static let soundNeedsInput = Pref("notify-sound-needs-input", defaults: "notify.sound.needsInput", .string, AlertSound.chime)
    static let soundPermission = Pref("notify-sound-permission", defaults: "notify.sound.permission", .string, AlertSound.chime)
    static let soundFinished = Pref("notify-sound-finished", defaults: "notify.sound.finished", .string, AlertSound.kalimba)
    static let soundError = Pref("notify-sound-error", defaults: "notify.sound.error", .string, AlertSound.low)
    static let soundOther = Pref("notify-sound-other", defaults: "notify.sound.other", .string, AlertSound.kalimba)
    static let sounds = [soundNeedsInput, soundPermission, soundFinished, soundError, soundOther]

    /// The sound a notification of this kind plays: its own setting, or its
    /// default if that names a sound that's gone.
    @MainActor static func soundName(_ kind: Pref) -> String {
        let name = Prefs.shared.string(kind)
        return AlertSound.exists(name) ? name : kind.fallback
    }

    @MainActor static func on(_ pref: Pref) -> Bool { Prefs.shared.bool(pref) }
}

/// Posts notifications for attention items, skipping panes the user is
/// already looking at: to Notification Center (which needs an app bundle) or
/// as cards in the window (InAppNotices), as NotifyStyle says. Withdraws them
/// once what they were about is dealt with.
@MainActor
final class Notifier: NSObject, UNUserNotificationCenterDelegate {
    static let shared = Notifier()
    private var center: UNUserNotificationCenter? {
        Bundle.main.bundleIdentifier == nil ? nil : UNUserNotificationCenter.current()
    }

    func setUp() {
        guard let center else { return }
        center.delegate = self
        // In place before the first notification.
        NotifyPrefs.sounds.forEach { AlertSound.prepare(Prefs.shared.string($0)) }
        // Someone asking to join: let them view or decline from the banner;
        // driving is decided in Hammock, where the card shows their key.
        let drive = UNNotificationAction(identifier: "join.drive", title: "Let Drive…", options: .foreground)
        let view = UNNotificationAction(identifier: "join.view", title: "Let View")
        let decline = UNNotificationAction(identifier: "join.decline", title: "Decline", options: .destructive)
        // An agent's permission prompt: answered as Needs You's Allow and Deny.
        let allow = UNNotificationAction(identifier: AgentPromptNotice.allowAction, title: "Allow")
        let deny = UNNotificationAction(identifier: AgentPromptNotice.denyAction, title: "Deny", options: .destructive)
        center.setNotificationCategories([
            UNNotificationCategory(identifier: "join", actions: [drive, view, decline], intentIdentifiers: []),
            UNNotificationCategory(identifier: AgentPromptNotice.category, actions: [allow, deny], intentIdentifiers: []),
        ])
    }

    /// Posts a notification, asking macOS for permission the first time:
    /// when an agent first needs you, so the prompt makes sense, rather than
    /// at launch.
    private func post(_ request: UNNotificationRequest) {
        guard let center else { return }
        Task {
            if await center.notificationSettings().authorizationStatus == .notDetermined {
                guard (try? await center.requestAuthorization(options: [.alert, .sound, .badge])) == true else { return }
            }
            // Dealt with while macOS was asked (the permission prompt waits
            // for you): withdrawn already, so not posted now.
            guard Self.stillLive(request) else { return }
            try? await center.add(request)
        }
    }

    /// Shows a notification where Settings says: in the window (playing its
    /// sound here, as Notification Center would) or as a macOS notification,
    /// with the sound Settings picks for its kind (a NotifyPrefs sound).
    /// `open` is what clicking the card does.
    private func deliver(_ request: UNNotificationRequest, sound kind: Pref, icon: InAppNotice.Icon, open: (@MainActor () -> Void)? = nil) {
        let sound = NotifyPrefs.soundName(kind)
        guard NotifyStyle.current.showsInAppNow else {
            let content = (request.content.mutableCopy() as? UNMutableNotificationContent) ?? UNMutableNotificationContent()
            content.sound = AlertSound.notification(sound)
            return post(UNNotificationRequest(identifier: request.identifier, content: content, trigger: request.trigger))
        }
        let c = request.content
        InAppNotices.shared.post(InAppNotice(id: request.identifier, icon: icon, title: c.title, subtitle: c.subtitle, body: c.body,
                                             live: c.userInfo[Self.live] != nil, open: open))
        AlertSound.play(sound)
    }

    /// An agent's notification's sound, by what it's doing.
    private static func sound(for state: AgentState) -> Pref {
        switch state {
        case .needsInput: NotifyPrefs.soundNeedsInput
        case .idle: NotifyPrefs.soundFinished
        case .errored: NotifyPrefs.soundError
        default: NotifyPrefs.soundOther
        }
    }

    /// Clicking a card about a pane: as clicking its macOS notification does.
    private static func reveal(_ paneID: String) -> @MainActor () -> Void {
        { WorkspaceWindow.show(); AppModelRegistry.shared?.reveal(paneID: paneID) }
    }

    /// Whether its kind's setting is on.
    private static func wants(_ item: AttentionItem) -> Bool {
        switch item.state {
        case .needsInput: NotifyPrefs.on(item.program ? NotifyPrefs.programNeedsInput : NotifyPrefs.needsInput)
        case .idle: NotifyPrefs.on(item.program ? NotifyPrefs.programFinished : NotifyPrefs.finished)
        case .errored: NotifyPrefs.on(item.program ? NotifyPrefs.programErrored : NotifyPrefs.errored)
        default: true
        }
    }

    func notify(_ item: AttentionItem, pane: Pane?, model: AppModel) {
        updateBadge(model)
        // With computers linked, the one you used last tells you (its
        // sidebar has every computer's agents).
        guard model.notifiesHere, !model.mutedByFocus(paneID: item.paneID) else { return }
        // One you asked to be reminded of comes whatever its kind's setting,
        // and with its pane on screen.
        if !item.reminder, !Self.wants(item) { return }
        // Presence-aware: if the app is active and the pane is on screen, don't interrupt.
        if !item.reminder, !NotifyPrefs.on(NotifyPrefs.whenVisible), WorkspacePresence.watching(item.paneID, model) { return }
        // A permission prompt the daemon hasn't read off the screen yet (the
        // agent says it's asking just before it draws the menu): wait a
        // moment for it, so the notification can offer Allow and Deny.
        if item.state == .needsInput, !item.question, !item.program, item.promptID.isEmpty, !NotifyStyle.current.showsInAppNow {
            Task {
                var item = item
                for _ in 0..<12 {
                    try? await Task.sleep(for: .milliseconds(200))
                    // Dealt with meanwhile: nothing to tell.
                    guard let now = model.attention.first(where: { $0.id == item.id }), now.createdUnixMs == item.createdUnixMs else { return }
                    item = now
                    if !now.promptID.isEmpty { break }
                }
                post(item, pane: model.panes[item.paneID] ?? pane, model: model)
            }
            return
        }
        post(item, pane: pane, model: model)
    }

    /// An agent's notification, as notify decided to show it.
    private func post(_ item: AttentionItem, pane: Pane?, model: AppModel) {
        let content = UNMutableNotificationContent()
        // The tab as the sidebar names it ("Tab 2" when unnamed), in its Group.
        let tab = pane.flatMap { model.tab(of: $0) }
        content.title = tab.map { model.title(of: $0) } ?? (item.paneID.isEmpty ? "Hammock" : "Agent") // (none: Hammock's own)
        if let s = pane.flatMap({ model.schedule(for: $0) }) {
            content.subtitle = "Automation · \(s.name)"
        } else if let group = tab.flatMap({ model.group(of: $0) }) {
            content.subtitle = (group.icon.isEmpty ? "" : group.icon + " ") + model.title(of: group)
        }
        // As phones are told (the daemon's pushes).
        content.body = item.noticeBody(who: pane?.displayName.capitalized ?? "Agent")
        content.userInfo = ["paneID": item.paneID, Self.live: true]
        if AgentPromptNotice.offers(item) {
            // Allow and Deny, for the prompt it shows now (never another one).
            content.categoryIdentifier = AgentPromptNotice.category
            content.userInfo["promptID"] = item.promptID
        }
        content.threadIdentifier = item.paneID
        deliver(UNNotificationRequest(identifier: item.id, content: content, trigger: nil), sound: Self.sound(for: item.state), icon: .agent(item.state), open: Self.reveal(item.paneID))
    }

    /// An agent replied in, or started, threads on a diff you're reviewing,
    /// while you're not looking at it.
    func notifyReview(_ pane: Pane, new: Int, model: AppModel) {
        guard model.notifiesHere, NotifyPrefs.on(NotifyPrefs.reviewReplies), new > 0, !model.mutedByFocus(paneID: pane.id) else { return }
        if WorkspacePresence.watching(pane.id, model) { return }
        let content = UNMutableNotificationContent()
        let tab = model.tab(of: pane)
        content.title = tab.map { model.title(of: $0) } ?? "Review"
        content.subtitle = pane.diff.title
        let who = model.panes[pane.diff.targetPaneID].map { AgentCatalog.shortName(of: $0.agent.harness) } ?? "The agent"
        content.body = new == 1 ? "\(who) replied to your review" : "\(who) replied to your review (\(new) new)"
        content.userInfo = ["paneID": pane.id]
        content.threadIdentifier = pane.id
        deliver(UNNotificationRequest(identifier: "review-" + pane.id, content: content, trigger: nil), sound: NotifyPrefs.soundOther, icon: .agent(.idle),
                open: Self.reveal(pane.id))
    }

    /// A scheduled run ended (the daemon raises no "finished" item for
    /// one): as its schedule's Notify me says. Questions on the way go
    /// through Needs You, as any agent's.
    func notifyRun(_ run: ScheduleRun, of s: Schedule, model: AppModel) {
        guard model.notifiesHere, s.notifies(run.status), !model.mutedByFocus(tabID: run.tabID) else { return }
        // Its tab in front of you: you saw it end.
        if !NotifyPrefs.on(NotifyPrefs.whenVisible), let tab = model.tabs[run.tabID],
           AppModel.shownPaneIDs(of: tab).contains(where: { WorkspacePresence.watching($0, model) }) { return }
        let content = UNMutableNotificationContent()
        content.title = s.name
        content.subtitle = ScheduleText.groupName(model, s)
        switch run.status {
        case .ready: content.body = run.note.isEmpty ? "Ready" : run.note
        case .gaveUp: content.body = "Gave up after waiting \(Schedule.durationText(minutes: s.givesUpAfter)) for you"
        default:
            let why = !run.note.isEmpty ? run.note : s.kind == "command" ? "exit code \(run.exitCode)" : "it hit an error"
            content.body = "Failed: " + why
        }
        content.userInfo = ["scheduleID": s.id, "scheduleRunID": run.id]
        content.threadIdentifier = "schedule-" + s.id
        let state: AgentState = run.status == .ready ? .idle : .errored
        deliver(UNNotificationRequest(identifier: "run-" + run.id, content: content, trigger: nil),
                sound: run.status == .ready ? NotifyPrefs.soundFinished : NotifyPrefs.soundError, icon: .agent(state)) {
            Self.openRun(scheduleID: s.id, runID: run.id)
        }
    }

    /// Clicking a run's notification: its tab, its session resumed if
    /// that's closed, or else the schedule in the list.
    private static func openRun(scheduleID: String, runID: String) {
        NSApp.activate()
        guard let model = AppModelRegistry.shared, let s = model.schedules[scheduleID] else { return }
        if let run = s.runs.first(where: { $0.id == runID }), run.hasTab(in: model) || (s.kind != "command" && !run.sessionID.isEmpty) {
            WorkspaceWindow.show()
            Task { await model.open(run, of: s) }
        } else {
            ScheduleUI.shared.showList(select: scheduleID)
        }
    }

    func notifyGrant(_ grant: GrantRequest, model: AppModel) {
        updateBadge(model)
        // Your other computers' agents ask here too: the one you used last tells you.
        guard model.notifiesHere, NotifyPrefs.on(NotifyPrefs.grants), !model.mutedByFocus(paneID: grant.requesterPaneID) else { return }
        let content = UNMutableNotificationContent()
        content.title = grant.person ? "Allow this?" : "Permission requested"
        if let origin = grant.originText {
            content.subtitle = origin
        } else if let tab = model.panes[grant.requesterPaneID].flatMap({ model.tab(of: $0) }) {
            content.subtitle = model.title(of: tab)
        }
        content.body = grant.titleText
        content.userInfo = ["paneID": grant.requesterPaneID, Self.live: true]
        // With its agent's other notifications (Hammock's own requests together).
        content.threadIdentifier = grant.requesterPaneID.isEmpty ? "permissions" : grant.requesterPaneID
        deliver(UNNotificationRequest(identifier: grant.id, content: content, trigger: nil), sound: NotifyPrefs.soundPermission, icon: .agent(.needsInput), open: Self.reveal(grant.requesterPaneID))
    }

    /// Someone asks to join a Group you share: let them view or decline from
    /// the banner; driving is decided in Hammock, where the card shows their key.
    func notifyJoin(_ req: JoinRequest, model: AppModel) {
        let content = UNMutableNotificationContent()
        let who = model.people[req.userID]
        let group = model.groups.first { $0.id == req.groupID }
        content.title = "\(who?.name ?? "Someone") wants to join"
        content.subtitle = group.map { model.title(of: $0) } ?? ""
        content.body = [who.map { "From \($0.deviceName)." }, req.keyWarning(name: who?.name).map { $0 + "." }]
            .compactMap { $0 }.joined(separator: " ")
        content.categoryIdentifier = "join"
        content.userInfo = ["joinID": req.id, Self.live: true]
        content.threadIdentifier = "join-" + req.groupID // a Group's requests together
        // As a card, a click opens Hammock, where the join card in Needs You decides.
        deliver(UNNotificationRequest(identifier: req.id, content: content, trigger: nil), sound: NotifyPrefs.soundOther, icon: .symbol("person.badge.plus"), open: { WorkspaceWindow.show() })
    }

    /// Another computer of yours asks to link: its code, to check on both.
    func notifyLink(_ req: LinkRequest) {
        guard !req.code.isEmpty else { return } // shown once it has one
        let content = UNMutableNotificationContent()
        content.title = "\(req.name) wants to link"
        content.body = "Check the code on both computers: \(req.code)"
        content.userInfo = [Self.live: true]
        deliver(UNNotificationRequest(identifier: req.id, content: content, trigger: nil), sound: NotifyPrefs.soundOther, icon: .symbol("link"))
    }

    /// A device paired with this Mac: worth knowing even when you did it,
    /// and more so when you didn't.
    func notifyPaired(_ device: String) {
        let content = UNMutableNotificationContent()
        content.title = "\(device.isEmpty ? "A device" : device) paired"
        content.body = "It can now reach this Mac’s Groups. Remove it in Settings ▸ Your Devices."
        deliver(UNNotificationRequest(identifier: "paired-\(Date().timeIntervalSince1970)", content: content, trigger: nil), sound: NotifyPrefs.soundOther,
                icon: .symbol("iphone"))
    }

    /// Marks a notification about something that can still need you (an
    /// agent, a grant, a join or link request), which goes once that's dealt
    /// with. Ones posted before it existed are told by their paneID or
    /// joinID, or a link request's id.
    private static let live = "live"

    private static func isLive(_ request: UNNotificationRequest) -> Bool {
        let info = request.content.userInfo
        return info[live] != nil || info["paneID"] != nil || info["joinID"] != nil || request.identifier.hasPrefix("ln_")
    }

    /// Whether what a notification is about still needs you (always, for one
    /// that isn't about anything that clears).
    private static func stillLive(_ request: UNNotificationRequest) -> Bool {
        guard request.content.userInfo[live] != nil, let model = AppModelRegistry.shared else { return true }
        return model.liveNoticeIDs.contains(request.identifier)
    }

    /// What these notifications were about is dealt with (answered, seen,
    /// cleared, withdrawn): take them out of Notification Center and the
    /// window. An agent's newer state replaces its pane's notification by
    /// itself, as the item keeps its id.
    func withdraw(_ ids: [String]) {
        ids.forEach(InAppNotices.shared.dismiss)
        center?.removeDeliveredNotifications(withIdentifiers: ids)
        center?.removePendingNotificationRequests(withIdentifiers: ids)
    }

    /// After connecting (and at launch): withdraws notifications about things
    /// no longer live, including ones left from before Hammock last quit.
    func reconcile(_ model: AppModel) {
        let live = model.liveNoticeIDs
        InAppNotices.shared.dismissAll { $0.live && !live.contains($0.id) }
        guard let center else { return }
        Task {
            let delivered = await center.deliveredNotifications()
            // Read again: something raised (and posted) while macOS answered is live.
            let live = model.liveNoticeIDs
            let stale = delivered.filter { Self.isLive($0.request) && !live.contains($0.request.identifier) }
                .map(\.request.identifier)
            if !stale.isEmpty { center.removeDeliveredNotifications(withIdentifiers: stale) }
        }
    }

    func updateBadge(_ model: AppModel) {
        // Focus muting the other Groups: only the focused one's count.
        let n = model.focusMutes
            ? AppModel.badgeCount(attention: NeedsYouView.attention(model), grants: NeedsYouView.grants(model).count,
                                  joinRequests: model.joinRequests.count, keyRequests: model.hammockKeyRequests.count)
            : model.badgeCount
        NSApp.dockTile.badgeLabel = n > 0 && NotifyPrefs.on(NotifyPrefs.badge) ? "\(n)" : nil
    }

    /// Whether macOS lets Hammock notify, for Settings.
    func authorization() async -> UNAuthorizationStatus {
        guard let center else { return .denied }
        return await center.notificationSettings().authorizationStatus
    }

    /// Asks macOS now (Settings ▸ Notifications' Allow), rather than when an
    /// agent first needs you; what it says.
    func requestAuthorization() async -> UNAuthorizationStatus {
        guard let center else { return .denied }
        _ = try? await center.requestAuthorization(options: [.alert, .sound, .badge])
        return await authorization()
    }

    /// A test in the chosen style: from Settings, Hammock is in front, so the
    /// automatic style shows the card.
    func sendTest() {
        let content = UNMutableNotificationContent()
        content.title = "Hammock"
        content.body = NotifyStyle.current.showsInAppNow
            ? "Notifications are working. Agents that need you show up here."
            : "Notifications are working. You'll hear about agents that need you here."
        deliver(UNNotificationRequest(identifier: "test-\(Date().timeIntervalSince1970)", content: content, trigger: nil), sound: NotifyPrefs.soundNeedsInput,
                icon: .symbol("bell"))
    }

    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse) async {
        if let joinID = response.notification.request.content.userInfo["joinID"] as? String {
            let action = response.actionIdentifier
            await MainActor.run {
                guard let model = AppModelRegistry.shared, let req = model.joinRequests.first(where: { $0.id == joinID }) else { return }
                switch action {
                // Driving is decided on the join card in Needs You, with the key in view.
                case "join.view": model.respond(to: req, role: .viewer)
                case "join.decline": model.respond(to: req, role: nil)
                default: WorkspaceWindow.show() // decide in Needs You
                }
            }
            return
        }
        if let scheduleID = response.notification.request.content.userInfo["scheduleID"] as? String {
            let runID = response.notification.request.content.userInfo["scheduleRunID"] as? String ?? ""
            await MainActor.run { Self.openRun(scheduleID: scheduleID, runID: runID) }
            return
        }
        guard let paneID = response.notification.request.content.userInfo["paneID"] as? String else { return }
        if let allow = AgentPromptNotice.allows(response.actionIdentifier),
           let prompt = response.notification.request.content.userInfo["promptID"] as? String {
            nonisolated(unsafe) let request = response.notification.request
            await answer(request, pane: paneID, prompt: prompt, allow: allow)
            return
        }
        await MainActor.run {
            WorkspaceWindow.show()
            AppModelRegistry.shared?.reveal(paneID: paneID)
        }
    }

    /// Allow or Deny on an agent's permission-prompt notification (which
    /// macOS took away as it was chosen). If nothing was pressed, it comes
    /// back saying so, for you to open the pane and choose there; if the
    /// answer never got to the daemon, as it was, to try again.
    private func answer(_ request: UNNotificationRequest, pane: String, prompt: String, allow: Bool) async {
        guard let model = AppModelRegistry.shared else { return }
        let outcome = await model.answerPrompt(pane: pane, item: request.identifier, prompt: prompt, allow: allow)
        guard outcome != .answered, let content = request.content.mutableCopy() as? UNMutableNotificationContent else { return }
        content.sound = nil
        if outcome == .refused {
            content.body = AgentPromptNotice.couldntAnswer
            content.categoryIdentifier = ""
        }
        post(UNNotificationRequest(identifier: request.identifier, content: content, trigger: nil))
    }

    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification) async -> UNNotificationPresentationOptions {
        [.banner, .sound]
    }
}
