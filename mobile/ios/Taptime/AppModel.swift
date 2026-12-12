import SwiftUI

// WHERE A PLAQUE URL GOES, AND WHAT THE APP SHOWS WHEN IT COMES BACK (M16-17). The two halves of
// the app -- activation (ActivationModel) and the tap (TapModel) -- are routed here and nowhere
// else:
//
//   launch        the Keychain record is read first; a plaque URL that arrives before that (a
//                 Universal Link that LAUNCHED the app) waits for it and is then routed. An
//                 activation link on an activated phone waits for the tap screen too (home(),
//                 GET /app/v1/me): it never draws a screen of its own, and a revoked phone must
//                 be found (401 → the code screen) before the link is routed by what is showing
//   plaque URL    (or a venue screen's live QR URL, /q -- M16-22: the same routes)
//                 activated phone   → the tap screen of THIS read (TapModel.plaque)
//                 wizard in progress → the activation (its tap step completes it)
//                 anything else     → "This app isn't set up yet", with Safari (M16-16 hand-off 2)
//   activation    https://<host>/activate?code=.. (a Universal Link since 2026-12-11, Q40's second
//   link          half reversed), told apart by its exact path:
//                 no code (no `code` parameter, or an empty one) → Safari, in every state: a page
//                   of the web wizard (?step=2, ?cookiecheck=.., bare /activate), not an
//                   invitation -- the wizard, an open approval, the device and the screen untouched
//                 activation screens showing → the code entry, as if pasted (activationLinkOpened).
//                   An unreadable key (.problem(keyUnreadable)) is one of them: the record exists
//                   but cannot sign, so the wizard is the way back, and nothing is replaced until a
//                   new activation completes
//                 tap screens or "Activation complete" → Safari, where the link went before it was
//                   a Universal Link (user's decision, 2026-12-11); the screen, the device and the
//                   record stay as they are. The wizard stays closed there: it has no Back to the
//                   tap screens, and while it is open a plaque tap would be the NEW activation's
//                   touch instead of the working device's clock-in
//   back in front a result, a problem, "Activation complete" -- none of them has a way forward on
//                 an iPhone 7-X, which reads a plaque only from the app's own button -- so the app
//                 opens on its tap screen again (GET /app/v1/me), unless a plaque URL brought it
//                 to the front, which wins, or a result arrived while the app was away, which is
//                 shown once before the next return goes home. The result and "Activation
//                 complete" also carry "Go to Today" (goToToday): the same landing, without leaving.
@MainActor
final class AppModel: ObservableObject {
    let activation: ActivationModel
    let tap: TapModel
    /// The staff screens (the native shell, 2026-11-24): Today, My hours, Settings.
    let staff: StaffModel
    private let browser: BrowserOpening
    private let presence: PresenceSync
    private let reminder: ReminderScheduling
    private var launched = false
    private var queued: URL?
    private var returnHome = false
    /// The activation link last handed to Safari, until the app next leaves the front. Should iOS
    /// give the app its own Universal Link straight back instead of opening Safari (not measured on
    /// a device yet, M16-18), the same link arriving again without the app having left is not
    /// handed again -- no loop. A person who taps the link again comes from another app, so the
    /// app has been in the background in between and the link goes to Safari again.
    private var handedToBrowser: URL?
    /// Counts plaque links as they ARRIVE (linkArrived, synchronous in onOpenURL) -- not when their
    /// Task runs. The way back home checks it when its own Task runs, so a link that came with the
    /// return to the front wins whichever of the two Tasks the main actor runs first.
    private var links = 0

    init(activation: ActivationModel, tap: TapModel, browser: BrowserOpening,
         presence: PresenceSync, reminder: ReminderScheduling) {
        self.activation = activation
        self.tap = tap
        self.staff = StaffModel(tap: tap)
        self.browser = browser
        self.presence = presence
        self.reminder = reminder
        staff.onForgotten = { [weak self, weak activation, weak tap] in
            tap?.leave()
            self?.forgetPresence()
            activation?.forgetDevice()
        }
        tap.onMe = { [weak self, weak tap] me in
            let offset = tap?.api.clock.currentOffset ?? 0
            self?.reminder.apply(me, offset: offset)
            // The widget and the lock-screen counter (M16-47) follow the same answer.
            self?.presence.apply(me, offset: offset)
        }
        // EVERY signed-out path clears the reminder, the widget's share and the counter (M16-46
        // trigger 3, M16-47): the home screen's 401, a tap's 401 (its problem screen and its
        // "Start again"), and the quiet /me after a tap.
        tap.onSignedOut = { [weak self, weak activation] in
            self?.forgetPresence()
            self?.staff.forgetPerson() // M16-38: the next activation may be another person
            activation?.signedOut()
        }
        tap.onPresenceGone = { [weak self] in self?.forgetPresence() }
        tap.onStartAgain = { [weak self, weak activation] in
            self?.forgetPresence()
            activation?.startAgain()
        }
        activation.onRelaunch = { [weak self] in
            Task { await self?.boot() }
        }
        activation.onQueuedURL = { [weak self] url in
            Task { await self?.open(url) }
        }
    }

    static func live(baseURL: URL) -> AppModel {
        let client = AppClient(baseURL: baseURL)
        let reader = CoreNFCPlaqueReader()
        let browser = SystemBrowser()
        return AppModel(
            activation: ActivationModel(client: client, keys: SecureEnclaveKeyFactory(), store: KeychainActivationStore(),
                                        reader: reader),
            tap: TapModel(client: client, reader: reader, location: OneShotLocation(), browser: browser),
            browser: browser, presence: .shared, reminder: StaffNotifier.shared)
    }

    private func forgetPresence() {
        reminder.cancel()
        presence.clear()
    }

    func launch() async {
        guard !launched else {
            return
        }
        await boot()
    }

    /// Reads the record and lands on the right screen; a URL that waited for it goes first.
    private func boot() async {
        await activation.start()
        launched = true
        if activation.device == nil {
            // No activated phone (the Android twin's NotActivated): nothing may say "at work".
            forgetPresence()
        }
        if let d = activation.device, activation.screen == .activated {
            tap.enter(d)
        }
        if let u = queued {
            queued = nil
            if InviteCode.isLink(u), activation.device != nil, activation.screen == .activated {
                // An activation link leaves the screen where it is, so the screen is drawn first --
                // the plaque links draw their own instead. home() is also what finds a revoked
                // phone (its 401 is the code screen), and the link then goes where the warm rule
                // sends it from what home() drew: the code entry, or Safari.
                await tap.home()
            }
            await open(u)
        } else if activation.screen == .activated {
            await tap.home()
        }
    }

    /// Called by onOpenURL the moment the link arrives, before any Task: this return to the front is
    /// the link's (M16-17 review -- iOS may deliver .active first, and a Task only marks it late).
    func linkArrived() {
        links += 1
        returnHome = false
    }

    func open(_ url: URL) async {
        guard launched else {
            queued = url
            return
        }
        returnHome = false
        if InviteCode.isLink(url) {
            // Without a code it is no invitation but a page of the web wizard: Safari, whatever
            // is showing -- the wizard, an open approval, the device and the screen untouched.
            if InviteCode.carriesCode(url), activation.takesActivationLink {
                await activation.activationLinkOpened(url)
            } else {
                handToBrowser(url)
            }
        } else if let d = activation.device, !activation.inWizard {
            tap.enter(d)
            activation.showActivated()
            await tap.plaque(url)
        } else {
            await activation.plaqueURLOpened(url)
        }
    }

    func openInBrowser(_ url: URL) {
        browser.open(url)
    }

    /// An /activate link the app does not take, rebuilt from the server's origin (a link of another
    /// host goes nowhere) and handed once per stay in front (handedToBrowser).
    private func handToBrowser(_ url: URL) {
        guard let safe = ActivationLinkURL.browserURL(of: url, base: activation.baseURL), safe != handedToBrowser else {
            return
        }
        handedToBrowser = safe
        browser.open(safe)
    }

    /// The waiting screen's "Are you the manager? Approve it on this phone" (App Store review,
    /// 2026-12-11): a manager holding the phone approves the request in the panel, in Safari.
    func openPeople() {
        browser.open(activation.peopleURL)
    }

    /// "Go to Today" on "Activation complete" and on a tap's result (App Store review, 2026-12-11):
    /// where the return to the front lands -- the staff home -- without leaving the app, and on its
    /// Today tab whatever tab was open last (a person who signed out from Settings comes back to
    /// Settings otherwise). A result on screen is a result seen: home() replaces it, and the next
    /// return finds no result to show again (showUnseenResult).
    func goToToday() async {
        guard let d = activation.device else {
            return
        }
        staff.tab = .today
        tap.enter(d)
        activation.showActivated()
        await tap.home()
    }

    func scenePhase(_ phase: ScenePhase) {
        switch phase {
        case .background:
            handedToBrowser = nil
            returnHome = launched
            tap.inForeground = false
        case .active:
            tap.inForeground = true
            guard returnHome else {
                return
            }
            returnHome = false
            // A result that came back while the app was away is shown first; the NEXT return goes
            // home. (A plaque link never reaches here: linkArrived cleared returnHome.)
            if activation.screen == .activated, tap.showUnseenResult() {
                // The result stays; the reminder, the widget and the counter catch up with it.
                Task { [weak self] in await self?.tap.syncPresence() }
                return
            }
            guard let d = activation.device else {
                return
            }
            switch activation.screen {
            case .done, .activated:
                let seen = links
                Task { [weak self] in
                    // A link arrived after .active but before this ran: the link's screen stands.
                    guard let self = self, self.links == seen else {
                        return
                    }
                    self.tap.enter(d)
                    self.activation.showActivated()
                    await self.tap.home()
                }
            default:
                break
            }
        default:
            break
        }
    }
}

/// What AppModel needs of the reminder (consumer-side interface, §7; the tests pass a fake).
protocol ReminderScheduling: AnyObject {
    /// Follows one /me answer.
    func apply(_ me: MeResponse?, offset: TimeInterval)
    /// Takes the pending and the delivered reminder away.
    func cancel()
}
