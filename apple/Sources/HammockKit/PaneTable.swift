import Foundation
import Observation

/// The panes by id, each observed on its own: a view that reads one is
/// woken by that one's changes, not by every pane's (with agents working,
/// some pane changes many times a second, and the whole window and the main
/// menu read `panes`). One that goes through them all (`values`) is woken by
/// any, and one that only asks which there are (`keys`) as they come and go.
@MainActor
public final class PaneTable {
    /// Something observed: `see` it while drawing, `changed` wakes who did.
    @Observable
    final class Mark {
        private var version = 0
        func see() { _ = version }
        func changed() { version &+= 1 }
    }

    private var all: [String: Pane] = [:]
    /// Who's reading each pane: made as one's asked for (one not there yet
    /// too, so its arrival is news), gone with the pane.
    private var marks: [String: Mark] = [:]
    private let any = Mark(), membership = Mark()

    public init() {}

    public internal(set) subscript(id: String) -> Pane? {
        get {
            let mark = marks[id] ?? Mark()
            marks[id] = mark
            mark.see()
            return all[id]
        }
        set {
            let had = all[id] != nil
            guard had || newValue != nil else { return }
            all[id] = newValue
            // Forgotten first: whoever it wakes asks again, for a new one.
            let mark = newValue == nil ? marks.removeValue(forKey: id) : marks[id]
            mark?.changed()
            any.changed()
            if had != (newValue != nil) { membership.changed() }
        }
    }

    /// The pane as it is, watching nothing.
    func unobserved(_ id: String) -> Pane? { all[id] }

    /// Every pane, woken by none: for what's worked out after each update.
    var unobservedValues: Dictionary<String, Pane>.Values { all.values }

    /// Sets a pane without waking anyone (nothing on screen shows the change).
    func setQuietly(_ pane: Pane) { all[pane.id] = pane }

    public var values: Dictionary<String, Pane>.Values { any.see(); return all.values }
    public var keys: Dictionary<String, Pane>.Keys { membership.see(); return all.keys }

    func removeAll() {
        guard !all.isEmpty else { return }
        all = [:]
        let gone = marks
        marks = [:]
        gone.values.forEach { $0.changed() }
        any.changed()
        membership.changed()
    }
}
