import AppKit
import HammockKit
import HammockUpdates
import SwiftUI
import UserNotifications

@main
struct HammockApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @AppStorage(SidebarHiding.key) private var sidebarHidden = false
    @State private var model: AppModel

    init() {
        DebugSnapshot.openWithWindow()
        BundledFonts.register()
        let m = AppModel(clientKind: "mac")
        // Focus, as you left it (ContentView keeps it).
        m.focusedGroupID = UserDefaults.standard.string(forKey: ContentView.focusKey)
        _model = State(initialValue: m)
        AppModelRegistry.shared = m
        m.onUnreachable = { DaemonLauncher.launchIfNeeded() }
        m.onDaemonVersion = { v in
            ServerHealth.report(nil)
            DaemonUpdater.check(running: v, model: m)
        }
        m.onAttention = { item, pane in
            // VoiceOver hears an agent start needing you, wherever it is
            // (its notice card, if one follows, isn't said again).
            if item.state == .needsInput, m.notifiesHere {
                let tab = pane.flatMap { m.tab(of: $0) }.map { m.title(of: $0) } ?? "An agent"
                VoiceOver.announce("\(tab) needs you: \(item.noticeBody(who: pane?.displayName.capitalized ?? "Agent"))", about: item.id)
            }
            // Finished in the pane you're in: you saw it, so acknowledge it as
            // clicking into it would (the daemon can miss that you were
            // watching), rather than leave its checkmark until you click out
            // and back.
            if item.state == .idle, m.paneHere == item.paneID, WorkspacePresence.watching(item.paneID, m) {
                m.focus(item.paneID)
                return
            }
            Notifier.shared.notify(item, pane: pane, model: m)
        }
        m.onScheduleRun = { s, run in Notifier.shared.notifyRun(run, of: s, model: m) }
        m.onReviewReplies = { p, n in Notifier.shared.notifyReview(p, new: n, model: m) }
        m.onPanesOpenClose = { closing, apply in PaneMotion.shared.openClose(closing: closing, apply) }
        m.onLinkRequest = { req in Notifier.shared.notifyLink(req) }
        m.onGrant = { grant in Notifier.shared.notifyGrant(grant, model: m) }
        m.onJoinRequest = { req in Notifier.shared.notifyJoin(req, model: m) }
        m.onShowPairing = {
            SharingUI.shared.pairing = true
            NSApp.activate()
        }
        m.onDevicePaired = { name in Notifier.shared.notifyPaired(name) }
        m.onResolved = { ids in Notifier.shared.withdraw(ids) }
        m.onFullState = {
            Notifier.shared.reconcile(m)
            // Windows of their own open when Hammock last quit, now their tabs are here.
            DetachedWindows.shared.restoreOnce(m)
            CalendarFeed.shared.attach(m) // calendar triggers' events, while any task has one
            MacWatcher.shared.attach(m) // This Mac triggers' Wi-Fi, apps and displays, while any task has one
            WebProcessReporter.shared.attach(m) // which web view's process draws which pane, for hmk ls
        }
        DetachedWindows.shared.attach(m)
        AutomationIntents.attach(m) // Shortcuts' Run Hammock Automation
        // Run from outside Applications, the app first asks to move there
        // (AppMover, at launch), so no daemon starts from a copy about to go.
        if AppMover.shouldOffer { AppMover.deferredStart = { m.start() } } else { m.start() }
        Updater.channel = { Updater.Channel(rawValue: Prefs.shared.string(.updateChannel)) ?? .release }
        _ = Updater.shared // Sparkle's daily check (release builds only)
    }

    /// `hammock://pane/<id>` (`hmk focus`, desktop widgets): shows that pane,
    /// as clicking its notification does. When the link launched the app the
    /// daemon's state is still arriving, so it waits for the pane briefly.
    private func revealLinked(_ id: String) {
        NSApp.activate()
        Task { @MainActor in
            for _ in 0..<20 {
                if model.panes[id] != nil { model.reveal(paneID: id); return }
                try? await Task.sleep(for: .milliseconds(150))
            }
        }
    }

    var body: some Scene {
        WindowGroup("Hammock") {
            paneSheets(sheets(window))
                .onOpenURL(perform: open)
                // An open window takes hammock:// links itself. Without this the
                // Scene's matching: ["*"] opens a new window for every link
                // (each `hmk focus`, each invite); now one opens only when
                // there's none.
                .handlesExternalEvents(preferring: ["*"], allowing: ["*"])
                // Controls (and the sheets above) in the theme's colour.
                .themeTint()
        }
        .handlesExternalEvents(matching: ["*"])
        .defaultLaunchBehavior(ProcessInfo.processInfo.environment["HMK_DEBUG_NO_WINDOW"] == "1" ? .suppressed : .automatic)
        .windowToolbarStyle(.unified)
        // The toolbar's empty space drags the window (the views under it let
        // clicks through).
        .windowBackgroundDragBehavior(.enabled)
        .commands {
            appMenu
            fileMenu
            editMenu
            saveMenu
            viewMenu
            windowMenu
            helpMenu
            paneMenu
        }
        // The system's accent colour, not the theme's: switches, popups and
        // the selected pane look as they do in System Settings.
        Settings {
            SettingsView(model: model)
        }
    }

    // The window and each menu are apart from the body: as one expression it
    // can take the compiler too long to type-check.

    private var window: some View {
        Group {
            if Onboarding.shared.isShowing {
                OnboardingView(model: model)
                    .transition(.opacity)
            } else {
                ContentView(model: model)
            }
        }
            .frame(minWidth: 900, minHeight: 560)
            // The sidebar material blended with what's behind the window, as in
            // Finder: glassy and neutral (a plain blur picks up the wallpaper's
            // colour). The panes stay opaque.
            .containerBackground(for: .window) { SidebarGlass() }
            .background(WorkspaceWindow())
            .background(SettingsOpener())
            // Winter: a string of lights along the top of the window.
            .overlay(alignment: .top) {
                if Winter.lights { WinterLights().frame(height: 30).ignoresSafeArea() }
            }
            // Winter: snow over the window, or down its sidebar.
            .overlay { MainWindowSnow() }
            .overlay {
                // (One opened in a window of its own shows there: DetachedWindowView.)
                if PaletteState.shared.isOpen, PaletteState.shared.window == nil {
                    if PaletteState.shared.mode == .sessions { SessionFinder(model: model) } else { CommandPalette(model: model) }
                }
            }
    }

    /// Sharing, pairing and linking computers.
    private func sheets(_ window: some View) -> some View {
        window
            .sheet(item: Binding(get: { SharingUI.shared.shareGroup.map(SheetID.init) }, set: { SharingUI.shared.shareGroup = $0?.id })) {
                ShareSheet(model: model, groupID: $0.id)
            }
            .sheet(item: Binding(get: { SharingUI.shared.joinLink.map(SheetID.init) }, set: { SharingUI.shared.joinLink = $0?.id })) {
                JoinSheet(model: model, link: $0.id)
            }
            .sheet(isPresented: Binding(get: { SharingUI.shared.pairing }, set: { SharingUI.shared.pairing = $0 })) {
                PairingSheet(model: model)
            }
            .sheet(isPresented: Binding(get: { LinkUI.shared.showing }, set: { LinkUI.shared.showing = $0 })) {
                LinkComputerSheet(model: model)
            }
            .unlinkConfirmation(model)
            .sheet(item: Binding(get: { LinkUI.shared.customising.map(SheetID.init) }, set: { LinkUI.shared.customising = $0?.id })) { s in
                ComputerLookPicker(model: model, userID: s.id) { LinkUI.shared.customising = nil }
            }
    }

    /// What starts or opens something in a pane.
    private func paneSheets(_ window: some View) -> some View {
        window
            .sheet(item: Binding(get: { AgentLauncher.shared.request }, set: { AgentLauncher.shared.request = $0 })) {
                StartAgentSheet(model: model, request: $0)
            }
            .sheet(item: Binding(get: { LogUI.shared.request }, set: { LogUI.shared.request = $0 })) {
                NewLogSheet(model: model, request: $0)
            }
            .sheet(item: Binding(get: { DiffLauncher.shared.request }, set: { DiffLauncher.shared.request = $0 })) {
                OpenDiffSheet(model: model, request: $0)
            }
            .sheet(item: Binding(get: { EditorUI.shared.quickOpen }, set: { EditorUI.shared.quickOpen = $0 })) {
                QuickOpenSheet(model: model, request: $0)
            }
            .sheet(item: Binding(get: { EditorUI.shared.saveAsPane.map(SheetID.init) }, set: { EditorUI.shared.saveAsPane = $0?.id })) {
                EditorSaveAsSheet(model: model, paneID: $0.id)
            }
            .sheet(isPresented: Binding(get: { HerdrImportUI.shared.showing }, set: { HerdrImportUI.shared.showing = $0 })) {
                HerdrStep(inSheet: true)
            }
    }

    private func open(_ url: URL) {
        // A folder dropped on the Dock icon, or opened with the
        // app (CFBundleDocumentTypes): its Group.
        if url.isFileURL { FolderDropUI.shared.open([url], model: model); return }
        let link = url.absoluteString
        if link.hasPrefix("hammock://join/") { SharingUI.shared.joinLink = link }
        if link.hasPrefix("hammock://link/") { LinkUI.shared.open(link: link, fromOutside: true) }
        if link.hasPrefix("hammock://pane/") { revealLinked(String(link.dropFirst("hammock://pane/".count))) }
    }

    /// Hammock: About and updates.
    private var appMenu: some Commands {
        // Shortcuts are Keys' (Shortcuts.swift), which the palette shows too.
        // Settings… (⌘,) is SwiftUI's own, from the Settings scene: on
        // macOS 27 it's added even when .appSettings is replaced, so a
        // replacement showed Settings twice. Its panes are in the palette.
        // About Hammock opens Settings ▸ About (version, updates,
        // quitting with the server, uninstalling), not AppKit's panel.
        CommandGroup(replacing: .appInfo) {
            Button("About Hammock") { SettingsTab.select(.about); SettingsOpener.show() }
                .keyboardShortcut(Keys.about)
            if Updater.shared.isAvailable {
                Button("Check for Updates…") { Updater.shared.checkForUpdates() }.keyboardShortcut(Keys.checkForUpdates)
                    .disabled(!Updater.shared.canCheck)
            }
            Divider()
            // Panes keep running (DaemonLauncher.restart).
            Button("Restart Server") { DaemonLauncher.restart(model) }.keyboardShortcut(Keys.restartServer)
        }
    }

    /// File: new tabs, Groups and what they have.
    private var fileMenu: some Commands {
        CommandGroup(replacing: .newItem) {
            // The kinds of tab in PaneKindSymbol's sections, as the
            // sidebar's + menu. Tools turned off in Settings ▸
            // Tools aren't offered (HammockTool).
            Button("New Tab", systemImage: PaneKindSymbol.terminal) { newTab() }.keyboardShortcut(Keys.newTab)
            NewAgentTabItems(model: model)
            if HammockTool.browser.on {
                Divider()
                Button("New Browser Tab", systemImage: PaneKindSymbol.browser) { newTab(browser: true) }.keyboardShortcut(Keys.newBrowserTab)
            }
            if HammockTool.editor.on || HammockTool.files.on || HammockTool.diff.on { Divider() }
            if HammockTool.editor.on {
                // Asks which file (or a new one); ⌥: a new, empty one straight away.
                Button("New Editor Tab…", systemImage: PaneKindSymbol.editor) { EditorUI.shared.showQuickOpen(model) }.keyboardShortcut(Keys.newEditorTab)
                    .emptyEditorAlternate("New Empty Editor Tab", Keys.newEditorTab) { EditorUI.shared.newTab(model) }
                    .disabled(currentGroup?.canAddTabs == false || (currentGroup == nil && model.groups.isEmpty))
            }
            if HammockTool.files.on {
                Button("New Files Tab", systemImage: PaneKindSymbol.files) { FilesUI.newTab(model) }.keyboardShortcut(Keys.newFilesTab)
                    .disabled(currentGroup?.canAddTabs == false || (currentGroup == nil && model.groups.isEmpty))
            }
            if HammockTool.diff.on {
                Button("New Diff Tab…", systemImage: PaneKindSymbol.diff) { DiffLauncher.shared.newTab(model) }.keyboardShortcut(Keys.newDiffTab)
                    .disabled(currentGroup?.canAddTabs == false || (currentGroup == nil && model.groups.isEmpty))
            }
            if HammockTool.log.on {
                Divider()
                Button("New Log Tab…", systemImage: PaneKindSymbol.log) { LogUI.shared.newTab(model) }.keyboardShortcut(Keys.newLogTab)
            }
            if HammockTool.editor.on {
                Divider()
                Button("Quick Open…") { EditorUI.shared.showQuickOpen(model) }.keyboardShortcut(Keys.quickOpen)
                    .disabled(currentGroup == nil && model.groups.isEmpty)
                Button("Open File…") { EditorUI.shared.openFile(model) }.keyboardShortcut(Keys.openFile)
                    .disabled(currentGroup == nil && model.groups.isEmpty)
            }
            Divider()
            if HammockTool.schedules.on {
                Button("New Automation…") { ScheduleUI.shared.new(model) }.keyboardShortcut(Keys.newScheduledTask)
                // The one selected in the Automations window, while it's in front.
                if ScheduleUI.shared.windowIsKey {
                    Button("Run Automation Now") { ScheduleUI.shared.runSelected(model) }
                        .keyboardShortcut(Keys.runScheduledTask)
                        .disabled(ScheduleUI.shared.selectedSchedule(model) == nil)
                }
            }
            NewGroupMenuItems(model: model)
            Button("Link a Computer…") { LinkUI.shared.open() }.keyboardShortcut(Keys.linkComputer)
            Button("Pair a Device…") { SharingUI.shared.pairing = true }.keyboardShortcut(Keys.pairDevice)
            Button("Join Shared Group…") { SharingUI.shared.joinLink = NSPasteboard.general.string(forType: .string)?.trimmingCharacters(in: .whitespacesAndNewlines).hasPrefix("hammock://join/") == true ? NSPasteboard.general.string(forType: .string)!.trimmingCharacters(in: .whitespacesAndNewlines) : "" }
                .keyboardShortcut(Keys.joinSharedGroup)
            // While herdr has a saved workspace to bring.
            if HerdrImport.found {
                Button("Import from herdr…") { HerdrImportUI.shared.show() }.keyboardShortcut(Keys.importHerdr)
            }
            Divider()
            Button("Rename Tab…") { if let tab = shownTab { TabSheets.shared.rename(tab) } }
                .keyboardShortcut(Keys.renameTab)
                .disabled(shownTab == nil)
            Button("Move Tab Up") { if let tab = shownTab { model.moveTab(tab.id, by: -1) } }
                .keyboardShortcut(Keys.moveTabUp)
                .disabled(shownTab.flatMap { model.tabMoveIndex($0.id, by: -1) } == nil)
            Button("Move Tab Down") { if let tab = shownTab { model.moveTab(tab.id, by: 1) } }
                .keyboardShortcut(Keys.moveTabDown)
                .disabled(shownTab.flatMap { model.tabMoveIndex($0.id, by: 1) } == nil)
            Button("Open Pull Request") { if let url = shownTab?.git.pullRequestURL { NSWorkspace.shared.open(url) } }
                .keyboardShortcut(Keys.openPullRequest)
                .disabled(shownTab?.git.pullRequestURL == nil)
            Button("Copy Pull Request Link") { if let url = shownTab?.git.pullRequestURL { PaneActions.copy(url.absoluteString) } }
                .keyboardShortcut(Keys.copyPullRequestLink)
                .disabled(shownTab?.git.pullRequestURL == nil)
            Button("Copy Branch Name") { if let tab = shownTab { PaneActions.copy(tab.git.branch) } }
                .keyboardShortcut(Keys.copyBranchName)
                .disabled(shownTab?.git.branch.isEmpty != false)
            Button("Remove Worktree…") { if let tab = shownTab { WorktreeUI.remove(model, tab) } }
                .keyboardShortcut(Keys.removeWorktree)
                .disabled(!(shownTab.map(model.canRemoveWorktree) ?? false))
            Button("Configure Group…") { if let g = currentGroup { TabSheets.shared.configuring = g } }
                .keyboardShortcut(Keys.configureGroup)
                .disabled(!(currentGroup.map(TabSheets.canConfigure) ?? false))
            Button("Change Group Folder…") { if let g = currentGroup { GroupFolder.choose(model, g) } }
                .keyboardShortcut(Keys.changeGroupFolder)
                .disabled(!(currentGroup.map(GroupFolder.canChange) ?? false))
            Button("Reveal Group in Finder") { if let g = currentGroup { GroupFolder.reveal(model, g) } }
                .keyboardShortcut(Keys.revealGroupInFinder)
                .disabled(!(currentGroup.map { GroupFolder.canReveal(model, $0) } ?? false))
            if Prefs.shared.bool(.groupSharing) {
                Button("Share Group…") { if let g = currentGroup { SharingUI.shared.shareGroup = g.id } }
                    .keyboardShortcut(Keys.shareGroup)
                    .disabled(currentGroup?.isRemote != false)
            }
            Divider()
            Button("Command Palette…") { PaletteState.shared.toggle() }.keyboardShortcut(Keys.palette)
            Button("Resume Session…") { PaletteState.shared.open(.sessions) }.keyboardShortcut(Keys.findSession)
            Button("Resume Session from This Group…") { if let g = currentGroup { PaletteState.shared.open(.sessions, group: g.id, inGroup: true) } }
                .keyboardShortcut(Keys.findSessionInGroup)
                .disabled(currentGroup?.canResumeSessions != true)
            if model.hasLinkedComputers {
                Menu("Resume Session On") {
                    ForEach(model.computers.filter { !$0.thisComputer }, id: \.userID) { c in
                        Button(c.name) { PaletteState.shared.open(.sessions, computer: c.userID) }
                            .disabled(!c.online)
                    }
                }
            }
        }
    }

    /// Edit: find.
    private var editMenu: some Commands {
        CommandGroup(after: .pasteboard) {
            // Find in the pane you're in, whatever it is (PaneFind).
            Divider()
            Button(PaneFind.title(model, focused)) { PaneFind.run(model, focused, step: 0) }
                .keyboardShortcut(Keys.findInPage)
                .disabled(PaneFind.target(model, focused) == nil)
            Button("Find Next") { PaneFind.run(model, focused, step: 1) }
                .keyboardShortcut(Keys.findNext)
                .disabled(!PaneFind.steps(model, focused))
            Button("Find Previous") { PaneFind.run(model, focused, step: -1) }
                .keyboardShortcut(Keys.findPrevious)
                .disabled(!PaneFind.steps(model, focused))
            if focusedIsEditor, !EditorUI.shared.previewOnly(model, focused) {
                Button("Go to Line…") { EditorUI.shared.run(model, focused, "gotoLine") }.keyboardShortcut(Keys.editorGoToLine)
            }
        }
    }

    /// File: closing, and saving an editor.
    private var saveMenu: some Commands {
        CommandGroup(replacing: .saveItem) {
            // Like a browser: ⌘W closes the pane, then the tab, then the
            // Group, and the window only once nothing is left.
            Button(closeLabel) { closeCurrent() }.keyboardShortcut(Keys.close)
            Button("Close Window") { NSApp.keyWindow?.performClose(nil) }.keyboardShortcut(Keys.closeWindow)
            // Only with an editor focused: ⌘S is the simulator's otherwise,
            // and the Automations window's in front of it.
            if let id = focused, focusedIsEditor, !ScheduleUI.shared.windowIsKey {
                Divider()
                Button("Save") { EditorUI.shared.save(model, id) }.keyboardShortcut(Keys.editorSave)
                    .disabled(model.group(ofPane: id)?.canDrive == false)
                Button("Save As…") { EditorUI.shared.save(model, id, saveAs: true) }.keyboardShortcut(Keys.editorSaveAs)
                    .disabled(model.group(ofPane: id)?.canDrive == false)
                if model.panes[id]?.editor.path.isEmpty == false {
                    Button(model.editorSession(id)?.showingDiff == true ? "Hide Comparison" : "Compare with File on Disk") { EditorUI.shared.showDiff(model, id) }
                        .keyboardShortcut(Keys.editorShowDiff)
                    Button("Reload from Disk") { EditorUI.shared.reload(model, id) }.keyboardShortcut(Keys.editorReload)
                        .disabled(model.group(ofPane: id)?.canDrive == false)
                    Button("Rename…") { EditorUI.shared.rename(model, id) }.keyboardShortcut(Keys.editorRename)
                        .disabled(model.group(ofPane: id)?.canDrive == false)
                }
            }
            Button("Reopen Closed Tab or Pane") { Task { await model.reopenClosed() } }.keyboardShortcut(Keys.reopenClosed)
            ReopenGroupMenu(model: model)
        }
    }

    /// View: the sidebar, and going to tabs, panes and agents.
    private var viewMenu: some Commands {
        CommandGroup(after: .sidebar) {
            Button(sidebarHidden ? "Show Sidebar" : "Hide Sidebar") { sidebarHidden.toggle() }.keyboardShortcut(Keys.toggleSidebar)
            Button(AppConfig.shared.hideTitleBar ? "Show Title Bar" : "Hide Title Bar") { AppConfig.shared.toggleTitleBar() }
                .keyboardShortcut(Keys.toggleTitleBar)
            if SidebarModeState.shared.applies {
                // Ticked as View menus tick a view (the mode read here, so
                // the ticks follow it); showing either shows the sidebar.
                let mode = SidebarModeState.shared.mode
                Toggle("Show Groups", isOn: Binding(get: { mode == .groups }, set: { _ in SidebarModeState.shared.show(.groups) }))
                    .keyboardShortcut(Keys.showGroups)
                Toggle("Show Sessions", isOn: Binding(get: { mode == .sessions }, set: { _ in SidebarModeState.shared.show(.sessions) }))
                    .keyboardShortcut(Keys.showSessions)
            }
            if HammockTool.editor.on {
                Toggle("Wrap Lines in Editors", isOn: Prefs.shared.boolBinding(.editorWrap)).keyboardShortcut(Keys.editorWrap)
            }
            if let id = focused, focusedIsDiff {
                Menu("Diff") {
                    ForEach(DiffUI.commands, id: \.id) { c in
                        Button(c.title) { DiffUI.run(model, id, c) }.keyboardShortcut(Keys.diff(c.id))
                    }
                }
            }
            if let id = focused, focusedIsEditor, EditorUI.shared.canPreview(model, id) {
                Button(EditorUI.shared.previewLabel(model, id)) { EditorUI.shared.togglePreview(model, id) }
                    .keyboardShortcut(Keys.editorTogglePreview)
                Button(EditorUI.shared.previewLabel(model, id, split: true)) { EditorUI.shared.togglePreview(model, id, split: true) }
                    .keyboardShortcut(Keys.editorToggleSplitPreview)
            }
            if model.hasLinkedComputers {
                Menu("Show Computer") {
                    // ⌃⌘0 and ⌃⌘1…9: free in macOS (its desktops are ⌃1…9) and here (tabs are ⌘1…9).
                    if model.choosesAll {
                        Button("All Computers") { model.computerFilter = "" }
                            .keyboardShortcut(Keys.allComputers)
                        Divider()
                    }
                    ForEach(Array(model.computers.enumerated()), id: \.element.userID) { i, c in
                        Button(c.thisComputer ? "This Mac" : c.name) { model.computerFilter = model.filterID(c) }
                            .keyboardShortcut(Keys.showComputer(i))
                    }
                }
            }
            if !model.computers.isEmpty {
                Menu("Computer Icon") {
                    ForEach(model.computers, id: \.userID) { c in
                        Button(c.thisComputer ? "This Mac…" : "\(c.name)…") { LinkUI.shared.customise(c) }
                            .disabled(!c.online)
                    }
                }
            }
            if !model.screenComputers.isEmpty {
                Menu("Show Screen") {
                    ForEach(model.screenComputers, id: \.userID) { c in
                        Button(c.thisComputer ? "This Mac" : c.name) {
                            ScreenViewerUI.shared.open(model, computerID: c.userID, name: c.thisComputer ? "This Mac" : c.name)
                        }
                    }
                }
            }
            if HammockTool.schedules.on {
                Button("Automations") { ScheduleUI.shared.showList() }.keyboardShortcut(Keys.scheduledTasks)
            }
            if HammockTool.diff.on {
                Button("Review Changes") { DiffUI.review(model) }.keyboardShortcut(Keys.reviewChanges)
                    .disabled(currentGroup?.canAddTabs == false || (currentGroup == nil && model.groups.isEmpty))
            }
            Divider()
            Button("Next Tab") { model.cycleTabHere(by: 1) }.keyboardShortcut(Keys.nextTab)
            Button("Previous Tab") { model.cycleTabHere(by: -1) }.keyboardShortcut(Keys.previousTab)
            Button("Next Group") { if keyScope == nil { model.cycleGroup(by: 1) } }.keyboardShortcut(Keys.nextGroup)
            Button("Previous Group") { if keyScope == nil { model.cycleGroup(by: -1) } }.keyboardShortcut(Keys.previousGroup)
            Button(model.focusedGroup == nil ? "Focus on Group" : "Turn Off Focus") { if keyScope == nil { FocusMotion.toggle(model) } }
                .keyboardShortcut(Keys.focusGroup)
                .disabled(keyScope != nil || model.focusedGroup == nil && model.currentGroup == nil)
            Button("Next Agent That Needs You") { model.revealNeedingYouFromHere(by: 1) }.keyboardShortcut(Keys.nextNeedsYou)
                .disabled(model.needsYou.isEmpty)
            Button("Previous Agent That Needs You") { model.revealNeedingYouFromHere(by: -1) }.keyboardShortcut(Keys.previousNeedsYou)
                .disabled(model.needsYou.isEmpty)
            // Their shortcuts only where there are some: ⌘↑ and ⌘↓ are an
            // editor's and a files pane's own.
            let prompts = PaneActions.canGoToPrompt(model, focused)
            Button("Previous Prompt") { PaneActions.goToPromptFromMenu(model, focused, .previous) }
                .keyboardShortcut(prompts ? Keys.previousPrompt : nil)
                .disabled(!prompts)
            Button("Next Prompt") { PaneActions.goToPromptFromMenu(model, focused, .next) }
                .keyboardShortcut(prompts ? Keys.nextPrompt : nil)
                .disabled(!prompts)
            Divider()
            ForEach(0..<9) { i in
                Button("Tab \(i + 1)") { model.selectTabHere(at: i) }.keyboardShortcut(Keys.tab(i))
            }
            Divider()
            Menu("Theme") {
                Picker("Theme", selection: Binding(get: { AppConfig.shared.appThemeName }, set: { AppConfig.shared.setAppTheme($0) })) {
                    ForEach(AppTheme.all) { Text($0.name).tag($0.name) }
                    Divider()
                    Text("Custom").tag(AppTheme.custom)
                }
                .pickerStyle(.inline)
                .labelsHidden()
                Divider()
                Button("Appearance Settings…") {
                    SettingsTab.select(.appearance)
                    SettingsOpener.show()
                }
            }
            // The focused pane's kind's text size (PaneTextZoom).
            let textZoom = PaneTextZoom.of(focused, model: model)
            Group {
                Button("Bigger") { textZoom.zoom(by: 1) }.keyboardShortcut(Keys.bigger)
                Button("Smaller") { textZoom.zoom(by: -1) }.keyboardShortcut(Keys.smaller)
                Button("Actual Size") { textZoom.zoom(by: 0) }.keyboardShortcut(Keys.actualSize)
            }
            .disabled(textZoom == .none)
        }
    }

    /// Window: devices in use, and windows of their own.
    private var windowMenu: some Commands {
        CommandGroup(before: .windowArrangement) {
            // Real devices an agent is using now: show, or end (DevicesInUse).
            DevicesInUseMenu(model: model)
            // A tab, Group or pane in a window of its own (DetachedWindows).
            Button("Open Tab in New Window") { openInNewWindow("tab") }
                .keyboardShortcut(Keys.openTabInNewWindow)
                .disabled(shownTab == nil)
            Button("Open Group in New Window") { openInNewWindow("group") }
                .keyboardShortcut(Keys.openGroupInNewWindow)
                .disabled(currentGroup == nil)
            Button("Open Pane in New Window") { openInNewWindow("pane") }
                .keyboardShortcut(Keys.openPaneInNewWindow)
                .disabled(focused == nil)
            Divider()
        }
    }

    /// Help.
    private var helpMenu: some Commands {
        CommandGroup(after: .help) {
            Button("Hammock Documentation") { NSWorkspace.shared.open(HammockLinks.docs) }.keyboardShortcut(Keys.documentation)
            Button("Welcome to Hammock…") { Onboarding.shared.show() }.keyboardShortcut(Keys.welcome)
            Button("Acknowledgements") { AcknowledgementsUI.shared.show() }.keyboardShortcut(Keys.acknowledgements)
        }
    }

    /// Pane, in pieces of its own.
    private var paneMenu: some Commands {
        CommandMenu("Pane") {
            paneSplits
            paneAgent
            paneBrowser
            paneTools
            paneNotes
            paneDevice
            panePlace
        }
    }

    // MARK: The Pane menu

    // In pieces, with its longer conditions apart: as one expression it can
    // take the compiler too long to type-check.

    /// Next and previous, and splits.
    @ViewBuilder private var paneSplits: some View {
        Button("Next Pane") { model.cyclePaneHere(by: 1) }.keyboardShortcut(Keys.nextPane)
        Button("Previous Pane") { model.cyclePaneHere(by: -1) }.keyboardShortcut(Keys.previousPane)
        Divider()
        Group {
            Button("Split Right", systemImage: SplitSymbol.right) { split(.horizontal) }.keyboardShortcut(Keys.splitRight)
            Button("Split Down", systemImage: SplitSymbol.down) { split(.vertical) }.keyboardShortcut(Keys.splitDown)
            Button("Split Left", systemImage: SplitSymbol.left) { split(.horizontal, before: true) }.keyboardShortcut(Keys.splitLeft)
            Button("Split Up", systemImage: SplitSymbol.up) { split(.vertical, before: true) }.keyboardShortcut(Keys.splitUp)
        }
        .menuIcons()
    }

    /// Its agent.
    @ViewBuilder private var paneAgent: some View {
        Button(focusedIsLog ? "Toggle Log View" : "Toggle Agent View") {
            guard let id = focused else { return }
            if focusedIsLog { LogUI.shared.setRaw(id, !LogUI.shared.showsRaw(id)) } else { AgentModes.shared.toggle(id) }
        }
            .keyboardShortcut(Keys.toggleAgentView)
            .disabled(!focusedHasAgentView)
        Button("Copy Session Link") { SessionLink.copy(model, focused.flatMap { model.panes[$0] }) }
            .keyboardShortcut(Keys.copySessionLink)
            .disabled(focused.flatMap { model.panes[$0] }?.sessionURL == nil)
        if DictationRequests.enabled {
            // The focused agent pane's composer: start or stop (from
            // its terminal, it switches to the agent view to listen).
            Button(focused.map { DictationRequests.shared.listening.contains($0) } == true ? "Stop Dictating" : "Dictate") {
                if let id = focused { DictateAction.run(id) }
            }
            .keyboardShortcut(Keys.dictate)
            .disabled(!DictateAction.available(model, focused))
        }
        // An agent at rest: its process ended to free memory, its
        // session resumed when it's woken (here, its pane's button, or typing in it).
        let focusedPane = focused.flatMap { model.panes[$0] }
        Button(focusedPane?.asleep == true ? "Wake Agent" : "Put Agent to Sleep") {
            if let p = focusedPane { model.sleepPane(p.id, wake: p.asleep) }
        }
            .keyboardShortcut(Keys.sleepAgent)
            .disabled(!(focusedPane.map { $0.asleep || $0.canSleep } ?? false))
        // A new process resumes its session: for what it only reads
        // when it starts (an MCP server added since, settings).
        Button("Restart Agent") {
            if let p = focusedPane { model.restartAgent(p.id) }
        }
            .keyboardShortcut(Keys.restartAgent)
            .disabled(!(focusedPane?.canSleep ?? false))
        RunAgainButton(model: model, pane: focusedPane)
        CancelLimitResumeButton(model: model, pane: focusedPane)
        // Esc to its agent, as its own key to stop.
        Button("Interrupt Agent") { PaneActions.interrupt(model, focused) }
            .keyboardShortcut(Keys.interruptAgent)
            .disabled(!PaneActions.canInterrupt(model, focused))
        Button(PaneActions.continueInOtherAgentTitle(model, focused)) { PaneActions.continueInOtherAgent(model, focused) }
            .keyboardShortcut(Keys.continueInOtherAgent)
            .disabled(PaneActions.otherAgent(model, focused) == nil)
    }

    /// A web page beside it, or the one it shows.
    @ViewBuilder private var paneBrowser: some View {
        if HammockTool.browser.on {
            Button("Split Right with Browser") {
                if let id = focused { Task { await model.splitBrowser(id, direction: .horizontal) } }
            }.keyboardShortcut(Keys.splitBrowserRight)
            Button("Split Down with Browser") {
                if let id = focused { Task { await model.splitBrowser(id, direction: .vertical) } }
            }.keyboardShortcut(Keys.splitBrowserDown)
        }
        if HammockTool.browser.on {
            // Their shortcuts only with a browser focused: ⌘← and ⌘→
            // are the terminal's and simulator's otherwise, and ⌘R
            // the Scheduled Tasks list's while it shows.
            let keys = browserKeys
            Button("Back") { BrowserCommand.back.runFromMenu() }
                .keyboardShortcut(keys ? Keys.browserBack : nil)
                .disabled(!keys)
            Button("Forward") { BrowserCommand.forward.runFromMenu() }
                .keyboardShortcut(keys ? Keys.browserForward : nil)
                .disabled(!keys)
            Button("Reload Page") { BrowserCommand.reload.runFromMenu() }
                .keyboardShortcut(keys ? Keys.browserReload : nil)
                .disabled(!keys)
            Button("Open Location…") { BrowserCommand.focusAddress.post() }
                .keyboardShortcut(keys ? Keys.browserFocusAddress : nil)
                .disabled(!keys)
        }
        Button("Show DevTools") { if let id = focused { Task { await model.showDevTools(id) } } }
            .keyboardShortcut(Keys.devTools)
            .disabled(!focusedIsBrowser || focused.flatMap { model.panes[$0] }?.url.hasPrefix("hmk-devtools:") == true)
        Button("Show Extensions") { BrowserCommand.extensions.post() }
            .keyboardShortcut(Keys.browserExtensions)
            .disabled(!focusedIsBrowser || focused.flatMap { model.panes[$0] }?.url.hasPrefix("hmk-devtools:") == true)
        Button("Open in Default Browser") { BrowserPage.openInDefaultBrowser(model, focused) }
            .keyboardShortcut(Keys.openInDefaultBrowser)
            .disabled(BrowserPage.url(model, focused) == nil)
        Button("Copy Address") { BrowserPage.copyAddress(model, focused) }
            .keyboardShortcut(Keys.copyPageAddress)
            .disabled(BrowserPage.url(model, focused) == nil)
        Button("Clear Browsing Data…") { BrowserPage.clearData(model, focused) }
            .keyboardShortcut(Keys.clearBrowsingData)
            .disabled(!BrowserPage.canClearData(model, focused))
    }

    /// Logs, diffs, files and editors beside it, and its path.
    @ViewBuilder private var paneTools: some View {
        if HammockTool.log.on {
            Button("Split Right with Log…") { if let id = focused { LogUI.shared.split(model, id, .horizontal) } }
                .keyboardShortcut(Keys.splitLogRight)
                .disabled(focused == nil)
        }
        if HammockTool.diff.on {
            Button("Split Right with Diff…") { if let id = focused { DiffLauncher.shared.split(model, id, .horizontal) } }
                .keyboardShortcut(Keys.splitDiffRight)
                .disabled(focused == nil)
        }
        if HammockTool.files.on {
            Button("Split Left with Files") { if let id = focused { FilesUI.split(model, id) } }
                .keyboardShortcut(Keys.splitFilesLeft)
                .disabled(focused == nil)
            Button("Reveal in Files") {
                if let id = focused, let path = FilesUI.revealPath(model, id) { FilesUI.reveal(model, path: path, besides: id) }
            }
            .keyboardShortcut(Keys.revealInFiles)
            .disabled(FilesUI.revealPath(model, focused) == nil)
        }
        // Whatever path the focused pane has (Pane.paths).
        Button("Copy Path") { PaneActions.copyPath(model, focused) }
            .keyboardShortcut(Keys.copyPath)
            .disabled(!PaneActions.canCopyPath(model, focused))
        Button("Copy Last Output") { PaneActions.copyLastOutput(model, focused) }
            .keyboardShortcut(Keys.copyLastOutput)
            .disabled(!PaneActions.canCopyLastOutput(model, focused))
        Button("Copy Screen") { PaneActions.copyScreen(model, focused) }
            .keyboardShortcut(Keys.copyScreen)
            .disabled(!PaneActions.canCopyScreen(model, focused))
        Button("Reveal in Finder") { PaneActions.reveal(model, focused) }
            .keyboardShortcut(Keys.revealInFinder)
            .disabled(!PaneActions.canReveal(model, focused))
        if HammockTool.editor.on {
            // Ask which file (or a new one); ⌥: a new, empty one straight away.
            Button("Split Right with Editor…") { if let id = focused { EditorUI.shared.showQuickOpen(model, splitPane: id, direction: .horizontal) } }
                .keyboardShortcut(Keys.splitEditorRight)
                .emptyEditorAlternate("Split Right with Empty Editor", Keys.splitEditorRight, icon: false) { if let id = focused { EditorUI.shared.split(model, id, .horizontal) } }
                .disabled(focused == nil)
            Button("Split Down with Editor…") { if let id = focused { EditorUI.shared.showQuickOpen(model, splitPane: id, direction: .vertical) } }
                .keyboardShortcut(Keys.splitEditorDown)
                .emptyEditorAlternate("Split Down with Empty Editor", Keys.splitEditorDown, icon: false) { if let id = focused { EditorUI.shared.split(model, id, .vertical) } }
                .disabled(focused == nil)
        }
    }

    /// Notes pinned to it, and simulators beside it.
    @ViewBuilder private var paneNotes: some View {
        // Design notes: click a page or screen to pin a note for an agent.
        Toggle("Pin Notes", isOn: Binding(get: { focused.map { PinMode.shared.isOn($0) } ?? false },
                                          set: { on in if let id = focused { PinMode.shared.set(id, on) } }))
            .keyboardShortcut(Keys.pinNotes)
            .disabled(!(focused.map { model.canPin($0) } ?? false))
        Button("Send Notes") { if let id = focused { model.sendPins(id) } }
            .keyboardShortcut(Keys.sendNotes)
            .disabled(!PaneActions.hasNotes(model, focused))
        Button("Clear Notes") { if let id = focused { model.clearPins(id) } }
            .keyboardShortcut(Keys.clearNotes)
            .disabled(!PaneActions.hasNotes(model, focused))
        Button(PaneActions.holdTitle(model, focused)) { PaneActions.toggleHold(model, focused) }
            .keyboardShortcut(Keys.holdPane)
            .disabled(!PaneActions.canHold(model, focused))
        if HammockTool.log.on {
            Button("Show Simulator Log") { if let id = focused { LogUI.shared.showSimulatorLog(model, id) } }
                .keyboardShortcut(Keys.showSimulatorLog)
                .disabled(focused.flatMap { model.panes[$0] }?.kind != .simulator)
        }
        if HammockTool.simulator.on {
            Menu("Split Right with Simulator") {
                SimulatorItems { udid in if let id = focused { Task { await model.splitSimulator(id, direction: .horizontal, udid: udid) } } }
            }
        }
    }

    /// The simulator or device it shows.
    @ViewBuilder private var paneDevice: some View {
        // Only with a simulator focused: ⌘← and ⌘→ belong to the terminal otherwise.
        if let id = focused, model.panes[id]?.kind == .simulator {
            Divider()
            Button("Home") { model.pressSimulatorButton(id, "home") }.keyboardShortcut(Keys.simHome)
            if model.isTVSimulator(id) {
                // Its remote's buttons (Home above is its TV button).
                Button("Play/Pause") { model.pressRemote(id, "play_pause") }.keyboardShortcut(Keys.simPlayPause)
                Button("Volume Up") { model.pressRemote(id, "volume_up") }.keyboardShortcut(Keys.simVolumeUp)
                Button("Volume Down") { model.pressRemote(id, "volume_down") }.keyboardShortcut(Keys.simVolumeDown)
                Button("Mute") { model.pressRemote(id, "mute") }.keyboardShortcut(Keys.simMute)
                if model.isAppleTV(id) {
                    Button("Siri") { model.pressRemote(id, "siri") }.keyboardShortcut(Keys.simSiri)
                }
                Button(Prefs.shared.bool(.simulatorRemote) ? "Hide Remote" : "Show Remote") { Prefs.shared.toggle(.simulatorRemote) }
                    .keyboardShortcut(Keys.simRemoteToggle)
            } else if model.isAndroidPhone(id) {
                // Android's navigation and hardware buttons (Home above).
                Button("Back") { model.pressSimulatorButton(id, "back") }.keyboardShortcut(Keys.simBack)
                Button("Recents") { model.pressSimulatorButton(id, "recents") }.keyboardShortcut(Keys.simRecents)
                Button("Power") { model.pressSimulatorButton(id, "power") }.keyboardShortcut(Keys.simLock)
                Button("Volume Up") { model.pressSimulatorButton(id, "volume_up") }.keyboardShortcut(Keys.simVolumeUp)
                Button("Volume Down") { model.pressSimulatorButton(id, "volume_down") }.keyboardShortcut(Keys.simVolumeDown)
                Button("Rotate Left") { model.rotateSimulator(id, "left") }.keyboardShortcut(Keys.simRotateLeft)
                Button("Rotate Right") { model.rotateSimulator(id, "right") }.keyboardShortcut(Keys.simRotateRight)
            } else {
                Button("Lock") { model.pressSimulatorButton(id, "lock") }.keyboardShortcut(Keys.simLock)
                Button("Rotate Left") { model.rotateSimulator(id, "left") }.keyboardShortcut(Keys.simRotateLeft)
                Button("Rotate Right") { model.rotateSimulator(id, "right") }.keyboardShortcut(Keys.simRotateRight)
                Button("Toggle Software Keyboard") { model.pressSimulatorButton(id, "keyboard") }
                    .keyboardShortcut(Keys.simKeyboard)
            }
            if let start = model.emulatorStartLabel(id) {
                Button(start) { EmulatorTakeover.confirm(model, id) }
            }
            Button("Screenshot to File") { SimulatorShot.saveToFile(model, id) }.keyboardShortcut(Keys.simScreenshotFile)
            Button("Screenshot to Clipboard") { SimulatorShot.copyToClipboard(model, id) }
                .keyboardShortcut(Keys.simScreenshotCopy)
            if model.simulatorHasClipboard(id) {
                Button("Send Clipboard to Device") { model.sendClipboardToSimulator(id) }.keyboardShortcut(Keys.simClipboardSend)
                Button("Copy Device Clipboard") { model.copySimulatorClipboard(id) }.keyboardShortcut(Keys.simClipboardGet)
            }
            if model.panes[id]?.deviceFoldable == true {
                Button((model.panes[id]?.deviceHinge ?? 0) > 120 ? "Close Phone" : "Open Phone") { model.toggleFold(id) }
                    .keyboardShortcut(Keys.simFold)
                Button("Half Open Phone") { model.foldSimulator(id, "half") }.keyboardShortcut(Keys.simHalfOpen)
            }
            Button("Shut Down Simulator") { model.shutDownSimulator(id) }.keyboardShortcut(Keys.simShutDown)
        }
    }

    /// Its place in the tab, its name, and closing it.
    @ViewBuilder private var panePlace: some View {
        Divider()
        Button(focused.map { PaneZoom.shared.isZoomed($0, model: model) } == true ? "Unzoom Pane" : "Zoom Pane") {
            if let id = focused { PaneZoom.shared.toggle(id, model: model) }
        }
        .keyboardShortcut(Keys.zoomPane)
        .disabled(!canZoomPane)
        Button("Rotate Split") { if let id = focused { withAnimation(PaneMotion.when(.snappy(duration: 0.22))) { model.rotateSplit(id) } } }
            .keyboardShortcut(Keys.rotateSplit)
            .disabled(!(focused.map(model.canRotateSplit) ?? false))
        Button("Move Pane to New Tab") { if let id = focused { Task { await model.breakOut(id) } } }
            .keyboardShortcut(Keys.movePaneToNewTab)
            .disabled(!tabHasPanes)
        Button("Rename Pane…") { if let p = focused.flatMap({ model.panes[$0] }) { TabSheets.shared.rename(p) } }
            .keyboardShortcut(Keys.renamePane)
            .disabled(focused.flatMap { model.panes[$0] } == nil)
        Divider()
        FloatCommands(model: model, paneID: focused)
        Button("Close Pane") { if let id = focused { CloseGuard.confirm(model, panes: [id]) { Task { await model.closePane(id) } } } }
            .keyboardShortcut(Keys.closePane)
    }

    /// Where you are, in the main window or one of its own.
    private var focused: String? { model.paneHere }

    private var focusedIsLog: Bool { focused.flatMap { model.panes[$0] }?.isLog == true }

    private var focusedIsEditor: Bool { focused.flatMap { model.panes[$0] }?.isEditor == true }

    private var focusedIsDiff: Bool { focused.flatMap { model.panes[$0] }?.isDiff == true }

    private var focusedHasAgentView: Bool {
        guard let id = focused, let p = model.panes[id] else { return false }
        return model.supportsAgentView(p)
    }

    /// The tab has another pane, split or floating.
    private var tabHasPanes: Bool {
        guard let tab = shownTab else { return false }
        return AppModel.paneIDs(of: tab).count > 1
    }

    /// A float, or one of a tab's splits.
    private var canZoomPane: Bool {
        if let id = focused, model.floating(id) != nil { return true }
        guard let tab = shownTab else { return false }
        return AppModel.paneIDs(tab.layout).count > 1
    }

    /// The focused pane is a page on this Mac (find in page works there).
    private var focusedIsBrowser: Bool {
        guard let id = focused, let p = model.panes[id] else { return false }
        return p.kind == .browser && model.group(ofPane: id)?.isRemote != true
    }

    /// A browser pane you can drive is focused (one shared with you too),
    /// with the Automations window not in front: Back, Forward and Reload Page.
    private var browserKeys: Bool {
        guard let id = focused, model.panes[id]?.kind == .browser, !ScheduleUI.shared.windowIsKey else { return false }
        return model.group(ofPane: id).map { $0.canDrive && !$0.offline } ?? true
    }

    private var closeLabel: String {
        // A window of its own just closes (what it shows stays).
        if keyScope != nil { return "Close Window" }
        guard let tab = model.selectedTab else {
            if model.selectedEmptyGroup != nil { return "Close Group" }
            return model.groups.isEmpty || AppConfig.shared.keepEmptyGroups ? "Close Window" : "Close Group"
        }
        if AppModel.paneIDs(of: tab).count > 1 { return "Close Pane" }
        if (model.group(of: tab)?.tabIds.count ?? 0) > 1 || AppConfig.shared.keepEmptyGroups { return "Close Tab" }
        return "Close Group"
    }

    private func closeCurrent() {
        // Other windows (Settings) just close.
        guard let window = NSApp.keyWindow, window === WorkspaceWindow.window else {
            NSApp.keyWindow?.performClose(nil)
            return
        }
        // ⌘W closes the focused pane (or the tab it's the last of, and the
        // Group, unless Groups are kept), or the empty Group you're on.
        let keep = AppConfig.shared.keepEmptyGroups
        let close = { Task { if !(await model.closeCurrent(keepingGroups: keep)) { window.performClose(nil) } } }
        if let id = focused { CloseGuard.confirm(model, panes: [id]) { _ = close() } } else { _ = close() }
    }

    private func newTab(browser: Bool = false) {
        let group = currentGroup?.id ?? model.groups.first?.id
        Task {
            var id = group
            if id == nil { id = await model.createGroup(name: "Home") }
            guard let id else { return }
            if browser { await model.createBrowserTab(in: id) } else { await model.createTab(in: id) }
        }
    }

    private func split(_ d: SplitDirection, before: Bool = false) {
        if let id = focused { Task { await model.split(id, direction: d, before: before) } }
    }

    /// The Group of the tab you're on, or the empty one shown.
    private var currentGroup: WorkspaceGroup? { model.groupHere }

    /// The window of its own you're in (nil: the main window).
    private var keyScope: WindowScope? { DetachedWindows.shared.keyScope }

    /// The tab on screen where you are.
    private var shownTab: WorkspaceTab? { model.tabHere }

    /// Open in New Window, from the menu bar: what's where you are.
    private func openInNewWindow(_ kind: String) {
        let subject: WindowSubject?
        switch kind {
        case "pane": subject = focused.map { .pane($0) }
        case "tab": subject = shownTab.map { .tab($0.id) }
        default: subject = currentGroup.map { .group($0.id) }
        }
        if let subject { DetachedWindows.shared.open(subject, model: model) }
    }
}

final class AppDelegate: NSObject, NSApplicationDelegate {
    func applicationDidFinishLaunching(_ notification: Notification) {
        RenderBench.runIfRequested() // measures, then quits
        RenderStats.startIfRequested()
        NSApp.setActivationPolicy(.regular)
        AppConfig.shared.applyAppearance()
        AgentViewWarmup.start()
        NSApp.activate()
        guard AppMover.offerIfNeeded() else { return } // moving: this copy quits
        AppMover.finishMove()
        WorkspaceWindow.openAtLaunch()
        Notifier.shared.setUp()
        DictationRequests.shortcutLabel = { Keys.label("dictate") }
        AppConfig.shared.followUsageChoice()
        DebugSnapshot.scheduleIfRequested()
        DebugSnapshot.typeIfRequested()
        DebugRecord.scheduleIfRequested()
        DebugDirector.startIfRequested()
        MenuHelper.start()
        ThemedAlerts.start()
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { false }

    func applicationDockMenu(_ sender: NSApplication) -> NSMenu? { AppModelRegistry.shared.map(DockMenu.make) }
}

struct ContentView: View {
    @Bindable var model: AppModel

    /// The + makes the Group on the computer the sidebar shows.
    private var newHelp: String {
        guard model.selectedTab.flatMap({ model.group(of: $0) })?.canAddTabs == true else { return newGroupHelp }
        return "New Tab or Group"
    }
    private var newGroupHelp: String {
        guard model.hasLinkedComputers, let c = model.computer(model.computerFilter), !c.thisComputer else { return Keys.hint("New Group", "new_group") }
        return Keys.hint("New Group on \(c.name)", "new_group")
    }
    private var layout: SidebarLayout { .current }
    @AppStorage(SidebarHiding.key) private var sidebarHidden = false
    /// Focus hid the sidebar (Horizontal Tabs), so turning it off shows it again.
    private static let focusHidKey = "focusHidSidebar"
    /// The focused Group, remembered across launches.
    static let focusKey = "focusedGroup"
    private var focusHidesSidebar: Bool { layout == .horizontal && model.focusedGroupID != nil }
    /// The split view's own state, so showing and hiding slide: it follows
    /// the setting (menu, palette) in an animation, and the setting follows
    /// it (the window's own sidebar button). Bound to the setting directly,
    /// every change snapped.
    @State private var columns: NavigationSplitViewVisibility = UserDefaults.standard.bool(forKey: SidebarHiding.key) ? .detailOnly : .all
    @Environment(\.scenePhase) private var phase
    @Environment(\.colorScheme) private var colorScheme

    var body: some View {
        // Panes hold still while the sidebar slides (PaneMotion), whichever
        // way it's toggled: the window's button sets this binding.
        NavigationSplitView(columnVisibility: Binding(get: { columns }, set: { c in
            if c != columns { PaneMotion.shared.hold(for: PaneMotion.sidebarDuration) }
            columns = c
        })) {
            SidebarView(model: model)
                .navigationSplitViewColumnWidth(min: 220, ideal: 272, max: 380)
                // New Tab and New Group, beside the button that hides the sidebar.
                .toolbar {
                    ToolbarItem {
                        Menu {
                            // The selected tab's Group's new tabs, first.
                            if let group = model.selectedTab.flatMap({ model.group(of: $0) }), group.canAddTabs {
                                NewTabMenuItems(model: model, groupID: group.id)
                                Divider()
                            }
                            NewGroupMenuItems(model: model)
                            Divider()
                            ReopenGroupMenu(model: model)
                        } label: { Label("New", systemImage: "plus") }
                            .help(newHelp)
                            .task { SimulatorList.shared.refresh(model); DeviceList.shared.refresh(model) }
                    }
                    // Automations, while they're on (Settings ▸ Tools).
                    if HammockTool.schedules.on {
                        ToolbarItem {
                            AutomationsToolbarButton(model: model)
                        }
                    }
                }
                // The window theme's tint, over the column's own glass.
                .background { SidebarTint().ignoresSafeArea() }
        } detail: {
            if let tab = model.selectedTab {
                VStack(spacing: 0) {
                    // Not while the sidebar shows Sessions: its rows are the tabs.
                    if layout == .horizontal, !(SidebarModeState.shared.showsSessions && !sidebarHidden), let group = model.group(of: tab) {
                        TabStrip(model: model, group: group)
                            .transition(.move(edge: .top).combined(with: .opacity))
                    }
                    TabDetailView(model: model, tab: tab)
                        .id(tab.id)
                }
                // The whole tab, toolbar and all, on an empty Group's
                // background (the sidebar's glass and tint), whatever the
                // pane spacing: compact's panes cover it below the toolbar,
                // spacious's sit on it as cards. The toolbar, and the sidebar
                // over it, look the same either way.
                .emptyDetailBackground()
            } else if let group = model.selectedEmptyGroup {
                EmptyGroupView(model: model, group: group)
                    .id(group.id)
                    .emptyDetailBackground()
            } else if model.connected && model.groups.isEmpty {
                NoGroupsView(model: model)
                    .emptyDetailBackground()
            } else if !model.connected {
                ServerConnectingView(model: model)
                    .emptyDetailBackground()
            } else {
                ContentUnavailableView("Select a Tab", systemImage: "sidebar.left")
                    .emptyDetailBackground()
            }
        }
        // AppKit's toolbar background stays on: on macOS 26 it's what blurs the
        // sidebar's rows as they scroll under the window's buttons (hidden,
        // the whole window lost it).
        // Hidden, it comes in from the window's left edge.
        .overlay(alignment: .leading) {
            // Not for Focus with Horizontal Tabs: the other Groups are away.
            if sidebarHidden, !focusHidesSidebar { SidebarPeek(model: model) }
        }
        .overlay(alignment: .bottom) {
            ToastOverlay(model: model, tint: AppConfig.shared.toolbarTint(dark: colorScheme == .dark).map { Color(nsColor: $0) })
                .padding(.bottom, 18)
        }
        // It fades by itself: VoiceOver says it as it comes (once, with
        // more than one window showing it).
        .onChange(of: model.toast) { _, text in
            if let text { VoiceOver.announce(text, about: "toast:" + text) }
        }
        .overlay(alignment: .bottomTrailing) { InAppNoticeStack() }
        .modifier(TabSheets.Host(model: model))
        // Hide Sidebar from the menu or palette: slide, as the window's button does.
        .onChange(of: sidebarHidden) { _, hidden in
            let want: NavigationSplitViewVisibility = hidden ? .detailOnly : .all
            guard columns != want else { return }
            PaneMotion.shared.hold(for: PaneMotion.sidebarDuration)
            withAnimation { columns = want }
        }
        // The window's button: remembered, and the menu's name follows.
        .onChange(of: columns) { _, c in
            if sidebarHidden != (c == .detailOnly) { sidebarHidden = c == .detailOnly }
        }
        .onChange(of: colorScheme, initial: true) { sendColors() }
        .onReceive(NotificationCenter.default.publisher(for: AppConfig.changed)) { _ in sendColors() }
        .onChange(of: model.selectedTabID) { reportPresence() }
        .onChange(of: phase) { reportPresence() }
        .onChange(of: model.connected) { reportPresence() }
        .onChange(of: model.selectedTab.map { AppModel.shownPaneIDs(of: $0) } ?? []) { reportPresence() }
        .modifier(SharingHooks(model: model, presence: reportPresence, seed: seedProfile))
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in reportPresence(); acknowledgeOnReturn() }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didResignActiveNotification)) { _ in reportPresence() }
        // The Dock badge follows the live count (it also has to go down),
        // and Focus, when it mutes the other Groups.
        .onChange(of: model.badgeCount) { Notifier.shared.updateBadge(model) }
        .onChange(of: model.focusedGroupID) { _, id in
            UserDefaults.standard.set(id, forKey: Self.focusKey)
            Notifier.shared.updateBadge(model)
        }
        // Focus with Horizontal Tabs: the sidebar (only Group headers) goes
        // while it's on, and comes back after, unless you'd hidden it.
        .onChange(of: focusHidesSidebar, initial: true) { _, hides in
            let hid = UserDefaults.standard.bool(forKey: Self.focusHidKey)
            if hides, !sidebarHidden {
                UserDefaults.standard.set(true, forKey: Self.focusHidKey)
                sidebarHidden = true
            } else if !hides, hid {
                UserDefaults.standard.set(false, forKey: Self.focusHidKey)
                sidebarHidden = false
            }
        }
    }

    private func sendColors() {
        model.setColors(AppConfig.shared.theme(isDark: colorScheme == .dark), dark: colorScheme == .dark)
    }

    /// The first time, others see you with your Mac account's name and picture.
    private func seedProfile() {
        guard !model.myUserID.isEmpty, !UserDefaults.standard.bool(forKey: "profileSeeded") else { return }
        UserDefaults.standard.set(true, forKey: "profileSeeded")
        if model.me?.avatar.isEmpty ?? true, let picture = AccountPicture.png() {
            Task { await model.setProfile(name: model.me?.name ?? NSFullUserName(), avatar: picture) }
        }
    }

    private func reportPresence() {
        // With what windows of their own show (DetachedWindows).
        WorkspacePresence.report(model)
    }

    /// Coming back to the app with a finished agent's pane focused is seeing it,
    /// if it's still the one focused a moment later: the click that brought
    /// the app forward may be on another tab, which you skipped past.
    private func acknowledgeOnReturn() {
        guard let pane = model.focusedPaneID ?? model.selectedTab?.focusedPaneID else { return }
        Task { @MainActor in
            try? await Task.sleep(for: .seconds(1))
            guard NSApp.isActive, (model.focusedPaneID ?? model.selectedTab?.focusedPaneID) == pane else { return }
            model.interacted(pane)
        }
    }
}

/// Marks the workspace window so ⌘W runs the pane/tab/Group chain only there.
struct WorkspaceWindow: NSViewRepresentable {
    /// The workspace window. (Not an identifier: SwiftUI manages those itself and
    /// replaces anything set on its windows.)
    nonisolated(unsafe) static weak var window: NSWindow?

    /// The window you're in: a window of its own (DetachedWindows), else
    /// the workspace window. Sheets and confirmations open there.
    @MainActor static var current: NSWindow? { DetachedWindows.shared.keyScope?.window ?? window }

    /// The workspace window, in front, out of the Dock if it was minimised:
    /// a new one if it was closed (as any hammock:// link opens one).
    @MainActor static func show() {
        if NSApp.isHidden { NSApp.unhide(nil) } // (its windows don't count as visible while it is)
        NSApp.activate()
        if let w = window, w.isVisible || w.isMiniaturized {
            w.makeKeyAndOrderFront(nil)
        } else {
            open()
        }
    }

    /// Opens a new one, unless one just asked for is on its way.
    @MainActor private static func open(activates: Bool = true) {
        guard asked.map({ $0.duration(to: .now) > .seconds(3) }) ?? true, let link = URL(string: "hammock://show") else { return }
        asked = .now
        let cfg = NSWorkspace.OpenConfiguration()
        cfg.activates = activates
        NSWorkspace.shared.open([link], withApplicationAt: Bundle.main.bundleURL, configuration: cfg)
    }
    @MainActor fileprivate static var asked: ContinuousClock.Instant?

    /// Opening the app shows its window, though it was closed when the app
    /// last quit (macOS can bring back an app's windows as they were: none).
    /// Not as you log in: then it's as you left it.
    @MainActor static func openAtLaunch() {
        guard !LaunchOrigin.atLogin else { return }
        // Once the launch has made what it's going to: the windows brought
        // back, or the one a link that started the app opened.
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) {
            guard !NSApp.isHidden, window.map({ $0.isVisible || $0.isMiniaturized }) != true else { return }
            open(activates: false)
        }
    }

    final class Marker: NSView {
        /// The window's size and position, kept across launches. Not AppKit's
        /// frame autosave: naming the window saves its current frame at once,
        /// so SwiftUI's first, default sizing overwrote the one to restore.
        static let frameKey = "workspaceWindowFrame"
        private var observers: [NSObjectProtocol] = []
        private var dividers: SplitDividerHider?
        private var restoring = true

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            guard let window else { return }
            WorkspaceWindow.asked = nil // here
            guard WorkspaceWindow.window !== window else { return }
            WorkspaceWindow.window = window
            window.setFrameAutosaveName("") // SwiftUI's own name saves but never restores
            // No hairline under the toolbar: it overhung the sidebar's divider,
            // and the pane headers already mark where the toolbar ends.
            window.titlebarSeparatorStyle = .none
            // Spacious: no line where the sidebar ends, the panes' cards
            // already stand apart from it. Compact keeps it beside the panes.
            dividers = SplitDividerHider(window) { PaneLook.spacious }
            ToolbarTitleInk.follow(window)
            // Again after SwiftUI's sizing passes, which come after this; only
            // then do moves and resizes count as yours.
            restore(window)
            DispatchQueue.main.async { self.restore(window) }
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) {
                self.restore(window)
                self.restoring = false
            }
            for name in [NSWindow.didMoveNotification, NSWindow.didResizeNotification, NSWindow.willCloseNotification] {
                observers.append(NotificationCenter.default.addObserver(forName: name, object: window, queue: .main) { [weak self, weak window] _ in
                    MainActor.assumeIsolated {
                        guard let self, let window, !self.restoring, !window.styleMask.contains(.fullScreen) else { return }
                        UserDefaults.standard.set(window.frameDescriptor, forKey: Self.frameKey)
                    }
                })
            }
        }

        private func restore(_ window: NSWindow) {
            if let saved = UserDefaults.standard.string(forKey: Self.frameKey) {
                window.setFrame(from: saved)
            } else if let screen = (window.screen ?? NSScreen.main)?.visibleFrame {
                // First launch: most of the screen, centred, rather than SwiftUI's small default.
                let size = CGSize(width: min(screen.width * 0.88, 1600), height: min(screen.height * 0.88, 1050))
                window.setFrame(CGRect(x: screen.midX - size.width / 2, y: screen.midY - size.height / 2, width: size.width, height: size.height), display: true)
            }
        }
    }

    func makeNSView(context: Context) -> Marker { Marker() }
    func updateNSView(_ v: Marker, context: Context) {}
}

/// The toolbar's title (the tab's name) in the same solid ink as the tab
/// names in the sidebar: AppKit draws it vibrant, blended with the glass, a
/// grey a shade lighter than the sidebar's. Its own text field, found by
/// AppKit's class name (if that changes, the title is just a shade lighter
/// again); set again whenever the window updates, as AppKit makes it anew
/// (its text fields, and at times the container too).
@MainActor
enum ToolbarTitleInk {
    private static var observers: [NSObjectProtocol] = []
    /// Solid, not the vibrant labelColor: black in light, white in dark.
    private static let ink = NSColor(name: nil) { $0.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua ? .white : .black }

    static func follow(_ window: NSWindow) {
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) { apply(window) }
        for name in [NSWindow.didUpdateNotification, NSWindow.didBecomeMainNotification, NSWindow.didResignMainNotification] {
            observers.append(NotificationCenter.default.addObserver(forName: name, object: window, queue: .main) { [weak window] _ in
                MainActor.assumeIsolated { if let window { apply(window) } }
            })
        }
    }

    /// Each window's title container, once found: didUpdate comes with
    /// nearly every event (each mouse move), too often to search the whole
    /// window, so it's searched for again only once AppKit replaces it.
    private static let containers = NSMapTable<NSWindow, NSView>.weakToWeakObjects()

    private static func apply(_ window: NSWindow) {
        guard let container = titleContainer(in: window) else { return }
        // In the background, AppKit's own, dimmed as the sidebar's are.
        let color = window.isMainWindow ? Self.ink : .labelColor
        func ink(_ v: NSView) {
            if let f = v as? NSTextField, f.textColor != color { f.textColor = color }
            v.subviews.forEach(ink)
        }
        ink(container)
    }

    private static func titleContainer(in window: NSWindow) -> NSView? {
        if let known = containers.object(forKey: window), known.window === window { return known }
        guard let frame = window.contentView?.superview else { return nil }
        func find(_ v: NSView, _ depth: Int) -> NSView? {
            if "\(type(of: v))" == "NSToolbarPrimaryTitleContainerView" { return v }
            guard depth < 14 else { return nil }
            for sub in v.subviews {
                if let found = find(sub, depth + 1) { return found }
            }
            return nil
        }
        let found = find(frame, 0)
        if let found { containers.setObject(found, forKey: window) }
        return found
    }
}

/// The detail, a tab or none, on what the sidebar beside it is drawn on: its
/// glass, with the window theme's tint over it, so the window, toolbar and
/// all, reads as one surface with no edge where the sidebar ends. (Any other
/// glass, NSVisualEffectView's or plain Liquid Glass, came out a shade apart.)
/// Not under the sidebar, which has its own.
extension View {
    func emptyDetailBackground() -> some View {
        frame(maxWidth: .infinity, maxHeight: .infinity)
            .background {
                ZStack { ColumnGlass(); SidebarTint() }.ignoresSafeArea(edges: [.top, .bottom, .trailing])
            }
    }
}

/// Liquid Glass as AppKit draws behind the sidebar column: an
/// NSGlassEffectView in the sidebar's own variant, which isn't public and
/// changes between releases (17 on macOS 26, 18 on 27.2), so it's copied
/// from the sidebar column's own glass once in the window, and again as the
/// window becomes or stops being key. Until then (or if AppKit has none),
/// macOS 26's.
struct ColumnGlass: NSViewRepresentable {
    func makeNSView(context: Context) -> NSGlassEffectView { MatchedGlass() }
    func updateNSView(_ v: NSGlassEffectView, context: Context) {}

    final class MatchedGlass: NSGlassEffectView {
        /// The sidebar glass's private state that decides how it looks.
        private static let keys = ["_variant", "_subvariant", "_subduedState", "_scrimState", "_contentLensing", "_adaptiveAppearance", "_tintOpacityReduced"]
        private var observers: [NSObjectProtocol] = []

        override init(frame: NSRect) {
            super.init(frame: frame)
            cornerRadius = 0
            for (key, value) in [("_variant", 17), ("_adaptiveAppearance", 1)] where responds(to: NSSelectorFromString(key)) {
                setValue(value, forKey: key)
            }
        }

        required init?(coder: NSCoder) { fatalError("init(coder:) is not used") }

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            observers.forEach(NotificationCenter.default.removeObserver)
            observers = []
            guard let window else { return }
            for name in [NSWindow.didBecomeKeyNotification, NSWindow.didResignKeyNotification, NSWindow.didBecomeMainNotification, NSWindow.didResignMainNotification] {
                observers.append(NotificationCenter.default.addObserver(forName: name, object: window, queue: .main) { [weak self] _ in
                    MainActor.assumeIsolated { self?.match() }
                })
            }
            match()
            // The sidebar column comes with SwiftUI's first passes, after this.
            DispatchQueue.main.async { [weak self] in self?.match() }
        }

        /// AppKit's glass behind the sidebar column: the one an NSSplitView
        /// item's wrapper holds directly, other than this.
        private func sidebarGlass() -> NSGlassEffectView? {
            func find(_ v: NSView) -> NSGlassEffectView? {
                if let g = v as? NSGlassEffectView, !(g is MatchedGlass), v.superview?.superview is NSSplitView { return g }
                for s in v.subviews { if let g = find(s) { return g } }
                return nil
            }
            return window?.contentView?.superview.flatMap(find)
        }

        private func match() {
            guard let source = sidebarGlass() else { return }
            for key in Self.keys where source.responds(to: NSSelectorFromString(key)) && responds(to: NSSelectorFromString("set\(key):")) {
                // nil only for an object (_subvariant): a scalar set to nil throws.
                guard let wanted = source.value(forKey: key) else { continue }
                if (wanted as AnyObject).isEqual(value(forKey: key)) != true { setValue(wanted, forKey: key) }
            }
        }
    }
}

/// The hairline AppKit draws between a split view's sidebar and its detail
/// (NSSplitDividerView), kept invisible while `hidden` says so: macOS 27.2
/// draws it over the glass the two share, toolbar and all. Faded, not
/// hidden, so the sidebar's edge still drags. AppKit adds dividers again as
/// the sidebar shows and hides, so this looks again after each layout.
@MainActor
final class SplitDividerHider {
    private weak var window: NSWindow?
    private let hidden: () -> Bool
    nonisolated(unsafe) private var observers: [NSObjectProtocol] = []

    init(_ window: NSWindow, hidden: @escaping () -> Bool) {
        self.window = window
        self.hidden = hidden
        let center = NotificationCenter.default
        let watched: [(Notification.Name, AnyObject?)] = [(NSSplitView.didResizeSubviewsNotification, nil), (NSWindow.didResizeNotification, window),
                                                          (AppConfig.changed, nil)]
        for (name, object) in watched {
            observers.append(center.addObserver(forName: name, object: object, queue: .main) { [weak self] note in
                MainActor.assumeIsolated {
                    guard let self, let window = self.window else { return }
                    let split = note.object as? NSSplitView
                    if let split, split.window !== window { return }
                    self.apply(resized: split)
                }
            })
        }
        // The split view comes with SwiftUI's first passes, after this.
        for delay in [0, 0.3, 1] { DispatchQueue.main.asyncAfter(deadline: .now() + delay) { [weak self] in self?.apply() } }
    }

    deinit { observers.forEach(NotificationCenter.default.removeObserver) }

    /// The dividers found, kept so a resize (many a second, dragging) needn't
    /// walk the whole window to find them again: it's walked again only when
    /// one has gone.
    private var found: [WeakView] = []
    private struct WeakView { weak var view: NSView? }

    /// resized: the split view whose resize this follows, whose dividers
    /// (its own subviews) are looked at, as one could be new.
    func apply(resized: NSSplitView? = nil) {
        guard let window, let root = window.contentView?.superview else { return }
        if let resized { note(resized) }
        if found.isEmpty || found.contains(where: { $0.view?.window !== window }) {
            found = []
            func visit(_ v: NSView) {
                if let split = v as? NSSplitView { note(split) }
                v.subviews.forEach(visit)
            }
            visit(root)
        }
        let alpha: CGFloat = hidden() ? 0 : 1
        for case let v? in found.map(\.view) where v.alphaValue != alpha { v.alphaValue = alpha }
    }

    /// Adds split's dividers not found yet.
    private func note(_ split: NSSplitView) {
        for v in split.subviews where !found.contains(where: { $0.view === v })
            && String(describing: type(of: v)).contains("SplitDivider") {
            found.append(WeakView(view: v))
        }
    }
}

/// AppKit's sidebar material, blending with the desktop behind the window
/// (or, floating over the panes, with them: the peek sidebar).
struct SidebarGlass: NSViewRepresentable {
    var blending: NSVisualEffectView.BlendingMode = .behindWindow
    func makeNSView(context: Context) -> NSVisualEffectView {
        let v = NSVisualEffectView()
        v.material = .sidebar
        v.blendingMode = blending
        v.state = .followsWindowActiveState
        return v
    }

    func updateNSView(_ v: NSVisualEffectView, context: Context) {}
}

/// A string as a sheet's identity.
struct SheetID: Identifiable {
    let id: String
}

/// Kept apart from ContentView's chain, which the type checker struggles with.
private struct SharingHooks: ViewModifier {
    let model: AppModel
    let presence: () -> Void
    let seed: () -> Void

    func body(content: Content) -> some View {
        content
            .onChange(of: model.focusedPaneID) { presence() }
            .onChange(of: model.myUserID, initial: true) { seed() }
    }
}

/// The nth computer's shortcut: its digit (1…9), none past the ninth.
