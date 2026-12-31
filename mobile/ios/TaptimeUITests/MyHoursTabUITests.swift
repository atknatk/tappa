import XCTest

// MY HOURS IS ALWAYS A TAB (build 4). With the employer's My hours off (hoursWeeks 0) a reviewer still
// finds the tab -- no hidden feature -- and its screen says one line: "Your employer has not turned
// this on." Runs the DEBUG app with `-screenshotMode today -hoursOff` (Taptime/ScreenshotMode.swift:
// the real staff screens over canned answers, /me saying hoursWeeks 0). That nothing is read is the
// unit test's (TapModelTests.testMyHoursOffKeepsTheTabAndReadsNothing).
final class MyHoursTabUITests: XCTestCase {
    private let wait: TimeInterval = 30

    func testMyHoursOffStillHasItsTabAndSaysSo() {
        let app = XCUIApplication()
        app.launchArguments = ["-screenshotMode", "today", "-hoursOff", "-AppleLanguages", "(en-GB)", "-AppleLocale", "en_GB"]
        app.launch()
        let tab = app.tabBars.buttons["My hours"]
        XCTAssertTrue(tab.waitForExistence(timeout: wait), "the My hours tab is there with My hours off")
        XCTAssertFalse(app.staticTexts["Counted this week"].exists, "Today's card stays hidden")
        tab.tap()
        XCTAssertTrue(app.staticTexts["Your employer has not turned this on."].waitForExistence(timeout: wait))
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = "my-hours-off"
        a.lifetime = .keepAlways
        add(a)
    }

    /// No /me answer (`-meFails`): the tab is there and says it could not reach the server -- never
    /// that the employer turned My hours off.
    func testWithoutMeTheTabNeverSaysItIsOff() {
        let app = XCUIApplication()
        app.launchArguments = ["-screenshotMode", "today", "-meFails", "-AppleLanguages", "(en-GB)", "-AppleLocale", "en_GB"]
        app.launch()
        let tab = app.tabBars.buttons["My hours"]
        XCTAssertTrue(tab.waitForExistence(timeout: wait), "the My hours tab is there without /me")
        tab.tap()
        XCTAssertTrue(app.staticTexts["Can't reach Taptime. Check your connection."].waitForExistence(timeout: wait))
        XCTAssertFalse(app.staticTexts["Your employer has not turned this on."].exists)
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = "my-hours-no-me"
        a.lifetime = .keepAlways
        add(a)
    }
}
