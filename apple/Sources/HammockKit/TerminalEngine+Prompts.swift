import Foundation
import GhosttyVt
#if os(macOS)
import AppKit
#endif

/// Going from command to command, and the last one's output, by the marks a
/// shell puts round its prompts (OSC 133: Ghostty's, iTerm's or VS Code's
/// shell integration, or a shell that sends them itself, as fish does).
extension TerminalEngine {
    /// Hears the shell's marks (hasPrompts).
    func followPrompts() {
        guard let terminal else { return }
        ghostty_terminal_set(terminal, GHOSTTY_TERMINAL_OPT_USERDATA, Unmanaged.passUnretained(self).toOpaque())
        let heard: GhosttyTerminalSemanticPromptFn = { _, engine, event in
            guard let engine, event?.pointee.kind == GHOSTTY_SEMANTIC_PROMPT_PROMPT_START else { return }
            Unmanaged<TerminalEngine>.fromOpaque(engine).takeUnretainedValue().hasPrompts = true
        }
        ghostty_terminal_set(terminal, GHOSTTY_TERMINAL_OPT_SEMANTIC_PROMPT, unsafeBitCast(heard, to: UnsafeRawPointer.self))
    }

    /// Scrolls to the command before what's shown (its prompt at the top),
    /// or the one after it: the bottom, when there's none after. A
    /// full-screen program has none.
    public func scrollToPrompt(_ way: PromptWay) {
        guard let terminal, !isAlternateScreen else { return }
        let was = scrollOffset
        var b = GhosttyTerminalScrollViewport()
        b.tag = GHOSTTY_TERMINAL_SCROLL_VIEWPORT_DELTA_PROMPT
        b.value.delta_prompt = way == .previous ? -1 : 1
        ghostty_terminal_scroll_viewport(terminal, b)
        if way == .next, scrollOffset == was { scrollToBottom() }
    }

    /// What the last command to write anything wrote (so far, if it's still
    /// running), as a selection of it copies.
    public func lastOutput() -> String? {
        guard let terminal, !isAlternateScreen else { return nil }
        var bar = GhosttyTerminalScrollbar()
        guard ghostty_terminal_get(terminal, GHOSTTY_TERMINAL_DATA_SCROLLBAR, &bar) == GHOSTTY_SUCCESS else { return nil }
        // Up from the bottom: rows no prompt is on, then the prompt they're
        // under. (Those above the first prompt are no command's.)
        // The last of its rows: a shell's own (a command over several lines,
        // unmarked) can come before the output.
        var under: GhosttyGridRef?
        for y in stride(from: Int(bar.total) - 1, through: 0, by: -1) {
            var point = GhosttyPoint()
            point.tag = GHOSTTY_POINT_TAG_SCREEN
            point.value.coordinate = GhosttyPointCoordinate(x: 0, y: UInt32(y))
            var ref = GhosttyGridRef()
            var row = GhosttyRow()
            var prompt = GHOSTTY_ROW_SEMANTIC_NONE
            guard ghostty_terminal_grid_ref(terminal, point, &ref) == GHOSTTY_SUCCESS,
                  ghostty_grid_ref_row(&ref, &row) == GHOSTTY_SUCCESS,
                  ghostty_row_get(row, GHOSTTY_ROW_DATA_SEMANTIC_PROMPT, &prompt) == GHOSTTY_SUCCESS else { return nil }
            if prompt == GHOSTTY_ROW_SEMANTIC_NONE {
                under = under ?? ref
            } else if var output = under {
                under = nil
                var sel = GhosttySelection()
                if ghostty_terminal_select_output(terminal, &output, &sel) == GHOSTTY_SUCCESS,
                   let text = withUnsafePointer(to: &sel, { format($0) }), !text.isEmpty { return text }
            }
        }
        return nil
    }

    /// The first row shown, counted from the top of the scrollback.
    private var scrollOffset: UInt64 {
        var bar = GhosttyTerminalScrollbar()
        guard let terminal, ghostty_terminal_get(terminal, GHOSTTY_TERMINAL_DATA_SCROLLBAR, &bar) == GHOSTTY_SUCCESS else { return 0 }
        return bar.offset
    }
}

/// Which way Previous Prompt and Next Prompt go.
public enum PromptWay: Int, Sendable { case previous = -1, next = 1 }

/// Previous Prompt and Next Prompt, for the agent views showing a pane.
public enum AgentPrompts {
    static let go = Notification.Name("HammockAgentPrompt")

    public static func go(_ way: PromptWay, pane: String) {
        NotificationCenter.default.post(name: go, object: nil, userInfo: ["way": way, "pane": pane])
    }

    static func way(_ n: Notification, pane: String) -> PromptWay? {
        n.userInfo?["pane"] as? String == pane ? n.userInfo?["way"] as? PromptWay : nil
    }

    #if os(macOS)
    /// The message box, with nothing typed in it: ⌘↑ has nowhere to go there.
    @MainActor public static func isEmptyMessageBox(_ v: NSTextView) -> Bool { v is ComposerNSTextView && v.string.isEmpty }
    #endif
}
