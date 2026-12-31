import XCTest

// SETTINGS' FOOT CLEAR OF THE FLOATING TAB BAR (build 4). App Review looks for account deletion: at
// the foot of Settings, "Delete my account", "Signs you out everywhere and tells your employer" and the
// version must each sit whole above the tab bar -- at the default type size and at the largest
// accessibility size. The room is StaffViews' bottom inset under the list (safeAreaInset, 72 pt).
//
// Runs the DEBUG app with `-screenshotMode settings` (Taptime/ScreenshotMode.swift: the real Settings
// over canned answers). That shot scrolls itself to the foot (the store screenshot); the test checks
// it there, then swipes up as a person would and checks the foot again where the swipe comes to rest.
final class SettingsFootUITests: XCTestCase {
    private let wait: TimeInterval = 30

    override func setUpWithError() throws {
        continueAfterFailure = true
    }

    func testTheFootIsClearOfTheTabBar() throws {
        try checkTheFoot(typeSize: nil, name: "default")
    }

    func testTheFootIsClearOfTheTabBarAtTheLargestTypeSize() throws {
        try checkTheFoot(typeSize: "UICTContentSizeCategoryAccessibilityXXXL", name: "ax-xxxl")
    }

    /// Build 4 ships English only: a phone in Turkish gets the English screens, and Settings has no
    /// "Language" row.
    func testATurkishPhoneGetsTheEnglishScreens() {
        let app = XCUIApplication()
        app.launchArguments = ["-screenshotMode", "settings", "-AppleLanguages", "(tr-TR)", "-AppleLocale", "tr_TR"]
        app.launch()
        XCTAssertTrue(app.buttons["Delete my account"].waitForExistence(timeout: wait), "English Settings")
        XCTAssertTrue(app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", "Remind me to clock out")).firstMatch.exists)
        XCTAssertTrue(app.buttons["My hours"].firstMatch.exists, "English tabs")
        XCTAssertFalse(app.buttons["Language"].exists, "no Language row")
        XCTAssertFalse(app.staticTexts["Language"].exists, "no Language row")
        shot("settings-turkish-phone")
    }

    private func checkTheFoot(typeSize: String?, name: String) throws {
        let app = XCUIApplication()
        app.launchArguments = ["-screenshotMode", "settings", "-AppleLanguages", "(en-GB)", "-AppleLocale", "en_GB"]
        if let s = typeSize {
            app.launchArguments += ["-UIPreferredContentSizeCategoryName", s]
        }
        app.launch()

        let delete = app.buttons["Delete my account"]
        XCTAssertTrue(delete.waitForExistence(timeout: wait), "Settings opened")
        let signs = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "Signs you out everywhere")).firstMatch
        let version = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "Version ")).firstMatch
        let bar = app.tabBars.firstMatch
        XCTAssertTrue(bar.waitForExistence(timeout: wait), "the tab bar")

        func clear() -> Bool {
            [delete, signs, version].allSatisfy { e in
                e.exists && e.frame.height > 0 && e.frame.minY >= 0 && e.frame.maxY <= bar.frame.minY
            }
        }
        func settle() {
            let until = Date().addingTimeInterval(10)
            while !clear(), Date() < until {
                RunLoop.current.run(until: Date().addingTimeInterval(0.5))
            }
        }
        func report() -> String {
            func f(_ e: XCUIElement) -> String { e.exists ? "\(e.frame)" : "absent" }
            return "delete \(f(delete)), signs \(f(signs)), version \(f(version)), tab bar \(f(bar))"
        }

        settle()
        shot("settings-foot-\(name)")
        XCTAssertTrue(clear(), "the shot's own scroll: the foot sits whole above the tab bar: \(report())")

        // Swiped until the version line stops moving: the list's foot, where a swipe comes to rest.
        var last = CGRect.null
        for _ in 0..<12 {
            app.swipeUp()
            RunLoop.current.run(until: Date().addingTimeInterval(1))
            let now = version.exists ? version.frame : CGRect.null
            if !now.isNull, now == last {
                break
            }
            last = now
        }
        shot("settings-foot-\(name)-swiped")
        XCTAssertTrue(clear(), "after a swipe up: the foot sits whole above the tab bar: \(report())")
    }

    private func shot(_ name: String) {
        let a = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }
}
