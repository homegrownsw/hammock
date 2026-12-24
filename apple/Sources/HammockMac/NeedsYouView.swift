import HammockKit
import SwiftUI

/// Shown in the sidebar as "Finished" (agents done, wanting nothing); off
/// in Settings ▸ Appearance.
enum FinishedPrefs {
    static let pref = Pref("sidebar-finished", defaults: "showFinished", true)
}

/// Collapsed Groups also show their tabs with an active agent: working,
/// waiting on you, failed, or finished and not yet looked at. Off by
/// default; in Settings ▸ Appearance and the command palette.
enum CollapsedAgentsPrefs {
    static let pref = Pref("collapsed-group-agents", defaults: "collapsedShowsAgents", false)
}

/// The attention queue, pinned to the bottom of the sidebar so the Groups
/// list above never shifts: Needs You (questions, permission prompts, join
/// requests, errors) and, below it, Finished (agents done, wanting nothing).
struct NeedsYouView: View {
    let model: AppModel
    private var showFinished: Bool { Prefs.shared.bool(FinishedPrefs.pref) }
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var needs: [AttentionItem] { Self.attention(model).filter { $0.state != .idle } }
    private var finished: [AttentionItem] { Self.finished(model) }
    private var grants: [GrantRequest] { Self.grants(model) }

    /// The agents it lists: all of them, or, with Focus muting the other
    /// Groups, the focused one's.
    static func attention(_ model: AppModel) -> [AttentionItem] {
        model.focusMutes ? model.attention.filter { !model.outsideFocus(paneID: $0.paneID) } : model.attention
    }

    /// The finished ones, while they're shown.
    static func finished(_ model: AppModel) -> [AttentionItem] {
        Prefs.shared.bool(FinishedPrefs.pref) ? attention(model).filter { $0.state == .idle } : []
    }

    /// Permission requests, the same way.
    static func grants(_ model: AppModel) -> [GrantRequest] {
        model.focusMutes ? model.grants.filter { !model.outsideFocus(paneID: $0.requesterPaneID) } : model.grants
    }

    /// Whether there's anything to show.
    static func shows(_ model: AppModel, finished: Bool) -> Bool {
        !grants(model).isEmpty || !model.joinRequests.isEmpty || !Self.incomingLinks(model).isEmpty
            || attention(model).contains { $0.state != .idle || finished }
    }

    /// What the queue shows, sorted (a card only moving to the top doesn't
    /// count), for the bar's animation: a card arriving or leaving animates
    /// whichever update brought it.
    static func animationKey(_ model: AppModel, finished: Bool) -> [String] {
        let shown = attention(model).filter { $0.state != .idle || finished }
        return (Self.incomingLinks(model).map(\.id) + model.joinRequests.map(\.id) + grants(model).map(\.id)
            + shown.map { $0.id + ($0.state == .idle ? "+done" : "") }).sorted()
    }

    private var needsCount: Int {
        needs.count + grants.count + model.joinRequests.count + Self.incomingLinks(model).count
    }

    // Always here, with both lists of cards in place even when empty: a card
    // only plays its own exit while its ForEach stays (a view taken away
    // takes its cards with it, without theirs). The headings come and go.
    var body: some View {
        let shows = Self.shows(model, finished: showFinished)
        VStack(alignment: .leading, spacing: 0) {
            if shows {
                Divider().padding(.bottom, 10)
            }
            if needsCount > 0 {
                heading("Needs You", count: needsCount, tint: .orange)
                    .padding(.bottom, 6)
                    .transition(.opacity)
            }
            FittedCards(ids: Self.incomingLinks(model).map(\.id) + model.joinRequests.map(\.id) + grants.map(\.id) + needs.map(\.id),
                        maxHeight: 220) {
                ForEach(Self.incomingLinks(model), id: \.id) { req in
                    LinkRequestCard(model: model, request: req).cardFrame(req.id)
                }
                ForEach(model.joinRequests, id: \.id) { req in
                    JoinCard(model: model, request: req).cardFrame(req.id)
                }
                ForEach(grants) { grant in
                    GrantCard(model: model, grant: grant).cardFrame(grant.id)
                }
                ForEach(needs) { item in
                    AttentionCard(model: model, item: item).cardFrame(item.id)
                }
            }
            if !finished.isEmpty {
                HStack {
                    heading("Finished", count: finished.count, tint: .secondary)
                    Spacer()
                    Button("Clear") { clearFinished() }
                        .buttonStyle(.borderless)
                        .font(.caption)
                        .padding(.trailing, 8)
                        .help("Dismiss the finished agents")
                }
                .padding(.top, needsCount > 0 ? 12 : 0)
                .padding(.bottom, 6)
                .transition(.opacity)
            }
            FittedCards(ids: finished.map(\.id), maxHeight: 160) {
                ForEach(finished) { item in
                    AttentionCard(model: model, item: item).cardFrame(item.id)
                }
            }
        }
        .padding(.horizontal, 8)
        .padding(.top, shows ? 4 : 0)
    }

    /// Clear: the finished cards leave one after another, top first, rather
    /// than all at once (after the sixth, the rest together). Each only if it's
    /// still finished by then: a pane's item keeps its id, and may be asking
    /// something new.
    private func clearFinished() {
        let step = reduceMotion ? 0 : 0.05
        for (i, item) in finished.enumerated() {
            let id = item.id
            DispatchQueue.main.asyncAfter(deadline: .now() + Double(min(i, 5)) * step) {
                if model.attention.contains(where: { $0.id == id && $0.state == .idle }) { model.clearAttention(id) }
            }
        }
    }

    /// Other computers asking to link with this one (their code showing).
    static func incomingLinks(_ model: AppModel) -> [LinkRequest] {
        model.linkRequests.filter { $0.incoming && !$0.code.isEmpty }
    }

    private func heading(_ title: String, count: Int, tint: Color) -> some View {
        HStack(spacing: 6) {
            Text(title)
                .font(.subheadline.weight(.semibold))
                .foregroundStyle(.secondary)
            Text("\(count)")
                .contentTransition(.numericText(value: Double(count)))
                .font(.caption2.weight(.bold))
                .foregroundStyle(.white)
                .padding(.horizontal, 5)
                .frame(minWidth: 16, minHeight: 16)
                .background(tint, in: Capsule())
        }
        .padding(.horizontal, 8)
    }
}

struct AttentionCard: View {
    let model: AppModel
    let item: AttentionItem
    @State private var exit = CardExit.fade
    @State private var hovered = false

    /// Any card but one asking for input can be dismissed on its own (✕, or
    /// right-click ▸ Dismiss); finished ones with Clear too.
    private var dismissible: Bool { item.state != .needsInput }
    /// A finished agent's changes can be reviewed: its tab's in a repository.
    private var reviewable: Bool {
        guard item.state == .idle, HammockTool.diff.on, let pane, model.group(ofPane: pane.id)?.canDrive != false else { return false }
        return model.tab(of: pane)?.hasGit == true
    }

    private var pane: Pane? { model.panes[item.paneID] }
    /// The schedule this is a run of.
    private var schedule: Schedule? { pane.flatMap { model.schedule(for: $0) } }
    private var tabName: String { pane.flatMap { model.tab(of: $0) }.map { model.title(of: $0) } ?? (item.paneID.isEmpty ? "Hammock" : "Pane") }
    private var groupName: String? { model.group(ofPane: item.paneID).map { model.title(of: $0) } }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                StatusIcon(state: item.state, size: 16)
                VStack(alignment: .leading, spacing: 1) {
                    HStack(spacing: 5) {
                        Text(tabName).fontWeight(.semibold).lineLimit(1)
                        // On another of your computers: its badge.
                        if let c = model.group(ofPane: item.paneID).flatMap({ model.computer(of: $0) }) {
                            ComputerBadge(c, size: 12)
                        }
                    }
                    if let s = schedule {
                        Label("Automation · \(s.name)", systemImage: "clock")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                    Text(subtitle)
                        .font(.callout)
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                }
                // Two Groups' tabs can share a name.
                .help(groupName.map { "\($0) ▸ \(tabName)" } ?? "")
                Spacer(minLength: 4)
                // One that can be dismissed, under the pointer: ✕ to dismiss it, in its time's place.
                ElapsedText(sinceUnixMs: item.createdUnixMs)
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .opacity(dismissible && hovered ? 0 : 1)
                    .overlay(alignment: .trailing) {
                        if dismissible, hovered {
                            Button { dismiss() } label: {
                                Image(systemName: "xmark.circle.fill")
                                    .font(.system(size: 14))
                                    .foregroundStyle(.secondary)
                                    .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .tooltip("Dismiss", label: "Dismiss")
                        }
                    }
            }
            if let preview = item.promptPreview {
                PromptPreviewView(preview)
            }
            if item.state == .needsInput, item.question {
                HStack(spacing: 6) {
                    Spacer()
                    Button("Answer…") { model.reveal(paneID: item.paneID) }
                        .buttonStyle(.borderedProminent)
                }
                .controlSize(.small)
            } else if item.state == .needsInput {
                HStack(spacing: 6) {
                    Spacer()
                    Button("Deny") { respond(allow: false) }
                    if item.allowsFromCard {
                        Button("Reply…") { model.reveal(paneID: item.paneID) }
                    }
                    if !item.allowsFromCard {
                        // More than the card shows: see all of it in the pane first.
                        Button("Review…") { model.reveal(paneID: item.paneID) }
                            .buttonStyle(.borderedProminent)
                            .help("Open the pane to see the whole request")
                    } else if let s = schedule, s.kind == "claude" {
                        // A scheduled Claude run: allow it in every run from now on.
                        Menu("Allow") {
                            Button("Allow Once") { respond(allow: true) }
                            Button("Always Allow for This Automation") { respond(.allowSchedule) }
                        } primaryAction: {
                            respond(allow: true)
                        }
                        .menuStyle(.button)
                        .buttonStyle(.borderedProminent)
                        .fixedSize()
                        .help("Allow, or always allow this tool in “\(s.name)”’s runs")
                    } else {
                        Button("Allow") { respond(allow: true) }
                            .buttonStyle(.borderedProminent)
                    }
                }
                .controlSize(.small)
            }
        }
        .padding(10)
        .background(.background, in: RoundedRectangle(cornerRadius: 11))
        // Under the pointer: a shade darker, as a button would be.
        .overlay {
            RoundedRectangle(cornerRadius: 11)
                .fill(Color.primary.opacity(hovered ? 0.05 : 0))
                .allowsHitTesting(false)
        }
        .shadow(color: .black.opacity(hovered ? 0.1 : 0.06), radius: hovered ? 2.5 : 1.5, y: 1)
        .contentShape(Rectangle())
        .onHover { h in withAnimation(.easeOut(duration: 0.12)) { hovered = h } }
        .onTapGesture { open() }
        .contextMenu {
            Button(item.state == .needsInput ? "Show" : "Show Pane") { open() }
            if reviewable {
                Button("Review Changes") { DiffUI.review(model, pane: item.paneID) }
            }
            if dismissible {
                Button("Dismiss") { dismiss() }
            }
            UnreadMenuItems(model: model, paneID: item.paneID)
        }
        // VoiceOver: one button that opens the pane, its own buttons (Allow,
        // Deny, Answer…) still inside it, and its menu's Review and Dismiss.
        .accessibilityElement(children: .contain)
        .accessibilityLabel([tabName, groupName, schedule.map { "Automation, \($0.name)" }, subtitle].compactMap { $0 }.joined(separator: ", "))
        .accessibilityAddTraits(.isButton)
        .accessibilityAction { open() }
        .accessibilityActions {
            if reviewable { Button("Review Changes") { DiffUI.review(model, pane: item.paneID) } }
            if dismissible { Button("Dismiss") { dismiss() } }
            if model.canRemind(item.paneID) {
                ForEach(RemindTime.options()) { t in
                    Button("Remind Me \(t.title)") { UnreadMenuItems.remind(model, item.paneID, t.id) }
                }
            }
        }
        .cardMotion(exit, cornerRadius: 11)
    }

    private func open() {
        model.reveal(paneID: item.paneID)
        if item.state != .needsInput { model.clearAttention(item.id) }
    }

    private func dismiss() { model.clearAttention(item.id) }

    private var subtitle: String {
        let who = pane.map { $0.displayName.capitalized } ?? "Agent"
        switch item.state {
        case .needsInput where item.question: return "\(who) asks: " + item.summary
        case .needsInput: return item.summary.isEmpty ? "\(who) is waiting for you" : item.summary
        case .idle: return "\(who) finished" + (item.summary.isEmpty ? "" : " · \(item.summary)")
        case .errored:
            let error = "\(who) \(item.summary.isEmpty ? "errored" : item.summary)"
            // Stopped at its usage limit: when it carries on by itself.
            return pane?.limitResumeLabel().map { "\(error) · \($0)" } ?? error
        default: return item.summary
        }
    }

    /// Answers a permission prompt, if the pane still shows it.
    private func respond(allow: Bool) { respond(allow ? .allow : .deny) }

    private func respond(_ decision: Hammock_V1_AgentAnswer.Decision) {
        CardExit.leave(decision == .deny ? .denied : .allowed, $exit) { model.decide(item, decision) }
    }
}

/// An agent asking to act outside its default scope (via MCP), or hmk
/// asking to do something only you may (from a shell or a terminal: allowed
/// once, and saying where it came from).
struct GrantCard: View {
    let model: AppModel
    let grant: GrantRequest
    @State private var exit = CardExit.fade
    @State private var hovered = false
    @State private var showDetails = false

    /// The pane that asked (an agent's, or the shell hmk ran in), if it's here.
    private var pane: Pane? { model.panes[grant.requesterPaneID] }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .top, spacing: 8) {
                Image(systemName: "hand.raised.circle.fill")
                    .symbolRenderingMode(.palette)
                    .foregroundStyle(.white, .orange)
                    .font(.system(size: 16))
                    .accessibilityLabel("Permission request")
                VStack(alignment: .leading, spacing: 3) {
                    // Hammock's words, then the agent's own, marked as such.
                    Text(grant.titleText).fontWeight(.semibold)
                        .lineLimit(grant.showsWholeHeadline ? nil : 4) // what only you may do: all of it
                    if let summary = grant.detailsSummary {
                        // The rest (its tools, its prompt, the agent's note) in Details, and in the pane that asked.
                        Text(summary)
                            .font(.callout)
                            .foregroundStyle(.secondary)
                            .lineLimit(2)
                        Button("Details") { showDetails = true }
                            .buttonStyle(.plain)
                            .foregroundStyle(.tint)
                            .font(.callout)
                            .popover(isPresented: $showDetails, arrowEdge: .trailing) {
                                ScrollView {
                                    VStack(alignment: .leading, spacing: 12) {
                                        Text(grant.titleText).font(.headline).fixedSize(horizontal: false, vertical: true)
                                        GrantDetailsView(grant.details)
                                        if let note = grant.agentNote {
                                            Text("The agent says: “\(note)”").foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                                        }
                                    }
                                    .padding(16)
                                }
                                .frame(width: 440)
                                .frame(maxHeight: 560)
                                .fixedSize(horizontal: false, vertical: true)
                            }
                    }
                    if let origin = grant.originText {
                        Text(origin)
                            .font(.callout)
                            .foregroundStyle(.secondary)
                            .lineLimit(3)
                    }
                    if !grant.hasDetails, let note = grant.agentNote {
                        Text("The agent says: “\(note)”")
                            .font(.callout)
                            .foregroundStyle(.secondary)
                            .lineLimit(3)
                    }
                }
            }
            if grant.timedChoices.isEmpty {
                HStack(spacing: 6) {
                    Spacer()
                    deny
                    if grant.canAllowAlways {
                        Button("Always in Group") { CardExit.leave(.allowed, $exit) { model.respond(to: grant, .allowGroup) } }
                    }
                    Button("Allow Once") { CardExit.leave(.allowed, $exit) { model.respond(to: grant, .allowOnce) } }
                        .buttonStyle(.borderedProminent)
                }
                .controlSize(.small)
            } else {
                // A timed grant (an agent asking to use a real device): one
                // Allow per length, the shortest the prominent one. As much
                // of the wording as fits in the sidebar, never cut short.
                ViewThatFits(in: .horizontal) {
                    timedRow(label: true, short: false)
                    timedRow(label: false, short: false)
                    timedRow(label: false, short: true)
                }
                .controlSize(.small)
            }
        }
        .padding(10)
        .background(.background, in: RoundedRectangle(cornerRadius: 11))
        // From a pane: a shade darker under the pointer, as a button would be.
        .overlay {
            RoundedRectangle(cornerRadius: 11)
                .fill(Color.primary.opacity(hovered ? 0.05 : 0))
                .allowsHitTesting(false)
        }
        .shadow(color: .black.opacity(hovered ? 0.1 : 0.06), radius: hovered ? 2.5 : 1.5, y: 1)
        .contentShape(Rectangle())
        .onHover { h in withAnimation(.easeOut(duration: 0.12)) { hovered = h && pane != nil } }
        .onTapGesture { open() }
        .contextMenu {
            if pane != nil { Button("Show") { open() } }
        }
        .accessibilityElement(children: .contain)
        .accessibilityAction { open() }
        .cardMotion(exit, cornerRadius: 11)
    }

    /// The pane that asked, which shows the whole request: in place of the
    /// agent view's message box, or over the bottom of its terminal.
    private func open() {
        guard let pane else { return }
        model.reveal(paneID: pane.id)
    }

    private var deny: some View {
        Button("Deny") { CardExit.leave(.denied, $exit) { model.respond(to: grant, .deny) } }.fixedSize()
    }

    /// Deny, then an Allow per length: with "Allow for" before them, and
    /// their labels whole ("15 min") or short ("15m").
    private func timedRow(label: Bool, short: Bool) -> some View {
        HStack(spacing: 6) {
            Spacer(minLength: 0)
            deny
            if label { Text("Allow for").foregroundStyle(.secondary).fixedSize() }
            ForEach(Array(grant.timedChoices.enumerated()), id: \.element.minutes) { i, c in
                let b = Button(short ? Hammock_V1_GrantRequest.shortLengthLabel(c.minutes) : c.label) {
                    CardExit.leave(.allowed, $exit) { model.respond(to: grant, .allowOnce, minutes: c.minutes) }
                }
                .fixedSize()
                .tooltip("Allow it to use the device for \(c.label)")
                if i == 0 { b.buttonStyle(.borderedProminent) } else { b }
            }
        }
    }
}

/// Someone asking to join a Group you share.
struct JoinCard: View {
    let model: AppModel
    let request: JoinRequest
    @State private var exit = CardExit.fade

    var body: some View {
        let who = model.people[request.userID]
        let group = model.groups.first { $0.id == request.groupID }
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                if let who { AvatarView(person: who, size: 24) }
                VStack(alignment: .leading, spacing: 1) {
                    Text("\(who?.name ?? "Someone") wants to join").font(.callout.weight(.semibold))
                    Text([group.map { model.title(of: $0) }, who?.deviceName].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · "))
                        .font(.caption).foregroundStyle(.secondary)
                    if !request.keyFingerprint.isEmpty {
                        Text("Key \(request.keyFingerprint)")
                            .font(.caption.monospaced()).foregroundStyle(.secondary)
                            .textSelection(.enabled)
                            .help("They can read theirs in Hammock’s Settings ▸ Sharing")
                    }
                }
            }
            if let warning = request.keyWarning(name: who?.name) {
                Label(warning, systemImage: "exclamationmark.triangle.fill")
                    .font(.caption).foregroundStyle(.orange)
            }
            HStack {
                Button("Decline") { CardExit.leave(.denied, $exit) { model.respond(to: request, role: nil) } }
                Spacer()
                Button("Let View") { CardExit.leave(.allowed, $exit) { model.respond(to: request, role: .viewer) } }
                Button("Let Drive") { CardExit.leave(.allowed, $exit) { model.respond(to: request, role: .driver) } }
                    .buttonStyle(.borderedProminent)
                    .help(Role.driverMeans)
            }
            .controlSize(.small)
        }
        .padding(10)
        .background(.background.opacity(0.6), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        .cardMotion(exit, cornerRadius: 10, style: .continuous)
    }
}

/// How a card in the queue leaves it. Answered yes, it slides off to the
/// right, tinted green as it goes; answered no, off to the left. Anything
/// else (cleared, replied to, answered in the pane or on another device)
/// fades, shrinking a little. Under Reduce Motion they all just fade.
enum CardExit {
    case fade, allowed, denied

    /// Marks the card as leaving this way, then answers a moment later, so
    /// the card has drawn its tint before the answer takes it away: grants,
    /// joins and links leave the model in the same update as their answer,
    /// and the daemon's clearing an attention item can come back within the
    /// frame. Once only: a second click, while it's going, answers nothing.
    @MainActor static func leave(_ exit: CardExit, _ state: Binding<CardExit>, then answer: @escaping @MainActor () -> Void) {
        guard state.wrappedValue == .fade else { return }
        withAnimation(.easeOut(duration: 0.1)) { state.wrappedValue = exit }
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.12) { answer() }
    }

    func transition(reduceMotion: Bool) -> AnyTransition {
        // Arriving: down into place from just above, growing a touch.
        let insertion: AnyTransition = reduceMotion ? .opacity
            : .offset(y: -8).combined(with: .scale(scale: 0.96, anchor: .top)).combined(with: .opacity)
        let removal: AnyTransition
        switch (self, reduceMotion) {
        case (_, true): removal = .opacity
        case (.allowed, _): removal = .offset(x: 48).combined(with: .opacity)
        case (.denied, _): removal = .offset(x: -48).combined(with: .opacity)
        case (.fade, _): removal = .scale(scale: 0.95).combined(with: .opacity)
        }
        return .asymmetric(insertion: insertion, removal: removal)
    }
}

private struct CardMotion: ViewModifier {
    let exit: CardExit
    let cornerRadius: CGFloat
    let style: RoundedCornerStyle
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func body(content: Content) -> some View {
        content
            .overlay {
                if exit == .allowed {
                    RoundedRectangle(cornerRadius: cornerRadius, style: style)
                        .fill(StatusPalette.green.opacity(0.12))
                        .strokeBorder(StatusPalette.green.opacity(0.55))
                        .allowsHitTesting(false)
                }
            }
            .transition(exit.transition(reduceMotion: reduceMotion))
    }
}

extension View {
    /// A Needs You card's arrival and exit (CardExit); the corners its
    /// background has, for the tint.
    func cardMotion(_ exit: CardExit, cornerRadius: CGFloat, style: RoundedCornerStyle = .circular) -> some View {
        modifier(CardMotion(exit: exit, cornerRadius: cornerRadius, style: style))
    }
}

/// Needs You's (or Finished's) cards: as tall as they are up to maxHeight,
/// then scrolling. When they overflow, the list stops at the last card that
/// fits whole, so none is cut off at rest, and "+N more" under it counts the
/// cards below its bottom edge; clicking it scrolls the first of them to the
/// top. No height at all when empty.
struct FittedCards<Content: View>: View {
    /// The cards' ids, in order: each card reports its frame (`cardFrame`).
    let ids: [String]
    let maxHeight: CGFloat
    @ViewBuilder let content: Content
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    /// Each card's frame in the list's content, and how far it's scrolled.
    @State private var frames: [String: CGRect] = [:]
    @State private var offset: CGFloat = 0
    @State private var space = UUID()

    private var bottoms: [(id: String, maxY: CGFloat)] { ids.compactMap { id in frames[id].map { (id, $0.maxY) } } }

    /// Overflowing, the bottom of the last card that fits whole (the cap
    /// itself when not even the first does); else the cap, as tall as the
    /// cards are.
    private var height: CGFloat {
        guard let last = bottoms.last, last.maxY > maxHeight else { return maxHeight }
        return bottoms.last { $0.maxY <= maxHeight + 0.5 }?.maxY ?? maxHeight
    }

    /// The cards below the list's bottom edge, the first of them partly.
    private var below: [String] {
        let edge = offset + min(height, bottoms.last?.maxY ?? 0) + 0.5
        return bottoms.filter { $0.maxY > edge }.map(\.id)
    }

    var body: some View {
        ScrollViewReader { proxy in
            VStack(spacing: 0) {
                ScrollView {
                    VStack(spacing: 6) { content }
                        .coordinateSpace(.named(space))
                        .onPreferenceChange(CardFrames.self) { frames = $0 }
                        .onGeometryChange(for: CGFloat.self) { -$0.frame(in: .named("scroll" + space.uuidString)).minY } action: { offset = $0 }
                }
                .coordinateSpace(.named("scroll" + space.uuidString))
                .frame(maxHeight: height)
                .fixedSize(horizontal: false, vertical: true)
                .environment(\.cardSpace, space)
                if let first = below.first {
                    Button {
                        withAnimation(reduceMotion ? nil : .snappy(duration: 0.25)) { proxy.scrollTo(first, anchor: .top) }
                    } label: {
                        Text("+\(below.count) more")
                            .font(.callout)
                            .foregroundStyle(.secondary)
                            .frame(maxWidth: .infinity)
                            .padding(.top, 6)
                            .padding(.bottom, 2)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .help("Scroll to the cards below")
                    .transition(.opacity)
                }
            }
        }
    }
}

private struct CardFrames: PreferenceKey {
    static let defaultValue: [String: CGRect] = [:]
    static func reduce(value: inout [String: CGRect], nextValue: () -> [String: CGRect]) {
        value.merge(nextValue()) { $1 }
    }
}

private struct CardSpaceKey: EnvironmentKey {
    static let defaultValue = UUID()
}

extension EnvironmentValues {
    /// The FittedCards list a card is in, which it measures itself against.
    fileprivate var cardSpace: UUID {
        get { self[CardSpaceKey.self] }
        set { self[CardSpaceKey.self] = newValue }
    }
}

private struct CardFrame: ViewModifier {
    let id: String
    @Environment(\.cardSpace) private var space

    func body(content: Content) -> some View {
        content
            .id(id)
            .background(GeometryReader { g in
                Color.clear.preference(key: CardFrames.self, value: [id: g.frame(in: .named(space))])
            })
    }
}

extension View {
    /// A FittedCards card: its frame, for the list's height and "+N more",
    /// and its id, to scroll to.
    func cardFrame(_ id: String) -> some View { modifier(CardFrame(id: id)) }
}
