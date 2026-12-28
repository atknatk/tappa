package mt.taptime.app.activation

import java.net.URI
import java.net.URISyntaxException

// What the person and the plaque hand the app, read before anything is sent.

/**
 * The invite code from what was pasted -- or, since the user's decision of 2026-12-11 (Q40's
 * second half reversed), from the invitation link the system opened the app with: the App Link to
 * `<base>/activate?code=…` (internal/invite activationURL) goes through this same reader, as if it
 * had been pasted. What a person can copy out of a message is the whole link, so both are
 * accepted: the bare value, or the `code` parameter of a link that is THIS server's activation
 * link -- the base URL's scheme and host, the path exactly `/activate` (security review,
 * 2026-11-18; the iOS twin's rule). A look-alike link of another host never has its code sent
 * here. The code is 43 unpadded base64url characters (internal/invite, codeLen); anything else is
 * refused without a request. The value is held in memory for the activation and never stored or
 * logged.
 */
object InviteCode {
    const val PATH = "/activate"
    private const val LEN = 43

    fun from(pasted: String, baseUrl: String): String? {
        val s = pasted.trim()
        if (looksLikeCode(s)) return s
        val uri = try {
            URI(s)
        } catch (_: URISyntaxException) {
            return null
        }
        val base = try {
            URI(baseUrl.trim())
        } catch (_: URISyntaxException) {
            return null
        }
        if (uri.scheme == null || !uri.scheme.equals(base.scheme, ignoreCase = true)) return null
        if (uri.host == null || !uri.host.equals(base.host, ignoreCase = true) || uri.rawUserInfo != null) return null
        // The PORT too (M16-12 hand-over (2)): PlaqueRead compares it, and the two readers of
        // "this server's URL" must agree -- https://taptime.mt:8443 is another server.
        if (effectivePort(uri) != effectivePort(base)) return null
        if (uri.rawPath != PATH) return null
        val v = codeParam(uri) ?: return null
        return if (looksLikeCode(v)) v else null
    }

    /**
     * Whether [url] names a code at all: a `code` parameter with a value, readable or not (the first
     * one, the one [from] reads). The browser wizard's own steps under the same path -- `?step=2`,
     * `?step=3`, `?cookiecheck=…`, `?from=…`, bare `/activate` -- name none: they are its pages, not
     * an invitation (InviteArrival).
     */
    fun carriesCode(url: String): Boolean {
        val uri = try {
            URI(url.trim())
        } catch (_: URISyntaxException) {
            return false
        }
        return !codeParam(uri).isNullOrEmpty()
    }

    /** The raw value of the query's first `code=` pair; null when there is none. */
    private fun codeParam(uri: URI): String? {
        val query = uri.rawQuery ?: return null
        for (pair in query.split('&')) {
            val eq = pair.indexOf('=')
            if (eq > 0 && pair.substring(0, eq) == "code") return pair.substring(eq + 1)
        }
        return null
    }

    /**
     * Whether a URL the system handed the app is THIS server's invitation route: the scheme, host and
     * port of [baseUrl], no user, the path exactly `/activate` -- the manifest's filter, so
     * `/activate/approval/…` and the wizard's other routes are not. Says nothing about the code:
     * [carriesCode] says whether there is one, [from] reads it.
     */
    fun isLink(url: String, baseUrl: String): Boolean {
        val read = parseAbsolute(url) ?: return false
        val base = parseAbsolute(baseUrl) ?: return false
        return read.scheme.equals(base.scheme, ignoreCase = true) && read.host.equals(base.host, ignoreCase = true) &&
            effectivePort(read) == effectivePort(base) && read.rawPath == PATH
    }

    private fun looksLikeCode(s: String): Boolean =
        s.length == LEN && s.all { it in 'A'..'Z' || it in 'a'..'z' || it in '0'..'9' || it == '-' || it == '_' }
}

/**
 * WHERE AN INVITATION LINK GOES (user decision 2026-12-11; the iOS twin's AppModel.open and
 * ActivationModel.takesActivationLink). Pure, so the rule is a unit test.
 *
 * [route]: a link that names no code ([InviteCode.carriesCode]) is the BROWSER wizard's own page,
 * in every state: the filter cannot look at the query on Android 14 and older (the manifest is all
 * it reads), and Chrome hands a same-host link to the app when the page it leaves has no app
 * handler -- /activate/approval's Back link and redirects to /activate?step=3 do exactly that
 * (internal/handler/activateapproval.go). Taken as a paste it would say "That isn't an activation
 * link", stop the browser's wizard and tear down the app's. A link with a code: the activation
 * wizard takes it -- as a paste on "Set up this phone" -- while an activation screen is showing or
 * the phone has no device at all ([Route.WIZARD]); a phone with a device, outside the wizard,
 * hands it to the browser ([Route.BROWSER]), where it went before /activate was an App Link (user
 * decision 2026-12-11): the wizard has no Back to the staff screens, and while it is open a plaque
 * touch would be the NEW activation's, not the working device's clock-in. Null is anything that is
 * not this server's invitation route -- a plaque or a live QR URL above all, whatever the screen,
 * keeps its own route. [activated] is asked only for a link with a code.
 *
 * [takesOver]: an invitation in a wizard that is already working. An answer in flight ([busy])
 * decides the screen, as for a plaque (the person opens the link again if they meant to); the
 * invitation the wizard already holds keeps its place; any other -- or a code that cannot be
 * read -- replaces it, as Back to "Set up this phone" and a new paste would. A link that names no
 * code never does.
 */
object InviteArrival {
    enum class Route { WIZARD, BROWSER }

    fun route(url: String, baseUrl: String, inActivation: Boolean, activated: () -> Boolean): Route? = when {
        !InviteCode.isLink(url, baseUrl) -> null
        !InviteCode.carriesCode(url) -> Route.BROWSER
        inActivation || !activated() -> Route.WIZARD
        else -> Route.BROWSER
    }

    fun takesOver(busy: Boolean, held: String?, url: String, baseUrl: String): Boolean =
        !busy && InviteCode.carriesCode(url) && (held == null || held != InviteCode.from(url, baseUrl))
}

/**
 * The SUN query of a plaque read: the `tag=…&ctr=…&cmac=…` of the URL the chip wrote, exactly as
 * written (the server parses and verifies it -- sun.Parse, sun.Verify; the app judges nothing
 * about the chip, ADR 0045 §2.1).
 *
 * The URL must be THIS app's server's plaque route, `<base>/t`: same scheme, host and port, path
 * exactly `/t`. Another tag's URL is not sent anywhere -- a stranger's NFC sticker must not make
 * the app post its contents to our server.
 */
object PlaqueRead {
    const val PATH = "/t"

    fun sunQuery(url: String, baseUrl: String): String? = routeQuery(url, baseUrl, PATH)

    /**
     * The URL "Open in browser" hands the browser: REBUILT as this server's `<base>/t?` + the verified
     * query, never the URL as it arrived (the iOS twin's rule). Whatever the intent carried besides
     * -- the host's case, an explicit default port -- is not passed on; a URL that is not this
     * server's plaque route yields none.
     */
    fun browserUrl(url: String, baseUrl: String): String? =
        sunQuery(url, baseUrl)?.let { baseUrl.trimEnd('/') + PATH + "?" + it }

}

/**
 * A venue screen's LIVE QR (M16-22, ADR 0045 §2.5): the camera reads the screen's rotating code,
 * `<base>/q?t=<token>`, and the App Link opens the app with it. The query goes to tap/start as
 * `liveQR`, exactly as written -- the server opens the token (GET /q's reader) and the app judges
 * nothing about it, as it judges nothing about a chip.
 *
 * The same origin rule as [PlaqueRead] (scheme, host, port, the exact path `/q`, no user, no
 * fragment): a look-alike host's code is never sent. The token is a ~20-second credential: it is
 * held in memory only and never printed (§7).
 */
object LiveQrRead {
    const val PATH = "/q"

    fun query(url: String, baseUrl: String): String? = routeQuery(url, baseUrl, PATH)

    /** "Open in browser" for a live QR: `<base>/q?` + the verified query, never the URL as it arrived. */
    fun browserUrl(url: String, baseUrl: String): String? =
        query(url, baseUrl)?.let { baseUrl.trimEnd('/') + PATH + "?" + it }
}

/**
 * What opened the tap screen: a plaque (NFC, or its printed static QR -- the same `<base>/t`
 * route, the server tells them apart) or a venue screen's live QR (`<base>/q`). [query] is sent to
 * tap/start and nowhere else; neither is ever printed (the SUN query carries the chip's CMAC, the
 * live query a live token).
 */
sealed interface TapLink {
    val query: String

    /** `<base>/t?` + the query: tap/start's `sun`. */
    class Plaque(override val query: String) : TapLink {
        override fun toString() = "Plaque(query=<redacted>)"
    }

    /** `<base>/q?` + the query: tap/start's `liveQR`. */
    class LiveQr(override val query: String) : TapLink {
        override fun toString() = "LiveQr(query=<redacted>)"
    }

    companion object {
        /** This server's plaque or live QR URL, or null for anything else (it is sent nowhere). */
        fun of(url: String, baseUrl: String): TapLink? =
            PlaqueRead.sunQuery(url, baseUrl)?.let(::Plaque) ?: LiveQrRead.query(url, baseUrl)?.let(::LiveQr)

        /** The URL "Open in browser" hands the browser, rebuilt from the base (the iOS twin's rule). */
        fun browserUrl(url: String, baseUrl: String): String? =
            PlaqueRead.browserUrl(url, baseUrl) ?: LiveQrRead.browserUrl(url, baseUrl)
    }
}

/**
 * The query of [url] when it is THIS server's [path]: same scheme, host and port as [baseUrl], the
 * path exactly [path], no user, no fragment, a non-empty query. The one origin check of the two
 * readers ([PlaqueRead], [LiveQrRead]).
 */
private fun routeQuery(url: String, baseUrl: String, path: String): String? {
    val read = parseAbsolute(url) ?: return null
    val base = parseAbsolute(baseUrl) ?: return null
    if (!read.scheme.equals(base.scheme, ignoreCase = true)) return null
    if (!read.host.equals(base.host, ignoreCase = true)) return null
    if (effectivePort(read) != effectivePort(base)) return null
    if (read.rawPath != path) return null
    if (read.rawFragment != null) return null
    return read.rawQuery?.takeIf { it.isNotEmpty() }
}

private fun parseAbsolute(s: String): URI? = try {
    URI(s.trim()).takeIf { it.isAbsolute && it.host != null && it.rawUserInfo == null }
} catch (_: URISyntaxException) {
    null
}

/** The URI's port, the scheme's default when none is written: what both readers compare. */
internal fun effectivePort(u: URI): Int = when {
    u.port != -1 -> u.port
    u.scheme.equals("https", ignoreCase = true) -> 443
    else -> 80
}
