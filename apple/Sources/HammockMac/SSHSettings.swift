import AppKit
import HammockKit
import SwiftUI

/// Settings ▸ SSH: the Hammock Key (this Mac's SSH key in its Secure
/// Enclave, which signs only once you approve), who may approve it, what
/// it signs without asking (rules, made as you approve a request), how
/// your own SSH setup reaches Hammock's agent, and lending keys between your
/// computers.
struct SSHSettings: View {
    let model: AppModel
    /// Made-up state for HMK_DEBUG_SETTINGS=ssh snapshots (DebugSnapshot).
    var sample: Sample?
    @State private var setup: SSHSetup?
    @State private var busy = false
    @State private var error: String?
    @State private var confirmDelete = false
    @State private var copyHost = ""
    @State private var askHost = false
    @State private var note: String?

    private var key: HammockKeyStatus { sample?.key ?? model.hammockKey }
    /// When panes' agent offers the key (hammock-key).
    private var use: HammockKeyUse { AppConfig.shared.hammockKeyUse }
    private var keyInPanes: Bool { key.exists && use != .off }

    struct Sample {
        var key = HammockKeyStatus()
        var setup = SSHSetup()

        init(_ kind: String) {
            setup.agentName = "1Password"
            setup.configPath = NSHomeDirectory() + "/.ssh/config"
            setup.change = "# Added by Hammock: in Hammock's panes, ssh uses Hammock's agent, which passes\n# requests on to 1Password and adds your Hammock Key. Delete these lines to undo.\nMatch exec \"test -n \\\"$HMK_PANE_ID\\\"\"\n  IdentityAgent SSH_AUTH_SOCK\n"
            setup.gitProgram = "/Applications/1Password.app/Contents/MacOS/op-ssh-sign"
            setup.jjPath = "/opt/homebrew/bin/jj"
            setup.jjProgram = setup.gitProgram
            setup.jjConfigPath = NSHomeDirectory() + "/.config/jj/conf.d/zz-hammock.toml"
            setup.jjChange = "# Added by Hammock: in Hammock's panes, jj signs through hmk-jj-ssh-sign, which\n# uses op-ssh-sign while you're at this Mac, and while you're away the\n# key of the computer you're at, or your Hammock Key. Delete this file to undo.\n--when.environments = [\"HMK_PANE_ID\"]\n\n[signing.backends.ssh]\nprogram = '\(NSHomeDirectory())/Library/Application Support/Hammock/run/hmk-jj-ssh-sign'\n"
            key.available = true
            guard kind == "key" else { return }
            key.exists = true
            key.publicKey = "ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBFakeFakeFakeQm9yaW5nIGJ1dCByZWFsaXN0aWMga2V5IG1hdGVyaWFsIGZvciBzbmFwc2hvdHM= Hammock-Key-Studio"
            key.fingerprint = "SHA256:q2Xh0f3m3w2a9cJk1Vt8nZs4yLr6pE5uB7dG0iH1oKc"
            key.publicKeyPath = NSHomeDirectory() + "/Library/Application Support/Hammock/hmk-key.pub"
            key.approvers = [.with { $0.deviceID = "dv_1"; $0.name = "Sam's iPhone" }]
            key.canAdd = [.with { $0.deviceID = "dv_2"; $0.name = "iPad" }]
            key.rules = [.with {
                $0.id = "kr_1"; $0.groupID = "gp_1"; $0.groupName = "Website"; $0.agent = true; $0.what = "SSH logins as git"
                $0.untilUnixMs = 0; $0.by = "Sam's iPhone"
            }, .with {
                $0.id = "kr_2"; $0.groupID = "gp_2"; $0.groupName = "Homelab"; $0.agent = true; $0.what = "SSH logins as root"
                $0.untilUnixMs = Int64(Date().addingTimeInterval(6 * 3600).timeIntervalSince1970 * 1000); $0.by = "this Mac"
            }]
        }
    }

    var body: some View {
        Form {
            SettingsPaneHeader(tab: .ssh)
            keySection
            if key.exists {
                approversSection
                rulesSection
            }
            setupSection
            Section {
                Toggle("Use the SSH keys of the computer you're at", isOn: Binding(
                    get: { AppConfig.shared.sshAgentForwarding },
                    set: { AppConfig.shared.set("ssh-agent-forwarding", $0 ? "true" : nil) }))
                    .settingAnchor("ssh.forwarding")
                Text("Like ssh -A, between your computers. Agents ask first. Applies to new panes.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
            } header: {
                Text("Your Computers")
            }
        }
        .formStyle(.grouped)
        .settingsScrollTarget()
        .task { await refresh() }
        .confirmationDialog("Delete the Hammock Key?", isPresented: $confirmDelete) {
            Button("Delete", role: .destructive) { run { try await model.hammockKeyCommand(.delete) } }
        } message: {
            Text("Servers and GitHub that have it won't take it any more. A new one is a new key: you'd add it to them again. To stop using it but keep it, set Use the Hammock Key to Off instead.")
        }
        .sheet(isPresented: $askHost) { copySheet }
    }

    // MARK: The key

    @ViewBuilder private var keySection: some View {
        Section {
            if key.exists {
                Picker("Use the Hammock Key", selection: Binding(
                    get: { use },
                    set: { AppConfig.shared.set("hammock-key", $0 == .after ? nil : $0.rawValue) })) {
                    ForEach(HammockKeyUse.allCases, id: \.self) { Text($0.label).tag($0) }
                }
                .settingAnchor("ssh.hammockKey")
                Text(key.publicKey)
                    .font(.system(.caption, design: .monospaced))
                    .textSelection(.enabled)
                    .lineLimit(3)
                LabeledContent("Fingerprint") {
                    Text(key.fingerprint).font(.system(.caption, design: .monospaced)).textSelection(.enabled)
                }
                HStack {
                    Button("Copy Public Key") { copyKey() }
                    Button("Add to GitHub…") { addToGitHub() }
                        .help("Copies the key and opens GitHub's SSH keys page: add it as an Authentication key and again as a Signing key.")
                    Button("Copy to a Server…") { askHost = true }
                    Spacer()
                    Button("Delete…", role: .destructive) { confirmDelete = true }
                }
                .disabled(busy)
                if let note {
                    Text(note).font(.callout).foregroundStyle(.secondary)
                }
                Button("Add to Git's Allowed Signers") { addAllowedSigner() }
                    .disabled(busy)
                    .help("So git log --show-signature trusts commits signed with it.")
            } else if !key.available && key.error.isEmpty {
                Text("This Mac has no Secure Enclave, so it can't have a Hammock Key.")
                    .foregroundStyle(.secondary)
            } else {
                HStack {
                    Spacer()
                    Button("Create Hammock Key…") { run { try await model.hammockKeyCommand(.create) } }
                        .disabled(busy || !key.available)
                }
            }
            if !key.error.isEmpty {
                Label(key.error, systemImage: "exclamationmark.triangle.fill").font(.callout).foregroundStyle(.orange)
            }
            if let error {
                Label(error, systemImage: "exclamationmark.triangle.fill").font(.callout).foregroundStyle(.red)
            }
        } header: {
            Text("Hammock Key")
        } footer: {
            if key.exists {
                Text("Your own programs can be allowed for 10 minutes, and agents for 5 if you choose, or a Group's for longer.")
            }
        }
    }

    @ViewBuilder private var approversSection: some View {
        Section {
            LabeledContent("This Mac") { Text("Touch ID").foregroundStyle(.secondary) }
            ForEach(key.approvers, id: \.deviceID) { a in
                LabeledContent(a.name) {
                    Button("Remove") { run { try await model.hammockKeyCommand(.removeApprover, deviceID: a.deviceID) } }
                        .disabled(busy)
                }
            }
            ForEach(key.canAdd, id: \.deviceID) { a in
                LabeledContent(a.name) {
                    Button("Allow…") { run { try await model.hammockKeyCommand(.addApprover, deviceID: a.deviceID) } }
                        .disabled(busy)
                        .help("With Touch ID: from then on it can approve the Hammock Key.")
                }
            }
        } header: {
            Text("Who Can Approve")
        } footer: {
            Text("Paired phones appear here once Hammock has been opened on them.")
        }
    }

    /// Rules: what the key signs without asking, for whom, in which Group,
    /// until when. Made as you approve a request; ended here.
    @ViewBuilder private var rulesSection: some View {
        Section {
            if key.rules.isEmpty {
                Text("None").foregroundStyle(.secondary)
            }
            ForEach(key.rules, id: \.id) { r in
                LabeledContent {
                    Button("End") { run { try await model.endHammockKeyRule(r.id) } }
                        .disabled(busy)
                } label: {
                    Text(sentence(r.what))
                    Text("\(HammockKeyApproval.ruleWho(agent: r.agent, group: r.groupName)), \(r.untilUnixMs == 0 ? "until you end it" : "until " + until(r.untilUnixMs)). Allowed on \(r.by).")
                }
            }
        } header: {
            Text("Allowed Without Asking")
        }
        .settingAnchor("ssh.rules")
    }

    private func sentence(_ s: String) -> String { s.prefix(1).uppercased() + s.dropFirst() }

    /// When a rule ends: a time today, else the day too.
    private func until(_ ms: Int64) -> String {
        let date = Date(timeIntervalSince1970: TimeInterval(ms) / 1000)
        return Calendar.current.isDateInToday(date)
            ? date.formatted(date: .omitted, time: .shortened)
            : date.formatted(.dateTime.weekday(.abbreviated).hour().minute())
    }

    // MARK: Your setup

    @ViewBuilder private var setupSection: some View {
        Section {
            if let setup = setup ?? sample?.setup {
                if !setup.agentName.isEmpty {
                    LabeledContent("Your SSH agent") { Text(setup.agentName).foregroundStyle(.secondary) }
                }
                if setup.routed {
                    Label(sshUse(setup), systemImage: "checkmark.circle.fill")
                        .foregroundStyle(.green)
                } else {
                    Text("\(abbreviated(setup.configPath)) points ssh straight at \(setup.agentName), so ssh in Hammock's panes skips Hammock's agent and can't use the Hammock Key. Hammock can add this to it (only Hammock's panes are affected; the old file is kept):")
                        .font(.callout)
                    Text(setup.change.trimmingCharacters(in: .whitespacesAndNewlines))
                        .font(.system(.caption, design: .monospaced))
                        .textSelection(.enabled)
                        .padding(8)
                        .background(.quaternary.opacity(0.5), in: RoundedRectangle(cornerRadius: 6))
                    HStack {
                        Spacer()
                        Button("Add to \(abbreviated(setup.configPath))") { applySetup() }.disabled(busy)
                    }
                }
                if !setup.gitProgram.isEmpty {
                    Text(gitUse(setup))
                        .font(.callout)
                        .foregroundStyle(.secondary)
                }
                if !setup.jjPath.isEmpty { jjSetup(setup) }
            } else {
                ProgressView().controlSize(.small)
            }
        } header: {
            Text("SSH in Hammock's Panes")
        }
    }

    /// What git signs with in Hammock's panes (hmk-ssh-sign).
    private func gitUse(_ setup: SSHSetup) -> String {
        let program = abbreviated(setup.gitProgram)
        switch keyInPanes ? use : .off {
        case .first: return "Git signs commits with the Hammock Key, not \(program)."
        case .after: return "Git signs commits with \(program), or with the Hammock Key when that can't sign, such as while you're away."
        case .off: return "Git signs commits with \(program)."
        }
    }

    /// Which keys ssh in Hammock's panes uses, in the order the agent offers
    /// them (sshAgentConn.List): your own agent's first and the Hammock Key
    /// last at this Mac; while you're away, the Hammock Key.
    private func sshUse(_ setup: SSHSetup) -> String {
        let own = setup.agentName.isEmpty ? "your own keys" : "your \(setup.agentName) keys"
        guard keyInPanes else { return "ssh uses \(own)." }
        if use == .first { return "ssh tries the Hammock Key first, then \(own)." }
        return "ssh tries \(own) first, then the Hammock Key. While you're away from this Mac, it uses the Hammock Key, approved on your phone."
    }

    /// jj signs with its own program, not git's (sshsetup_jj.go): shown only
    /// when jj is installed and signs with SSH.
    @ViewBuilder private func jjSetup(_ setup: SSHSetup) -> some View {
        let program = setup.jjProgram.isEmpty ? "ssh-keygen" : abbreviated(setup.jjProgram)
        if !setup.jjProblem.isEmpty {
            Label(setup.jjProblem, systemImage: "exclamationmark.triangle.fill")
                .font(.callout)
                .foregroundStyle(.orange)
        } else if setup.jjRouted {
            Label("jj signs with \(program) at this Mac, and with the key of the computer you're at\(keyInPanes ? "; otherwise, the Hammock Key" : "").", systemImage: "checkmark.circle.fill")
                .foregroundStyle(.green)
        } else {
            Text("jj signs commits with \(program), not git's setting, so in Hammock's panes it can't use keys from your other computers or the Hammock Key: while you're at another computer, it waits on a prompt on this Mac. Hammock can add this file to jj's config (it applies only in Hammock's panes):")
                .font(.callout)
            Text(setup.jjChange.trimmingCharacters(in: .whitespacesAndNewlines))
                .font(.system(.caption, design: .monospaced))
                .textSelection(.enabled)
                .padding(8)
                .background(.quaternary.opacity(0.5), in: RoundedRectangle(cornerRadius: 6))
            HStack {
                Spacer()
                Button("Add \(abbreviated(setup.jjConfigPath))") { run { self.setup = try await model.sshSetup(applyJJ: true) } }
                    .disabled(busy)
            }
        }
    }

    private var copySheet: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Copy the Hammock Key to a Server").font(.headline)
            Text("Runs ssh-copy-id in a new tab.")
                .font(.callout)
                .foregroundStyle(.secondary)
            TextField("user@host", text: $copyHost).onSubmit(copyToServer)
            HStack {
                Spacer()
                Button("Cancel") { askHost = false }.keyboardShortcut(.cancelAction)
                Button("Copy") { copyToServer() }
                    .keyboardShortcut(.defaultAction)
                    .themeTint()
                    .disabled(copyHost.trimmingCharacters(in: .whitespaces).isEmpty)
            }
        }
        .padding(20)
        .frame(width: 380)
    }

    // MARK: Actions

    private func refresh() async {
        if let sample { setup = sample.setup; return }
        _ = try? await model.hammockKeyCommand(.status)
        setup = try? await model.sshSetup()
    }

    private func run(_ op: @escaping () async throws -> Void) {
        busy = true
        error = nil
        Task {
            do { try await op() } catch { self.error = error.localizedDescription }
            busy = false
        }
    }

    private func applySetup() {
        run { setup = try await model.sshSetup(apply: true) }
    }

    private func copyKey() {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(key.publicKey, forType: .string)
        note = "Copied."
    }

    private func addToGitHub() {
        copyKey()
        note = "Copied. On GitHub, add it as an Authentication key, then again as a Signing key."
        if let url = URL(string: "https://github.com/settings/ssh/new") { NSWorkspace.shared.open(url) }
    }

    private func copyToServer() {
        let host = copyHost.trimmingCharacters(in: .whitespaces)
        guard !host.isEmpty, !key.publicKeyPath.isEmpty else { return }
        askHost = false
        let group = model.selectedTabID.flatMap { model.tabs[$0]?.groupID } ?? model.groups.first?.id
        guard let group else { error = "Open a Group first."; return }
        Task { await model.createTab(in: group, name: "ssh-copy-id", command: ["/usr/bin/ssh-copy-id", "-f", "-i", key.publicKeyPath, host]) }
    }

    /// Adds the key to gpg.ssh.allowedSignersFile, under user.email.
    private func addAllowedSigner() {
        let file = git("config", "--global", "--get", "gpg.ssh.allowedSignersFile")
        let email = git("config", "--global", "--get", "user.email")
        guard !file.isEmpty, !email.isEmpty else {
            note = "Git has no allowed signers file (gpg.ssh.allowedSignersFile) or no user.email."
            return
        }
        let path = (file as NSString).expandingTildeInPath
        let line = "\(email) namespaces=\"git\" \(key.publicKey)\n"
        let existing = (try? String(contentsOfFile: path, encoding: .utf8)) ?? ""
        let keyPart = key.publicKey.split(separator: " ").prefix(2).joined(separator: " ")
        if existing.contains(keyPart) {
            note = "It's in \(abbreviated(path)) already."
            return
        }
        let text = existing.isEmpty || existing.hasSuffix("\n") ? existing + line : existing + "\n" + line
        do {
            try text.write(toFile: path, atomically: true, encoding: .utf8)
            note = "Added to \(abbreviated(path))."
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func git(_ args: String...) -> String {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/usr/bin/git")
        p.arguments = args
        let out = Pipe()
        p.standardOutput = out
        p.standardError = Pipe()
        do { try p.run() } catch { return "" }
        p.waitUntilExit()
        let data = out.fileHandleForReading.readDataToEndOfFile()
        return String(data: data, encoding: .utf8)?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    }

    private func abbreviated(_ path: String) -> String { (path as NSString).abbreviatingWithTildeInPath }
}
