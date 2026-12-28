import SwiftUI

// The staff app (ADR 0045). One scene, no third-party package (Q36). M16-15 scaffolded it,
// M16-16 activates it with a Secure Enclave key, M16-17 adds the tap screens.
@main
struct TaptimeApp: App {
    /// The one server the app talks to; the plaque host and the associated domain are the same.
    static let baseURL = URL(string: "https://taptime.mt")!

    @StateObject private var app = TaptimeApp.makeModel()

    /// The live app. A DEBUG build launched with `-screenshotMode <shot>` draws the same screens over
    /// canned demo answers instead (ScreenshotMode.swift), and one launched with `-reviewFixture` walks
    /// App Review's path over an in-memory server for the UI test (ReviewFixture.swift); a Release
    /// build has neither branch.
    @MainActor private static func makeModel() -> AppModel {
        #if DEBUG
        if let demo = ScreenshotMode.appModel(baseURL: baseURL) ?? ReviewFixture.appModel() {
            return demo
        }
        #endif
        return AppModel.live(baseURL: baseURL)
    }

    init() {
        // The local reminder's actions ("Remind me in an hour") are this app's own delegate's.
        StaffNotifier.shared.install()
        // The system's navigation and tab bars, in the brand's type (the native shell, 2026-11-24).
        StaffAppearance.install()
    }

    var body: some Scene {
        WindowGroup {
            RootView(app: app)
        }
    }
}
