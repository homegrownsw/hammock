import AppKit
import HammockKit
import SwiftUI
import UniformTypeIdentifiers

// Browser extensions: one list, in every Group's browser panes (the daemon's
// internal/daemon/browserext.go). Added from the Chrome Web Store's Add to
// Chrome in a pane (asked here first), or in Settings ▸ Browser.

@MainActor
enum BrowserExtensionsUI {
    static let webStore = "https://chromewebstore.google.com/category/extensions"

    /// The browser host's word about extensions, from a pane.
    static func handle(_ model: AppModel, _ m: [String: Any]) {
        switch m["t"] as? String {
        case "extInstall":
            confirmInstall(model, id: m["ext"] as? String ?? "", name: m["name"] as? String ?? "",
                           manifest: m["manifest"] as? String ?? "")
        case "state":
            // Its pins (BrowserPins).
            if let id = m["id"] as? String, let pins = m["pins"] as? [String] { BrowserPins.shared.set(id, pins, model: model) }
        case "manageExtensions":
            showSettings()
        default:
            break
        }
    }

    /// Settings ▸ Browser, at the list.
    static func showSettings() {
        SettingsNav.shared.reveal(SettingsEntry(tab: .browser, section: "Extensions", label: "Extensions", anchor: "browser.extensions", keywords: ""))
        SettingsOpener.show()
    }

    /// "Add “1Password”?", with what it may do, as Chrome asks.
    private static func confirmInstall(_ model: AppModel, id: String, name: String, manifest: String) {
        guard !id.isEmpty else { return }
        Task {
            let warnings = (try? await model.browserExtensions("check", manifest: manifest))?.warnings ?? []
            let alert = NSAlert()
            alert.messageText = "Add “\(name.isEmpty ? id : name)” to Hammock?"
            var text = "It’s added to the browser panes of every Group, and each page reloads."
            if !warnings.isEmpty {
                text = "It can:\n" + warnings.map { "• \($0)" }.joined(separator: "\n") + "\n\n" + text
            }
            alert.informativeText = text
            alert.addButton(withTitle: "Add Extension")
            alert.addButton(withTitle: "Cancel")
            let answer = await present(alert)
            guard answer == .alertFirstButtonReturn else { return }
            await add(model, id)
        }
    }

    /// Adds one (a Web Store link or id, or a folder); a failure says why.
    static func add(_ model: AppModel, _ ref: String) async {
        do {
            _ = try await model.browserExtensions("add", ref: ref)
            NotificationCenter.default.post(name: changed, object: nil)
        } catch {
            let alert = NSAlert()
            alert.messageText = "Couldn’t add the extension"
            alert.informativeText = error.localizedDescription
            _ = await present(alert)
        }
    }

    static let changed = Notification.Name("HammockBrowserExtensionsChanged")

    private static func present(_ alert: NSAlert) async -> NSApplication.ModalResponse {
        guard let w = NSApp.keyWindow ?? NSApp.mainWindow else { return alert.runModal() }
        return await withCheckedContinuation { cont in
            alert.beginSheetModal(for: w) { cont.resume(returning: $0) }
        }
    }
}


/// The extensions pinned to each browser pane's toolbar: Chrome's pins (its
/// Extensions menu's), each Group's own, with their names and icons.
@MainActor @Observable
final class BrowserPins {
    static let shared = BrowserPins()

    private var byPane: [String: [String]] = [:]
    private var known: [String: Hammock_V1_BrowserExtension] = [:]
    @ObservationIgnored private var icons: [String: NSImage] = [:]
    @ObservationIgnored private weak var model: AppModel?
    @ObservationIgnored private var stale = true
    @ObservationIgnored private var loading = false

    private init() {
        NotificationCenter.default.addObserver(forName: BrowserExtensionsUI.changed, object: nil, queue: .main) { _ in
            MainActor.assumeIsolated {
                BrowserPins.shared.stale = true
                BrowserPins.shared.load()
            }
        }
    }

    /// A page's pins, from the host.
    func set(_ pane: String, _ ids: [String], model: AppModel) {
        self.model = model
        if byPane[pane] != ids { byPane[pane] = ids }
        if ids.contains(where: { known[$0] == nil }) { load() }
    }

    func pinned(_ pane: String) -> [Hammock_V1_BrowserExtension] {
        (byPane[pane] ?? []).compactMap { known[$0] }
    }

    func icon(_ e: Hammock_V1_BrowserExtension) -> NSImage {
        if let i = icons[e.id] { return i }
        let i = NSImage(contentsOfFile: e.iconPath) ?? NSImage(systemSymbolName: "puzzlepiece.extension", accessibilityDescription: nil) ?? NSImage()
        icons[e.id] = i
        return i
    }

    /// The list, once until it changes (Settings, the Web Store).
    private func load() {
        guard stale, !loading, let model else { return }
        loading = true
        Task {
            if let list = try? await model.browserExtensions("list") {
                known = Dictionary(list.extensions.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
                icons = [:]
                stale = false
            }
            loading = false
        }
    }
}
/// Settings ▸ Browser.
struct BrowserSettings: View {
    let model: AppModel
    @State private var extensions: [Hammock_V1_BrowserExtension] = []
    @State private var loaded = false
    @State private var ref = ""
    @State private var adding = false
    @State private var error: String?

    var body: some View {
        Form {
            SettingsPaneHeader(tab: .browser)
            Section("Extensions") {
                if extensions.isEmpty, loaded {
                    Text("No extensions").foregroundStyle(.secondary)
                }
                ForEach(extensions, id: \.id) { e in row(e) }
                HStack {
                    TextField("Add from the Chrome Web Store", text: $ref, prompt: Text("Link or ID"))
                        .onSubmit(addRef)
                    Button("Add", action: addRef)
                        .disabled(ref.trimmingCharacters(in: .whitespaces).isEmpty || adding)
                }
                .settingAnchor("browser.extensions")
                HStack {
                    Button("Chrome Web Store") { openWebStore() }
                    Button("Add Unpacked…") { addFolder() }
                        .settingAnchor("browser.unpacked")
                    if adding { ProgressView().controlSize(.small) }
                    Spacer()
                }
                if let error {
                    Text(error).font(.callout).foregroundStyle(.red)
                }
            }
            Section("New Tabs") {
                Picker("Links that open a new tab", selection: Binding(
                    get: { AppConfig.shared.browserNewTabExternal },
                    set: { AppConfig.shared.set("browser-new-tab", $0 ? nil : "hammock") })) {
                    Text("Open in your default browser").tag(true)
                    Text("Open in a Hammock browser tab").tag(false)
                }
                .settingAnchor("browser.newtab")
                Text("⌘-click, middle-click and sign-in windows always open in Hammock.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
            }
        }
        .formStyle(.grouped)
        .settingsScrollTarget()
        .task { await reload() }
        .onReceive(NotificationCenter.default.publisher(for: BrowserExtensionsUI.changed)) { _ in Task { await reload() } }
    }

    private func row(_ e: Hammock_V1_BrowserExtension) -> some View {
        HStack(spacing: 10) {
            Group {
                if !e.iconPath.isEmpty, let img = NSImage(contentsOfFile: e.iconPath) {
                    Image(nsImage: img).resizable().interpolation(.high)
                } else {
                    Image(systemName: "puzzlepiece.extension").foregroundStyle(.secondary)
                }
            }
            .frame(width: 24, height: 24)
            VStack(alignment: .leading, spacing: 1) {
                Text(e.name)
                Text(e.source == "folder" ? "\(e.version) · \(e.origin)" : "\(e.version) · Chrome Web Store")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .truncationMode(.middle)
            }
            Spacer()
            Button("Remove") { remove(e) }
            Toggle("On", isOn: Binding(get: { !e.off }, set: { setOn(e, $0) }))
                .toggleStyle(.switch)
                .labelsHidden()
                .help(e.off ? "Turn \(e.name) on" : "Turn \(e.name) off")
        }
    }

    private func reload() async {
        do {
            extensions = try await model.browserExtensions("list").extensions
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
        loaded = true
    }

    private func addRef() {
        let r = ref.trimmingCharacters(in: .whitespaces)
        guard !r.isEmpty, !adding else { return }
        run { _ = try await model.browserExtensions("add", ref: r); ref = "" }
    }

    private func addFolder() {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.message = "Choose an unpacked extension’s folder (with its manifest.json)."
        panel.prompt = "Add"
        guard panel.runModal() == .OK, let url = panel.url else { return }
        run { _ = try await model.browserExtensions("add", ref: url.path) }
    }

    private func remove(_ e: Hammock_V1_BrowserExtension) {
        run { _ = try await model.browserExtensions("remove", ref: e.id) }
    }

    /// Off: it stays installed, and every Group's pages go without it.
    private func setOn(_ e: Hammock_V1_BrowserExtension, _ on: Bool) {
        if let i = extensions.firstIndex(where: { $0.id == e.id }) { extensions[i].off = !on }
        run { _ = try await model.browserExtensions(on ? "on" : "off", ref: e.id) }
    }

    private func run(_ work: @escaping () async throws -> Void) {
        adding = true
        Task {
            do {
                try await work()
                error = nil
            } catch {
                self.error = error.localizedDescription
            }
            adding = false
            await reload()
        }
    }

    private func openWebStore() {
        guard let group = model.selectedGroupID ?? model.groups.first?.id else {
            NSWorkspace.shared.open(URL(string: BrowserExtensionsUI.webStore)!)
            return
        }
        Task { await model.createBrowserTab(in: group, url: BrowserExtensionsUI.webStore) }
    }
}
