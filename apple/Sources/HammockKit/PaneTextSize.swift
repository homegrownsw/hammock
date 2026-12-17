import Foundation

/// Bigger, Smaller and Actual Size for the panes that aren't terminals or
/// pages: each changes its kind's own text size setting, the one its
/// Settings controls change. The agent view has its text and code sizes;
/// editors, diffs, files and logs share the editor's (logs a little smaller).
public enum PaneTextSize {
    public static let agentRange: ClosedRange<Double> = 9...28
    public static let agentCodeRange: ClosedRange<Double> = 8...26
    public static let editorRange: ClosedRange<Double> = 6...36
    /// How much smaller a log's entries are than the editor's text.
    public static let logInset: Double = 1.5

    /// One press of Bigger (delta > 0) or Smaller (< 0), kept within range;
    /// a size already outside it (set by hand) only moves back towards it.
    public static func step(_ size: Double, by delta: Double, in range: ClosedRange<Double>) -> Double {
        delta > 0 ? max(size, min(size + delta, range.upperBound)) : min(size, max(size + delta, range.lowerBound))
    }

    /// The size editors, diffs and files use: the editor's own, or else the
    /// terminal's (its configured size, not zoomed).
    @MainActor public static func editorSize(terminal: Double) -> Double {
        let p = Prefs.shared
        return p.string(.editorFontSize).isEmpty ? terminal : p.double(.editorFontSize)
    }

    /// Bigger or Smaller in an editor, diff, files or log pane; 0 goes back to
    /// following the terminal's size.
    @MainActor public static func zoomEditor(by delta: Double, terminal: Double) {
        let p = Prefs.shared
        if delta == 0 { return p.set(.editorFontSize, "") }
        p.set(.editorFontSize, step(editorSize(terminal: terminal), by: delta, in: editorRange))
    }

    /// Bigger or Smaller in an agent view, its text and code together; 0
    /// resets both.
    @MainActor public static func zoomAgent(by delta: Double) {
        let p = Prefs.shared
        if delta == 0 {
            p.reset(.agentFontSize)
            p.reset(.agentCodeFontSize)
            return
        }
        p.set(.agentFontSize, step(p.double(.agentFontSize), by: delta, in: agentRange))
        p.set(.agentCodeFontSize, step(p.double(.agentCodeFontSize), by: delta, in: agentCodeRange))
    }
}
