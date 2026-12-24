import SwiftUI
import UIKit

/// The Home Screen icon's touch and hold: Start an Agent and Find a Session,
/// each opening the sheet its button in Sessions does, once the Mac's
/// connected. There only while a Mac's paired.
@MainActor
@Observable
final class QuickActions {
    static let shared = QuickActions()

    enum Action: String, CaseIterable {
        case startAgent = "start-agent", findSession = "find-session"

        fileprivate var item: UIApplicationShortcutItem {
            switch self {
            case .startAgent:
                UIApplicationShortcutItem(type: rawValue, localizedTitle: "Start an Agent", localizedSubtitle: nil, icon: .init(systemImageName: "plus"))
            case .findSession:
                UIApplicationShortcutItem(type: rawValue, localizedTitle: "Find a Session", localizedSubtitle: nil, icon: .init(systemImageName: "clock.arrow.circlepath"))
            }
        }
    }

    /// The one chosen, until it's been shown.
    var chosen: Action?

    /// False when it isn't one of these.
    @discardableResult
    func choose(_ item: UIApplicationShortcutItem) -> Bool {
        guard let a = Action(rawValue: item.type) else { return false }
        chosen = a
        return true
    }

    func offer(_ paired: Bool) {
        UIApplication.shared.shortcutItems = paired ? Action.allCases.map(\.item) : []
        if !paired { chosen = nil }
        #if DEBUG
        // Dev aid: HMK_DEBUG_QUICK_ACTION=start-agent|find-session is that one chosen as the app opens,
        // told to the scene's delegate as iOS does.
        if let a = ProcessInfo.processInfo.environment["HMK_DEBUG_QUICK_ACTION"].flatMap(Action.init(rawValue:)) {
            Task {
                for case let scene as UIWindowScene in UIApplication.shared.connectedScenes {
                    let delegate = scene.delegate as? any UIWindowSceneDelegate
                    delegate?.windowScene?(scene, performActionFor: a.item) { print("HMK quick action done: \($0)") }
                }
            }
        }
        #endif
    }
}

/// Hears a quick action chosen while the app's running (SwiftUI's scene
/// has no way to say so); one that launches it comes with the scene (AppDelegate).
final class SceneDelegate: NSObject, UIWindowSceneDelegate {
    /// A scene iOS kept from before comes back without being configured again.
    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
        if let item = options.shortcutItem { QuickActions.shared.choose(item) }
    }

    /// One that waited for a Mac that never answered isn't done hours later.
    func sceneDidEnterBackground(_ scene: UIScene) { QuickActions.shared.chosen = nil }

    func windowScene(_ windowScene: UIWindowScene, performActionFor shortcutItem: UIApplicationShortcutItem,
                     completionHandler: @escaping (Bool) -> Void) {
        completionHandler(QuickActions.shared.choose(shortcutItem))
    }
}
