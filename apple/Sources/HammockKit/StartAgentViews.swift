import SwiftUI

/// Start an agent: which agent, the folder on the Mac it works in (a
/// suggestion, typed, or browsed), the Group its tab goes in, and an
/// optional first message. Shared by the Mac (a sheet) and iOS.
public struct StartAgentView: View {
    let model: AppModel
    /// The tab's ID once started (nil: cancelled or failed).
    let onDone: (String?) -> Void
    /// The Mac's own folder picker, for a Group on this Mac.
    let chooseLocal: (() -> String?)?
    /// The tab it opened, once the daemon has started it.
    let onStarted: ((String) -> Void)?
    /// Beside a pane (a split menu's Agent…) rather than in a new tab: no
    /// Computer or Group to pick, and the pane's folder to start with.
    let split: AgentSplit?
    /// More tasks than one can be added, each an agent of its own.
    let allowsSeveral: Bool

    @State private var groupID: String
    /// The computer it starts on ("": this one): its Groups and folders.
    @State private var computerID: String
    @State private var harness: String
    @State private var cwd = ""
    @State private var cwdTouched = false
    @State private var prompt: String
    @State private var list: Hammock_V1_FolderList?
    @State private var starting = false
    @State private var browsing = false
    @State private var inWorktree = false
    @State private var worktreeName = ""
    /// The command that would make a worktree from the folder, {name} for
    /// its name: "" when it isn't in a git repository (or its computer can't say).
    @State private var worktreeCommand = ""
    /// The folder's repository is jj's: a jj workspace, not a git worktree.
    @State private var worktreeJJ = false
    /// What worktreeCommand is the answer for (worktreeQuestion).
    @State private var worktreeAnswered = ""
    /// In a New Worktree as it was with one task, to go back to.
    @State private var oneInWorktree = false
    /// Its several are starting, or have: they don't turn back into one as it closes.
    @State private var startingSeveral = false
    @FocusState private var focusedTask: UUID?

    /// harness nil: the default agent of the computer it starts on, else Claude Code.
    public init(model: AppModel, groupID: String?, computerID: String? = nil, harness: String? = nil, split: AgentSplit? = nil, allowsSeveral: Bool = false, chooseLocal: (() -> String?)? = nil, onDone: @escaping (String?) -> Void, onStarted: ((String) -> Void)? = nil) {
        self.model = model
        self.split = split
        self.allowsSeveral = allowsSeveral && split == nil // (beside a pane, there's room for one)
        // Several kept from last time: in worktrees if they'd have been.
        _inWorktree = State(initialValue: self.allowsSeveral && !model.agentTasks.isEmpty && model.agentTasks.inWorktrees)
        self.onStarted = onStarted
        self.onDone = onDone
        self.chooseLocal = chooseLocal
        let paneGroup = split.flatMap { model.group(ofPane: $0.paneID) }
        let (group, computer) = Self.placement(model, groupID: paneGroup?.id ?? groupID, computerID: paneGroup.map { model.computer(of: $0)?.userID ?? "" } ?? computerID)
        if let split, let cwd = model.panes[split.paneID]?.cwd, !cwd.isEmpty {
            _cwd = State(initialValue: cwd)
            _cwdTouched = State(initialValue: true) // the pane's, kept as the suggestions come
        }
        _prompt = State(initialValue: model.startAgentDraft.text)
        _computerID = State(initialValue: computer)
        _groupID = State(initialValue: group)
        let fallback = group.isEmpty ? model.defaultAgent(onComputer: computer) : model.defaultAgent(in: model.groups.first { $0.id == group })
        _harness = State(initialValue: harness ?? fallback ?? "claude")
    }

    /// Where a start goes, as the sheet first shows it: the Group given (if a
    /// tab can go in it) on its computer, else the first Group on the
    /// computer given ("": this one; no Group: "", the folder's or a new one).
    public static func placement(_ model: AppModel, groupID: String?, computerID: String?) -> (groupID: String, computerID: String) {
        let given = groupID.flatMap { id in model.groups.first { $0.id == id && $0.canAddTabs } }
        let computer = computerID ?? given.flatMap { model.computer(of: $0)?.userID } ?? ""
        let usable = groups(model, on: computer)
        return (given.flatMap { g in usable.first { $0.id == g.id }?.id } ?? usable.first?.id ?? "", computer)
    }

    /// The Groups a tab can go in on a computer ("": this one, and Groups
    /// others share with you).
    static func groups(_ model: AppModel, on computer: String) -> [WorkspaceGroup] {
        model.groups.filter { $0.canAddTabs && (computer.isEmpty ? !$0.isOnLinkedComputer : $0.isOnLinkedComputer && $0.hostUserID == computer) }
    }

    private var tasks: AgentTaskList { model.agentTasks }
    private var several: Bool { allowsSeveral && (!tasks.isEmpty || startingSeveral) }

    private var usable: [WorkspaceGroup] { Self.groups(model, on: computerID) }

    private var group: WorkspaceGroup? { model.groups.first { $0.id == groupID } }
    private func groupName(_ g: WorkspaceGroup) -> String {
        g.isRemote && !g.isOnLinkedComputer ? "\(model.title(of: g)) · \(model.hostLabel(of: g))" : model.title(of: g)
    }
    private var installed: [String] { list?.agents ?? AgentCatalog.installed.map(\.id) }
    private var agents: [Hammock_V1_AgentKind] { AgentCatalog.startable(installedIDs: list?.agents, chosen: harness) }
    private var home: String { list?.home ?? "" }

    public var body: some View {
        NavigationStack {
            Form {
                Section {
                    Picker("Agent", selection: $harness) {
                        ForEach(agents, id: \.id) { Text(AgentCatalog.name(of: $0.id)).tag($0.id) }
                    }
                    .segmentedOrMenu(agents.count, fits: 2)
                    if list != nil, !installed.contains(harness) {
                        Label("\(AgentCatalog.name(of: harness)) isn't installed on \(hostName): the tab will say so.", systemImage: "exclamationmark.triangle")
                            .font(.caption)
                            .foregroundStyle(.orange)
                    }
                }

                if split == nil, model.hasLinkedComputers || usable.count > 1 {
                    Section {
                        if model.hasLinkedComputers {
                            Picker("Computer", selection: $computerID) {
                                ForEach(model.computers, id: \.userID) { c in
                                    Label(c.thisComputer ? thisMac : c.name, systemImage: c.symbol)
                                        .tag(c.thisComputer ? "" : c.userID)
                                        .selectionDisabled(!c.online)
                                }
                            }
                            .onChange(of: computerID) {
                                groupID = usable.first?.id ?? ""
                                cwdTouched = false
                            }
                        }
                        Picker("Group", selection: $groupID) {
                            ForEach(usable) { g in
                                Label { Text(groupName(g)) } icon: { model.groupMenuIcon(g) }
                                    .tag(g.id)
                            }
                            Label(usable.isEmpty ? "A new Group" : "The folder's Group, or a new one", systemImage: "folder.badge.plus").tag("")
                        } currentValueLabel: {
                            // The chosen Group as the row shows it. The row
                            // draws a Label's icon against its name when it's
                            // an image (a Group's emoji or picture) rather than
                            // a symbol, with no gap on the iPhone and too
                            // little on the Mac, and makes any view given here
                            // into icon and text, so the gap is a space in the
                            // name (none after the default symbol).
                            if let g = group, usable.contains(where: { $0.id == g.id }) {
                                Label { Text((g.icon.isEmpty && model.groupPicture(g) == nil ? "" : " ") + groupName(g)) } icon: { model.groupMenuIcon(g) }
                            } else {
                                Label(usable.isEmpty ? "A new Group" : "The folder's Group, or a new one", systemImage: "folder.badge.plus")
                            }
                        }
                        .onChange(of: groupID) { cwdTouched = false } // its folder, as at first
                    }
                }

                Section {
                    TextField("Folder", text: Binding(get: { cwd }, set: { new in
                        // Only an edit counts (the field also sets what it has as it appears).
                        guard new != cwd else { return }
                        cwd = new
                        cwdTouched = true
                    }), prompt: Text("~/Developer/app"))
                        .font(.system(.body, design: .monospaced))
                        #if os(iOS)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        #endif
                    HStack {
                        Button("Browse…") { browsing = true }
                        if let chooseLocal, group?.isRemote != true, computerID.isEmpty {
                            Button("Choose in Finder…") {
                                if let p = chooseLocal() { cwd = tilde(p); cwdTouched = true }
                            }
                        }
                    }
                    ForEach(Array((list?.suggestions ?? []).prefix(8)), id: \.path) { s in
                        Button {
                            cwd = tilde(s.path)
                            cwdTouched = true
                        } label: {
                            HStack {
                                VStack(alignment: .leading, spacing: 1) {
                                    Text(tilde(s.path)).font(.system(.callout, design: .monospaced)).lineLimit(1).truncationMode(.head)
                                    Text(s.why).font(.caption).foregroundStyle(.secondary)
                                }
                                Spacer()
                                if expand(cwd) == s.path { Image(systemName: "checkmark").foregroundStyle(.tint) }
                            }
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                    }
                } header: {
                    Text("Folder on \(hostName)")
                }

                if split == nil, !worktreeCommand.isEmpty {
                    Section {
                        Toggle(worktreeJJ ? "In a New Workspace" : "In a New Worktree", isOn: $inWorktree)
                        if inWorktree, !several {
                            TextField(worktreeJJ ? "Name" : "Branch", text: $worktreeName, prompt: Text("fix-login"))
                                .font(.system(.body, design: .monospaced))
                                #if os(iOS)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                                #endif
                        }
                    } footer: {
                        if inWorktree {
                            if several || worktreeBranch.isEmpty || AppModel.canNameWorktree(worktreeBranch) {
                                Text(worktreeFooter)
                            } else {
                                Text(Self.branchRule).foregroundStyle(.orange)
                            }
                        }
                    }
                }

                if several {
                    taskSections
                } else if allowsSeveral {
                    Section { messageField } footer: { addTaskButton }
                } else {
                    Section { messageField }
                }
            }
            .formStyle(.grouped)
            .disabled(several && tasks.isRunning)
            .modifier(ScrollsAsItGrows(count: allowsSeveral ? tasks.items.count : 0, to: Self.addTaskID) { focusedTask = tasks.items.last?.id })
            .themedScreenBackground()
            .navigationTitle("Start an Agent")
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") {
                        if several { tasks.stop() }
                        onDone(nil)
                    }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(several && tasks.items.count > 1 ? "Start \(tasks.items.count)" : "Start") { start() }
                        .disabled(starting || cwd.trimmingCharacters(in: .whitespaces).isEmpty || !canStartTasks)
                }
            }
            .navigationDestination(isPresented: $browsing) {
                FolderBrowser(model: model, groupID: groupID, computerID: computerID, start: expand(cwd).isEmpty ? home : expand(cwd)) { picked in
                    cwd = tilde(picked)
                    cwdTouched = true
                    browsing = false
                }
            }
        }
        .task(id: groupID + computerID) {
            guard let l = await model.listFolders(groupID: groupID, computerID: computerID) else { return }
            list = l
            // The Group's own folder (else home), unless one was picked.
            if !cwdTouched || cwd.trimmingCharacters(in: .whitespaces).isEmpty {
                cwdTouched = false
                cwd = l.suggestions.first(where: { $0.why == "This Group" }).map { tilde($0.path) } ?? "~"
            }
            if !l.agents.isEmpty, !l.agents.contains(harness), let other = l.agents.first { harness = other }
        }
        .onAppear { if several { tasks.noteTaken(model.branchesInTabs) } }
        .onChange(of: inWorktree) { if several { tasks.inWorktrees = inWorktree } }
        // The last kept from before has started since: one task again.
        .onChange(of: several) { if !several { inWorktree = oneInWorktree } }
        .task(id: worktreeQuestion) {
            // Whether the folder's in a repository, and how a worktree's made there.
            guard split == nil else { return }
            let question = worktreeQuestion
            try? await Task.sleep(for: .milliseconds(300))
            let dir = cwd.trimmingCharacters(in: .whitespaces)
            guard !Task.isCancelled, !dir.isEmpty else { return }
            var l = await model.listFolders(dir, groupID: groupID, computerID: computerID, harness: harness)
            // No answer isn't "no": several wait for one, rather than share the folder.
            while allowsSeveral, l == nil, !Task.isCancelled {
                worktreeCommand = ""
                try? await Task.sleep(for: .seconds(2))
                l = await model.listFolders(dir, groupID: groupID, computerID: computerID, harness: harness)
            }
            guard !Task.isCancelled else { return } // (the answer for a folder since changed)
            worktreeCommand = l?.worktreeCommand ?? ""
            worktreeJJ = l?.worktreeJj ?? false
            guard allowsSeveral else { return }
            if !worktreeCommand.isEmpty {
                // The worktrees already there, tab or no tab, in the usual folder.
                let there = await model.listFolders((dir as NSString).appendingPathComponent(".claude/worktrees"), groupID: groupID, computerID: computerID, harness: harness)
                guard !Task.isCancelled else { return }
                tasks.noteTaken(there?.folders ?? [])
            }
            worktreeAnswered = question
        }
    }

    private var messageField: some View {
        TextField("First message", text: $prompt, prompt: Text("Optional: what to work on"), axis: .vertical)
            .lineLimit(3...8)
            .onChange(of: prompt) { if !starting { model.startAgentDraft.text = prompt } }
            // An earlier start failed: its message, to try again with.
            .onChange(of: model.startAgentDraft) { if !starting, prompt.isEmpty { prompt = model.startAgentDraft.text } }
            .onAppear { model.startAgentDraft.offerNext() }
    }

    // MARK: Several tasks

    private static let addTaskID = "add-task"
    private static let branchRule = "Use letters, digits, - _ . and /"

    /// Each task's message and, in worktrees, its branch.
    @ViewBuilder private var taskSections: some View {
        let branches = tasks.branches, problems = tasks.branchProblems
        let last = tasks.items.last?.id
        ForEach(Array(tasks.items.enumerated()), id: \.element.id) { n, item in
            Section {
                // (Only an edit counts: a field also sets what it has as it appears.)
                TextField("First message", text: Binding(get: { item.message }, set: { if $0 != item.message { tasks.setMessage($0, of: item.id) } }),
                          prompt: Text(usesWorktree && item.branch == nil ? "What to work on" : "Optional: what to work on"), axis: .vertical)
                    .lineLimit(2...8)
                    .focused($focusedTask, equals: item.id)
                if usesWorktree {
                    TextField(worktreeJJ ? "Name" : "Branch", text: Binding(get: { item.branch ?? branches[n] }, set: { if $0 != item.branch ?? branches[n] { tasks.setBranch($0, of: item.id) } }),
                              prompt: Text("fix-login"))
                        .font(.system(.body, design: .monospaced))
                }
                if case .failed(let why) = item.state {
                    Label(why, systemImage: "exclamationmark.triangle")
                        .font(.caption)
                        .foregroundStyle(.orange)
                        .textSelection(.enabled)
                }
            } header: {
                HStack {
                    Text("Task \(n + 1)")
                    Spacer()
                    taskAccessory(item, number: n + 1)
                }
            } footer: {
                let problem = usesWorktree ? problemText(problems[n], item) : nil
                if problem != nil || item.id == last {
                    HStack(alignment: .firstTextBaseline) {
                        if let problem { Text(problem).foregroundStyle(.orange) }
                        if item.id == last { addTaskButton }
                    }
                }
            }
        }
    }

    private func problemText(_ problem: AgentTaskList.BranchProblem?, _ item: AgentTaskList.Item) -> String? {
        switch problem {
        case .invalid: Self.branchRule
        case .repeated: "Another task has this name"
        // (Not on a task that's still blank.)
        case .missing: item.branch == nil && item.message.allSatisfy(\.isWhitespace) ? nil : worktreeJJ ? "Needs a name" : "Needs a branch"
        case nil: nil
        }
    }

    /// How a task's start is going, or its Remove button.
    @ViewBuilder private func taskAccessory(_ item: AgentTaskList.Item, number: Int) -> some View {
        switch item.state {
        case .starting:
            ProgressView().controlSize(.small).accessibilityLabel("Starting")
        case .started:
            Image(systemName: "checkmark").foregroundStyle(.tint).accessibilityLabel("Started")
        case .ready, .waiting, .failed:
            if !tasks.isRunning {
                Button { removeTask(item.id) } label: { Image(systemName: "minus.circle").contentShape(Rectangle()) }
                    .buttonStyle(.borderless)
                    .help("Remove Task")
                    .accessibilityLabel("Remove Task \(number)")
            }
        }
    }

    private var addTaskButton: some View {
        HStack {
            Spacer()
            Button(action: addTask) { Image(systemName: "plus").contentShape(Rectangle()) }
                .buttonStyle(.borderless)
                .help("Add Task")
                .accessibilityLabel("Add Task")
                .disabled(!tasks.canAdd)
        }
        .id(Self.addTaskID)
    }

    private func addTask() {
        tasks.noteTaken(model.branchesInTabs)
        guard tasks.isEmpty else { tasks.add(); return }
        oneInWorktree = inWorktree
        tasks.begin(message: prompt, branch: usesWorktree && !worktreeBranch.isEmpty ? worktreeBranch : nil)
        inWorktree = true
        prompt = ""
        worktreeName = "" // the task's now
        model.startAgentDraft.sent()
    }

    private func removeTask(_ id: UUID) {
        tasks.remove(id)
        if let last = tasks.takeLast() {
            model.startAgentDraft.put(last.message)
            prompt = model.startAgentDraft.text
            worktreeName = last.branch ?? ""
            oneInWorktree = inWorktree && (oneInWorktree || last.branch != nil)
        }
    }

    private var canStartTasks: Bool {
        guard several else { return !usesWorktree || AppModel.canNameWorktree(worktreeBranch) }
        // Not before it's known whether they'd each have a worktree.
        return worktreeAnswered == worktreeQuestion && tasks.canStart(worktrees: usesWorktree)
    }

    private func startSeveral() {
        let (h, dir, gid, cid, worktrees, jj) = (harness, expand(cwd), groupID, computerID, usesWorktree, worktreeJJ)
        startingSeveral = true
        Task {
            let first = await model.startAgentTasks(h, cwd: dir, groupID: gid, computerID: cid, worktrees: worktrees, jj: jj)
            if let first { onStarted?(first) }
            // Any that failed are still here, with why. (Stopped: closed already.)
            if !tasks.isEmpty { startingSeveral = false } else if !tasks.stopped { onDone(nil) }
        }
    }

    /// What a folder's worktree command depends on.
    private var worktreeQuestion: String { "\(groupID)|\(computerID)|\(cwd)|\(harness)" }

    private var usesWorktree: Bool { inWorktree && !worktreeCommand.isEmpty && split == nil }
    private var worktreeBranch: String { worktreeName.trimmingCharacters(in: .whitespacesAndNewlines) }

    /// The command that makes the worktree, as it'll run (in the repository,
    /// outside any sandbox): shown before it does.
    private var worktreeFooter: String {
        "Runs: " + worktreeCommand.replacingOccurrences(of: "{name}", with: several || worktreeBranch.isEmpty ? "NAME" : worktreeBranch)
    }

    /// Whose Mac the folders are on.
    private var hostName: String {
        if let g = group, g.isRemote { return model.hostLabel(of: g) }
        if let c = model.computer(computerID), !c.thisComputer { return c.name }
        #if os(macOS)
        return "your Mac"
        #else
        return thisMac
        #endif
    }

    /// The Mac the sheet's own daemon runs on: "This Mac" on the Mac
    /// itself; by its name on the iPhone, which isn't that Mac.
    private var thisMac: String {
        #if os(macOS)
        return "This Mac"
        #else
        let own = model.thisComputer?.name ?? ""
        let name = own.isEmpty ? model.hostName.replacingOccurrences(of: ".local", with: "") : own
        return name.isEmpty ? "your Mac" : name
        #endif
    }

    private func tilde(_ p: String) -> String {
        guard !home.isEmpty else { return p }
        if p == home { return "~" }
        return p.hasPrefix(home + "/") ? "~" + p.dropFirst(home.count) : p
    }

    private func expand(_ p: String) -> String {
        let t = p.trimmingCharacters(in: .whitespaces)
        guard !home.isEmpty else { return t }
        if t == "~" { return home }
        return t.hasPrefix("~/") ? home + t.dropFirst(1) : t
    }

    private func start() {
        if several { startSeveral(); return }
        starting = true
        let (h, dir, gid, text, cid) = (harness, expand(cwd), groupID, prompt.trimmingCharacters(in: .whitespacesAndNewlines), computerID)
        let (worktree, jj) = (usesWorktree ? worktreeBranch : "", worktreeJJ)
        // The tab shows at once; this closes as it does.
        model.startAgentDraft.sent()
        onDone(nil)
        Task {
            let id = if let split {
                await model.startAgent(h, beside: split, cwd: dir, prompt: text)
            } else {
                await model.startAgent(h, cwd: dir, groupID: gid, prompt: text, computerID: cid, worktree: worktree, jj: jj)
            }
            if let id {
                onStarted?(id)
            } else {
                model.startAgentDraft.failed(text) // to try again with
            }
        }
    }
}

/// Scrolls to a view as count grows, once what's new is laid out, then calls then.
private struct ScrollsAsItGrows<ID: Hashable>: ViewModifier {
    let count: Int
    let to: ID
    let then: () -> Void

    func body(content: Content) -> some View {
        ScrollViewReader { scroller in
            content.onChange(of: count) { old, new in
                guard new > old else { return }
                Task {
                    try? await Task.sleep(for: .milliseconds(50))
                    withAnimation { scroller.scrollTo(to, anchor: .bottom) }
                    then()
                }
            }
        }
    }
}

/// The folders on the Mac (a Group's host for a shared one), to pick one.
public struct FolderBrowser: View {
    let model: AppModel
    let groupID: String
    let computerID: String
    let pick: (String) -> Void
    @State private var path: String
    @State private var list: Hammock_V1_FolderList?
    @State private var filter = ""

    public init(model: AppModel, groupID: String, computerID: String = "", start: String, pick: @escaping (String) -> Void) {
        self.model = model
        self.groupID = groupID
        self.computerID = computerID
        self.pick = pick
        _path = State(initialValue: start)
    }

    public var body: some View {
        List {
            if let l = list {
                Section {
                    Button {
                        pick(l.path)
                    } label: {
                        Label("Use “\((l.path as NSString).lastPathComponent.isEmpty ? l.path : (l.path as NSString).lastPathComponent)”", systemImage: "checkmark.circle.fill")
                    }
                    if !l.parent.isEmpty {
                        Button { path = l.parent } label: { Label("Up to \((l.parent as NSString).lastPathComponent.isEmpty ? "/" : (l.parent as NSString).lastPathComponent)", systemImage: "arrow.up") }
                    }
                } footer: {
                    Text(l.path).font(.system(.caption, design: .monospaced))
                }
                if !l.error.isEmpty {
                    Text(l.error).foregroundStyle(.secondary)
                }
                Section {
                    ForEach(l.folders.filter { filter.isEmpty || $0.localizedCaseInsensitiveContains(filter) }, id: \.self) { name in
                        Button {
                            path = (l.path as NSString).appendingPathComponent(name)
                        } label: {
                            HStack {
                                Label(name, systemImage: "folder")
                                Spacer()
                                Image(systemName: "chevron.right").font(.caption).foregroundStyle(.tertiary)
                            }
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                    }
                    if l.folders.isEmpty, l.error.isEmpty {
                        Text("No folders inside").foregroundStyle(.secondary)
                    }
                }
            } else {
                ProgressView()
            }
        }
        .searchable(text: $filter, prompt: "Filter folders")
        .themedScreenBackground()
        .navigationTitle((path as NSString).lastPathComponent.isEmpty ? "/" : (path as NSString).lastPathComponent)
        .task(id: path) {
            filter = ""
            list = await model.listFolders(path, groupID: groupID, computerID: computerID)
        }
    }
}

extension View {
    /// A picker's segments while they fit (Claude Code and Codex, as it's
    /// always been), a menu once more agents are there.
    @ViewBuilder public func segmentedOrMenu(_ count: Int, fits: Int) -> some View {
        if count > fits { pickerStyle(.menu) } else { pickerStyle(.segmented) }
    }
}
