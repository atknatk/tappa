package mt.taptime.app.staff

import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import java.time.ZoneOffset
import java.time.format.DateTimeParseException
import mt.taptime.app.wire.HoursRecord
import mt.taptime.app.wire.HoursReply
import mt.taptime.app.wire.Presence

/**
 * My hours' "today" (versionCode 5): the day the screen opens on while none is chosen, and the last
 * day chip that is not greyed out as future. It is the BUSINESS's day -- the server dates every
 * record and every day of /hours on the business's own calendar (apphours.go) -- so a phone in
 * another zone (a trip, a zone set by hand) must not decide it. Build 4 took it from
 * LocalDate.now(): a phone behind the business greyed out the day its records were on as future.
 * The iOS twin is StaffModel.businessToday (f180b77c); the one deliberate difference is the
 * fallback, below.
 */
object HoursToday {
    /** Real UTC offsets lie in -12 h ... +14 h; one outside that is no business's. */
    private const val WEST_MINUTES = -12 * 60
    private const val EAST_MINUTES = 14 * 60

    private val ymd = Regex("""\d{4}-\d{2}-\d{2}""")

    /**
     * The business's offset from UTC in minutes, from /me's presence: [inSinceMs] is the open
     * check-in's instant, [inSinceLocal] the business's wall clock at it ("HH:MM", or "HH:MM UTC" for
     * a business without a zone -- then 0). The pair names the offset modulo a day, so a remainder
     * above +14 h is the negative one (the 12-14 h overlap reads as east, as on iOS). null when the
     * clock does not read.
     *
     * The known limit of reading it mod 24 h, named: a business at UTC-10 ... -12 (Hawaii, Niue,
     * Baker Island) reads as +14 ... +12, a day east -- its clocked-in person opens on the business's
     * tomorrow until the week's end stops it. iOS reads the same. No customer is there, and the
     * reply's `today` (which [businessToday] asks first) closes it.
     *
     * The offset is the one at the CLOCK-IN instant, so across a DST change it can be 1 h stale. It
     * never matters: a stale hour moves the date only in the hour next to the business's midnight,
     * the EU changes at 01:00 UTC on a Sunday, and /me names a presence only while the check-in can
     * still be closed (at most 18 h -- tap.OpenUntil, and never past the business day's end). A
     * check-in from before the change is gone by 19:00 UTC that Sunday, before Malta's midnight
     * (22:00 / 23:00 UTC); and that midnight is the week's turn, where the week clamp would hold the
     * day anyway.
     */
    fun businessOffset(inSinceMs: Long, inSinceLocal: String): Int? {
        val p = inSinceLocal.take(5).split(":")
        if (p.size != 2 || p.any { it.length != 2 }) return null
        val h = p[0].toIntOrNull() ?: return null
        val m = p[1].toIntOrNull() ?: return null
        if (h !in 0..23 || m !in 0..59) return null
        val utc = Instant.ofEpochMilli(inSinceMs).atOffset(ZoneOffset.UTC)
        val d = Math.floorMod(h * 60 + m - (utc.hour * 60 + utc.minute), 1440)
        return if (d > EAST_MINUTES) d - 1440 else d
    }

    /**
     * The business's today at [nowMs] (the SERVER's clock), in this order:
     *   - the reply's own `today`, when it is a real date: the server knows the business's calendar
     *     and nothing the app infers can beat it (only the record floor below still applies: it never
     *     moves a right field -- every record's day is at most the field -- and it keeps a record
     *     entered within manual.FutureGrace of midnight off a greyed day);
     *   - else with [offsetMin] (the person is clocked in), the instant moved by it;
     *   - else the PHONE's date in [phoneZone]. Not iOS's UTC date, on purpose: build 4 already read
     *     the phone's date, which is exact for a phone in the business's own zone -- every Malta
     *     customer's phone -- and the UTC date would put that phone on yesterday between Malta's
     *     midnight and UTC's (1 h in winter, 2 h in summer) whenever it is not clocked in and has no
     *     record yet that day. This branch is never worse than build 4 for ANY phone: it is build 4's
     *     date, and the two corrections below only ever move toward the true day. (The offset branch
     *     is exact only where [businessOffset] reads the offset right; its named limit is there.)
     *     What this branch leaves, and iOS's rule does not: a phone AHEAD of the business (Tokyo),
     *     not clocked in, on an old server, opens on the phone's tomorrow until the business's
     *     midnight -- build 4's behaviour, closed by the field;
     *   - never before the latest day the server dated a record on: a record is never in the future,
     *     so its day has begun (this is what lifts a phone behind the business);
     *   - inside this week's seven days when the reply is this week (hasNext false): the server chose
     *     that week by the business's today, so today is one of them.
     */
    fun businessToday(
        nowMs: Long, offsetMin: Int?, reply: HoursReply?, records: List<HoursRecord>,
        phoneZone: ZoneId = ZoneId.systemDefault(),
    ): String {
        val field = reply?.today?.let { realDate(it) }
        val now = Instant.ofEpochMilli(nowMs)
        val offset = offsetMin?.takeIf { it in WEST_MINUTES..EAST_MINUTES }
        var today = field ?: if (offset != null) {
            now.atOffset(ZoneOffset.ofTotalSeconds(offset * 60)).toLocalDate().toString()
        } else {
            now.atZone(phoneZone).toLocalDate().toString()
        }
        // A date that does not read would compare above every real one and become "today".
        records.mapNotNull { realDate(it.date) }.maxOrNull()?.let { if (it > today) today = it }
        if (field != null) return today
        if (reply != null && !reply.hasNext) {
            val first = reply.days.firstOrNull()?.date?.let { realDate(it) }
            val last = reply.days.lastOrNull()?.date?.let { realDate(it) }
            if (first != null && last != null && first <= last) {
                today = if (today < first) first else if (today > last) last else today
            }
        }
        return today
    }

    /**
     * What the screen reads: the phone's clock corrected by the server's Date ([serverOffsetMs],
     * ServerClock.offsetMillis) -- a phone whose own clock is wrong must not move the day -- and the
     * offset from /me's [presence] when the person is clocked in.
     */
    fun onScreen(
        phoneNowMs: Long, serverOffsetMs: Long, presence: Presence?, reply: HoursReply?, records: List<HoursRecord>,
        phoneZone: ZoneId = ZoneId.systemDefault(),
    ): String = businessToday(
        phoneNowMs + serverOffsetMs, presence?.let { businessOffset(it.inSinceMs, it.inSinceLocal) }, reply, records, phoneZone,
    )

    /** The day chip's cut-off: a day after the business's today is not selectable yet. */
    fun isFuture(date: String, today: String): Boolean = date > today

    /** [s] when it is a calendar date spelled YYYY-MM-DD (2027-02-30 is not), else null. */
    fun realDate(s: String): String? {
        if (!ymd.matches(s)) return null
        return try {
            LocalDate.parse(s).toString()
        } catch (_: DateTimeParseException) {
            null
        }
    }
}
