import HammockKit
import SwiftUI

/// Mark as Unread (or Read) and Remind Me, for a pane's agent: in the Pane
/// menu, where they're always there and dimmed when they don't apply
/// (`always`), and in the menus of its pane, its tab and its card, where
/// they show only when they do.
struct UnreadMenuItems: View {
    let model: AppModel
    let paneID: String?
    var always = false

    var body: some View {
        let mark = paneID.flatMap { model.unreadMark($0) }
        if always || mark != nil {
            Button((mark ?? .unread).title) { if let paneID, let mark { model.mark(paneID, as: mark) } }
                .keyboardShortcut(Keys.markUnread)
                .disabled(mark == nil)
        }
        let remind = paneID.map { model.canRemind($0) } ?? false
        if always || remind {
            Menu("Remind Me") {
                ForEach(RemindTime.options()) { t in
                    // (Its time afresh: a menu can be older than its click.)
                    Button(t.title) { if let paneID { Self.remind(model, paneID, t.id) } }
                        .keyboardShortcut(Keys.remind(t.id))
                }
                if let paneID, let cancel = model.cancelReminderTitle(paneID) {
                    Divider()
                    Button(cancel) { model.cancelReminder(paneID) }
                }
            }
            .disabled(!remind)
        }
    }

    static func remind(_ model: AppModel, _ paneID: String, _ id: RemindTime.ID) {
        guard let t = RemindTime.options().first(where: { $0.id == id }) else { return }
        model.remind(paneID, at: t.at)
    }

    /// Whether they'd show anything for the pane.
    static func any(_ model: AppModel, _ paneID: String) -> Bool { model.unreadMark(paneID) != nil || model.canRemind(paneID) }
}
