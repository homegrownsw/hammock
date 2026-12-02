import Foundation

/// The process's environment as it launched, for the HMK_DEBUG_* hooks views
/// look at as they draw: `ProcessInfo.processInfo.environment` builds a new
/// dictionary of all of it each time it's read, which a row read on every
/// redraw made one of the sidebar's biggest costs.
public enum LaunchEnvironment {
    public static let values = ProcessInfo.processInfo.environment

    public static subscript(_ key: String) -> String? { values[key] }
}
