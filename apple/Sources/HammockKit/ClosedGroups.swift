import Foundation

/// A Group closed on the computer this app is connected to, remembered by
/// its daemon (closedgroups.go) so it can come back: its name, emoji,
/// folder, place, picture and browser logins. Shared by the Mac and iOS.
public typealias ClosedGroup = Hammock_V1_ClosedGroup

extension AppModel {
    /// Keeps the closed Groups from a state update, newest first.
    func applyClosedGroups(_ u: Hammock_V1_StateUpdate) {
        guard u.full || !u.closedGroups.isEmpty || !u.forgottenClosedGroupIds.isEmpty else { return }
        var list = u.full ? [] : closedGroups
        let changed = Set(u.closedGroups.map(\.group.id)).union(u.forgottenClosedGroupIds)
        list.removeAll { changed.contains($0.group.id) }
        list += u.closedGroups
        list.sort { $0.closedUnixMs != $1.closedUnixMs ? $0.closedUnixMs > $1.closedUnixMs : $0.group.id < $1.group.id }
        if list != closedGroups { closedGroups = list }
    }

    /// How a closed Group is listed: its name, else its folder's name.
    public func title(of closed: ClosedGroup) -> String {
        let g = closed.group
        if !g.name.isEmpty { return g.name }
        let folder = g.folder
        if folder.isEmpty { return "Group" }
        return (folder as NSString).lastPathComponent
    }

    /// Reopen Group: brings closed Group `id` back as it was (its tabs, if
    /// Reopen Closed still has them, else a shell in its folder) and shows it.
    public func reopenGroup(_ id: String) async {
        guard let back = await run({ $0.reopenGroup = .with { $0.groupID = id } })?.created.id, !back.isEmpty else { return }
        selectGroup(back)
    }
}
