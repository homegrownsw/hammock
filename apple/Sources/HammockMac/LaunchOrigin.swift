import AppKit

/// Who started the app: macOS as you logged in, or you (from the Dock, the
/// Finder, a link, a notification, another app).
enum LaunchOrigin {
    /// Started by the login window: a login item, or an app it reopens from
    /// before you logged out. Everything you open yourself has another
    /// launcher, or none.
    @MainActor static let atLogin: Bool = {
        if ProcessInfo.processInfo.environment["HMK_DEBUG_AT_LOGIN"] == "1" { return true }
        return launcher() == "com.apple.loginwindow"
    }()

    /// The bundle id of the app that started this one, as Launch Services has it.
    private static func launcher() -> String? {
        // Processes.h: deprecated, so kept from Swift, with nothing in its place.
        typealias CopyInfo = @convention(c) (UnsafePointer<ProcessSerialNumber>, UInt32) -> Unmanaged<CFDictionary>?
        typealias GetPID = @convention(c) (UnsafePointer<ProcessSerialNumber>, UnsafeMutablePointer<pid_t>) -> OSStatus
        func function<T>(_ name: String, _: T.Type) -> T? {
            dlsym(UnsafeMutableRawPointer(bitPattern: -2), name).map { unsafeBitCast($0, to: T.self) } // RTLD_DEFAULT
        }
        guard let copyInfo = function("ProcessInformationCopyDictionary", CopyInfo.self), let getPID = function("GetProcessPID", GetPID.self) else { return nil }
        var me = ProcessSerialNumber(highLongOfPSN: 0, lowLongOfPSN: UInt32(kCurrentProcess))
        let all: UInt32 = 0xffff_ffff // kProcessDictionaryIncludeAllInformationMask
        guard let info = copyInfo(&me, all)?.takeRetainedValue() as? [String: Any],
              let parent = (info["ParentPSN"] as? NSNumber)?.uint64Value else { return nil }
        var psn = ProcessSerialNumber(highLongOfPSN: UInt32(truncatingIfNeeded: parent >> 32), lowLongOfPSN: UInt32(truncatingIfNeeded: parent))
        var pid: pid_t = 0
        guard getPID(&psn, &pid) == noErr else { return nil }
        return NSRunningApplication(processIdentifier: pid)?.bundleIdentifier
    }
}
