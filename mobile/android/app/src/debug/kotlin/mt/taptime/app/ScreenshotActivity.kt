package mt.taptime.app

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import java.time.DayOfWeek
import java.time.LocalDate
import java.time.temporal.TemporalAdjusters
import mt.taptime.app.ui.ClaimSheet
import mt.taptime.app.ui.HoursContent
import mt.taptime.app.ui.PlaqueTapScreen
import mt.taptime.app.ui.ResultScreen
import mt.taptime.app.ui.SettingsContent
import mt.taptime.app.ui.StaffShell
import mt.taptime.app.ui.Tab
import mt.taptime.app.ui.TodayContent
import mt.taptime.app.ui.initialsOf
import mt.taptime.app.ui.tabLabels
import mt.taptime.app.wire.Brand
import mt.taptime.app.wire.HoursDay
import mt.taptime.app.wire.HoursRecord
import mt.taptime.app.wire.HoursReply
import mt.taptime.app.wire.HoursTotals
import mt.taptime.app.wire.MeReply
import mt.taptime.app.wire.OpenClaim
import mt.taptime.app.wire.Presence
import mt.taptime.app.wire.TapReply
import mt.taptime.app.wire.TapStartReply
import mt.taptime.app.wire.UsualShift

// STORE SCREENSHOTS, DEBUG BUILDS ONLY. This file lives in src/debug: the release variant compiles
// none of it, and its activity is declared in src/debug/AndroidManifest.xml alone.
//
// WHY IT EXISTS. The app activates only with a key born in the hardware Keystore and bound by a
// real plaque read, so an emulator cannot sign in to the real server. Started with
//
//     adb shell am start -S -n mt.taptime.app/.ScreenshotActivity -e shot tap|result|today|hours|settings|missing
//
// (-S stops the last one first: the activity is not singleTop, so a second start would only bring
// the running one to the front with its old shot.)
//
// it draws the app's REAL screens -- ui/TapScreens.kt, ui/StaffScreens.kt, ui/Native.kt, unchanged --
// over fixed replies in the wire types. It is the iOS twin's ScreenshotMode.swift: the same made-up
// person ("Alex Morgan") at the same made-up business ("Taptime Demo", place "Front door"), never
// a real employee or venue, so both stores show the same six screens.
//
// WHAT IT DOES NOT DO. No AppClient, no Keystore, no location, no NFC, no notification, no stored
// state: nothing is sent, read or written. MainActivity -- the live path -- is not touched; this is
// a separate activity the launcher never shows (no intent filter).
class ScreenshotActivity : ComponentActivity() {
    enum class Shot { TAP, RESULT, TODAY, HOURS, SETTINGS, MISSING }

    private var shot by mutableStateOf(Shot.TODAY)

    override fun onCreate(savedInstanceState: Bundle?) {
        // As MainActivity: drawn light whatever the phone's theme, dark icons on transparent bars.
        enableEdgeToEdge(
            statusBarStyle = SystemBarStyle.light(android.graphics.Color.TRANSPARENT, android.graphics.Color.TRANSPARENT),
            navigationBarStyle = SystemBarStyle.light(android.graphics.Color.TRANSPARENT, android.graphics.Color.TRANSPARENT),
        )
        super.onCreate(savedInstanceState)
        shot = shotOf(intent?.getStringExtra(EXTRA))
        val demo = DemoData(System.currentTimeMillis(), LocalDate.now())
        setContent { Render(demo) }
    }

    @Composable
    private fun Render(d: DemoData) {
        when (val s = shot) {
            Shot.TAP -> PlaqueTapScreen(d.tapStart, busy = false) { shot = Shot.RESULT }
            Shot.RESULT -> ResultScreen(d.tapAnswer) { shot = Shot.TODAY }
            Shot.TODAY, Shot.MISSING, Shot.HOURS, Shot.SETTINGS -> {
                val me = d.me(missing = s == Shot.MISSING)
                val tab = when (s) {
                    Shot.HOURS -> Tab.HOURS
                    Shot.SETTINGS -> Tab.SETTINGS
                    else -> Tab.TODAY
                }
                // The shell as MainActivity.Render builds it for each tab.
                StaffShell(tab, tabLabels(hours = true), onTab = { shot = shotOf(it) }, wordmark = getString(R.string.wordmark),
                    business = me.businessName, initials = initialsOf(me.employeeName), overlay = {
                        if (s == Shot.MISSING) {
                            ClaimSheet(d.claim, 0, 1, emptyList(), null, null, busy = false,
                                onSend = {}, onSkip = { shot = Shot.TODAY }, onDismiss = { shot = Shot.TODAY })
                        }
                    }) {
                    when (tab) {
                        Tab.TODAY -> TodayContent(me, hasReader = true, offsetMs = 0, week = d.thisWeek, weekLoading = false,
                            notice = null, onMissing = { shot = Shot.MISSING }, onHours = { shot = Shot.HOURS })
                        Tab.HOURS -> HoursContent(d.lastWeek, d.lastWeek.records, busy = false, network = false,
                            offsetMs = 0, presence = me.presence,
                            onPrev = {}, onNext = {}, onMore = {}, onRetry = {})
                        Tab.SETTINGS -> SettingsContent(me, remind = false, timer = false, notificationsOff = false,
                            BuildConfig.VERSION_NAME, canPickLanguage = android.os.Build.VERSION.SDK_INT >= 33,
                            onRemind = {}, onTimer = {}, onLanguage = {}, onSignOut = {}, onDelete = {}, onPrivacy = {})
                    }
                }
            }
        }
    }

    private fun shotOf(tab: Tab) = when (tab) {
        Tab.TODAY -> Shot.TODAY
        Tab.HOURS -> Shot.HOURS
        Tab.SETTINGS -> Shot.SETTINGS
    }

    companion object {
        const val EXTRA = "shot"

        /** The asked shot; anything else is Today. */
        fun shotOf(name: String?): Shot = Shot.entries.firstOrNull { it.name.equals(name, ignoreCase = true) } ?: Shot.TODAY
    }
}

/**
 * One made-up person's morning, the iOS twin's numbers: in at 08:56 with the status bar at 9:41, so
 * Today's counter reads 0:45; the usual shift is 09:00-17:00. [nowMs] and [today] are the real
 * clock's, so the counter ticks and last week is always last week.
 */
private class DemoData(nowMs: Long, today: LocalDate) {
    private val person = "Alex Morgan"
    private val business = "Taptime Demo"
    private val place = "Front door"
    private val brand = Brand(business, null, null)

    val tapStart = TapStartReply(person, place, brand, direction = "in", qr = false, context = "screenshot-demo-context")

    val tapAnswer = TapReply(outcome = "recorded", verdict = "ok", direction = "in", venue = place, at = "08:56",
        businessType = "other", practice = false)

    private val presence = Presence(
        inSinceMs = nowMs - MINUTES_IN * 60_000L, inSinceLocal = "08:56",
        // Fifty seconds over, so "7 h 19 min left" still reads so when the shot is taken.
        shiftEndsAtMs = nowMs + MINUTES_TO_SHIFT_END * 60_000L + 50_000L, shiftEndsAtLocal = "17:00",
        remindAtMs = null, showUntilMs = nowMs + 12 * 3_600_000L, staleAtMs = nowMs + 18 * 3_600_000L,
    )

    fun me(missing: Boolean) = MeReply(
        employeeName = person, brand = brand, direction = "out", presence = presence,
        shift = UsualShift("09:00", "17:00", overnight = false, venue = place),
        missingTimes = if (missing) 1 else 0, hoursWeeks = 8, businessName = business,
    )

    /** Yesterday's clock-in with no clock-out, the time prefilled at the shift's end. */
    val claim = OpenClaim(
        context = "screenshot-demo-claim", kind = "out", anchorDate = today.minusDays(1).toString(), anchorAt = "08:58",
        day = "yesterday", windowFrom = "08:58", fromInclusive = false, windowTo = "23:59", toInclusive = true, prefill = "17:00",
    )

    /** A week's clocks, Monday first: null is a day off. */
    private val pattern: List<Pair<String, String>?> = listOf(
        "08:57" to "17:04", "08:59" to "17:01", null, "08:55" to "17:10", "09:02" to "16:58", null, "08:58" to "17:03",
    )

    /**
     * Today's summary card: the week so far, Monday to Friday counted (the card shows a total and
     * seven bars, no dates). The iOS shot's 32 h 20 min.
     */
    val thisWeek: HoursReply = week(today.with(TemporalAdjusters.previousOrSame(DayOfWeek.MONDAY)), days = 5, hasNext = false)

    /** My hours: last week, every day whole, reached on iOS with the screen's own "Previous week". */
    val lastWeek: HoursReply = week(today.minusWeeks(1).with(TemporalAdjusters.previousOrSame(DayOfWeek.MONDAY)), days = 7, hasNext = true)

    private fun week(monday: LocalDate, days: Int, hasNext: Boolean): HoursReply {
        val dayList = mutableListOf<HoursDay>()
        val records = mutableListOf<HoursRecord>()
        for (i in 0 until 7) {
            val date = monday.plusDays(i.toLong()).toString()
            val clocks = pattern[i]?.takeIf { i < days }
            var minutes = 0
            if (clocks != null) {
                records += HoursRecord(date, clocks.first, place, "in", "nfc", "approved", null)
                records += HoursRecord(date, clocks.second, place, "out", "nfc", "approved", null)
                minutes = clock(clocks.second) - clock(clocks.first)
            }
            dayList += HoursDay(date, minutes)
        }
        val worked = dayList.sumOf { it.workedMinutes }
        return HoursReply(
            week = monday.toString(), weeksVisible = 8, hasPrev = true, hasNext = hasNext,
            totals = HoursTotals(worked, awaitingMinutes = 0, openEntries = 0, checkInMissing = 0, truncated = false, complete = true),
            days = dayList, records = records, nextCursor = null, waitingRecords = 0, waitingClaims = 0,
        )
    }

    private fun clock(hm: String): Int = hm.split(":").let { it[0].toInt() * 60 + it[1].toInt() }

    private companion object {
        /** The minutes between "in at 08:56" and the status bar's 9:41, and from 9:41 to 17:00. */
        const val MINUTES_IN = 45
        const val MINUTES_TO_SHIFT_END = 7 * 60 + 19
    }
}
