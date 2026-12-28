package mt.taptime.app

import java.io.File
import mt.taptime.app.activation.ActivationFlow
import mt.taptime.app.activation.ActivationFlow.ApprovalResult
import mt.taptime.app.activation.ActivationFlow.CompleteResult
import mt.taptime.app.activation.InviteArrival
import mt.taptime.app.activation.InviteCode
import mt.taptime.app.activation.PendingActivation
import mt.taptime.app.wire.AppClient
import mt.taptime.app.wire.HttpUrlTransport
import mt.taptime.app.wire.ServerClock
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * THE INVITATION LINK OPENS THE WIZARD (user decision 2026-12-11, Q40's second half reversed; the
 * manifest's filter is MergedManifestTest's). What is held here:
 *
 *  * the route: THIS server's exact /activate, the link internal/invite's activationURL builds
 *    (`base + "/activate?" + url.Values{"code"}.Encode()`), and nothing under it;
 *  * where it goes: the wizard, as a paste, on a phone without a device or while an activation
 *    screen shows; a phone with a device outside the wizard hands exactly that URL to the browser
 *    and changes nothing else (user decision 2026-12-11); a plaque or live QR URL is never an
 *    invitation in any state, and the device record is not even read for one;
 *  * a link under the same path that names no code -- the browser wizard's own ?step=, ?cookiecheck=,
 *    bare /activate, which Chrome hands to the app on Android 14 and older -- goes back to the browser
 *    in every state and never takes over a wizard;
 *  * a wizard already holding an invitation keeps it for the same one and gives it up for another;
 *  * a bind given up while an approval poll was out never takes the device that poll created.
 *
 * MainActivity cannot run on the JVM: its wiring is read from source (comments dropped, as in
 * LocationCallSiteTest); the flow's part runs over FakeAppServer.
 */
class InvitationLinkTest {
    private val base = "https://taptime.mt"
    // 43 characters of base64url, with both of the alphabet's non-alphanumerics.
    private val code = "q9bX3yJ0r1sT2uV3wX4yZ5a6b7c8d9e0f1g2h3i4-_k"
    private val other = "Z9bX3yJ0r1sT2uV3wX4yZ5a6b7c8d9e0f1g2h3i4j5k"
    private val plaque = "$base/t?tag=04A1B2C3D4E5F6&ctr=000011&cmac=0011223344556677"
    private val liveQr = "$base/q?t=AQ00000000000000000000000000000000000000000000000000000000000000000000000000000x"

    /**
     * The browser wizard's own pages under /activate (internal/handler/activate.go,
     * activateapproval.go): no code, or an empty one.
     */
    private val codeless = listOf(
        "$base/activate", "$base/activate?step=2", "$base/activate?step=3", "$base/activate?cookiecheck=1",
        "$base/activate?from=approval", "$base/activate?code=", "$base/activate?code", "$base/activate?step=3&code=",
    )

    /** internal/invite activationURL: the code is the one query value, url.Values-encoded. */
    private fun serversLink(base: String, code: String) = "$base/activate?code=$code"

    // --- the route --------------------------------------------------------------------------------

    @Test
    fun theRouteIsThisServersExactActivatePath() {
        val link = serversLink(base, code)
        assertTrue(InviteCode.isLink(link, base))
        assertEquals("as a paste reads it", code, InviteCode.from(link, base))
        assertTrue("a base with a trailing slash", InviteCode.isLink(link, "$base/"))
        assertTrue("the host's case is not the server's to choose", InviteCode.isLink("https://TAPTIME.mt/activate?code=$code", base))
        // The route without a readable code is still the route.
        for (u in listOf("$base/activate", "$base/activate?step=2", "$base/activate?code=short")) {
            assertTrue(u, InviteCode.isLink(u, base))
            assertEquals(u, null, InviteCode.from(u, base))
        }
        // Whether it names a code at all: a `code` parameter with a value, readable or not -- the
        // first one, the one the paste reads.
        for (u in listOf(link, "$base/activate?code=short", "$base/activate?step=3&code=$code", "$base/activate?code&code=$code")) {
            assertTrue(u, InviteCode.carriesCode(u))
        }
        for (u in codeless + listOf("$base/activate?codex=$code", "$base/activate?code=&code=$code")) {
            assertFalse(u, InviteCode.carriesCode(u))
        }
        for (u in listOf(
            "$base/activate/approval", "$base/activate/approval/status", "$base/activate/approval/collect",
            "$base/activate/status", "$base/activate/complete", "$base/activate/", "$base/activatex?code=$code",
            "http://taptime.mt/activate?code=$code", "https://taptime.mt:8443/activate?code=$code",
            "https://evil.example/activate?code=$code", "https://user@taptime.mt/activate?code=$code",
            plaque, liveQr, "not a url",
        )) {
            assertFalse(u, InviteCode.isLink(u, base))
        }
    }

    // --- where it goes ----------------------------------------------------------------------------

    @Test
    fun aPhoneWithoutADeviceTakesItOnAnyScreenAndAnActivationScreenAlways() {
        val link = serversLink(base, code)
        val wizard = InviteArrival.Route.WIZARD
        assertEquals("no device, any screen", wizard, InviteArrival.route(link, base, inActivation = false) { false })
        assertEquals("no device, the wizard", wizard, InviteArrival.route(link, base, inActivation = true) { false })
        assertEquals("a device record, but the wizard is showing", wizard, InviteArrival.route(link, base, inActivation = true) { true })
        // A code that cannot be read is still the wizard's: the paste's own refusal says so.
        assertEquals(wizard, InviteArrival.route("$base/activate?code=short", base, inActivation = true) { true })
        assertEquals(wizard, InviteArrival.route("$base/activate?code=short", base, inActivation = false) { false })
    }

    @Test
    fun aLinkThatNamesNoCodeIsTheBrowsersInEveryStateAndNeverTakesOverAWizard() {
        for (u in codeless) {
            for (inActivation in listOf(false, true)) {
                for (activated in listOf(false, true)) {
                    assertEquals("$u $inActivation $activated", InviteArrival.Route.BROWSER,
                        InviteArrival.route(u, base, inActivation) { activated })
                }
            }
            // Whatever a wizard holds, and whatever screen holds it.
            for (held in listOf(code, other)) {
                assertFalse("$u over $held", InviteArrival.takesOver(busy = false, held = held, url = u, baseUrl = base))
            }
            assertFalse(u, InviteArrival.takesOver(busy = false, held = null, url = u, baseUrl = base))
        }
    }

    @Test
    fun theWaitingScreensRequestOutlivesTheBrowserWizardsStep3AndABareActivate() {
        // /activate/approval's Back link and redirects (activateapproval.go) lead to ?step=3; Chrome
        // hands it to the app. The waiting screen is an activation screen and holds a bind.
        for (u in listOf("$base/activate?step=3", "$base/activate")) {
            assertEquals(u, InviteArrival.Route.BROWSER, InviteArrival.route(u, base, inActivation = true) { true })
            assertEquals(u, InviteArrival.Route.BROWSER, InviteArrival.route(u, base, inActivation = true) { false })
            assertFalse("$u keeps the bind and its poll", InviteArrival.takesOver(busy = false, held = code, url = u, baseUrl = base))
        }
        // In the activity the browser branch is one call, and the wizard -- its takeover, the poll's
        // stop, the bind's abandonment -- is reached only from the WIZARD branch.
        assertEquals("openInvitation is called from one place", 1,
            Regex("""(?<!fun )openInvitation\(url\)""").findAll(activity).count())
        assertTrue(Regex("""InviteArrival\.Route\.WIZARD -> openInvitation\(url\)""").containsMatchIn(body("private fun routeInvitation(")))
        val open = body("private fun openInvitation(")
        assertTrue(Regex("""is Screen\.Waiting -> if \(over\(s\.busy, s\.pending\.code\)\) \{\s*main\.removeCallbacks\(pollTick\)\s*abandon\(s\.pending\)""")
            .containsMatchIn(open))
        assertTrue(open.contains("InviteArrival.takesOver(busy, held, url, BuildConfig.BASE_URL)"))
    }

    @Test
    fun aPhoneWithADeviceOutsideTheWizardHandsItToTheBrowser() {
        for (u in listOf(serversLink(base, code), "https://TAPTIME.mt/activate?code=$code", "$base/activate?code=short")) {
            assertEquals(u, InviteArrival.Route.BROWSER, InviteArrival.route(u, base, inActivation = false) { true })
        }
    }

    @Test
    fun plaqueAndLiveQrLinksAreNeverAnInvitationAndTheRecordIsNotRead() {
        for (u in listOf(plaque, liveQr, "$base/activate/approval/status", "$base/activate/", "https://evil.example/activate?code=$code")) {
            for (inActivation in listOf(false, true)) {
                for (activated in listOf(false, true)) {
                    var asked = false
                    assertEquals("$u $inActivation $activated", null, InviteArrival.route(u, base, inActivation) { asked = true; activated })
                    assertFalse("the device record was read for $u", asked)
                }
            }
        }
    }

    @Test
    fun aWizardKeepsItsOwnInvitationAndGivesItUpForAnother() {
        fun over(busy: Boolean, held: String?, url: String) = InviteArrival.takesOver(busy, held, url, base)
        assertFalse("an answer in flight decides the screen", over(true, code, serversLink(base, other)))
        assertFalse("an answer in flight, nothing held", over(true, null, serversLink(base, code)))
        assertFalse("the same invitation keeps its place", over(false, code, serversLink(base, code)))
        assertTrue("another invitation", over(false, code, serversLink(base, other)))
        assertTrue("a code that cannot be read: the paste's refusal", over(false, code, "$base/activate?code=short"))
        assertFalse("no code at all: the browser wizard's page, and the held wizard stays", over(false, code, "$base/activate?step=3"))
        assertFalse("a bare /activate: the same", over(false, code, "$base/activate"))
        assertTrue("nothing held", over(false, null, serversLink(base, code)))
    }

    // --- the activity's wiring --------------------------------------------------------------------

    private val activity: String by lazy {
        val f = File(System.getProperty("taptime.mainSrc") ?: throw AssertionError("taptime.mainSrc is not set -- run through Gradle"),
            "kotlin/mt/taptime/app/MainActivity.kt")
        f.readText().replace(Regex("/\\*.*?\\*/", RegexOption.DOT_MATCHES_ALL), " ").lines().joinToString("\n") { it.substringBefore("//") }
    }

    /** The braces-balanced body of the first function whose declaration starts with [of]. */
    private fun body(of: String): String {
        assertTrue("MainActivity declares $of", activity.contains(of))
        val rest = activity.substringAfter(of)
        val start = rest.indexOf('{')
        var depth = 0
        for (i in start until rest.length) {
            when (rest[i]) {
                '{' -> depth++
                '}' -> if (--depth == 0) return rest.substring(start, i + 1)
            }
        }
        throw AssertionError("unbalanced braces after $of")
    }

    @Test
    fun aColdStartAndANewIntentBothAskTheInvitationRouteFirstAndTheRestIsAsBefore() {
        val create = body("override fun onCreate(")
        assertTrue("a replayed launch is the launcher's, an invitation's too",
            Regex("""val url = if \(replayed\) null else plaqueUrlOf\(intent\)""").containsMatchIn(create))
        assertTrue("the launch check first, then the link's route on what it drew; a plaque's and a live QR's as before",
            Regex("""url == null -> home\(\)\s*InviteCode\.isLink\(url, BuildConfig\.BASE_URL\) -> \{\s*home\(\)\s*""" +
                """afterWork \{ routeInvitation\(url\) }\s*}\s*else -> startTap\(url\)""").containsMatchIn(create))
        val newIntent = body("override fun onNewIntent(")
        // An invitation is routed first and ends there, after the answers already asked for.
        assertTrue(Regex("""val url = plaqueUrlOf\(intent\) \?: return\s*if \(InviteCode\.isLink\(url, BuildConfig\.BASE_URL\)\) \{\s*""" +
            """afterWork \{ routeInvitation\(url\) }\s*return\s*}""").containsMatchIn(newIntent))
        // ...which is the worker's own order: a no-op job behind them, its answer drawn after theirs.
        assertTrue(Regex("""private fun afterWork\(then: \(\) -> Unit\) = work\(\{ }\) \{ then\(\) }""").containsMatchIn(activity))
        assertTrue(Regex("""Executors\.newSingleThreadExecutor\(\)""").containsMatchIn(activity))
        assertTrue(activity.contains("runOnUiThread {"))
        // Everything else -- /t and /q above all -- keeps the routing it had, screen by screen.
        for (line in listOf(
            "is Screen.Plaque -> if (!s.busy) startTap(url)",
            "is Screen.Tap -> if (!s.busy) onPlaque(url)",
            "is Screen.Welcome -> Unit",
            "is Screen.Code -> if (!s.busy) startTap(url)",
            "else -> startTap(url)",
        )) {
            assertTrue(line, newIntent.contains(line))
        }
        assertTrue(Regex("""is Screen\.Ready -> \{\s*screen = Screen\.Tap\(s\.pending\)\s*onPlaque\(url\)\s*}""").containsMatchIn(newIntent))
    }

    @Test
    fun theWizardTakesTheLinkAsAPaste() {
        val route = body("private fun routeInvitation(")
        assertTrue(Regex("""InviteArrival\.Route\.WIZARD -> openInvitation\(url\)\s*\n""").containsMatchIn(route))
        val open = body("private fun openInvitation(")
        assertTrue("the paste flow, with the link as what was pasted", open.contains("submitCode(url)"))
        assertTrue("no secure chip: no code screen to paste on, as on iOS", open.contains("is Screen.Blocked -> return"))
        val screens = body("private fun inActivation(")
        assertTrue("the activation screens", screens.contains(
            "is Screen.Code, is Screen.Welcome, is Screen.Ready, is Screen.Tap, is Screen.Waiting, is Screen.Blocked -> true"))
        // What leads only into activation: iOS's activation .problem (an unreadable key) and its
        // code screen after a tap's 401.
        assertTrue(screens.contains("is Screen.Retryable -> s.problem == Problem.KEY_UNREADABLE"))
        assertTrue(screens.contains("is Screen.TapTrouble -> s.problem == TapProblem.SIGNED_OUT"))
        // A bind for another invitation is dropped as Back drops it; the poll stops with its screen.
        assertTrue(open.contains("main.removeCallbacks(pollTick)"))
        assertEquals("abandon(s.pending) on the three screens that hold a bind", 3, Regex("""abandon\(s\.pending\)""").findAll(open).count())
    }

    @Test
    fun anActivatedPhoneHandsExactlyThatUrlToTheBrowserAndNothingElse() {
        // The screens of a working device -- the staff screens, the tap's, its result, "Activation
        // complete" -- are not activation screens, so the route is the browser's (asserted above).
        val screens = body("private fun inActivation(")
        for (s in listOf("Loading", "Home", "Settings", "Hours", "SetUp", "Plaque", "Result", "Activated")) {
            assertFalse("Screen.$s is a working device's", Regex("""Screen\.$s\b""").containsMatchIn(screens))
        }
        // The branch is one call, with the URL as it arrived.
        val route = body("private fun routeInvitation(")
        assertTrue(Regex("""InviteArrival\.Route\.BROWSER -> openInBrowser\(url\)\s*\n""").containsMatchIn(route))
        assertTrue(route.contains("null -> Unit"))
        // Neither the route nor the browser hand-off touches the screen, the device or the server.
        val browser = body("private fun openInBrowser(")
        assertTrue("that URL, unchanged", browser.contains("Intent(Intent.ACTION_VIEW, Uri.parse(url))"))
        assertTrue("only a browser answers: the App Link cannot bring it back here",
            browser.contains("Intent.makeMainSelectorActivity(Intent.ACTION_MAIN, Intent.CATEGORY_APP_BROWSER)"))
        for ((name, text) in listOf("routeInvitation" to route, "openInBrowser" to browser)) {
            for (touch in listOf("screen =", "flow.", "tapFlow.", "staff.", "work(", "LateWork", ".save(", ".clear(", "home(", "startTap(")) {
                assertFalse("$name: $touch", text.contains(touch))
            }
        }
        assertEquals("the device record is only read", listOf("deviceState.active() != null"),
            Regex("""deviceState\.[^}]*""").findAll(route).map { it.value.trim() }.toList())
    }

    // --- the flow's part --------------------------------------------------------------------------

    private val server = FakeAppServer(code)
    private val keys = JdkKeys()
    private val state = MemoryState()
    private val flow = ActivationFlow(AppClient(HttpUrlTransport(server.base), ServerClock(), MiniJson), keys, state)

    @After
    fun stop() = server.close()

    private fun bound(): PendingActivation {
        val pasted = InviteCode.from(serversLink(server.base, code), server.base)!!
        val facts = (flow.lookup(pasted) as ActivationFlow.LookupResult.Facts).facts
        return (flow.bind(pasted, facts) as ActivationFlow.BindResult.Bound).pending
    }

    @Test
    fun theServersLinkReadAsAPasteLooksUpAndBindsTheInvitation() {
        val p = bound()
        assertEquals(code, p.code)
        assertTrue(keys.live.containsKey(p.key.alias))
    }

    @Test
    fun aBindGivenUpIsDroppedButNeverTheDeviceAPollJustCreated() {
        val walkedAway = bound()
        flow.abandon(walkedAway)
        assertEquals("a bind nobody uses is dropped", listOf(walkedAway.key.alias), keys.deleted)

        // The waiting screen's poll answered "approved" just before a new invitation left the screen.
        val p = bound()
        val w = flow.requestApproval(p) as ApprovalResult.Waiting
        server.statusScript += listOf("approved")
        val done = flow.pollApproval(p, w.approval) as ApprovalResult.Activated
        flow.abandon(p)
        assertEquals("the device's key stays", done.device, state.active())
        assertTrue(keys.live.containsKey(p.key.alias))
        assertFalse(p.key.alias in keys.deleted)
        assertTrue("and it still signs", flow.home() is ActivationFlow.HomeResult.SetUp)
    }

    @Test
    fun aNewWizardTouchesNoWorkingDeviceBeforeItCompletes() {
        // Held for the record: what makes a wizard over a device safe (a fresh key under its own
        // alias, the record replaced only by a finished activation), though the activity routes an
        // invitation into the wizard only where no working device is shown.
        val first = (flow.complete(bound(), "tag=04A1B2C3D4E5F6&ctr=000001&cmac=00") as CompleteResult.Activated).device
        val p = bound()
        assertNotEquals(first.keyAlias, p.key.alias)
        flow.abandon(p)
        assertEquals(first, state.active())
        assertTrue(keys.live.containsKey(first.keyAlias))
        assertTrue(flow.home() is ActivationFlow.HomeResult.SetUp)
    }
}
