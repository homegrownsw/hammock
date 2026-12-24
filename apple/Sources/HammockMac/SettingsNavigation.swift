import AppKit
import HammockKit
import SwiftUI

// Settings, laid out like System Settings: panes in a sidebar with coloured
// icons, a header at the top of each, Back and Forward, and a search that
// finds single settings (SettingsIndex) and jumps to them.

extension SettingsTab: Identifiable {
    var id: String { rawValue }

    /// The sidebar, in its groups. Winter only in season (Winter.inSeason);
    /// a tool's pane only while it's on in Tools (Editor's while either it or
    /// the diff viewer is).
    @MainActor static var sidebar: [[SettingsTab]] {
        let editor: [SettingsTab] = HammockTool.editor.on || HammockTool.diff.on ? [.editor] : []
        let browser: [SettingsTab] = HammockTool.browser.on ? [.browser] : []
        return [
            [.general, .appearance, .terminal, .tools] + editor + browser + [.keyboard] + (Winter.inSeason ? [.winter] : []),
            [.agents, .agentView, .notifications],
            [.devices, .remoteAccess, .sharing, .ssh, .activity],
        ]
    }

    var title: String {
        switch self {
        case .general: "General"
        case .appearance: "Appearance"
        case .terminal: "Terminal"
        case .tools: "Tools"
        case .editor: "Editor"
        case .browser: "Browser"
        case .keyboard: "Keyboard"
        case .agents: "Agents"
        case .agentView: "Agent View"
        case .notifications: "Notifications"
        case .sharing: "Sharing"
        case .devices: "Your Devices"
        case .remoteAccess: "Remote Access"
        case .activity: "Activity"
        case .ssh: "SSH"
        case .winter: "Winter"
        case .about: "About"
        }
    }

    var symbol: String {
        switch self {
        case .general: "gearshape.fill"
        case .appearance: "circle.lefthalf.filled"
        case .terminal: "apple.terminal.fill"
        case .tools: "wrench.and.screwdriver.fill"
        case .editor: "doc.text.fill"
        case .browser: "globe"
        case .keyboard: "keyboard.fill"
        case .agents: "sparkles"
        case .agentView: "text.bubble.fill"
        case .notifications: "bell.badge.fill"
        case .sharing: "person.2.fill"
        case .devices: "laptopcomputer.and.iphone"
        case .remoteAccess: "network"
        case .activity: "list.bullet.rectangle.portrait.fill"
        case .ssh: "key.fill"
        case .winter: "snowflake"
        case .about: "info.circle.fill"
        }
    }

    var tint: Color {
        switch self {
        case .general, .keyboard: Color(white: 0.55)
        case .appearance: Color(white: 0.12)
        case .terminal: Color(red: 0.15, green: 0.19, blue: 0.16)
        case .tools: .cyan
        case .editor: .indigo
        case .browser: Color(red: 0.2, green: 0.55, blue: 0.85)
        case .agents: .orange
        case .agentView: .purple
        case .notifications: .red
        case .sharing: .green
        case .devices: .blue
        case .remoteAccess: .indigo
        case .activity: .brown
        case .ssh: .teal
        case .winter: Color(red: 0.36, green: 0.62, blue: 0.95)
        case .about: .blue
        }
    }

    /// The sentence under the pane's header.
    var blurb: String {
        switch self {
        case .general: "The server, the menu bar, Groups, the hmk command and links to other apps."
        case .appearance: "Light and dark, your theme, and how the window, tabs, panes and cursor look."
        case .terminal: "The terminal's font, copying and pasting, and images programs show."
        case .tools: "What Hammock and its agents can do beside your terminals. If you already do one of these your own way, turn it off and neither Hammock nor its agents will offer it."
        case .editor: "Editor and diff panes: wrapping, line numbers, indents, font, Vim keys and how diffs are laid out."
        case .browser: "Browser panes: the extensions in every Group's pages, and where links that open a new tab go."
        case .keyboard: "Change any shortcut. Search by name or keys."
        case .agents: "Closing agents at work, keeping this Mac awake while they work, continuing them when a usage limit resets, putting idle ones to sleep, usage limits in the sidebar, and Hammock's hooks and tools for agents."
        case .agentView: "How agent panes open, and the agent view's colour and fonts."
        case .notifications: "Hear about agents that need you, in the Hammock window or as macOS notifications."
        case .sharing: "Your name and picture, this Mac's name, and the Groups you share with other people."
        case .devices: "This Mac, your other computers and the phones paired with it, and the devices agents can ask to use."
        case .remoteAccess: "Whether your devices and guests can reach this Mac, on which networks, and screen sharing."
        case .activity: "What you, your devices, guests and agents did through Hammock."
        case .ssh: "The Hammock Key is an SSH key kept in this Mac's Secure Enclave that signs only when you approve, here or on your phone, so ssh and git keep working in your panes while you're away."
        case .winter: "Snow and lights for the holidays, from 1 December to the first Monday in January."
        case .about: "Its version, updates, quitting with the server, uninstalling, and the software Hammock includes."
        }
    }
}

/// A pane's icon: its symbol on a rounded square of its colour.
struct SettingsIcon: View {
    let tab: SettingsTab
    var size: CGFloat = 20

    var body: some View {
        Image(systemName: tab.symbol)
            // Room around the symbol, as System Settings' icons have.
            .font(.system(size: size * 0.44, weight: .semibold))
            .foregroundStyle(.white)
            .frame(width: size, height: size)
            .background(RoundedRectangle(cornerRadius: size * 0.24, style: .continuous).fill(tab.tint.gradient))
            .accessibilityHidden(true)
    }
}

/// The top of a pane: its icon, name and what's in it.
struct SettingsPaneHeader: View {
    let tab: SettingsTab

    var body: some View {
        Section {
            VStack(spacing: 6) {
                SettingsIcon(tab: tab, size: 52)
                Text(tab.title).font(.title3.bold()).padding(.top, 4)
                Text(tab.blurb)
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, 8)
            .padding(.horizontal, 24)
        }
    }
}

/// The Settings window drawn as System Settings is: one toolbar row (Back,
/// Forward and the pane's title, left beside the sidebar) and the sidebar
/// running up to the top, under the window's buttons. The Settings scene
/// gives its window the preferences style (a centred title over a row of
/// toolbar items) and ignores windowToolbarStyle, so this sets it on the window.
struct SettingsWindowStyle: NSViewRepresentable {
    func makeNSView(context: Context) -> NSView { Probe() }
    func updateNSView(_ nsView: NSView, context: Context) {}

    private final class Probe: NSView {
        private var dividers: SplitDividerHider?

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            guard let window else { return }
            window.styleMask.insert(.fullSizeContentView)
            window.toolbarStyle = .unified
            window.titleVisibility = .visible
            window.titlebarSeparatorStyle = .automatic
            // The panes are cards on the sidebar's glass: no line between.
            if dividers == nil { dividers = SplitDividerHider(window) { true } }
            // The search field comes with the sidebar, after this.
            for delay in [0, 0.3, 1] {
                DispatchQueue.main.asyncAfter(deadline: .now() + delay) { [weak self] in self?.ringSearchField() }
            }
        }

        // MARK: The search field's focus ring, in the theme's colour

        // AppKit draws a focused field's ring in the app's accent (the asset
        // catalog's, Hammock's green, whatever the theme), which nothing in
        // SwiftUI changes. So the search field's own is off, and this draws
        // one where it was, in the theme's colour, while you type in it.
        private weak var field: NSSearchField?
        private let ring = CALayer()
        nonisolated(unsafe) private var observers: [NSObjectProtocol] = []

        deinit { observers.forEach(NotificationCenter.default.removeObserver) }

        private func ringSearchField() {
            guard field == nil, let root = window?.contentView?.superview, let found = Self.searchField(in: root) else { return }
            field = found
            found.focusRingType = .none
            ring.borderWidth = 3.5
            ring.actions = ["position": NSNull(), "bounds": NSNull()]
            let center = NotificationCenter.default
            // A field made again (Settings reopened): the last one's go.
            observers.forEach(center.removeObserver)
            observers = []
            for name in [NSControl.textDidBeginEditingNotification, NSControl.textDidEndEditingNotification, NSView.frameDidChangeNotification] {
                observers.append(center.addObserver(forName: name, object: found, queue: .main) { [weak self] _ in
                    MainActor.assumeIsolated { self?.updateRing() }
                })
            }
            observers.append(center.addObserver(forName: AppConfig.changed, object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.updateRing() }
            })
            for name in [NSWindow.didBecomeKeyNotification, NSWindow.didResignKeyNotification] {
                observers.append(center.addObserver(forName: name, object: window, queue: .main) { [weak self] _ in
                    MainActor.assumeIsolated { self?.updateRing() }
                })
            }
            found.postsFrameChangedNotifications = true
            updateRing()
        }

        private func updateRing() {
            guard let field, let host = field.superview else { ring.removeFromSuperlayer(); return }
            host.wantsLayer = true
            if ring.superlayer !== host.layer { host.layer?.addSublayer(ring) }
            let editing = field.currentEditor() != nil && window?.isKeyWindow == true
            // In the host's own coordinates, as its layer's are.
            let frame = field.frame.insetBy(dx: -3, dy: -3)
            ring.frame = frame
            ring.cornerRadius = frame.height / 2
            field.effectiveAppearance.performAsCurrentDrawingAppearance {
                ring.borderColor = NSColor(Color.themeAccent).withAlphaComponent(0.5).cgColor
            }
            ring.isHidden = !editing
        }

        private static func searchField(in view: NSView) -> NSSearchField? {
            if let f = view as? NSSearchField { return f }
            for v in view.subviews { if let f = searchField(in: v) { return f } }
            return nil
        }
    }
}

extension View {
    /// Settings drawn as a small workspace window: the pane a card, as a
    /// spacious split pane is (rounded, outlined, standing off the window's
    /// right and bottom edges, its bottom right corner concentric with the
    /// window's), on what the workspace window's tabs sit on: the sidebar's
    /// glass and the window theme's tint, under the toolbar too.
    func settingsPaneCard() -> some View { modifier(SettingsPaneCard()) }
}

extension View {
    /// A row of Settings' sidebar, picked by a click and drawn as the
    /// workspace sidebar's tabs are: a pill (SidebarPill). The row reaches
    /// the pill's edges (out 6 pt each side, and the List's 4 above and
    /// below, rows at least 32 tall, as its padding instead), so anywhere the
    /// pill shows takes the click and the hover; what's in it, and the rows'
    /// heights, stay where the List put them.
    func settingsSidebarRow(_ id: String, selected: Bool, hovered: Binding<String?>, action: @escaping () -> Void) -> some View {
        padding(EdgeInsets(top: 4, leading: 6, bottom: 4, trailing: 6))
            .frame(maxWidth: .infinity, minHeight: 32, alignment: .leading)
            .contentShape(Rectangle())
            .onTapGesture(perform: action)
            .onHover { inside in
                if inside { hovered.wrappedValue = id } else if hovered.wrappedValue == id { hovered.wrappedValue = nil }
            }
            .accessibilityAddTraits(selected ? [.isButton, .isSelected] : .isButton)
            // Outermost, so the List sees them.
            .listRowBackground(SidebarPill(selected: selected, hovered: hovered.wrappedValue == id).padding(.horizontal, 10).padding(.vertical, 1))
            .listRowInsets(EdgeInsets(top: 0, leading: -6, bottom: 0, trailing: -6))
    }
}

private struct SettingsPaneCard: ViewModifier {
    @Environment(\.colorScheme) private var colorScheme
    /// As spacious panes, whatever the workspace's pane spacing.
    private static let inset: CGFloat = 6
    private static let radius: CGFloat = 8
    private var shape: UnevenRoundedRectangle {
        let outer = PaneLook.windowCornerRadius - Self.inset
        return UnevenRoundedRectangle(topLeadingRadius: Self.radius, bottomLeadingRadius: Self.radius,
                                      bottomTrailingRadius: outer, topTrailingRadius: Self.radius, style: .continuous)
    }

    func body(content: Content) -> some View {
        content
            .background(Color(nsColor: .windowBackgroundColor))
            .clipShape(shape)
            .overlay { shape.strokeBorder(PaneLook.outlineColor(dark: colorScheme == .dark), lineWidth: PaneLook.outlineWidth) }
            .padding(EdgeInsets(top: 0, leading: 0, bottom: Self.inset, trailing: Self.inset))
            .emptyDetailBackground()
    }
}

/// Settings' switches in the theme's colour. The window itself isn't
/// tinted, so plain buttons and pop-up menus look as System Settings' do;
/// what the accent fills (switches, and with `.themeTint()` on each, choices,
/// sliders, prominent and default buttons) takes the theme's colour rather
/// than the app's own accent (Hammock's green).
struct ThemedSwitchStyle: ToggleStyle {
    func makeBody(configuration: Configuration) -> some View {
        Toggle(configuration)
            .toggleStyle(.switch)
            .themeTint()
    }
}

/// Where Settings is: Back and Forward, and the setting search jumped to.
@MainActor @Observable
final class SettingsNav {
    static let shared = SettingsNav()

    /// The row a search jumped to: it scrolls into view and is ringed for a moment.
    private(set) var highlight: String?
    /// Set when a search picks a shortcut: Keyboard searches for it.
    var keyboardQuery: String?
    private(set) var back: [SettingsTab] = []
    private(set) var forward: [SettingsTab] = []
    /// A move made by Back or Forward, so it isn't recorded as a new step.
    private var stepping = false

    var current: SettingsTab { SettingsTab(rawValue: UserDefaults.standard.string(forKey: SettingsTab.key) ?? "") ?? .general }

    /// The pane changed (from the sidebar, a search or elsewhere): a step to go back from.
    func moved(from old: SettingsTab, to new: SettingsTab) {
        guard old != new else { return }
        if stepping { stepping = false; return }
        back.append(old)
        forward.removeAll()
    }

    func goBack() {
        guard let to = back.popLast() else { return }
        forward.append(current)
        stepping = true
        SettingsTab.select(to)
    }

    func goForward() {
        guard let to = forward.popLast() else { return }
        back.append(current)
        stepping = true
        SettingsTab.select(to)
    }

    /// Opens a search result's pane, scrolled to its row and ringed.
    func reveal(_ entry: SettingsEntry) {
        if let query = entry.keyboardQuery { keyboardQuery = query }
        SettingsTab.select(entry.tab)
        highlight = entry.anchor
        let anchor = entry.anchor
        Task {
            try? await Task.sleep(for: .seconds(2.5))
            if highlight == anchor { highlight = nil }
        }
    }
}

extension View {
    /// A row a search can jump to: scrolled into view and ringed when it does.
    func settingAnchor(_ id: String) -> some View { modifier(SettingAnchor(id: id)) }

    /// A pane's Form: scrolls to the row a search jumped to.
    func settingsScrollTarget() -> some View { modifier(SettingsScroll()) }
}

private struct SettingAnchor: ViewModifier {
    let id: String

    func body(content: Content) -> some View {
        let on = SettingsNav.shared.highlight == id
        content
            .background {
                RoundedRectangle(cornerRadius: 7, style: .continuous)
                    .fill(Color.themeAccent.opacity(on ? 0.12 : 0))
                    .overlay(RoundedRectangle(cornerRadius: 7, style: .continuous).strokeBorder(Color.themeAccent.opacity(on ? 1 : 0), lineWidth: 2))
                    .padding(.horizontal, -8)
                    .padding(.vertical, -5)
                    .allowsHitTesting(false)
            }
            .animation(.easeOut(duration: 0.35), value: on)
            .id(id)
    }
}

private struct SettingsScroll: ViewModifier {
    func body(content: Content) -> some View {
        ScrollViewReader { proxy in
            content.onChange(of: SettingsNav.shared.highlight, initial: true) { _, id in
                guard let id else { return }
                // After the pane's first layout, when it has just opened.
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) {
                    withAnimation { proxy.scrollTo(id, anchor: .center) }
                }
            }
        }
    }
}

/// One setting search can find.
struct SettingsEntry: Identifiable, Hashable {
    let tab: SettingsTab
    let section: String
    let label: String
    /// Its row's settingAnchor; nil opens the pane at the top.
    let anchor: String?
    /// Other words it's found by.
    var keywords = ""
    /// The config file keys it edits (keys.go), found by name too.
    var keys: [String] = []
    /// The key a search found it by, when its words didn't.
    var matchedKey: String?
    /// A shortcut: Keyboard searches for this.
    var keyboardQuery: String?

    var id: String { "\(tab.rawValue)/\(anchor ?? section)/\(label)" }
}

/// Every setting search finds, by pane and section. A setting added to a
/// pane gets a line here, with the config keys it edits, and its row a
/// matching settingAnchor. TestSettingsIndexNamesEveryKey (keys_test.go)
/// checks every key in keys.go is here or listed as not in Settings.
enum SettingsIndex {
    static let entries: [SettingsEntry] = {
        func e(_ tab: SettingsTab, _ section: String, _ label: String, _ anchor: String?, _ keywords: String = "", keys: [String] = []) -> SettingsEntry {
            SettingsEntry(tab: tab, section: section, label: label, anchor: anchor, keywords: keywords, keys: keys)
        }
        return [
            e(.general, "Server", "Start the server at login", "general.login", "daemon background start launch"),
            e(.general, "Menu Bar", "Show Hammock in the menu bar", "general.menubar", "status item icon", keys: ["menu-bar"]),
            e(.general, "Menu Bar", "Show agents that need you", "general.menubaragents", "badge count status item finished waiting attention", keys: ["menu-bar-agents"]),
            e(.general, "Groups", "Keep a Group when its last tab closes", "general.keepgroups", "empty close", keys: ["keep-empty-groups"]),
            e(.general, "Command-line tool", "Install the hmk command", "general.cli", "cli terminal path shell"),
            e(.general, "Privacy", "Full Disk Access for programs in panes", "general.fulldiskaccess", "privacy permission files 1password op tcc security"),
            e(.general, "Links", "Clicked links open in", "general.linkopen", "url click command ⌘ browser safari chrome pane tab hammock web", keys: ["link-open"]),
            e(.browser, "Extensions", "Extensions", "browser.extensions", "chrome web store add-ons plugins 1password password manager install remove"),
            e(.browser, "Extensions", "Add Unpacked…", "browser.unpacked", "extension folder developer load unpacked manifest"),
            e(.browser, "New Tabs", "Links that open a new tab", "browser.newtab", "browser new tab window popup external default safari chrome", keys: ["browser-new-tab"]),
            e(.general, "Links to other apps", "Links to other apps", "general.links", "browser url scheme open obsidian zoom", keys: ["browser-open-schemes"]),
            e(.general, "Simulators", "Shut down simulators when their last pane closes", "general.simulators", "ios xcode iphone done", keys: ["simulator-shutdown"]),
            e(.about, "Updates", "Check for updates daily", "about.updates", "sparkle version upgrade"),
            e(.about, "Updates", "Update channel", "about.channel", "alpha beta nightly early preview releases sparkle", keys: ["update-channel"]),
            e(.about, "Updates", "Check for updates now", "about.checknow", "sparkle version upgrade new release"),
            e(.about, "Quitting", "Quit and stop the server", "about.quit", "daemon shut down exit"),
            e(.about, "Uninstall", "Uninstall Hammock", "about.uninstall", "remove delete trash bin data"),
            e(.about, "Acknowledgements", "Third-party software and its licences", "about.acknowledgements", "acknowledgements licences licenses open source credits notices copyright chromium"),
            e(.general, "Server", "Server status and state folder", "general.daemon", "daemon host connected"),
            e(.general, "Server", "Restart Server", "general.restart-server", "daemon hmkd reconnect restart"),

            e(.appearance, "Theme", "Appearance", "appearance.mode", "dark light mode automatic", keys: ["appearance"]),
            e(.appearance, "Theme", "Theme", "appearance.theme", "colours colors palette", keys: ["app-theme", "theme", "window-theme", "agent-color", "active-pane-border-color"]),
            e(.appearance, "Window", "Sidebar glassy or opaque", "appearance.sidebar", "translucent transparency opacity", keys: ["sidebar-opacity"]),
            e(.appearance, "Tabs", "Tab layout", "appearance.layout", "vertical horizontal tab bar sidebar", keys: ["sidebar-layout"]),
            e(.appearance, "Tabs", "Group headings", "appearance.headings", "prominent subtle", keys: ["group-headings"]),
            e(.appearance, "Tabs", "Group icons", "appearance.groupicons", keys: ["group-icons"]),
            e(.appearance, "Tabs", "Agent and program status", "appearance.tabstatus", "icon end of row osc 7501 progress", keys: ["tab-status"]),
            e(.appearance, "Tabs", "Show finished agents", "appearance.finished", "done needs you", keys: ["sidebar-finished"]),
            e(.appearance, "Tabs", "Show active agents in collapsed Groups", "appearance.collapsed", keys: ["collapsed-group-agents"]),
            e(.appearance, "Tabs", "Groups and Sessions switch", "appearance.sessions", "sidebar footer agents list mode hide", keys: ["sidebar-sessions"]),
            e(.appearance, "Tabs", "Close button on hover", "appearance.closebutton", "tab close x", keys: ["tab-close-button"]),
            e(.appearance, "Tabs", "Preview on hover", "appearance.tabpreview", "tab preview thumbnail peek popover card", keys: ["tab-preview"]),
            e(.appearance, "Tabs", "Program icons", "appearance.programicons", "vim git colorful plain", keys: ["program-icons"]),
            e(.appearance, "Panes", "Pane spacing", "appearance.spacing", "compact spacious gap", keys: ["pane-spacing"]),
            e(.appearance, "Panes", "Dim inactive panes", "appearance.dim", "fade focus", keys: ["dim-inactive-panes"]),
            e(.appearance, "Panes", "Border around the active pane", "appearance.border", "focus outline show", keys: ["active-pane-border"]),
            e(.appearance, "Panes", "Hide title bar", "appearance.hidetitlebar", "toolbar title split buttons top room space", keys: ["hide-title-bar"]),
            e(.appearance, "Panes", "Pane animations", "appearance.paneanimations", "motion animate transitions instant zoom split close reduce", keys: ["pane-animations"]),
            e(.winter, "Winter", "Winter Fun", "winter.fun", "christmas holiday snow lights festive turn on", keys: ["winter-fun"]),
            e(.winter, "Snow", "Snow", "winter.snow", "christmas holiday falling flakes", keys: ["winter-snow"]),
            e(.winter, "Snow", "Amount", "winter.amount", "snow heavy light blizzard", keys: ["winter-snow-amount"]),
            e(.winter, "Snow", "Where", "winter.where", "snow everywhere window panes sidebar", keys: ["winter-snow-where"]),
            e(.winter, "Snow", "Snow on tabs", "winter.caps", "caps settle melt", keys: ["winter-snow-caps"]),
            e(.winter, "Lights", "Lights", "winter.lights", "christmas fairy string bulbs holiday", keys: ["winter-lights"]),
            e(.winter, "Lights", "Colours", "winter.colors", "colors classic warm icy theme bulbs", keys: ["winter-lights-colors"]),
            e(.winter, "Lights", "Pattern", "winter.pattern", "twinkle chase flash steady blink", keys: ["winter-lights-pattern"]),
            e(.winter, "Lights", "HDR", "winter.hdr", "hdr bright brightness xdr extended dynamic range glow", keys: ["winter-lights-hdr"]),
            e(.winter, "Winter", "Hide Winter Permanently", "winter.hide", "hide winter off disable remove never christmas"),
            e(.appearance, "Cursor", "Cursor shape", "appearance.cursor", "block bar underline caret", keys: ["cursor-style"]),
            e(.appearance, "Cursor", "Cursor blink", "appearance.blink", "caret", keys: ["cursor-style-blink"]),
            e(.appearance, "Config", "Edit config file", "appearance.config", "themes folder ghostty"),

            e(.terminal, "Font", "Font", "terminal.font", "typeface family", keys: ["font-family"]),
            e(.terminal, "Font", "Font size", "terminal.size", "zoom text", keys: ["font-size"]),
            e(.terminal, "Font", "Line spacing", "terminal.linespacing", "cell height", keys: ["adjust-cell-height"]),
            e(.terminal, "Font", "Thicken text", "terminal.thicken", "bold", keys: ["font-thicken"]),
            e(.terminal, "Text", "Copy text when selected", "terminal.copy", "clipboard selection", keys: ["copy-on-select"]),
            e(.terminal, "Text", "Ask before pasting text that could run commands", "terminal.paste", "clipboard paste protection", keys: ["clipboard-paste-protection"]),

            e(.tools, "Tools", "Tools", nil, "features turn off disable hide mcp agents"),
        ] + HammockTool.allCases.map { e(.tools, "Tools", $0.title, "tools.\($0.rawValue)", $0.keywords, keys: [$0.pref.key]) } + [
            e(.tools, "Agents", "Show what agents do in browsers and simulators", "tools.agentpresence",
              "cursor pointer glow badge take over taps clicks mcp presence", keys: ["agent-presence"]),
            e(.tools, "Automations", "Working hours", "tools.workinghours",
              "free time calendar meetings work day office hours automation trigger", keys: ["working-hours"]),
            e(.editor, "Editor panes", "Wrap long lines", "editor.wrap", "word wrap", keys: ["editor-wrap"]),
            e(.editor, "Editor panes", "Line numbers", "editor.linenumbers", "gutter", keys: ["editor-line-numbers"]),
            e(.editor, "Editor panes", "Indent with spaces or tabs", "editor.indent", "tabs editorconfig", keys: ["editor-indent"]),
            e(.editor, "Editor panes", "Tab width", "editor.tabwidth", "indent size spaces editorconfig", keys: ["editor-tab-width"]),
            e(.editor, "Editor panes", "Editor font", "editor.font", "typeface family diff ligatures", keys: ["editor-font-family"]),
            e(.editor, "Editor panes", "Editor font size", "editor.fontsize", "text size zoom bigger smaller diff files log", keys: ["editor-font-size"]),
            e(.editor, "Editor panes", "Vim keys", "editor.vim", "vi modal", keys: ["editor-vim"]),
            e(.editor, "Diff panes", "Open files in", "diff.editor", "diff editor e key external vim nvim helix vscode code cursor zed sublime $EDITOR command", keys: ["diff-editor"]),
            e(.editor, "Diff panes", "Split or unified layout", "diff.style", "diff review changes side by side one column", keys: ["diff-style"]),
            e(.editor, "Diff panes", "Ignore whitespace", "diff.whitespace", "diff review changes spaces indentation -w", keys: ["diff-whitespace"]),
            e(.editor, "Diff panes", "Wrap long lines", "diff.wrap", "diff review changes word wrap", keys: ["diff-wrap"]),
            e(.editor, "Diff panes", "⌘Return in a comment", "diff.commentAction", "diff review comment send agent add shortcut command return enter keyboard primary", keys: ["diff-comment-action"]),

            e(.keyboard, "Keyboard", "Keyboard shortcuts", nil, "keys bindings hotkeys", keys: ["keybind"]),

            e(.agents, "New Agents", "Default agent", "agents.default", "new agent tab claude codex start quick without asking shortcut", keys: ["default-agent"]),
            e(.agents, "Closing", "Warn before closing an agent that's at work", "agents.closeguard", "quit confirm", keys: ["confirm-close-busy-agent"]),
            e(.agents, "Sleep", "Keep this Mac awake while agents work", "agents.keepawake", "sleep caffeinate amphetamine awake prevent idle power battery", keys: ["agent-keep-awake"]),
            e(.agents, "Usage Limits", "Continue agents when their usage limit resets", "agents.limitresume", "usage limit reset rate 5 hours weekly continue resume wait claude codex", keys: ["agent-resume-after-limit"]),
            e(.agents, "Idle Agents", "Put idle agents to sleep", "agents.sleep", "sleep suspend wake resume memory ram free idle hours", keys: ["agent-sleep"]),
            e(.agents, "Usage Limits in the Sidebar", "Usage limits in the sidebar", "agents.usage", "claude codex gemini cursor copilot limit 5 hours week", keys: ["usage-limits-AGENT"]),
            e(.agents, "Usage Limits in the Sidebar", "Ask each agent's service for its usage", "agents.usagelive", "claude.ai anthropic live limit sign-in", keys: ["usage-live", "usage-live-agents"]),
            e(.agents, "Hooks and tools", "Install hooks and tools", "agents.hooks", "mcp claude codex settings.json resume"),

            e(.agentView, "Agent view", "Agent panes open in", "agentview.default", "terminal agent view", keys: ["agent-default-view"]),
            e(.agentView, "Colour", "Agent view colour", "agentview.colour", "color bubble", keys: ["agent-color"]),
            e(.agentView, "Text", "Agent view font", "agentview.font", "text size line spacing", keys: ["agent-font-family", "agent-font-size", "agent-line-spacing"]),
            e(.agentView, "Code", "Agent view code font", "agentview.codefont", "monospace", keys: ["agent-code-font-family", "agent-code-font-size"]),
            e(.agentView, "Code", "Wrap long lines in code blocks", "agentview.codewrap", "wrap line wrapping markdown", keys: ["agent-code-wrap"]),
            e(.agentView, "Attachments", "Picture size", "agentview.imagesize", "image screenshot attachment resize scale tokens", keys: ["agent-image-size"]),
            e(.agentView, "Attachments", "Picture size on other computers", "agentview.imagesizeremote", "image screenshot attachment resize remote linked network tokens", keys: ["agent-image-size-remote"]),
            e(.agentView, "Dictation", "Dictation button", "agentview.dictation", "dictate microphone mic voice speech talk speak transcribe", keys: ["agent-dictation"]),

            e(.notifications, "Notify me when an agent", "Is waiting for my input", "notify.input", "alert", keys: ["notify-needs-input"]),
            e(.notifications, "Notify me when an agent", "Asks for permission", "notify.grants", "alert approve", keys: ["notify-permission"]),
            e(.notifications, "Notify me when an agent", "Finishes", "notify.finished", "alert done", keys: ["notify-finished"]),
            e(.notifications, "Notify me when an agent", "Hits an error", "notify.errored", "alert fail", keys: ["notify-error"]),
            e(.notifications, "Notify me when an agent", "Replies to my review comments", "notify.reviewReplies", "diff review comment thread answer", keys: ["notify-review-replies"]),
            e(.notifications, "Notify me when another program", "Is waiting for my input", "notify.program.input", "alert status osc 7501 brew script build deploy blocked", keys: ["notify-program-needs-input"]),
            e(.notifications, "Notify me when another program", "Finishes or sends a notification", "notify.program.finished", "alert done status osc 7501 9 777 brew script build deploy", keys: ["notify-program-finished"]),
            e(.notifications, "Notify me when another program", "Hits an error", "notify.program.errored", "alert fail status osc 7501 brew script build deploy", keys: ["notify-program-error"]),
            e(.notifications, "How to notify me", "Show notifications", "notify.style", "in-app window banner macos", keys: ["notify-style"]),
            e(.notifications, "How to notify me", "Also notify for the tab I'm looking at", "notify.visible", "alert", keys: ["notify-current-tab"]),
            e(.notifications, "How to notify me", "Mute other Groups while focused", "notify.focusMutes", "focus silence quiet do not disturb other groups", keys: ["focus-mutes-other-groups"]),
            e(.notifications, "How to notify me", "Show a count on the Dock icon", "notify.badge", "badge", keys: ["dock-badge"]),
            e(.notifications, "How to notify me", "Notify my phone when this Mac is idle for", "notify.phoneAfter", "iphone android phone push away idle minutes timeout delay", keys: ["notify-phone-after"]),
            e(.notifications, "How to notify me", "Send a test notification", "notify.test"),
            e(.notifications, "Sounds", "Waiting for my input", "notify.sound.needsInput", "sound alert chime kalimba system none mute needs you", keys: ["notify-sound-needs-input"]),
            e(.notifications, "Sounds", "Asking for permission", "notify.sound.permission", "sound alert chime kalimba system none mute approve", keys: ["notify-sound-permission"]),
            e(.notifications, "Sounds", "Finished", "notify.sound.finished", "sound alert chime kalimba system none mute done", keys: ["notify-sound-finished"]),
            e(.notifications, "Sounds", "Error", "notify.sound.error", "sound alert chime kalimba system none mute fail", keys: ["notify-sound-error"]),
            e(.notifications, "Sounds", "Other notifications", "notify.sound.other", "sound alert chime kalimba system none mute review join link", keys: ["notify-sound-other"]),
            e(.notifications, "macOS", "Permission", "notify.permission", "allow ask macos system settings notification center banner turned off denied"),

            e(.sharing, "You", "Your name and picture", "sharing.you", "avatar profile account"),
            e(.sharing, "You", "This Mac's name", "sharing.macname", "computer device host rename"),
            e(.sharing, "You", "Your key", "sharing.key", "fingerprint identity join host"),
            e(.sharing, "Sharing", "Allow Group sharing", "sharing.groups", "share groups other people invite toolbar button", keys: ["group-sharing"]),
            e(.sharing, "Shared Groups", "Shared Groups", "sharing.shared", "people guests invite link members viewer driver"),
            e(.sharing, "Sharing", "Stop all sharing", "sharing.stopall", "disconnect everyone invites"),

            e(.devices, "This Mac", "This Mac's name", "devices.thismac", "computer device host rename icon colour"),
            e(.devices, "Your Devices", "Your computers and phones", "devices.list", "linked mac linux iphone android phone paired unlink remove revoke"),
            e(.devices, "Your Devices", "Add a device", "devices.add", "pair a phone link a computer iphone android code qr"),
            e(.devices, "Agents Can Ask to Use", "Devices agents can ask to use", "devices.deviceagents",
              "iphone ipad android phone real device pane usb agent control use end", keys: ["device-agents"]),

            e(.remoteAccess, "Remote Access", "Allow paired devices to connect remotely", "devices.remote", "iphone android phone tailscale linked computers guests on off"),
            e(.remoteAccess, "Remote Access", "Add a Device", "remote.add", "pair a phone link a computer iphone android code qr"),
            e(.remoteAccess, "Remote Access", "Networks Hammock listens on", "remote.networks", "tailscale wifi wi-fi lan local ethernet vpn wireguard listen", keys: ["remote-network"]),
            e(.remoteAccess, "Remote Access", "Extra addresses", "remote.addresses", "dns name vpn endpoint forwarded port router", keys: ["remote-address"]),
            e(.remoteAccess, "Screen Sharing", "Screen sharing", "remote.screen", "watching screen vnc see control accessibility screen recording", keys: ["screen-sharing"]),

            e(.activity, "Activity", "Activity", "activity.log", "audit log history recent who did agents mcp guests devices security hmk audit"),

            e(.ssh, "Hammock Key", "Hammock Key", nil, "secure enclave touch id signing github"),
            e(.ssh, "Hammock Key", "Use the Hammock Key", "ssh.hammockKey", "turn off disable enable first before after order priority secure enclave", keys: ["hammock-key"]),
            e(.ssh, "Allowed Without Asking", "Allowed Without Asking", "ssh.rules", "rules standing approval auto approve automatic hammock key push fetch git logins group end revoke"),
            e(.ssh, "Your Computers", "Use the SSH keys of the computer you're at", "ssh.forwarding", "agent forwarding 1password", keys: ["ssh-agent-forwarding"]),
        ]
    }()

    /// The settings, then the keyboard shortcuts, matching every word of `query`
    /// (in their words or their config keys).
    static func search(_ query: String) -> [SettingsEntry] {
        let words = query.lowercased().split(whereSeparator: \.isWhitespace).map(String.init)
        guard !words.isEmpty else { return [] }
        func matches(_ text: String) -> Bool { words.allSatisfy { text.contains($0) } }
        let settings = entries.compactMap { entry -> SettingsEntry? in
            let text = "\(entry.label) \(entry.section) \(entry.tab.title) \(entry.keywords)".lowercased()
            let keys = entry.keys.joined(separator: " ").lowercased()
            guard matches("\(text) \(keys)") else { return nil }
            if matches(text) { return entry }
            // Found by a key: name the one with the words its other text lacks.
            let missing = words.filter { !text.contains($0) }
            var found = entry
            found.matchedKey = entry.keys.first { k in missing.allSatisfy { k.lowercased().contains($0) } } ?? entry.keys.first
            return found
        }
        let shortcuts = Keybinds.actions.filter { matches("\($0.title) \($0.group) \($0.keywords)".lowercased()) }.map {
            SettingsEntry(tab: .keyboard, section: $0.group, label: $0.title, anchor: "key.\($0.id)", keyboardQuery: $0.title)
        }
        return settings + shortcuts
    }
}
