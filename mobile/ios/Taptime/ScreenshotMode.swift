#if DEBUG
import Combine
import Foundation
import UIKit

// STORE SCREENSHOTS, DEBUG BUILDS ONLY. The whole file is inside `#if DEBUG`: a Release build --
// the one App Store Connect receives -- compiles none of it, and TaptimeApp reaches it only from
// its own `#if DEBUG` branch.
//
// WHY IT EXISTS. The app activates only with a key born in the Secure Enclave and bound by a real
// plaque read, so a simulator cannot sign in to the real server. Started with
//
//     -screenshotMode tap | result | today | hours | settings | missing
//
// the app draws its REAL screens -- TapViews.swift, StaffViews.swift, unchanged -- over canned
// answers: the AppClient is the real one, but its session's only protocol is DemoServer below, so
// nothing leaves the simulator. A made-up person ("Alex Morgan") at a made-up business ("Taptime
// Demo", place "Front door"): never a real employee or venue (user decision 2026-11-25).
//
// WHAT THE SHOTS SHOW IS WHAT APP REVIEW CAN SEE (build 4). The reviewer has no plaque: they clock in
// with the printed QR, which the server flags for the manager (CLAUDE.md §5, the QR channel), and the
// earlier records they find are the ones the demo business's manager entered by hand. So the press
// comes from the printed QR's /t link, is answered "flag" -- "Clocked in", "You can close the app.",
// no warm line --, today's records are QR and wait for the manager, the week's earlier days are
// manual. No "Shift until" and no usual shift: those need the owner to have marked shifts real
// (M16-48), which nothing here can show the reviewer has. Every word on screen is the app's own,
// from TapCopy and StaffCopy, in the state the data puts it in.
//
// WHAT IT DOES NOT DO. It weakens no check of the live path: the stand-ins (key, store, reader,
// location) are separate types used only here. The demo signer signs nothing -- it holds no key
// (DeviceKey.swift's "no software key" rule, SourceGuardTests). No location is read: the press's
// one reading is answered "none" at once. No reminder, widget share or lock-screen counter is
// written: the demo's presence goes to a store of its own.
enum ScreenshotMode {
    enum Shot: String, CaseIterable {
        /// The printed QR's tap screen: "Hello Alex Morgan", "Front door", "Clock in".
        case tap
        /// The same press, answered as a QR press is -- flagged: "Clocked in", "You can close the app."
        case result
        /// Today: at work since 08:56 (the QR clock-in), this week's counted hours.
        case today
        /// My hours: this week -- the manager's entries on the earlier days, today's two QR records
        /// "Waiting for your manager" and no duration chip between them (they are not counted yet).
        case hours
        /// Settings scrolled to its foot: "Delete my account", "Signs you out everywhere…" and the
        /// version, clear of the floating tab bar -- where App Review looks for account deletion.
        case settings
        /// Today with one missing clock-out, its drawer open.
        case missing
    }

    static let argument = "-screenshotMode"
    /// With a shot: the employer has My hours off (hoursWeeks 0) -- for the UI test of the tab.
    static let hoursOffArgument = "-hoursOff"
    /// With a shot: /me answers a server error, so the staff screens have no /me (UI test).
    static let meFailsArgument = "-meFails"

    /// The shot the launch arguments ask for, or nil (the app then starts as always).
    static func requested(_ args: [String] = ProcessInfo.processInfo.arguments) -> Shot? {
        guard let i = args.firstIndex(of: argument), args.indices.contains(i + 1) else {
            return nil
        }
        return Shot(rawValue: args[i + 1])
    }

    /// The app wired to the demo server, or nil when no shot was asked for.
    @MainActor static func appModel(baseURL: URL) -> AppModel? {
        guard let shot = requested() else {
            return nil
        }
        DemoServer.shot = shot
        DemoServer.hoursOff = ProcessInfo.processInfo.arguments.contains(hoursOffArgument)
        DemoServer.meFails = ProcessInfo.processInfo.arguments.contains(meFailsArgument)
        let client = AppClient(baseURL: baseURL, session: AppClient.makeSession(protocolClasses: [DemoServer.self]))
        let reader = DemoReader()
        let browser = SystemBrowser()
        let presence = PresenceSync(store: PresenceShareStore(defaults: UserDefaults(suiteName: "mt.taptime.app.screenshot") ?? .standard),
                                    reload: {}, counter: nil, enabled: { false })
        let app = AppModel(
            activation: ActivationModel(client: client, keys: DemoKeys(), store: DemoStore(), reader: reader),
            tap: TapModel(client: client, reader: reader, location: NoLocation(), browser: browser),
            browser: browser, presence: presence, reminder: NoReminder())
        ScreenshotDriver.shared.start(app, shot: shot, baseURL: baseURL)
        return app
    }
}

// MARK: - Getting to the shot

/// Walks the app to the asked screen through its own entries: a plaque link (as if it had launched
/// the app), the press, a tab, the missing-time card. Each step runs once, on the first answer
/// that allows it.
@MainActor
private final class ScreenshotDriver {
    static let shared = ScreenshotDriver()
    private var bag = Set<AnyCancellable>()
    private var pressed = false

    func start(_ app: AppModel, shot: ScreenshotMode.Shot, baseURL: URL) {
        switch shot {
        case .tap, .result:
            // AppModel holds a link that arrives before the record is read and routes it after.
            if let url = PlaqueURL.url(base: baseURL, sun: DemoData.plaqueQuery) {
                Task { await app.open(url) }
            }
            guard shot == .result else {
                return
            }
            app.tap.$screen.sink { [weak self, weak app] screen in
                guard let self = self, !self.pressed, case .tap(let view, nil) = screen, case .plaque = view.source else {
                    return
                }
                self.pressed = true
                Task { await app?.tap.press(want: view.direction) }
            }.store(in: &bag)
        case .today:
            return
        case .hours, .settings, .missing:
            // The tabs and the card exist once /me has answered.
            app.tap.$me.compactMap { $0 }.first().sink { [weak app] _ in
                Task {
                    guard let staff = app?.staff else { return }
                    switch shot {
                    case .hours: staff.show(.hours)
                    case .settings:
                        staff.show(.settings)
                        // Twice: the list may still grow once its switches' state is read.
                        for _ in 0..<2 {
                            try? await Task.sleep(nanoseconds: 1_500_000_000)
                            ScreenshotDriver.scrollToFoot()
                        }
                    default: await staff.openMissing()
                    }
                }
            }.store(in: &bag)
        }
    }
}

extension ScreenshotDriver {
    /// Scrolls the showing list (Settings) to its foot, where a person's swipe up comes to rest: the
    /// largest list on screen, set to its furthest offset -- the list's own bottom inset included, the
    /// room StaffViews leaves under the floating tab bar. Nothing in the screens is changed for it.
    static func scrollToFoot() {
        let windows = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.flatMap(\.windows)
        guard let window = windows.first(where: \.isKeyWindow) ?? windows.first else { return }
        var lists: [UIScrollView] = []
        func walk(_ v: UIView) {
            if let sv = v as? UIScrollView, sv is UICollectionView || sv is UITableView, !sv.isHidden, sv.window != nil,
               sv.convert(sv.bounds, to: window).intersects(window.bounds) {
                lists.append(sv)
            }
            v.subviews.forEach(walk)
        }
        walk(window)
        guard let list = lists.max(by: { $0.bounds.width * $0.bounds.height < $1.bounds.width * $1.bounds.height }) else { return }
        // A list sizes its rows as they come on screen, so its height is an estimate until the foot
        // is laid out (measured at the largest type size: one jump landed short): jump again until
        // the foot stops moving.
        for _ in 0..<12 {
            list.layoutIfNeeded()
            let foot = max(-list.adjustedContentInset.top, list.contentSize.height + list.adjustedContentInset.bottom - list.bounds.height)
            if abs(list.contentOffset.y - foot) < 0.5 {
                break
            }
            list.setContentOffset(CGPoint(x: list.contentOffset.x, y: foot), animated: false)
        }
    }
}

// MARK: - The stand-ins

/// An activated phone, as the Keychain record would say. The handle opens nothing.
private struct DemoStore: ActivationStore {
    func load() -> ActivationRecord? {
        ActivationRecord(deviceId: DemoData.deviceID, employeeName: DemoData.person, keyHandle: Data("screenshot".utf8))
    }

    func save(_ record: ActivationRecord) throws {}
    func clear() {}
}

/// Hands back a signer that holds no key. It can make no new key: activation is not reachable here.
private struct DemoKeys: DeviceKeyFactory {
    var isAvailable: Bool { true }
    func newKey() throws -> DeviceSigner { throw DeviceKeyError.keyUnavailable }
    func restore(_ handle: Data) throws -> DeviceSigner { DemoSigner() }
}

/// The demo server checks no signature, so the bytes are a fixed placeholder, not a signature.
private struct DemoSigner: DeviceSigner {
    var publicPoint: Data { Data(count: DevicePublicKey.pointLength) }
    var persistentHandle: Data { Data("screenshot".utf8) }
    func sign(_ message: Data) throws -> Data { Data("screenshot".utf8) }
}

/// "This iPhone reads plaques" (the simulator has no reader); a read never starts here.
private final class DemoReader: PlaqueReading {
    var isAvailable: Bool { true }
    func read(alert: String, completion: @escaping (PlaqueReadResult) -> Void) {
        completion(.cancelled)
    }
}

/// The press's location reading, answered "none" at once: nothing is read.
private final class NoLocation: TapLocating {
    func readOnce(pressedAt: Date, timeout: TimeInterval, completion: @escaping (TapLocationReport) -> Void) {
        completion(.none)
    }
}

private final class NoReminder: ReminderScheduling {
    func apply(_ me: MeResponse?, offset: TimeInterval) {}
    func cancel() {}
}

// MARK: - The demo server

/// Answers every request of the demo session in memory, in the wire contract's shapes.
private final class DemoServer: URLProtocol {
    static var shot: ScreenshotMode.Shot = .today
    /// The employer has My hours off: /me says hoursWeeks 0 (ScreenshotMode.hoursOffArgument).
    static var hoursOff = false
    /// /me fails (ScreenshotMode.meFailsArgument).
    static var meFails = false
    /// The press was answered: /me says "at work" from then on (the tap and result shots).
    private static var clockedIn = false

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let url = request.url else {
            client?.urlProtocol(self, didFailWithError: URLError(.badURL))
            return
        }
        let (status, object) = DemoServer.answer(path: url.path, body: DemoServer.bodyBytes(of: request))
        let data = (try? JSONSerialization.data(withJSONObject: object)) ?? Data()
        let headers = ["Content-Type": "application/json", "Cache-Control": "no-store"]
        guard let resp = HTTPURLResponse(url: url, statusCode: status, httpVersion: "HTTP/1.1", headerFields: headers) else {
            client?.urlProtocol(self, didFailWithError: URLError(.badServerResponse))
            return
        }
        client?.urlProtocol(self, didReceive: resp, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: data)
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}

    /// At work: since the press in the tap and result shots; in My hours clocked out again (in and
    /// out by QR, the reviewer's path); at work since 08:56 everywhere else.
    private static var atWork: Bool {
        switch shot {
        case .tap, .result: return clockedIn
        case .hours: return false
        default: return true
        }
    }

    private static func answer(path: String, body: Data) -> (Int, Any) {
        let now = Date()
        switch path {
        case AppClient.Path.me:
            if meFails {
                return (500, ["error": "server_error"])
            }
            return (200, DemoData.me(atWork: atWork, missing: shot == .missing, hoursOff: hoursOff, now: now))
        case AppClient.Path.tapStart:
            return (200, DemoData.tapStart)
        case AppClient.Path.nonce:
            return (200, ["nonce": Base64URL.encode(Data(repeating: 0x5A, count: 32)),
                          "expiresAt": DemoData.instant(now.addingTimeInterval(120))])
        case AppClient.Path.tap:
            clockedIn = true
            return (200, DemoData.tapAnswer)
        case AppClient.Path.hours:
            let week = (try? JSONSerialization.jsonObject(with: body)) as? [String: Any]
            return (200, DemoData.hours(week: week?["week"] as? String, shot: shot, now: now))
        case AppClient.Path.claims:
            return (200, DemoData.claims(missing: shot == .missing, now: now))
        default:
            return (404, ["error": "not_found"])
        }
    }

    /// URLSession hands a protocol the body as a stream, not as httpBody.
    private static func bodyBytes(of req: URLRequest) -> Data {
        if let b = req.httpBody {
            return b
        }
        guard let s = req.httpBodyStream else {
            return Data()
        }
        s.open()
        defer { s.close() }
        var out = Data()
        var buf = [UInt8](repeating: 0, count: 4096)
        while s.hasBytesAvailable {
            let n = s.read(&buf, maxLength: buf.count)
            if n <= 0 {
                break
            }
            out.append(buf, count: n)
        }
        return out
    }
}

// MARK: - The demo data

/// One made-up person's morning. The status bar of the shots says 9:41: in at 08:56 with the printed
/// QR, so Today's counter reads 0:45; in My hours out again at 09:37. Days and instants follow the
/// real clock, so the week is always the current one (on a Monday it has no earlier day to show).
private enum DemoData {
    static let person = "Alex Morgan"
    static let business = "Taptime Demo"
    static let place = "Front door"
    static let deviceID = "6f1c2a4e-8b3d-4c5a-9e7f-1a2b3c4d5e6f"
    /// The printed QR's query (a plaque's static QR: the /t route with its UID only); it goes to the
    /// demo server only.
    static let plaqueQuery = "tag=04DEMO00000000"

    /// The minutes between "in at 08:56" and the status bar's 9:41.
    static let minutesIn = 45
    /// Today's QR records: in, and in My hours out again.
    static let todayIn = "08:56"
    static let todayOut = "09:37"

    static var brand: [String: Any] { ["name": business, "logo": NSNull(), "accent": NSNull()] }

    static var tapStart: [String: Any] {
        ["employeeName": person, "locationName": place, "brand": brand, "direction": "in", "qr": true,
         "context": "screenshot-demo-context"]
    }

    static var tapAnswer: [String: Any] {
        // A printed QR proves no presence at the venue: the server flags the record for the manager.
        ["outcome": "recorded", "verdict": "flag", "direction": "in", "venue": place, "at": todayIn,
         "businessType": "other", "practice": false]
    }

    static func me(atWork: Bool, missing: Bool, hoursOff: Bool, now: Date) -> [String: Any] {
        // No "shift": the usual shift is sent only while the owner marked shifts real (M16-48).
        var me: [String: Any] = [
            "employeeName": person, "brand": brand, "direction": atWork ? "out" : "in",
            "missingTimes": missing ? 1 : 0, "hoursWeeks": hoursOff ? 0 : 8, "businessName": business,
        ]
        if atWork {
            let since = now.addingTimeInterval(-Double(minutesIn * 60))
            // No shiftEndsAt either (no "Shift until"): the reminder is the 10-hour one.
            me["presence"] = [
                "inSince": instant(since), "inSinceLocal": todayIn,
                "shiftEndsAt": NSNull(), "shiftEndsAtLocal": NSNull(),
                "remindAt": instant(since.addingTimeInterval(10 * 3600)),
                "showUntil": instant(since.addingTimeInterval(12 * 3600)),
                "staleAt": instant(since.addingTimeInterval(18 * 3600)),
            ]
        }
        return me
    }

    /// The manager's entries for a week, Monday first (round clocks, as typed by hand): nil is a day
    /// off.
    private static let pattern: [(String, String)?] = [
        ("09:00", "17:00"), ("09:00", "17:30"), nil, ("08:30", "16:30"), ("09:00", "17:00"), nil, ("10:00", "16:00"),
    ]

    /// The week as /hours answers it: the earlier days entered by the manager and counted; today the
    /// QR clock-in (and in My hours the QR clock-out), both waiting for the manager -- so the day's
    /// minutes are the summary's "not counted yet" and no day total, and the week's waiting count.
    static func hours(week: String?, shot: ScreenshotMode.Shot, now: Date) -> [String: Any] {
        let today = StaffModel.dayString(now)
        let thisMonday = monday(of: now)
        let first = week.flatMap(StaffModel.day) ?? thisMonday
        let missing = shot == .missing
        var days: [[String: Any]] = []
        var records: [[String: Any]] = []
        var worked = 0
        var awaiting = 0
        var open = 0
        var waiting = 0
        for i in 0..<7 {
            guard let d = calendar.date(byAdding: .day, value: i, to: first) else { continue }
            let date = StaffModel.dayString(d)
            var minutes = 0
            if date == today {
                records.append(record(date, todayIn, "in", channel: "qr", state: "waiting"))
                waiting += 1
                if shot == .hours {
                    records.append(record(date, todayOut, "out", channel: "qr", state: "waiting"))
                    waiting += 1
                    awaiting += clock(todayOut) - clock(todayIn)
                } else {
                    open += 1
                }
            } else if missing && date == yesterday(now) {
                records.append(record(date, "08:58", "in", channel: "nfc", state: "approved"))
                open += 1
            } else if date < today, case let (a, b)? = pattern[i] {
                records.append(record(date, a, "in", channel: "manual", state: "approved"))
                records.append(record(date, b, "out", channel: "manual", state: "approved"))
                minutes = clock(b) - clock(a)
            }
            worked += minutes
            days.append(["date": date, "workedMinutes": minutes])
        }
        return [
            "week": StaffModel.dayString(first), "weeksVisible": 8, "hasPrev": true, "hasNext": first < thisMonday,
            "totals": ["workedMinutes": worked, "awaitingMinutes": awaiting, "openEntries": open, "checkInMissing": 0,
                       "truncated": false, "complete": open == 0 && awaiting == 0],
            "days": days, "records": records, "nextCursor": NSNull(), "waiting": ["records": waiting, "claims": 0],
        ]
    }

    static func claims(missing: Bool, now: Date) -> [String: Any] {
        guard missing else {
            return ["open": [], "sent": []]
        }
        let open: [String: Any] = [
            "context": "screenshot-demo-claim", "kind": "out", "anchorDate": yesterday(now), "anchorAt": "08:58",
            "day": "yesterday", "windowFrom": ["at": "08:58", "inclusive": false],
            "windowTo": ["at": "23:59", "inclusive": true], "prefill": "17:00",
        ]
        return ["open": [open], "sent": []]
    }

    private static func record(_ date: String, _ at: String, _ direction: String, channel: String, state: String) -> [String: Any] {
        ["date": date, "at": at, "venue": place, "direction": direction, "channel": channel, "state": state,
         "claim": NSNull()]
    }

    private static var calendar: Calendar {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = TimeZone(identifier: "UTC") ?? .current
        c.firstWeekday = 2
        return c
    }

    /// The Monday of `d`'s week, on the UTC calendar StaffModel names days with.
    private static func monday(of d: Date) -> Date {
        let start = calendar.startOfDay(for: d)
        let weekday = calendar.component(.weekday, from: start) // 1 = Sunday
        return calendar.date(byAdding: .day, value: -((weekday + 5) % 7), to: start) ?? start
    }

    private static func yesterday(_ now: Date) -> String {
        StaffModel.dayString(now.addingTimeInterval(-86_400))
    }

    private static func clock(_ hm: String) -> Int {
        let p = hm.split(separator: ":").compactMap { Int($0) }
        return p.count == 2 ? p[0] * 60 + p[1] : 0
    }

    static func instant(_ d: Date) -> String {
        ISO8601DateFormatter().string(from: d)
    }
}
#endif
