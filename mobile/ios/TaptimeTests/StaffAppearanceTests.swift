import SwiftUI
import UIKit
import XCTest
@testable import Taptime

/// The large titles of the three tabs (Today's "Hello, …", My hours, Settings) read as ink at rest.
///
/// Build 4's screenshots (2026-12-28) showed them in a grey barely darker than the screen: the
/// resting bar's porcelain background (0.92 alpha) was drawn over the title. The contrast here is
/// computed from the colours the screens use -- the appearance's own title colour and bar
/// background, the screen's `Palette.porcelain` -- with the bar's background composited over the
/// title, the order those screenshots showed. WCAG AA for text: at least 4.5:1.
final class StaffAppearanceTests: XCTestCase {
    private func rgba(_ c: UIColor?) -> (rgb: BrandLook.RGB, alpha: Double) {
        guard let c = c else {
            return (BrandLook.RGB(r: 0, g: 0, b: 0), 0)
        }
        var r: CGFloat = 0, g: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 0
        XCTAssertTrue(c.getRed(&r, green: &g, blue: &b, alpha: &a), "\(c)")
        return (BrandLook.RGB(r: Double(r), g: Double(g), b: Double(b)), Double(a))
    }

    private func over(_ top: (rgb: BrandLook.RGB, alpha: Double), _ base: BrandLook.RGB) -> BrandLook.RGB {
        let a = top.alpha
        return BrandLook.RGB(r: top.rgb.r * a + base.r * (1 - a), g: top.rgb.g * a + base.g * (1 - a),
                             b: top.rgb.b * a + base.b * (1 - a))
    }

    /// The title's pixel against the screen's pixel, both under the bar's background.
    private func seenContrast(title: UIColor?, bar: UIColor?) -> Double {
        let screen = rgba(UIColor(Palette.porcelain)).rgb
        let t = rgba(title)
        XCTAssertEqual(t.alpha, 1, "the title is opaque ink")
        let b = rgba(bar)
        return BrandLook.contrast(over(b, t.rgb), over(b, screen))
    }

    func testTheLargeTitleReadsAsInkOnTheScreenAtRest() {
        let resting = StaffAppearance.navigation().scrollEdge
        let title = resting.largeTitleTextAttributes[.foregroundColor] as? UIColor
        XCTAssertEqual(rgba(title).rgb, rgba(UIColor(Palette.ink)).rgb, "the large title is the brand's ink")
        XCTAssertNil(resting.backgroundEffect, "no blur over the resting title")
        let contrast = seenContrast(title: title, bar: resting.backgroundColor)
        XCTAssertGreaterThanOrEqual(contrast, 4.5, "WCAG AA")
        XCTAssertGreaterThan(contrast, 14, "ink on porcelain is 14.32:1; nothing washes it")
    }

    /// Scrolled, the small title sits on the brand's porcelain bar (drawn above it).
    func testTheScrolledTitleReadsAsInkOnTheBar() {
        let standard = StaffAppearance.navigation().standard
        let title = rgba(standard.titleTextAttributes[.foregroundColor] as? UIColor)
        XCTAssertEqual(title.rgb, rgba(UIColor(Palette.ink)).rgb)
        let bar = over(rgba(standard.backgroundColor), rgba(UIColor(Palette.porcelain)).rgb)
        XCTAssertGreaterThanOrEqual(BrandLook.contrast(title.rgb, bar), 4.5, "WCAG AA")
    }

    /// The cause, kept as a number: build 4's resting bar (porcelain at 0.92 over the title) left
    /// 1.17:1 -- the grey the screenshots showed.
    func testBuildFoursRestingBarWashedTheTitleOut() {
        let washed = seenContrast(title: UIColor(Palette.ink), bar: StaffAppearance.barFill)
        XCTAssertLessThan(washed, 1.2)
    }
}
