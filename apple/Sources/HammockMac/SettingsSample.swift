import Foundation
import HammockKit

/// Dev aid: HMK_DEBUG_SETTINGS_SAMPLE=1 shows Sharing, Your Devices, Remote
/// Access and Activity with made-up people, computers, phones, networks and
/// events (test data only), on a model of their own, for snapshots
/// (DebugSnapshot) and release-note pictures. nil without it.
@MainActor
struct SettingsSample {
    static let shared: SettingsSample? = ProcessInfo.processInfo.environment["HMK_DEBUG_SETTINGS_SAMPLE"] == "1" ? SettingsSample() : nil

    let model: AppModel
    let devices: Hammock_V1_Devices
    let events: [Hammock_V1_AuditEvent]

    private init() {
        let now = Int64(Date().timeIntervalSince1970 * 1000)
        let minute: Int64 = 60_000
        let day = 24 * 60 * minute
        let m = AppModel(socketPath: "/nonexistent", clientKind: "debug")
        m.debugSetUserID("us_3f2a9c4181d04e7b")
        m.debugApply(.with {
            $0.full = true
            $0.people = [
                .with { $0.userID = "us_3f2a9c4181d04e7b"; $0.name = "Sam"; $0.deviceName = "Studio"; $0.me = true },
                .with { $0.userID = "us_robin"; $0.name = "Robin"; $0.deviceName = "Robin's MacBook" },
                .with { $0.userID = "us_jo"; $0.name = "Jo"; $0.deviceName = "Jo's Mac mini" },
            ]
            $0.computers = .with {
                $0.list = [
                    .with { $0.userID = "us_3f2a9c4181d04e7b"; $0.name = "Studio"; $0.model = "Mac Studio"; $0.kind = "studio"; $0.os = "macos"
                        $0.thisComputer = true; $0.online = true; $0.fingerprint = "3F2A 9C41" },
                    .with { $0.userID = "us_laptop"; $0.name = "MacBook"; $0.model = "MacBook Pro"; $0.kind = "laptop"; $0.os = "macos"
                        $0.online = true; $0.fingerprint = "81D0 4E7B"; $0.linkedUnixMs = now - 40 * day; $0.tint = "#7C3AED" },
                    .with { $0.userID = "us_server"; $0.name = "Server"; $0.model = "Linux"; $0.kind = "server"; $0.os = "linux"
                        $0.lastSeenUnixMs = now - 3 * 60 * minute; $0.fingerprint = "C55E 0A92"; $0.linkedUnixMs = now - 12 * day; $0.tint = "#15803D" },
                ]
            }
            $0.groups = [
                .with { $0.id = "gp_web"; $0.name = "Web"; $0.inviteActive = true
                    $0.members = [.with { $0.userID = "us_3f2a9c4181d04e7b"; $0.role = .host; $0.online = true },
                                  .with { $0.userID = "us_robin"; $0.role = .driver; $0.online = true },
                                  .with { $0.userID = "us_jo"; $0.role = .viewer }] },
                .with { $0.id = "gp_docs"; $0.name = "Docs"
                    $0.members = [.with { $0.userID = "us_3f2a9c4181d04e7b"; $0.role = .host; $0.online = true },
                                  .with { $0.userID = "us_jo"; $0.role = .viewer }] },
                .with { $0.id = "gp_api"; $0.name = "API" },
            ]
        })
        model = m
        devices = .with {
            $0.remoteEnabled = true
            $0.devices = [
                .with { $0.id = "dv_1"; $0.name = "Sam's iPhone"; $0.platform = "ios"; $0.lastSeenUnixMs = now - 5 * minute },
                .with { $0.id = "dv_2"; $0.name = "Pixel"; $0.platform = "android"; $0.lastSeenUnixMs = now - 2 * day },
            ]
            $0.networks = [
                .with { $0.id = "tailscale"; $0.label = "Tailscale"; $0.kind = "tailscale"; $0.addresses = ["100.64.0.2"]; $0.enabled = true; $0.connected = true },
                .with { $0.id = "192.168.1.0/24"; $0.label = "Wi-Fi"; $0.kind = "lan"; $0.addresses = ["192.168.1.20"]; $0.enabled = true; $0.connected = true },
                .with { $0.id = "10.8.0.0/24"; $0.label = "utun4"; $0.kind = "vpn"; $0.addresses = ["10.8.0.3"]; $0.connected = true },
            ]
            $0.extraAddresses = ["studio.example.com"]
        }
        func event(_ minutesAgo: Int64, _ who: String, _ summary: String, _ kind: String, count: Int32 = 1) -> Hammock_V1_AuditEvent {
            .with { $0.timeUnixMs = now - minutesAgo * minute; $0.firstUnixMs = $0.timeUnixMs - Int64(count - 1) * minute
                $0.who = who; $0.summary = summary; $0.kind = kind; $0.count = count }
        }
        events = [
            event(2, "Claude in Web ▸ api", "typed in Web ▸ api ▸ pane 2", "agent", count: 6),
            event(9, "Sam's iPhone", "answered a question in Web ▸ api", "device"),
            event(14, "Robin", "opened a tab in Web", "guest"),
            event(21, "MacBook", "used your SSH key ED25519 SHA256:k3Yd… for git on MacBook", "computer"),
            event(33, "Claude in Docs ▸ notes", "asked for permission: type in Web ▸ server", "agent"),
            event(34, "You", "allowed: type in Web ▸ server", "you"),
            event(58, "A device calling itself “Phone”", "tried to pair with a wrong or expired code", "security"),
            event(70, "You", "let Robin join Web", "you"),
            event(95, "hmk (command line)", "started Codex in ~/Developer/app", "program"),
        ]
    }
}
