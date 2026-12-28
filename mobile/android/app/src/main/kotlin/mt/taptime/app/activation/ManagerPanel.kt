package mt.taptime.app.activation

/**
 * The waiting screen's way to the manager's own approval (user decision 2026-12-11, App Store 5.6):
 * the panel's People page, where the pairing code is approved, opened in the browser on THIS phone
 * for a manager who is holding it. The origin is the one the app's AppClient talks to -- never a
 * second host -- so the request and its approval are on the same server. The app's App Links are
 * /t, /q and /activate, each an exact path, so the system hands this URL to a browser, not back to
 * the app.
 */
object ManagerPanel {
    const val PEOPLE_PATH = "/admin/employees"

    fun peopleUrl(base: String): String = base.trimEnd('/') + PEOPLE_PATH
}
