# App Store — Taptime staff app

> M16-27 / M16-28 working document (2026-11-25). Metadata, the App Privacy answers and the
> App Store Connect internal-testing runbook for `mt.taptime.app` (team `P6PM935BK2`). **No secret, address, e-mail or
> invitation link goes in this file** (the repository is public): the review notes' demo access
> and contact details are typed only into App Store Connect.
>
> Same gates as Google Play (`docs/store/google-play.md`): App Store Connect internal testing first; App Review waits for
> PR #49 on `main` (`/app/v1/account/delete`) and the lawyer-approved privacy text (M16-41).

## 1. What the build carries (measured 2026-11-25, unsigned Release build for `generic/platform=iOS`)

| Item | Value | Where |
|---|---|---|
| Bundle ids | `mt.taptime.app`, widget `mt.taptime.app.widgets` | `Taptime.xcodeproj` |
| Version | `MARKETING_VERSION` 1.0.0, `CURRENT_PROJECT_VERSION` 4 (project level, both targets) | |
| App icon | `Taptime/Assets.xcassets/AppIcon.appiconset`, one 1024 px universal image, no alpha — the launcher plaque on tappa-green | product: `Assets.car`, `CFBundleIconName = AppIcon` |
| Privacy manifests | `Taptime/PrivacyInfo.xcprivacy`, `TaptimeWidgets/PrivacyInfo.xcprivacy` | both copied into the product |
| Export compliance | `ITSAppUsesNonExemptEncryption = false` — HTTPS and the device-key signature only (authentication, exempt) | `Taptime/Info.plist` |
| Entitlements | associated domains `applinks:taptime.mt`, NFC reader formats `TAG` (App Store Connect refuses `NDEF` for a 15.0 target, ITMS-90778, measured 2026-11-27; the app opens only the NDEF reader session), App Group `group.mt.taptime.app`; no push | `Taptime/Taptime.entitlements` |
| AASA | live: `P6PM935BK2.mt.taptime.app`, paths `/t`, `/q`, and `/activate` only with a non-empty `code` query item | `https://taptime.mt/.well-known/apple-app-site-association` |

## 2. Metadata

| Field | Value |
|---|---|
| Name (≤ 30) | Taptime: Clock In — "Taptime" is taken on the App Store (measured 2026-11-27, user decision the same day); the home-screen name stays Taptime |
| Subtitle (≤ 30) | Tap the plaque. You're in. |
| Primary language | English (U.K.) only — build 4 ships English only; Turkish is planned for a later version |
| Category | Business |
| Price | Free |
| Support URL | https://taptime.mt |
| Marketing URL | https://taptime.mt |
| Privacy policy URL | https://taptime.mt/legal/privacy (replaced by the approved text before App Review, same URL) |
| Copyright | 2026 Everva Bilisim A.S. |
| Age rating | every questionnaire answer *None / No* → 4+ |
| Keywords (≤ 100) | `time clock,attendance,clock in,timesheet,shift,NFC,staff,hours,workplace,punch` |

**Promotional text (≤ 170)**

- en: `Clock in by tapping the plaque at your workplace. No fingerprints, no tracking — your location is read only at the moment you tap.`
- tr: `İş yerindeki plakete dokunarak giriş yap. Parmak izi yok, takip yok — konumun yalnız dokunduğun anda okunur.`

**Description** — the Google Play full description (`docs/store/google-play.md` §1), word for
word, both languages, with one line added after the feature list:

- en: `• On iPhone, a home-screen widget and a lock-screen counter (iOS 16.2 or later) show your time at work`
- tr: `• iPhone'da ana ekran widget'ı ve kilit ekranı sayacı (iOS 16.2 ve sonrası) işteki süreni gösterir`

**Screenshots** — required: 6.9" iPhone (1320 × 2868) or 6.5" (1284 × 2778). Shown with a
**demo business**, never a real employee (user decision 2026-11-25). Rendered by CI from the DEBUG screenshot
mode (`.github/workflows/ios-ui.yml`, `scripts/mobile-ios-storeshots.sh`): five shots — tap, result, today, My hours,
settings — at 6.9" (1320 × 2868) and 6.7" (1290 × 2796), in the run's artifact; not uploaded yet.

## 3. App Privacy (the label)

Mirrors `Taptime/PrivacyInfo.xcprivacy`. Every answer: **not used for tracking**.

| Data type | Collected | Linked to the user | Purpose |
|---|---|---|---|
| Location — Precise Location | Yes | Yes | App Functionality |
| Location — Coarse Location (the server stores each tap's source IP and matches it to the workplace network, `internal/handler/apptap.go` `SourceIP`) | Yes | Yes | App Functionality |
| Identifiers — Device ID | Yes | Yes | App Functionality |
| User Content — Other User Content (clock in/out, a forgotten clock-out's time) | Yes | Yes | App Functionality |
| Contact info, health, financial, contacts, browsing, search, purchases, diagnostics, usage data, sensitive info | No | — | — |

No third-party SDK, no analytics, one host (`taptime.mt`). Location is one foreground reading at
the press (CLAUDE.md §4.2); the Info.plist strings say so.

## 4. App Review notes

### 4.0 Submitted 2026-11-30 — Q55 (a), today's live code

1.0.0 (2) went to review on 2026-11-30 (`WAITING_FOR_REVIEW`) with the text below. Release type: first **MANUAL**,
then the same day **AFTER_APPROVAL** (user: *publish as soon as approved*).
The activation links are the demo business's (Alex Morgan; spare Sam Taylor), shown once in the panel and
typed only into App Store Connect; extended by hand to 2026-12-30 (below). Sign-in = the demo business's manager
`apple.review@taptime.mt` (password: Infisical `shared-infra/prod/tappa-mobile`,
`TAPTIME_REVIEW_MANAGER_PASSWORD`). Attachment: `review-qr-front-door.png`, the plaque's static QR
(`https://taptime.mt/t?tag=0492A2BA902390`) drawn with `internal/qrcode`.

**The two review invitations were extended to 30 days** (2026-11-30, the user's request, these two only): the
panel mints every invite for 7 days; the product's ceiling is 30 (`internal/invite/manager.go` `maxTTL`). The user
ran one `UPDATE employee_invites SET expires_at = created_at + interval '30 days'` as `tappa_owner`, guarded to
exactly the two unused invites of Taptime Demo's Alex Morgan and Sam Taylor; it leaves no `audit_log` row.

**China mainland is excluded** from the territories (2026-11-30): App Store Connect blocked the first
submission on two China-only compliance forms (Security Assessment, AI-generated content declaration).

**Rejected, then build 3** (read from the App Store Connect API on 2026-12-07). App Review ran 1.0.0 (2) on an
iPad and rejected it (Guideline 5.6, as `2fe7da76` records): after activation the app drew a full-screen
no-reader problem with no button, so Today, My hours and Settings (the privacy policy, *Delete my account*) were
unreachable. The fixes on `m16-store` (2026-12-01): the staff screens open without a reader and the plaque button
says so (`2fe7da76`); the no-reader words name *this device* (`94d323da`); `UIRequiredDeviceCapabilities = [nfc]`
and build 3 (`fa5cda0d`) — set before the first release, because an update cannot later exclude devices a
released version supported. Build 1.0.0 (3) was uploaded on 2026-12-01 (`VALID`, required capabilities
`arm64, nfc`) and attached to version 1.0.0, which stands in `PREPARE_FOR_SUBMISSION`; the submission `628745ac`
is `UNRESOLVED_ISSUES` (its item `REJECTED`). The contact and demo sign-in are unchanged. *Correction
(2026-12-11):* the 2026-12-01 session did update the review notes and replied in the Resolution Center (read in
App Store Connect on 2026-12-11). The guess that the reviewer activated on an iPad is wrong too: the production
records show no invitation consented or used, and no app device, before 2026-12-07 (see *Rejected again* below).

**Resubmitted 2026-12-07 20:30 UTC** (ASC API, the user's go-ahead): `PATCH /v1/reviewSubmissions/{id}` with
`submitted: true` alone is refused while the item stays `REJECTED` (409 *"Version is not ready to be submitted
yet"*); first `PATCH /v1/reviewSubmissionItems/{id}` with `resolved: true` (item → `READY_FOR_REVIEW`), then the
submission → `WAITING_FOR_REVIEW`. Same submission `628745ac`, version 1.0.0 with build 3, release
`AFTER_APPROVAL`. No new Resolution Center reply was sent with it; the notes were the ones the 2026-12-01 session
wrote.

**Rejected again 2026-12-11** — the same Guideline 5.6 text word for word (*"features that appear to have been
intentionally hidden during the review process"*), naming no feature. The demo business's records (production,
read-only, 2026-12-11) show the reviewer never got into the app:
- no app device, and no invitation used, ever;
- on 2026-12-07 03:19–04:59 UTC (before the resubmission), both invitations were consented: Alex Morgan from the
  app, Sam Taylor from a browser. *"My phone can't tap"* asked for a manager's approval four times, and each
  request expired after its 15 minutes undecided;
- the *App Review* manager account never signed in: no session and no failed sign-in;
- nothing at all in either review window (2026-11-30 → 12-01, 2026-12-07 20:30 UTC → 12-11). The app most likely
  never got past *Set up this phone*: the link has to be carried from the notes into the app by hand (opened in
  Safari it starts the web version), and the Sign-In Information has no field in the app.

From Apple's side, everything in the screenshots was unreachable. The user's decisions (2026-12-11):
- reply in the Resolution Center first and ask which feature looked hidden; the user approves the text before it
  goes. **Sent 2026-12-11** (the user's *"gönder"*; App Store Connect shows it as 10:07 PM): the records above in
  short, an apology that the notes did not say the Sign-In Information is for the web panel and that the reviewer
  acts as the manager, the five one-iPhone steps, the question, and the promise of build 4, a screen recording
  and a call if they prefer;
- build 4 (iOS 1.0.0 (4); Android versionCode 4, not yet uploaded), with the §9 decisions now in CLAUDE.md §9:
  - a *"Are you the manager? Approve it on this phone"* link on the approval wait;
  - a *"Go to Today"* button on *Activation complete* and on the tap result screen;
- screenshot 6 (the missing-time card, which cannot appear within one review session) is dropped;
- the user enters past manual records for Alex Morgan in the panel so Today and My hours are not empty;
- a screen recording of the full path on an iPhone with a real plaque;
- the notes rewritten as one-iPhone steps.

```
Taptime is a commercial time-and-attendance service that businesses subscribe to on the web (Guideline 3.1.3(c)). It is not an internal app for one organisation: any business can open an account at taptime.mt/signup and invite its own staff, who then use this app. There is nothing to buy in the app.

The sign-in details above are for a MANAGER of our demo business "Taptime Demo", used on the web panel at https://taptime.mt/admin. Staff do not sign in with a password in this version: a manager invites them, and each phone is linked to the workplace once.

Review path (an iPhone and a computer; no NFC plaque needed):
1. On the iPhone, open Taptime. On "Set up this phone", paste this activation link into the "Activation link" field and tap Continue:
   <ACTIVATION_LINK>
   (Please paste it into the app. Opened in Safari, the link starts our web version instead.)
   On the next screen, read the short notice and tap "Agree and continue".
2. At "Now tap the plaque", tap "My phone can't tap". The app shows a 6-digit code (valid for 15 minutes).
3. On a computer, sign in at https://taptime.mt/admin with the manager account above and open People. At the top, "Phones waiting for approval" lists the request with the same code; tap Approve. The app finishes linking within a few seconds.
4. With the iPhone Camera, scan the attached QR image (review-qr-front-door.png). It is the printed QR of the demo venue "Front door" and opens Taptime. Tap "Clock in". The record is saved as "flagged" for the manager to check, because a printed QR does not prove that you are at the venue. That is the expected result; it appears in the panel under The Spike.
5. In the app, My hours shows your record. Settings has the privacy policy and "Delete my account" (Guideline 5.1.1(v)).

Spare activation link, if the first one has already been used:
   <ACTIVATION_LINK>
Both links stay valid until 30 December 2026. If they stop working, write to us and we will send a new one the same day.

Notes:
- The panel may show "This plaque needs replacing" for the demo plaque. That refers to how our team recorded the plaque's setup and does not affect the review path.
- Location is read once, at the moment you tap Clock in, and never in the background. The app uses no biometrics, no ads and no third-party tracking.
```

### 4.1 Phase H path (draft 2026-11-28 — for the second submission)


The Phase H path (ADR 0051; Q55 (b); M16-52, M16-53, M16-56). M16-57 moves the final text into
`mobile/README.md` → *Store review* once the demo business exists, and checks every step on a device.
`<…>` are placeholders: the real values are typed only into App Store Connect.

**Notes field (English, as pasted):**

```
Taptime is a commercial time-and-attendance service that businesses subscribe to on the web
(Guideline 3.1.3(c)). It is not an internal app for one organisation: any business can open an
account at taptime.mt/signup, and its staff then use this app. There is nothing to buy in the app.

Review path (one iPhone, no NFC plaque needed):
1. Open the app and tap Sign in. E-mail: <DEMO_EMPLOYEE_EMAIL>  Password: <DEMO_EMPLOYEE_PASSWORD>
2. Read the short notice and continue.
3. The app asks you to tap your workplace's plaque. Instead, scan the attached QR image
   (<QR_ATTACHMENT>) with the iPhone Camera. This demo business is flagged for review, so its
   printed QR can link a phone; at a real workplace only the plaque, a live venue screen or a
   manager's approval can.
4. Tap Clock in. The record is saved as "flagged" for the manager to check, because a printed QR
   does not prove that you are at the venue. That is the expected result.
5. My hours shows your record. Settings > Delete my account sends a deletion request
   (Guideline 5.1.1(v)).

"Create a business account" opens the web sign-up inside the app. It checks a real EU VAT number,
so it may stop at that step; you do not need it to review the staff app.
Location is read once, at the moment you tap Clock in. The app never reads it in the background.
```

**If App Review answers under Guideline 3.2 (*"limited audience"* / *"intended for a specific
business"*) — Resolution Center reply (draft):**

```
Taptime is not built for one organisation. It is a multi-tenant product that any business can buy:
employers sign up at taptime.mt/signup and invite their own staff. Accounts are created by each
employer, which
Guideline 3.1.3(c) allows for services sold directly to organisations; there are no purchases in
the app. The review account belongs to our demo business; we are happy to set up another one.
```

If the rejection stands after the reply, the next options (Apple's *Unlisted App Distribution*, or
Apple Business Manager custom apps) are a user decision (M16-57 → *Rejection risks*).

## 5. App Store Connect internal-testing runbook

Signing and the first install are the user's (Xcode, automatic signing, team `P6PM935BK2`).

1. Xcode → both targets (Taptime, TaptimeWidgets) → Signing & Capabilities: team `P6PM935BK2`,
   *Automatically manage signing*, App Groups `group.mt.taptime.app` ticked.
2. App Store Connect → Apps → **+** → New App: iOS, name *Taptime: Clock In*, primary language English (U.K.),
   bundle id `mt.taptime.app`, SKU `taptime-ios`. **Done 2026-11-27** (Apple ID 6840191846, team
   Everva Bilişim Anonim Şirketi).
3. Xcode → destination *Any iOS Device (arm64)* → Product → Archive → Distribute App →
   App Store Connect → Upload. From the command line (how build 1.0.0 (1) went up, 2026-11-27):
   `xcodebuild archive` then `xcodebuild -exportArchive` with an export options plist
   (`method` app-store-connect, `destination` upload, `teamID` P6PM935BK2, automatic signing), both
   with `-allowProvisioningUpdates` and the team's App Store Connect API key
   (`-authenticationKeyPath/-KeyID/-KeyIssuerID`). The key is team-wide and lives in Infisical
   (project `optiway`, `prod`, `/brands/optiway/ios`: `ASC_API_KEY_P8_BASE64`, `ASC_API_KEY_ID`,
   `ASC_API_ISSUER_ID`); the `.p8` is written to a private temporary file only for the command.
4. App Store Connect → the app's beta-testing tab (Apple's beta service; its product name fits the
   repository's test-name pattern, `cmd/tappa/testnames_test.go:95`, so it is not spelled here) → the build → export compliance is answered by the Info.plist
   key → add the internal testers group. Internal testing needs no review; external testing
   needs Beta App Review and the §4 notes. **Done 2026-11-28:** internal group *Everva*,
   automatic distribution on (every Xcode upload reaches it; the setting cannot be changed later),
   two team users invited (names and addresses only in App Store Connect); build 1.0.0 (1)
   *Ready to Test*, which expires 90 days after upload.
5. Next build: raise `CURRENT_PROJECT_VERSION` (and `MARKETING_VERSION` for a new release).
   App Store Connect refuses a build number it has already seen for that version.
