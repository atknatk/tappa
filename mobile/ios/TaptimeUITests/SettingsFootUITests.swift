import XCTest

// SETTINGS' FOOT CLEAR OF THE FLOATING TAB BAR (build 4). App Review looks for account deletion: at
// the foot of Settings, "Delete my account", "Signs you out everywhere and tells your employer" and the
// version must each sit whole above the tab bar -- at the default type size and at the largest
// accessibility size. The room is the foot's own footer padding (72 pt), inside the list (build 5).
//
// Runs the DEBUG app with `-screenshotMode settings` (Taptime/ScreenshotMode.swift: the real Settings
// over canned answers). That shot scrolls itself to the foot (the store screenshot); the test checks
// it there, then swipes up as a person would and checks the foot again where the swipe comes to rest.
// Build 5 adds that the foot's two buttons take a press anywhere on them (no layer lies over them).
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

    /// Build 5: "Delete my account" opens its alert wherever the finger lands on it -- its top, middle
    /// and bottom, where the shot's own scroll leaves it (not scrolled by the test): on an iPhone 16
    /// Pro a press there opened nothing in build 4. Cancel closes it and sends nothing: in this mode
    /// the canned server answers a deletion request 404, which would bring the alert back saying
    /// "Couldn't do that", so no such line and no alert after Cancel is what "sent nothing" looks like.
    func testDeleteMyAccountOpensItsAlertFromEveryPartOfTheButton() throws {
        let app = settings()
        let delete = app.buttons["Delete my account"]
        XCTAssertTrue(delete.waitForExistence(timeout: wait), "Settings opened")
        settleAtTheFoot(app, delete)
        XCTAssertTrue(delete.isHittable, "Delete my account: \(delete.frame)")
        for (name, dy) in pressPoints {
            delete.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: dy)).tap()
            let alert = app.alerts["Delete your account?"]
            XCTAssertTrue(alert.waitForExistence(timeout: 5), "\(name) of Delete my account (\(delete.frame)) opens its alert")
            guard alert.exists else { continue }
            shot("delete-alert-\(name)")
            alert.buttons["Cancel"].tap()
            XCTAssertTrue(gone(alert), "Cancel closes the alert (\(name))")
            sentNothing(app, after: name)
        }
    }

    /// The same three presses on "Sign this phone out": its action sheet opens, Cancel closes it, and
    /// nothing is sent (the canned server answers a sign-out 404 too). Scrolled only if the foot left
    /// the row out of sight (a small phone).
    func testSignThisPhoneOutOpensItsSheetFromEveryPartOfTheButton() throws {
        let app = settings()
        let signOut = app.buttons["Sign this phone out"]
        XCTAssertTrue(signOut.waitForExistence(timeout: wait), "Settings opened")
        settleAtTheFoot(app, app.buttons["Delete my account"])
        let bar = app.tabBars.firstMatch
        for _ in 0..<4 where !(signOut.isHittable && (!bar.exists || signOut.frame.maxY <= bar.frame.minY)) {
            app.swipeDown()
            RunLoop.current.run(until: Date().addingTimeInterval(1))
        }
        XCTAssertTrue(signOut.isHittable, "Sign this phone out: \(signOut.frame)")
        for (name, dy) in pressPoints {
            signOut.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: dy)).tap()
            let title = app.staticTexts["Sign this phone out?"]
            XCTAssertTrue(title.waitForExistence(timeout: 5), "\(name) of Sign this phone out (\(signOut.frame)) opens its sheet")
            guard title.exists else { continue }
            XCTAssertTrue(app.buttons["Sign out"].exists, "the sheet's Sign out (\(name))")
            shot("signout-sheet-\(name)")
            // An action sheet shown as a popover (newer iOS) may have no Cancel button: a tap outside
            // it is that sheet's cancel.
            let cancel = app.buttons["Cancel"]
            if cancel.exists && cancel.isHittable {
                cancel.tap()
            } else {
                app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.08)).tap()
            }
            XCTAssertTrue(gone(title), "Cancel closes the sheet (\(name))")
            sentNothing(app, after: name)
        }
    }

    /// The button's top, middle and bottom.
    private let pressPoints: [(String, CGFloat)] = [("top", 0.15), ("middle", 0.5), ("bottom", 0.85)]

    private func settings() -> XCUIApplication {
        let app = XCUIApplication()
        app.launchArguments = ["-screenshotMode", "settings", "-AppleLanguages", "(en-GB)", "-AppleLocale", "en_GB"]
        app.launch()
        return app
    }

    /// The shot scrolls itself to the foot twice, 1.5 s apart: waits until the button stops moving.
    private func settleAtTheFoot(_ app: XCUIApplication, _ e: XCUIElement) {
        var last = CGRect.null
        let until = Date().addingTimeInterval(10)
        while Date() < until {
            RunLoop.current.run(until: Date().addingTimeInterval(1))
            let now = e.exists ? e.frame : CGRect.null
            if !now.isNull, now == last {
                return
            }
            last = now
        }
    }

    private func gone(_ e: XCUIElement) -> Bool {
        let until = Date().addingTimeInterval(5)
        while e.exists, Date() < until {
            RunLoop.current.run(until: Date().addingTimeInterval(0.25))
        }
        return !e.exists
    }

    /// Nothing sent: still on Settings, no confirmation back, no "Couldn't do that".
    private func sentNothing(_ app: XCUIApplication, after name: String) {
        RunLoop.current.run(until: Date().addingTimeInterval(2))
        XCTAssertFalse(app.alerts.firstMatch.exists, "no alert came back (\(name))")
        XCTAssertFalse(app.staticTexts["Sign this phone out?"].exists, "no sheet came back (\(name))")
        XCTAssertFalse(app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "Couldn't do that")).firstMatch.exists,
                       "no failed request (\(name))")
        XCTAssertTrue(app.buttons["Delete my account"].exists, "still on Settings (\(name))")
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
