import Foundation
import GhosttyVt

/// Find in a terminal (the Mac's find bar): Ghostty's own search, over the
/// screen and its scrollback (and the alternate screen's, while a full-screen
/// program shows), case-insensitive for ASCII letters. Its matches on screen
/// are marked in each frame (TerminalCell.found).
extension TerminalEngine {
    public struct SearchStatus: Equatable, Sendable {
        /// Matches found so far.
        public var matches = 0
        /// The current match, from 1 at the newest (the bottom); 0 for none.
        public var current = 0
        /// Caught up with everything on screen and in scrollback.
        public var complete = true
    }

    /// Whether a search is open (a find bar showing), even an empty one.
    public var searching: Bool { searcher != nil }

    /// Looks for `text` from now on: "" finds nothing (the bar's empty).
    /// The same text again keeps what was found, and the current match.
    public func search(_ text: String) {
        guard let terminal else { return }
        if searcher == nil { ghostty_search_new(nil, &searcher, terminal) }
        guard let searcher else { return }
        if text.isEmpty {
            ghostty_search_set(searcher, GHOSTTY_SEARCH_OPT_NEEDLE, nil)
            return
        }
        var bytes = Array(text.utf8)
        bytes.withUnsafeMutableBufferPointer { buf in
            var s = GhosttyString(ptr: buf.baseAddress, len: buf.count)
            ghostty_search_set(searcher, GHOSTTY_SEARCH_OPT_NEEDLE, &s)
        }
    }

    /// Closes the search: its matches are no longer marked.
    public func endSearch() {
        guard let searcher else { return }
        ghostty_search_free(searcher)
        self.searcher = nil
    }

    /// Works through the scrollback for a while (a bounded amount, so the
    /// main thread isn't held up by a long one), picking up new output too.
    /// True once it's caught up.
    @discardableResult
    public func advanceSearch(feeds: Int = 32) -> Bool {
        guard let searcher else { return true }
        var status = GHOSTTY_SEARCH_STATUS_FEED_REQUIRED
        for _ in 0..<max(feeds, 1) {
            ghostty_search_feed(searcher)
            ghostty_search_tick(searcher, &status)
            while status == GHOSTTY_SEARCH_STATUS_RUNNING { ghostty_search_tick(searcher, &status) }
            if status == GHOSTTY_SEARCH_STATUS_COMPLETE { return true }
        }
        return false
    }

    /// Makes the next match current (older: up the screen, into scrollback,
    /// as a search from the prompt goes), or the previous one (newer),
    /// wrapping at the ends, and scrolls to it if it's out of view.
    /// False when there's nothing to go to.
    @discardableResult
    public func selectMatch(older: Bool) -> Bool {
        guard let searcher else { return false }
        return (older ? ghostty_search_select_next(searcher) : ghostty_search_select_prev(searcher)) == GHOSTTY_SUCCESS
    }

    /// The current match's row in the viewport (from the top), nil when
    /// there's none, or it's out of view.
    public var currentMatchRow: Int? {
        guard let terminal, let searcher else { return nil }
        var sel = GhosttySelection()
        guard ghostty_search_get(searcher, GHOSTTY_SEARCH_DATA_SELECTED_MATCH, &sel) == GHOSTTY_SUCCESS else { return nil }
        var ref = sel.start
        var p = GhosttyPointCoordinate()
        guard ghostty_terminal_point_from_grid_ref(terminal, &ref, GHOSTTY_POINT_TAG_VIEWPORT, &p) == GHOSTTY_SUCCESS else { return nil }
        return Int(p.y)
    }

    /// What the search has found so far.
    public var searchStatus: SearchStatus {
        guard let searcher else { return SearchStatus() }
        var s = SearchStatus()
        var total = 0
        if ghostty_search_get(searcher, GHOSTTY_SEARCH_DATA_TOTAL_MATCHES, &total) == GHOSTTY_SUCCESS { s.matches = total }
        var index = 0
        if ghostty_search_get(searcher, GHOSTTY_SEARCH_DATA_SELECTED_INDEX, &index) == GHOSTTY_SUCCESS { s.current = index + 1 }
        var status = GHOSTTY_SEARCH_STATUS_COMPLETE
        ghostty_search_get(searcher, GHOSTTY_SEARCH_DATA_STATUS, &status)
        s.complete = status == GHOSTTY_SEARCH_STATUS_COMPLETE
        return s
    }

    /// Marks the search's matches in the viewport, and the current one.
    func markFound(_ f: inout TerminalFrame) {
        guard let terminal, let searcher, !f.cells.isEmpty else { return }
        var needle = GhosttyString()
        guard ghostty_search_get(searcher, GHOSTTY_SEARCH_DATA_NEEDLE, &needle) == GHOSTTY_SUCCESS else { return }
        // Caught up with this frame's screen first: grid references only
        // last until the terminal changes, and output may have arrived.
        ghostty_search_feed(searcher)
        var buf = GhosttySelectionBuffer(ptr: nil, cap: 0, len: 0)
        var matches: [GhosttySelection] = []
        if ghostty_search_get(searcher, GHOSTTY_SEARCH_DATA_VIEWPORT_MATCHES, &buf) == GHOSTTY_OUT_OF_SPACE, buf.len > 0 {
            matches = [GhosttySelection](repeating: GhosttySelection(), count: buf.len)
            let ok = matches.withUnsafeMutableBufferPointer { p -> Bool in
                var b = GhosttySelectionBuffer(ptr: p.baseAddress, cap: p.count, len: 0)
                return ghostty_search_get(searcher, GHOSTTY_SEARCH_DATA_VIEWPORT_MATCHES, &b) == GHOSTTY_SUCCESS
            }
            if !ok { matches = [] }
        }
        var selected = GhosttySelection()
        let hasSelected = ghostty_search_get(searcher, GHOSTTY_SEARCH_DATA_SELECTED_MATCH, &selected) == GHOSTTY_SUCCESS
        guard !matches.isEmpty || hasSelected else { return }

        // Rows are compared in screen coordinates (scrollback and all), so a
        // match running off the top or bottom of the view is cut there.
        var origin = GhosttyPoint()
        origin.tag = GHOSTTY_POINT_TAG_VIEWPORT
        origin.value.coordinate = GhosttyPointCoordinate(x: 0, y: 0)
        var originRef = GhosttyGridRef()
        guard ghostty_terminal_grid_ref(terminal, origin, &originRef) == GHOSTTY_SUCCESS,
              let top = screenPoint(terminal, originRef)?.y else { return }
        func mark(_ sel: GhosttySelection, _ found: TerminalCell.Found) {
            guard let a = screenPoint(terminal, sel.start), let b = screenPoint(terminal, sel.end) else { return }
            let (start, end) = (Int(a.y), Int(a.x)) <= (Int(b.y), Int(b.x)) ? (a, b) : (b, a)
            let rowCount = f.cells.count
            var y = Int(start.y) - Int(top), x = Int(start.x)
            let lastY = Int(end.y) - Int(top), lastX = Int(end.x)
            if lastY < 0 || y >= rowCount { return }
            if y < 0 { y = 0; x = 0 }
            while y < rowCount, y < lastY || (y == lastY && x <= lastX) {
                if x < f.cells[y].count {
                    if found == .current || f.cells[y][x].found == .none { f.cells[y][x].found = found }
                    x += 1
                } else {
                    y += 1
                    x = 0
                }
            }
        }
        for m in matches { mark(m, .match) }
        if hasSelected { mark(selected, .current) }
    }

    private func screenPoint(_ terminal: GhosttyTerminal, _ ref: GhosttyGridRef) -> GhosttyPointCoordinate? {
        var ref = ref
        var p = GhosttyPointCoordinate()
        return ghostty_terminal_point_from_grid_ref(terminal, &ref, GHOSTTY_POINT_TAG_SCREEN, &p) == GHOSTTY_SUCCESS ? p : nil
    }
}
