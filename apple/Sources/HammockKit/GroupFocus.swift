import Foundation

/// Focus: the Mac's main window shows one Group on its own (its sidebar
/// lists only that Group's tabs) until you turn it off. Next and Previous
/// Tab stay in the Group; Next and Previous Group, and a Group you make,
/// move Focus there; going anywhere else (a notification, Needs You, the
/// palette) turns it off.
extension AppModel {
    /// The Group Focus shows, while it's on and the Group is here.
    public var focusedGroup: WorkspaceGroup? {
        guard let id = focusedGroupID else { return nil }
        return groups.first { $0.id == id }
    }

    /// Focuses the Group (selecting it, if you're elsewhere), or turns Focus off (nil).
    public func setFocus(_ groupID: String?) {
        guard let groupID else {
            focusedGroupID = nil
            return
        }
        guard groups.contains(where: { $0.id == groupID }) else { return }
        focusedGroupID = groupID
        if currentGroup?.id != groupID { selectGroup(groupID) }
    }

    /// Focus on the current Group, or off when it's on.
    public func toggleFocus() {
        setFocus(focusedGroup == nil ? currentGroup?.id : nil)
    }

    /// Whether a tab is outside the focused Group (false with Focus off).
    public func outsideFocus(tabID: String) -> Bool {
        guard let f = focusedGroup else { return false }
        guard tabs[tabID] != nil else { return false }
        return !f.tabIds.contains(tabID)
    }

    /// Whether a pane is outside the focused Group (false with Focus off, or
    /// for a pane this app doesn't know).
    public func outsideFocus(paneID: String) -> Bool {
        guard let tab = panes[paneID]?.tabID else { return false }
        return outsideFocus(tabID: tab)
    }

    /// A Group about to be made from this window: if you're focused, Focus
    /// moves to it once it's selected.
    func carryFocus(to id: String) {
        if focusedGroup != nil { focusCarry = id }
    }

    /// After the selection moves: to a Group you just made, Focus follows;
    /// anywhere else outside the focused Group, it turns off.
    func keepFocus() {
        guard let f = focusedGroupID else { return }
        guard let here = selectedTab?.groupID ?? selectedEmptyGroup?.id, here != f else { return }
        if here == focusCarry {
            focusedGroupID = here
        } else if groups.contains(where: { $0.id == f }) {
            focusedGroupID = nil
        }
        focusCarry = nil
    }

    /// The computer filter hid the focused Group: Focus turns off.
    func dropHiddenFocus() {
        guard let f = focusedGroupID, groups.contains(where: { $0.id == f }), !shownGroups.contains(where: { $0.id == f }) else { return }
        focusedGroupID = nil
    }
}
