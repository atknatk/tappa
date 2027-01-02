import SwiftUI

// The staff screens' state (the native shell of 2026-11-24, the Android app's twin): three tabs --
// Today, My hours, Settings -- and the missing-time sheet. It reads with the device TapModel already
// holds; it writes only a claim, a sign-out and a deletion request. Nothing it reads is stored on the
// phone (My hours stay off the device, M16-33).
@MainActor
final class StaffModel: ObservableObject {
    enum Tab { case today, hours, settings }

    enum Confirm { case signOut, delete }

    @Published var tab: Tab = .today
    // Today
    @Published private(set) var week: HoursResponse?
    @Published private(set) var claims: [ClaimsResponse.Open]?
    /// The person's own claims, shown under the record (M16-44); read with the list, never kept.
    @Published private(set) var sent: [ClaimsResponse.Sent] = []
    @Published private(set) var claimIndex = 0
    @Published private(set) var claimBusy = false
    @Published private(set) var claimProblem: String?
    /// The time the server last answered "outside_window" to: its "does not fit" is about THAT
    /// time, so it stands only while the wheel still shows it.
    @Published private(set) var claimRefusedAt: String?
    @Published var notice: String?
    // My hours
    @Published private(set) var hours: HoursResponse?
    @Published private(set) var records: [HoursResponse.Record] = []
    @Published private(set) var hoursBusy = false
    @Published private(set) var hoursFailed = false
    // Settings
    @Published var remind = StaffNotifier.enabled
    @Published private(set) var notificationsOff = false
    /// The lock-screen counter's switch (M16-47; iOS 16.2+ only) and whether the system's own
    /// Live Activities switch for Taptime is off.
    @Published var counter = LiveCounter.enabled
    @Published private(set) var activitiesOff = false
    @Published var confirm: Confirm?
    @Published private(set) var confirmBusy = false
    @Published private(set) var confirmFailed = false
    /// The device a claim was answered "not_active" for in this session: that person is
    /// deactivated, so their deletion request signs nothing out and its words say so (M16-38). /me
    /// carries no such fact, so this is the one signal the app has; it is held in memory only.
    /// It belongs to ONE person: cleared when this phone is signed out or the account deletion is
    /// sent (forgetPerson), and bound to the device, so a new activation -- a new device id, maybe
    /// another person on a shared phone -- never inherits it.
    @Published private(set) var notActiveDevice: String?
    var notActive: Bool { notActiveDevice != nil && notActiveDevice == tap.identity?.deviceID }

    let tap: TapModel
    /// The person's own sign-out (either act): back to activation.
    var onForgotten: (() -> Void)?

    init(tap: TapModel) {
        self.tap = tap
    }

    private var me: MeResponse? { tap.me }

    // MARK: Tabs

    /// M16-33: My hours is read only while the employer has it on (hoursWeeks > 0). Off, Today has
    /// no card and the tab -- always there since build 4, so a reviewer does not meet a hidden
    /// feature -- says only StaffCopy.hoursNotOn and reads nothing.
    nonisolated static func hoursOn(_ me: MeResponse?) -> Bool { (me?.hoursWeeks ?? 0) > 0 }

    /// What the My hours tab shows. "Off" needs /me's own answer: without one (the shell is drawn
    /// with no /me only when home()'s read failed) nothing is known, and the tab says it could not
    /// reach the server -- never that the employer has it off.
    enum HoursTab: Equatable { case unknown, off, on }

    nonisolated static func hoursTab(_ me: MeResponse?) -> HoursTab {
        guard let me = me else { return .unknown }
        return (me.hoursWeeks ?? 0) > 0 ? .on : .off
    }

    func show(_ t: Tab) {
        tab = t
        switch t {
        case .today: Task { await refreshToday() }
        case .hours: Task { await loadHours(week: nil, after: nil) }
        case .settings: Task { await refreshNotificationState() }
        }
    }

    func refreshToday() async {
        guard let id = tap.identity, (me?.hoursWeeks ?? 0) > 0 else {
            week = nil
            return
        }
        do {
            week = try await tap.api.hours(id, week: nil, after: nil)
        } catch AppAPIError.unauthenticated {
            signedOut()
        } catch {
            // The summary card simply waits for the next read.
        }
    }

    /// Any staff read answered 401 (after the clock retry) takes the home screen's path: the
    /// reminder, the widget and the counter are cleared and the activation screens say "This phone
    /// was signed out" (the Android twin: StaffFlow.Answer.SignedOut -> clearPresence +
    /// activationEntry(SIGNED_OUT)). Nothing of the sheet survives into the next activation.
    private func signedOut() {
        forgetPerson()
        tap.staffReadSignedOut()
    }

    /// The person leaves this phone (signed out by the server, or by themselves, or the deletion
    /// request sent): nothing of theirs stays for whoever activates next.
    func forgetPerson() {
        claims = nil
        sent = []
        claimIndex = 0
        claimProblem = nil
        claimRefusedAt = nil
        notActiveDevice = nil
    }

    // MARK: My hours

    func loadHours(week: String?, after: String?) async {
        guard let id = tap.identity else { return }
        guard StaffModel.hoursOn(me) else {
            clearHours()
            return
        }
        hoursBusy = true
        hoursFailed = false
        defer { hoursBusy = false }
        do {
            var cursor = after
            let r: HoursResponse
            do {
                r = try await tap.api.hours(id, week: week, after: cursor)
            } catch let e as AppAPIError where cursor != nil && StaffModel.cursorRefused(e) {
                // "Show more" refused: the cursor is no longer this person's and week's (an older
                // shape, another walk). Page one of the same week again, quietly, replacing the list
                // -- the same cursor again would be the same 400.
                cursor = nil
                r = try await tap.api.hours(id, week: week, after: nil)
            }
            records = cursor == nil ? r.records : records + r.records
            hours = r
        } catch AppAPIError.refused(.notFound, _) {
            // The employer turned My hours off while it was open (M16-33): the screen closes, it
            // says why, and /me is read again so the tab says it is off.
            hoursTurnedOff()
            notice = StaffCopy.hoursOff
            await tap.syncPresence()
        } catch AppAPIError.unauthenticated {
            signedOut()
        } catch {
            hoursFailed = true
        }
    }

    /// A fresh /me changed whether My hours is on (the staff shell's onChange, here so a unit test
    /// can drive it). Off: nothing of it stays and Today shows. On while the tab shows (it said
    /// "unknown" or "off" until now): the week is read at once, not at the next tab change.
    func hoursOnChanged(_ on: Bool) async {
        if !on {
            hoursTurnedOff()
        } else if tab == .hours {
            await loadHours(week: nil, after: nil)
        }
    }

    /// My hours is off: nothing of it is kept and its screen, if showing, gives way to Today.
    func hoursTurnedOff() {
        clearHours()
        if tab == .hours {
            tab = .today
        }
    }

    /// Nothing of My hours is kept; the tab showing stays.
    private func clearHours() {
        hours = nil
        records = []
        week = nil
    }

    /// "No records this day" is true only when the loaded pages hold the whole week (the browser's
    /// WholeWeek): while a next cursor exists, the day's records may all be on a later page while
    /// its total -- the whole week's -- already shows.
    func saysNoRecords(on date: String) -> Bool {
        hours?.nextCursor == nil && !records.contains { $0.date == date }
    }

    /// A 400 to a signed read: bad_request, or a code this version does not know.
    nonisolated static func cursorRefused(_ e: AppAPIError) -> Bool {
        switch e {
        case .refused(let code, _): return code == .badRequest
        case .unexpected(status: 400): return true
        default: return false
        }
    }

    func shiftWeek(_ days: Int) {
        guard let h = hours, let d = StaffModel.day(h.week), let moved = Calendar(identifier: .gregorian).date(byAdding: .day, value: days, to: d) else {
            return
        }
        Task { await loadHours(week: StaffModel.dayString(moved), after: nil) }
    }

    nonisolated static func day(_ s: String) -> Date? {
        let f = DateFormatter()
        f.calendar = Calendar(identifier: .gregorian)
        f.locale = Locale(identifier: "en_US_POSIX")
        f.timeZone = TimeZone(identifier: "UTC")
        f.dateFormat = "yyyy-MM-dd"
        return f.date(from: s)
    }

    nonisolated static func dayString(_ d: Date) -> String {
        let f = DateFormatter()
        f.calendar = Calendar(identifier: .gregorian)
        f.locale = Locale(identifier: "en_US_POSIX")
        f.timeZone = TimeZone(identifier: "UTC")
        f.dateFormat = "yyyy-MM-dd"
        return f.string(from: d)
    }

    // MARK: The business's day (build 4)

    /// My hours' "today": the day it opens on while none is chosen, and the last day that is not
    /// greyed out as future. It is the BUSINESS's day -- the server dates every record and every day
    /// on the business's own calendar (apphours.go) -- read at the server's clock, never the phone's
    /// calendar or time zone.
    var hoursToday: String {
        let offset = me?.presence.flatMap { StaffModel.businessOffset(inSince: $0.inSince, inSinceLocal: $0.inSinceLocal) }
        return StaffModel.businessToday(now: tap.api.clock.now(), offsetMinutes: offset, hours: hours, records: records)
    }

    /// The business's offset from UTC in minutes, read off /me's presence: `inSince` is the open
    /// check-in's instant, `inSinceLocal` the business's wall clock at it ("HH:MM", or "HH:MM UTC" for
    /// a business without a zone -- then 0). The pair names the offset modulo a day; real offsets lie
    /// in -12 h ... +14 h, so a remainder above +14 h is the negative one (the 12-14 h overlap is read
    /// as east). nil when either field does not read.
    nonisolated static func businessOffset(inSince: String, inSinceLocal: String) -> Int? {
        guard let at = Presence.instant(inSince) else { return nil }
        let p = inSinceLocal.prefix(5).split(separator: ":").compactMap { Int($0) }
        guard p.count == 2, (0..<24).contains(p[0]), (0..<60).contains(p[1]) else { return nil }
        var utc = Calendar(identifier: .gregorian)
        utc.timeZone = TimeZone(identifier: "UTC") ?? utc.timeZone
        let c = utc.dateComponents([.hour, .minute], from: at)
        guard let h = c.hour, let m = c.minute else { return nil }
        let d = ((p[0] * 60 + p[1] - (h * 60 + m)) % 1440 + 1440) % 1440
        return d > 14 * 60 ? d - 1440 : d
    }

    /// The business's today, from what the server said:
    ///   - with the offset (the person is clocked in), the server's clock moved by it;
    ///   - without, the UTC date: /hours carries no zone and no date of today (the server is not
    ///     changed for this), so it is the best guess the app has;
    ///   - never before the latest day the server dated a record on: a record is never in the
    ///     future, so its day has begun -- this is what puts the 23:00-24:00 UTC tap of a business
    ///     east of UTC on its own day;
    ///   - inside this week's seven days when the answer is this week (hasNext false): the server
    ///     chose that week by the business's today (ownhours.go), so today is one of them.
    /// Left over: a business east of UTC, between its midnight and UTC's, with the person not
    /// clocked in and no record yet that day -- "today" is still the day before, and the day itself,
    /// empty, reads as future.
    nonisolated static func businessToday(now: Date, offsetMinutes: Int?, hours: HoursResponse?,
                                          records: [HoursResponse.Record]) -> String {
        var today = dayString(now.addingTimeInterval(TimeInterval((offsetMinutes ?? 0) * 60)))
        if let latest = records.map(\.date).max(), latest > today {
            today = latest
        }
        if let h = hours, !h.hasNext, let first = h.days.first?.date, let last = h.days.last?.date {
            today = min(max(today, first), last)
        }
        return today
    }

    /// The day chip's cut-off: a day after the business's today is not selectable yet.
    nonisolated static func isFuture(_ date: String, today: String) -> Bool { date > today }

    /// The green duration chip between two records of the timeline: only for a pair the hours
    /// COUNT -- an in, then an out, both "approved" (counted). A pair waiting for the manager, or
    /// with a record not counted (rejected, a repeat), draws no chip: its minutes are not hours yet
    /// (the summary says "Waiting for your manager, not counted yet" for them). nil otherwise.
    nonisolated static func countedPairMinutes(_ a: HoursResponse.Record, _ b: HoursResponse.Record) -> Int? {
        guard a.direction == "in", b.direction == "out", a.state == "approved", b.state == "approved" else {
            return nil
        }
        func hm(_ s: String) -> Int? {
            let p = s.split(separator: ":").compactMap { Int($0) }
            return p.count == 2 ? p[0] * 60 + p[1] : nil
        }
        guard let x = hm(a.at), let y = hm(b.at) else { return nil }
        let m = y - x + (b.date != a.date ? 24 * 60 : 0)
        return m >= 0 ? m : nil
    }

    // MARK: The missing-time sheet

    func openMissing() async {
        guard let id = tap.identity, !claimBusy else { return }
        claimBusy = true
        defer { claimBusy = false }
        do {
            let r = try await tap.api.claims(id)
            claims = r.open.isEmpty ? nil : r.open
            sent = r.sent ?? []
            claimIndex = 0
            claimProblem = nil
            claimRefusedAt = nil
        } catch AppAPIError.unauthenticated {
            signedOut()
        } catch {
            notice = StaffCopy.network
        }
    }

    func closeSheet() {
        claims = nil
        claimProblem = nil
        claimRefusedAt = nil
    }

    func skip() {
        guard let list = claims else { return }
        if claimIndex + 1 < list.count {
            claimIndex += 1
            claimProblem = nil
            claimRefusedAt = nil
        } else {
            closeSheet()
        }
    }

    func send(_ c: ClaimsResponse.Open, at: String) async {
        guard let id = tap.identity, !claimBusy else { return }
        claimBusy = true
        claimProblem = nil
        claimRefusedAt = nil
        defer { claimBusy = false }
        let word: String
        do {
            word = try await tap.api.claimSend(id, context: c.context, at: at)
        } catch AppAPIError.refused(.staleContext, _) {
            await reloadClaims(notice: nil)
            return
        } catch AppAPIError.unauthenticated {
            signedOut()
            return
        } catch {
            claimProblem = StaffCopy.network
            return
        }
        switch word {
        case "sent", "already_sent": await reloadClaims(notice: StaffCopy.sent)
        case "outside_window":
            claimProblem = StaffCopy.outside(StaffCopy.window(from: c.windowFrom, to: c.windowTo))
            claimRefusedAt = at
        case "expired": await reloadClaims(notice: StaffCopy.expired)
        case "resolved": await reloadClaims(notice: StaffCopy.resolved)
        case "not_active":
            claimProblem = StaffCopy.notActive
            notActiveDevice = id.deviceID
        case "still_open": await reloadClaims(notice: StaffCopy.stillOpen)
        default: claimProblem = StaffCopy.network
        }
    }

    /// The sheet's footer: the window until a sent time is refused; then the refusal, while the
    /// wheel still shows that time. Other problems (the network, an inactive account) stand.
    func claimHint(_ c: ClaimsResponse.Open, picked: String) -> (text: String, problem: Bool) {
        if let p = claimProblem, claimRefusedAt == nil || claimRefusedAt == picked {
            return (p, true)
        }
        return (StaffCopy.windowHint(StaffCopy.window(from: c.windowFrom, to: c.windowTo)), false)
    }

    private func reloadClaims(notice: String?) async {
        guard let id = tap.identity else { return }
        let r: ClaimsResponse?
        do {
            r = try await tap.api.claims(id)
        } catch AppAPIError.unauthenticated {
            signedOut()
            return
        } catch {
            r = nil
        }
        let open = r?.open ?? []
        claims = open.isEmpty ? nil : open
        if let r = r {
            sent = r.sent ?? []
        }
        claimIndex = 0
        self.notice = notice
        await tap.home() // /me again: the missing-times count and the presence follow
    }

    // MARK: Settings

    /// The privacy notice (M16-38), opened in Safari: the same server the app talks to.
    var privacyURL: URL { tap.api.baseURL.appendingPathComponent("legal/privacy") }

    func setRemind(_ on: Bool) async {
        if on {
            let granted = await StaffNotifier.shared.ask()
            StaffNotifier.enabled = granted
            remind = granted
            notificationsOff = !granted
        } else {
            StaffNotifier.enabled = false
            remind = false
            notificationsOff = false
        }
        StaffNotifier.shared.apply(me, offset: tap.api.clock.currentOffset)
    }

    func refreshNotificationState() async {
        remind = StaffNotifier.enabled
        notificationsOff = StaffNotifier.enabled ? !(await StaffNotifier.shared.notificationsAllowed()) : false
        counter = LiveCounter.enabled
        activitiesOff = LiveCounter.supported && !PresenceSync.shared.counterAllowed
    }

    /// No permission prompt: a local Live Activity has none -- the system's per-app switch is the
    /// person's, and the row says when it is off.
    func setCounter(_ on: Bool) {
        LiveCounter.enabled = on
        counter = on
        activitiesOff = LiveCounter.supported && !PresenceSync.shared.counterAllowed
        PresenceSync.shared.counterSwitched()
    }

    func perform(_ c: Confirm) async {
        guard let id = tap.identity, !confirmBusy else { return }
        confirmBusy = true
        confirmFailed = false
        defer { confirmBusy = false }
        do {
            switch c {
            case .signOut: try await tap.api.revoke(id)
            case .delete: try await tap.api.deleteAccount(id)
            }
        } catch AppAPIError.unauthenticated {
            // Already gone on the server: the phone forgets it all the same.
        } catch {
            // The system dialog closed with the press: it opens again, saying it failed.
            confirmFailed = true
            confirm = c
            return
        }
        StaffNotifier.shared.cancel()
        confirm = nil
        forgetPerson()
        onForgotten?()
    }
}
