import Foundation

extension AppModel {
    /// The iPhones and iPads paired with the Mac (real devices, for Device
    /// panes), as the daemon lists them: a JSON array of {udid, name, model,
    /// os, connected, connection ("USB", "Wi-Fi"), pane_id, used_by, until}.
    public func realDevicesJSON() async -> Data? {
        guard let r = await run({ $0.simulatorCall = .with { $0.op = "device_list" } }) else { return nil }
        return Data(r.simulatorResult.json.utf8)
    }
}
