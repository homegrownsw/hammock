import HammockKit
import SwiftUI

/// Focus on a Group (GroupFocus.swift): its banner at the top of the
/// sidebar, or the tab strip's pill with Horizontal Tabs, and the switch
/// for muting the other Groups meanwhile.
enum FocusPrefs {
    /// While focused, the other Groups don't notify, count on the Dock or
    /// show in Needs You.
    static let mutes = Pref("focus-mutes-other-groups", defaults: "focus.mutesOthers", false)
}

extension AppModel {
    /// Whether Focus is on and silences the other Groups (FocusPrefs.mutes).
    @MainActor var focusMutes: Bool { focusedGroup != nil && Prefs.shared.bool(FocusPrefs.mutes) }

    /// Whether something about this pane is silenced by Focus.
    @MainActor func mutedByFocus(paneID: String) -> Bool { focusMutes && outsideFocus(paneID: paneID) }

    /// Whether something about this tab is silenced by Focus.
    @MainActor func mutedByFocus(tabID: String) -> Bool { focusMutes && outsideFocus(tabID: tabID) }
}

/// How Focus comes and goes: the other Groups leave and the focused one's
/// tabs move out to the edge together.
@MainActor
enum FocusMotion {
    static func animation(_ reduceMotion: Bool) -> Animation? { reduceMotion ? nil : .snappy(duration: 0.32) }

    /// Focus on a Group or off (nil), animated.
    static func set(_ model: AppModel, _ groupID: String?) {
        withAnimation(animation(NSWorkspace.shared.accessibilityDisplayShouldReduceMotion)) { model.setFocus(groupID) }
    }

    static func toggle(_ model: AppModel) {
        set(model, model.focusedGroup == nil ? model.currentGroup?.id : nil)
    }
}

/// A Group's menu's Focus on Group, or Turn Off Focus on the focused one.
struct FocusButton: View {
    let model: AppModel
    let group: WorkspaceGroup

    var body: some View {
        if model.focusedGroupID == group.id {
            Button("Turn Off Focus") { FocusMotion.set(model, nil) }
                .keyboardShortcut(Keys.focusGroup)
        } else {
            Button("Focus on Group") { FocusMotion.set(model, group.id) }
                .keyboardShortcut(model.currentGroup?.id == group.id ? Keys.focusGroup : nil)
        }
    }
}

/// The top of the sidebar while focused, in place of the Group's header:
/// which Group, and the way out.
struct FocusBanner: View {
    let model: AppModel
    let group: WorkspaceGroup
    @Environment(\.sidebarCompact) private var compact

    var body: some View {
        HStack(spacing: 8) {
            if AppConfig.shared.groupIcons {
                GroupIconView(model: model, group: group, size: compact ? 19 : 21)
                    .frame(width: compact ? 20 : 22)
            }
            VStack(alignment: .leading, spacing: 0) {
                Text("Focused on")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                Text(model.title(of: group))
                    .font(.system(size: compact ? 14 : 15, weight: .semibold))
                    .lineLimit(1)
            }
            Spacer(minLength: 4)
            Button("Turn Off") { FocusMotion.set(model, nil) }
                .controlSize(.small)
                .buttonStyle(.bordered)
                .buttonBorderShape(.capsule)
                .help(Keys.hint("Turn off Focus and show every Group", "focus_group"))
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 8)
        .background(Color.themeAccent.opacity(0.12), in: RoundedRectangle(cornerRadius: 10))
        .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Color.themeAccent.opacity(0.3), lineWidth: 1))
        .padding(.horizontal, 10)
        .padding(.top, 4)
        .padding(.bottom, 6)
        .contextMenu {
            FocusButton(model: model, group: group)
        }
        .accessibilityElement(children: .combine)
    }
}

/// Horizontal Tabs, focused: the start of the tab strip (the sidebar's
/// hidden), naming the Group, with the way out.
struct FocusPill: View {
    let model: AppModel
    let group: WorkspaceGroup
    @State private var hovered = false

    var body: some View {
        HStack(spacing: 6) {
            if AppConfig.shared.groupIcons {
                GroupIconView(model: model, group: group, size: 15)
            }
            Text(model.title(of: group))
                .font(.system(size: 12, weight: .semibold))
                .lineLimit(1)
            Button {
                FocusMotion.set(model, nil)
            } label: {
                Image(systemName: "xmark")
                    .font(.system(size: 9, weight: .bold))
                    .frame(width: 16, height: 16)
                    .background(Color.primary.opacity(hovered ? 0.12 : 0.06), in: Circle())
            }
            .buttonStyle(.plain)
            .onHover { hovered = $0 }
            .help(Keys.hint("Turn off Focus", "focus_group"))
            .accessibilityLabel("Turn Off Focus")
        }
        .padding(.leading, 8)
        .padding(.trailing, 4)
        .frame(height: 24)
        .background(Color.themeAccent.opacity(0.14), in: Capsule())
        .overlay(Capsule().strokeBorder(Color.themeAccent.opacity(0.35), lineWidth: 1))
        .help("Focused on \(model.title(of: group))")
        .contextMenu {
            FocusButton(model: model, group: group)
        }
    }
}

/// The sidebar's list with Focus's banner stacked above it (none: just the
/// list), so the list's scrolling starts at the banner's edge.
struct FocusBannerAbove: ViewModifier {
    let model: AppModel
    let group: WorkspaceGroup?

    func body(content: Content) -> some View {
        VStack(spacing: 0) {
            if let group {
                FocusBanner(model: model, group: group)
                    .transition(.move(edge: .top).combined(with: .opacity))
            }
            content
        }
    }
}
