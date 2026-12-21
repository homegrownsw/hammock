import Foundation

/// The Hammock Key: this Mac's own SSH key, in its Secure Enclave, which
/// signs only once you approve, with Touch ID on the Mac or on a phone you
/// let approve (hammockkey.go in the daemon, helpers/key on the Mac).
public typealias HammockKeyStatus = Hammock_V1_HammockKeyStatus
public typealias HammockKeyRequest = Hammock_V1_HammockKeyRequest
public typealias HammockKeyRule = Hammock_V1_HammockKeyRule
public typealias SSHSetup = Hammock_V1_SshSetupReply

public enum HammockKeyApproval {
    /// What a phone signs to approve a request, naming the key it's for
    /// (the helper checks the same bytes: approvalMessage in
    /// helpers/key/main.swift; hammockkey_test.go has the same test vector).
    public static func message(_ r: HammockKeyRequest, window: Bool, expires: Int64) -> Data {
        Data("hmk-key-approval-v2\n\(r.keyID)\n\(r.id)\n\(r.dataHash)\n\(window ? "window" : "once")\n\(r.paneID)\n\(expires)".utf8)
    }

    /// What a phone signs to approve a request and make a rule for its Group
    /// until ruleUntil (0: until you end it): the same, scope "rule", then
    /// the Group and the end ("always").
    public static func message(_ r: HammockKeyRequest, ruleUntil: Int64, expires: Int64) -> Data {
        let end = ruleUntil == 0 ? "always" : "\(ruleUntil)"
        return Data("hmk-key-approval-v2\n\(r.keyID)\n\(r.id)\n\(r.dataHash)\nrule\n\(r.paneID)\n\(expires)\n\(r.groupID)\n\(end)".utf8)
    }

    /// The lengths a rule can be made for, in hours (at most a day: the
    /// helper refuses longer), least first; 0 is until you end it.
    public static let ruleHours = [1, 8, 24]

    /// The lengths a request offers: Always too, for git's.
    public static func ruleChoices(_ r: HammockKeyRequest) -> [Int] { ruleHours + (r.ruleCanAlways ? [0] : []) }

    /// When a rule made now for so many hours ends (0: never).
    public static func ruleUntil(hours: Int, now: Date = Date()) -> Int64 {
        hours == 0 ? 0 : Int64(now.addingTimeInterval(TimeInterval(hours) * 3600).timeIntervalSince1970 * 1000)
    }

    /// "for an hour", "for 8 hours", "until you end it".
    public static func ruleLength(hours: Int) -> String {
        switch hours {
        case 0: "until you end it"
        case 1: "for an hour"
        default: "for \(hours) hours"
        }
    }

    /// A length on a button: "1 Hour", "8 Hours", "Always".
    public static func ruleTitle(hours: Int) -> String {
        switch hours {
        case 0: "Always"
        case 1: "1 Hour"
        default: "\(hours) Hours"
        }
    }

    /// Who a rule covers: "Agents in Web", "Your own programs in Web".
    public static func ruleWho(agent: Bool, group: String) -> String {
        (agent ? "Agents" : "Your own programs") + " in " + (group.isEmpty ? "this Group" : group)
    }

    /// What making a rule allows, in a sentence.
    public static func ruleNote(_ r: HammockKeyRequest, hours: Int) -> String {
        "\(ruleWho(agent: r.agent, group: r.groupName)) will be able to use your Hammock Key for \(r.ruleWhat) without asking, \(ruleLength(hours: hours))."
            + loginNote(r.ruleWhat)
    }

    /// What a login rule also allows: the login, not what's done after it, is signed.
    public static func loginNote(_ what: String) -> String {
        guard what.hasPrefix("SSH logins") else { return "" }
        return what == "SSH logins as git" ? " A login lets them do anything it allows, such as push." : " A login lets them do anything it allows."
    }

    /// How long a phone's approval lasts: it signs the request as it is now.
    public static func expiry(now: Date = Date()) -> Int64 {
        Int64(now.addingTimeInterval(120).timeIntervalSince1970 * 1000)
    }
}

extension AppModel {
    /// Creates or deletes the Hammock Key, or changes which phones may approve
    /// it: the Mac asks you with Touch ID (this Mac's own clients only).
    @discardableResult
    public func hammockKeyCommand(_ op: Hammock_V1_HammockKeyCommand.Op, deviceID: String = "") async throws -> HammockKeyStatus {
        guard let conn = connection else { throw DaemonError.notConnected }
        let st = try await conn.call { $0.hammockKeyCommand = .with { $0.op = op; $0.deviceID = deviceID } }.hammockKeyStatus
        hammockKey = st
        return st
    }

    /// How ssh, git and jj signing in Hammock's panes reach Hammock's agent;
    /// apply adds Hammock's block to ~/.ssh/config, applyJJ its file to jj's
    /// config.
    public func sshSetup(apply: Bool = false, applyJJ: Bool = false) async throws -> SSHSetup {
        guard let conn = connection else { throw DaemonError.notConnected }
        return try await conn.call { $0.sshSetup = .with { $0.apply = apply; $0.applyJj = applyJJ } }.sshSetupReply
    }

    /// Says no to a request to sign with the Hammock Key (from anywhere).
    public func denyHammockKey(_ r: HammockKeyRequest) {
        hammockKeyRequests.removeAll { $0.id == r.id }
        Task { _ = await run { $0.respondHammockKey = .with { $0.id = r.id; $0.allow = false } } }
    }

    /// A phone's approval: its approval key's signature over
    /// HammockKeyApproval.message.
    /// ruleUntil: also make a rule for the request's Group until then
    /// (the signature is over HammockKeyApproval.message(_:ruleUntil:expires:)).
    /// ruleAlways: a rule until you end it (ruleUntil 0).
    public func approveHammockKey(_ r: HammockKeyRequest, window: Bool, signature: Data, expires: Int64, ruleUntil: Int64 = 0,
                                  ruleAlways: Bool = false) async throws {
        guard let conn = connection else { throw DaemonError.notConnected }
        try await conn.call {
            $0.respondHammockKey = .with {
                $0.id = r.id; $0.allow = true; $0.window = window
                $0.signature = signature; $0.expiresUnixMs = expires
                $0.ruleUntilUnixMs = ruleUntil
                $0.ruleAlways = ruleAlways
            }
        }
    }

    /// Ends a rule: the Hammock Key asks again for what it covered (this
    /// Mac's own clients only).
    public func endHammockKeyRule(_ id: String) async throws {
        guard let conn = connection else { throw DaemonError.notConnected }
        let st = try await conn.call { $0.hammockKeyCommand = .with { $0.op = .removeRule; $0.ruleID = id } }.hammockKeyStatus
        hammockKey = st
    }

    /// Sends this phone's approval key (its Secure Enclave's), so the Mac
    /// can let it approve.
    public func sendApprovalKey(_ publicKey: Data) {
        Task { _ = await run { $0.setApprovalKey = .with { $0.publicKey = publicKey } } }
    }
}
