import Foundation
import Observation
import SwiftUI

/// A pane's find bar (the Mac's, over a terminal, the agent view or a diff):
/// what's looked for, and what was found. The pane's own view does the
/// looking (`search`) and says what it found (`found`), now and as what it
/// shows changes.
@MainActor
@Observable
public final class FindState {
    public var open = false
    public var text = ""
    public private(set) var matches = 0
    /// The current match, from 1; 0 for none.
    public private(set) var current = 0
    /// Still looking (a long scrollback): the count may grow.
    public private(set) var searching = false

    /// Looks for `text`: step 0 when it changes (the first match, or the
    /// one nearest the current), 1 the next match, -1 the previous.
    @ObservationIgnored public var search: ((_ text: String, _ step: Int) -> Void)?
    /// The bar closed: the matches are no longer shown.
    @ObservationIgnored public var end: (() -> Void)?

    public init() {}

    public func found(_ matches: Int, current: Int, searching: Bool = false) {
        if self.matches != matches { self.matches = matches }
        if self.current != current { self.current = current }
        if self.searching != searching { self.searching = searching }
    }

    /// Opens the bar (or keeps it open), finding what it had again.
    public func show() {
        open = true
        if !text.isEmpty { search?(text, 0) }
    }

    /// The next match (1) or the previous (-1); opens the bar when it's shut.
    public func step(_ d: Int) {
        guard open else { return show() }
        guard !text.isEmpty else { return }
        search?(text, d)
    }

    public func close() {
        guard open else { return }
        open = false
        end?()
        found(0, current: 0)
    }
}

extension EnvironmentValues {
    /// The pane's find bar, for the agent view's page to look in (the Mac's).
    @Entry public var agentFind: FindState?
}
