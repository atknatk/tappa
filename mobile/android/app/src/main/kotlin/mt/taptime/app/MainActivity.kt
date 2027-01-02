package mt.taptime.app

import android.Manifest
import android.content.ActivityNotFoundException
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.nfc.NfcAdapter
import android.nfc.Tag
import android.nfc.tech.Ndef
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import androidx.activity.ComponentActivity
import androidx.activity.compose.BackHandler
import androidx.activity.compose.setContent
import androidx.activity.SystemBarStyle
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors
import mt.taptime.app.activation.ActivationFlow
import mt.taptime.app.activation.ApprovalPoll
import mt.taptime.app.activation.InviteArrival
import mt.taptime.app.activation.InviteCode
import mt.taptime.app.activation.ManagerPanel
import mt.taptime.app.activation.PendingActivation
import mt.taptime.app.activation.TapLink
import mt.taptime.app.activation.Problem
import mt.taptime.app.device.KeystoreKeys
import mt.taptime.app.device.PrefsDeviceState
import mt.taptime.app.tap.Buttons
import mt.taptime.app.tap.Fix
import mt.taptime.app.tap.PressGuard
import mt.taptime.app.tap.Retry
import mt.taptime.app.tap.TapFlow
import mt.taptime.app.tap.TapLocation
import mt.taptime.app.tap.TapProblem
import mt.taptime.app.staff.AlarmReminder
import mt.taptime.app.staff.ClaimWords
import mt.taptime.app.staff.OngoingTimer
import mt.taptime.app.staff.PrefsStaffSwitches
import mt.taptime.app.staff.PresenceSync
import mt.taptime.app.staff.PresenceWidget
import mt.taptime.app.staff.StaffChannels
import mt.taptime.app.staff.StaffFlow
import mt.taptime.app.staff.TimerDismissals
import mt.taptime.app.ui.ActivatedScreen
import mt.taptime.app.ui.ClaimNotice
import mt.taptime.app.ui.ClaimSheet
import mt.taptime.app.ui.ConfirmDialog
import mt.taptime.app.ui.HoursContent
import mt.taptime.app.ui.SettingsContent
import mt.taptime.app.ui.StaffShell
import mt.taptime.app.ui.Tab
import mt.taptime.app.ui.TodayContent
import mt.taptime.app.ui.initialsOf
import mt.taptime.app.ui.tabLabels
import mt.taptime.app.ui.BlockedScreen
import mt.taptime.app.ui.CodeScreen
import mt.taptime.app.ui.LoadingScreen
import mt.taptime.app.ui.NfcState
import mt.taptime.app.ui.PlaqueTapScreen
import mt.taptime.app.ui.ReadyScreen
import mt.taptime.app.ui.ResultScreen
import mt.taptime.app.ui.RetryScreen
import mt.taptime.app.ui.SetUpScreen
import mt.taptime.app.ui.TapProblemScreen
import mt.taptime.app.ui.TapScreen
import mt.taptime.app.ui.TermsSheet
import mt.taptime.app.ui.WaitingScreen
import mt.taptime.app.ui.WelcomeScreen
import mt.taptime.app.wire.AppClient
import mt.taptime.app.wire.ApprovalReply
import mt.taptime.app.wire.Brand
import mt.taptime.app.wire.HttpUrlTransport
import mt.taptime.app.wire.LookupReply
import mt.taptime.app.wire.HoursRecord
import mt.taptime.app.wire.HoursReply
import mt.taptime.app.wire.MeReply
import mt.taptime.app.wire.OpenClaim
import mt.taptime.app.wire.OrgJsonDecoder
import mt.taptime.app.wire.SentClaim
import mt.taptime.app.wire.ServerClock
import mt.taptime.app.wire.TapReply

// The staff app's one activity: the launch check and activation (M16-12), and the plaque tap
// (M16-13).
//
// HOW A PLAQUE OPENS IT (manifest): an NFC read of <base>/t (NDEF_DISCOVERED) or an App Link to the
// same URL (the plaque's printed QR scanned by the camera, a link). Either lands here with the URL as
// the intent's data, at launch or -- the activity is singleTop -- in onNewIntent. A VENUE SCREEN'S
// LIVE QR (M16-22) is an App Link to <base>/q: the system camera reads it (no reader in the app, Q36
// (c)), and it lands here the same way. The URL goes to TapFlow.start and nowhere else; a URL that is
// not this server's <base>/t or <base>/q is "That link didn't work". During activation (step 3, a
// consent bound) a live QR read FINISHES the activation (M16-23): its query goes to
// activate/complete as `liveQR` -- the way a phone without an NFC reader activates. A static
// plaque QR (`<base>/t?tag=` without SUN) still needs a touch, as today.
//
// AN INVITATION LINK (user decision 2026-12-11, Q40's second half reversed) is an App Link to
// <base>/activate?code=..: on a phone without a device, or while an activation screen shows, it
// goes to the wizard exactly as if pasted on "Set up this phone" (openInvitation); otherwise -- a
// phone with a device, outside the wizard -- it goes to the browser, where it went before the
// link was an App Link, and the app's screen, device and server are left as they were. A link under
// the same path that names no code (the browser wizard's ?step=, ?cookiecheck=, bare /activate)
// goes to the browser in every state (InviteArrival says why). /t and /q are routed as before, in
// every state.
//
// STATE IS HELD HERE, IN MEMORY, AND NOWHERE ELSE. The manifest keeps this activity across
// configuration changes (android:configChanges), so a rotation does not rebuild it and the
// pending activation -- the invite code and the server's challenge -- and the tap screen's signed
// context never go into a saved state Bundle, which the system may write to disk. If the process
// dies, the person starts over: at the code screen, or with a new touch of the plaque.
//
// NETWORK AND KEYSTORE WORK runs on one background thread (a plain executor: no coroutine
// library is declared, Q36); results come back on the UI thread. The position reading of a press
// runs on the main thread (TapLocation) and hands its one result to the worker.
//
// DURING ACTIVATION the plaque is read in reader mode, only while step 3 is on screen and the
// activity is in the foreground; reader mode turns the NFC dispatch off, so the activation's read
// goes to activate/complete and nowhere else.
class MainActivity : ComponentActivity() {
    private sealed interface Screen {
        data object Loading : Screen
        data class Code(val problem: Problem?, val busy: Boolean = false, val notALink: Boolean = false) : Screen
        data class Welcome(
            val code: String, val facts: LookupReply,
            val problem: Problem? = null, val busy: Boolean = false, val terms: Boolean = false,
        ) : Screen {
            // The invite code is a credential (§7): never in a printed value.
            override fun toString() = "Welcome(code=<redacted>, problem=$problem, busy=$busy, terms=$terms)"
        }
        data class Ready(val pending: PendingActivation) : Screen
        data class Tap(val pending: PendingActivation, val problem: Problem? = null, val busy: Boolean = false) : Screen
        /**
         * M16-23: waiting for the manager's approval. [approval] carries the pairing code (its own
         * toString redacts it); [ended] is the request's end that is not "approved" (rejected,
         * expired) -- the screen then offers a new request; [notice] is the last poll's passing
         * trouble. Polled every [pollDelay] (ApprovalPoll) while shown and the activity is in front.
         */
        data class Waiting(
            val pending: PendingActivation, val approval: ApprovalReply.Waiting?,
            val ended: Problem? = null, val notice: Problem? = null, val busy: Boolean = false,
        ) : Screen
        data class Activated(val name: String, val secondDevice: Boolean, val brand: Brand) : Screen
        data class SetUp(val name: String) : Screen
        // --- the staff app's own screens (M16-44/46/47/48) ---
        /**
         * The Today tab. [week] is this week's My hours for the summary card (only while the owner
         * has My hours on); [claims] non-null is the missing-time sheet, showing [index], with the
         * person's own [sent] claims under it (M16-44) -- read with the list, never kept.
         */
        data class Home(
            val me: MeReply, val week: HoursReply? = null, val weekLoading: Boolean = false,
            val claims: List<OpenClaim>? = null, val index: Int = 0, val busy: Boolean = false,
            val notice: ClaimNotice? = null, val problem: String? = null, val sent: List<SentClaim> = emptyList(),
        ) : Screen
        data class Settings(
            val me: MeReply, val remind: Boolean, val timer: Boolean, val notificationsOff: Boolean = false,
            /** The open confirmation: "signout" (this phone) or "delete" (the account request). */
            val confirm: String? = null, val busy: Boolean = false, val failed: Boolean = false,
        ) : Screen
        /**
         * My hours (M16-33): [reply] the week shown (null until the first answer), [records] its
         * pages so far. Nothing of it is stored on the phone.
         */
        data class Hours(
            val me: MeReply, val week: String? = null, val reply: HoursReply? = null,
            val records: List<HoursRecord> = emptyList(), val busy: Boolean = true, val network: Boolean = false,
        ) : Screen
        /** This phone cannot activate (KeyGate). A missing NFC reader no longer stops it (M16-23). */
        data class Blocked(val problem: Problem) : Screen
        /**
         * The launch check could not open the key (M16-12 hand-over (3)) or the clock is a day off
         * (M16-16 (4)): "Try again" runs it again.
         */
        data class Retryable(val problem: Problem) : Screen

        // --- the plaque tap (M16-13) ---
        /** The press is decided by this screen's [ready]; [busy] from the press until the answer. */
        /** [url] as it arrived (for "Try again"), never printed: it carries the chip's CMAC. */
        data class Plaque(val url: String, val ready: TapFlow.Start.Ready, val busy: Boolean = false) : Screen {
            override fun toString() = "Plaque(url=<redacted>, ready=$ready, busy=$busy)"
        }
        data class Result(val reply: TapReply) : Screen
        data class TapTrouble(val problem: TapProblem, val url: String, val retry: Retry) : Screen {
            override fun toString() = "TapTrouble(problem=$problem, url=<redacted>, retry=$retry)"
        }
    }

    private var screen by mutableStateOf<Screen>(Screen.Loading)
    private var nfcState by mutableStateOf(NfcState.NONE)

    private val worker: ExecutorService = Executors.newSingleThreadExecutor()
    private lateinit var flow: ActivationFlow
    private lateinit var tapFlow: TapFlow
    private lateinit var location: TapLocation
    private lateinit var staff: StaffFlow
    private lateinit var switches: PrefsStaffSwitches
    private lateinit var presence: PresenceSync
    private lateinit var appClient: AppClient
    private lateinit var deviceState: PrefsDeviceState
    // The first onResume follows onCreate's own /me; every later one syncs (M16-46: each return to
    // the front reads /me again, apart from what the screen shows).
    private var resumedOnce = false

    // The notification permission (Android 13+) is asked when a switch is turned on in Settings,
    // never at the tap, the result or activation (CLAUDE.md §9). [afterNotify] gets the answer.
    private var afterNotify: ((Boolean) -> Unit)? = null
    private val askNotify = registerForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        afterNotify?.invoke(granted)
        afterNotify = null
    }
    private var nfc: NfcAdapter? = null
    private var readerOn = false
    private var resumed = false
    // The waiting screen's poll (M16-23): ONE delayed tick at a time, re-posted after each answer --
    // never a repeating timer -- and only while the waiting screen is shown and the activity is in
    // front (taken back in onPause / onDestroy, and a tick that finds another screen does nothing).
    private val main = Handler(Looper.getMainLooper())
    private val pollTick = Runnable { poll() }
    /** The next tick's delay: ApprovalPoll's base, doubled on each 429 in a row (up to its cap). */
    private var pollDelay = ApprovalPoll.BASE_MS

    // The location permission is asked AT THE PRESS, never at start (CLAUDE.md §4.2, the manifest's
    // note): the browser's prompt comes with getCurrentPosition at the press too. Whatever the
    // answer, the press goes on -- a refusal sends no fix (§5 rows 6-7, §4.6).
    private var afterPermission: (() -> Unit)? = null
    private val askLocation = registerForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) {
        afterPermission?.invoke()
        afterPermission = null
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        // The app is drawn light (porcelain) whatever the phone's theme, so the system bars are told
        // so: dark icons on a transparent bar. auto() would give a dark-themed phone light icons
        // on our light page -- the clock and battery vanish and the top reads as empty.
        enableEdgeToEdge(
            statusBarStyle = SystemBarStyle.light(android.graphics.Color.TRANSPARENT, android.graphics.Color.TRANSPARENT),
            navigationBarStyle = SystemBarStyle.light(android.graphics.Color.TRANSPARENT, android.graphics.Color.TRANSPARENT),
        )
        super.onCreate(savedInstanceState)
        val client = AppClient(HttpUrlTransport(BuildConfig.BASE_URL), ServerClock(), OrgJsonDecoder)
        val keys = KeystoreKeys(applicationContext)
        val state = PrefsDeviceState(applicationContext)
        deviceState = state
        flow = ActivationFlow(client, keys, state)
        tapFlow = TapFlow(client, keys, state, BuildConfig.BASE_URL)
        location = TapLocation(applicationContext)
        appClient = client
        staff = StaffFlow(client, keys, state)
        switches = PrefsStaffSwitches(applicationContext)
        presence = PresenceSync(AlarmReminder(applicationContext), OngoingTimer(applicationContext), switches) { TimerDismissals.key }
        StaffChannels.ensure(applicationContext)
        nfc = NfcAdapter.getDefaultAdapter(this)
        setContent { Render() }
        // A PLAQUE URL IS ACTED ON ONCE, when it is delivered. Reopened from Recents, or after the
        // system rebuilt the activity, the same intent comes back with the same, already spent,
        // counter: a press on it could only record a sun-invalid reject, and that reject would start
        // the person's 60-second debounce over their real next tap (tap.js keeps a restored NFC page
        // as it was for the same reason). Such a launch is the launcher's. A live QR URL likewise
        // (M16-22): reopened, its token is long past its window, and a press could only record
        // sys:live-qr-expired's flag -- a fresh code comes from the screen. An invitation link too:
        // the wizard it opened lived in memory only, and reopened it would ask the server about an
        // invitation that may be spent by now, in place of the home screen.
        val replayed = savedInstanceState != null || (intent.flags and Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY) != 0
        val url = if (replayed) null else plaqueUrlOf(intent)
        when {
            url == null -> home()
            // The launch check speaks first, as on iOS (the link waits for it): no device, or signed
            // out, its screen is the activation entry, which takes the link as a paste; a working
            // device's staff screen stays, and the link goes to the browser.
            InviteCode.isLink(url, BuildConfig.BASE_URL) -> {
                home()
                afterWork { routeInvitation(url) }
            }
            else -> startTap(url)
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        val url = plaqueUrlOf(intent) ?: return
        if (InviteCode.isLink(url, BuildConfig.BASE_URL)) {
            // An answer in flight (the launch check, a lookup, a bind, a press) decides the screen
            // first and the link is routed on what it drew, as iOS queues a link while busy.
            afterWork { routeInvitation(url) }
            return
        }
        when (val s = screen) {
            // A press in flight: its answer decides the screen. The new touch is not lost on the
            // plaque (its counter is the next one); the person taps again if they meant to.
            is Screen.Plaque -> if (!s.busy) startTap(url)
            // An activation with a consent already bound takes the touch, as the browser's
            // consented activation takes GET /t (ADR 0026). Step 3's reader mode usually reads it
            // first; this is the dispatch reaching a step-2 screen.
            is Screen.Ready -> {
                screen = Screen.Tap(s.pending)
                onPlaque(url)
            }
            is Screen.Tap -> if (!s.busy) onPlaque(url)
            // Waiting for the manager, the bind is still pending: a read (a venue screen's code,
            // a touch) finishes the activation instead -- back to the tap step, which takes it.
            is Screen.Waiting -> if (!s.busy) {
                main.removeCallbacks(pollTick)
                screen = Screen.Tap(s.pending)
                onPlaque(url)
            }
            // Mid-consent: the person is in the middle of setting up; their screen stays.
            is Screen.Welcome -> Unit
            is Screen.Code -> if (!s.busy) startTap(url)
            else -> startTap(url)
        }
    }

    override fun onResume() {
        super.onResume()
        resumed = true
        updateReader()
        schedulePoll()
        if (resumedOnce) syncPresence() else resumedOnce = true
    }

    override fun onPause() {
        resumed = false
        main.removeCallbacks(pollTick)
        stopReader()
        super.onPause()
    }

    override fun onDestroy() {
        // The press's position asks are taken back first (a late answer would only be dropped, but
        // an ask left out keeps the location provider on for nothing), then the worker is shut;
        // anything that still arrives is dropped by LateWork.
        location.cancel()
        main.removeCallbacks(pollTick)
        worker.shutdownNow()
        super.onDestroy()
    }

    @androidx.compose.runtime.Composable
    private fun Render() {
        when (val s = screen) {
            Screen.Loading -> LoadingScreen()
            is Screen.Code -> CodeScreen(s.problem, s.notALink, s.busy, ::submitCode)
            is Screen.Welcome -> if (s.terms) {
                BackHandler { screen = s.copy(terms = false) }
                TermsSheet(s.facts.businessName, { open("/legal/privacy") }, { open("/legal/terms") }) {
                    screen = s.copy(terms = false)
                }
            } else {
                BackHandler(enabled = !s.busy) { screen = Screen.Code(null) }
                WelcomeScreen(s.facts, s.problem, s.busy,
                    onTerms = { screen = s.copy(terms = true) },
                    onAgree = { agree(s) },
                    onBack = { screen = Screen.Code(null) })
            }
            is Screen.Ready -> {
                BackHandler { back(s.pending) }
                ReadyScreen(s.pending.facts, onReady = { screen = Screen.Tap(s.pending); updateReader() }, onBack = { back(s.pending) })
            }
            is Screen.Tap -> {
                BackHandler(enabled = !s.busy) { screen = Screen.Ready(s.pending); updateReader() }
                TapScreen(
                    s.pending.facts, nfcState, s.problem, s.busy,
                    onCantTap = { askApproval(s.pending) { screen = s.copy(busy = true, problem = null) } },
                    onBack = { screen = Screen.Ready(s.pending); updateReader() },
                )
            }
            is Screen.Waiting -> {
                val leave = { main.removeCallbacks(pollTick); screen = Screen.Tap(s.pending); updateReader() }
                BackHandler(enabled = !s.busy) { leave() }
                WaitingScreen(s.pending.facts.brand, s.approval?.pairingCode, s.ended, s.notice, s.busy,
                    onAskAgain = { askApproval(s.pending) { screen = s.copy(busy = true) } },
                    onApproveHere = ::openPeople, onBack = leave)
            }
            is Screen.Activated -> ActivatedScreen(s.name, s.secondDevice, s.brand) { toToday(s) }
            is Screen.SetUp -> SetUpScreen(s.name, null, hasReader = nfc != null)
            is Screen.Home -> {
                BackHandler(enabled = s.claims != null && !s.busy) { screen = s.copy(claims = null, notice = null, problem = null) }
                StaffShell(Tab.TODAY, tabLabels(hours = s.me.hoursWeeks > 0), onTab = { goTab(it, s.me) }, wordmark = getString(R.string.wordmark), business = s.me.businessName.ifEmpty { s.me.brand.name.orEmpty() }, initials = initialsOf(s.me.employeeName), overlay = {
                    val list = s.claims
                    if (list != null && s.index < list.size) {
                        ClaimSheet(list[s.index], s.index, list.size, s.sent, s.notice, s.problem, s.busy,
                            onSend = { at -> sendClaim(s, list[s.index], at) },
                            onSkip = { nextClaim(s) },
                            onDismiss = { screen = s.copy(claims = null, notice = null, problem = null) })
                    }
                }) {
                    TodayContent(s.me, hasReader = nfc != null, offsetMs = appClient.clock.offsetMillis(), week = s.week,
                        weekLoading = s.weekLoading, notice = if (s.claims == null) s.notice else null,
                        onMissing = { openMissing(s) }, onHours = { goTab(Tab.HOURS, s.me) })
                }
            }
            is Screen.Hours -> {
                BackHandler { goHome(s.me) }
                StaffShell(Tab.HOURS, tabLabels(hours = s.me.hoursWeeks > 0), onTab = { goTab(it, s.me) }, wordmark = getString(R.string.wordmark), business = s.me.businessName.ifEmpty { s.me.brand.name.orEmpty() }, initials = initialsOf(s.me.employeeName)) {
                    HoursContent(s.reply, s.records, s.busy, s.network,
                        offsetMs = appClient.clock.offsetMillis(), presence = s.me.presence,
                        onPrev = { s.reply?.let { loadHours(s.copy(week = shiftWeek(it.week, -7)), null, append = false) } },
                        onNext = { s.reply?.let { loadHours(s.copy(week = shiftWeek(it.week, 7)), null, append = false) } },
                        onMore = { s.reply?.nextCursor?.let { loadHours(s, it, append = true) } },
                        onRetry = { loadHours(s, null, append = false) })
                }
            }
            is Screen.Settings -> {
                BackHandler(enabled = !s.busy) { if (s.confirm != null) screen = s.copy(confirm = null) else goHome(s.me) }
                StaffShell(Tab.SETTINGS, tabLabels(hours = s.me.hoursWeeks > 0), onTab = { goTab(it, s.me) }, wordmark = getString(R.string.wordmark), business = s.me.businessName.ifEmpty { s.me.brand.name.orEmpty() }, initials = initialsOf(s.me.employeeName), overlay = {
                    val business = s.me.businessName.ifEmpty { s.me.brand.name ?: getString(R.string.delete_your_employer) }
                    when (s.confirm) {
                        "signout" -> ConfirmDialog(
                            getString(R.string.signout_title),
                            if (s.failed) getString(R.string.signout_failed) else getString(R.string.signout_body),
                            getString(R.string.signout_confirm), getString(R.string.cancel), s.busy,
                            onConfirm = { forget(s) { staff.signOut() } }, onDismiss = { screen = s.copy(confirm = null, failed = false) })
                        "delete" -> ConfirmDialog(
                            getString(R.string.delete_title),
                            if (s.failed) getString(R.string.signout_failed)
                            // M16-38: the deactivated words only for the device the server said so of.
                            else getString(if (staff.notActive()) R.string.delete_body_deactivated else R.string.delete_body, business),
                            getString(R.string.delete_confirm), getString(R.string.cancel), s.busy,
                            onConfirm = { forget(s) { staff.deleteAccount() } }, onDismiss = { screen = s.copy(confirm = null, failed = false) })
                    }
                }) {
                    SettingsContent(s.me, s.remind, s.timer, s.notificationsOff, BuildConfig.VERSION_NAME,
                        canPickLanguage = android.os.Build.VERSION.SDK_INT >= 33,
                        onRemind = { on -> setSwitch(s, on) { switches.remind = it } },
                        onTimer = { on -> setSwitch(s, on) { switches.timer = it } },
                        onLanguage = ::openLanguage,
                        onSignOut = { screen = s.copy(confirm = "signout", failed = false) },
                        onDelete = { screen = s.copy(confirm = "delete", failed = false) },
                        onPrivacy = ::openPrivacy)
                }
            }
            is Screen.Blocked -> BlockedScreen(s.problem)
            is Screen.Retryable -> RetryScreen(s.problem) { home() }
            is Screen.Plaque -> PlaqueTapScreen(s.ready.facts, s.busy) { want -> press(s.ready, want) }
            is Screen.Result -> ResultScreen(s.reply) { toToday(s) }
            // The buttons are Buttons.of's (the iOS twin's): "Open in browser" only while the URL is
            // certainly unspent; "Try again" after a lost press goes HOME and resends nothing.
            is Screen.TapTrouble -> TapProblemScreen(
                s.problem,
                Buttons.of(s.problem, s.retry),
                onRetry = { if (s.retry == Retry.HOME) home() else startTap(s.url) },
                onBrowser = { TapLink.browserUrl(s.url, BuildConfig.BASE_URL)?.let(::openInBrowser) },
                onActivate = { screen = activationEntry(null) },
            )
        }
    }

    // --- launch and activation (M16-12) ---------------------------------------------------------

    private fun home() {
        screen = Screen.Loading
        work({ flow.home() }) { r ->
            screen = when (r) {
                ActivationFlow.HomeResult.NotActivated -> activationEntry(null)
                ActivationFlow.HomeResult.SignedOut -> activationEntry(Problem.SIGNED_OUT)
                ActivationFlow.HomeResult.KeyUnreadable -> Screen.Retryable(Problem.KEY_UNREADABLE)
                ActivationFlow.HomeResult.Clock -> Screen.Retryable(Problem.CLOCK)
                is ActivationFlow.HomeResult.SetUp -> r.me?.let { homeOf(it) } ?: Screen.SetUp(r.device.employeeName)
            }
            applyPresence(r)
            loadWeek()
        }
    }

    // "Go to Today" on Activation complete and on a tap's result (user decision 2026-12-11): the
    // launch's own path, so the staff home opens on Today exactly as a start of the app opens it --
    // /me read, the reminder and the widget caught up, the week's card loaded. A result lives only in
    // [screen] (nothing keeps it for later), so once left it cannot come back. The live screen
    // decides: a second press in the same frame finds Loading and sends no second /me.
    private fun toToday(from: Screen) {
        if (screen !== from) return
        home()
    }

    // --- the staff app's own screens (M16-44/46/47/48) -----------------------------------------

    // The reminder and the timer follow /me; a signed-out phone keeps neither.
    private fun applyPresence(r: ActivationFlow.HomeResult) {
        when (r) {
            is ActivationFlow.HomeResult.SetUp -> r.me?.let {
                presence.apply(it.presence, appClient.clock.offsetMillis(), System.currentTimeMillis())
                PresenceWidget.publish(applicationContext, it.presence, appClient.clock.offsetMillis())
            }
            ActivationFlow.HomeResult.SignedOut, ActivationFlow.HomeResult.NotActivated -> clearPresence()
            else -> Unit // a failed read leaves the last answer standing
        }
    }

    // A /me read for the sync alone: the screen changes only where it shows /me's facts.
    private fun syncPresence() {
        work({ flow.home() }, failed = { screen }) { r ->
            applyPresence(r)
            val me = (r as? ActivationFlow.HomeResult.SetUp)?.me ?: return@work
            screen = when (val s = screen) {
                is Screen.Home -> s.copy(me = me)
                is Screen.SetUp -> homeOf(me)
                is Screen.Settings -> s.copy(me = me)
                // My hours turned off meanwhile: no tab, so no screen (M16-33).
                is Screen.Hours -> if (me.hoursWeeks > 0) s.copy(me = me) else homeOf(me)
                else -> s
            }
        }
    }

    // Said only when it matters: a switch is on and the phone still blocks the notifications (the
    // permission is asked when a switch is turned on, so before that there is nothing to say).
    private fun notificationsOff(): Boolean =
        (switches.remind || switches.timer) &&
            getSystemService(android.app.NotificationManager::class.java)?.areNotificationsEnabled() == false

    // A switch turned on asks for the notification permission first (Android 13+); refused, the
    // switch stays off and the row says why.
    private fun settingsOf(me: MeReply, refused: Boolean = false) =
        Screen.Settings(me, switches.remind, switches.timer, refused || notificationsOff())

    private fun setSwitch(s: Screen.Settings, on: Boolean, store: (Boolean) -> Unit) {
        val apply = { value: Boolean ->
            store(value)
            screen = settingsOf(s.me)
            syncPresence()
        }
        if (!on) {
            apply(false)
            return
        }
        if (android.os.Build.VERSION.SDK_INT >= 33 &&
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            afterNotify = { granted -> if (granted) apply(true) else { store(false); screen = settingsOf(s.me, refused = true) } }
            try {
                askNotify.launch(Manifest.permission.POST_NOTIFICATIONS)
            } catch (_: ActivityNotFoundException) {
                afterNotify = null
            }
            return
        }
        apply(true)
    }

    private fun shiftWeek(week: String, days: Long): String =
        java.time.LocalDate.parse(week).plusDays(days).toString()

    // One page of My hours. A new week replaces the list; "Show more" appends the next page.
    private fun loadHours(s: Screen.Hours, after: String?, append: Boolean) {
        val busy = s.copy(busy = true, network = false)
        screen = busy
        work({ staff.hours(s.week, after) }, failed = { busy.copy(busy = false, network = true) }) { r ->
            if (r == StaffFlow.Answer.Off) {
                // The employer turned My hours off while it was open (M16-33): the screen closes,
                // the toast says why, and goHome reads /me again so the tab goes too.
                android.widget.Toast.makeText(this, R.string.hours_off, android.widget.Toast.LENGTH_LONG).show()
                goHome(s.me.copy(hoursWeeks = 0))
                return@work
            }
            screen = when (r) {
                is StaffFlow.Answer.Ok -> busy.copy(
                    week = r.value.week, reply = r.value,
                    records = if (append) busy.records + r.value.records else r.value.records, busy = false,
                )
                is StaffFlow.Answer.Restarted -> busy.copy(week = r.value.week, reply = r.value, records = r.value.records, busy = false)
                StaffFlow.Answer.SignedOut -> { clearPresence(); activationEntry(Problem.SIGNED_OUT) }
                else -> busy.copy(busy = false, network = true)
            }
        }
    }

    // --- the tabs and the missing-time sheet (the native shell, 2026-11-24) ---

    // A signed-out phone keeps neither the reminder, the timer nor the widget's count -- nor what
    // the server said of its person (M16-38: the next activation may be another person).
    private fun clearPresence() {
        presence.clear()
        PresenceWidget.clear(applicationContext)
        staff.forgetPerson()
    }

    private fun homeOf(me: MeReply) = Screen.Home(me, weekLoading = me.hoursWeeks > 0)

    private fun goHome(me: MeReply) {
        screen = homeOf(me)
        loadWeek()
        syncPresence()
    }

    private fun goTab(tab: Tab, me: MeReply) {
        when (tab) {
            Tab.TODAY -> if (screen !is Screen.Home) goHome(me)
            // M16-33: off, there is no tab to press; a stale press does nothing.
            Tab.HOURS -> if (screen !is Screen.Hours && me.hoursWeeks > 0) loadHours(Screen.Hours(me), null, append = false)
            Tab.SETTINGS -> if (screen !is Screen.Settings) screen = settingsOf(me)
        }
    }

    // This week's total for Today's summary card: read only while My hours is on, never stored.
    private fun loadWeek() {
        val s = screen as? Screen.Home ?: return
        if (s.me.hoursWeeks <= 0) return
        work({ staff.hours(null, null) }, failed = { screen }) { r ->
            val now = screen as? Screen.Home ?: return@work
            screen = when (r) {
                is StaffFlow.Answer.Ok -> now.copy(week = r.value, weekLoading = false)
                StaffFlow.Answer.Off -> now.copy(me = now.me.copy(hoursWeeks = 0), week = null, weekLoading = false)
                else -> now.copy(weekLoading = false)
            }
        }
    }

    // Opens the sheet: the list is read when the card is pressed, shown one record at a time.
    private fun openMissing(s: Screen.Home) {
        if (s.busy) return
        screen = s.copy(busy = true, notice = null, problem = null)
        work({ staff.claims() }, failed = { s.copy(busy = false) }) { r ->
            val now = screen as? Screen.Home ?: return@work
            screen = when (r) {
                is StaffFlow.Answer.Ok -> if (r.value.open.isEmpty()) now.copy(busy = false, me = now.me.copy(missingTimes = 0), sent = r.value.sent)
                    else now.copy(claims = r.value.open, index = 0, busy = false, sent = r.value.sent)
                StaffFlow.Answer.SignedOut -> { clearPresence(); activationEntry(Problem.SIGNED_OUT) }
                else -> now.copy(busy = false, notice = ClaimNotice.NETWORK)
            }
        }
    }

    private fun nextClaim(s: Screen.Home) {
        val list = s.claims ?: return
        screen = if (s.index + 1 < list.size) s.copy(index = s.index + 1, notice = null, problem = null)
        else s.copy(claims = null, notice = null, problem = null)
    }

    // After a send the list is read again: the record just answered drops out, the next one shows.
    private fun reloadClaims(s: Screen.Home, notice: ClaimNotice?) {
        work({ staff.claims() }, failed = { s.copy(busy = false, notice = ClaimNotice.NETWORK) }) { r ->
            screen = when (r) {
                is StaffFlow.Answer.Ok -> {
                    val me = s.me.copy(missingTimes = r.value.open.size)
                    if (r.value.open.isEmpty()) s.copy(me = me, claims = null, busy = false, notice = notice, problem = null, sent = r.value.sent)
                    else s.copy(me = me, claims = r.value.open, index = 0, busy = false, notice = notice.takeIf { it != ClaimNotice.SENT },
                        problem = null, sent = r.value.sent)
                }
                StaffFlow.Answer.SignedOut -> { clearPresence(); activationEntry(Problem.SIGNED_OUT) }
                else -> s.copy(busy = false, notice = ClaimNotice.NETWORK)
            }
            if (notice == ClaimNotice.SENT) syncPresence()
        }
    }

    private fun sendClaim(s: Screen.Home, c: OpenClaim, at: String) {
        if (s.busy) return
        val busy = s.copy(busy = true, notice = null, problem = null)
        screen = busy
        work({ staff.send(c.context, at) }, failed = { s.copy(busy = false, notice = ClaimNotice.NETWORK) }) { r ->
            when (r) {
                is StaffFlow.Answer.Ok -> when (r.value) {
                    "sent", "already_sent" -> reloadClaims(busy, ClaimNotice.SENT)
                    "outside_window" -> {
                        val why = getString(R.string.claim_outside, getString(ClaimWords.window(c.fromInclusive, c.toInclusive), c.windowFrom, c.windowTo))
                        screen = s.copy(busy = false, problem = why)
                    }
                    "expired" -> reloadClaims(busy, ClaimNotice.EXPIRED)
                    "resolved" -> reloadClaims(busy, ClaimNotice.RESOLVED)
                    "not_active" -> screen = s.copy(busy = false, notice = ClaimNotice.NOT_ACTIVE)
                    "still_open" -> reloadClaims(busy, ClaimNotice.STILL_OPEN)
                    else -> screen = s.copy(busy = false, notice = ClaimNotice.NETWORK)
                }
                StaffFlow.Answer.Stale -> reloadClaims(busy, null)
                StaffFlow.Answer.SignedOut -> { clearPresence(); screen = activationEntry(Problem.SIGNED_OUT) }
                else -> screen = s.copy(busy = false, notice = ClaimNotice.NETWORK)
            }
        }
    }

    // The privacy notice (M16-38; App Store 5.1.1(i)): the same server's /legal/privacy, in the
    // browser (a plain VIEW: the app's App Links are the exact paths /t, /q and /activate). No
    // browser: nowhere to go.
    private fun openPrivacy() {
        try {
            open("/legal/privacy")
        } catch (_: ActivityNotFoundException) {
        }
    }

    // The waiting screen's "Are you the manager? …" (user decision 2026-12-11): the panel's People
    // page on the AppClient's own server (BuildConfig.BASE_URL, never a second host), in the browser
    // -- a plain VIEW: the app's App Links are the exact paths /t, /q and /activate. The poll pauses with the activity
    // and picks up on the way back (onResume). No browser: nowhere to go, the code is still on screen.
    private fun openPeople() {
        try {
            startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(ManagerPanel.peopleUrl(BuildConfig.BASE_URL))))
        } catch (_: ActivityNotFoundException) {
        }
    }

    // The per-app language screen (Android 13+): the system's own picker for this app.
    private fun openLanguage() {
        try {
            startActivity(Intent(android.provider.Settings.ACTION_APP_LOCALE_SETTINGS, android.net.Uri.fromParts("package", packageName, null)))
        } catch (_: ActivityNotFoundException) {
            startActivity(Intent(android.provider.Settings.ACTION_APPLICATION_DETAILS_SETTINGS, android.net.Uri.fromParts("package", packageName, null)))
        }
    }

    // "Sign this phone out": the server revokes the device, the phone forgets it, the reminder and
    // the timer go, and the app is back at its activation entry.
    private fun forget(s: Screen.Settings, call: () -> StaffFlow.Answer<Unit>) {
        if (s.busy) return
        screen = s.copy(busy = true, failed = false)
        work({ call() }, failed = { s.copy(busy = false, failed = true) }) { r ->
            screen = when (r) {
                is StaffFlow.Answer.Ok, StaffFlow.Answer.SignedOut -> { clearPresence(); activationEntry(null) }
                else -> s.copy(busy = false, failed = true)
            }
        }
    }

    // The code screen. A phone without an NFC reader is no longer refused here (M16-23): it
    // activates by a venue screen's live QR or the manager's approval, offered on step 3.
    private fun activationEntry(notice: Problem?): Screen = Screen.Code(notice)

    private fun submitCode(pasted: String) {
        val code = InviteCode.from(pasted, BuildConfig.BASE_URL)
        if (code == null) {
            screen = Screen.Code(null, notALink = true)
            return
        }
        screen = Screen.Code(null, busy = true)
        work({ flow.lookup(code) }) { r ->
            screen = when (r) {
                is ActivationFlow.LookupResult.Facts -> Screen.Welcome(code, r.facts)
                is ActivationFlow.LookupResult.Refused -> Screen.Code(r.problem)
            }
        }
    }

    private fun agree(s: Screen.Welcome) {
        screen = s.copy(busy = true, problem = null)
        work({ flow.bind(s.code, s.facts) }) { r ->
            screen = when (r) {
                is ActivationFlow.BindResult.Bound -> Screen.Ready(r.pending)
                is ActivationFlow.BindResult.Restart -> Screen.Code(r.problem)
                is ActivationFlow.BindResult.Retry -> s.copy(busy = false, problem = r.problem)
                ActivationFlow.BindResult.Unsupported -> Screen.Blocked(Problem.NO_SECURE_KEY)
            }
        }
    }

    // Back from step 2 to step 1: the bind is dropped with its key. Agreeing again binds a new
    // one, as the browser's consent POST moves the binding.
    private fun back(p: PendingActivation) {
        screen = Screen.Welcome(p.code, p.facts)
        abandon(p)
    }

    private fun abandon(p: PendingActivation) {
        LateWork.submit(worker, isDestroyed) {
            // A key that cannot be deleted now is an unused Keystore entry, not a failure the
            // person can act on; an uncaught exception here would end the app.
            try {
                flow.abandon(p)
            } catch (_: Exception) {
            }
        }
    }

    // --- an invitation link (user decision 2026-12-11) -------------------------------------------

    // The device record is read only for a link that names a code (InviteArrival asks lazily). The
    // browser gets the URL as it arrived and nothing else happens: no screen, no request, the device
    // as it was (user decision 2026-12-11).
    private fun routeInvitation(url: String) {
        when (InviteArrival.route(url, BuildConfig.BASE_URL, inActivation = inActivation(screen)) { deviceState.active() != null }) {
            InviteArrival.Route.WIZARD -> openInvitation(url)
            InviteArrival.Route.BROWSER -> openInBrowser(url)
            null -> Unit
        }
    }

    // The activation screens: the wizard, and what leads only into it -- the launch check's unreadable
    // key (iOS's activation .problem) and a tap's "This phone was signed out" (iOS moves to the code
    // screen with that notice). The clock problem and a tap's other troubles are the working
    // device's, as on iOS (its tap screens).
    private fun inActivation(s: Screen): Boolean = when (s) {
        is Screen.Code, is Screen.Welcome, is Screen.Ready, is Screen.Tap, is Screen.Waiting, is Screen.Blocked -> true
        is Screen.Retryable -> s.problem == Problem.KEY_UNREADABLE
        is Screen.TapTrouble -> s.problem == TapProblem.SIGNED_OUT
        else -> false
    }

    // The paste flow, with the link as what was pasted (submitCode): the same reader, the same "That
    // isn't an activation link", the same lookup and its problems. A wizard already holding a bind
    // for ANOTHER invitation drops it first -- what Back to "Set up this phone" does on the way to a
    // new paste -- and its poll and plaque reader stop with its screen. A phone that cannot hold a
    // hardware key (Blocked) has no code screen to paste on: it stays, as on iOS. Reached only for
    // a link that names a code (InviteArrival.route).
    private fun openInvitation(url: String) {
        fun over(busy: Boolean, held: String) = InviteArrival.takesOver(busy, held, url, BuildConfig.BASE_URL)
        when (val s = screen) {
            is Screen.Blocked -> return
            is Screen.Code -> if (s.busy) return
            is Screen.Welcome -> if (!over(s.busy, s.code)) return
            is Screen.Ready -> if (over(false, s.pending.code)) abandon(s.pending) else return
            is Screen.Tap -> if (over(s.busy, s.pending.code)) abandon(s.pending) else return
            is Screen.Waiting -> if (over(s.busy, s.pending.code)) {
                main.removeCallbacks(pollTick)
                abandon(s.pending)
            } else {
                return
            }
            else -> Unit
        }
        submitCode(url)
        updateReader()
    }

    private fun onPlaque(url: String) {
        val s = screen as? Screen.Tap ?: return
        if (s.busy) return
        // A plaque's SUN query, or (M16-23) a venue screen's live QR as `liveQR`. Anything else --
        // another host's tag or link -- is sent nowhere.
        val link = TapLink.of(url, BuildConfig.BASE_URL)
        if (link == null) {
            screen = s.copy(problem = Problem.TAP_FAILED)
            return
        }
        screen = s.copy(busy = true, problem = null)
        work({ flow.complete(s.pending, link) }) { r ->
            screen = when (r) {
                is ActivationFlow.CompleteResult.Activated -> {
                    staff.forgetPerson() // M16-38: a new person may hold this phone now
                    Screen.Activated(r.device.employeeName, r.secondDevice, s.pending.facts.brand)
                }
                is ActivationFlow.CompleteResult.TapAgain -> Screen.Tap(r.pending, r.problem)
                is ActivationFlow.CompleteResult.Rebind -> Screen.Welcome(r.code, s.pending.facts, problem = r.problem)
                is ActivationFlow.CompleteResult.Restart ->
                    if (r.problem == Problem.NO_SECURE_KEY) Screen.Blocked(r.problem) else Screen.Code(r.problem)
            }
            updateReader()
        }
    }

    // --- the manager's approval (M16-23) --------------------------------------------------------

    // "My phone can't tap" (step 3), or "Ask again" / "Get a new code" (the waiting screen's end):
    // a new request; an earlier open one of this invitation is withdrawn by the server.
    private fun askApproval(p: PendingActivation, markBusy: () -> Unit) {
        markBusy()
        pollDelay = ApprovalPoll.BASE_MS // a new request starts at the base
        work({ flow.requestApproval(p) }) { r -> showApproval(r, p) }
    }

    private fun showApproval(r: ActivationFlow.ApprovalResult, p: PendingActivation) {
        screen = when (r) {
            is ActivationFlow.ApprovalResult.Waiting -> Screen.Waiting(r.pending, r.approval, notice = r.notice)
            is ActivationFlow.ApprovalResult.Activated -> {
                staff.forgetPerson() // M16-38: a new person may hold this phone now
                Screen.Activated(r.device.employeeName, r.secondDevice, p.facts.brand)
            }
            is ActivationFlow.ApprovalResult.Ended -> Screen.Waiting(r.pending, null, ended = r.problem)
            is ActivationFlow.ApprovalResult.TapStep -> Screen.Tap(r.pending, r.problem)
            is ActivationFlow.ApprovalResult.Rebind -> Screen.Welcome(r.code, p.facts, problem = r.problem)
            is ActivationFlow.ApprovalResult.Restart ->
                if (r.problem == Problem.NO_SECURE_KEY) Screen.Blocked(r.problem) else Screen.Code(r.problem)
        }
        updateReader()
        schedulePoll()
    }

    private fun schedulePoll() {
        main.removeCallbacks(pollTick)
        val s = screen as? Screen.Waiting ?: return
        if (s.approval != null && s.ended == null && resumed) main.postDelayed(pollTick, pollDelay)
    }

    private fun poll() {
        val s = screen as? Screen.Waiting ?: return
        val last = s.approval ?: return
        if (s.ended != null || s.busy || !resumed) return
        work({ flow.pollApproval(s.pending, last) }, failed = { if (screen === s) s.copy(notice = Problem.SERVER) else screen }) { r ->
            // An approved answer stands whatever is on screen: the device exists now (and is saved).
            // Anything else belongs to the waiting screen the poll left from.
            if (r is ActivationFlow.ApprovalResult.Activated || screen === s) {
                pollDelay = ApprovalPoll.nextDelay(pollDelay, ApprovalPoll.outcomeOf(r))
                showApproval(r, s.pending)
            }
        }
    }

    // --- the plaque tap (M16-13) ----------------------------------------------------------------

    // tap/start: a signed read that writes nothing and advances no counter (GET /t's twin).
    private fun startTap(url: String) {
        screen = Screen.Loading
        updateReader()
        // Nothing was written by a start that failed in a way nobody classified: "Try again" is safe.
        work({ tapFlow.start(url) }, failed = { Screen.TapTrouble(TapProblem.SERVER, url, Retry.RESTART) }) { r ->
            screen = when (r) {
                is TapFlow.Start.Ready -> Screen.Plaque(url, r)
                is TapFlow.Start.Problem -> Screen.TapTrouble(r.problem, url, r.retry)
            }
        }
    }

    // The press: ONE position reading (the permission asked here the first time), then POST
    // /app/v1/tap. Both buttons are disabled at once -- a second press has nothing to hit while
    // the reading is under way (tap.js's markPending).
    //
    // THE LIVE SCREEN DECIDES, NOT THE CAPTURED ONE (PressGuard): two clicks in one frame both carry
    // the composition's [pressed]; the first marks the live screen busy here, on the main thread,
    // before anything else, and the second finds it busy.
    private fun press(pressed: TapFlow.Start.Ready, want: String) {
        val s = screen as? Screen.Plaque
        if (s == null || !PressGuard.mayPress(s.ready, s.busy, pressed)) return
        screen = s.copy(busy = true)
        withOneFix { fix ->
            // An unclassified failure of the press may have come after the request went out: no
            // retry of the same context, the next touch is a fresh tap.
            work({ tapFlow.press(s.ready, want.ifEmpty { null }, fix) }, failed = { Screen.TapTrouble(TapProblem.LOST, s.url, Retry.HOME) }) { r ->
                screen = when (r) {
                    is TapFlow.Press.Recorded -> Screen.Result(r.reply).also { syncPresence() }
                    is TapFlow.Press.Problem -> Screen.TapTrouble(r.problem, s.url, r.retry)
                }
            }
        }
    }

    private fun withOneFix(then: (Fix?) -> Unit) {
        val fine = checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION) == PackageManager.PERMISSION_GRANTED
        val coarse = checkSelfPermission(Manifest.permission.ACCESS_COARSE_LOCATION) == PackageManager.PERMISSION_GRANTED
        if (fine || coarse) {
            location.read(then)
            return
        }
        // Asked once per press while not granted; a person who chose "don't ask again" is answered
        // by the system at once, and the press goes on without a fix.
        afterPermission = { location.read(then) }
        try {
            askLocation.launch(arrayOf(Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_COARSE_LOCATION))
        } catch (_: ActivityNotFoundException) {
            afterPermission = null
            then(null)
        }
    }

    // --- NFC and intents ------------------------------------------------------------------------

    private fun updateReader() {
        val adapter = nfc
        nfcState = when {
            adapter == null -> NfcState.NONE
            !adapter.isEnabled -> NfcState.OFF
            else -> NfcState.READY
        }
        if (screen is Screen.Tap && nfcState == NfcState.READY) startReader() else stopReader()
    }

    private fun startReader() {
        val adapter = nfc ?: return
        if (readerOn || !resumed) return
        // NFC-A only: NTAG 424 DNA. The platform's NDEF check reads the file -- the read the chip
        // answers with a fresh counter and CMAC -- and caches the message on the Ndef object.
        adapter.enableReaderMode(this, ::onTag, NfcAdapter.FLAG_READER_NFC_A, null)
        readerOn = true
    }

    private fun stopReader() {
        if (!readerOn) return
        nfc?.disableReaderMode(this)
        readerOn = false
    }

    // Called on a binder thread.
    private fun onTag(tag: Tag) {
        val url = Ndef.get(tag)?.cachedNdefMessage?.records?.firstOrNull()?.toUri()?.toString()
        runOnUiThread { if (url != null) onPlaque(url) else onPlaque("") }
    }

    // The plaque URL an intent carries: the NFC dispatch (NDEF_DISCOVERED) and the App Link (VIEW)
    // both put it in the intent's data. Anything else -- the launcher's MAIN -- carries none.
    private fun plaqueUrlOf(intent: Intent?): String? {
        if (intent == null) return null
        if (intent.action != NfcAdapter.ACTION_NDEF_DISCOVERED && intent.action != Intent.ACTION_VIEW) return null
        return intent.data?.toString()
    }

    private fun open(path: String) {
        startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(BuildConfig.BASE_URL.trimEnd('/') + path)))
    }

    // "Open in browser" (ADR 0045 Bedel 8): the SAME plaque URL, in a browser. A plain VIEW intent
    // would come straight back here -- this app is the URL's App Link -- so the intent carries a
    // selector that only browsers answer (CATEGORY_APP_BROWSER); the browser receives the URL.
    // Offered only while the URL is certainly unspent (Buttons.of): never after a press whose
    // answer was lost. An invitation link on a phone with a device goes the same way (routeInvitation):
    // the browser's wizard, as before /activate was an App Link.
    private fun openInBrowser(url: String) {
        val view = Intent(Intent.ACTION_VIEW, Uri.parse(url)).apply {
            addCategory(Intent.CATEGORY_BROWSABLE)
            selector = Intent.makeMainSelectorActivity(Intent.ACTION_MAIN, Intent.CATEGORY_APP_BROWSER)
        }
        try {
            startActivity(view)
        } catch (_: ActivityNotFoundException) {
            // No browser on the phone: there is nowhere to send the person, and the screen says
            // what to do (tap again / ask the manager).
        }
    }

    // A failure nobody classified (the Keystore refusing a key, an unexpected exception) ends
    // the flow with the server-side text: nothing was activated or recorded, and the person
    // starts again -- at the code screen during activation, with a new touch during a tap. The
    // exception is not shown or logged -- its message is not ours.
    // [then] runs on the UI thread once every answer already asked for has been drawn: the worker is
    // one thread, in order, and each answer comes back through runOnUiThread in the same order.
    private fun afterWork(then: () -> Unit) = work({ }) { then() }

    private fun <T> work(task: () -> T, failed: () -> Screen = { Screen.Code(Problem.SERVER) }, done: (T) -> Unit) {
        LateWork.submit(worker, isDestroyed || isFinishing) {
            val r = try {
                Result.success(task())
            } catch (e: Exception) { // Keystore failures are checked exceptions (KeyStoreException)
                Result.failure(e)
            }
            runOnUiThread {
                if (isDestroyed) return@runOnUiThread
                r.fold(done) {
                    screen = failed()
                    updateReader()
                }
            }
        }
    }
}
