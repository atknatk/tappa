#if DEBUG
import Foundation
import UIKit

// THE REVIEW-PATH FIXTURE, DEBUG BUILDS ONLY. The whole file is inside `#if DEBUG`: a Release build --
// the one App Store Connect receives -- compiles none of it (scripts/mobile-ios-test.sh step 4 reads
// the built binary for it), and TaptimeApp reaches it only from its own `#if DEBUG` branch.
//
// WHY IT EXISTS. The UI test TaptimeUITests/ReviewPathUITests.swift walks App Review's path end to end
// on a simulator, on every run of .github/workflows/ios-ui.yml: the invitation link, "My phone can't
// tap", the code, "Are you the manager? Approve it on this phone", Today, clock in and out, My hours,
// Settings, "Delete my account". Started with
//
//     -reviewFixture
//
// the app draws its REAL screens over an in-memory server (FixtureServer, a URLProtocol: nothing
// leaves the simulator) at an origin that is no real host (`review.fixture.invalid`). Every name in it
// is invented ("Jordan Example" at "Example Bistro", place "Front door"): the run's screenshots are a
// public artifact.
//
// WHY NOT THE GO SERVER. A simulator has no Secure Enclave and the app makes no software key
// (DeviceKey.swift, SourceGuardTests), so it could not sign a single request the real server
// checks; and the panel half of the approval is a web page in Safari, which the UI test cannot drive
// inside the app's flow. The panel's half is measured over HTTP instead
// (internal/handler/approvehere_landing_db_test.go).
//
// THE TWO STAND-INS FOR WHAT A SIMULATOR LACKS:
//   - the manager's approval: the waiting screen's link opens the panel in Safari; here the browser
//     stand-in, asked to open the People page, approves the open request as the manager would there;
//   - the camera: the simulator has no camera or NFC, so the QR clock-in step sends the same server
//     request the camera link would send. When the app comes back to the front (the test leaves it
//     with the Home button and brings it back, as a person does to scan with the Camera app), the
//     printed QR's link is delivered exactly as RootView.onOpenURL delivers a Universal Link
//     (AppModel.linkArrived, then AppModel.open), so tap/start and the press are the app's own.
//
// WHAT IT DOES NOT DO. It weakens no check of the live path: the stand-ins are separate types used
// only here. The signer signs nothing -- it holds no key. No location is read. No reminder, widget
// share or lock-screen counter is written.
enum ReviewFixture {
    static let argument = "-reviewFixture"
    /// No real host: `.invalid` never resolves (RFC 6761), and the URLProtocol answers first anyway.
    static let baseURL = URL(string: "https://review.fixture.invalid")!
    /// The invitation the test pastes: a code of the real shape (43 characters, 32 bytes).
    static let inviteCode = "AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA"
    /// The printed QR of the demo plaque (a plaque's static QR: the /t route with its UID only).
    static let qrLink = URL(string: "https://review.fixture.invalid/t?tag=04A1B2C3D4E5F6")!

    static func requested(_ args: [String] = ProcessInfo.processInfo.arguments) -> Bool {
        args.contains(argument)
    }

    /// The app wired to the fixture, or nil when the launch did not ask for it.
    @MainActor static func appModel() -> AppModel? {
        guard requested() else {
            return nil
        }
        let client = AppClient(baseURL: baseURL, session: AppClient.makeSession(protocolClasses: [FixtureServer.self]))
        let reader = FixtureReader()
        let browser = FixtureBrowser()
        let presence = PresenceSync(store: PresenceShareStore(defaults: UserDefaults(suiteName: "mt.taptime.app.reviewfixture") ?? .standard),
                                    reload: {}, counter: nil, enabled: { false })
        let app = AppModel(
            activation: ActivationModel(client: client, keys: FixtureKeys(), store: FixtureStore(), reader: reader),
            tap: TapModel(client: client, reader: reader, location: FixtureNoLocation(), browser: browser),
            browser: browser, presence: presence, reminder: FixtureNoReminder())
        FixtureCamera.shared.install(app)
        return app
    }
}

// MARK: - The camera stand-in

/// Delivers the printed QR's link each time the activated app comes back to the front -- the camera
/// link's own entry (see the file's header).
@MainActor
private final class FixtureCamera {
    static let shared = FixtureCamera()
    private weak var app: AppModel?
    private var observer: NSObjectProtocol?

    func install(_ app: AppModel) {
        self.app = app
        observer = NotificationCenter.default.addObserver(forName: UIApplication.willEnterForegroundNotification,
                                                          object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.cameraLink() }
        }
    }

    private func cameraLink() {
        guard let app = app, app.activation.device != nil, app.activation.screen == .activated else {
            return
        }
        app.linkArrived()
        Task { await app.open(ReviewFixture.qrLink) }
    }
}

// MARK: - The stand-ins

/// The activation record, in memory only.
private final class FixtureStore: ActivationStore {
    private var record: ActivationRecord?
    func load() -> ActivationRecord? { record }
    func save(_ record: ActivationRecord) throws { self.record = record }
    func clear() { record = nil }
}

/// Hands back a signer that holds no key.
private struct FixtureKeys: DeviceKeyFactory {
    var isAvailable: Bool { true }
    func newKey() throws -> DeviceSigner { FixtureSigner() }
    func restore(_ handle: Data) throws -> DeviceSigner { FixtureSigner() }
}

/// The fixture server checks no signature, so the bytes are a fixed placeholder, not a signature.
private struct FixtureSigner: DeviceSigner {
    var publicPoint: Data { Data([0x04]) + Data(repeating: 0x2A, count: DevicePublicKey.pointLength - 1) }
    var persistentHandle: Data { Data("review-fixture".utf8) }
    func sign(_ message: Data) throws -> Data { Data("review-fixture".utf8) }
}

/// A simulator has no NFC reader: the tap step shows its notice and "My phone can't tap".
private final class FixtureReader: PlaqueReading {
    var isAvailable: Bool { false }
    func read(alert: String, completion: @escaping (PlaqueReadResult) -> Void) {
        completion(.cancelled)
    }
}

/// The press's location reading, answered "none" at once: nothing is read.
private final class FixtureNoLocation: TapLocating {
    func readOnce(pressedAt: Date, timeout: TimeInterval, completion: @escaping (TapLocationReport) -> Void) {
        completion(.none)
    }
}

private final class FixtureNoReminder: ReminderScheduling {
    func apply(_ me: MeResponse?, offset: TimeInterval) {}
    func cancel() {}
}

/// Safari's stand-in. The People page is where the manager approves the open request
/// (AppModel.openPeople); anything else is only noted.
private final class FixtureBrowser: BrowserOpening {
    func open(_ url: URL) {
        if url.path == "/admin/employees" {
            FixtureServer.approve()
        }
    }
}

// MARK: - The in-memory server

/// Answers every request of the fixture session in memory, in the wire contract's shapes.
private final class FixtureServer: URLProtocol {
    private struct State {
        var approval = "none" // none | waiting | approved
        var atWork = false
        var inSince: Date?
        var records: [(date: String, at: String, direction: String)] = []
        var deleted = false
    }

    private static let lock = NSLock()
    private static var state = State()

    static let person = "Jordan Example"
    static let business = "Example Bistro"
    static let place = "Front door"
    static let deviceID = "3b0f6c1e-7d2a-4e8b-9c5f-2a1d4e6b8c0f"
    static let activationID = "9d4e2b7a-1c3f-4a5e-8b6d-0f2e4a6c8b1d"

    static func approve() {
        lock.lock()
        defer { lock.unlock() }
        if state.approval == "waiting" {
            state.approval = "approved"
        }
    }

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let url = request.url else {
            client?.urlProtocol(self, didFailWithError: URLError(.badURL))
            return
        }
        let (status, object) = FixtureServer.answer(path: url.path, body: FixtureServer.bodyBytes(of: request))
        var data = Data()
        var headers = ["Cache-Control": "no-store"]
        if let object = object {
            data = (try? JSONSerialization.data(withJSONObject: object)) ?? Data()
            headers["Content-Type"] = "application/json"
        }
        guard let resp = HTTPURLResponse(url: url, statusCode: status, httpVersion: "HTTP/1.1", headerFields: headers) else {
            client?.urlProtocol(self, didFailWithError: URLError(.badServerResponse))
            return
        }
        client?.urlProtocol(self, didReceive: resp, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: data)
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}

    private static var brand: [String: Any] { ["name": business, "logo": NSNull(), "accent": NSNull()] }

    private static func nonce() -> String {
        Base64URL.encode(Data(repeating: 0x5A, count: 32))
    }

    private static func instant(_ d: Date) -> String {
        ISO8601DateFormatter().string(from: d)
    }

    private static func clock(_ d: Date) -> String {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.timeZone = TimeZone(identifier: "UTC")
        f.dateFormat = "HH:mm"
        return f.string(from: d)
    }

    private static func answer(path: String, body: Data) -> (Int, Any?) {
        lock.lock()
        defer { lock.unlock() }
        let now = Date()
        switch path {
        case AppClient.Path.lookup:
            return (200, ["employeeName": person, "businessName": business, "locationName": place, "wifiSsid": NSNull(),
                          "secondDevice": false, "brand": brand, "managerApproval": true])
        case AppClient.Path.bind:
            return (200, ["activationId": activationID, "challenge": nonce()])
        case AppClient.Path.approval:
            state.approval = "waiting"
            return (200, ["state": "waiting", "pairingCode": "482915", "expiresAt": instant(now.addingTimeInterval(15 * 60))])
        case AppClient.Path.approvalStatus:
            if state.approval == "approved" {
                return (200, ["state": "approved", "deviceId": deviceID, "employeeName": person])
            }
            return (200, ["state": "waiting", "pairingCode": "482915", "expiresAt": instant(now.addingTimeInterval(15 * 60))])
        case AppClient.Path.nonce:
            return (200, ["nonce": nonce(), "expiresAt": instant(now.addingTimeInterval(120))])
        case AppClient.Path.me:
            if state.deleted {
                return (401, nil)
            }
            return (200, me(now: now))
        case AppClient.Path.tapStart:
            return (200, ["employeeName": person, "locationName": place, "brand": brand,
                          "direction": state.atWork ? "out" : "in", "qr": true, "context": "review-fixture-context"])
        case AppClient.Path.tap:
            let direction = state.atWork ? "out" : "in"
            let at = clock(now)
            state.records.append((StaffModel.dayString(now), at, direction))
            state.atWork.toggle()
            state.inSince = state.atWork ? now : nil
            // A printed QR proves no presence at the venue: the record is flagged for the manager
            // (CLAUDE.md §5, the QR channel), exactly as the real server answers it.
            return (200, ["outcome": "recorded", "verdict": "flag", "direction": direction, "venue": place, "at": at,
                          "businessType": "other", "practice": false])
        case AppClient.Path.hours:
            let week = (try? JSONSerialization.jsonObject(with: body)) as? [String: Any]
            return (200, hours(week: week?["week"] as? String, now: now))
        case AppClient.Path.claims:
            return (200, ["open": [], "sent": []])
        case AppClient.Path.accountDelete:
            state.deleted = true
            return (204, nil)
        case AppClient.Path.revoke:
            state.deleted = true
            return (204, nil)
        default:
            return (404, ["error": "not_found"])
        }
    }

    private static func me(now: Date) -> [String: Any] {
        var me: [String: Any] = [
            "employeeName": person, "brand": brand, "direction": state.atWork ? "out" : "in",
            "missingTimes": 0, "hoursWeeks": 4, "businessName": business,
        ]
        if state.atWork, let since = state.inSince {
            me["presence"] = [
                "inSince": instant(since), "inSinceLocal": clock(since),
                "showUntil": instant(since.addingTimeInterval(12 * 3600)),
                "staleAt": instant(since.addingTimeInterval(18 * 3600)),
            ]
        }
        return me
    }

    private static func hours(week: String?, now: Date) -> [String: Any] {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: "UTC") ?? .current
        let start = calendar.startOfDay(for: now)
        let weekday = calendar.component(.weekday, from: start) // 1 = Sunday
        let thisMonday = calendar.date(byAdding: .day, value: -((weekday + 5) % 7), to: start) ?? start
        let first = week.flatMap(StaffModel.day) ?? thisMonday
        var days: [[String: Any]] = []
        var records: [[String: Any]] = []
        for i in 0..<7 {
            guard let d = calendar.date(byAdding: .day, value: i, to: first) else { continue }
            let date = StaffModel.dayString(d)
            days.append(["date": date, "workedMinutes": 0])
            for r in state.records where r.date == date {
                records.append(["date": r.date, "at": r.at, "venue": place, "direction": r.direction, "channel": "qr",
                                "state": "waiting", "claim": NSNull()])
            }
        }
        let open = state.atWork ? 1 : 0
        return [
            "week": StaffModel.dayString(first), "weeksVisible": 4, "hasPrev": true, "hasNext": first < thisMonday,
            "totals": ["workedMinutes": 0, "awaitingMinutes": 0, "openEntries": open, "checkInMissing": 0,
                       "truncated": false, "complete": open == 0],
            "days": days, "records": records, "nextCursor": NSNull(),
            "waiting": ["records": records.count, "claims": 0],
        ]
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
#endif
