# Taptime integration API — integration guide

Guide edition 13 (2026-12-26), for API version 1. This guide is served by the API itself, without a
key, at `GET /v1/guide.md`; its Turkish translation, the same document section by section, at
`GET /v1/guide.tr.md`. The machine-readable contract is the OpenAPI 3.1 document at
`GET /v1/openapi.yaml`; this guide explains it, and where they say the same thing they agree.

Every example answer in this guide is an answer the API gave: they come from one story, told in
sections 4 to 10, run against the real service.

<a id="contents"></a>
## Contents

- [1. Overview](#overview)
- [2. Authentication and keys](#auth)
- [3. The common contract](#common)
- [4. Locations](#locations)
- [5. Employees and activation](#employees)
- [6. The punch feed](#feed)
- [7. The history query](#history)
- [8. The directory](#directory)
- [9. Timesheets](#timesheets)
- [10. Webhooks](#webhooks)
- [11. Suspension](#suspension)
- [12. Contract differences](#differences)
- [13. Apps connecting with OAuth](#oauth)
- [14. Changes to this guide](#changes)

<a id="overview"></a>
## 1. Overview

<a id="overview-what"></a>
### 1.1 What the API does

Taptime records working time by touch: an employee touches a plaque mounted at a location with
their own phone. The integration API lets a business's HR or ERP system:

- write the business's **locations** and **employees** (`PUT`, `DELETE`), so that Taptime knows the
  same places and people your system does, under your own references;
- read the business's **punches** from a feed that never loses one (`GET /v1/punches`), or a time
  range of them (the history query);
- read the **directory** of the employees the business may know of (`GET /v1/directory`);
- read the **counted working time** of the business's own employees over a pay period — the figures
  of Taptime's own report (`GET /v1/timesheets`);
- receive each punch as it happens, by **webhook**.

A request reads and writes **one business only — the one its key belongs to**. No request names a
business, and no parameter widens what a key can reach.

<a id="overview-companies"></a>
### 1.2 Businesses, companies and groups

In Taptime each company is its own **business**, with its own key, its own feed, its own webhook
and its own company code (the `company` field of a punch, for example `KF` or `KM`). Taptime sets
the company code when it enables the API for the business.

Two businesses can belong to one **group of companies** (Taptime sets the group up). In a group:

- an employee of one company can punch at the other company's plaques, and the other way round;
- such a punch **belongs to the employer** — the employer's rules judge it, a manager of the
  employer approves it if it needs approval, and corrections are made at the employer;
- it is in the employer's feed (scope `employer`) **and** in the feed of the company whose plaque
  was touched (scope `location`), with the same `id` in both — see [section 6.2](#feed-scopes);
- each company's directory also lists the other company's employees — see [section 8](#directory).

The story of this guide has two companies of one group: **KF**, whose location `KF-VLT`
("Valletta") has a plaque, and **KM**, whose departments are its locations: in Taptime **a KM
department is a location**, and its plaque is mounted there (`DEP-1`, "Production"). An employee of
KM who works a shift at KF's Valletta touches KF's plaque there.

<a id="overview-host"></a>
### 1.3 Where to send requests

The API has a host of its own: the `servers` URL of the OpenAPI document. Every path is under
`/v1`. The examples below write that address as `$TAPTIME_API` and the key as `$TAPTIME_KEY`; they
are placeholders, not values. On any other Taptime host `/v1` does not exist (404), and the API's
host answers nothing but `/v1` (404). The API sets no cookie and reads none. An app that connects
with OAuth also uses Taptime's own address, for three endpoints — see [section 13](#oauth).

<a id="overview-sandbox"></a>
### 1.4 Sandbox

The sandbox is a separate Taptime for testing an integration: its own domain, its own build of the
server, its own database and its own operator. No production business, key or punch is in it, and
nothing in it reaches production. **Its domain is not chosen yet**: this section will name the
sandbox's hosts when it is. Until then, test against a business Taptime enables for the purpose.

- **Keys start with `tt_test_`** and are issued in the sandbox's Taptime panel. A `tt_test_` key is
  refused in production (401) and a `tt_live_` key is refused in the sandbox (401), before anything
  is looked up.
- **Taptime enables the API there too**, business by business ([2.1](#auth-enable)): until the
  sandbox's operator does, a valid key is 403 `api_disabled`.
- **No e-mail leaves the sandbox**: an activation link is shown in the sandbox's panel, never sent.
- **Everything in this guide holds there**, with one addition: POST /v1/sandbox/taps simulates an
  employee's touch of a location's plaque, because the sandbox has no wall and no phone. Its own
  OpenAPI document is GET /v1/sandbox/openapi.json on the sandbox's API host.

The body names the employee and the location by your references, and the channel (`nfc` or `qr`):

```sh
curl -sS -X POST "$TAPTIME_API/v1/sandbox/taps" \
  -H "Authorization: Bearer $TAPTIME_KEY" \
  -H "Content-Type: application/json" \
  --data-binary '{"employeeRef":"E-1042","locationRef":"KF-VLT","channel":"nfc"}'
```

From the plaque on, the tap is Taptime's own: the plaque's signed read is checked, its counter is
advanced, the rules decide, the record is written, and a punch it makes is in the feed and is sent
to your webhook. The answer (`201`) carries the `verdict` (`ok`, `flag`, `reject` or `ignored`),
the `punchId` the feed and the webhook carry for it, and whether the tap is a punch now (`inFeed`).
An `Idempotency-Key` works as on every write ([3.3](#idempotency)).

- A location created through the API has no address range or coordinate until its owner sets them
  in the panel, so its taps are `flag` and wait for approval ([4](#locations)). The request's own
  address is the tap's address and there is no GPS: give the location your caller's address range
  to see `ok`.
- The same person again within 60 seconds is `ignored`, as in production ([6.1](#feed-what)).
- A location gets its virtual plaque on its own business's first simulated tap there. A location of
  the other company of your group ([1.2](#overview-companies)) can be touched by your employee — the
  group touch — once that company has simulated a tap there itself: the sandbox never provisions a
  plaque in another business. The group touch itself is recorded as a real one is: it advances that
  company's plaque counter and appears in its location feed.

<a id="overview-scope"></a>
### 1.5 What the API does not do (version 1)

- It does not write punches, and it does not cancel or correct them: corrections are made in the
  Taptime panel, by the employer, and a punch already in the feed is never changed. When Taptime has
  turned on corrections in the feed for the business, a punch the employer voids comes again as its
  next version (`version` `2`, `status` `voided`); otherwise `version` stays `1`.
- A business with a connected system locks its weeks through the API ([section 4.1](#locations-weeks)): a
  correction in a locked week waits until the week is unlocked.
- It has no endpoints for departments as such (a KM department is a location), and it cannot delete
  a location.
- It does not manage the webhook: the endpoint, its address and its signing key are the business
  owner's, in the Taptime panel.
- A location has no time zone of its own: the business's time zone is every location's.
- A partner company cannot approve another company's employee's punch.
- Its credentials are a business's keys and the access tokens of the apps a business connected with
  OAuth ([section 13](#oauth)); there is no other.

<a id="auth"></a>
## 2. Authentication and keys

<a id="auth-enable"></a>
### 2.1 Taptime enables the API

The API works for a business only after Taptime enables it for that business (and sets its
company code). Until then — and again if Taptime disables it — every request with a valid key is
answered **403 `api_disabled`**, and the business's webhook sends nothing; the business's punches
are still recorded in its feed. A business owner cannot create a key while the API is disabled.

**An app connected with OAuth ([section 13](#oauth)) does not need this step**: its access token works
for a business whose API Taptime never enabled. When Taptime has disabled a business's API, a token is
answered **403 `api_disabled`** too ([13.9](#oauth-api)).

<a id="auth-keys"></a>
### 2.2 Keys

The business's **owner** creates keys in the Taptime panel, section **API keys**. A key looks like
`tt_live_` followed by 43 base64url characters; it is shown **once**, when it is created, and never
again. The panel lists each key by its name, its first characters and when it was last used. The
owner can revoke one key, or every key at once.

Send the key in every request (except the three documents) as

```http
Authorization: Bearer <key>
```

- A key of another shape is refused before anything else is looked up: **401 `unauthorized`**.
- An unknown key and a revoked key get the **same** 401, with
  `WWW-Authenticate: Bearer realm="taptime"`. A revocation, and Taptime's disabling of the API,
  take effect on the very next request: nothing is cached.
- Keep the key out of logs, URLs and headers other than `Authorization`.
- **Never put a key or another secret into `X-Request-Id`.** Taptime may write the `X-Request-Id`
  you send into its logs as the request's id: a value of 1 to 64 characters, each one of `A`–`Z`,
  `a`–`z`, `0`–`9`, `-`, `_` and `.`, that contains none of `tt_live_`, `tt_test_`, `tt_whsec_`, `tt_cs_`, `tt_ac_`, `tt_at_` and `tt_rt_`
  (in any case). Such a value is written as it is — a key's characters without its prefix
  included. Any other value — longer, with another character, or with one of these prefixes — is
  replaced by an id of Taptime's own: keep to the set and the length if you want to match your id
  with Taptime's support.

A business may have several keys (one per system is a good rule). Each key has its own request
budget and its own deactivation budget, and its own Idempotency-Keys — see
[section 3.3](#idempotency) and [section 3.4](#rate-limits).

<a id="auth-business"></a>
### 2.3 The business

`GET /v1/business` answers the business the key — or the OAuth token, [section 13.9](#oauth-api) — acts for: its `id` (`biz_` followed by a UUID), its
`name` and its `companyCode` — the company code Taptime sets when it enables the API, the same value
a punch carries as `company`. It takes no query parameter, and it is open while the business is
suspended.

<a id="common"></a>
## 3. The common contract

**Within version 1, answers and webhook bodies can gain fields: ignore a field you do not know.**
Removing a field, renaming one or changing what a value means is a new version. Request bodies are
the other way round: a field an endpoint does not take is refused ([3.6](#bodies)).

<a id="errors"></a>
### 3.1 Errors

Every refusal is a JSON body of exactly three fields:

<!-- error: BadRequest/limit -->
```json
{"code": "invalid_request", "message": "limit must be a whole number from 1 to 1000.", "details": {"max": 1000, "parameter": "limit"}}
```

- `code` is the machine-readable answer — one of the codes below, and nothing else.
- `message` is a sentence for a person. It never repeats a value the request sent.
- `details` is always an object, possibly empty; its keys are listed after the codes.

Each operation of the OpenAPI document lists, in `x-error-codes`, exactly the codes it can answer.

| Code | Status | Meaning |
|---|---|---|
| `invalid_request` | 400 | A parameter, a header or a body the contract refuses. |
| `body_too_large` | 400 | The request body is over 65536 bytes. |
| `unauthorized` | 401 | No key or access token, or one that is not valid (an expired or revoked token included). |
| `api_disabled` | 403 | The API is not enabled for this business. |
| `tenant_suspended` | 403 | The business is suspended and this change is not accepted. |
| `insufficient_scope` | 403 | An app connected with OAuth called a route its connection does not include (`details.scope`). A key never gets it. |
| `not_found` | 404 | No such resource (also: an unknown path, or a method the path does not take). |
| `email_unavailable` | 409 | Another active employee of the business has this e-mail address. |
| `already_activated` | 409 | The employee has activated already. |
| `week_locked` | 409 | The home location would change in a locked week; nothing was changed ([5.7](#employees-employment)). Or a unit of the location holds a lock made in Taptime ([4.1](#locations-weeks)). Or a plan write's week has begun ([9.8](#timesheets-plan-write)). |
| `idempotency_key_reused` | 422 | The Idempotency-Key was used with a different request. |
| `validation_failed` | 422 | A body field, or the path's reference, the contract refuses. |
| `timezone_mismatch` | 422 | A location's time zone must be its business's. |
| `rate_limited` | 429 | Too many requests; wait `Retry-After` seconds. |
| `deactivation_budget_exceeded` | 429 | This key deactivated its hourly budget of employees; wait `Retry-After` seconds. |
| `unavailable` | 503 | The request could not be completed on Taptime's side; retry. |

The keys of `details`:

| Key | Where |
|---|---|
| `field` | `validation_failed`, `timezone_mismatch`: the body field at fault, or `ref` for the path's reference. |
| `reason` | Why — see the next table. |
| `parameter` | The query parameter at fault (`limit`, `cursor`, `scope`, `updatedSince`, `location`). |
| `parameters` | The query parameters at fault together (`from` and `to`). |
| `allowed` | The names the endpoint accepts. |
| `header` | The header at fault (`Content-Encoding`, `Idempotency-Key`). |
| `max` | The largest `limit`. |
| `maxBytes` | The largest body. |
| `maxHours` | The longest history range, in hours. |
| `maxDays` | The longest timesheet period, in days. |
| `retryAfterSeconds` | The same as `Retry-After`. |
| `businessTimezone` | The business's own time zone (`timezone_mismatch`). |
| `scope` | The OAuth scope the route needs (`insufficient_scope`). |
| `date` | The date a plan write's refusal is about ([9.8](#timesheets-plan-write)). |
| `location` | The other unit's location reference, or `null` (`clashes_with_another_unit`). |
| `department` | The other unit's department `id`, or `null` for the location's own unit (`clashes_with_another_unit`). |

The values of `reason`:

| Reason | Code | Meaning |
|---|---|---|
| `required` | `validation_failed` | A required field is missing (or, for resend-activation, the employee has no address). |
| `type` | `validation_failed` | A field has the wrong JSON type. |
| `invalid` | `validation_failed` | A field's value is outside its rule (a length, an address, a reference's pattern). |
| `mismatch` | `validation_failed` | `externalRef` in the body is not the reference in the path. |
| `unknown_field` | `validation_failed` | The body names a field the endpoint does not take. |
| `duplicate_field` | `validation_failed` | The body names one field twice. |
| `hidden_character` | `validation_failed` | A new or changed name carries an invisible or control character. |
| `administrator_address` | `validation_failed` | The e-mail address is an administrator's of the business. |
| `malformed_json` | `invalid_request` | The body is not one JSON object. |
| `invalid_utf8` | `invalid_request` | The body is not UTF-8, or a string carries an unpaired surrogate escape. |
| `unencoded_plus` | `invalid_request` | An instant's `+` was sent unencoded (it arrives as a space). |
| `not_a_monday` | `validation_failed` | The path's `{monday}` is not a Monday. |
| `week_out_of_range` | `validation_failed` | The week is before the business's first week or after its current week. |
| `locking_not_available` | `validation_failed` | The business cannot lock weeks yet. |
| `locked_in_taptime` | `week_locked` | A unit of the location holds a lock made in Taptime; nothing was unlocked. |
| `dates_not_one_week` | `validation_failed` | A plan write's `dates` are not all in one week. |
| `start_is_end` | `validation_failed` | A shift's `start` is its `end`. |
| `unit_mismatch` | `validation_failed` | The department is not one of the location's. |
| `plan_week_begun` | `week_locked` | The week has begun, so its plan is locked; nothing was written. |
| `slices_overlap` | `validation_failed` | The shifts sent overlap each other. |
| `outside_employment` | `validation_failed` | A date is outside the employee's employment (`details.date`). |
| `leave_on_day` | `validation_failed` | The employee has leave on a date (`details.date`). |
| `clashes_with_another_unit` | `validation_failed` | A shift overlaps the employee's shift at another unit (`details.date`, `details.location`, `details.department`). |

A **503 `unavailable`** is Taptime's failure, never yours: retry it after a short, growing wait. A
write retried with the same Idempotency-Key is safe (a failed write recorded nothing). A request
that is not answered within 30 seconds is answered 503.

<a id="paging"></a>
### 3.2 Pages and `limit`

Every list is paged. `limit` is a whole number from 1 to 1000; without it a page holds up to 500.
Anything else — 0, 1001, a sign, a fraction — is **400 `invalid_request`** with
`details.parameter` `limit`; a second `limit` is a repeated parameter, answered like one
([3.7](#query)). Each list has its own cursor and its own rule for the last page;
they are described with the lists ([5.6](#employees-read), [6.4](#feed-paging),
[7](#history), [8.2](#directory-walk), [9.3](#timesheets-paging)).

<a id="idempotency"></a>
### 3.3 Idempotency-Key

Every write (`PUT`, `DELETE`, `POST`) may carry an `Idempotency-Key` header: one value of 1 to 255
visible ASCII characters (a second header, a space or a non-ASCII character is 400 with
`details.header` `Idempotency-Key`). Repeat a write with the same key within 24 hours and:

- the **same request** is answered with the first request's status, without doing the work again,
  and with the header `Idempotent-Replayed: true`. The body is the resource **as it is now** (a
  rename in between shows); if the resource no longer exists, the replay is 404 `not_found`;
- a **different request** is **422 `idempotency_key_reused`**;
- two requests with one key at the same time are answered one after the other.

"The same request" is **byte for byte**: the method, the path exactly as sent (its
percent-encoding included) and the body's bytes — a write takes no query string
([3.7](#query)). Other whitespace in the JSON makes a **different** request — 422.
Headers are **not** part of it: a different `Content-Type` or `User-Agent` with the same key is a
replay. Two spellings of one reference (`%41BC` and `ABC`) are one location, but two requests.

Idempotency-Keys are kept per integration key: two keys of one business do not share them. A write
that failed (any 4xx or 503) recorded nothing — its key can be used again.

<a id="rate-limits"></a>
### 3.4 Rate limits

| Limit | Value |
|---|---|
| Requests per client address per minute | 1200 |
| Requests per key per minute | 600 |
| Deactivations per key per hour | 20 |
| Requests per OAuth connection per minute | 600 |
| Requests per OAuth app per minute, across its connections | 6000 |

The address limit counts the requests from one address — the three documents, and every request
whose key is well formed — before the key is even looked up; the key limit counts a key's requests
from every address. Over either:
**429 `rate_limited`** with `Retry-After` (seconds; today the whole minute). No other rate-limit
header is sent. Deactivations have their own budget — see [section 5.5](#employees-deactivate). An
OAuth access token is counted on the address budget too, and given back once it is accepted; then the
connection's and the app's budgets count it — see [section 13.9](#oauth-api).

<a id="limits"></a>
### 3.5 Limits at a glance

These are the OpenAPI document's `info.x-limits`, and the service's own values.

| Key | Value | What |
|---|---|---|
| `requestsPerAddressPerMinute` | 1200 | Requests per client address per minute. |
| `requestsPerKeyPerMinute` | 600 | Requests per key per minute. |
| `requestsPerGrantPerMinute` | 600 | Requests per OAuth connection per minute. |
| `requestsPerAppPerMinute` | 6000 | Requests per OAuth app per minute, across its connections. |
| `deactivationsPerKeyPerHour` | 20 | Deactivations per key per hour. |
| `maxBodyBytes` | 65536 | The largest request body. |
| `defaultPageSize` | 500 | A page without `limit`. |
| `maxPageSize` | 1000 | The largest `limit`. |
| `idempotencyHours` | 24 | How long an Idempotency-Key is kept. |
| `requestTimeoutSeconds` | 30 | A request not answered by then is 503. |
| `feedWindowPositions` | 10000 | The feed positions one page reads at most. |
| `historyMaxHours` | 745 | The longest history range (31 days and one hour). |
| `timesheetMaxDays` | 31 | The longest timesheet period, in days. |
| `directoryOverlapMinutes` | 10 | How far before `updatedSince` the directory reads. |
| `webhookTimeoutSeconds` | 10 | How long a webhook try waits for an answer. |
| `webhookAttempts` | 6 | Tries of one webhook delivery. |
| `webhookTestMessagesPerHour` | 10 | Test messages and "send again now" per business per hour. |
| `invitesPerBusinessPerHour` | 50 | Activation e-mails a business sends per hour. |
| `invitesPerBusinessPerDay` | 300 | Activation e-mails a business sends per day. |
| `invitesPerEmployeePerHour` | 3 | Activation e-mails one employee is sent per hour. |
| `invitationQueueHours` | 72 | How long a queued activation e-mail waits at most. |
| `invitationSendAttempts` | 5 | Tries of one activation e-mail. |

<a id="bodies"></a>
### 3.6 Request bodies

- At most **65536 bytes**: a larger body is **400 `body_too_large`** (`details.maxBytes`). A body
  that is compressed or otherwise encoded (`Content-Encoding` other than `identity`) is 400.
- One **JSON object**, in **UTF-8**: anything else is 400 `invalid_request` (`reason`
  `malformed_json`; `invalid_utf8` for a body that is not UTF-8 or a string with an unpaired
  surrogate escape such as `\ud800`).
- Exactly the documented fields, **each at most once**, spelled exactly (`Name` is not `name`):
  any other field is **422 `validation_failed`** with `reason` `unknown_field` and the accepted
  names in `details.allowed`; a field named twice is 422 `duplicate_field` — the last value does
  not win.
- Send `Content-Type: application/json`.

<a id="query"></a>
### 3.7 Query parameters

Every `GET` takes exactly its documented parameters, each at most once, spelled exactly: any other
parameter (`Scope`, `curser`), a repeated one and a query string that does not parse (`%zz`, a `;`
between parameters) are **400 `invalid_request`**, with the accepted names in `details.allowed`.
A misspelt parameter is never ignored. `GET /v1/employees/{ref}` and the three documents take no
parameter at all: any is 400, with `details.allowed` empty. A write (`PUT`, `DELETE`, `POST`) takes
**no query string at all**: anything after the `?` — a parameter, one that does not parse, an empty
`&` — is **400 `invalid_request`** with `details.allowed` empty, and nothing is written. There is no
`dryRun` or the like: a `PUT` sent with `?dryRun=1` is refused, not carried out. A refused write
spends no Idempotency-Key ([3.3](#idempotency)): send the same key again without the query.

Instants in a query string (`from`, `to`, `updatedSince`) are RFC 3339 —
`YYYY-MM-DDThh:mm:ss`, an optional `.fraction` after a dot, then `Z` or an offset `±hh:mm` — with
upper-case `T` and `Z` and at most microsecond precision (a finer instant is refused, not rounded).
**Encode the `+` of an offset as `%2B`**: unencoded it arrives as a space, and the answer is 400
with `reason` `unencoded_plus`. The timesheet's `from` and `to` are not instants but calendar
dates, `YYYY-MM-DD` ([9.1](#timesheets-period)).

<a id="identifiers"></a>
### 3.8 Identifiers, references and times

- Taptime's identifiers: `emp_` (employee), `loc_` (location), `dep_` (department), `pch_` (punch),
  `shf_` (a version of a planned shift, [9.6](#timesheets-shifts)), `lve_` (an approved leave record,
  [9.7](#timesheets-leave)) and `dlv_` (webhook delivery) followed by a UUID; `tag_` followed by the plaque's 14 hexadecimal characters. Keep them as opaque strings.
- **Your references** (`externalRef`, the `{ref}` of a path) are 1 to 64 characters of `A-Z`,
  `a-z`, `0-9`, `.`, `_`, `~` and `-`, starting with a letter or a digit. In a path a reference may
  be percent-encoded: it is decoded **once** and must then match (`%41BC` is `ABC`; an encoded
  `/`, a control character or a double encoding such as `%2541` is 422 with `field` `ref`).
- Every instant the API answers is RFC 3339 in **UTC**. A business's time zone matters for its
  reports and for the days of its timesheet ([9.1](#timesheets-period)), never for an instant.
- A field that has no value is `null`, never absent.

<a id="headers"></a>
### 3.9 Response headers

Every `/v1` answer carries `Cache-Control: no-store`, `X-Content-Type-Options: nosniff` and
`Referrer-Policy: no-referrer` — except the two guides, which may be kept and revalidated
(`Cache-Control: no-cache`, an `ETag`, 304 on a matching `If-None-Match`). A 429 carries
`Retry-After`, a 401 `WWW-Authenticate`, a replayed write `Idempotent-Replayed: true`.

<a id="locations"></a>
## 4. Locations

`PUT /v1/locations/{ref}` creates or updates one of the business's locations under your reference.

| Field | Type | |
|---|---|---|
| `name` | string, required | 1 to 80 characters once surrounding spaces are removed. |
| `active` | boolean, required | A label only — see below. |
| `timezone` | string, optional | When sent, it must be the business's time zone. |
| `externalRef` | string, optional | When sent, it must be the reference in the path. |

- An unknown reference **creates** the location: **201**. A known one is renamed or relabelled:
  **200**. A request that matches the location as it is changes nothing: 200, and nothing is
  written.
- A `PUT` sends the whole location: `name` and `active` every time. Its two optional fields hold
  nothing of their own — `timezone` is the business's, `externalRef` the path's — so leaving them
  out changes nothing.
- A location is **never matched by its name**. A location that already exists in Taptime (set up
  in the panel) is reached through the API only after its owner fills in its **External ref** in
  the Taptime panel; until then the same reference would create a second location.
- **`timezone`**: a location has no time zone of its own. A `timezone` that is not the business's
  is **422 `timezone_mismatch`**, and `details.businessTimezone` names the business's.
- **`active` is a label.** It is stored and answered; it changes nothing about how taps at the
  location are judged — an inactive location's taps are judged like an active one's.
- **Taps at a location the API created wait for approval.** The proof that a tap happened at a
  location — its network address ranges and its coordinate — is set in the Taptime panel only, never
  through the API. Until it is, every tap there is recorded and **waits for a manager's
  approval**, and it reaches the feed only if it is approved ([section 6.1](#feed-what)).
- **Names.** Emoji, flags and every script's letters are accepted. A soft hyphen, the direction
  marks U+200E, U+200F and U+061C and a byte-order mark at either end are silently removed. A **new
  or changed** name cannot carry a control character, a line or paragraph separator, a direction
  override or isolate (U+202A–U+202E, U+2066–U+2069), a zero-width space (U+200B), a word joiner
  (U+2060) or an inner U+FEFF, nor a joiner (U+200C, U+200D) that is not between two visible
  characters or a tag character outside a flag: 422 `validation_failed`, `reason`
  `hidden_character` (a length refusal is `invalid`). A name already on file is accepted as it is.
- While the business is suspended this endpoint is 403 `tenant_suspended`
  ([section 11](#suspension)).

In the story, KF puts its location:

```sh
curl -sS -X PUT "$TAPTIME_API/v1/locations/KF-VLT" \
  -H "Authorization: Bearer $TAPTIME_KEY" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: loc-KF-VLT-v1" \
  --data-binary '{"name":"Valletta","active":true,"timezone":"Europe/Malta"}'
```

<!-- example: putLocation 201 -->
```json
{
  "id": "loc_30258476-2ce5-4a5d-a7dd-36651c3019dd",
  "externalRef": "KF-VLT",
  "name": "Valletta",
  "timezone": "Europe/Malta",
  "active": true,
  "createdAt": "2026-10-16T09:13:12.861739Z"
}
```

KM puts its department `DEP-1` ("Production") the same way: a KM department is a location.

<a id="locations-weeks"></a>
### 4.1 Locking a week

`PUT /v1/locations/{ref}/weeks/{monday}` with the body `{"locked": true}` locks one week of a location, and
`{"locked": false}` unlocks it. Its scope is `weeks:write`.

- It opens only for a business with a connected system; elsewhere it is **404 `not_found`**, the
  unknown-route answer.
- `{monday}` is the week's Monday, `YYYY-MM-DD`; any other day is 422 `validation_failed` with `reason`
  `not_a_monday`. The week must be from the week the business was created in to its current week, in its time zone:
  otherwise `week_out_of_range`.
- **A lock covers every department of the location**, the location's own unit included. Locking a week freezes its
  hours and closes it to corrections and approvals in Taptime. A unit already locked is left as it is.
- **Clock-ins and clock-outs that arrive after the lock are recorded** and go to a manager for review; such a record
  waits for a decision until the week is unlocked.
- **Unlocking reopens the week, even after payroll — but only your own locks.** While a unit of the location holds a
  lock made in Taptime nothing is unlocked: **409 `week_locked`**, `reason` `locked_in_taptime`.
- A week already in the asked state writes nothing and is 200. The answer is the location's units — `department`
  `null` for the location's own unit — each with `locked` and `source` (`api`, `panel` or `null`), and `state`:
  `locked`, `unlocked` or `partial`.
- While the business cannot lock weeks yet the answer is 422 `validation_failed`, `reason` `locking_not_available`.
  While the business is suspended this endpoint is 403 `tenant_suspended` ([section 11](#suspension)).

<a id="employees"></a>
## 5. Employees and activation

<a id="employees-put"></a>
### 5.1 Creating and updating an employee

`PUT /v1/employees/{ref}` creates, updates or deactivates one employee under your reference.

| Field | Type | |
|---|---|---|
| `firstName` | string, required | |
| `lastName` | string, required | Together with `firstName` at most 120 characters; spaces are collapsed. |
| `email` | string or `null`, required | The activation e-mail's address; `null` for none. The key must be present. |
| `active` | boolean, required | `false` deactivates ([5.5](#employees-deactivate)). |
| `employeeCode` | string or `null`, optional | 1 to 64 characters. Left out, it becomes `null`. |
| `externalRef` | string, optional | When sent, it must be the reference in the path. |

- **An unknown reference first binds** an employee the business already has in Taptime: an
  employee who is not deactivated, has no reference and has the e-mail address sent (compared
  without regard to case; in this business only, never in a partner company). The binding answers **200**. If the
  stored address differs only in case, the binding is followed by an address change.
- Otherwise the reference **creates** a new employee: **201**, and when `email` is an address an
  activation e-mail is **queued** ([5.2](#employees-activation)).
- A known reference is updated: **200**. A request that matches the employee as they are changes
  nothing: 200.
- **A `PUT` replaces, it does not patch**: a left-out `employeeCode` becomes `null`. An employee
  whose `employeeCode` is `77`, put without `employeeCode`, is answered with `employeeCode: null` —
  and their next punches and a partner company's directory carry `null` too. Send every field you
  hold, every time. (`externalRef`, the other optional field, holds nothing of its own: left out,
  it is the reference in the path.) The employment sub-resource replaces too, with two named
  exceptions ([5.7](#employees-employment)).
- **The address**: one plain ASCII address (no display name, no spaces, at most 254 characters).
  An address of an administrator of the business is **422** (`reason` `administrator_address`). An
  address another **active** employee of the business holds is **409 `email_unavailable`**: nothing
  is created, changed or sent. A deactivated employee's address is free again.
- **Changing the address**: every activation link sent to the old address stops working, in the
  same change. An employee who has not activated is sent a new activation e-mail; **an activated
  employee is not sent one**.
- **Re-hiring**: `active: true` on a reference whose employee is deactivated creates a **new
  employee** — a new `id` under the same `externalRef`; the earlier employee and their history stay
  as they were. Key your records by `id`.
- **Names** follow the location name rule ([section 4](#locations)), and a tab or a line break
  inside a name is `hidden_character` too.
- **What these answers tell**: 409 `email_unavailable`, 422 `administrator_address` and a binding
  by address tell the key's holder whose an address is **inside its own business** — the key that
  writes the business's employees. They tell nothing about any other business.

```sh
curl -sS -X PUT "$TAPTIME_API/v1/employees/E-1042" \
  -H "Authorization: Bearer $TAPTIME_KEY" \
  -H "Content-Type: application/json" \
  --data-binary '{"firstName":"Jane","lastName":"Example","email":"jane.example@example.com","active":true,"employeeCode":"1042"}'
```

<!-- example: putEmployee 201 -->
```json
{
  "id": "emp_8973fbc8-5e76-48e2-a80b-67d5b10baa91",
  "externalRef": "E-1042",
  "employeeCode": "1042",
  "firstName": "Jane",
  "lastName": "Example",
  "fullName": "Jane Example",
  "active": true,
  "activated": false,
  "activatedAt": null,
  "hasEmail": true,
  "activationEmail": {"status": "queued", "at": "2026-10-16T09:13:12.905861Z"},
  "createdAt": "2026-10-16T09:13:12.891784Z",
  "updatedAt": "2026-10-16T09:13:12.902916Z"
}
```

No answer of the API carries an e-mail address: `hasEmail` says whether there is one.

<a id="employees-activation"></a>
### 5.2 Activation

A new employee with an address gets an **activation e-mail automatically**. The e-mail is sent
from a queue: the request is never refused or slowed by Taptime's sending limits — the e-mail is
delayed instead — and the link in it is created when the e-mail is sent.

The employee opens the link on their phone and then **touches a plaque of their own company**
(never a partner company's), **with NFC** — a QR code cannot activate. That first touch completes
the activation and **is not a punch**: the employee's first punch is their next touch.

<a id="employees-email-state"></a>
### 5.3 The activation e-mail's state

`activationEmail.status` is one of four values, with `activationEmail.at` its time:

| Status | Meaning |
|---|---|
| `queued` | The e-mail waits to be sent — also while a failed send is being retried. |
| `sent` | An e-mail was delivered and its link still works. |
| `undelivered` | The last attempt did not reach the employee and nothing is queued: send `resend-activation`. |
| `none` | None of those — never asked, or the link was used, expired or replaced. |

A queued e-mail waits **at most 72 hours** — behind a sending limit, or while Taptime has disabled
the API for the business (the queue stops while the API is disabled and goes on when it is enabled
again; the 72 hours run either way). A real send failure is tried **5 times**. When either runs
out, the status is `undelivered`; the answer does not say which, because the remedy is the same:
`resend-activation`.

A business sends at most **50 activation e-mails an hour and 300 a day**, and one employee is sent
at most 3 an hour. A first synchronisation that creates more than about 900 employees at once
therefore cannot send every e-mail within 72 hours: the rest become `undelivered`. Spread a large
first synchronisation over several days, or send `resend-activation` for the employees that end
`undelivered`.

<a id="employees-resend"></a>
### 5.4 `resend-activation`

`POST /v1/employees/{ref}/resend-activation` asks for the activation e-mail to be sent again.

- It always answers **202** with the employee — also when it changes nothing: while an e-mail is
  queued, or one was sent in the last hour and its link still works, the request has no effect. It
  never cancels a link when it is asked; the new link, when one is sent, replaces the older ones.
- An employee who has activated is **409 `already_activated`**: a new phone is set up in the
  Taptime panel.
- An employee without an address is 422 (`field` `email`, `reason` `required`).
- It is accepted while the business is suspended.

<a id="employees-deactivate"></a>
### 5.5 Deactivation

`DELETE /v1/employees/{ref}`, or `PUT` with `active: false`, deactivates the employee: their taps
are refused from then on, and their history stays.

- **The deactivation budget**: one key may deactivate **20 employees an hour**. Past that, the
  answer is **429 `deactivation_budget_exceeded`** with `Retry-After` — the seconds until the oldest
  of the hour's deactivations leaves the window — and the business's owner sees an alert in the
  panel. This code is not `rate_limited`, so your system can tell a budget from a request limit.
- An employee already deactivated is answered as they are: 200, nothing spent — except while the
  business is suspended.
- A reference the business never held is **404 `not_found`** — but for a `DELETE` while the
  business is suspended (below).
- While the business is suspended, every `DELETE` is 403 `tenant_suspended` — also for an employee
  already deactivated and for a reference the business never held — and so is every `PUT` with
  `active: false` that lands on an existing employee, one already deactivated included. A `PUT` with
  `active: false` on a reference the business never held lands on no employee: it stays 404
  ([section 11](#suspension)).

<!-- example: deleteEmployee 200 -->
```json
{
  "id": "emp_32a024b8-e86f-4110-a4da-c05ee0acd9b7",
  "externalRef": "E-1043",
  "employeeCode": null,
  "firstName": "Sam",
  "lastName": "Placeholder",
  "fullName": "Sam Placeholder",
  "active": false,
  "activated": false,
  "activatedAt": null,
  "hasEmail": false,
  "activationEmail": {"status": "none", "at": null},
  "createdAt": "2026-10-16T09:13:12.918861Z",
  "updatedAt": "2026-10-16T09:13:12.95631Z"
}
```

<a id="employees-read"></a>
### 5.6 Reading employees

- `GET /v1/employees` pages through **every** employee of the business — active and deactivated,
  and also those created in the Taptime panel and not bound to a reference yet (`externalRef`
  `null`; their `firstName` and `lastName` are `null` and `fullName` is their name). It takes only
  `limit` and `cursor`. A full page (`limit` employees) carries `nextCursor`; pass it as `cursor`.
  A shorter page is the last, and its `nextCursor` is `null`.
- `GET /v1/employees/{ref}` answers the active employee under the reference or, when none is
  active, the most recently deactivated one; 404 when the business never held the reference.

<a id="employees-employment"></a>
### 5.7 Employment: home location, contract and pay type

`PUT /v1/employees/{ref}/employment` sets, and `GET /v1/employees/{ref}/employment` reads, one
employee's home location, employment details and pay type. Both open only for a business connected
to its RMS; for any other business a request that passes the credential and scope checks gets
**404 `not_found`** with the unknown-route message, and a token without the path's scope gets
**403 `insufficient_scope`** first. They have scopes of their own, `employment:write` and `employment:read`
([13.2](#oauth-scopes)).
`employees:write` does not open them.

| Field | Type | |
|---|---|---|
| `locationRef` | string, optional | The home location's reference ([section 4](#locations)). Left out, the home location is kept. |
| `employmentType` | `full_time`, `part_time`, `probation` or `null` | Left out, `null`. |
| `registrationStatus` | `registered`, `unregistered` or `null` | Left out, `null`. An employee on probation has none. |
| `contractHours` | decimal string or `null` | Weekly hours, `"0"` to `"9999.99"`, at most two decimals. Left out, `"0"`. |
| `standardHoursPerDay` | decimal string or `null` | Above `"0"`, at most `"24"`. Left out, `"8"`. |
| `payType` | `hourly`, `daily` or `monthly` | Sent with `payTypeFrom`. Left out, the pay type is kept. |
| `payTypeFrom` | date | The day `payType` counts from, `YYYY-MM-DD`. |
| `hireDate` | date or `null` | `YYYY-MM-DD`. Left out, `null`. |

- **A `PUT` replaces, with two named exceptions**: a left-out `locationRef` keeps the home location
  and a left-out `payType` keeps the pay type; every other field left out is cleared. An explicit
  `null` for `locationRef` or `payType` is **422** (`reason` `type`); `payType` without
  `payTypeFrom`, or `payTypeFrom` without `payType`, is 422 (`reason` `required`).
- Hours are **strings**: `"37.5"`, never `37.5` — a JSON number is 422.
- **A new `locationRef` moves the employee now** and clears their department (the business chooses
  one in the Taptime panel). Their home unit counts **from next Monday** — or, for an employee with
  no home unit yet, from their hire week's Monday (this week's without `hireDate`), after the latest
  week the business has locked. A change that would count in a locked week is **409 `week_locked`**
  and changes nothing. `unitFrom` in the answer is the Monday the newest home unit counts from.
- A `locationRef` the business does not hold — another business's included — is **404
  `not_found`** (*"This business has no location with that reference."*); nothing is changed.
- A `payTypeFrom` on which a period starts changes that period in place; a period covering it ends
  the day before. The same type from the same day changes nothing. `payType` and `payTypeFrom` in
  the answer are the newest period's.
- `terminationDate` is **read-only** — the last working day of an archived employee. In a `PUT` body
  it is 422 (`reason` `unknown_field`). A `PUT` for an archived employee is 422 (`field` `ref`);
  `GET` reads them.
- The same body again changes nothing: **200**. While the business is suspended a `PUT` is **403
  `tenant_suspended`**.

<a id="feed"></a>
## 6. The punch feed

`GET /v1/punches?scope=…` reads the business's punches in the order its feed received them, and
never loses one.

<a id="feed-what"></a>
### 6.1 What is a punch

A punch is a tap Taptime **counts**:

- a tap judged `ok`, by NFC (`nfc`) or by QR code (`qr`) — it enters the feed when it is recorded;
- a tap judged `flag` (recorded, waiting for a manager's approval) **once a manager of the
  employer approves it** — it enters the feed at the approval, once. A rejected flag never enters.

Nothing else is a punch, and nothing else is in the feed:

- the **activation touch** ([5.2](#employees-activation));
- a **manual record** a manager enters in the Taptime panel — read manual records with
  `GET /v1/manual-records` ([9.5](#timesheets-manual));
- a **refused** tap (for example a deactivated employee's, or a touch of a **lost or retired
  plaque**, the business's own or a partner company's) and a **practice** tap;
- a **repeat** of the same person within **60 seconds** — in the instants the phones declared
  **or** on Taptime's own clock, whichever is closer: it is ignored — per person, not per plaque,
  and across the two companies' plaques too. Should a client keep taps in an offline queue and send
  two back to back, the two are close on Taptime's clock, so the second is ignored even when the
  instants they declare are further apart.

**Time.** `punchTime` is the instant **of the tap**: the instant the employee's phone declared,
when it declared one, and otherwise Taptime's own instant of the tap. Taptime's tap page declares
none today, so today every `punchTime` is Taptime's instant. `recordedAt` is the instant the punch
entered the feed (for an approved flag, the approval's). A client that declares an instant —
should one, for example, keep a tap made offline in a queue and send it later with the instant it
was made (no Taptime client does today: the tap page keeps no queue) — is judged by it: up to
**120 seconds** late (by default; the business can change this) the tap is judged like a live one;
later than that it needs a manager's approval; more than **72 hours** in the past, or in the
future, it is refused. A tap sent at once
declares no instant: its `punchTime` is Taptime's own instant of the tap, milliseconds from its
`recordedAt` — as in the story, whose taps are live.

<a id="feed-scopes"></a>
### 6.2 Scopes

`scope` is **required**: one of

- `employer` — the punches of **this business's own employees**, at its own plaques and at a
  partner company's (there `location` names the partner's location, `location.company` the
  partner's code);
- `location` — every punch **at this business's plaques**, a partner company's employees' included
  (there `employee` names the partner's employee, `employee.company` the partner's code).

A punch of a business's own employee at its own plaque is in both scopes. A punch of a group
employee at a partner company's plaque is in the employer's `employer` scope and in the partner's
`location` scope — **the same `id` in both**. The partner is told who and where: the employee's
`id`, `externalRef`, `employeeCode` and `company`, the location's `id`, `externalRef`, `name` and
`company`, and `tagId` — never an e-mail address, a coordinate, a network address, a note or why a
decision was made. Like every punch, it carries the `direction` and its `directionSource`: the
employer's record, the same in both companies' feeds.

The decision on such a punch is the **employer's**: its rules judge it, and a rule the partner set
for its own location does not apply to the employer's employee there — with one exception Taptime
sets and no business can change: a QR punch at a partner company's location counts only when it
comes **from that location's own network**; otherwise it waits for the employer's approval.

When the two companies leave the group (Taptime ends the membership), punches across them stop: an
NFC touch whose plaque counter was advanced before the end is still recorded; a later NFC touch is
refused without a record (and without advancing the counter); a QR punch and a manual record
across them are refused from the end on.

<a id="feed-punch"></a>
### 6.3 The punch

| Field | |
|---|---|
| `id` | `pch_…` — the punch, the same in both scopes and both companies' feeds. |
| `version` | `1`; `2` for a punch the employer voided, only when Taptime has turned on corrections in the feed for the business. |
| `status` | `valid`; `voided` on a punch's version `2`: the employer voided it. Without corrections turned on, `voided` is never produced. |
| `punchTime` | The instant of the tap (UTC): the one the phone declared, or Taptime's own when it declared none — today always Taptime's ([6.1](#feed-what)). |
| `recordedAt` | The instant the punch entered the feed (UTC); for an approved flag, the approval's. |
| `channel` | `nfc` or `qr`. |
| `direction` | `in` or `out`, as recorded at the **employer**: the direction Taptime computed at the tap, or the other one (`directionSource`). |
| `directionSource` | Whose `direction` it is: `auto` (the direction Taptime computed at the tap) or `employee` (the employee's, not the one Taptime computed — see below); `null` for a punch the feed recorded before it carried this field. |
| `employee` | `id`, `externalRef`, `employeeCode`, `company` — as they were at the punch. |
| `location` | `id`, `externalRef`, `name`, `company` — as they were at the punch. |
| `tagId` | `tag_…`, the plaque touched — also for a QR punch. |

- The `employee` and `location` fields are the values **at the punch**: a later rename or a new
  reference does not change a punch already in the feed.
- An employee not bound to a reference yet punches with `employee.externalRef: null`; your system
  can match them later by `id` (the directory and `GET /v1/employees` answer it).
- `location` is always an object. Its `id`, `externalRef` and `name` are `null` for a plaque not
  mounted at a location (`company` still names the plaque's company); all four are `null` for a
  punch at a partner's location that was approved after the two companies' group membership ended.
- `direction` is the direction recorded at the employer. Taptime works it out from the employee's
  last open entry at the employer, not from the calendar day (a 02:00 exit of an 18:00 shift is an
  `out`). For a punch with `directionSource: auto` your system does not have to work it out; a
  punch with `directionSource: employee` is the exception (below).
- `directionSource: employee` means the recorded `direction` is not the one Taptime computed at the
  tap. Most often the employee chose the other one on the tap page, which shows the direction
  Taptime predicts ("Not right?"); the page's main button can give it too when the page was opened
  before the employer's business day began and pressed after. `directionSource: auto` means the
  recorded direction is the one Taptime computed. A punch recorded before the feed carried the
  field has `directionSource: null`. The field was added to version 1: a client that does not read
  it reads every other field as before ([3](#common)).
- **Do not pair a punch with `directionSource: employee` with the punch before it.** When such an
  `out` is recorded, it has nothing to close: either the employee has no open clock-in of that business
  day, and Taptime lists the `out` for the manager as "Check-in missing", or the clock-in before it
  is more than 18 hours old and stays open. Either way Taptime counts no time for it. A record
  written later can change that — most often a manual clock-in a manager enters before the `out`,
  after which Taptime counts the time — and a manual record is not in the feed ([6.1](#feed-what)).
  Such an `in` leaves the previous clock-in without a clock-out, and Taptime counts no time for that
  one either. For hours, Taptime's report is the record — read it with `GET /v1/timesheets`
  ([9](#timesheets)). For example, with the employer's business
  day starting at 05:00: an `in` yesterday at 15:00, then today at 07:00 "Not right? Clock out".
  Taptime counts 0 hours and lists the 07:00 `out` as "Check-in missing"; a system that pairs the
  two pays 16 hours.
- An employee created through the API has no home location in Taptime, so Taptime's own reports do
  not mark their punches as "at another location".
- A `voided` item is the same punch again: the same `id`, `version` `2`, and the fields of its
  version `1` as they were; `recordedAt` is when it was voided. Take the punch out of your counts.
  It has its own place in the feed, after the punch, so a cursor already past the punch still reads
  it, and the webhook delivers it like a punch. A punch is voided at most once. Taptime turns
  corrections on for a business only after its integrator confirms that their system reads
  `version` `2` and `voided`; a void made before they were turned on, or while they were off, never
  comes.

<a id="feed-paging"></a>
### 6.4 Reading the feed

```text
cursor = load(scope)
repeat:
    page = GET /v1/punches?scope=<scope>&limit=1000[&cursor=<cursor>]
    for punch in page.data:
        upsert(punch.id, punch.version, punch)
    cursor = page.nextCursor
    save(scope, cursor)
    if page.hasMore is false:
        wait, then poll again with the same cursor
```

- Start without `cursor` (the beginning of the feed). Each page's `nextCursor` is the cursor of the
  next request. **`nextCursor` is always present** — on an empty page too, where it is the position
  you have caught up to — and it **never goes back**.
- A page can hold **fewer punches than `limit`, even none, while `hasMore` is `true`**: a page reads
  at most 10000 positions of the feed, and a scope can be sparse. Read on while `hasMore` is true.
  `hasMore: false` means you have every punch the feed held when the page was read; poll again
  later with the same `nextCursor`.
- **Keep one cursor per scope.** A cursor (`cur_…`) is a position in the business's feed, which the
  two scopes share; a cursor carried to the other scope — or to another business — is **not
  refused** when it is inside that feed's range, and the punches before it are **skipped
  silently**. Never carry one.
- A cursor past the end of the feed is **400**. For a cursor the server handed out, that happens
  only if Taptime's data was restored from a backup without its counters being moved on: stop and
  tell Taptime — do not wait silently.
- Deduplicate by `id` + `version`: the feed answers each version of a punch once per scope, but a
  webhook can deliver it again ([section 10.7](#webhook-duplicates)).

In the story, KF reads its `location` scope: Joe, an employee of KM, touched in at Valletta, and so
did Jane (KF).

<!-- example: listPunches 200 feed -->
```json
{
  "data": [
    {
      "id": "pch_00d216d4-3012-4d76-9c35-8f24028b432a",
      "version": 1,
      "status": "valid",
      "punchTime": "2026-10-16T09:13:13.008183Z",
      "recordedAt": "2026-10-16T09:13:13.051707Z",
      "channel": "nfc",
      "direction": "in",
      "directionSource": "auto",
      "employee": {"id": "emp_42f028c7-242a-4903-89df-8fde6176926b", "externalRef": "M-2001", "employeeCode": "2001", "company": "KM"},
      "location": {"id": "loc_30258476-2ce5-4a5d-a7dd-36651c3019dd", "externalRef": "KF-VLT", "name": "Valletta", "company": "KF"},
      "tagId": "tag_0DD4F2FE3B9A6A"
    },
    {
      "id": "pch_04ce3ad0-fb32-477d-9d5d-7c0e9b079b41",
      "version": 1,
      "status": "valid",
      "punchTime": "2026-10-16T09:13:13.083662Z",
      "recordedAt": "2026-10-16T09:13:13.116875Z",
      "channel": "nfc",
      "direction": "in",
      "directionSource": "auto",
      "employee": {"id": "emp_8973fbc8-5e76-48e2-a80b-67d5b10baa91", "externalRef": "E-1042", "employeeCode": "1042", "company": "KF"},
      "location": {"id": "loc_30258476-2ce5-4a5d-a7dd-36651c3019dd", "externalRef": "KF-VLT", "name": "Valletta", "company": "KF"},
      "tagId": "tag_0DD4F2FE3B9A6A"
    }
  ],
  "nextCursor": "cur_2",
  "hasMore": false
}
```

<a id="feed-working-time"></a>
### 6.5 Working time and `scope=location`

> **Caution — do not compute a partner company's employee's working time from `scope=location`.**
> A partner company's employee's punches at your locations do not include the events in between —
> their punches at their employer's own plaques. Pairing in and out from this scope alone can count
> working time **too long**. This holds **with `direction` too**: every punch's direction is right,
> but what is missing are the events in between — the pair of an `in` at your location may never
> appear at your location, or may be an `out` at another location. For a group employee's working
> time, the employer company's data — its `employer` scope — is the record.

In the story, Joe (KM) starts a shift at KF's Valletta and ends it at KM's Production plaque, a
little over a minute later (the story runs in real time, and a repeat within 60 seconds would be no
punch — [6.1](#feed-what)). KF's
`location` scope receives only his `in` (above). The `out` is a punch at a KM location: it is in
KM's `employer` and `location` scopes. KM reads its `employer` scope as a history range and sees
both:

<!-- example: listPunches 200 history -->
```json
{
  "data": [
    {
      "id": "pch_00d216d4-3012-4d76-9c35-8f24028b432a",
      "version": 1,
      "status": "valid",
      "punchTime": "2026-10-16T09:13:13.008183Z",
      "recordedAt": "2026-10-16T09:13:13.051707Z",
      "channel": "nfc",
      "direction": "in",
      "directionSource": "auto",
      "employee": {"id": "emp_42f028c7-242a-4903-89df-8fde6176926b", "externalRef": "M-2001", "employeeCode": "2001", "company": "KM"},
      "location": {"id": "loc_30258476-2ce5-4a5d-a7dd-36651c3019dd", "externalRef": "KF-VLT", "name": "Valletta", "company": "KF"},
      "tagId": "tag_0DD4F2FE3B9A6A"
    },
    {
      "id": "pch_f01406af-dfcc-4fc0-bc4e-c3d982645fe8",
      "version": 1,
      "status": "valid",
      "punchTime": "2026-10-16T09:14:14.253191Z",
      "recordedAt": "2026-10-16T09:14:14.261497Z",
      "channel": "nfc",
      "direction": "out",
      "directionSource": "auto",
      "employee": {"id": "emp_42f028c7-242a-4903-89df-8fde6176926b", "externalRef": "M-2001", "employeeCode": "2001", "company": "KM"},
      "location": {"id": "loc_4b6d2cc5-44e7-42c0-9830-abd1b8e370bb", "externalRef": "DEP-1", "name": "Production", "company": "KM"},
      "tagId": "tag_DF83F315A119DF"
    }
  ],
  "nextCursor": "hst_2_1792142054253191_2_4b83bfee122c0b1d",
  "hasMore": false
}
```

The Taptime panel of the location's company (KF) lists a group employee's touches at its plaques
but does not compute their working time either: working time is the employer's, and the
employer's timesheet counts it ([9](#timesheets)).

<a id="history"></a>
## 7. The history query

`GET /v1/punches?scope=…&from=…&to=…` answers the scope's punches whose `punchTime` is in
[`from`, `to`).

- `from` and `to` go **together** (one without the other is 400); `from` must be before `to`, and
  they may be at most **31 days and one hour** apart — a calendar month in any time zone, a
  daylight-saving change included. Anything else is 400 (`details.maxHours` 745).
- They are RFC 3339 instants as in [section 3.7](#query) — encode the `+` of an offset as `%2B`.
- Punches come in `punchTime` order; equal instants in feed order.
- Paging is the feed's: `nextCursor`, `hasMore`, possibly empty pages while `hasMore` is true. A
  history cursor (`hst_…`) is bound to the business, the `scope`, the `from` and the `to` it was
  issued for: with any other it is 400 — the cross-scope trap of the feed cursor does not exist
  here. A feed cursor (`cur_…`) with `from`/`to`, or a history cursor without them, is 400.
- **A history read is a snapshot.** Its first page fixes the feed position it stands at; its pages
  answer the punches the feed held then. A punch that enters the feed **later with an earlier
  `punchTime`** — a flag approved days after the tap, a tap a client declared late — is **not** in that
  read, even inside its range, and asking the same range again later can answer **more**. To
  receive every punch for certain, read the **feed** ([section 6](#feed)); use the history query to
  look back.

<a id="directory"></a>
## 8. The directory

`GET /v1/directory` answers the employees the business may know of: **its own** and, when it
belongs to a group, **the partner companies'**. A business in no group reads its own only.

<a id="directory-entry"></a>
### 8.1 The entry

Each entry carries `id`, `company`, `externalRef`, `employeeCode`, `firstName`, `lastName`,
`fullName`, `active` (`false`: deactivated) and `updatedAt` — **no e-mail address**. An employee
created in the Taptime panel and not named by an integration has `firstName` and `lastName` `null`;
`fullName` is always present.

<!-- example: listDirectory 200 -->
```json
{
  "data": [
    {"id": "emp_32a024b8-e86f-4110-a4da-c05ee0acd9b7", "company": "KF", "externalRef": "E-1043", "employeeCode": null, "firstName": "Sam", "lastName": "Placeholder", "fullName": "Sam Placeholder", "active": false, "updatedAt": "2026-10-16T09:13:12.95631Z"},
    {"id": "emp_8973fbc8-5e76-48e2-a80b-67d5b10baa91", "company": "KF", "externalRef": "E-1042", "employeeCode": "1042", "firstName": "Jane", "lastName": "Example", "fullName": "Jane Example", "active": true, "updatedAt": "2026-10-16T09:13:13.00516Z"},
    {"id": "emp_42f028c7-242a-4903-89df-8fde6176926b", "company": "KM", "externalRef": "M-2001", "employeeCode": "2001", "firstName": "Joe", "lastName": "Sample", "fullName": "Joe Sample", "active": true, "updatedAt": "2026-10-16T09:13:13.006277Z"}
  ],
  "nextCursor": null,
  "hasMore": false,
  "asOf": "2026-10-16T09:14:14.298977Z"
}
```

<a id="directory-walk"></a>
### 8.2 Walks, `updatedSince` and `asOf`

- The directory is **paged** (`limit` up to 1000). Entries come in (`updatedAt`, `id`) order.
- A **walk** is the pages from a request without `cursor` to the page whose `hasMore` is `false`.
  Ask for the next page with `cursor=nextCursor` and **the same `updatedSince`** (or none): another
  `updatedSince`, or a cursor of another business, is 400. `nextCursor` is set only while `hasMore`
  is `true`, and `null` at the end.
- Every page of a walk carries the walk's **`asOf`** (the instant its first page was read). When a
  walk ends, start the next one with **`updatedSince=asOf`**. The server reads from **10 minutes
  before** `updatedSince`, so a change committed late is not missed.
- **Expect entries you already have** — within a walk too (an employee changed while you read moves
  to the end of the order): overwrite by `id`. A change is in a later walk unless the write that
  made it stayed open more than 10 minutes.
- **Key by `id`**: a re-hired person's deactivated entry and new active one can share an
  `externalRef`.

<a id="directory-full"></a>
### 8.3 Read the whole directory periodically

Two changes reach **no** incremental read, because they change no employee:

- a company **joining or leaving the group**: an incremental read neither brings the new partner's
  employees nor says the leaving partner's are gone;
- a company's **`company` code changing**: an incremental read leaves its employees with the old
  code.

Neither is signalled. Read the **whole directory** (a walk without `updatedSince`) **periodically —
daily, for instance** — and after a group change you know of; incremental reads are for the changes
in between.

<a id="directory-clock"></a>
### 8.4 A `nextCursor` refused after the server's clock stepped back

Rarely, a `nextCursor` the server itself handed out is refused with 400 — after the server's clock
stepped back. **Retry the same request after a short, growing wait** (seconds); if the 400
persists, start the walk again with the same `updatedSince`. Restarting at once does not help (the
new walk meets the same entry); the block lasts as long as the clock's step, and nothing is lost.
The directory stays open while the business is suspended.

<a id="timesheets"></a>
## 9. Timesheets

`GET /v1/timesheets?from=…&to=…` answers, for a pay period, the working time Taptime **counts** for
each of the business's own employees, per local day: the figures of Taptime's own report, computed
by the same engine. It is the read for payroll. The feed ([6](#feed)) is not: a manual record a
manager enters is not a punch ([6.1](#feed-what)), but its time counts here.

```sh
curl -sS "$TAPTIME_API/v1/timesheets?from=2026-11-01&to=2026-11-30" \
  -H "Authorization: Bearer $TAPTIME_KEY"
```

What counts is what Taptime's report counts:

- a shift from a check-in to a check-out, both `ok` — or flagged and **approved** by a manager;
- a shift with a check-in or a check-out a manager entered by hand (a **manual record**) — it counts,
  and it is also in `manualShifts`;
- **not** a shift waiting for a manager's approval (its time is in `awaitingMinutes`), a rejected
  one, or a practice tap;
- **not** a check-in with no check-out: Taptime does not guess a check-out, so the check-in is in
  `openEntries` and its time is in no figure until a manager enters the check-out. A check-out more
  than 18 hours after its check-in is no shift either: the check-in stays open;
- **not** a check-out with no check-in (`checkInMissing`).

A check-in and a check-out are paired by the employee's last open check-in, as at the tap — not by
the calendar day.

<a id="timesheets-period"></a>
### 9.1 The period

- `from` and `to` are calendar dates, `YYYY-MM-DD`, in the business's time zone (`period.timeZone`),
  and **both are included**: `from=2026-11-01&to=2026-11-30` is November.
- `to` is on or after `from`, and a period is at most **31 days**. Anything else — a missing date,
  `2026-11-31`, a date with a time, a longer period — is **400 `invalid_request`** with
  `details.parameters` `from` and `to` and `details.maxDays` 31.
- **A shift counts on the local day it started.** An 18:00–02:00 night shift is the first day's; one
  that starts on the period's last day counts in full in this period (Taptime reads past the
  period's end for its check-out); one that started before `from` belongs to the previous period,
  even when it ended inside this one. Two periods that meet count each shift once.
- A check-out with no check-in is in `checkInMissing` on its own day. One exception at the seam: a
  check-out made on `from` before the business's day starts (its business day began the day before)
  with no check-in is in neither period's figures; the Taptime panel lists it as "Check-in missing".
- Minutes are **whole minutes, rounded down**, each figure from its own exact time. A person's days
  can add up to less than their `workedMinutes`, by under a minute a day; `workedMinutes` is the
  figure to pay.

<a id="timesheets-answer"></a>
### 9.2 The answer

| Field | |
|---|---|
| `period` | `from` and `to` as asked, and `timeZone`: the business's time zone, in which the days are counted. |
| `complete` | See [9.3](#timesheets-paging). |
| `truncated` | `true` when one employee's records alone are more than one request reads: that employee's figures are a floor, not a total, and `complete` is `false`. |
| `employee` | `id` (`emp_…`), `externalRef`, `employeeCode`, `firstName`, `lastName` and `fullName` — the identifiers of the directory ([8.1](#directory-entry)). |
| `workedMinutes` | The counted time of the period. |
| `awaitingMinutes` | Time waiting for a manager's approval — not in `workedMinutes`. |
| `shifts` | The shifts behind `workedMinutes`. |
| `openEntries` | Check-ins with no check-out. |
| `checkInMissing` | Check-outs with no check-in. |
| `manualShifts` | The shifts (of `shifts`) with a check-in or a check-out a manager entered by hand. |
| `days` | **Every** day of the period, in order: `date`, `workedMinutes` (of the shifts that started that day), `manual` (one of them was entered by hand), `open` (a check-in of that day has no check-out) and `checkInMissing` (a check-out of that day has no check-in). |

- Only the business's **own** employees are listed — a deactivated one too, when the period holds
  their records. A group partner's employee who worked at your locations is not here: that time is
  their employer's, and the employer's timesheet counts it ([6.5](#feed-working-time)). Your own
  employee's shift at a partner's location is yours, and it is here.
- An employee with no record in the period is not listed: their counted time is zero.
- Nothing else of a record is in the answer: no network address, coordinate, note or reason of a
  decision, and no e-mail address.

In the story, KM reads its timesheet for the day. Joe's shift began at KF's Valletta and ended at
KM's Production a little over a minute later: one minute, rounded down — and KM's time:

<!-- example: listTimesheets 200 km -->
```json
{
  "period": {
    "from": "2026-10-16",
    "to": "2026-10-16",
    "timeZone": "Europe/Malta"
  },
  "complete": true,
  "truncated": false,
  "data": [
    {
      "employee": {
        "id": "emp_42f028c7-242a-4903-89df-8fde6176926b",
        "externalRef": "M-2001",
        "employeeCode": "2001",
        "firstName": "Joe",
        "lastName": "Sample",
        "fullName": "Joe Sample"
      },
      "workedMinutes": 1,
      "awaitingMinutes": 0,
      "shifts": 1,
      "openEntries": 0,
      "checkInMissing": 0,
      "manualShifts": 0,
      "days": [
        {
          "date": "2026-10-16",
          "workedMinutes": 1,
          "manual": false,
          "open": false,
          "checkInMissing": false
        }
      ]
    }
  ],
  "nextCursor": null,
  "hasMore": false
}
```

KF reads the same day. Jane checked in at Valletta and has not checked out: her check-in is open and
counts no time, so KF's page is not complete. Joe is not on it — his time is KM's:

<!-- example: listTimesheets 200 kf -->
```json
{
  "period": {
    "from": "2026-10-16",
    "to": "2026-10-16",
    "timeZone": "Europe/Malta"
  },
  "complete": false,
  "truncated": false,
  "data": [
    {
      "employee": {
        "id": "emp_8973fbc8-5e76-48e2-a80b-67d5b10baa91",
        "externalRef": "E-1042",
        "employeeCode": "1042",
        "firstName": "Jane",
        "lastName": "Example",
        "fullName": "Jane Example"
      },
      "workedMinutes": 0,
      "awaitingMinutes": 0,
      "shifts": 0,
      "openEntries": 1,
      "checkInMissing": 0,
      "manualShifts": 0,
      "days": [
        {
          "date": "2026-10-16",
          "workedMinutes": 0,
          "manual": false,
          "open": true,
          "checkInMissing": false
        }
      ]
    }
  ],
  "nextCursor": null,
  "hasMore": false
}
```

<a id="timesheets-paging"></a>
### 9.3 Pages and `complete`

- Employees come in `employee.id` order, at most `limit` a page (500 by default, at most 1000 —
  [3.2](#paging)). A page can hold fewer while `hasMore` is `true`: a request reads a bounded number
  of records, and a page ends before an employee whose records would not fit.
- Pass `nextCursor` as `cursor`, with the **same** `from` and `to`, until `hasMore` is `false`;
  `nextCursor` is present exactly when `hasMore` is `true` (`null` at the end). A cursor sent with
  another period, or by another business, is **400 `invalid_request`** (`details.parameter`
  `cursor`).
- `complete` is `true` when **no employee on the page** has time waiting for approval, an open entry
  or a missing check-in, and the page is not `truncated`. A period is complete when **every** page
  of the walk says so. Before you pay a period that is not complete, ask the business to approve,
  correct or enter in Taptime what is missing.
- The answer describes the records **as they are when you read them**: a manager's correction, an
  approval, or a tap still to come in a period that has not ended changes it. Read the period again
  right before you pay.
- Only `from`, `to`, `cursor` and `limit` are accepted ([3.7](#query)). While the business is
  suspended this endpoint stays open ([11](#suspension)).

<a id="timesheets-parity"></a>
### 9.4 Businesses counted by pairs

Taptime is moving businesses, one at a time, to a second way of counting working time: **pairs within a
business day**. A business is told at least one pay period before it moves; on the day it moves, its earlier
periods are read the new way too, so figures you have already read can change. The endpoint, the fields and
`complete`'s rule stay; what the fields mean becomes:

- A **business day** starts at the business's day cut-off (a wall-clock time, 05:00 unless the business set
  another) and ends at the next day's. A record belongs to the business day it falls in, whatever its
  direction; the period's days are business days, so a record made after midnight and before the cut-off is
  the previous day's.
- Within a business day the records are paired in time order — the first with the second, the third with
  the fourth — whatever direction each was recorded with; two records less than 5 minutes apart count once. A
  day's time is the sum of its pairs, and there is no longest shift.
- `workedMinutes` (and a day's `workedMinutes`) is the time of the business day's pairs; `shifts` counts the
  pairs of more than 0 minutes and `manualShifts` those with a record a manager entered by hand.
- A business day with an odd number of records has an open last record, and it counts that record no time.
  If the record was recorded as a check-in, the day is in `openEntries` (and is the day's `open`); if as a
  check-out, in `checkInMissing` (and the day's `checkInMissing`). The two never count the same day.
- `awaitingMinutes` is, per business day, the time the day would count if the records waiting for a
  manager's approval were approved, less the time it counts now — never below 0.
- A record a manager voided is in no figure. A record whose business day cannot be worked out is in no day,
  and its employee makes the page not `complete`.

<a id="timesheets-manual"></a>
### 9.5 Manual records

`GET /v1/manual-records?from=…&to=…` answers the records the business's managers entered **by hand** in
the Taptime panel — a check-in or a check-out a manager typed, or one an employee's claim wrote when a
manager approved it — whose time falls on the period's days, each with its **status as it is when you
read it**. The feed carries no manual record ([6.1](#feed-what)); this is how a correction made in
Taptime reaches your system. Keep each record by its `id` and take its status from your latest read.

```sh
curl -sS "$TAPTIME_API/v1/manual-records?from=2026-11-01&to=2026-11-30" \
  -H "Authorization: Bearer $TAPTIME_KEY"
```

- **Opened per business.** Until Taptime turns on corrections for the business — the switch that also
  brings a voided punch's version `2` ([6.3](#feed-punch)) — the endpoint is **404 `not_found`**, whatever
  the query, never an empty page. Once open, it lists the records entered
  from the opening on; a record entered before stays as your system recorded it.
- **The record:** `id` (`pch_…`, as a punch's), `employee` (`id`, `externalRef`, `employeeCode` — as the
  employee is when read), `location` (`id`, `externalRef`, `name`), `direction` (`in` or `out`),
  `punchTime` (the time the manager entered), `recordedAt` (when it was entered), `status` and
  `fromClaim` (`true` when an approved claim wrote it). No note, no reason of a decision or a void,
  and not who entered it.
- **`status`:** `counted` — it counts (entered as it is, or flagged and approved); `awaiting` — flagged,
  no decision yet, in no figure; `rejected` — flagged and refused, in no figure; `voided` — a manager
  voided it, in no figure, whatever it was before.
- **The period** is `from` and `to` as in [9.1](#timesheets-period) — calendar dates in the business's
  time zone, both inclusive, at most 31 days. A record belongs to the calendar day of **its own** time,
  not to the day its shift started: a 02:00 check-out that closes the period's last evening is in the
  next period's read, while `/v1/timesheets` counts that shift in this period. To match such a record,
  read one day past the period's end.
- **A partner's venue** ([1.2](#overview-companies)): a record the business entered at a group
  partner's venue is listed with a key, its `location` the partner's venue — by `id`, `externalRef` and
  `name` while the group lasts, by `id` alone after it ends. A token's read leaves these records out.
- **Pages:** records come in (`punchTime`, `id`) order, at most `limit` a page (500 by default, at most
  1000). Pass `nextCursor` as `cursor` with the **same** `from` and `to` until `hasMore` is `false`; a
  cursor with another period, or from another business, is **400 `invalid_request`**. A page is not a
  snapshot of the walk: a record voided between two pages reads `voided` on the later one, and a record
  entered behind the cursor during a walk comes on the next read of the period. Read the period from
  start to end, then match by `id`.
- **Close a period only after its weeks are locked in Taptime.** A record can be entered, decided or
  voided later; a locked week takes none of these. Until then, read the open period again before you
  pay.
- **Three edges of the read.** A record being entered at the very moment Taptime turns corrections on
  can be left out of every read. If Taptime cannot read one record of the period, or the group's
  partners hold more venues than one read takes, the whole read is **503 `unavailable`** — never a
  page that leaves a record out; retry, and if the same period keeps failing, tell Taptime. A
  partner's venue whose name the group no longer shares — the group has ended — is not such a
  failure: its record is listed by `id` alone, as above. A read of a long period takes longer, and if
  it reaches the API's read limit it is **503 `unavailable`** too; read a shorter period then.
- Only `from`, `to`, `cursor` and `limit` are accepted ([3.7](#query)). While the business is
  suspended this endpoint stays open ([11](#suspension)). A token needs `manual-records:read`
  ([13.2](#oauth-scopes)).

<a id="timesheets-shifts"></a>
### 9.6 The shift plan

`GET /v1/shifts?from=…&to=…` answers the business's **planned shifts**: every slice of the shift plan
made in Taptime whose plan day falls in the period, as the plan is **when you read it**. It writes
nothing, and it is not the time worked — that is the timesheet's ([9](#timesheets)).

```sh
curl -sS "$TAPTIME_API/v1/shifts?from=2026-11-02&to=2026-11-08" \
  -H "Authorization: Bearer $TAPTIME_KEY"
```

- **The period** is `from` and `to`, the plan's own calendar days, both inclusive, at most 31 days —
  as in [9.1](#timesheets-period), with no time zone conversion. A slice belongs to the day it
  **starts**: a 22:00–06:00 night slice is on its first day.
- **The slice:** `id` (`shf_…`), `employee` (`id`, `externalRef`, `employeeCode`), `location` (`id`,
  `externalRef`, `name`), `department` (`id` (`dep_…`) and `name`, or `null` for the venue's own unit),
  `workDate`, `start` and `end` (`HH:MM`, the business's wall clock), `endsNextDay` and `startsAt`,
  `endsAt` (the two instants, UTC). `endsNextDay` is `true` when `end` is at or before `start` — an end
  at `00:00` among them — and the end is then on the next day. Not who wrote the slice or when, no
  contract or overtime figure, no day label: day labels and leave days are not in this read.
- **Daylight saving:** the plan is `workDate`, `start` and `end`; `startsAt` and `endsAt` are
  derived from them in the business's time zone (`period.timeZone`), and where the two seem to
  disagree the wall clock is the plan. A wall clock that comes twice (autumn) is its **earlier**
  instant; one the clocks skip (spring) is the instant of the change, the end of the skipped hour. So
  a slice wholly inside the skipped hour starts and ends at the same instant, and one that enters it
  is shorter by the part that never happened. A slice across the autumn change is one hour longer in
  instants than its wall clocks say (22:00–06:00 is 9 hours), one across the spring change one hour
  shorter (7 hours).
- **Read the period from start to end, then match.** `id` is this **version** of the slice: when a
  manager rewrites a day, every slice of it gets a new `id`, an unchanged one too. Match a slice by
  (`employee`, `workDate`, `start`, `end`, `location`, `department`) and replace your copy of the
  period with what you read.
- **`authoritative`** is `true` when Taptime holds the business's plan of record. For a business
  connected to its RMS it is `false`: there the RMS's plan is the record, and this read is Taptime's
  copy to **compare** with — never one to replace the RMS's plan with. There the connected system writes the
  plan's shifts through the API ([9.8](#timesheets-plan-write)), and the Taptime panel does not.
- **One location:** `location`, optional, is a location's `externalRef`; the read is then every unit
  of that location — the venue's own and each of its departments. An inactive location is still a
  location. An empty or malformed `location` is **400 `invalid_request`** with `details.parameter`
  `location`; a reference the business does not hold is **404 `not_found`**. A location without a
  reference is listed only when `location` is absent.
- **Who:** every person with a slice in the period, an archived one included.
- **Pages:** slices come in (`workDate`, `start`, `id`) order, at most `limit` a page (500 by default,
  at most 1000). Pass `nextCursor` as `cursor` with the **same** `from`, `to` and `location` until
  `hasMore` is `false`; a cursor of another period, another location or another business is **400
  `invalid_request`**. A day rewritten during a walk comes right on the next read of the period.
- Only `from`, `to`, `location`, `cursor` and `limit` are accepted ([3.7](#query)). While the business
  is suspended this endpoint stays open ([11](#suspension)). A token needs `shifts:read`
  ([13.2](#oauth-scopes)).

<a id="timesheets-leave"></a>
### 9.7 Approved leave

`GET /v1/leave?from=…&to=…` answers the business's **approved leave**: every leave record of the business that
reached approval and touches a day of the period, each with its **class** and its **status as it is when you read
it**. It writes nothing.

```sh
curl -sS "$TAPTIME_API/v1/leave?from=2026-11-02&to=2026-11-08" \
  -H "Authorization: Bearer $TAPTIME_KEY"
```

- **Opened per business.** Only for a business connected to its RMS — the mark that opens the employment
  sub-resource ([5.7](#employees-employment)). For any other business the endpoint is **404 `not_found`**,
  whatever the query, never an empty page.
- **The record:** `id` (`lve_…`), `employee` (`id`, `externalRef`, `employeeCode` — as the employee is when
  read), `from` and `through` (its first and last day, both inclusive), `class`, `status` and `cancelledAt`. No
  reason, note or document, not who wrote, approved or cancelled it, and not when it was approved.
- **The class, never the type.** `class` is `paid` (paid leave), `unpaid` (unpaid leave) or `rest` (a rest day).
  The record's type of leave is not on the wire: the class is all a read tells of it.
- **`status`:** `approved` — the record stands, and `cancelledAt` is `null`; `cancelled` — it was approved and
  later cancelled, and `cancelledAt` is the cancellation's instant (UTC). A cancelled record **stays listed**, as
  `cancelled`. A record that never reached approval is not listed.
- **The period** is `from` and `to`, calendar days, both inclusive, at most 31 days — as in
  [9.1](#timesheets-period). A record is listed when one of its days falls in the period: one that starts before
  `from` or ends after `to` is listed whole, with its own `from` and `through`.
- **Read the period again, then match by `id`.** A record can be approved or cancelled after you read it: read
  the open period again before you pay, and take each record's status from your latest read.
- **Close a period only after its weeks are locked in Taptime.** A locked week takes no new leave and no
  cancellation; until then the period can still change.
- **Pages:** records come in (`from`, `id`) order, at most `limit` a page (500 by default, at most 1000). Pass
  `nextCursor` as `cursor` with the **same** `from` and `to` until `hasMore` is `false`; a cursor with another
  period, or from another business, is **400 `invalid_request`**. A page is not a snapshot of the walk: a record
  cancelled during a walk is in it exactly once, and a record approved behind the cursor comes on the next read of
  the period.
- **A read that cannot complete** is **503 `unavailable`** as a whole — never a page that leaves a record out;
  retry.
- Only `from`, `to`, `cursor` and `limit` are accepted ([3.7](#query)). While the business is suspended this
  endpoint stays open ([11](#suspension)). A token needs `leave:read` ([13.2](#oauth-scopes)). A key
  reads it without a scope.

<a id="timesheets-plan-write"></a>
### 9.8 Writing the shift plan

`PUT /v1/employees/{ref}/shifts` replaces an employee's **planned shifts at one unit** on days of one week. For a
business with a connected system the plan's shifts come from that system: this is how they reach Taptime, and the
Taptime panel does not write them there (it keeps the day labels and the leave). Its scope is `shifts:write`.

```sh
curl -sS -X PUT "$TAPTIME_API/v1/employees/E-1042/shifts" \
  -H "Authorization: Bearer $TAPTIME_KEY" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: plan-E-1042-2026-11-09" \
  --data-binary '{"location": "KF-VLT", "department": null, "dates": ["2026-11-09"], "slices": [{"start": "09:00", "end": "17:00"}]}'
```

- **Opened per business.** Only for a business with a connected system — the mark that opens the employment
  sub-resource ([5.7](#employees-employment)). For any other business the endpoint is **404 `not_found`**.
- **The unit:** `location`, a location's `externalRef`, and `department`: a department's `id` (`dep_…`) as
  [9.6](#timesheets-shifts) gives it, or `null` for the location's own unit. Both are required.
- **The days:** `dates`, 1 to 7 different days of **one** week, Monday to Sunday (`YYYY-MM-DD`). Days of two weeks
  are 422 `validation_failed`, `reason` `dates_not_one_week`.
- **The shifts:** `slices`, 0 to 8 objects with exactly `start` and `end` (`HH:MM`, the business's wall clock). An
  end at or before the start is on the next day (22:00–06:00, and an end at `00:00`); a start equal to its end is
  `start_is_end`. The same shifts are written on every date sent; `[]` empties the days.
- **Replace, not add.** On every date sent, the employee's shifts at **that unit** become exactly `slices`. Their
  shifts at other units and on other dates stay. Every write gives its shifts new `id`s, an unchanged one too: match
  a shift by its fields, as in [9.6](#timesheets-shifts).
- **The answer** (200) is the shifts the write created, under `data`, in [9.6](#timesheets-shifts)'s shape and order.
  A retry with the same Idempotency-Key answers the same shifts, whatever was written since.
- **A week's plan locks when the week begins** — Monday 00:00 in the business's time zone. Write a week before it
  starts: a write to a week that has begun is **409 `week_locked`**, `reason` `plan_week_begun`.
- **The refusals**, in this order; each writes nothing:
  1. the location or the department is not the business's — **404 `not_found`**; the department is not the
     location's — 422, `reason` `unit_mismatch`;
  2. the week has begun — 409 `week_locked`, `reason` `plan_week_begun`;
  3. the shifts sent overlap each other — 422, `reason` `slices_overlap`;
  4. the employee is not the business's, or is archived — **404 `not_found`**; a date is outside their employment —
     422, `reason` `outside_employment`, with `details.date`;
  5. the employee has leave on a date — 422, `reason` `leave_on_day`, with `details.date`. The leave is Taptime's; a
     rest day does not refuse a shift;
  6. a shift overlaps the employee's shift at another unit on the same day — 422, `reason`
     `clashes_with_another_unit`, with `details.date`, `details.location` (that unit's location reference, or `null`)
     and `details.department` (its department's `id`, or `null`).
- While the business is suspended this endpoint is 403 `tenant_suspended` ([11](#suspension)). A token needs
  `shifts:write` ([13.2](#oauth-scopes)); `shifts:read` does not open it. A key writes without a scope.

<a id="webhooks"></a>
## 10. Webhooks

<a id="webhook-setup"></a>
### 10.1 Setting up the endpoint

A business has **one** webhook endpoint. Its **owner** sets it up in the Taptime panel (section
API keys, part Webhook); the API cannot. The address must be:

- `https://` and a DNS name — not an IP address;
- without a port (or with `:443`), without a user name or password, without a query string (`?`)
  and without a fragment (`#`);
- without an internationalised name (`xn--`) and without a trailing dot.

The panel stores the address in one spelling (a lower-case host, no `:443`). The address is checked again **when
Taptime connects**: a name that resolves to a private, loopback, link-local or reserved address, or
to Taptime's own, is refused (`blocked_address`) — even if it once resolved to a public one.
Taptime connects with **TLS 1.2 or newer** and checks the certificate: it must be valid for the
endpoint's name and chain to a publicly trusted certificate authority — with an older TLS, a
self-signed certificate or a private authority's, every try fails. Taptime **presents no client
certificate**: a receiver that asks for one (mutual TLS) fails every try too — the panel and the
delivery log name it a failed secure connection. Redirects are **not followed**;
an answer must come within **10 seconds**; the answer's body is not read.

<a id="webhook-key"></a>
### 10.2 The signing key

Taptime signs every request with the endpoint's **signing key**, `tt_whsec_` followed by 43
characters. The panel shows it **once** — when the endpoint is created and when the key is rotated
— and never again. After a rotation **no request is signed with the old key any more**: switch your
receiver to the new key at once (a receiver that refuses the new signature makes deliveries fail,
and they are retried on the schedule of [section 10.6](#webhook-retries)).

<a id="webhook-verify"></a>
### 10.3 Verifying the signature

Every request carries `X-Taptime-Signature: sha256=<hex>`: the lower-case hexadecimal
HMAC-SHA256 of the request body's **raw bytes**, keyed by the signing key **as text** (the
`tt_whsec_` prefix included). There is no timestamp header.

```text
received = header("X-Taptime-Signature")
expected = "sha256=" + lower_hex(hmac_sha256(key = utf8(signing_key), message = raw_body))
if not constant_time_equal(received, expected):
    answer 401 and stop
event = parse_json(raw_body)
if event.event == "ping":
    answer 204 and stop
if already_stored(event.id, event.version):
    answer 204 and stop
store(event)
answer 204
```

Compute the HMAC over the bytes **as received**, before parsing: a body parsed and serialised again
is not the same bytes. Compare in constant time.

Check your implementation against these known answers. The key is deliberately fake — it is
`tt_whsec_` and 43 `A`s, never a real key:

<!-- vector: webhook-signature -->
```text
key: tt_whsec_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
body: {"event":"ping"}
signature: sha256=1deefe0009103810c89395f2d078e1ba71edb003b3692a3ebca6d0866bf99935
body: (empty)
signature: sha256=88d05ff68b9d0e7585161401b08cb679fbf1701b3e28f683a3e96e4c33653576
body: {"event":"punch","deliveryId":"dlv_44721ce2-0f54-41ce-a757-7ee03cfec107","id":"pch_04ce3ad0-fb32-477d-9d5d-7c0e9b079b41","version":1,"status":"valid","punchTime":"2026-10-16T09:13:13.083662Z","recordedAt":"2026-10-16T09:13:13.116875Z","channel":"nfc","direction":"in","directionSource":"auto","employee":{"id":"emp_8973fbc8-5e76-48e2-a80b-67d5b10baa91","externalRef":"E-1042","employeeCode":"1042","company":"KF"},"location":{"id":"loc_30258476-2ce5-4a5d-a7dd-36651c3019dd","externalRef":"KF-VLT","name":"Valletta","company":"KF"},"tagId":"tag_0DD4F2FE3B9A6A"}
signature: sha256=c243d4f326b6a981d6dec95a7cca0360625eea97c8bd139045f943a76661339b
```

The first known answer with `openssl` — it prints the first signature above:

```sh
printf '%s' '{"event":"ping"}' | openssl dgst -sha256 -hmac 'tt_whsec_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA' | sed 's/^.*= /sha256=/'
```

Use this with the **fake key only**: `-hmac` (and `-macopt`) take the key on the command line, where
other users of the machine can read it (`ps`). With the real key, compute the HMAC in your
receiver's own language — its standard HMAC-SHA256, with the key read from your secret store — and
compare in constant time.

<a id="webhook-requests"></a>
### 10.4 The requests

Every request is a `POST` with three headers — `Content-Type: application/json`,
`User-Agent: Taptime-Webhooks/1` and `X-Taptime-Signature` — and a JSON body whose `event` says what
it is.

**A punch** (`event` `punch`) is the `GET /v1/punches` item ([section 6.3](#feed-punch)) with two
fields more: `event` and `deliveryId` (`dlv_…`). Every punch of the business's feed is posted once
(a punch in both of its scopes is one delivery); a punch between two companies of one group is
**two deliveries**, one to each company's endpoint. Jane's punch, as KF's endpoint receives it, is the third body of the vectors
above.

**A test message** (`event` `ping`) is `{"event":"ping","id":"<uuid>","sentAt":"<RFC 3339 UTC>"}`,
with the same headers and the same signature. The owner sends it from the panel, at most 10 an hour
— the same 10 that "Send again now" spends. It names no punch: **do not count it as one**.

<a id="webhook-answer"></a>
### 10.5 Answering

**Any 2xx is "delivered".** Anything else is a failed try: another status — a **3xx included**
(redirects are not followed) —, no answer within 10 seconds, a TLS or connection failure. Answer
quickly, after storing, and do the rest of your work afterwards.

<a id="webhook-retries"></a>
### 10.6 Retries

The first try is at once. After a failed try the next waits 1 minute, 5 minutes, 30 minutes, 2
hours, 6 hours; the **sixth** failed try makes the delivery **failed** (`dead`), and it is not
tried again by itself. Every failure is retried this way — a 4xx too (a receiver that has not
switched to a rotated key, a path being fixed).

| Try | Wait after the previous try failed (seconds) |
|---|---|
| 1 | 0 |
| 2 | 60 |
| 3 | 300 |
| 4 | 1800 |
| 5 | 7200 |
| 6 | 21600 |

The owner sees each delivery in the panel's **Deliveries** list — the punch, its state (Queued,
Sending, Retrying, Delivered, Failed), its tries and the last answer's class and status (never the
address or your answer's text) — and can send a waiting or failed delivery again with **Send again
now** (a failed one gets one more try). The failure classes are `timeout`, `tls`, `refused`,
`http_4xx`, `http_5xx` and `blocked_address`.

The list keeps a delivery for **90 days** after it arrived or was marked failed and never shows it
after that; it is deleted at a later run of your business's deliveries, and a failed one can no
longer be sent again. A delivery that is still waiting is never deleted. The punch itself stays in
the feed.

<a id="webhook-duplicates"></a>
### 10.7 Duplicates and order

- **One punch can arrive more than once**: a retry, a request in flight when Taptime restarted, a
  "Send again now". Every try of one delivery carries the same `deliveryId` and the **same bytes**.
  **Deduplicate by `id` + `version`.**
- **There is no order guarantee**: a later punch can arrive before an earlier one, and a punch
  between two companies is two independent deliveries to two endpoints.

<a id="webhook-delays"></a>
### 10.8 Delays and gaps

- **After Taptime restarts** (every deploy included) waiting retries — and queued activation
  e-mails — wait until the business's next tap, approval or API request. The feed is not affected.
- **Endpoint switched off**: deliveries already queued **wait** (they are not dropped) and go at
  once when the owner switches the endpoint on again (or changes its address, or rotates its key)
  — none of which the owner can do while the business is suspended ([section 11](#suspension)).
  Punches recorded **while it is off** are never delivered.
- **API disabled by Taptime**: the same — queued deliveries wait, and go within 15 minutes of the
  API being enabled again (or at the business's next tap, approval or API request if Taptime
  restarted meanwhile); punches recorded while it is disabled get no delivery.
- An endpoint receives the punches recorded after it was created.

<a id="webhook-source"></a>
### 10.9 The feed is the record

A webhook is a fast notice, not the record: punches recorded while the endpoint was off are never
delivered, and a `dead` delivery does not come back by itself. **Read the feed regularly** with its
cursor ([section 6.4](#feed-paging)) and treat the webhook as "news now"; with deduplication by
`id` + `version`, the two never count a punch twice.

<a id="suspension"></a>
## 11. Suspension

Taptime can suspend a business (for example over billing). A suspension is a **write lock** that
leaves reading — and the records — alone:

| Open while suspended | 403 `tenant_suspended` while suspended |
|---|---|
| every `GET` — the feed, the history query, the directory, the employees, the timesheet | `PUT /v1/locations/{ref}` |
| `PUT /v1/employees/{ref}` that creates a **new** employee, a re-hire included | every `PUT /v1/employees/{ref}` that lands on an existing employee — a change, a binding by address, `active: false` (also of an employee already deactivated), and one that changes nothing |
| `POST /v1/employees/{ref}/resend-activation` | every `DELETE /v1/employees/{ref}`, also of an employee already deactivated or of a reference never held |
| webhook deliveries, and the queue of activation e-mails | in the panel: creating a key; creating, re-addressing, rotating or switching on the endpoint; test messages; "Send again now" |
| taps are recorded and punches enter the feed (a group's too) | |
| in the panel: revoking a key, switching the endpoint off | |

An OAuth access token ([section 13](#oauth)) is under the same table. Its refresh and its revocation,
and the owner's Disconnect, stay open while the business is suspended; a new connection does not.

<a id="differences"></a>
## 12. Contract differences

How Taptime differs from what an integration might assume. Each item links to where it is
explained.

1. The activation touch is **not a punch**: the first punch is the employee's second touch. Activation completes only at a plaque of the employee's **own company**. ([5.2](#employees-activation))
2. A tap judged `flag` enters the feed only **when a manager of the employer company approves it**, at the approval; a rejected one never comes. ([6.1](#feed-what))
3. `version` is `1` and `voided` is never produced, unless Taptime has turned on corrections in the feed for the business: then a punch the employer voids comes again as `version` `2`, `status` `voided`. ([6.3](#feed-punch))
4. Extra fields: `channel` (`nfc` | `qr`), `direction` (`in` | `out` — the direction recorded at the employer) and `directionSource` (`auto` | `employee` — whether it is the direction Taptime computed at the tap); `tagId` is filled in on both channels. ([6.3](#feed-punch))
5. `punchTime` is the instant of the tap — the one the phone declared, or Taptime's own when it declared none (Taptime's tap page declares none today); a declared instant is `ok` up to 120 seconds late by default (the business can change this), and the ceiling is 72 hours; `recordedAt` is the instant the server recorded it. ([6.1](#feed-what))
6. A repeat touch within 60 seconds is not a punch — per person, **across the two companies' plaques too** — and the 60 seconds are counted in the declared instants or on Taptime's own clock, whichever is closer: should a client send two touches back to back from an offline queue, the second is lost, even when their declared instants are further apart. ([6.1](#feed-what))
7. A location's `timezone` must be the business's, or the answer is 422. ([4](#locations))
8. On a location, `active:false` is only a label. ([4](#locations))
9. A re-hire produces a new `employee.id`; the `externalRef` stays the same. ([5.1](#employees-put))
10. Taps at a location created through the API wait for approval until its network address ranges and coordinate are set in the Taptime panel. ([4](#locations))
11. The e-mail address must be ASCII and cannot be an administrator's of the business (422); held by another active employee of the business it is 409 `email_unavailable`. The activation e-mail always goes through the queue. ([5.1](#employees-put))
12. `resend-activation` has no effect (202) while an e-mail is queued or one was sent in the last hour and its link works. ([5.4](#employees-resend))
13. `resend-activation` for an activated employee is 409 `already_activated`. ([5.4](#employees-resend))
14. When an activated employee's e-mail address changes, no activation e-mail is sent. ([5.1](#employees-put))
15. Activation is by NFC only (a QR code cannot activate). ([5.2](#employees-activation))
16. Webhooks have no order guarantee; deduplicate by `id` + `version`. ([10.7](#webhook-duplicates))
17. Manual records do not enter the feed. ([6.1](#feed-what))
18. The history query (`from`/`to`) spans at most 31 days and one hour (a local calendar month, a daylight-saving change included), is paged, and is a snapshot — punches that arrive late are certain only in the feed. ([7](#history))
19. `updatedSince` (the directory) reads with a 10-minute overlap; entries that come back are overwritten by `id`. ([8.2](#directory-walk))
20. When Taptime restarts (every deploy included), waiting webhook retries and queued activation e-mails wait until the business's next tap or API request. The feed is not affected. ([10.8](#webhook-delays))
21. A punch of an employee not bound to a reference yet comes with `employee.externalRef: null`. ([6.3](#feed-punch))
22. Deactivation is limited by an hourly budget per key; past it the answer is 429. ([5.5](#employees-deactivate))
23. The API and the webhook work with the access Taptime enabled for the business. ([2.1](#auth-enable))
24. A punch of an employee without a home location gets no "different location" note. ([6.3](#feed-punch))
25. A punch across companies is decided by the **employer's** rules; a partner's rule for its own location does not apply to the employer's employee. **Exception:** a QR punch across companies counts only when it comes **from that location's network**; otherwise it waits for approval — the employer cannot switch this off. ([6.2](#feed-scopes))
26. When the group membership ends, punches across the companies stop: by NFC, a touch whose counter was advanced before the end is still recorded, a later NFC touch is refused without a record (the counter does not advance); QR and manual records are refused from the end on. ([6.2](#feed-scopes))
27. A punch across companies carries **the other company's identifiers**: the employee's `id`, `externalRef`, `employeeCode` and `company`, the location's `id`, `externalRef`, `name` and `company`, and `tagId`. A punch's fields are the values **at the punch** (a later rename does not change it). ([6.2](#feed-scopes))
28. A touch of another company's lost or retired plaque is refused; it is not a punch. ([6.1](#feed-what))
29. The directory (`GET /v1/directory`) is **paged** (`cursor`, at most 1000). ([8.2](#directory-walk))
30. In a KM shift that starts at a KF location and ends **at a KM plaque**, KF (`scope=location`) receives only the **in**; the out is a punch at a KM location and comes in both of KM's scopes. Every punch carries the `direction` recorded **at the employer** (`in`/`out`); the integration does not have to work it out — except that a punch with `directionSource: employee` is not paired with the punch before it ([6.3](#feed-punch)). The Taptime panel of the location's company lists a group employee's touches but does not compute their time ("time is the employer's"). ([6.5](#feed-working-time))
31. **An integration that computes working time with `scope=location`, beware:** a partner company's employee's punches at your locations do not include the employer's events in between (touches at the other company's plaques); pairing in and out from this scope alone can count the time **too long**. **This holds with `direction` too:** each punch's direction is right, but what is missing are the **events in between** — the pair of an `in` at your location may never appear there, or may be an `out` at another location. For a group employee's time, the employer company's data (its `employer` scope) is the record. ([6.5](#feed-working-time))
32. **A business counted by pairs reads `/v1/timesheets` with other meanings:** from the day it moves (told at least one pay period before), `workedMinutes` is the time of a business day's pairs, `openEntries` and `checkInMissing` count the business days whose last record is open, by the direction that record was recorded with, and earlier periods are read the same way; the endpoint, the fields and `complete`'s rule stay. ([9.4](#timesheets-parity))

<a id="oauth"></a>
## 13. Apps connecting with OAuth

A key ([section 2.2](#auth-keys)) is a business's own credential for its own system. An **app that
serves many businesses** — a payroll service, for example — connects to each of them with OAuth 2.0
instead: the business's owner approves the app in the Taptime panel, and the app receives an access
token that acts for that one business, on the routes of the scopes the owner approved. Everything in
sections 3 to 11 holds for a token as for a key, with the differences this section names.

The app talks to two addresses: the API's host (`$TAPTIME_API`, [section 1.3](#overview-host)) for
`/v1`, and **Taptime's own address** — the panel's host, not the API's — for the three OAuth
endpoints `/oauth/authorize`, `/oauth/token` and `/oauth/revoke`. The examples write that address as
`$TAPTIME_OAUTH`; the OpenAPI document's `oauth` security scheme names the three URLs.

<a id="oauth-register"></a>
### 13.1 Registration

Taptime registers the app — there is no self-service registration. Tell Taptime the app's name, its
redirect URIs (each `https://`, no query, no fragment) and the scopes it needs ([13.2](#oauth-scopes)).
You receive:

- a `client_id`: `app_` followed by a UUID. It is not a secret; it travels in the authorization URL.
- a client secret: `tt_cs_live_` followed by 43 base64url characters. It is shown **once**; keep it
  on your server and nowhere else. Taptime can replace it on request: the old secret is refused from
  the next request on, and the tokens issued before keep working.

A redirect URI must match a registered one **byte for byte**: no trailing `/` added, no other case,
no other port, no `www.` variant. If the app also serves another host, ask for that URI to be
registered as well.

<a id="oauth-scopes"></a>
### 13.2 Scopes

| Scope | Opens |
|---|---|
| `timesheets:read` | `GET /v1/timesheets` |
| `employees:read` | `GET /v1/employees`, `GET /v1/employees/{ref}`, `GET /v1/directory` |
| `employees:write` | `PUT /v1/employees/{ref}`, `DELETE /v1/employees/{ref}`, `POST /v1/employees/{ref}/resend-activation` |
| `locations:write` | `PUT /v1/locations/{ref}` |
| `punches:read` | `GET /v1/punches` (the feed and the history query) |
| `employment:read` | `GET /v1/employees/{ref}/employment` |
| `employment:write` | `PUT /v1/employees/{ref}/employment` |
| `manual-records:read` | `GET /v1/manual-records` |
| `shifts:read` | `GET /v1/shifts` |
| `leave:read` | `GET /v1/leave` |
| `weeks:write` | `PUT /v1/locations/{ref}/weeks/{monday}` |
| `shifts:write` | `PUT /v1/employees/{ref}/shifts` |

- **No scope implies another**: `employees:write` does not open `GET /v1/employees`.
- `GET /v1/business` opens to a token of any scope ([13.9](#oauth-api)).
- A route the token's scopes do not open is **403 `insufficient_scope`**, with `details.scope` the
  scope the route needs and `WWW-Authenticate: Bearer realm="taptime", error="insufficient_scope", scope="<scope>"`.
  A key never gets it.
- The OAuth scope is not the punch feed's `scope` parameter (`employer` or `location`,
  [section 6.2](#feed-scopes)): `GET /v1/punches?scope=employer` needs the OAuth scope `punches:read`.

<a id="oauth-authorize"></a>
### 13.3 The authorization request

Send the owner's browser to `$TAPTIME_OAUTH/oauth/authorize` with these query parameters, each at
most once:

| Parameter | Value |
|---|---|
| `response_type` | `code` |
| `client_id` | your `client_id` |
| `redirect_uri` | **required**; one of your registered URIs, byte for byte |
| `scope` | **required**; space-separated, a subset of the scopes registered for the app |
| `state` | optional; at most 1024 bytes of printable ASCII; it comes back unchanged |
| `code_challenge` | the base64url SHA-256 of your `code_verifier`, 43 characters |
| `code_challenge_method` | `S256` — required; `plain` is refused |

Taptime answers `303` to the consent page in its panel ([13.4](#oauth-consent)); the browser follows.

The browser stays on Taptime's error page, and **nothing is sent to any address**, when the query
string does not parse; when `client_id` is missing, repeated, not of its shape, unknown or turned off;
or when `redirect_uri` is missing, repeated or not one registered for the app. Every other problem —
another parameter missing, repeated or malformed, a scope the app may not ask for — is sent back to
your `redirect_uri` as `error` (`invalid_request`, `unsupported_response_type` or `invalid_scope`) with
`iss` and your `state` — but only a valid `state`: one that is repeated, too long or outside printable
ASCII comes back as `invalid_request` with no `state`, and so does a request too large for Taptime to
hold while the owner decides.

Every answer to your `redirect_uri` carries `iss` (RFC 9207): check that it is `$TAPTIME_OAUTH`, and
that `state` is the one you sent, before you use a `code`. Keep the `code_verifier` — and later the
refresh token — on your server alone, tied to the user's session there; never give either to the
browser.

<a id="oauth-consent"></a>
### 13.4 The consent

- **Only an active owner** of the business approves. The page names the app, the business and the
  host the browser returns to. A manager, a business that is suspended, and a business whose
  integrations Taptime turned off see no "Allow", only "Back to" the app, which answers
  `error=access_denied`.
- The connection is for **one business** — the one the owner is signed in to. The page lists the
  person's other businesses where they are an owner and that are not suspended; they can switch to one
  before approving.
- The owner approves the scopes the app asked for, all of them, or none ("Don't allow" —
  `error=access_denied`).
- The page holds the request for **10 minutes**: approve within them (a sign-in on the way included),
  or start again from the app.
- A business has **one connection per app**: a new approval and its code exchange replace the
  previous connection, and every token of the previous one is revoked.

On "Allow" the browser goes to `redirect_uri` with `code`, `state` and `iss`.

<a id="oauth-token"></a>
### 13.5 The code exchange

`POST $TAPTIME_OAUTH/oauth/token`, a form body (`application/x-www-form-urlencoded`), the client
authenticated with **HTTP Basic** (`client_id` and the client secret):

```sh
curl -sS -X POST "$TAPTIME_OAUTH/oauth/token" \
  --user "$TAPTIME_CLIENT_ID:$TAPTIME_CLIENT_SECRET" \
  --data-urlencode grant_type=authorization_code \
  --data-urlencode "code=$CODE" \
  --data-urlencode "code_verifier=$CODE_VERIFIER" \
  --data-urlencode "redirect_uri=https://app.example.com/callback"
```

- `code_verifier`: 43 to 128 characters of `A`–`Z`, `a`–`z`, `0`–`9`, `-`, `.`, `_` and `~` (RFC 7636).
- `redirect_uri` may be left out; when it is sent, it must be the authorization request's, byte for byte.
- `client_id` in the body too is accepted when it is the Basic one; a `client_secret` in the body is
  `invalid_request`.
- A code lives **60 seconds** and is spent by its **first** presentation, a failed one included.
  Presenting a spent code again revokes the connection it made: exchange a code once, and if the
  answer is lost, start again from the authorization request.
- At the exchange a code is also refused (`invalid_grant`) when, since the approval, the business was
  suspended, Taptime turned its integrations off, or the approving person stopped being its active owner.

The answer (`200`, `Cache-Control: no-store`):

```json
{"access_token": "tt_at_live_…", "token_type": "Bearer", "expires_in": 3599,
 "refresh_token": "tt_rt_live_…", "scope": "employees:read employees:write timesheets:read"}
```

`scope` is the access token's scopes, space-separated, in an order of Taptime's; `expires_in` is the
seconds the access token has left (an hour, less the time the answer took).

<a id="oauth-refresh"></a>
### 13.6 Refreshing

`POST $TAPTIME_OAUTH/oauth/token` with `grant_type=refresh_token` and `refresh_token`, the client
authenticated as above. `scope` is optional: a subset of the connection's scopes gives an access
token of that subset alone (the new refresh token keeps the connection's); an empty or a wider
`scope` is `invalid_scope`.

- **Every refresh answers a new pair.** The refresh token you sent is used up: always store the
  newest refresh token. The previous access token keeps working until it expires.
- **A retry within 30 seconds** — the same used refresh token again, within 30 seconds of its first
  use — answers a new pair and revokes every other token of the connection: a refresh whose answer
  was lost is not lost.
- **Later than that**, the same used refresh token **revokes the connection** (`invalid_grant`): the
  owner has to approve the app again.
- Never send two refreshes with one refresh token at the same time. After a timeout, close the
  connection, wait **at least 10 seconds** (the endpoint's own limit on a request), and retry within 30
  seconds of the first request.
- A refresh token not used for **90 days** dies; the owner has to approve the app again.
- Keep the refresh token on your server alone, tied to the connection; never give it to the browser.
- A refresh works while the business is suspended, and while Taptime has its integrations turned off.

<a id="oauth-revoke"></a>
### 13.7 Revoking

`POST $TAPTIME_OAUTH/oauth/revoke` (RFC 7009), the client authenticated as above, a form body
`token=…` (`token_type_hint` is accepted and not needed: the prefix says which token it is).

- A **refresh token** ends the connection: every token of it, the next request on.
- An **access token** ends that token alone. To disconnect, revoke the refresh token.
- The answer is `200` with no body — also for an unknown or an already revoked token, and for
  another app's token, where nothing is done.

<a id="oauth-lifetimes"></a>
### 13.8 Lifetimes

| Value | Prefix | Lifetime |
|---|---|---|
| authorization code | `tt_ac_live_` | 60 seconds, one presentation |
| access token | `tt_at_live_` | 1 hour |
| refresh token | `tt_rt_live_` | replaced by every refresh; 90 days unused |
| client secret | `tt_cs_live_` | until Taptime replaces it |
| pending consent request | — | 10 minutes |

A revocation, a disconnection and Taptime turning the app off take effect on the next request:
nothing is cached. Keep every one of these values out of logs, URLs and `X-Request-Id`
([section 2.2](#auth-keys)).

<a id="oauth-api"></a>
### 13.9 Calling the API with a token

Send the access token as a key is sent: `Authorization: Bearer <token>`, on `$TAPTIME_API`.

- `GET /v1/business` names the business the token acts for — the `id` to keep the connection under.
  Its `companyCode` can be `null`: Taptime sets it when it enables the business's API, and a business
  can connect an app without that ([2.1](#auth-enable)).
- An expired or revoked token, a disconnected connection or an app Taptime turned off: **401
  `unauthorized`**, with `WWW-Authenticate: Bearer realm="taptime", error="invalid_token"`. Refresh —
  and if the refresh is `invalid_grant`, the owner has to approve the app again.
- A business whose integrations Taptime turned off: **403 `api_disabled`**. The connection stays: a
  refresh still works, and once Taptime turns them on again the same tokens work.
- **A holding partner's data never comes with a token** ([1.2](#overview-companies)): the directory
  lists the business's own employees alone, and the feed and the history query carry the business's
  own punches alone — a punch across the group's companies is left out in both scopes; the manual records
  leave out the ones entered at a partner's venue. The timesheet is the business's own employees' anyway. With a key the answers are as sections 6 to 8 say.
- Rate limits ([3.4](#rate-limits)): a token is counted on the client address's budget like a key, and
  given back when it is accepted — an accepted token is counted per connection (600 a minute) and per
  app across all its connections (6000 a minute) instead. Tokens that are refused spend the address's
  budget.
- A write's deactivation budget and its Idempotency-Keys are the connection's own, as a key's are its
  own. An activation e-mail an `employees:write` token asks for is sent even when Taptime has not
  enabled the business's API.
- A suspension ([section 11](#suspension)) closes a token's writes as it closes a key's.

In the sandbox ([1.4](#overview-sandbox)) the values start with `_test_` in place of `_live_`
(`tt_at_test_` and so on), and an app registered there may also use a loopback redirect URI —
`http://`, then the loopback name or the IPv4 loopback address (not the IPv6 one), then a port —
still matched byte for byte. Production refuses every loopback redirect URI. POST /v1/sandbox/taps is not open to
a token (403 `insufficient_scope`): simulate a tap with the business's `tt_test_` key.

<a id="oauth-disconnect"></a>
### 13.10 Disconnecting

The business's owner sees the connection in the Taptime panel on the **Developers** page, in its
**Connected apps** card under the integration keys: the app, its scopes, when and by whom it was connected and when it was last used. Any owner of the
business can **Disconnect** it — the next request with its tokens is 401. The connection is the
business's, not the approving person's: it keeps working when that person leaves. Taptime can turn an
app off for every business: its tokens are 401 and the token endpoint answers `invalid_client`.

<a id="oauth-errors"></a>
### 13.11 Errors of the OAuth endpoints

`/oauth/token` and `/oauth/revoke` answer RFC 6749's error shape, **not** the `/v1` one: a JSON body
`{"error": "<code>", "error_description": "<a fixed sentence>"}`. Act on `error`; the description is
for your logs, not for a person. The two endpoints have a budget of their own: 60 requests a minute
per client address (a request whose client is refused keeps its place), and 600 a minute per app
once its credentials are accepted.

| `error` | Status | When |
|---|---|---|
| `invalid_request` | 400 | a parameter missing, repeated or malformed; Basic and a body credential disagree |
| `invalid_client` | 401 | the client is unknown, turned off, or the secret is wrong (`WWW-Authenticate: Basic realm="taptime"`) |
| `invalid_grant` | 400 | the code or the refresh token is unknown, expired, spent, revoked or another app's; the `code_verifier` or the `redirect_uri` does not match; at the code exchange: the business is suspended, Taptime turned its integrations off, or the approver is no longer its active owner |
| `unsupported_grant_type` | 400 | a `grant_type` other than `authorization_code` and `refresh_token` |
| `invalid_scope` | 400 | a refresh's `scope` empty, unknown or wider than the connection's |
| `temporarily_unavailable` | 429 | too many requests — with `Retry-After` |
| `temporarily_unavailable` | 503 | a fault on Taptime's side; retry later |

`temporarily_unavailable` is not in RFC 6749's set for this endpoint: look at the HTTP status too.

<a id="changes"></a>
## 14. Changes to this guide

| Edition | Date | Changes |
|---|---|---|
| 1 | 2026-10-16 | The first edition, for API version 1. |
| 2 | 2026-10-18 | §1.4 describes the sandbox: `tt_test_` keys, its own operator, no e-mail, and the tap simulation (its domain is not chosen yet). |
| 3 | 2026-10-22 | §6.3: a punch carries `directionSource` (`auto` \| `employee` \| `null`) — whose `direction` it is: the one Taptime computed at the tap, or not. The examples and the signature's known answer carry it. §3: within version 1 answers and webhook bodies can gain fields — ignore one you do not know. The answer schemas of editions 1 and 2 were closed (`additionalProperties: false`); this edition opens every answer and webhook schema; request bodies stay closed. |
| 4 | 2026-11-14 | §9 is new: `GET /v1/timesheets`, the counted working time of the business's own employees over a pay period, per local day — the figures of Taptime's own report. Sections 9 to 12 are now 10 to 13. §3.1: `details.maxDays`; §3.5: `timesheetMaxDays`. |
| 5 | 2026-11-15 | §13 is new: apps connecting with OAuth — registration, the authorization request and the consent, the code exchange, refreshing, revoking, the scopes, `GET /v1/business` and what differs on `/v1` with a token; "Changes to this guide" is now §14. §2.2: `X-Request-Id` refuses the OAuth prefixes too. §3.4, §3.5: `requestsPerGrantPerMinute`, `requestsPerAppPerMinute`. §1.5: the API has OAuth. |
| 6 | 2026-12-24 | §5.7 is new: `GET` and `PUT /v1/employees/{ref}/employment` — an employee's home location, employment details and pay type, for a business connected to its RMS, under the new scopes `employment:read` and `employment:write` (§13.2; `manual-records:read` is reserved). §3.1: `week_locked` (409). §5.1: the employment sub-resource's two exceptions to "a `PUT` replaces". |
| 7 | 2026-12-24 | §6.3: a punch the employer voids comes again as its next version — `version` `2`, `status` `voided`, the same `id` and the first version's fields — only for a business Taptime has turned corrections on for, after its integrator confirmed their system reads them; otherwise nothing changes. §1.5, §6.4 and §12 item 3 say so. |
| 8 | 2026-12-25 | §9.5 is new: `GET /v1/manual-records` — the records the business's managers entered by hand in a period, each with its status when read (`counted`, `awaiting`, `rejected`, `voided`) and `fromClaim`, once Taptime turns on corrections for the business, under the scope `manual-records:read` (§13.2). §6.1: manual records are read there, not left to your system. |
| 9 | 2026-12-25 | §9.6 is new: `GET /v1/shifts` — the business's planned shifts in a period, as the plan is when read, each slice with its wall clock and its two instants, and `authoritative` (whether Taptime holds the plan of record), under the new scope `shifts:read` (§13.2). §3.1: `location` is a value of `details.parameter`. §3.8: two more identifiers, `dep_` and `shf_`. |
| 10 | 2026-12-25 | §9.7 is new: `GET /v1/leave` — the business's approved leave in a period, each record with its class (`paid`, `unpaid` or `rest`, never the type of leave) and its status when read (`approved`, or `cancelled` with `cancelledAt`), for a business connected to its RMS, under the new scope `leave:read` (§13.2). §3.8: one more identifier, `lve_`. §5.7, §9.5, §9.6, §9.7 and §13.2: `employment:read`, `employment:write`, `leave:read`, `manual-records:read` and `shifts:read` are not grantable yet — their consent sentences are waiting for approval, and an authorization request that names one is refused with `invalid_scope` before the consent page is shown. |
| 11 | 2026-12-26 | §5.7, §9.5, §9.6, §9.7 and §13.2: `employment:read`, `employment:write`, `leave:read`, `manual-records:read` and `shifts:read` can be granted: their consent sentences are approved, and an authorization request that names one, from an app registered with it, shows the consent page. |
| 12 | 2026-12-26 | §4.1 is new: `PUT /v1/locations/{ref}/weeks/{monday}` — a business with a connected system locks and unlocks a week of a location, every department of it at once, under the new scope `weeks:write` (§13.2); clock-ins and clock-outs that arrive after the lock go to a manager for review. §1.5: a correction in a locked week waits until the week is unlocked. §3.1: `week_locked` also answers an unlock refused over a lock made in Taptime, and four new values of `reason` — `not_a_monday`, `week_out_of_range`, `locking_not_available` and `locked_in_taptime`. |
| 13 | 2026-12-26 | §9.8 is new: `PUT /v1/employees/{ref}/shifts` — the connected system replaces an employee's planned shifts at one unit on days of one week, for a business with a connected system, under the new scope `shifts:write` (§13.2); the plan of a week locks when the week begins. §3.1: `date`, `location` and `department` are keys of `details`, eight more values of `reason`, and `week_locked` also answers a plan write's begun week. §9.6: there the connected system writes the plan's shifts, and the Taptime panel does not. |
