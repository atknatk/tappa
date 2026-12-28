import XCTest

// APP REVIEW'S PATH, END TO END, WITH A SCREENSHOT OF EVERY STEP (build 4, 2026-12-28). Runs the DEBUG
// app with `-reviewFixture` (Taptime/ReviewFixture.swift): the real screens over an in-memory server,
// invented names only -- the screenshots are uploaded as a public artifact by
// .github/workflows/ios-ui.yml.
//
// The path: the invitation link -> "My phone can't tap" -> the code -> "Are you the manager? Approve it
// on this phone" -> "Activation complete" -> Today -> clock in -> clock out -> My hours -> Settings ->
// "Delete my account".
//
// THE QR STEP: the simulator has no camera or NFC, so the QR clock-in step sends the same server
// request the camera link would send, and the test checks the screen that results. The test leaves
// the app with the Home button and brings it back, as a person does to scan the printed QR with the
// Camera app; on that return the fixture delivers the printed QR's link through the app's own
// Universal Link entry, so tap/start and the press are the app's own requests.
//
// THE APPROVAL STEP: "Approve it on this phone" opens the panel in Safari, which this test cannot drive
// inside the app's flow. The fixture's browser stand-in approves the request as the manager would on
// the panel's People page. Where the panel lands after a manager signs in from that link is measured
// over HTTP by internal/handler/approvehere_landing_db_test.go.
final class ReviewPathUITests: XCTestCase {
    private var app: XCUIApplication!
    private var step = 0

    /// Must equal ReviewFixture.inviteCode and baseURL (the app target's; a UI test cannot import it).
    private let activationLink = "https://review.fixture.invalid/activate?code=AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA"
    private let wait: TimeInterval = 30

    override func setUpWithError() throws {
        continueAfterFailure = false
        app = XCUIApplication()
        app.launchArguments = ["-reviewFixture", "-AppleLanguages", "(en-GB)", "-AppleLocale", "en_GB"]
        app.launch()
    }

    func testTheReviewPath() throws {
        // 1. The invitation: pasted on "Set up this phone".
        expect(text("Set up this phone"))
        let field = app.textFields.firstMatch // "Activation link", the screen's one field
        expect(field)
        shot("set-up-this-phone")
        field.tap()
        field.typeText(activationLink)
        shot("activation-link-pasted")
        app.buttons["Continue"].tap()

        // 2. Welcome and consent.
        expect(text("Hi Jordan Example"))
        shot("welcome")
        app.buttons["Agree and continue"].tap()

        // 3. Get ready.
        expect(app.buttons["I'm ready"])
        shot("get-ready")
        app.buttons["I'm ready"].tap()

        // 4. The tap step on a device without a reader: "My phone can't tap".
        let cantTap = app.buttons["My phone can't tap"]
        expect(cantTap)
        shot("now-tap-the-plaque")
        cantTap.tap()

        // 5. The code for the manager, and the manager's link on this phone.
        expect(text("Ask your manager to approve this phone"))
        expect(text("4 8 2 9 1 5")) // the code's accessibility label reads it digit by digit
        shot("code-for-the-manager")
        let approveHere = app.buttons["Are you the manager? Approve it on this phone"]
        expect(approveHere)
        approveHere.tap()

        // 6. The poll sees the approval (every 5 s): "Activation complete".
        expect(text("Activation complete"))
        shot("activation-complete")
        app.buttons["Go to Today"].tap()

        // 7. Today.
        expect(tab("Today"))
        expect(text("Tap a plaque to clock in"))
        shot("today")

        // 8. Clock in from the printed QR (see the header: the camera link's request, the app's own entry).
        scanThePrintedQR()
        let clockIn = app.buttons["Clock in"]
        expect(clockIn)
        shot("tap-screen-clock-in")
        clockIn.tap()
        expect(text("Clocked in"))
        shot("clocked-in")
        app.buttons["Go to Today"].tap()
        expect(text("Tap a plaque to clock out"))
        shot("today-at-work")

        // 9. Clock out the same way.
        scanThePrintedQR()
        let clockOut = app.buttons["Clock out"]
        expect(clockOut)
        shot("tap-screen-clock-out")
        clockOut.tap()
        expect(text("Clocked out"))
        shot("clocked-out")
        app.buttons["Go to Today"].tap()
        expect(tab("Today"))

        // 10. My hours: both records, waiting for the manager (a printed QR is flagged).
        tab("My hours").tap()
        expect(text("Waiting for your manager"))
        shot("my-hours")

        // 11. Settings, the privacy policy row and "Delete my account".
        tab("Settings").tap()
        expect(text("Privacy policy"))
        shot("settings")
        // Scrolled until the button is whole and clear of the floating tab bar: isHittable alone
        // was true while it sat under the bar (build 4's step 16 never scrolled).
        let delete = app.buttons["Delete my account"]
        let bar = app.tabBars.firstMatch
        func clear() -> Bool {
            delete.exists && delete.isHittable && (!bar.exists || delete.frame.maxY <= bar.frame.minY)
        }
        for _ in 0..<6 where !clear() {
            app.swipeUp()
        }
        XCTAssertTrue(delete.isHittable, "Delete my account can be tapped")
        if bar.exists {
            XCTAssertLessThanOrEqual(delete.frame.maxY, bar.frame.minY,
                                     "Delete my account sits fully above the tab bar: \(delete.frame) vs \(bar.frame)")
        }
        shot("settings-delete-my-account")
        delete.tap()
        let alert = app.alerts["Delete your account?"]
        expect(alert)
        shot("delete-confirmation")
        alert.buttons["Send the request"].tap()

        // 12. Signed out: back on "Set up this phone".
        expect(text("Set up this phone"))
        shot("after-delete")
    }

    // MARK: Helpers

    /// Leaves the app and brings it back: the fixture then delivers the printed QR's link.
    private func scanThePrintedQR() {
        XCUIDevice.shared.press(.home)
        let left = Date()
        while app.state == .runningForeground, Date().timeIntervalSince(left) < wait {
            RunLoop.current.run(until: Date().addingTimeInterval(0.5))
        }
        XCTAssertNotEqual(app.state, .runningForeground, "the app did not leave the front")
        app.activate()
    }

    /// A tab of the staff screens, by its label (a tab bar button is a button of the app).
    private func tab(_ name: String) -> XCUIElement {
        app.buttons[name].firstMatch
    }

    /// Any element whose accessibility label contains `s`: SwiftUI combines a heading's lines, a card's
    /// texts and a docket's lines into one element, so an exact static-text match would miss them.
    private func text(_ s: String) -> XCUIElement {
        app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", s)).firstMatch
    }

    private func expect(_ element: XCUIElement, file: StaticString = #filePath, line: UInt = #line) {
        if !element.waitForExistence(timeout: wait) {
            shot("FAILED-waiting-for-\(element.debugDescription.prefix(40))")
            XCTFail("not found: \(element)", file: file, line: line)
        }
    }

    /// One screenshot, kept in the result bundle; numbered so the export keeps the walk's order.
    private func shot(_ name: String) {
        step += 1
        let a = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        a.name = String(format: "%02d-%@", step, name)
        a.lifetime = .keepAlways
        add(a)
    }
}
