import SwiftUI
import UIKit

/// Unlocks the app icons for people who sponsor Homegrown Software on GitHub:
/// they sign in with GitHub's device flow (no secret in the app), and GitHub
/// says whether that account sponsors homegrownsw. Only the answer is kept;
/// the token is dropped.
///
/// App Review (3.1.3(b), multiplatform services): what a sponsorship unlocks
/// can also be bought here (any tip), and the app never points anyone to
/// GitHub to pay: no link to the Sponsors page, no prices, no "sponsor us".
@MainActor
@Observable
final class GitHubSponsor {
    static let shared = GitHubSponsor()
    static let clientID = (Bundle.main.object(forInfoDictionaryKey: "HammockGitHubClientID") as? String ?? "")
        .trimmingCharacters(in: .whitespaces)
    static var available: Bool { !clientID.isEmpty }
    private static let verifiedKey = "githubSponsor"

    enum Step: Equatable {
        case idle
        case starting
        /// Waiting for the code to be entered at GitHub.
        case code(String, URL)
        case checking
        case notSponsor(String)
        case failed(String)
    }

    private(set) var verified = UserDefaults.standard.bool(forKey: GitHubSponsor.verifiedKey)
    private(set) var step: Step = .idle
    private var flow: Task<Void, Never>?

    func signIn() {
        flow?.cancel()
        step = .starting
        flow = Task { await run() }
    }

    func cancel() {
        flow?.cancel()
        flow = nil
        step = .idle
    }

    private func run() async {
        do {
            let device = try await post("https://github.com/login/device/code",
                                        ["client_id": Self.clientID, "scope": "read:org"])
            guard let deviceCode = device["device_code"] as? String,
                  let userCode = device["user_code"] as? String,
                  let uri = (device["verification_uri"] as? String).flatMap(URL.init(string:)) else {
                throw Failure(device["error_description"] as? String ?? "GitHub didn't give a code.")
            }
            step = .code(userCode, uri)
            var interval = device["interval"] as? Double ?? 5
            let deadline = Date().addingTimeInterval(device["expires_in"] as? Double ?? 900)
            var token: String?
            while token == nil {
                guard Date() < deadline else { throw Failure("The code expired. Try again.") }
                try await Task.sleep(for: .seconds(interval))
                let answer = try await post("https://github.com/login/oauth/access_token", [
                    "client_id": Self.clientID, "device_code": deviceCode,
                    "grant_type": "urn:ietf:params:oauth:grant-type:device_code",
                ])
                switch answer["error"] as? String {
                case nil: token = answer["access_token"] as? String
                case "authorization_pending": continue
                case "slow_down": interval += 5
                case "access_denied": step = .idle; return
                default: throw Failure(answer["error_description"] as? String ?? "GitHub refused the sign-in.")
                }
            }
            step = .checking
            let (login, sponsoring) = try await check(token: token!)
            if sponsoring {
                verified = true
                UserDefaults.standard.set(true, forKey: Self.verifiedKey)
                step = .idle
            } else {
                step = .notSponsor(login)
            }
        } catch is CancellationError {
        } catch {
            step = .failed((error as? Failure)?.message ?? error.localizedDescription)
        }
    }

    /// The account's login, and whether it sponsors homegrownsw.
    private func check(token: String) async throws -> (String, Bool) {
        var request = URLRequest(url: URL(string: "https://api.github.com/graphql")!)
        request.httpMethod = "POST"
        request.setValue("bearer \(token)", forHTTPHeaderField: "Authorization")
        request.httpBody = try JSONSerialization.data(withJSONObject: [
            "query": "{ viewer { login } organization(login: \"homegrownsw\") { viewerIsSponsoring } }",
        ])
        let (data, _) = try await URLSession.shared.data(for: request)
        let json = try JSONSerialization.jsonObject(with: data) as? [String: Any]
        // viewerIsSponsoring needs read:org, which the sign-in asks for.
        if let error = (json?["errors"] as? [[String: Any]])?.first?["message"] as? String ?? json?["message"] as? String {
            throw Failure(error)
        }
        guard let body = json?["data"] as? [String: Any],
              let login = (body["viewer"] as? [String: Any])?["login"] as? String else {
            throw Failure("GitHub didn't say whether you're a sponsor.")
        }
        let sponsoring = (body["organization"] as? [String: Any])?["viewerIsSponsoring"] as? Bool ?? false
        return (login, sponsoring)
    }

    private func post(_ url: String, _ form: [String: String]) async throws -> [String: Any] {
        var request = URLRequest(url: URL(string: url)!)
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        request.setValue("application/x-www-form-urlencoded", forHTTPHeaderField: "Content-Type")
        var parts = URLComponents()
        parts.queryItems = form.map { URLQueryItem(name: $0.key, value: $0.value) }
        request.httpBody = parts.percentEncodedQuery?.data(using: .utf8)
        let (data, _) = try await URLSession.shared.data(for: request)
        return (try JSONSerialization.jsonObject(with: data) as? [String: Any]) ?? [:]
    }

    private struct Failure: Error {
        let message: String
        init(_ message: String) { self.message = message }
    }
}

/// Settings ▸ App Icon ▸ Sign In with GitHub: the device flow's code to enter
/// at GitHub, then the answer.
struct GitHubSponsorSheet: View {
    @State private var sponsor = GitHubSponsor.shared
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    @Environment(\.phoneTheme) private var theme

    var body: some View {
        NavigationStack {
            VStack(spacing: 20) {
                switch sponsor.step {
                case .idle, .starting:
                    ProgressView()
                case .code(let code, let url):
                    Text("Enter this code at GitHub, then come back.")
                        .multilineTextAlignment(.center)
                        .foregroundStyle(.secondary)
                    Text(code)
                        .font(.system(size: 36, weight: .semibold, design: .monospaced))
                        .textSelection(.enabled)
                    Button {
                        UIPasteboard.general.string = code
                        openURL(url)
                    } label: {
                        Text("Copy Code and Open GitHub").frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.large)
                    HStack(spacing: 8) {
                        ProgressView()
                        Text("Waiting for GitHub").foregroundStyle(.secondary)
                    }
                    .font(.footnote)
                case .checking:
                    ProgressView("Checking your sponsorship")
                case .notSponsor(let login):
                    Image(systemName: "person.crop.circle.badge.questionmark").font(.system(size: 44)).foregroundStyle(.secondary)
                    Text("\(login) isn't sponsoring Homegrown Software on GitHub.")
                        .multilineTextAlignment(.center)
                    Button("Try Another Account") { sponsor.signIn() }
                case .failed(let message):
                    Image(systemName: "exclamationmark.triangle").font(.system(size: 44)).foregroundStyle(.secondary)
                    Text(message).multilineTextAlignment(.center)
                    Button("Try Again") { sponsor.signIn() }
                }
            }
            .padding(24)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .themedScreenBackground()
            .navigationTitle("Sign In with GitHub")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { sponsor.cancel(); dismiss() }
                }
            }
        }
        .presentationDetents([.medium])
        .onAppear { sponsor.signIn() }
        .onDisappear { if !sponsor.verified { sponsor.cancel() } }
        .onChange(of: sponsor.verified) { if $1 { Haptics.celebrate(); dismiss() } }
    }
}
