package mt.taptime.app

import java.io.File
import java.net.URI
import mt.taptime.app.activation.ActivationFlow
import mt.taptime.app.activation.ActivationFlow.ApprovalResult
import mt.taptime.app.activation.ActivationFlow.CompleteResult
import mt.taptime.app.activation.ManagerPanel
import mt.taptime.app.activation.PendingActivation
import mt.taptime.app.tap.Fix
import mt.taptime.app.tap.TapFlow
import mt.taptime.app.wire.AppClient
import mt.taptime.app.wire.HttpUrlTransport
import mt.taptime.app.wire.ServerClock
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * THE WAYS ON FROM A BUTTONLESS SCREEN (user decision 2026-12-11, App Store 5.6; the iOS twin's
 * Approval.approveHere, Done.toToday, TapCopy.Result.toToday):
 *
 *  * the waiting screen's "Are you the manager? Approve it on this phone" opens the panel's People
 *    page on the server the app's AppClient talks to -- no second host;
 *  * "Go to Today" on Activation complete and on a tap's result takes the launch's own path
 *    (MainActivity.home), which lands on the staff home's Today tab once /me answers;
 *  * a result is made by the press's answer and nowhere else, so leaving it cannot bring it back.
 *
 * MainActivity cannot run on the JVM, so its wiring is read from source (comments dropped, as in
 * LocationCallSiteTest); where the path reaches the network, it runs over FakeAppServer.
 */
class ToTodayTest {
    private val code = "q9bX3yJ0r1sT2uV3wX4yZ5a6b7c8d9e0f1g2h3i4j5k"
    private val server = FakeAppServer(code)
    private val keys = JdkKeys()
    private val state = MemoryState()
    private val client = AppClient(HttpUrlTransport(server.base), ServerClock(), MiniJson)
    private val flow = ActivationFlow(client, keys, state)

    @After
    fun stop() = server.close()

    private val mainSrc: File by lazy {
        File(System.getProperty("taptime.mainSrc") ?: throw AssertionError("taptime.mainSrc is not set -- run through Gradle"))
    }

    /** The text without // and /* */ comments. */
    private fun code(s: String): String =
        s.replace(Regex("/\\*.*?\\*/", RegexOption.DOT_MATCHES_ALL), " ").lines().joinToString("\n") { it.substringBefore("//") }

    private val activity: String by lazy { code(File(mainSrc, "kotlin/mt/taptime/app/MainActivity.kt").readText()) }

    private fun bound(): PendingActivation {
        val facts = (flow.lookup(code) as ActivationFlow.LookupResult.Facts).facts
        return (flow.bind(code, facts) as ActivationFlow.BindResult.Bound).pending
    }

    // --- the manager's link ---------------------------------------------------------------------

    @Test
    fun theManagersLinkIsThePanelsPeoplePage() {
        assertEquals("https://taptime.mt/admin/employees", ManagerPanel.peopleUrl("https://taptime.mt"))
        assertEquals("a base with a trailing slash", "https://taptime.mt/admin/employees", ManagerPanel.peopleUrl("https://taptime.mt/"))
        assertEquals("a debug server's port is kept", "https://dev.example.test:8443/admin/employees",
            ManagerPanel.peopleUrl("https://dev.example.test:8443"))
    }

    @Test
    fun theLinkIsOnTheServerTheAppClientTalksTo() {
        val base = URI(BuildConfig.BASE_URL)
        val link = URI(ManagerPanel.peopleUrl(BuildConfig.BASE_URL))
        assertEquals("https", link.scheme)
        assertEquals(base.host, link.host)
        assertEquals(base.port, link.port)
        assertEquals(ManagerPanel.PEOPLE_PATH, link.path)
        // The same value builds the activity's AppClient and the link: one origin, written once.
        assertTrue(activity.contains("AppClient(HttpUrlTransport(BuildConfig.BASE_URL)"))
        assertTrue(activity.contains("ManagerPanel.peopleUrl(BuildConfig.BASE_URL)"))
        assertTrue("the waiting screen's link opens it", Regex("""onApproveHere\s*=\s*::openPeople""").containsMatchIn(activity))
        // No other source names the panel's path or a host of its own.
        val named = mainSrc.walkTopDown().filter { it.isFile && it.extension == "kt" }
            .filter { code(it.readText()).contains("/admin") }.map { it.name }.toList()
        assertEquals(listOf("ManagerPanel.kt"), named)
    }

    // --- "Go to Today" --------------------------------------------------------------------------

    @Test
    fun bothButtonsTakeTheLaunchsPathToToday() {
        assertTrue("Activation complete's button",
            Regex("""is Screen\.Activated -> ActivatedScreen\([^)]*\)\s*\{\s*toToday\(s\)\s*}""").containsMatchIn(activity))
        assertTrue("the result's button",
            Regex("""is Screen\.Result -> ResultScreen\(s\.reply\)\s*\{\s*toToday\(s\)\s*}""").containsMatchIn(activity))
        // The live screen decides (a second press in one frame finds Loading), then the launch's home().
        assertTrue(Regex("""private fun toToday\(from: Screen\)\s*\{\s*if \(screen !== from\) return\s*home\(\)\s*}""")
            .containsMatchIn(activity))
        // home() turns an answered /me into the staff home, whose screen is the Today tab.
        assertTrue(activity.contains("is ActivationFlow.HomeResult.SetUp -> r.me?.let { homeOf(it) }"))
        val homeBranch = activity.substringAfter("is Screen.Home -> {").substringBefore("is Screen.Hours -> {")
        assertTrue(homeBranch.contains("StaffShell(Tab.TODAY"))
    }

    @Test
    fun aResultIsMadeOnlyByThePressSoTodayCannotBringItBack() {
        val made = Regex("""Screen\.Result\(""").findAll(activity).count()
        assertEquals("one construction of the result screen", 1, made)
        assertTrue(activity.contains("is TapFlow.Press.Recorded -> Screen.Result(r.reply)"))
    }

    @Test
    fun afterEachWayOfActivatingTheLaunchsPathHasTodaysFacts() {
        // By the plaque.
        flow.complete(bound(), "tag=04A1B2C3D4E5F6&ctr=000001&cmac=00") as CompleteResult.Activated
        val byPlaque = flow.home() as ActivationFlow.HomeResult.SetUp
        assertNotNull("/me answered: the staff home, not the offline 'already set up'", byPlaque.me)
        assertEquals("Maria Borg", byPlaque.me!!.employeeName)

        // By the manager's approval (the waiting screen's way, where the new link leads).
        val p = bound()
        val w = flow.requestApproval(p) as ApprovalResult.Waiting
        server.statusScript += listOf("approved")
        flow.pollApproval(p, w.approval) as ApprovalResult.Activated
        val byApproval = flow.home() as ActivationFlow.HomeResult.SetUp
        assertNotNull(byApproval.me)
        assertEquals(p.key.alias, byApproval.device.keyAlias)
    }

    @Test
    fun afterARecordedTapTheLaunchsPathHasTodaysFacts() {
        flow.complete(bound(), "tag=04A1B2C3D4E5F6&ctr=000001&cmac=00") as CompleteResult.Activated
        val tap = TapFlow(client, keys, state, server.base)
        val ready = tap.start("${server.base}/t?tag=04A1B2C3D4E5F6&ctr=000002&cmac=0011223344556677") as TapFlow.Start.Ready
        tap.press(ready, "in", Fix(35.9183, 14.4890, mock = false)) as TapFlow.Press.Recorded
        val home = flow.home() as ActivationFlow.HomeResult.SetUp
        assertNotNull(home.me)
    }
}
