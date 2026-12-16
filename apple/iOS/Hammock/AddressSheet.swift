import HammockKit
import SwiftUI

/// A browser pane's address bar on the phone, shown when asked for (the
/// page's Address button): its address to change, the Group's pages you
/// visit most, and as you type, those you've been to that match, the first
/// filled in (AddressSuggestions). Clear Browsing Data is in its toolbar.
struct AddressSheet: View {
    let model: AppModel
    let paneID: String
    @Environment(\.dismiss) private var dismiss
    @Environment(\.phoneTheme) private var theme
    @State private var text = ""
    @State private var selection: TextSelection?
    @State private var suggestions: AddressSuggestions?
    @State private var filledIn: String?
    @State private var clearing = false
    @FocusState private var focused: Bool

    private var groupID: String? { model.group(ofPane: paneID)?.id }
    private var pageURL: String { model.panes[paneID].map { $0.url == "about:blank" ? "" : $0.url } ?? "" }

    var body: some View {
        NavigationStack {
            List {
                Section {
                    TextField("Search or enter address", text: $text, selection: $selection)
                        .focused($focused)
                        .keyboardType(.webSearch)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .submitLabel(.go)
                        .onSubmit { go(destination) }
                }
                if let s = suggestions, !s.entries.isEmpty {
                    Section(s.typed.isEmpty ? "Frequently Visited" : "Suggestions") {
                        ForEach(Array(s.entries.enumerated()), id: \.offset) { _, e in
                            Button { go(e.url) } label: { AddressSuggestionRow(e) }
                                .foregroundStyle(.primary)
                        }
                    }
                }
            }
            .themedScreenBackground()
            .navigationTitle("Go To")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                if model.canClearBrowsingData(groupID) {
                    ToolbarItem(placement: .primaryAction) {
                        Menu("More", systemImage: "ellipsis") {
                            Button("Clear Browsing Data…", systemImage: "trash") { clearing = true }
                        }
                    }
                }
            }
            .sheet(isPresented: $clearing) {
                if let groupID {
                    NavigationStack {
                        ClearBrowsingDataForm(model: model, groupID: groupID) { clearing = false }
                            .navigationTitle("Clear Browsing Data")
                            .navigationBarTitleDisplayMode(.inline)
                    }
                    .presentationDetents([.medium])
                }
            }
        }
        .tint(theme.accent)
        .onChange(of: text) { _, t in typed(t) }
        .onAppear {
            // The page's address, selected: typing replaces it.
            fill(pageURL, selectingFrom: 0)
            focused = true
            if let groupID {
                let s = AddressSuggestions(model: model, groupID: groupID)
                suggestions = s
                s.update("", grew: false) { _ in }
            }
        }
    }

    /// The person typed (not the sheet filling something in): look it up,
    /// filling the first match in when they added to what they'd typed.
    private func typed(_ t: String) {
        if t == filledIn { return }
        filledIn = nil
        guard let s = suggestions else { return }
        let before = s.typed
        let grew = t.count > before.count && t.lowercased().hasPrefix(before.lowercased())
        s.update(t == pageURL ? "" : t, grew: grew) { full in
            guard text == t else { return }
            fill(full, selectingFrom: t.count)
        }
    }

    private func fill(_ t: String, selectingFrom: Int) {
        filledIn = t
        text = t
        let start = t.index(t.startIndex, offsetBy: min(selectingFrom, t.count))
        selection = TextSelection(range: start..<t.endIndex)
    }

    /// The page (or site) filled in, with its own scheme, or what was typed.
    private var destination: String {
        AddressCompletion.url(for: text, in: suggestions?.entries.map(\.url) ?? []) ?? text
    }

    private func go(_ url: String) {
        guard !url.trimmingCharacters(in: .whitespaces).isEmpty else { return }
        model.navigate(paneID, "load", url: url)
        dismiss()
    }
}
