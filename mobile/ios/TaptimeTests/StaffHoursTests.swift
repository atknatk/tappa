import XCTest
@testable import Taptime

/// My hours' "today" is the BUSINESS's day (build 4). Build 1.0.0 (3) took it from the phone's UTC
/// date, so between the business's midnight and UTC's (23:00-24:00 UTC in Malta's winter) the screen
/// opened on the day before -- "No records this day." -- and greyed the real day out as future.
///
/// The business here is in Europe/Malta (UTC+1 in winter, +2 in summer), as the demo and the first
/// customers are; the phone is put in three zones in turn -- Cupertino, Tokyo, Malta -- by setting
/// the process's default time zone (Calendar.current and DateFormatter follow it), so a stray use
/// of the phone's calendar would show. The clock is injected: every instant is a fixed Date.
final class StaffHoursTests: XCTestCase {
    private let business = TimeZone(identifier: "Europe/Malta")!
    private let phones = ["America/Los_Angeles", "Asia/Tokyo", "Europe/Malta"]
    private var saved: TimeZone!

    override func setUp() {
        super.setUp()
        saved = NSTimeZone.default
    }

    override func tearDown() {
        NSTimeZone.default = saved
        super.tearDown()
    }

    // MARK: The server's answer, built as apphours.go builds it

    private func instant(_ iso: String) -> Date {
        ISO8601DateFormatter().date(from: iso)!
    }

    private func format(_ d: Date, _ pattern: String, _ zone: TimeZone) -> String {
        let f = DateFormatter()
        f.calendar = Calendar(identifier: .gregorian)
        f.locale = Locale(identifier: "en_US_POSIX")
        f.timeZone = zone
        f.dateFormat = pattern
        return f.string(from: d)
    }

    /// The business's date of an instant -- what the server writes in `date`.
    private func businessDate(_ d: Date) -> String { format(d, "yyyy-MM-dd", business) }

    private func record(_ at: Date, _ direction: String, state: String = "approved") -> HoursResponse.Record {
        HoursResponse.Record(date: businessDate(at), at: format(at, "HH:mm", business), venue: "Front door",
                             direction: direction, channel: "nfc", state: state, claim: nil)
    }

    /// This week (Monday first, on the business's calendar) at `now`, holding `records`.
    private func thisWeek(_ now: Date, _ records: [HoursResponse.Record]) -> HoursResponse {
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = business
        let start = cal.startOfDay(for: now)
        let weekday = cal.component(.weekday, from: start) // 1 = Sunday
        let monday = cal.date(byAdding: .day, value: -((weekday + 5) % 7), to: start)!
        let days = (0..<7).map { i in
            HoursResponse.Day(date: businessDate(cal.date(byAdding: .day, value: i, to: monday)!), workedMinutes: 0)
        }
        return HoursResponse(
            week: days[0].date, weeksVisible: 4, hasPrev: true, hasNext: false,
            totals: HoursResponse.Totals(workedMinutes: 0, awaitingMinutes: 0, openEntries: 0, checkInMissing: 0,
                                         truncated: false, complete: true),
            days: days, records: records, nextCursor: nil, waiting: nil)
    }

    /// /me's presence for a check-in at `since`: the instant, and the business's wall clock at it.
    private func offset(since: Date) -> Int? {
        StaffModel.businessOffset(inSince: ISO8601DateFormatter().string(from: since),
                                  inSinceLocal: format(since, "HH:mm", business))
    }

    private func check(_ now: Date, offset: Int?, records: [HoursResponse.Record], phone: String, _ what: String,
                       file: StaticString = #filePath, line: UInt = #line) {
        let week = thisWeek(now, records)
        let today = StaffModel.businessToday(now: now, offsetMinutes: offset, hours: week, records: records)
        let want = businessDate(now)
        XCTAssertEqual(today, want, "\(what), phone in \(phone)", file: file, line: line)
        let future = week.days.map(\.date).filter { StaffModel.isFuture($0, today: today) }
        XCTAssertEqual(future, week.days.map(\.date).filter { $0 > want }, "\(what): the cut-off, phone in \(phone)",
                       file: file, line: line)
        XCTAssertTrue(week.days.contains { $0.date == today }, "\(what): today is one of the week's days", file: file, line: line)
    }

    // MARK: The matrix

    /// Both sides of UTC's midnight and of Malta's, winter (+1) and summer (+2), and the week's turn
    /// (Malta's Monday while UTC is still on Sunday).
    private let instants = [
        "2027-01-06T22:30:00Z", // Malta Wed 23:30 -- before both midnights
        "2027-01-06T23:30:00Z", // Malta Thu 00:30 -- after Malta's, before UTC's: the bug's hour
        "2027-01-07T00:30:00Z", // Malta Thu 01:30 -- after both
        "2027-01-07T10:00:00Z", // Malta Thu 11:00 -- the ordinary day
        "2027-07-07T21:30:00Z", // Malta Wed 23:30 (summer)
        "2027-07-07T22:30:00Z", // Malta Thu 00:30 (summer) -- after Malta's, before UTC's
        "2027-07-07T23:30:00Z", // Malta Thu 01:30 (summer) -- still before UTC's
        "2027-07-08T00:30:00Z", // Malta Thu 02:30 (summer) -- after both
        "2027-01-10T22:30:00Z", // Malta Sun 23:30 -- the week's last day
        "2027-01-10T23:30:00Z", // Malta Mon 00:30 -- a new week while UTC is on Sunday
    ]

    /// Clocked in: /me's presence names the business's offset; no record of today is needed.
    func testClockedInTodayIsTheBusinessDayInEveryPhoneZone() {
        for phone in phones {
            NSTimeZone.default = TimeZone(identifier: phone)!
            // What a stray phone-calendar read would use (measured: Calendar.current and a new
            // DateFormatter follow the default; TimeZone.current keeps the machine's own zone).
            XCTAssertEqual(Calendar.current.timeZone.identifier, phone)
            XCTAssertEqual(DateFormatter().timeZone.identifier, phone)
            for iso in instants {
                let now = instant(iso)
                let since = now.addingTimeInterval(-25 * 60)
                // The week's earlier records only: the check-in alone must not be what decides.
                let earlier = [record(now.addingTimeInterval(-3 * 86_400), "in"), record(now.addingTimeInterval(-3 * 86_400 + 3600), "out")]
                    .filter { $0.date >= thisWeek(now, []).week }
                check(now, offset: offset(since: since), records: earlier, phone: phone, "clocked in at \(iso)")
            }
        }
    }

    /// Clocked out (no presence): a record dated today by the server puts "today" on its day.
    func testARecordTodayMakesItTheBusinessDayInEveryPhoneZone() {
        for phone in phones {
            NSTimeZone.default = TimeZone(identifier: phone)!
            for iso in instants {
                let now = instant(iso)
                let recs = [record(now.addingTimeInterval(-20 * 60), "out")]
                check(now, offset: nil, records: recs, phone: phone, "a record 20 min ago at \(iso)")
            }
        }
    }

    /// The offset from the presence pair: Malta's two, a zone behind UTC, a half-hour zone, and a
    /// business without a zone ("HH:MM UTC").
    func testTheOffsetComesFromThePresencePair() {
        XCTAssertEqual(StaffModel.businessOffset(inSince: "2027-01-06T23:30:12Z", inSinceLocal: "00:30"), 60)
        XCTAssertEqual(StaffModel.businessOffset(inSince: "2027-07-07T22:05:00Z", inSinceLocal: "00:05"), 120)
        XCTAssertEqual(StaffModel.businessOffset(inSince: "2027-01-07T03:00:00Z", inSinceLocal: "19:00"), -8 * 60)
        XCTAssertEqual(StaffModel.businessOffset(inSince: "2027-01-06T20:00:00Z", inSinceLocal: "01:30"), 5 * 60 + 30)
        XCTAssertEqual(StaffModel.businessOffset(inSince: "2027-01-06T08:56:00Z", inSinceLocal: "08:56 UTC"), 0)
        XCTAssertNil(StaffModel.businessOffset(inSince: "not a time", inSinceLocal: "08:56"))
        XCTAssertNil(StaffModel.businessOffset(inSince: "2027-01-06T08:56:00Z", inSinceLocal: ""))
    }

    /// Build 3's case, measured: 23:30 UTC on a Wednesday, a tap at Malta's 00:10 on Thursday. The
    /// old rule (the UTC date) said Wednesday -- no records -- and greyed Thursday, the tap's day.
    func testTheBugsHourOpensOnTheTapsDay() {
        let now = instant("2027-01-06T23:30:00Z")
        let recs = [record(instant("2027-01-06T23:10:00Z"), "in", state: "waiting")]
        XCTAssertEqual(recs[0].date, "2027-01-07")
        XCTAssertEqual(StaffModel.dayString(now), "2027-01-06", "the old rule's day")
        let today = StaffModel.businessToday(now: now, offsetMinutes: nil, hours: thisWeek(now, recs), records: recs)
        XCTAssertEqual(today, "2027-01-07")
        XCTAssertFalse(StaffModel.isFuture("2027-01-07", today: today))
        XCTAssertTrue(StaffModel.isFuture("2027-01-08", today: today))
    }

    /// The ordinary case: mid-morning, the business's day is the UTC day, with or without a signal.
    func testAnOrdinaryMorning() {
        let now = instant("2027-01-07T08:41:00Z")
        let recs = [record(instant("2027-01-07T07:56:00Z"), "in")]
        for offset in [nil, 60] as [Int?] {
            XCTAssertEqual(StaffModel.businessToday(now: now, offsetMinutes: offset, hours: thisWeek(now, recs), records: recs), "2027-01-07")
        }
    }

    /// The limit, named: /hours carries no zone and no date of today, so with the person not clocked
    /// in and no record yet on the business's new day, the UTC date stands -- the day before, in the
    /// bug's hour. No record is ever on a "future" day, though: the greyed day is empty.
    func testWithoutAPresenceOrARecordTodayTheUTCDateStands() {
        let now = instant("2027-01-06T23:30:00Z") // Malta Thu 00:30
        let recs = [record(instant("2027-01-06T17:00:00Z"), "out")] // Wed 18:00
        let today = StaffModel.businessToday(now: now, offsetMinutes: nil, hours: thisWeek(now, recs), records: recs)
        XCTAssertEqual(today, "2027-01-06")
        XCTAssertFalse(recs.contains { StaffModel.isFuture($0.date, today: today) })
    }

    /// A past week (hasNext true): no day of it is future, whatever today is.
    func testAPastWeekHasNoFutureDay() {
        let now = instant("2027-01-07T10:00:00Z")
        let last = thisWeek(now.addingTimeInterval(-7 * 86_400), [])
        let past = HoursResponse(week: last.week, weeksVisible: 4, hasPrev: true, hasNext: true, totals: last.totals,
                                 days: last.days, records: [], nextCursor: nil, waiting: nil)
        let today = StaffModel.businessToday(now: now, offsetMinutes: 60, hours: past, records: [])
        XCTAssertEqual(today, "2027-01-07")
        XCTAssertTrue(past.days.allSatisfy { !StaffModel.isFuture($0.date, today: today) })
    }

    /// The screen reads the server's clock (AppClient's ServerClock), not the phone's Date(): a
    /// phone whose clock is most of a day behind still opens on the server's day.
    @MainActor func testTheScreenReadsTheServersClock() {
        let local = instant("2027-01-06T10:00:00Z")
        let clock = ServerClock(localNow: { local })
        clock.observe(dateHeader: "Thu, 07 Jan 2027 09:00:00 GMT", sentAt: local, receivedAt: local)
        let client = AppClient(baseURL: URL(string: "https://example.invalid")!, clock: clock)
        let tap = TapModel(client: client, reader: FakePlaqueReader(), location: FakeLocation(), browser: FakeBrowser(), now: { local })
        let staff = StaffModel(tap: tap)
        XCTAssertEqual(staff.hoursToday, "2027-01-07")
    }

    // MARK: The duration chip (build 4)

    private func rec(_ date: String, _ at: String, _ direction: String, _ state: String, channel: String = "qr") -> HoursResponse.Record {
        HoursResponse.Record(date: date, at: at, venue: "Front door", direction: direction, channel: channel, state: state, claim: nil)
    }

    /// The green "0 h 41 min" chip is drawn only between an in and an out that both count. Build 3
    /// drew it for any in-out pair: two QR records waiting for the manager showed minutes as if counted.
    func testTheChipIsDrawnOnlyForACountedPair() {
        let d = "2027-01-07"
        XCTAssertEqual(StaffModel.countedPairMinutes(rec(d, "08:56", "in", "approved", channel: "manual"),
                                                     rec(d, "17:03", "out", "approved", channel: "manual")), 8 * 60 + 7)
        XCTAssertNil(StaffModel.countedPairMinutes(rec(d, "08:56", "in", "waiting"), rec(d, "09:37", "out", "waiting")),
                     "both waiting for the manager")
        XCTAssertNil(StaffModel.countedPairMinutes(rec(d, "08:56", "in", "approved"), rec(d, "09:37", "out", "waiting")),
                     "the out still waiting")
        XCTAssertNil(StaffModel.countedPairMinutes(rec(d, "08:56", "in", "waiting"), rec(d, "09:37", "out", "approved")),
                     "the in still waiting")
        XCTAssertNil(StaffModel.countedPairMinutes(rec(d, "08:56", "in", "rejected"), rec(d, "09:37", "out", "rejected")),
                     "both rejected")
        XCTAssertNil(StaffModel.countedPairMinutes(rec(d, "08:56", "in", "approved"), rec(d, "09:37", "out", "repeat")),
                     "a repeat tap is not counted")
        XCTAssertNil(StaffModel.countedPairMinutes(rec(d, "08:56", "out", "approved"), rec(d, "09:37", "in", "approved")),
                     "an out then an in is no pair")
        XCTAssertEqual(StaffModel.countedPairMinutes(rec(d, "22:00", "in", "approved"), rec("2027-01-08", "02:15", "out", "approved")),
                       4 * 60 + 15, "a night shift's pair crosses midnight")
    }
}
