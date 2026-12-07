import Foundation

/// Hammock's pages on the web.
public enum HammockLinks {
    /// The docs site (site/ in the repo): Help ▸ Hammock Documentation, and Settings on the iPhone.
    public static let docs = URL(string: "https://homegrownsw.com/hammock/docs/")!
    /// Getting the phone apps (the Mac's pairing sheet).
    public static let installIPhone = URL(string: "https://homegrownsw.com/hammock/docs/install/iphone/")!
    public static let installAndroid = URL(string: "https://homegrownsw.com/hammock/docs/install/android/")!
    /// Troubleshooting: this computer's identity or certificate can't be read (Settings ▸ Remote Access).
    public static let damagedIdentity = URL(string: "https://homegrownsw.com/hammock/docs/troubleshooting/#remote-access-says-this-computers-identity-or-certificate-is-damaged")!
}
