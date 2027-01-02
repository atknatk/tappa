# Q13 S6 + S2 approved screen texts (USER "tappa metinleri evet", 2026-12-26)

Scope: shared branch only; NOT main, NOT live (lawyer answer + separate USER word).

## S6 — source
- file: web/templates/pages/anonymise.go
- branch: q13-s6-anonymise, commit fde1d02ba3399e7e684cae4e0f4a31b003f09bbc (the file's last change; unchanged in
  every later commit of the push that carries this line)
- blob: 06c3a5603632f57adc41c6e3f5af6ab26f3028ab
- since the approved blob (e2f7f302, 50d4e5be3f7d49c8851aaecfce9923bb841e7f59) only comment lines changed (the two
  conditional sentences' explanation, security delta MEDIUM-1/2); every string below is byte for byte the same

## S6 — strings as in that blob
```
	AnonymisedName        = "Anonymised person"
	AnonymisedMarker      = "Anonymised"
	AnonymiseButton       = "Anonymise"
	AnonymiseKicker       = "Person card"
	AnonymiseTitle        = "Anonymise this person"
	AnonymiseSubmit       = "Anonymise this person"
	AnonymiseBack         = "Back to the card"
	AnonymiseConfirmLabel = "Type their name to confirm"
	AnonymiseDoneHeading  = "Person anonymised"
	AnonymiseNothingChanged = "Nothing was changed"
)

var AnonymiseExplanation = []string{
	"This removes the person's name, email, staff code, role, integration reference and every personal detail on the card " +
		"(nickname, gender, date of birth, nationality, ID card and passport numbers, address, phone numbers and greeting " +
		"settings). Their phone sign-ins, open invitations and approval requests end, and the card stops being linked to " +
		"a panel sign-in.",
	"Their time records and leave records stay, as the record of the hours worked and the leave taken. They will " +
		"show as \"" + AnonymisedName + "\".",
	"This cannot be undone. The person cannot be brought back from the archive afterwards; if they return, add them " +
		"again as a new person.",
}

const (
	AnonymiseGroupNote     = "A business in your group keeps the name on the records of shifts this person worked at its sites."
	AnonymiseConnectedNote = "Anything already sent to a connected system stays there."
)

const (
	AnonymiseNameMismatch = "That is not the name on the card. Type it exactly as it is shown above. Nothing was changed."
	AnonymiseActiveTitle  = "Archive them first"
	AnonymiseActive       = "Only an archived person can be anonymised. Archive them from their card, then come back. Nothing was changed."
	AnonymiseAlreadyTitle = "Already anonymised"
	AnonymiseAlready      = "This person has already been anonymised. Nothing was changed."
	AnonymiseOwnerTitle   = "Only an owner can do this"
	AnonymiseOwnerOnly    = "Anonymising a person is an owner's decision. Ask an owner of the business. Nothing was changed."
	AnonymiseOwnRowTitle  = "Not your own card"
	AnonymiseOwnRow       = "This card is linked to your own sign-in. Ask an owner of the business. Nothing was changed."
	UnarchiveAnonTitle    = "This person was anonymised"
	UnarchiveAnonymised   = "An anonymised person cannot be brought back from the archive. If they return, add them again as a new person. Nothing was changed."
```

## Marks
- APPROVED (USER, 2026-12-26, "tappa metinleri evet"): every S6 string above, as written.
- APPROVED (USER, 2026-12-26, "role evet"): the word "role" in the explanation ("staff code, role, integration reference"), added after the first list (lens B8).
- AWAITING USER APPROVAL: none.
- APPROVED (USER, 2026-12-27, "metinler" EVET): AnonymiseConnectedNote is replaced by option A of the replacement
  section below (output mask decision A: no mask). The code carries option A since batch 27; the sentence in the block
  above is the earlier approved text, kept as the record of that blob.
- Text approval is not main or live approval: those wait for the lawyer answer and a separate USER word.
- Rule: any word that enters these texts later is listed here the same way, awaiting approval, until the USER answers.

## S6 — replacement of AnonymiseConnectedNote (APPROVED (USER, 2026-12-27): option A)
- source: security delta MEDIUM-1; sent to the coordinator on 2026-12-27. The approved current sentence above
  ("Anything already sent to a connected system stays there.") stayed in the code until the USER answered; since batch 27
  the code carries option A (web/templates/pages/anonymise.go, AnonymiseConnectedNote).
- the choice between A and B depends on the output-mask decision (whether the staff code and integration reference keep
  going to connected systems). Output mask: decided by USER 2026-12-27 -- A, no mask (the lawyer's 5(c) answer can still
  reopen it).
- option A (no output mask) -- APPROVED (USER, 2026-12-27, "metinler" EVET): "Their time records keep their staff code and integration reference for connected systems, and a connected system can still read them there, now or later. Anything already sent to one stays there."
- option B (if the output mask is chosen) -- not chosen: "Their staff code and integration reference stay on the stored time records but are no longer sent to your connected systems. Anything already sent to one stays there."
- APPROVED (USER, 2026-12-27): option A, as written (was AWAITING USER APPROVAL). Option B: not chosen.

## S2 — operator cancel confirm label
- APPROVED (USER, 2026-12-26): "Cancel this deletion request" (internal/handler/operator / web/templates/operatorpages/deletions.templ)
- APPROVED (USER, 2026-12-27, "metinler" EVET; was AWAITING USER APPROVAL): problemDeletionCancelUnconfirmed.Message
  (internal/handler/operator/render.go:594), verbatim from
  the code: "Cancelling a deletion request can lift the business's suspension, so it needs the box beside the button ticked: a wrong click changes nothing. Nothing was changed."
  Its title reuses the existing "The box was not ticked" (the coordinator reports it approved).

## S7 — source (APPROVED (USER, 2026-12-27))
- file: web/templates/pages/retention.go (the markup: retention.templ)
- branch: q13-s7-retention (base q13-s6-anonymise 82271ab6); the shared branch merged in three times, each a real
  merge: 01a4c9e7 (batch 24 + S6b) at 6c7de450, d9764241 (batch 25: S3 + S4) at 8c68db80, cf3ba06a (reset lock
  diagnostics) at dd33d36a; the strings file has not changed since its first commit 2f939b5b
- reused from S6 as approved, unchanged: AnonymisedName ("Anonymised person", inside the second explanation sentence),
  AnonymiseConnectedNote, AnonymiseNothingChanged, the owner-only refusal (AnonymiseOwnerTitle, AnonymiseOwnerOnly) and
  the own-row refusal (AnonymiseOwnRowTitle, AnonymiseOwnRow)
- the automatic job (U6 (b), option A) adds NO user-visible text: it writes trail rows and log lines only

## S7 — new strings (APPROVED (USER, 2026-12-27))
```
	RetentionLink         = "Anonymise people past retention"
	RetentionKicker       = "People"
	RetentionTitle        = "Anonymise people past retention"
	RetentionSubmit       = "Anonymise these people"
	RetentionBack         = "Back to People"
	RetentionConfirmLabel = "Type the number of people to confirm"
	RetentionDoneHeading  = "People anonymised"
	RetentionNobodyTitle  = "Nobody to anonymise"
	RetentionBusyTitle    = "Already in progress"

	RetentionExplanation:
	"For each of them this removes the name, email, staff code, role, integration reference and every personal detail on the card. Their phone sign-ins, open invitations and approval requests end, and their cards stop being linked to a panel sign-in."
	"Their time records and leave records stay, as the record of the hours worked and the leave taken. They will show as \"Anonymised person\"."
	"This cannot be undone. They cannot be brought back from the archive afterwards."

	RetentionGroupNote     = "A business in your group keeps the names on the records of shifts some of these people worked at its sites."
	RetentionCountMismatch = "That is not the number shown. Type it exactly as it is shown above. Nothing was changed."
	RetentionBusy          = "These people are being anonymised by another request. Wait a minute, then open this page again. Nothing was changed."

	RetentionCount(n, days)  "1 archived person left more than {days} days ago, by the last working day on their card."
	                         "{n} archived people left more than {days} days ago, by the last working day on their card."
	RetentionNobody(days)    "No archived person's last working day is more than {days} days ago."
	RetentionUndated(n)      "1 archived person has no last working day on their card and is not included. Anonymise them from their card."
	                         "{n} archived people have no last working day on their card and are not included. Anonymise them one by one from their card."
	RetentionBatchNote(100)  "One press anonymises up to 100 people. Press again for the rest."
	RetentionDone(n)         "1 person was anonymised." / "{n} people were anonymised."
	RetentionRemaining(n)    "1 more person is past retention. Type the new number below to continue."
	                         "{n} more people are past retention. Type the new number below to continue."
```

## S7 — marks
- APPROVED (USER, 2026-12-27, "metinler" EVET): every S7 string above, as written (drafted 2026-12-27; was AWAITING
  USER APPROVAL until then).
- The singular RetentionRemaining(1) -- "1 more person is past retention. Type the new number below to continue." --
  was missing from the coordinator's first list; sent separately on 2026-12-27. APPROVED (USER, 2026-12-27) like the rest.

## S5 — the business eraser (branch q13-s5-business-eraser; batch 27)
- file: internal/domain/tenant/businesserase.go (`ErasedName`)
- APPROVED (USER, 2026-12-27, "metinler" EVET; was AWAITING USER APPROVAL): "Deleted person" -- the name every erased row takes: the deleted business's employee rows and
  its membership rows (the eraser writes it), and its panel invitations (00186's identity_erase_tenant_invites already
  writes the same literal; ADR 0051 §2.9.9's inventory names it). It is shown wherever a kept time record of the
  deleted business is read (the business is suspended; the operator's surfaces show ids, not names).
- No other user-visible text: the operator screens are unchanged, and the completion e-mail (ADR 0051 §2.9.7, `Confirm`)
  is NOT built -- its text waits for the lawyer's answer and K-A / K-D's approval.
- The member cap (more than 20 membership rows: nothing erased) adds NO user-visible text: the operator's deletions list
  keeps the request in its existing state "Approved, not completed — N days left" with its existing "Run the erasure"
  button; the refusal is a trail row (`tenant.deletion_refused`, class `member_cap`) and an error log line, neither
  shown to a user.

## Staff app — My hours off line (iOS/Android)
- APPROVED (USER, 2027-01-01, question window: "İşveren cümlesi uygun"; relayed by the coordinator's 2027-01-01
  07:33:53Z message "USER KARARLARI (1 Oca)" and confirmed in the coordinator's 2027-01-02 line): "Your employer has not turned this on."
- iOS: mobile/ios/Taptime/StaffCopy.swift, `StaffCopy.hoursNotOn` (English only), the one line of `HoursOffView`
  (mobile/ios/Taptime/StaffViews.swift): the My hours tab's screen while the employer has My hours off (`/me` says
  `hoursWeeks` 0). Added in commit 5c143e77 (branches ios-build4-prep, ios-build5-cleanup, android-build5; not on main)
  with the mark "USER text approval pending (2026-12-31)"; it was pending until this approval.
- Android: NOT covered. mobile/android/app/src/main/res/values/strings.xml has no byte-identical string; its nearest
  key, `hours_off` ("Your employer has turned My hours off."), is a different sentence (the notice when My hours is
  turned off while open, M16-33) and is not part of this approval.
- The approval covers exactly this sentence and nothing else: no other word, translation or screen around it.
