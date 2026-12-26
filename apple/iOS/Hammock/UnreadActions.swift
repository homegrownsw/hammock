import HammockKit

/// Mark as Unread (or Read) and Remind Me, for a pane's agent: in its
/// tab's menu, its own, and its row's. None while it's at work.
@MainActor
enum UnreadActions {
    static func entries(model: AppModel, paneID: String) -> [MenuEntry] {
        var out: [MenuEntry] = []
        if let mark = model.unreadMark(paneID) {
            out.append(.button(mark.title, systemImage: mark.symbol) { model.mark(paneID, as: mark) })
        }
        if model.canRemind(paneID) {
            var times: [MenuEntry] = RemindTime.options().map { t in
                .button(t.title, systemImage: symbol(t.id)) {
                    // (Its time afresh: a menu can be older than its tap.)
                    if let t = RemindTime.options().first(where: { $0.id == t.id }) { model.remind(paneID, at: t.at) }
                }
            }
            if let cancel = model.cancelReminderTitle(paneID) {
                times.append(.button(cancel, systemImage: "bell.slash") { model.cancelReminder(paneID) })
            }
            out.append(.submenu("Remind Me", systemImage: "bell", times))
        }
        return out
    }

    private static func symbol(_ t: RemindTime.ID) -> String {
        switch t {
        case .hour: "clock"
        case .evening: "moon"
        case .tomorrow: "sunrise"
        }
    }
}
