package mt.taptime.app

import java.time.DayOfWeek
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import java.time.ZoneOffset
import java.time.format.DateTimeFormatter
import java.time.temporal.TemporalAdjusters
import java.util.TimeZone
import mt.taptime.app.staff.HoursToday
import mt.taptime.app.wire.HoursDay
import mt.taptime.app.wire.HoursRecord
import mt.taptime.app.wire.HoursReply
import mt.taptime.app.wire.HoursTotals
import mt.taptime.app.wire.Replies
import mt.taptime.app.wire.ServerClock
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

/**
 * My hours' "today" is the BUSINESS's day (versionCode 5; the iOS twin is StaffHoursTests, f180b77c).
 * Build 4 took it from the phone's LocalDate.now(), so a phone in another zone than the business
 * opened on the wrong day and greyed the real one out as future.
 *
 * The business is in Europe/Malta (UTC+1 in winter, +2 in summer), as the demo and the first
 * customers are; the phone is put in three zones in turn -- Cupertino, Tokyo, Malta -- by setting the
 * JVM's default time zone (ZoneId.systemDefault and LocalDate.now follow it), so a stray use of the
 * phone's calendar would show. The clock is injected: every instant is a fixed epoch millisecond.
 */
class HoursTodayTest {
    private val business = ZoneId.of("Europe/Malta")
    private val cupertino = "America/Los_Angeles"
    private val tokyo = "Asia/Tokyo"
    private val malta = "Europe/Malta"
    private val phones = listOf(cupertino, tokyo, malta)
    private lateinit var saved: TimeZone

    @Before
    fun save() {
        saved = TimeZone.getDefault()
    }

    @After
    fun restore() = TimeZone.setDefault(saved)

    private fun phone(zone: String) {
        TimeZone.setDefault(TimeZone.getTimeZone(zone))
        // What a stray phone-calendar read would use.
        assertEquals(zone, ZoneId.systemDefault().id)
    }

    // --- the server's answer, built as apphours.go builds it -----------------------------------

    private fun instant(iso: String): Long = Instant.parse(iso).toEpochMilli()

    private fun businessDate(ms: Long): String = Instant.ofEpochMilli(ms).atZone(business).toLocalDate().toString()

    private fun businessClock(ms: Long): String =
        Instant.ofEpochMilli(ms).atZone(business).format(DateTimeFormatter.ofPattern("HH:mm"))

    private fun record(ms: Long, direction: String, state: String = "approved") =
        HoursRecord(businessDate(ms), businessClock(ms), "Front door", direction, "nfc", state, null)

    /** This week (Monday first, on the business's calendar) at [now], holding [records]. */
    private fun thisWeek(now: Long, records: List<HoursRecord>, today: String? = null, hasNext: Boolean = false): HoursReply {
        val monday = Instant.ofEpochMilli(now).atZone(business).toLocalDate().with(TemporalAdjusters.previousOrSame(DayOfWeek.MONDAY))
        val days = (0L until 7L).map { HoursDay(monday.plusDays(it).toString(), 0) }
        return HoursReply(
            week = days[0].date, weeksVisible = 4, hasPrev = true, hasNext = hasNext,
            totals = HoursTotals(0, 0, 0, 0, truncated = false, complete = true),
            days = days, records = records, nextCursor = null, waitingRecords = 0, waitingClaims = 0, today = today,
        )
    }

    /** /me's presence for a check-in at [since]: the instant, and the business's wall clock at it. */
    private fun offset(since: Long): Int? = HoursToday.businessOffset(since, businessClock(since))

    /** Build 4's rule: the phone's own date (its clock is the server's here). */
    private fun oldRule(now: Long): String = Instant.ofEpochMilli(now).atZone(ZoneId.systemDefault()).toLocalDate().toString()

    private fun check(now: Long, offset: Int?, records: List<HoursRecord>, phone: String, what: String) {
        val week = thisWeek(now, records)
        val today = HoursToday.businessToday(now, offset, week, records)
        val want = businessDate(now)
        assertEquals("$what, phone in $phone", want, today)
        assertEquals("$what: the cut-off, phone in $phone",
            week.days.map { it.date }.filter { it > want }, week.days.map { it.date }.filter { HoursToday.isFuture(it, today) })
        assertTrue("$what: today is one of the week's days", week.days.any { it.date == today })
    }

    /**
     * Both sides of UTC's midnight and of Malta's, winter (+1) and summer (+2), and the week's turn
     * (Malta's Monday while UTC is still on Sunday).
     */
    private val instants = listOf(
        "2027-01-06T22:30:00Z", // Malta Wed 23:30 -- before both midnights
        "2027-01-06T23:30:00Z", // Malta Thu 00:30 -- after Malta's, before UTC's
        "2027-01-07T00:30:00Z", // Malta Thu 01:30 -- after both
        "2027-01-07T10:00:00Z", // Malta Thu 11:00 -- the ordinary day
        "2027-07-07T21:30:00Z", // Malta Wed 23:30 (summer)
        "2027-07-07T22:30:00Z", // Malta Thu 00:30 (summer) -- after Malta's, before UTC's
        "2027-07-07T23:30:00Z", // Malta Thu 01:30 (summer) -- still before UTC's
        "2027-07-08T00:30:00Z", // Malta Thu 02:30 (summer) -- after both
        "2027-01-10T22:30:00Z", // Malta Sun 23:30 -- the week's last day
        "2027-01-10T23:30:00Z", // Malta Mon 00:30 -- a new week while UTC is on Sunday
    )

    // --- iOS's eight, on Android --------------------------------------------------------------

    /** Clocked in: /me's presence names the business's offset; no record of today is needed. */
    @Test
    fun clockedInTodayIsTheBusinessDayInEveryPhoneZone() {
        for (p in phones) {
            phone(p)
            for (iso in instants) {
                val now = instant(iso)
                val since = now - 25 * 60_000L
                // The week's earlier records only: the check-in alone must not be what decides.
                val weekStart = thisWeek(now, emptyList()).week
                val earlier = listOf(record(now - 3 * 86_400_000L, "in"), record(now - 3 * 86_400_000L + 3_600_000L, "out"))
                    .filter { it.date >= weekStart }
                check(now, offset(since), earlier, p, "clocked in at $iso")
            }
        }
    }

    /**
     * Clocked out (no presence): a record dated today by the server puts "today" on its day -- for a
     * phone in the business's zone or behind it. A phone AHEAD of it is the named limit below.
     */
    @Test
    fun aRecordTodayMakesItTheBusinessDayOnAPhoneInOrBehindTheBusinessZone() {
        for (p in listOf(cupertino, malta)) {
            phone(p)
            for (iso in instants) {
                val now = instant(iso)
                check(now, null, listOf(record(now - 20 * 60_000L, "out")), p, "a record 20 min ago at $iso")
            }
        }
    }

    /** The offset from the presence pair: Malta's two, a zone behind UTC, a half-hour zone, and a business without a zone. */
    @Test
    fun theOffsetComesFromThePresencePair() {
        assertEquals(60, HoursToday.businessOffset(instant("2027-01-06T23:30:12Z"), "00:30"))
        assertEquals(120, HoursToday.businessOffset(instant("2027-07-07T22:05:00Z"), "00:05"))
        assertEquals(-8 * 60, HoursToday.businessOffset(instant("2027-01-07T03:00:00Z"), "19:00"))
        assertEquals(5 * 60 + 30, HoursToday.businessOffset(instant("2027-01-06T20:00:00Z"), "01:30"))
        assertEquals(0, HoursToday.businessOffset(instant("2027-01-06T08:56:00Z"), "08:56 UTC"))
        assertNull(HoursToday.businessOffset(instant("2027-01-06T08:56:00Z"), ""))
        assertNull(HoursToday.businessOffset(instant("2027-01-06T08:56:00Z"), "8:56"))
        assertNull(HoursToday.businessOffset(instant("2027-01-06T08:56:00Z"), "25:00"))
    }

    /**
     * 23:30 UTC on a Wednesday, a tap at Malta's 00:10 on Thursday: the screen opens on Thursday and
     * Friday is the first future day, wherever the phone is. Build 4 on a Cupertino phone said
     * Wednesday and greyed Thursday, the tap's day.
     */
    @Test
    fun theBugsHourOpensOnTheTapsDay() {
        val now = instant("2027-01-06T23:30:00Z")
        val recs = listOf(record(instant("2027-01-06T23:10:00Z"), "in", state = "waiting"))
        assertEquals("2027-01-07", recs[0].date)
        for (p in phones) {
            phone(p)
            if (p == cupertino) assertEquals("build 4's day", "2027-01-06", oldRule(now))
            val today = HoursToday.businessToday(now, null, thisWeek(now, recs), recs)
            assertEquals(p, "2027-01-07", today)
            assertFalse(HoursToday.isFuture("2027-01-07", today))
            assertTrue(HoursToday.isFuture("2027-01-08", today))
        }
    }

    /** The ordinary case: mid-morning, with or without a signal, in every phone zone. */
    @Test
    fun anOrdinaryMorning() {
        val now = instant("2027-01-07T08:41:00Z")
        val recs = listOf(record(instant("2027-01-07T07:56:00Z"), "in"))
        for (p in phones) {
            phone(p)
            for (o in listOf(null, 60)) {
                assertEquals("$p, offset $o", "2027-01-07", HoursToday.businessToday(now, o, thisWeek(now, recs), recs))
            }
        }
    }

    /**
     * The limit that is left without the field, named: a phone BEHIND the business, not clocked in,
     * no record yet on the business's new day -- the phone's date stands, the day before. It is
     * build 4's answer, no worse; and no record is ever on a "future" day, the greyed day is empty.
     */
    @Test
    fun withoutTheFieldAPresenceOrARecordTodayAPhoneBehindKeepsItsOwnDay() {
        phone(cupertino)
        val now = instant("2027-01-06T23:30:00Z") // Malta Thu 00:30, Cupertino Wed 15:30
        val recs = listOf(record(instant("2027-01-06T17:00:00Z"), "out")) // Malta Wed 18:00
        val today = HoursToday.businessToday(now, null, thisWeek(now, recs), recs)
        assertEquals("2027-01-06", today)
        assertEquals(oldRule(now), today)
        assertFalse(recs.any { HoursToday.isFuture(it.date, today) })
    }

    /** A past week (hasNext true): no day of it is future, whatever today is. */
    @Test
    fun aPastWeekHasNoFutureDay() {
        val now = instant("2027-01-07T10:00:00Z")
        val past = thisWeek(now - 7 * 86_400_000L, emptyList(), hasNext = true)
        for (p in phones) {
            phone(p)
            val today = HoursToday.businessToday(now, 60, past, emptyList())
            assertEquals(p, "2027-01-07", today)
            assertTrue(past.days.none { HoursToday.isFuture(it.date, today) })
        }
    }

    /**
     * The screen reads the server's clock (AppClient's ServerClock), not the phone's: a Malta phone
     * whose clock is most of a day behind still opens on the server's day.
     */
    @Test
    fun theScreenReadsTheServersClock() {
        phone(malta)
        val local = instant("2027-01-06T10:00:00Z")
        val clock = ServerClock { local }
        clock.observe("Thu, 07 Jan 2027 09:00:00 GMT")
        assertTrue(clock.measured)
        assertEquals("2027-01-07", HoursToday.onScreen(local, clock.offsetMillis(), null, null, emptyList()))
        assertEquals("the phone's own clock says", "2027-01-06", oldRule(local))
    }

    // --- Android's own ----------------------------------------------------------------------------

    /**
     * The reply's `today` wins: in every phone zone and at every instant, with no presence and no
     * record, it is the answer -- and it beats an offset, or a phone's date, that would say otherwise.
     * Only a record dated after it moves it (the next test).
     */
    @Test
    fun theFieldWins() {
        for (p in phones) {
            phone(p)
            for (iso in instants) {
                val now = instant(iso)
                val want = businessDate(now)
                assertEquals("$iso, phone in $p", want, HoursToday.businessToday(now, null, thisWeek(now, emptyList(), today = want), emptyList()))
            }
        }
        phone(tokyo)
        val now = instant("2027-01-06T22:30:00Z") // Malta Wed 23:30, Tokyo Thu 07:30
        val recs = listOf(record(instant("2027-01-06T21:00:00Z"), "in"))
        assertEquals("build 4's day on this phone", "2027-01-07", oldRule(now))
        assertEquals("2027-01-06", HoursToday.businessToday(now, null, thisWeek(now, recs, today = "2027-01-06"), recs))
        assertEquals("over an offset", "2027-01-06", HoursToday.businessToday(now, 14 * 60, thisWeek(now, recs, today = "2027-01-06"), recs))
        val earlier = listOf(record(instant("2027-01-05T09:00:00Z"), "in"))
        assertEquals("over an earlier record", "2027-01-06", HoursToday.businessToday(now, null, thisWeek(now, earlier, today = "2027-01-06"), earlier))
    }

    /**
     * The record floor applies after the field too. A right field is never below a record's day, so
     * this moves nothing in practice -- except the minute manual.FutureGrace allows: a manual record
     * entered at 23:59:30 for 00:00:20 is on the business's tomorrow while the field still says
     * today, and no record may sit on a greyed day.
     */
    @Test
    fun aRecordDatedAfterTheFieldLiftsIt() {
        for (p in phones) {
            phone(p)
            val now = instant("2027-01-06T22:59:30Z") // Malta Wed 23:59:30
            val recs = listOf(record(instant("2027-01-06T23:00:20Z"), "in")) // Malta Thu 00:00:20
            assertEquals("2027-01-07", recs[0].date)
            val today = HoursToday.businessToday(now, null, thisWeek(now, recs, today = "2027-01-06"), recs)
            assertEquals(p, "2027-01-07", today)
            assertFalse(recs.any { HoursToday.isFuture(it.date, today) })
        }
    }

    /**
     * An old server: no `today` in the JSON is null, and the day is inferred. A `today` that is not
     * a real YYYY-MM-DD date is ignored the same way -- it never becomes the day, and the reply still
     * decodes.
     */
    @Test
    fun anOldServerWithoutTheField() {
        fun page(extra: String) = MiniJson.decodeObject(
            """{"week":"2027-01-04","weeksVisible":4,"hasPrev":true,"hasNext":false,""" +
                """"totals":{"workedMinutes":0,"awaitingMinutes":0,"openEntries":0,"checkInMissing":0,"truncated":false,"complete":true},""" +
                """"days":[""" + (4..10).joinToString(",") { """{"date":"2027-01-%02d","workedMinutes":0}""".format(it) } + """],""" +
                """"records":[],"nextCursor":null,"waiting":{"records":0,"claims":0}$extra}""",
        )
        val old = Replies.hours(page(""))
        assertNull(old.today)
        assertEquals("2027-01-07", Replies.hours(page(""","today":"2027-01-07"""")).today)

        phone(malta)
        val now = instant("2027-01-06T23:30:00Z") // Malta Thu 00:30
        assertEquals("inferred: the Malta phone's date", "2027-01-07", HoursToday.businessToday(now, null, old, emptyList()))
        for (bad in listOf("", "2027-02-30", "07/01/2027", "2027-1-7", "2027-01-07T00:00:00Z", "yesterday")) {
            val r = Replies.hours(page(""","today":"$bad""""))
            assertEquals("a today of '$bad'", "2027-01-07", HoursToday.businessToday(now, null, r, emptyList()))
            assertEquals("a today of '$bad' decodes", bad, r.today)
        }
    }

    /**
     * The regression iOS's UTC fallback would have brought, closed: a Malta phone, not clocked in, no
     * record yet, just after Malta's midnight (winter and summer) opens on Malta's day -- where the
     * UTC date is still yesterday.
     */
    @Test
    fun aMaltaPhoneNotClockedInWithNoRecordJustAfterMaltasMidnightOpensOnMaltasDay() {
        phone(malta)
        for (iso in listOf("2027-01-06T23:01:00Z", "2027-01-06T23:59:00Z", "2027-07-07T22:01:00Z", "2027-07-07T23:59:00Z")) {
            val now = instant(iso)
            assertTrue("$iso: the UTC date is behind Malta's",
                Instant.ofEpochMilli(now).atOffset(ZoneOffset.UTC).toLocalDate() < LocalDate.parse(businessDate(now)))
            val yesterday = listOf(record(now - 6 * 3_600_000L, "in"), record(now - 5 * 3_600_000L, "out"))
            assertTrue(yesterday.all { it.date < businessDate(now) })
            assertEquals(iso, businessDate(now), HoursToday.businessToday(now, null, thisWeek(now, yesterday), yesterday))
            assertEquals("$iso, no reply yet", businessDate(now), HoursToday.businessToday(now, null, null, emptyList()))
        }
    }

    /**
     * The limit a phone AHEAD of the business keeps on an old server, named: Tokyo on Thursday while
     * Malta is still on Wednesday, not clocked in -- the phone's Thursday, build 4's answer. The
     * presence or the field puts it right; the week's end stops it at Sunday.
     */
    @Test
    fun onAnOldServerAPhoneAheadOfTheBusinessKeepsBuildFoursDay() {
        phone(tokyo)
        val now = instant("2027-01-06T22:30:00Z") // Malta Wed 23:30, Tokyo Thu 07:30
        val recs = listOf(record(now - 20 * 60_000L, "out"))
        val today = HoursToday.businessToday(now, null, thisWeek(now, recs), recs)
        assertEquals("2027-01-07", today)
        assertEquals(oldRule(now), today)
        assertFalse("no record is on a future day", recs.any { HoursToday.isFuture(it.date, today) })
        assertEquals("clocked in", "2027-01-06", HoursToday.businessToday(now, offset(now - 3_600_000L), thisWeek(now, recs), recs))
        val sunday = instant("2027-01-10T22:30:00Z") // Malta Sun 23:30, Tokyo Mon 07:30
        assertEquals("the week's end", "2027-01-10", HoursToday.businessToday(sunday, null, thisWeek(sunday, emptyList()), emptyList()))
    }

    /**
     * The promise, for a Malta business: whatever the signals (none, a presence, a record today, an
     * earlier record only), in every phone zone and at every instant, when build 4's rule was right
     * the new one is right too. For ANY business it holds on the fallback branch only -- with a
     * presence the offset decides, and a business at UTC-10 ... -12 reads it a day east (the next
     * test).
     */
    @Test
    fun forAMaltaBusinessNeverWorseThanBuildFourInAnyPhoneZone() {
        for (p in phones) {
            phone(p)
            for (iso in instants) {
                val now = instant(iso)
                val want = businessDate(now)
                val weekStart = thisWeek(now, emptyList()).week
                val shapes = listOf(
                    "nothing" to emptyList<HoursRecord>(),
                    "a record today" to listOf(record(now - 20 * 60_000L, "out")),
                    "an earlier record" to listOf(record(now - 3 * 86_400_000L, "in")).filter { it.date >= weekStart },
                )
                for ((what, recs) in shapes) {
                    for (o in listOf(null, offset(now - 25 * 60_000L))) {
                        val got = HoursToday.businessToday(now, o, thisWeek(now, recs), recs)
                        if (oldRule(now) == want) assertEquals("$iso, $what, offset $o, phone in $p", want, got)
                        assertTrue("$iso, $what: today is in the week", thisWeek(now, recs).days.any { it.date == got })
                    }
                }
            }
        }
    }

    /**
     * The presence pair's known limit, pinned (HoursToday.businessOffset): the offset is read mod
     * 24 h, so a business at UTC-10, -11, -12 reads as +14, +13, +12 -- as iOS reads it -- and its
     * clocked-in person's today is the business's tomorrow. +14 (Kiribati) itself reads right; the
     * reply's `today` closes the limit.
     */
    @Test
    fun aBusinessAtUtcMinusTenToTwelveReadsADayEast() {
        val now = instant("2027-01-06T22:00:00Z") // Honolulu (-10) Wed 12:00, Niue (-11) 11:00, -12 10:00
        assertEquals(14 * 60, HoursToday.businessOffset(now, "12:00"))
        assertEquals(13 * 60, HoursToday.businessOffset(now, "11:00"))
        assertEquals(12 * 60, HoursToday.businessOffset(now, "10:00"))
        assertEquals("Kiribati (+14) at Thu 12:00 is the same pair", 14 * 60, HoursToday.businessOffset(now, "12:00"))
        assertEquals("-9 still reads west", -9 * 60, HoursToday.businessOffset(now, "13:00"))
        for (p in phones) {
            phone(p)
            for (o in listOf(14 * 60, 13 * 60, 12 * 60)) {
                assertEquals("$p, offset $o: the business's Wednesday opens as Thursday", "2027-01-07", HoursToday.businessToday(now, o, null, emptyList()))
            }
            val fixed = HoursToday.businessToday(now, 14 * 60, thisWeek(now, emptyList(), today = "2027-01-06"), emptyList())
            assertEquals("$p: the field closes it", "2027-01-06", fixed)
        }
    }
}
