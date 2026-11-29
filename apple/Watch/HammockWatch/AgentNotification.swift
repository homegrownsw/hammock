import SwiftUI
import UserNotifications
import WatchKit

/// An agent's notification, drawn on the watch: its Group (marked when the
/// agent needs you) and session, what it says (a permission's command in
/// monospace), and your quick replies offered for Reply.
final class AgentNotificationController: WKUserNotificationHostingController<AgentNotificationView> {
    private var content = UNNotificationContent()
    private var session: WatchSession?
    private var groupPicture: Data?

    override var body: AgentNotificationView {
        AgentNotificationView(title: content.title, subtitle: content.subtitle, message: content.fullText,
                              session: session, groupPicture: groupPicture, permission: content.categoryIdentifier == AgentNotices.promptCategory)
    }

    override func didReceive(_ notification: UNNotification) {
        content = notification.request.content
        let info = content.userInfo
        if let host = info["host"] as? String, let pane = info["pane"] as? String {
            let stored = PhoneLink.stored()
            // The stored session is as the phone last sent it, maybe from
            // before this happened (still working as it finished): its
            // state is what the note says.
            session = stored?.session(host: host, pane: pane).map { $0.as(kind: info["k"] as? String) }
            groupPicture = session?.groupPicture.flatMap { stored?.groupPictures?[$0] }
        }
    }

    /// Reply's suggestions: your quick replies.
    override func suggestionsForResponseToAction(withIdentifier identifier: String, for notification: UNNotification, inputLanguage: String) -> [String] {
        let saved = PhoneLink.stored()?.quickReplies ?? []
        return WatchSuggestions.make(lastText: notification.request.content.fullText, quickReplies: saved)
    }
}

struct AgentNotificationView: View {
    let title: String
    let subtitle: String
    let message: String
    let session: WatchSession?
    let groupPicture: Data?
    let permission: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 6) {
                if let session {
                    ZStack(alignment: .bottomTrailing) {
                        groupIcon
                            .frame(width: 24, height: 24)
                        // Its state only when it needs you (the "!"): any
                        // other is clutter, and mostly it has just finished.
                        if session.state == .needsInput {
                            session.icon.background(Circle().fill(.black).padding(-1.5)).offset(x: 4, y: 4)
                        }
                    }
                }
                VStack(alignment: .leading, spacing: 0) {
                    Text(title).font(.headline).lineLimit(2)
                    if !subtitle.isEmpty { Text(subtitle).font(.footnote).foregroundStyle(.secondary).lineLimit(1) }
                }
            }
            if permission {
                Text(message)
                    .font(.system(.footnote, design: .monospaced))
                    .padding(8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(RoundedRectangle(cornerRadius: 10).fill(.white.opacity(0.1)))
            } else {
                Text(SessionRow.markdown(message)).font(.body)
            }
            if let s = session, PhoneLink.stored()?.showsMacNames == true {
                Text(s.hostName).font(.caption2).foregroundStyle(.secondary)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        // The platter leaves more room above than at its sides: even them up.
        .padding(.top, -14)
    }

    /// The Group's emoji or picture, as the iPhone shows it; else its symbol.
    @ViewBuilder private var groupIcon: some View {
        if let emoji = session?.groupIcon, !emoji.isEmpty {
            Text(emoji).font(.system(size: 18))
        } else if let data = groupPicture, let img = UIImage(data: data) {
            Image(uiImage: img).resizable().scaledToFit()
                .clipShape(RoundedRectangle(cornerRadius: 5, style: .continuous))
        } else {
            Image(systemName: "square.stack.3d.up").font(.system(size: 14)).foregroundStyle(.tint)
                .frame(width: 24, height: 24)
                .background(Circle().fill(.white.opacity(0.12)))
        }
    }
}

extension WatchSession {
    /// The session as a notification about it says it is now: kind is the
    /// note's "k" ("finished", "needs_input", "errored", their "program_"
    /// forms); as it is for any other.
    func `as`(kind: String?) -> WatchSession {
        var s = self
        switch kind?.replacingOccurrences(of: "program_", with: "") {
        case "finished": s.state = .idle
        case "needs_input": s.state = .needsInput
        case "errored": s.state = .errored
        default: return self
        }
        s.resting = false
        s.progress = nil
        s.asleep = false
        if s.state != .errored { s.waitingOnLimit = false }
        return s
    }
}

/// The iPhone's notification categories and actions, registered here too:
/// with Hammock on the watch, its buttons are handled here, and passed to
/// the phone, which alone can open the note they're about.
enum AgentNotices {
    static let replyCategory = "agentreply"
    static let replyAction = "agentreply.reply"
    static let promptCategory = "agentprompt"
    static let allowAction = "agentprompt.allow"
    static let denyAction = "agentprompt.deny"

    /// Each opens the watch app (foreground), so the phone is reachable to answer it.
    static func register() {
        let reply = UNTextInputNotificationAction(identifier: replyAction, title: "Reply", options: .foreground,
                                                  textInputButtonTitle: "Send", textInputPlaceholder: "Message")
        let allow = UNNotificationAction(identifier: allowAction, title: "Allow", options: .foreground)
        let deny = UNNotificationAction(identifier: denyAction, title: "Deny", options: [.foreground, .destructive])
        let grantAllow = UNNotificationAction(identifier: "grant.allow", title: "Allow", options: .foreground)
        let grantDeny = UNNotificationAction(identifier: "grant.deny", title: "Deny", options: [.foreground, .destructive])
        // A join's Let Drive… and the Hammock Key's Approve… need the phone (its card, Face ID): not here.
        let joinView = UNNotificationAction(identifier: "join.view", title: "Let View", options: .foreground)
        let joinDecline = UNNotificationAction(identifier: "join.decline", title: "Decline", options: [.foreground, .destructive])
        let keyDeny = UNNotificationAction(identifier: "key.deny", title: "Don't Allow", options: [.foreground, .destructive])
        UNUserNotificationCenter.current().setNotificationCategories([
            UNNotificationCategory(identifier: replyCategory, actions: [reply], intentIdentifiers: []),
            UNNotificationCategory(identifier: promptCategory, actions: [allow, deny], intentIdentifiers: []),
            UNNotificationCategory(identifier: "grant", actions: [grantAllow, grantDeny], intentIdentifiers: []),
            UNNotificationCategory(identifier: "join", actions: [joinView, joinDecline], intentIdentifiers: []),
            UNNotificationCategory(identifier: "hammockkey", actions: [keyDeny], intentIdentifiers: []),
        ])
    }

    /// A button chosen: the phone answers it. If it couldn't, a
    /// notification here says why.
    static func handle(_ response: UNNotificationResponse) async {
        let action = response.actionIdentifier
        guard action != UNNotificationDefaultActionIdentifier, action != UNNotificationDismissActionIdentifier,
              let sealed = response.notification.request.content.userInfo["e"] as? String else { return }
        let text = (response as? UNTextInputNotificationResponse)?.userText ?? ""
        do {
            _ = try await PhoneLink.shared.ask(.notificationAction(action: action, sealed: sealed, text: text, delivered: response.notification.date))
            WKInterfaceDevice.current().play(.success)
            await PhoneLink.shared.refresh()
        } catch {
            let c = UNMutableNotificationContent()
            c.title = response.notification.request.content.title
            c.body = error.localizedDescription
            c.userInfo = response.notification.request.content.userInfo
            try? await UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: response.notification.request.identifier, content: c, trigger: nil))
        }
    }
}

extension UNNotificationContent {
    /// What it says, at more length when the note has more (a finished
    /// agent's reply, "m"): the long look has room for it.
    var fullText: String {
        guard let more = userInfo["m"] as? String, !more.isEmpty else { return body }
        return more
    }
}
