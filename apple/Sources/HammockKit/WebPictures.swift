import Foundation

/// Pictures on the web that a message shows, each fetched only when you ask
/// for it (AgentWebView), and kept, up to a point, while the app runs. The
/// message is an agent's, repeating what it read: a fetch says nothing but
/// that somebody wants the picture (no cookies, sign-ins or referrer, and
/// nothing kept on disk), goes only where the box said it would or to a
/// public name it's sent on to, and never in the clear.
@MainActor
final class WebPictures {
    static let shared = WebPictures()

    /// How the page names one: "web:" and its address.
    nonisolated static let prefix = "web:"
    /// As the daemon's for a file (agentFileLimit).
    nonisolated static let limit = 30 << 20
    /// The most kept: the longest unused go.
    static let kept = 64 << 20

    private var pictures: [String: Data] = [:]
    private var used: [String] = []
    private var loading: [String: Task<Data?, Never>] = [:]
    private let session: URLSession
    private let guardian = Guardian()

    /// `protocols`: the tests' stand-ins for the network.
    init(protocols: [AnyClass]? = nil) {
        let c = URLSessionConfiguration.ephemeral
        c.httpCookieStorage = nil
        c.httpShouldSetCookies = false
        c.httpCookieAcceptPolicy = .never
        c.urlCredentialStorage = nil
        c.urlCache = nil
        c.requestCachePolicy = .reloadIgnoringLocalCacheData
        c.timeoutIntervalForRequest = 20
        c.timeoutIntervalForResource = 60
        c.httpAdditionalHeaders = ["Accept": "image/*", "Accept-Language": "*", "User-Agent": "Hammock"]
        if let protocols { c.protocolClasses = protocols }
        session = URLSession(configuration: c, delegate: guardian, delegateQueue: nil)
    }

    /// One already loaded.
    func picture(_ ref: String) -> Data? {
        guard let d = pictures[ref] else { return nil }
        used.removeAll { $0 == ref }
        used.append(ref)
        return d
    }

    /// Fetches one, unless it's here: nil when it can't be, or isn't a picture.
    func load(_ ref: String) async -> Data? {
        if let d = picture(ref) { return d }
        if let t = loading[ref] { return await t.value }
        guard let url = Self.address(ref) else { return nil }
        let t = Task { [session] in await Self.fetch(url, session) }
        loading[ref] = t
        let d = await t.value
        loading[ref] = nil
        if let d { keep(ref, d) }
        return d
    }

    private func keep(_ ref: String, _ d: Data) {
        pictures[ref] = d
        used.append(ref)
        var size = pictures.values.reduce(0) { $0 + $1.count }
        while size > Self.kept, used.count > 1 {
            size -= pictures.removeValue(forKey: used.removeFirst())?.count ?? 0
        }
    }

    /// A ref's address: https, with a host and no name or password.
    nonisolated static func address(_ ref: String) -> URL? {
        guard ref.hasPrefix(prefix), let url = URL(string: String(ref.dropFirst(prefix.count))) else { return nil }
        return allowed(url) ? url : nil
    }

    private nonisolated static func allowed(_ url: URL) -> Bool {
        url.scheme?.lowercased() == "https" && url.host()?.isEmpty == false && url.user() == nil && url.password() == nil
    }

    /// Whether a request from `from` may be sent on to `to`: https still, and
    /// not from another host into this network (a router, a server on it).
    nonisolated static func follows(_ from: URL, _ to: URL) -> Bool {
        guard allowed(to) else { return false }
        return from.host()?.lowercased() == to.host()?.lowercased() || !isPrivate(to.host() ?? "")
    }

    /// A host by an address, or by a name that's only ever a local network's or this machine's.
    nonisolated static func isPrivate(_ host: String) -> Bool {
        let h = host.lowercased().trimmingCharacters(in: CharacterSet(charactersIn: "[]."))
        // Any address by number (its last part is one): what's on the web has a name.
        let last = h.split(separator: ".").last.map(String.init) ?? ""
        if h.contains(":") || last.allSatisfy(\.isNumber) || last.hasPrefix("0x") { return true }
        return last == h || ["localhost", "local", "internal", "lan", "home", "arpa"].contains(last)
    }

    private nonisolated static func fetch(_ url: URL, _ session: URLSession) async -> Data? {
        do {
            let (bytes, response) = try await session.bytes(from: url)
            guard let http = response as? HTTPURLResponse, http.statusCode == 200, response.expectedContentLength <= Int64(limit) else {
                bytes.task.cancel()
                return nil
            }
            var data = Data()
            var some: [UInt8] = []
            some.reserveCapacity(64 << 10)
            for try await b in bytes {
                some.append(b)
                guard some.count == 64 << 10 else { continue }
                data.append(contentsOf: some)
                some.removeAll(keepingCapacity: true)
                // Not a picture, by how it starts, or too big: no more of it.
                if data.count > limit || (data.count == 64 << 10 && !AgentWebBridge.mediaType(data).hasPrefix("image/")) {
                    bytes.task.cancel()
                    return nil
                }
            }
            data.append(contentsOf: some)
            return data.count <= limit && AgentWebBridge.mediaType(data).hasPrefix("image/") ? data : nil
        } catch {
            return nil
        }
    }

    /// Where a fetch may be sent on to, and that it signs in to nothing.
    private final class Guardian: NSObject, URLSessionTaskDelegate {
        func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                        newRequest request: URLRequest) async -> URLRequest? {
            guard let from = response.url, let to = request.url, WebPictures.follows(from, to) else { return nil }
            var r = request
            r.setValue(nil, forHTTPHeaderField: "Referer")
            return r
        }

        func urlSession(_ session: URLSession, task: URLSessionTask,
                        didReceive challenge: URLAuthenticationChallenge) async -> (URLSession.AuthChallengeDisposition, URLCredential?) {
            challenge.protectionSpace.authenticationMethod == NSURLAuthenticationMethodServerTrust ? (.performDefaultHandling, nil) : (.rejectProtectionSpace, nil)
        }
    }
}
