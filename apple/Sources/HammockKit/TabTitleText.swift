import SwiftUI

/// A tab's title that types itself in when Hammock names the tab on its own
/// (`autoName`: an agent's session title, a branch): each letter fades in,
/// left to right, out of a slight blur. Only a change seen while it's on
/// screen animates, so launching, scrolling a row into view or switching tabs
/// doesn't; nor does a name someone gave the tab.
public struct TabTitleText: View {
    let title: String
    let tabID: String
    let autoName: String
    @State private var runs = 0
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    public init(model: AppModel, tab: WorkspaceTab) {
        title = model.title(of: tab)
        tabID = tab.id
        autoName = tab.autoName
    }

    public var body: some View {
        Text(title)
            .keyframeAnimator(initialValue: 1.0, trigger: runs) { content, progress in
                content.textRenderer(TypingRenderer(progress: progress))
            } keyframes: { _ in
                MoveKeyframe(0.0)
                LinearKeyframe(1.0, duration: TypedTitle.duration(of: title))
            }
            .onChange(of: TypedTitle.Key(tabID: tabID, autoName: autoName)) { old, new in
                if TypedTitle.types(from: old, to: new, showing: title), !reduceMotion { runs += 1 }
            }
    }
}

/// When and how long a title types itself in, for the views that do it
/// (`TabTitleText`, and the Mac's window title, which types a letter at a time).
public enum TypedTitle {
    /// Which tab's automatic name: a different tab isn't a new name.
    public struct Key: Equatable {
        public let tabID: String
        public let autoName: String
        public init(tabID: String, autoName: String) { self.tabID = tabID; self.autoName = autoName }
    }

    /// Whether going from `old` to `new` is the tab being named automatically,
    /// with that name the title shown.
    public static func types(from old: Key, to new: Key, showing title: String) -> Bool {
        old.tabID == new.tabID && old.autoName != new.autoName && !new.autoName.isEmpty && title == new.autoName
    }

    /// Quick for a short name, never long for a long one.
    public static func duration(of title: String) -> Double {
        min(max(Double(title.count) * 0.04, 0.35), 1.1)
    }
}

/// Draws a Text's glyphs one by one: those before `progress` (0 to 1 along
/// the text) shown, the few at its edge fading and sharpening in.
struct TypingRenderer: TextRenderer, Animatable {
    var progress: Double

    var animatableData: Double {
        get { progress }
        set { progress = newValue }
    }

    /// How many letters the fade spans.
    private static let edge = 5.0

    func draw(layout: Text.Layout, in ctx: inout GraphicsContext) {
        guard progress < 1 else {
            for line in layout { ctx.draw(line) }
            return
        }
        var glyphs: [Text.Layout.RunSlice] = []
        for line in layout { for run in line { for slice in run { glyphs.append(slice) } } }
        let head = progress * (Double(glyphs.count) + Self.edge)
        for (i, glyph) in glyphs.enumerated() {
            let shown = min(max((head - Double(i)) / Self.edge, 0), 1)
            guard shown > 0 else { break }
            var c = ctx
            if shown < 1 {
                c.opacity = shown
                c.addFilter(.blur(radius: (1 - shown) * 3))
                c.translateBy(x: 0, y: (1 - shown) * 2)
            }
            c.draw(glyph)
        }
    }
}
