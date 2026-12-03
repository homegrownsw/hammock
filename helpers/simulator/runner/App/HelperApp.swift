// Hammock Helper: the one app on a real iPhone or iPad that Hammock on
// their Mac can drive. Launched by XCTest it hosts the UI-test runner
// (main.m, Tests/Runner.m); opened from the home screen it's this: what it's
// for, and a way into Hammock. In a simulator it's only the runner's target
// app, which nothing opens (simulators use Apple's XCTRunner).
import SwiftUI

// main.m starts it, when XCTest didn't launch the process.
@_cdecl("HMKHelperMain")
func helperMain() -> Int32 {
    HelperApp.main()
    return 0
}

struct HelperApp: App {
    var body: some Scene {
        WindowGroup { HelperView() }
    }
}

struct HelperView: View {
    @Environment(\.openURL) private var openURL

    var body: some View {
        ScrollView {
            VStack(spacing: 28) {
                Image("Mark")
                    .resizable()
                    .frame(width: 112, height: 112)
                    .clipShape(.rect(cornerRadius: 25, style: .continuous))
                    .shadow(color: .black.opacity(0.35), radius: 14, y: 6)
                    .padding(.top, 48)
                    .accessibilityHidden(true)

                VStack(spacing: 10) {
                    Text("Hammock Helper")
                        .font(.largeTitle.bold())
                    Text("Lets Hammock on your Mac see and control this \(deviceName), so you and your agents can test apps on it.")
                        .font(.title3)
                        .multilineTextAlignment(.center)
                        .foregroundStyle(.secondary)
                }

                VStack(alignment: .leading, spacing: 18) {
                    Point(symbol: "hand.raised",
                          text: "Agents ask you first, and only get it for as long as you allow.")
                    Point(symbol: "lock",
                          text: "It only answers your Mac, over the same private link Xcode uses.")
                    Point(symbol: "moon.zzz",
                          text: "It runs only while Hammock is using it. There's nothing to do here.")
                    Point(symbol: "xmark.circle",
                          text: "To stop it, turn off agent access to this device in Hammock, or delete this app.")
                }
                .frame(maxWidth: 420, alignment: .leading)
                .padding(.horizontal, 8)

                #if !os(tvOS) // there's no Hammock for Apple TV
                Button {
                    open()
                } label: {
                    Label("Open Hammock", systemImage: "arrow.up.forward.app")
                        .font(.title3.weight(.semibold))
                        .frame(maxWidth: 420)
                        .padding(.vertical, 10)
                }
                .buttonStyle(.glassProminent)
                .tint(Self.green)
                .padding(.top, 8)
                #endif
            }
            .padding(.horizontal, 24)
            .padding(.bottom, 40)
            .frame(maxWidth: .infinity)
        }
        .background(
            LinearGradient(colors: [Color(red: 0.11, green: 0.24, blue: 0.19), Color(red: 0.03, green: 0.07, blue: 0.05)],
                           startPoint: .top, endPoint: .bottom)
                .ignoresSafeArea()
        )
        .preferredColorScheme(.dark)
    }

    // Hammock's own green (its icon's), for the one button.
    static let green = Color(red: 0.16, green: 0.55, blue: 0.40)

    private var deviceName: String {
        switch UIDevice.current.userInterfaceIdiom {
        case .pad: "iPad"
        case .tv: "Apple TV"
        default: "iPhone"
        }
    }

    // The Hammock app if it's here, else where to get it.
    private func open() {
        openURL(URL(string: "hammock://")!) { opened in
            if !opened { openURL(URL(string: "https://homegrownsw.com/hammock")!) }
        }
    }
}

private struct Point: View {
    let symbol: String
    let text: String

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 14) {
            Image(systemName: symbol)
                .font(.body.weight(.semibold))
                .foregroundStyle(HelperView.green)
                .frame(width: 26)
            Text(text)
                .font(.body)
                .fixedSize(horizontal: false, vertical: true)
        }
    }
}
