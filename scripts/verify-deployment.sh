#!/usr/bin/env bash
# Tappa -- post-rollout gates on a LIVE deployment (M8-02).
#
# Usage:
#   scripts/verify-deployment.sh cloudflare       [host]        default: taptime.mt
#   scripts/verify-deployment.sh operator-surface [ns]          default: tappa
#   scripts/verify-deployment.sh operator-host    <on|off> [host]  default host: ops.taptime.mt
#   scripts/verify-deployment.sh db-role          [namespace]   default: tappa
#   scripts/verify-deployment.sh api-host         [host]        default: api.taptime.mt (M11 API-13a)
#   scripts/verify-deployment.sh redirect-hosts   [base host] [redirect host...]
#                                                 default: taptime.mt tappa.everva.com.tr www.taptime.mt (T261)
#   scripts/verify-deployment.sh all              [host] [ns] [operator host] [api host]
#   scripts/verify-deployment.sh kubeconfig-server [host] [port] default: 10.43.0.1 443 (T134)
#   scripts/verify-deployment.sh tailnet          [host] [port]  default: 10.43.0.1 443 (T134)
#   scripts/verify-deployment.sh pull-secret      [ns] [name] [registry]
#                                                 default: tappa harbor-pull registry.everva.com.tr (OPS-2)
#
# The two T134 modes are PREFLIGHTS of the deploy's way into the cluster, which is the
# tailnet (the API's public :6443 is closed): kubeconfig-server reads the written
# kubeconfig OFFLINE and refuses any server but the tailnet address, a proxy or a skipped
# certificate check; tailnet measures what the runner joined the tailnet as and whether a
# TCP connection to the API gets through. `all` runs kubeconfig-server (OPS-1: it is offline,
# and it says whether the kubeconfig `all` itself is about to use for the operator-surface and
# db-role reads names the tailnet address, directly and with a verified certificate -- on an
# operator's machine whose current context is another cluster it is the line that says so).
# `all` does NOT run tailnet, on purpose: that gate passes only for a device tagged tag:ci,
# i.e. the deploy runner, and an operator's own device joins as the operator's user -- so
# from anywhere `all` is run by hand it would be a VIOLATION every time, and a gate that is
# always red teaches its reader to skip it. Whether the API is reachable from there is said
# by the operator-surface and db-role reads (UNCHECKED when kubectl cannot connect).
#
# The two operator modes are backlog T119's (deploy/README.md, "Uygulandı: K2"):
# operator-surface is a PREFLIGHT that decides whether 41-operator-ingress.yaml may be
# applied, operator-host the post-rollout probe of what that host serves -- judged against
# the preflight's word, which is why it takes it first. The cloudflare
# mode is run once per host by the deploy; `all` runs every gate, the cloudflare one on
# both hosts. api-host is the integration API's post-rollout probe (M11 API-13a); the
# deploy runs it on its own step, and since OPS-1 `all` runs it too (an operator checking
# the deployment by hand used to see no line about the API host at all). redirect-hosts is the
# two legacy hosts' post-rollout probe (T261): each must answer with the application's 301 to the
# base URL, path and query kept, and not through Cloudflare; the deploy runs it on its own step and
# `all` runs it too.
#
# pull-secret is OPS-2's PREFLIGHT of the registry credential both pod specs name
# (secret/harbor-pull, the operator's): it exists, is a dockerconfigjson and holds a
# credential for the registry -- nothing of it printed. The deploy runs it before anything
# but the namespace is applied, and `all` runs it too.
#
# 🔴 THE `pull-credential` MODE WAS REMOVED (M8-02 FAZ D). Its whole subject was
# `secret/ghcr` -- it printed that Secret's managedFields timestamps beside the server
# pods' start times so an operator could tell whether a running pod would survive a
# restart under the kubelet's pull credential verification.
#
# WHY IT WENT, STATED AS A CONDITION RATHER THAN AS A FACT ABOUT TODAY -- because the
# unconditional version of this paragraph was WRONG when it was written, and the file
# it belongs to is the last place that should carry a stale claim:
#
#   ONCE a cluster pulls both images anonymously (a public repository, no
#   imagePullSecrets), no credential is recorded, so nothing can expire or be
#   overwritten and this mode would print "UNREADABLE -- no evidence printed" on every
#   healthy cluster forever -- a diagnostic alarming about a condition that cannot
#   arise, which is the shape this card keeps paying for.
#
#   WHILE a cluster still pulls with a credential, the condition IS live, and what this
#   mode used to print has to be read by hand. deploy/README.md carries the two
#   commands under "Olay müdahalesi" (secret/ghcr managedFields times vs server pod
#   start times) and states the rule: a pod that started BEFORE the newest write cannot
#   restart. The cure is a fresh, successful deploy.
#
#   SINCE OPS-2 the pods pull WITH a credential again (private Harbor, harbor-pull), but
#   the writer that made the condition live is gone: CI writes no Secret, and harbor-pull
#   changes only when the operator rotates the robot. deploy/README.md, operator step 4,
#   says how to rotate so that no running pod needs the old value.
#
# 🔴 WHICH OF THE TWO A GIVEN CLUSTER IS IN IS NOT ANSWERED HERE. The single record,
# with the command that measures it, is deploy/README.md, "Elle deploy / rollback".
#
# 🔴 WHY THIS IS A FILE. Twice in this task a gate written directly into
# .github/workflows/deploy.yml was wrong in a way that only running it could reveal:
# first an awk field-split that made the image gate fail on every run, then a shell
# heredoc at column 0 inside a YAML block scalar that made the whole workflow
# unparseable (`could not find expected ':' while scanning a simple key`). Both were
# caught by pointing a parser or a shell at them -- which is precisely what a gate
# embedded in YAML cannot have done to it. Same reasoning as scripts/verify-image.sh.
set -euo pipefail

mode=${1:?usage: verify-deployment.sh <cloudflare|operator-surface|operator-host|api-host|redirect-hosts|db-role|all|kubeconfig-server|tailnet|pull-secret> [host] [namespace]}

# CF_OUTCOME records WHICH of the three things happened, because the return code
# cannot: this gate returns 0 both when the host is clean AND when the name does not
# resolve (a legitimate first-deploy state that must not stop a deploy), and returns 1
# both for a proxied host AND for an unreachable one. Those return codes are the
# `cloudflare` mode's contract and .github/workflows/deploy.yml depends on them, so
# they are unchanged; `all` reads this variable instead of guessing from the code.
CF_OUTCOME=unchecked
check_cloudflare() {
  local host=${1:-taptime.mt} headers
  # 🔴 A GATE RATHER THAN A LINE IN A RUNBOOK, BECAUSE THE DEFAULT IS THE WRONG ONE.
  # A NEW A record in Cloudflare defaults to PROXIED, and toggling a zone's proxy back
  # on is a one-click regression. taptime.mt's records were created DNS-only (grey
  # cloud) at cutover, but "created correct once" is not "stays correct", which is why
  # this is an exit code and not a note. The single most likely operator mistake — a
  # proxied primary — produces a deployment that looks completely healthy and in which:
  #   - §5's proof of place can never be true for anybody -- ingress-nginx runs with
  #     an EMPTY ConfigMap, so use-forwarded-headers is false and nginx REPLACES
  #     X-Forwarded-For with $remote_addr, which would be a Cloudflare edge address;
  #   - the panel's per-address login budget (120/10 min, backlog T30) collapses onto
  #     a handful of edge addresses shared by every customer;
  #   - a venue configured with a Cloudflare range would stamp "network proof of
  #     place" onto every tap on earth, into an immutable row (the mirror of T40).
  # None of that raises an alert anywhere, which is what makes it worth an exit code.
  #
  # ⚠️ THE OPERATOR HOST (ops.taptime.mt) IS GATED TOO, FOR ITS OWN REASON (T119). It
  # takes no tap, but with K4 decided as NO source-address list (2026-10-14) the
  # operator's sign-in is held by internal/operatorauth's PER-ADDRESS budgets (flood 300,
  # work 20, enrollment 3 per 10 min; read from limits.go, not measured through a proxy)
  # -- and behind a proxy every caller is one of a handful of edge addresses, so a
  # stranger who spends them through the same edge has the operator refused for the
  # rest of the window. A DNS-only record keeps each key the caller's own. The deploy
  # runs this mode once per host.
  # 🔴 A FAILED curl IS NOT ONE OUTCOME, AND TREATING IT AS ONE MADE THIS GATE
  # FAIL-OPEN (audit B5). The earlier version warned and returned 0 on ANY curl
  # error, while its message named a single cause ("the DNS record does not exist
  # yet"). A 20-second timeout on a busy runner, a transient TLS error or a
  # connection refused would all have been waved through as "first deploy" — a gate
  # that passes when it cannot see is not a gate.
  #
  # curl's exit code separates them: 6 is "could not resolve host", which is the one
  # state a first deploy is legitimately in. Everything else means the name DOES
  # resolve and we still could not get an answer, and that has to be loud, because an
  # unanswered check cannot distinguish a proxied host from a healthy one.
  #
  # 🔴 -k IS DELIBERATE, AND IT IS WHAT MAKES THE GATE ANSWER THE QUESTION IT ASKS.
  # The question is "is this host PROXIED by Cloudflare", and the only signal for that
  # is the cf-ray header below — certificate validity is orthogonal. The two states
  # this gate must tell apart both PRESENT A CERTIFICATE: a proxied host serves a valid
  # Cloudflare edge cert (plus cf-ray); a DNS-only origin serves whatever it has. On a
  # controlled zone the record is created DNS-only BEFORE the first deploy (so HTTP-01
  # can resolve it), which means that between the record and the ingress apply the
  # origin answers with ingress-nginx's self-signed default ("Fake Certificate").
  # Verifying that cert would turn the CORRECT state — DNS-only, cert pending — into a
  # curl exit 60 and a false failure, which is exactly what aborted the taptime.mt
  # cutover once. -k accepts the origin's cert so the header check can run; a proxied
  # host still shows cf-ray under -k, and a genuinely unreachable origin still fails
  # the rc check below (connection refused, timeout — every code except a cert error).
  local rc=0
  headers=$(curl -sSI -k --connect-timeout 10 --max-time 20 "https://${host}/healthz" 2>&1) || rc=$?
  if (( rc == 6 )); then
    CF_OUTCOME=unchecked
    echo "::warning::${host} does not resolve. If this is the first deploy that is expected: create an A record to 144.76.158.60 with the proxy OFF (grey cloud), then re-run. Nothing about Cloudflare could be checked."
    return 0
  fi
  if (( rc != 0 )); then
    CF_OUTCOME=unchecked
    echo "::error::${host} resolves but https could not be reached (curl exit ${rc}). This gate cannot tell a proxied host from a healthy one when it gets no answer, so it fails rather than passing blind. Output: ${headers}" >&2
    return 1
  fi
  if grep -qi '^cf-ray:' <<<"$headers"; then
    CF_OUTCOME=violation
    echo "::error::https://${host} is served THROUGH CLOUDFLARE (cf-ray present). Every client will resolve to a Cloudflare edge address: proof-of-place is dead, the panel login budget collapses to one key for all customers, and tap records will claim network evidence they do not have; on the operator host every per-address sign-in budget is shared with strangers. Set the DNS record to 'DNS only' (grey cloud) — deploy/k8s/40-ingress.yaml carries the measurements." >&2
    grep -iE '^(server|cf-ray):' <<<"$headers" >&2 || true
    return 1
  fi
  CF_OUTCOME=pass
  echo "cloudflare: not proxied — the origin answers directly"
  # 'HTTP/' and not 'HTTP:' -- the status line is "HTTP/2 200", with no colon after
  # HTTP, so the previous pattern ^(HTTP|...): could never match it and the one line
  # that says WHICH response was inspected was silently missing from every run.
  # Measured against the live host: only strict-transport-security printed.
  grep -iE '^(HTTP/|server:|strict-transport-security:)' <<<"$headers" || true
}

# operator-surface prints ONE WORD on stdout -- `on` or `off` -- and nothing else goes to
# stdout: .github/workflows/deploy.yml reads it as `surface=$(...)`. Every message goes
# to stderr (GitHub reads its annotations from there too).
check_operator_surface() {
  local ns=${1:-tappa} size objects
  # 🔴 WHY (backlog T119, measured by T112's builder). 41-operator-ingress.yaml sends the
  # operator host to the SAME Service as taptime.mt, and the application refuses the
  # customer routes on that host only when TAPPA_OPERATOR_HOST is set:
  # internal/httpx/router.go mounts operatorHostOnly only then (the CONTROL rows of
  # TestOperatorHostOnly_EveryEscapeAttemptLandsOnOneSide). Without it the host is a
  # second, ungated origin of the customer product -- 40-ingress.yaml's "EXACTLY ONE HOST
  # SERVES THE APP", broken. The deploy therefore applies 41 only on `on`:
  #
  #   on         tappa-secrets carries TAPPA_OPERATOR_HOST with more than 0 bytes. The
  #              deploy applies 41 AFTER the rollout wait, so every pod the host can reach
  #              started with it (and booted: config.Load refuses a partial set of the four
  #              keys, and a value that is not a host name).
  #   off        the key is absent or 0 bytes, and 41's two objects do not exist: 41 is not
  #              applied (a fresh cluster before OP-7 step 3; a closed surface).
  #   VIOLATION  the key is absent or 0 bytes but the objects exist -- the deploy identity
  #              cannot delete them (01-rbac.yaml: no `delete` on ingresses). Exit 1, and
  #              the deploy runs this BEFORE anything is applied, so a pod that still
  #              carries the gate (its environment is read at start) is not replaced by one
  #              that does not.
  #   UNCHECKED  a read failed, or describe's output is not the shape parsed below. Exit 2.
  #
  # 🔴 NO VALUE OF THE SECRET IS READ -- A CLASS REMOVED, NOT A DEFENCE (T119, 2nd round).
  # The Secret holds TAPPA_TAG_KEK (CLAUDE.md §4.7), this repository is public and so are
  # its Actions logs. `kubectl describe secret` prints key names and byte counts BY DESIGN:
  # k8s.io/kubectl v0.35.4, pkg/describe describeSecret writes "KEY:\tN bytes" for every
  # key (the one exception, the `token` key of a service-account-token Secret, is not this
  # Opaque Secret's) and skips the last-applied annotation; run in a scratch module against
  # a fake clientset with marker values, the output carried no marker and the describer
  # made ONE call, `get secrets` -- no event list. The command's own lookup is a GET too,
  # and a NotFound would fall back to LISTING secrets, which this identity cannot (fail
  # closed, UNCHECKED). So the verb is the `get` on tappa-secrets 01-rbac.yaml already
  # grants. Even so, describe's stdout is never put in a shell variable or printed: it goes
  # straight into awk, which prints a number or "unreadable".
  #
  # ⚠️ DATED NOTE, KEPT AS THE REASON (2026-10-14, round 1): this gate first read the value
  # through `-o go-template` and compared it with the operator host inside kubectl. Measured
  # against k8s.io/cli-runtime v0.35.4's GoTemplatePrinter: on a template EXECUTION error
  # that printer writes the WHOLE OBJECT -- every value of the Secret, base64 -- to stdout.
  # The script never printed it, but one edit (`set -x`, an `echo`) would have published
  # every secret; reading no value removes that. Held by a WHITELIST, not a list of bad
  # spellings (round 4): every kubectl line of this file and of deploy.yml that names a
  # secret, in any case or quoting, must be one of the listed lines
  # (TestVerifyDeployment_NothingReadsTheSecretsValues), and every branch of every mode, run
  # against a stub kubectl, makes no secret call but this describe
  # (TestVerifyDeployment_EveryBranchTouchesTheSecretOnlyByDescribe).
  #
  # ⚠️ COUNTED LIMIT: A KEY THAT NAMES ANOTHER HOST LOOKS LIKE `on` HERE. Without its value
  # this gate cannot tell whether TAPPA_OPERATOR_HOST is ops.taptime.mt, and a length is not
  # an equality (no half check is made). The application would then gate that other host
  # and serve the customer product on ops.taptime.mt -- which operator-host, after the
  # rollout, answers as a 2xx: VIOLATION.
  if ! size=$(kubectl -n "$ns" describe secret tappa-secrets | awk '
      data != 2 && $0 == "Data" { data = 1; next }
      data == 1 { data = ($0 == "====") ? 2 : 0; next }
      data == 2 && $1 == "TAPPA_OPERATOR_HOST:" {
        if (NF == 3 && $2 ~ /^[0-9]+$/ && $3 == "bytes") n = $2; else bad = 1
      }
      END {
        if (data != 2 || bad) print "unreadable"
        else if (n == "") print 0
        else print n + 0
      }'); then
    echo "::error::operator-surface: secret/tappa-secrets could not be described, so NOTHING was decided." >&2
    return 2
  fi
  case $size in
    '' | *[!0-9]*)
      echo "::error::operator-surface: kubectl describe secret did not print the Data section in the shape this gate parses (a 'KEY: N bytes' line per key), so NOTHING was decided. Its output is not shown." >&2
      return 2
      ;;
  esac
  if ! objects=$(kubectl -n "$ns" get ingress tappa-operator tappa-operator-legal --ignore-not-found -o name); then
    echo "::error::operator-surface: the operator host's two Ingresses could not be read, so whether they outlive the surface is unknown. NOTHING was decided." >&2
    return 2
  fi
  if (( size > 0 )); then
    echo "operator-surface: on -- TAPPA_OPERATOR_HOST is set in secret/tappa-secrets; the deploy applies 41-operator-ingress.yaml after the rollout wait" >&2
    echo on
    return 0
  fi
  if [[ -n $objects ]]; then
    echo "::error::operator-surface: TAPPA_OPERATOR_HOST is absent or empty in secret/tappa-secrets, so the application does not refuse the customer routes on the operator host -- and its two Ingresses still route it there: a second, ungated origin of the customer product. Delete them with a cluster-admin kubeconfig (this identity cannot): kubectl -n ${ns} delete ingress tappa-operator tappa-operator-legal -- deploy/README.md, operator surface runbook, 'Geri alma'. Nothing has been applied." >&2
    return 1
  fi
  echo "::notice::operator-surface: off -- TAPPA_OPERATOR_HOST is absent or empty in secret/tappa-secrets and the operator host has no Ingress, so 41-operator-ingress.yaml is not applied. After OP-7 step 3, re-run the deploy (deploy/README.md)." >&2
  echo off
}

# OH_OUTCOME is operator-host's word, for CF_OUTCOME's reason: exit 0 is both a pass and
# an unresolvable name, exit 1 both a violation and an unreachable host.
OH_OUTCOME=unchecked
check_operator_host() {
  local surface=${1:-} host=${2:-ops.taptime.mt} headers status location rc try=0 tries interval
  # 🔴 THE END STATE, FROM OUTSIDE (T119). operator-surface decides from the Secret's key
  # sizes; this asks the host itself, after the rollout, whether it serves the customer
  # product. It sees what the sizes cannot say: a TAPPA_OPERATOR_HOST that names ANOTHER
  # host (operator-surface reads no value, so it says `on`), pods started with another
  # environment (a re-run of the same commit rolls nothing out, so the running pods keep
  # the environment they started with), or something else routing the name. It REPORTS --
  # it runs after the apply and cannot undo it; the preflight is the gate that runs first.
  #
  # 🔴 THE PROBE IS `/`, NOT /healthz, AND THAT IS MEASURED (2026-10-14, from outside,
  # read-only curl): this cluster's ingress-nginx answers /healthz for a name NO Ingress
  # routes with 200 (text/html, empty body -- the controller's default server), the same
  # status the ungated application gives. `/` separates the three states:
  #   ungated application  200  the landing page (HEAD / is 200:
  #                             TestMarketing_AnswersHeadWithNoBodyAndTheSameHeaders)
  #   gated application    303  Location /operator (the "the bare root, HEAD" row of
  #                             TestOperatorHostOnly_EveryEscapeAttemptLandsOnOneSide)
  #   not routed           404  the controller's default server
  # Measured: taptime.mt -> 200 · ops.taptime.mt -> 303 /operator · an unrouted name
  # (curl --resolve to the origin) -> 404.
  #
  # 🔴 WHAT PASSES DEPENDS ON THE SURFACE WORD ($1, the preflight's `on`/`off`), AND THAT IS
  # THE 3RD ROUND'S FIX. A 404 is "not routed", and right after the deploy creates 41 for
  # the first time the controller has not configured it yet -- ingress-nginx picks up a new
  # Ingress ASYNCHRONOUSLY -- so a single try that passed a 404 would pass exactly the run
  # this probe exists for: the one in which 41 first routes the name (a key naming another
  # host, a re-run whose pods kept an old environment). So:
  #   on       only the gate's 303 to /operator passes. A 404 is retried -- TRIES tries,
  #            INTERVAL seconds apart (18 x 5 s, about 90 s) -- and is UNCHECKED and red
  #            when they run out. A 2xx is a VIOLATION at once, on any try.
  #   off      a 404 passes, and so does a name that does not resolve (nothing serves it by
  #            name); a 2xx is a VIOLATION.
  #   (none)   `all` after an operator-surface that gave no word: only a 2xx is judged (a
  #            VIOLATION); everything else is UNCHECKED.
  # Any other answer is UNCHECKED and red: an answer this gate does not know is not a pass.
  # WHY 18 x 5 s (reasoned, not measured in the cluster): ingress-nginx rate-limits its
  # configuration syncs (--sync-rate-limit, documented default 0.3 per second: one sync per
  # ~3.3 s) and reloads after each; 5 s is longer than one sync period, so every try can
  # see a new configuration, and 90 s is some 27 periods -- long enough for a busy shared
  # controller, short against the job's 30-minute timeout. The two numbers can be set
  # through the environment (OPERATOR_HOST_PROBE_TRIES, OPERATOR_HOST_PROBE_INTERVAL) so the
  # tests run without waiting; the deploy sets neither.
  #
  # The cloudflare gate's dictionary otherwise: curl exit 6 (the name does not resolve) is
  # exit 0 with a warning -- UNCHECKED, except with the surface off -- and every other curl
  # failure UNCHECKED with exit 1; -k for the same reason (a certificate not yet issued is not
  # this gate's question).
  tries=${OPERATOR_HOST_PROBE_TRIES:-18}
  interval=${OPERATOR_HOST_PROBE_INTERVAL:-5}
  if ! [[ $tries =~ ^[1-9][0-9]*$ && $interval =~ ^[0-9]+$ ]]; then
    OH_OUTCOME=unchecked
    echo "::error::operator-host: OPERATOR_HOST_PROBE_TRIES must be a positive whole number and OPERATOR_HOST_PROBE_INTERVAL a whole number of seconds. Nothing was checked." >&2
    return 1
  fi
  case $surface in on | off) ;; *) surface= ;; esac
  while :; do
    try=$((try + 1))
    rc=0
    headers=$(curl -sSI -k --connect-timeout 10 --max-time 20 "https://${host}/" 2>&1) || rc=$?
    if (( rc == 6 )); then
      if [[ $surface == off ]]; then
        OH_OUTCOME=pass
        echo "operator-host: ${host} does not resolve and the surface is off -- nothing serves it by name"
        return 0
      fi
      OH_OUTCOME=unchecked
      echo "::warning::${host} does not resolve, so what it serves could not be checked. Expected before its record exists; nothing can reach it by name either."
      return 0
    fi
    if (( rc != 0 )); then
      OH_OUTCOME=unchecked
      echo "::error::${host} resolves but https could not be reached (curl exit ${rc}). Without an answer this gate cannot tell a gated server from an ungated one, so it fails rather than passing blind. Output: ${headers}" >&2
      return 1
    fi
    # The LAST status line and Location (no -L, so one response; a proxy preamble would come
    # first). awk rather than grep: a header that is absent must not trip `set -e`.
    status=$(awk '$1 ~ /^HTTP\// {s = $2} END {print s}' <<<"$headers" | tr -d '\r')
    location=$(awk 'tolower($1) == "location:" {v = $2} END {print v}' <<<"$headers" | tr -d '\r')
    case $status in
      2[0-9][0-9])
        OH_OUTCOME=violation
        echo "::error::https://${host}/ answered ${status}: the application serves the CUSTOMER product on the operator host, because its operator-host gate (operatorHostOnly) is not mounted for this name -- a second, ungated origin (40-ingress.yaml, EXACTLY ONE HOST SERVES THE APP). Delete the operator host's two Ingresses with a cluster-admin kubeconfig, or set TAPPA_OPERATOR_HOST to this host and restart the pods (deploy/README.md, the K2 section of the operator accounts runbook)." >&2
        return 1
        ;;
    esac
    if [[ $surface == on && $status == 303 && $location == /operator ]]; then
      OH_OUTCOME=pass
      echo "operator-host: ${host} answers / with 303 to /operator -- the application's operator-host gate (try ${try})"
      return 0
    fi
    if [[ $surface == off && $status == 404 ]]; then
      OH_OUTCOME=pass
      echo "operator-host: ${host} answers / with 404 -- not routed to the application, as the surface is off"
      return 0
    fi
    if [[ $surface == on && $status == 404 ]] && (( try < tries )); then
      sleep "$interval"
      continue
    fi
    break
  done
  OH_OUTCOME=unchecked
  if [[ $surface == on && $status == 404 ]]; then
    echo "::error::https://${host}/ answered 404 on all ${tries} tries, ${interval} s apart: the surface is on and 41-operator-ingress.yaml was applied, but the name does not reach the application -- the controller has not configured it in time, or the Ingress is missing. UNCHECKED: the one run in which this probe matters most was not observed." >&2
  elif [[ -z $surface ]]; then
    echo "::error::https://${host}/ answered '${status:-no status line}'${location:+ with Location ${location}}, and there is no surface word (on or off) to judge it against: only a 2xx is a verdict without one. UNCHECKED." >&2
  else
    echo "::error::https://${host}/ answered '${status:-no status line}'${location:+ with Location ${location}} with the surface ${surface}: that is neither what passes (on: the gate's 303 to /operator; off: a 404) nor the customer product's 2xx. This gate does not pass an answer it does not know." >&2
  fi
  return 1
}

# The db-role gate's Job (deploy/k8s/36-db-role-check-job.yaml): its name, its one container, and
# the two marker rows its SQL prints, each only if the statement before it ran (ON_ERROR_STOP).
# They are spelled in both files; TestPackaging_TheDBRoleCheckJobRunsTheGatesSQL pins the pair.
DB_ROLE_JOB="tappa-db-role-check"
DB_ROLE_CONTAINER="db-role"
DB_ROLE_MARK_OFFENDERS="db-role-check:offender-query-ran"
DB_ROLE_MARK_SUMMARY="db-role-check:summary-query-ran"
# How long the gate waits for the Job: 36 polls 5 s apart (180 s), past the Job's own
# activeDeadlineSeconds (150), so a Job that cannot finish is reported as failed by the API
# server rather than cut short here. The stub sleep in the tests makes the polls instant.
DB_ROLE_JOB_POLLS=36

# db_role_unrun prints the one shape every "could not check" answer of this gate takes, and the
# check Job's log after it when there is one: the log is psql's and the container's own
# messages, which carry no value of the DSN (36-db-role-check-job.yaml never prints it).
db_role_unrun() {
  local what=$1
  echo "::error::db-role: ${what}, so NOTHING was checked. This is not a pass." >&2
  if [[ -n ${2:-} ]]; then
    printf '%s\n' "--- the check Job's log ---" "$2" >&2
  fi
}

check_db_role() {
  local ns=${1:-tappa} manifest rc=0
  # 🔴 WHAT THIS COVERS THAT internal/config CANNOT. config.Load refuses only the
  # case where the application DSN and the migration DSN are EQUAL. If somebody types
  # the owner DSN into the application's variable *alone* -- a plausible slip in
  # Infisical, where the two values sit next to each other -- nothing in the product
  # objects, and RLS is void from that moment: tappa_owner is initdb's bootstrap
  # SUPERUSER and bypasses every policy unconditionally. Measured: `rolbypassrls`,
  # `current_user` and `session_user` appear ZERO times in production code, so the
  # process itself cannot notice.
  #
  # (The migration variable is not spelled out anywhere in this file on purpose:
  # redline R5 reads that name under scripts/ as "the application connects with the
  # migration role", which is the correct default. scripts/seed.sh avoids it for the
  # same reason and says so. The check Job's manifest, under deploy/, names it.)
  #
  # The database can. Every pooled connection appears in pg_stat_activity under the
  # role that opened it, and a NETWORK connection (client_addr not null) at this
  # point in a deploy is the server: the migration Job has completed and its connection
  # is gone.
  #
  # 🔴 THE QUERY RUNS FROM A SHORT-LIVED JOB NOW, OVER THE NETWORK, AND THAT IS WHY IT
  # EXCLUDES ITS OWN pid (2026-12-11). It used to be a `kubectl exec` psql inside
  # statefulset/tappa-postgres, which arrived over the unix socket (client_addr null) and so
  # could not accuse itself. Since the server plan's Faz 2 the database is db1
  # (10.0.0.20:5432) and the StatefulSet is gone, so there is no pod to exec into: the
  # SQL runs in deploy/k8s/36-db-role-check-job.yaml, which connects as the owner -- a
  # NETWORK connection under tappa_owner, exactly what the offender query looks for. Both
  # queries run in ONE session and carry `pid <> pg_backend_pid()`, which removes that one
  # connection and nothing else (a second session could still see the first one's exiting
  # backend, hence one session). Measured 2026-12-11 against a postgres:17-alpine server,
  # the Job's container run as uid 65532 with a read-only root: alone, no offender; with
  # another tappa_owner connection open from a second container, exactly that one
  # ("tappa_owner from <its address>"), the Job's own absent.
  #
  # ⚠️ THAT SENTENCE USED TO SAY "can ONLY be the server", AND M8-02 FAZ C MADE IT
  # SLIGHTLY LESS TRUE (2026-08-16). Both pod specs now carry a wait-for-postgres
  # initContainer that opens a TCP connection to 5432 and sends a startup packet
  # naming tappa_owner, so a network connection under that role is no longer proof
  # of a misconfigured server. It does NOT misfire today and the reason is timing,
  # not luck: an initContainer must terminate before its pod's main container is
  # created, and this gate runs after `kubectl rollout status` has already reported
  # the new pod Ready — so every such connection is long closed, and pg_stat_activity
  # only lists LIVE backends (pg_isready never authenticates either, and a backend with
  # no user yet is not matched by NOT IN). The check Job's own pg_isready wait has closed
  # before its psql starts. The narrower true statement is therefore: at this point a
  # live network connection under a non-tappa_app role, other than the check's own,
  # should not exist. Anything that makes this gate run EARLIER (or any workload that
  # holds a tappa_owner connection open to db1's tappa database) breaks that, and this
  # note is where to start looking.
  #
  # ⚠️ IT IS A DEPLOY-TIME GATE, NOT A RUNTIME ONE. It cannot catch a value changed
  # after the deploy. The in-process check is a counted limit; see the M8-02 card.
  #
  # 2026-10-09: the operator surface (M10 OP-7, ADR 0020/0021) went live, and the
  # running server now ALSO holds a pool as tappa_operator -- NOSUPERUSER,
  # NOBYPASSRLS, owner of nothing, allowed only EXECUTE on the op_* functions (CLAUDE.md
  # §4.5's one deliberate exception). That connection is by design, so the allowed set
  # is exactly these two roles; tappa_owner, a superuser or any other role is still a
  # violation. The first deploy after OP-7 failed this gate on tappa_operator alone
  # (deploy run 37898970535; pg_stat_activity: tappa_app 1, tappa_operator 1).
  #
  # THE SQL AND THE PASSWORD LIVE IN THE JOB'S MANIFEST. The offender query (the old one plus
  # the pid clause), then a marker row, then the summary (likewise), then a second marker row;
  # its header says how the owner DSN reaches psql without the password ever being an
  # argument or a log line (CLAUDE.md §4.7) -- this file never sees it.
  #
  # 2026-11-17 (ADR 0048): two more roles connect BY DESIGN -- tappa_readonly and tappa_readwrite,
  # a person's access through `kubectl port-forward pod/tappa-postgres-0` with the tappa-viewer
  # identity (deploy/k8s/02-viewer-rbac.yaml). A port-forward ends inside the database pod's own
  # network namespace, so the server sees those sessions from LOOPBACK -- measured on production:
  # inet_client_addr() = 127.0.0.1 for both roles through the tunnel. They are accepted from
  # loopback ONLY. The server pod reaches the database over the pod network (10.42.0.0/16), never
  # over this pod's loopback, so if somebody put one of these BYPASSRLS roles into the server's
  # DSN, its connection would still arrive from a pod address and still fail this gate. Without
  # the exception, a person holding a psql session open during a deploy failed it. Since the gate moved into the
  # check Job (deploy/k8s/36-db-role-check-job.yaml), the exception is that manifest's offender query (Q13-S2's merge
  # of ops-scoped-leave-work).
  #
  # 🔴 -v ON_ERROR_STOP=1 IS WHAT MAKES THIS A GATE AT ALL, AND ITS ABSENCE WAS THE
  # THIRD INSTANCE OF THE DEFECT THIS FILE'S OWN HEADER DESCRIBES. Measured against a
  # real PostgreSQL 17.10, the same query text piped to psql on stdin:
  #   without ON_ERROR_STOP: "ERROR: column ... does not exist"  -> EXIT 0
  #   with    ON_ERROR_STOP: same error                          -> EXIT 3
  # psql reports a failed statement on stderr and still exits 0 unless told not to,
  # so if pg_stat_activity's shape or this role's permission on it ever changed, the
  # gate would compare NOTHING and report "every network connection is tappa_app" --
  # green, on no evidence. Healthy query measured both ways: exit 0. The Job keeps the
  # flag, and it is what makes the marker rows mean anything: a row is printed only if
  # every statement before it ran (measured 2026-12-11: a broken summary printed the
  # first marker, not the second, and the container exited 3).
  #
  # HOW THE ANSWER IS READ -- every path that is not a clean pass or a found offender is
  # "did not run" (exit 2), never a pass:
  #   delete the previous Job (--wait) · apply the manifest   either fails      -> 2
  #   poll .status.succeeded/.status.failed, 36 x 5 s          neither by then   -> 2
  #   the pod's container exit code (exactly one pod, terminated, named db-role)
  #                                                            unreadable        -> 2
  #   its log (kubectl logs job/... -c db-role)                unreadable        -> 2
  #   no first marker (the offender query never completed)                       -> 2
  #   any non-empty line before the first marker -- an offender row, or anything
  #     the container said in their place (fail closed)                          -> 1
  #   no second marker (the summary did not run)                                 -> 2
  #   both markers but an exit code other than 0 (a result its code contradicts) -> 2
  #   both markers, exit 0, nothing before the first                             -> 0
  # The Job is deleted again whatever the answer (best effort; ttlSecondsAfterFinished is
  # the backstop). `all`, run by hand, therefore CREATES this Job in the namespace too --
  # with the operator's kubeconfig, the same Job the deploy creates.
  manifest="$(dirname "${BASH_SOURCE[0]}")/../deploy/k8s/36-db-role-check-job.yaml"
  if [[ ! -f $manifest ]]; then
    db_role_unrun "the check Job's manifest (deploy/k8s/36-db-role-check-job.yaml) is not beside this script"
    return 2
  fi
  # A Job's pod template is immutable and the name is fixed (30-migrate-job.yaml's reason), so
  # the previous one is removed rather than applied over. --wait makes the delete synchronous.
  if ! kubectl -n "$ns" delete job "$DB_ROLE_JOB" --ignore-not-found --wait=true >&2; then
    db_role_unrun "the previous check Job (job/${DB_ROLE_JOB}) could not be deleted"
    return 2
  fi
  if ! kubectl -n "$ns" apply -f "$manifest" >&2; then
    db_role_unrun "the check Job (job/${DB_ROLE_JOB}) could not be created"
    return 2
  fi
  db_role_read "$ns" || rc=$?
  kubectl -n "$ns" delete job "$DB_ROLE_JOB" --ignore-not-found --wait=false >/dev/null 2>&1 || true
  return "$rc"
}

# db_role_read waits for the check Job, reads its container's exit code and log, and judges
# them (check_db_role's table). Its own function so that check_db_role deletes the Job on
# every one of its returns.
db_role_read() {
  local ns=$1 state code logs line offenders='' summary='' m1=0 m2=0 try=0
  local code_re="^${DB_ROLE_CONTAINER}=([0-9]+);$"
  # ⚠️ NOT `kubectl wait --for=condition=complete`: it waits for a condition a failed Job
  # never reaches (the migration step's note), and here a FAILED Job is an expected answer --
  # the container exits non-zero when a statement fails. Both counts are polled.
  while :; do
    try=$((try + 1))
    state=$(kubectl -n "$ns" get job "$DB_ROLE_JOB" -o jsonpath='{.status.succeeded}/{.status.failed}' 2>/dev/null) || state=
    case $state in
      [1-9]*/* | */[1-9]*) break ;;
    esac
    if (( try >= DB_ROLE_JOB_POLLS )); then
      logs=$(kubectl -n "$ns" logs "job/$DB_ROLE_JOB" -c "$DB_ROLE_CONTAINER" 2>/dev/null) || logs=
      db_role_unrun "the check Job (job/${DB_ROLE_JOB}) did not finish in ${DB_ROLE_JOB_POLLS} polls 5 s apart (state '${state}')" "$logs"
      return 2
    fi
    sleep 5
  done
  code=$(kubectl -n "$ns" get pod -l "job-name=$DB_ROLE_JOB" -o jsonpath='{range .items[*]}{range .status.containerStatuses[*]}{.name}={.state.terminated.exitCode};{end}{end}' 2>/dev/null) || code=
  if [[ ! $code =~ $code_re ]]; then
    db_role_unrun "the check Job finished but its container's exit code could not be read (want exactly one terminated ${DB_ROLE_CONTAINER} container, read '${code}')"
    return 2
  fi
  code=${BASH_REMATCH[1]}
  if ! logs=$(kubectl -n "$ns" logs "job/$DB_ROLE_JOB" -c "$DB_ROLE_CONTAINER" 2>/dev/null); then
    db_role_unrun "the check Job's log could not be read (its container exited ${code})"
    return 2
  fi
  while IFS= read -r line; do
    if (( m1 == 0 )); then
      if [[ $line == "$DB_ROLE_MARK_OFFENDERS" ]]; then m1=1; elif [[ -n $line ]]; then offenders+="$line"$'\n'; fi
    elif (( m2 == 0 )); then
      if [[ $line == "$DB_ROLE_MARK_SUMMARY" ]]; then m2=1; elif [[ -n $line ]]; then summary+="$line"$'\n'; fi
    fi
  done <<<"$logs"
  if (( m1 == 0 )); then
    db_role_unrun "the pg_stat_activity query did not run (the check Job's container exited ${code})" "$logs"
    return 2
  fi
  if [[ -n $offenders ]]; then
    echo "::error::a network connection to the tappa database is open as a role other than tappa_app or tappa_operator. RLS is not enforced for the schema owner, so tenant isolation is void for whatever opened it:" >&2
    printf '%s' "$offenders" >&2
    return 1
  fi
  # The summary is informational, but it runs as the same role against the same
  # view, so if it dies the offender query's clean result is no longer trustworthy
  # either. Failing here is CORRECT; failing SILENTLY is not -- measured before this
  # line existed, a broken summary killed the script with a bare exit 3 and no
  # explanation, which reads like a crash rather than a refusal.
  if (( m2 == 0 )); then
    echo "::error::db-role: the offender query passed but the summary query did not run, so this result is NOT trustworthy." >&2
    printf '%s\n' "--- the check Job's log ---" "$logs" >&2
    return 2
  fi
  if (( code != 0 )); then
    db_role_unrun "both queries printed their marker but the check Job's container exited ${code}; a result its own exit code contradicts is not one" "$logs"
    return 2
  fi
  printf '%s' "$summary"
  echo "db-role: every network connection to the database is tappa_app or tappa_operator (or tappa_readonly/tappa_readwrite over loopback)"
}

# check_api_host -- M11 API-13a: the integration API's host serves the API and nothing else, asked
# from OUTSIDE after the rollout (deploy/k8s/42-api-ingress.yaml routes the host only once every pod
# runs with TAPPA_API_HOST). Two questions, each a curl:
#
#   GET /v1/guide.md  must be 200 with text/markdown: the document is served without a key (API-12),
#                     so a 200 there proves the /v1 surface is mounted on THIS host -- the pod runs
#                     with TAPPA_API_HOST naming it (a pod without it answers /v1 with the router's
#                     404). A 404 is retried for about 90 s: ingress-nginx configures a just-created
#                     Ingress asynchronously. Anything else after the retries is a VIOLATION (exit 1).
#   GET /             must be 404: the Ingress routes /v1 alone, so the root is the controller's
#                     default backend (and, were it routed, apiHostOnly's 404). A 2xx or 3xx is the
#                     customer product answering on the API host -- a VIOLATION.
#
# -k, for the reason check_cloudflare gives: on the first deploy the certificate is being issued
# while this runs, and the origin answers with the controller's self-signed default; the question
# here is routing, not the certificate (deploy/README.md's deploy-day list checks the certificate
# without -k). A name that does not resolve (curl exit 6) is a WARNING and exit 0 -- the DNS record
# is the user's step and may come after the merge -- and any other curl failure is exit 2: an
# answer that never came is not a pass. It REPORTS: it cannot undo an apply.
# API_OUTCOME is api-host's word, for CF_OUTCOME's reason: its exit 0 is both a pass and a
# name that does not resolve yet (a warning), and `all` must not call the second a pass.
API_OUTCOME=unchecked
check_api_host() {
  local host=${1:-api.taptime.mt} rc out code ctype
  API_OUTCOME=unchecked
  for _ in $(seq 1 18); do
    rc=0
    out=$(curl -sS -k -o /dev/null --connect-timeout 10 --max-time 20 -w '%{http_code} %{content_type}' \
      "https://${host}/v1/guide.md" 2>&1) || rc=$?
    if (( rc == 6 )); then
      echo "::warning::${host} does not resolve. Create its A record to 144.76.158.60 with the proxy OFF (grey cloud), then re-run: the API host was not checked."
      return 0
    fi
    if (( rc != 0 )); then
      echo "::error::${host}: https could not be reached (curl exit ${rc}); the API host was NOT checked. Output: ${out}" >&2
      return 2
    fi
    code=${out%% *}
    ctype=${out#* }
    # Only a 404 is worth waiting for (the Ingress not picked up yet); any other answer is final.
    if [[ $code != 404 ]]; then
      break
    fi
    sleep 5
  done
  if [[ $code != 200 || $ctype != text/markdown* ]]; then
    echo "::error::https://${host}/v1/guide.md answered ${code} (${ctype}), want 200 text/markdown: the integration API is not served on its host (is TAPPA_API_HOST in the ConfigMap, and 42-api-ingress.yaml applied?)." >&2
    API_OUTCOME=violation
    return 1
  fi
  rc=0
  code=$(curl -sS -k -o /dev/null --connect-timeout 10 --max-time 20 -w '%{http_code}' "https://${host}/" 2>&1) || rc=$?
  if (( rc != 0 )); then
    echo "::error::${host}: the root could not be asked (curl exit ${rc}); the API host was NOT fully checked." >&2
    return 2
  fi
  if [[ $code != 404 ]]; then
    echo "::error::https://${host}/ answered ${code}, want 404: something other than the API answers on the API host -- the customer product must never be served there." >&2
    API_OUTCOME=violation
    return 1
  fi
  API_OUTCOME=pass
  echo "api-host: ${host} serves /v1 (guide 200 text/markdown) and 404 at its root"
}

# check_redirect_hosts -- backlog T261. Since T71 the two legacy hosts (tappa.everva.com.tr,
# www.taptime.mt; 43-redirect-ingress.yaml) reach the APPLICATION, which answers every request on
# them with a permanent redirect to TAPPA_BASE_URL that keeps the path and the query
# (internal/httpx/redirecthost.go). This asks each host, from outside and after the rollout, for
# `GET /activate?x=1` and passes exactly one answer: 301 with `location: https://<base>/activate?x=1`
# and no cf-ray. Measured 2026-11-11 (read-only curl): www.taptime.mt -> 301,
# location https://taptime.mt/activate?x=1, no cf-ray. tappa.everva.com.tr first gave the same 301
# and Location WITH cf-ray -- the zone's proxied wildcard answered for it (backlog T275); after the
# DNS-only A record to the origin was created the same day, both hosts pass (this mode, exit 0).
#
# What it sees that no test can: the live object still carrying the ingress-level
# permanent-redirect (a 301 to https://<base> with the path dropped -- 43's apply removes that
# annotation only through kubectl apply's three-way merge, which assumes the object was created by
# kubectl apply from 40; read, not measured), a pod that does not redirect the host (a 2xx: the
# customer product on a second origin, 40's "EXACTLY ONE HOST SERVES THE APP"), and a host served
# through Cloudflare (43's header: tappa.everva.com.tr MUST STAY DNS-ONLY, or cert-manager's HTTP-01
# challenge meets Cloudflare first; §5 is not at stake -- the redirect reads no client address).
#
#   pass       301 + the exact Location + no cf-ray.
#   VIOLATION  a 2xx, or cf-ray present -- at once, on any try (the 2xx is judged first, so a page
#              served through Cloudflare is reported as a page); a 404 or a 3xx with another
#              Location once the tries have run out (the path dropped among them); any other
#              answer -- a 5xx, no status line -- at once, it is not retried. Exit 1.
#   UNCHECKED  curl failed -- INCLUDING a name that does not resolve (exit 6): unlike the API and
#              operator hosts these names have existed since before T71, so no first-deploy state
#              excuses it, and an unanswered probe passes nothing. Exit 2.
# A 404 (the controller has not configured a just-applied Ingress yet; it does that
# asynchronously) and a 3xx with another Location (the previous configuration still loaded) are
# retried, 18 tries 5 s apart (about 90 s, as api-host and operator-host). The request is a GET
# (T261's wording; the application answers HEAD the same), -k for the cloudflare gate's reason: the
# certificate is not this gate's question. Every host is asked, whatever an earlier one answered.
# Exit code over the hosts: 1 if any VIOLATION, else 2 if any UNCHECKED, else 0.
RH_OUTCOME=unchecked
check_redirect_hosts() {
  local base=${1:-taptime.mt} hosts host want headers status location rc try word cf note violation=0 unchecked=0
  if (( $# > 1 )); then
    shift
    hosts=("$@")
  else
    hosts=(tappa.everva.com.tr www.taptime.mt)
  fi
  want="https://${base}/activate?x=1"
  for host in "${hosts[@]}"; do
    try=0
    word=
    while [[ -z $word ]]; do
      try=$((try + 1))
      rc=0
      headers=$(curl -sS -k -o /dev/null -D - --connect-timeout 10 --max-time 20 "https://${host}/activate?x=1" 2>&1) || rc=$?
      if (( rc != 0 )); then
        word=unchecked
        echo "::error::redirect-hosts: https://${host} could not be asked (curl exit ${rc}; 6 is a name that does not resolve). This legacy host has existed since before T71, so nothing excuses an unanswered probe: NOT checked. Output: ${headers}" >&2
        break
      fi
      # The LAST status line and Location, as operator-host reads them (awk: an absent header must
      # not trip `set -e`).
      status=$(awk '$1 ~ /^HTTP\// {s = $2} END {print s}' <<<"$headers" | tr -d '\r')
      location=$(awk 'tolower($1) == "location:" {v = $2} END {print v}' <<<"$headers" | tr -d '\r')
      cf=
      if grep -qi '^cf-ray:' <<<"$headers"; then cf=1; fi
      # The 2xx first, and cf-ray only after it: a page served on a redirect host is the graver
      # finding, and a proxy in front of it must not hide it behind a DNS remark (security audit,
      # T261 round 2).
      case $status in
        2[0-9][0-9])
          word=violation
          echo "::error::https://${host}/activate?x=1 answered ${status}: a redirect host SERVES A PAGE instead of redirecting -- a pod without the T71 redirect, or a configuration whose redirect list lacks this host. That is a second origin of the customer product (40-ingress.yaml, EXACTLY ONE HOST SERVES THE APP).${cf:+ It also came through Cloudflare (cf-ray present).}" >&2
          break
          ;;
      esac
      if [[ -n $cf ]]; then
        word=violation
        # Only the right redirect earns the remark that the proxy costs nothing but the
        # certificate; any other answer is named as it is.
        if [[ $status == 301 && $location == "$want" ]]; then
          note="The redirect itself is right and reads no client address, but"
        else
          note="That is not the redirect either (want 301 to ${want}), and"
        fi
        echo "::error::https://${host}/activate?x=1 answered '${status:-no status line}'${location:+ with Location ${location}} THROUGH CLOUDFLARE (cf-ray present). ${note} cert-manager's HTTP-01 challenge for this host now meets Cloudflare first (43-redirect-ingress.yaml: tappa.everva.com.tr MUST STAY DNS-ONLY). Give it a DNS-only (grey cloud) A record to the origin -- everva.com.tr's wildcard is proxied." >&2
        break
      fi
      if [[ $status == 301 && $location == "$want" ]]; then
        word=pass
        echo "redirect-hosts: ${host} answers /activate?x=1 with 301 to ${want} (try ${try})"
        break
      fi
      if [[ $status == 404 || $status == 3[0-9][0-9] ]] && (( try < 18 )); then
        sleep 5
        continue
      fi
      word=violation
      echo "::error::https://${host}/activate?x=1 answered '${status:-no status line}'${location:+ with Location ${location}} after ${try} try(s), want 301 to ${want}: the legacy deep link does not land on its page (a Location without the path is the ingress-level permanent-redirect still on tappa-redirects; deploy/README.md, \"T71\")." >&2
    done
    case $word in
      violation) violation=1 ;;
      pass) ;;
      *) unchecked=1 ;;
    esac
  done
  if (( violation )); then
    RH_OUTCOME=violation
    return 1
  fi
  if (( unchecked )); then
    RH_OUTCOME=unchecked
    return 2
  fi
  RH_OUTCOME=pass
}

# printable_address echoes its argument when it is shaped like a URL of an address and
# nothing more (letters, digits, and . : / [ ] -), and a placeholder otherwise: a server
# field could carry userinfo (a user name and password before an @), and this repository's Actions
# logs are public.
printable_address() {
  local re='^[][A-Za-z0-9.:/-]*$'
  if [[ $1 =~ $re ]]; then printf '%s' "$1"; else printf '%s' '<not shown: not an address>'; fi
}

# check_kubeconfig_server -- backlog T134. The cluster API's public :6443 is closed; the
# deploy reaches it only through the tailnet, at the kubernetes Service's address. So the
# kubeconfig the deploy just wrote must name exactly that server, reach it directly and
# verify its certificate:
#
#   server                    https://HOST:PORT, or https://HOST when PORT is 443, with or
#                             without one trailing "/". Anything else is a VIOLATION: the
#                             public IP (":6443 i/o timeout" four steps later), a look-alike
#                             (10.43.0.10, 10.43.0.1.nip.io), http://, a path.
#   proxy-url                 EMPTY. kubectl sends the API connection through it, so with
#                             one set the bearer token and every apply leave the runner for
#                             wherever it points -- not the tailnet. VIOLATION.
#   insecure-skip-tls-verify  EMPTY or false. true accepts any certificate on 10.43.0.1,
#                             i.e. the token is handed to whoever answers there. VIOLATION.
#
# It reads the CURRENT context's cluster (--minify), which is the one every later kubectl
# call uses: a kubeconfig whose first cluster is the tailnet one but whose current context
# names another is read as the other. Offline -- `kubectl config view` contacts nothing --
# and only three fields are asked for; the token and the CA are never read (config view
# redacts them in any case). A read that fails (no current context) is UNCHECKED, exit 2.
check_kubeconfig_server() {
  local host=${1:-10.43.0.1} port=${2:-443} server proxy insecure ok=0
  if ! server=$(kubectl config view --minify -o jsonpath='{.clusters[0].cluster.server}'); then
    echo "::error::kubeconfig-server: the kubeconfig's current context could not be read (kubectl config view --minify failed), so the server the deploy would talk to is unknown. Nothing in the cluster has been touched." >&2
    return 2
  fi
  if ! proxy=$(kubectl config view --minify -o jsonpath='{.clusters[0].cluster.proxy-url}') ||
    ! insecure=$(kubectl config view --minify -o jsonpath='{.clusters[0].cluster.insecure-skip-tls-verify}'); then
    echo "::error::kubeconfig-server: the current cluster's proxy-url or insecure-skip-tls-verify could not be read, so how the deploy would reach the API is unknown. Nothing in the cluster has been touched." >&2
    return 2
  fi
  case $server in
    "https://${host}:${port}" | "https://${host}:${port}/") ok=1 ;;
    "https://${host}" | "https://${host}/") [[ $port != 443 ]] || ok=1 ;;
  esac
  if (( ok != 1 )); then
    server=$(printable_address "$server")
    echo "::error::KUBE_CONFIG names the server '${server}', want https://${host}:${port}. The cluster API is reachable only through the tailnet (backlog T134); regenerate the kubeconfig with that server and the cluster CA (deploy/README.md, operator step 5). Nothing in the cluster has been touched." >&2
    return 1
  fi
  if [[ -n $proxy ]]; then
    echo "::error::KUBE_CONFIG's cluster sets proxy-url: kubectl would send the API connection, bearer token included, through that proxy instead of straight to https://${host}:${port} over the tailnet. Remove it (deploy/README.md, operator step 5). Nothing in the cluster has been touched." >&2
    return 1
  fi
  case $insecure in
    '' | false) ;;
    *)
      echo "::error::KUBE_CONFIG's cluster sets insecure-skip-tls-verify: kubectl would hand the bearer token to whatever answers at ${host}:${port}, certificate unchecked. Remove it and embed the cluster CA, kube-root-ca.crt (deploy/README.md, operator step 5). Nothing in the cluster has been touched." >&2
      return 1
      ;;
  esac
  echo "kubeconfig-server: https://${host}:${port} (the tailnet), no proxy, certificate verified against the kubeconfig's CA"
}

# check_tailnet -- backlog T134, OPS-2. "Join the tailnet" (tailscale/github-action, OAuth
# client) has run; it ASKED for tag:ci and an ephemeral device, and this measures what came of
# it, off the device itself:
#
#   UNCHECKED (exit 2)  no tailscale CLI; `tailscale status --json` fails; its output is not a
#                       JSON object (empty, broken); BackendState is not Running (NeedsLogin,
#                       absent); no Self.
#   VIOLATION (exit 1)  Self.Tags is not an array holding the exact string "tag:ci" (absent,
#                       [], "tag:cix", "tag:CI", " tag:ci", a string instead of an array). A
#                       device without it joined as a USER (an untagged auth key, say): the
#                       tailnet ACL's tag:ci rule does not describe it, and whatever that user
#                       may reach, this runner may reach. A join that "works" that way is the
#                       failure this gate exists for.
#                       Or Self.Ephemeral is false (OPS-2). The OAuth path asks for an
#                       ephemeral device on every run, so a device that says it is not one
#                       did not join that way, and every such deploy leaves a device behind
#                       in the tailnet -- with tag:ci's reach. Checked before the TCP probe.
#                       Or no TCP connection to HOST:PORT in 6 attempts (each bounded by
#                       `timeout 5`, 5 s apart: a subnet route can land a moment after `up`).
#   warning             Self.Ephemeral absent (or not a boolean). tailscale v1.94.2's status
#                       JSON has no such field (ipnstate.PeerStatus, read 2026-10-17; the
#                       first green T134 run printed "ephemeral absent"), so today this is
#                       the branch every run takes: ephemerality is REQUIRED where it can be
#                       measured and only warned about where it cannot, and the measurement
#                       that remains is the admin console after the run (deploy/README.md,
#                       "OPS-2 kapanış ölçüsü"). Making the absent case red would make every
#                       deploy red.
#
# 🔴 THE STATUS JSON IS NEVER PRINTED, ON ANY BRANCH. It carries the tailnet's user login
# names -- e-mail addresses (CLAUDE.md §7) -- and this repository's Actions logs are public.
# One jq call reduces it to five facts, each printed only in a shape that cannot carry
# anything else (a word, tag:[A-Za-z0-9-] names, true/false); jq's own error text goes to
# /dev/null. TestVerifyDeployment_TheTailnetModeMeasuresTheJoin runs every branch with a
# login-name canary in the status and finds it in no output.
check_tailnet() {
  local host=${1:-10.43.0.1} port=${2:-443} ver st facts state self tagged tags eph attempt reached=0
  if ! command -v tailscale >/dev/null 2>&1; then
    echo "::error::tailnet: there is no tailscale CLI on this runner, so it is not on the tailnet (did the Join the tailnet step run?). Nothing in the cluster has been touched." >&2
    return 2
  fi
  # The client's version, which the action's quiet log mode no longer prints.
  ver=$(tailscale version 2>/dev/null | sed -n '1p') || ver=
  [[ $ver =~ ^[0-9][0-9.]*$ ]] || ver=unknown
  if ! st=$(tailscale status --json 2>/dev/null); then
    echo "::error::tailnet: tailscale status --json failed, so what the runner joined as is unknown. Its output is not shown. Nothing in the cluster has been touched." >&2
    return 2
  fi
  facts=$(printf '%s' "$st" | jq -r '
    if type != "object" then error("not an object") else . end
    | (if (.Self | type) == "object" then .Self else null end) as $self
    | [ (.BackendState | if type == "string" and test("^[A-Za-z]+$") then . elif . == null then "absent" else "unreadable" end),
        (if $self == null then "no" else "yes" end),
        (if $self != null and ($self.Tags | type) == "array" and ($self.Tags | map(select(. == "tag:ci")) | length) > 0 then "yes" else "no" end),
        (if $self != null and ($self.Tags | type) == "array"
           then ([$self.Tags[] | select(type == "string" and test("^tag:[A-Za-z0-9-]+$"))] | join(",") | if . == "" then "none" else . end)
           else "none" end),
        (if $self != null and ($self | has("Ephemeral")) then ($self.Ephemeral | if . == true or . == false then tostring else "unreadable" end) else "absent" end)
      ] | join("|")' 2>/dev/null) || facts=
  if [[ -z $facts ]]; then
    echo "::error::tailnet: tailscale status --json did not print the JSON object this gate reads, so what the runner joined as is unknown. Its output is not shown. Nothing in the cluster has been touched." >&2
    return 2
  fi
  IFS='|' read -r state self tagged tags eph <<<"$facts"
  echo "tailnet: tailscale ${ver}, backend ${state}, tags ${tags}, ephemeral ${eph}"
  if [[ $state != Running ]]; then
    echo "::error::tailnet: the runner is not connected to the tailnet (backend state '${state}'). Nothing in the cluster has been touched." >&2
    return 2
  fi
  if [[ $self != yes ]]; then
    echo "::error::tailnet: tailscale status --json carries no Self, so the device this runner joined as could not be read. Nothing in the cluster has been touched." >&2
    return 2
  fi
  if [[ $tagged != yes ]]; then
    echo "::error::the runner joined the tailnet WITHOUT tag:ci (tags: ${tags}), so the tailnet ACL's tag:ci rule does not describe it. The join asks for tag:ci through the OAuth client (TS_OAUTH_SECRET, tags: tag:ci): check that the client may assign tag:ci and that tagOwners still lists it (deploy/README.md, operator step 5 (a)). Nothing in the cluster has been touched." >&2
    return 1
  fi
  # ⚠️ THE `false` ARM IS DEAD CODE TODAY, AND IS KEPT ON PURPOSE (OPS-2 fix round 1). The pinned
  # client, tailscale 1.94.2, never reports Self.Ephemeral (see the header above: every run takes
  # the warning arm, "ephemeral absent"), so no deploy can reach this arm until a client bump makes
  # the field appear. It is the shape the requirement takes the day it becomes measurable;
  # TestVerifyDeployment_TheTailnetModeMeasuresTheJoin runs it with a stub that reports the field.
  # Do not read its presence as "the deploy checks ephemerality" -- the admin console after the
  # run does (deploy/README.md, "OPS-2 kapanış ölçüsü" 7).
  case $eph in
    true) ;;
    false)
      echo "::error::this runner's tailnet device is NOT ephemeral, so this deploy would leave a tag:ci device behind in the tailnet. The OAuth join always asks for an ephemeral device; a non-ephemeral one means the join did not go through the OAuth client (an auth key in TS_OAUTH_SECRET?). deploy/README.md, operator step 5 (a). Nothing in the cluster has been touched." >&2
      return 1
      ;;
    *) echo "::warning::tailscale status does not report whether this device is ephemeral (tailscale 1.94.2 never does), so it is not checked here; the join asked for an ephemeral device. After the run, check that no github-* device is left under Machines in the Tailscale admin console (deploy/README.md, section 'OPS-2', its closing measure)." ;;
  esac
  for attempt in 1 2 3 4 5 6; do
    if timeout 5 bash -c 'exec 3<>"/dev/tcp/$0/$1"' "$host" "$port" 2>/dev/null; then
      reached=1
      break
    fi
    (( attempt == 6 )) || sleep 5
  done
  if (( reached != 1 )); then
    echo "::error::the cluster API ${host}:${port} is not reachable over the tailnet (6 TCP attempts, 5 s each). Check that the cluster's subnet router still advertises 10.43.0.0/16 and the route is approved, and that the tailnet ACL lets tag:ci reach ${host}:${port} (deploy/README.md, operator step 5). Nothing in the cluster has been touched." >&2
    return 1
  fi
  echo "tailnet: cluster API reachable at ${host}:${port} (attempt ${attempt})"
}

# check_pull_secret -- OPS-2. Both pod specs (20-app.yaml, 30-migrate-job.yaml) pull from a
# PRIVATE Harbor project with `imagePullSecrets: [{name: harbor-pull}]`. That Secret is the
# OPERATOR's (made once, out of band, from the Harbor k8s-pull robot -- deploy/README.md,
# operator step 4 (c)); CI never writes it. A pod that names a missing Secret is not refused
# by the API server: it is created and waits in ImagePullBackOff -- so this runs before
# anything is applied, where the message can say why.
#
#   UNCHECKED (exit 2)  the read is Forbidden (01-rbac.yaml grants `get` on this one name
#                       since OPS-2; an operator who has not re-applied it sees this), or
#                       fails any other way (kubectl cannot reach the API).
#   VIOLATION (exit 1)  NotFound; a type other than kubernetes.io/dockerconfigjson (the only
#                       one the kubelet reads for a pull); a .dockerconfigjson that does not
#                       decode to auths; no auths entry whose host is REGISTRY; an entry for
#                       it with neither an `auth` nor a username and a password.
#
# 🔴 NOTHING OF THE CREDENTIAL IS PRINTED, ON ANY BRANCH, AND NEITHER IS kubectl's ERROR TEXT.
# One `kubectl get` returns the object (RBAC `get` returns the data whatever is printed --
# the identity holds it either way); jsonpath keeps the type and the encoded config, the
# config is decoded in a pipe into jq, and jq prints only a verdict word and a count. The
# entry's host is compared after dropping a scheme and a path (the kubelet matches
# "https://registry/" and "registry" alike). cmd/tappa/deployregistry_test.go runs every
# branch with a canary in the credential and in kubectl's error text.
check_pull_secret() {
  local ns=${1:-tappa} name=${2:-harbor-pull} registry=${3:-registry.everva.com.tr} out rc=0 errf errtxt typ data verdict
  errf=$(mktemp)
  out=$(kubectl -n "$ns" get secret "$name" -o jsonpath='{.type}{"|"}{.data.\.dockerconfigjson}' 2>"$errf") || rc=$?
  errtxt=$(cat "$errf" 2>/dev/null || true)
  rm -f "$errf"
  if (( rc != 0 )); then
    case $errtxt in
      *NotFound* | *"not found"*)
        echo "::error::secret/${name} does not exist in namespace ${ns}. Both pod specs pull with it from the private registry ${registry}, so every new pod would wait in ImagePullBackOff. It is created out of band from the Harbor k8s-pull robot, never by CI (deploy/README.md, operator step 4 (c)). Nothing has been applied." >&2
        return 1
        ;;
      *Forbidden* | *forbidden*)
        echo "::error::the deploy identity may not read secret/${name} in namespace ${ns}. deploy/k8s/01-rbac.yaml grants get on it since OPS-2: re-apply that file with a cluster-admin kubeconfig (deploy/README.md, operator step 3). kubectl's message is not shown. Nothing has been applied." >&2
        return 2
        ;;
      *)
        echo "::error::secret/${name} in namespace ${ns} could not be read (kubectl exit ${rc}); whether it exists is unknown. kubectl's message is not shown. Nothing has been applied." >&2
        return 2
        ;;
    esac
  fi
  typ=${out%%|*}
  data=${out#*|}
  [[ $typ =~ ^[A-Za-z0-9./-]+$ ]] || typ='<not shown>'
  if [[ $typ != kubernetes.io/dockerconfigjson ]]; then
    echo "::error::secret/${name} in namespace ${ns} is of type '${typ}', not kubernetes.io/dockerconfigjson: the kubelet reads a pull credential only from that type. Re-create it as deploy/README.md, operator step 4 (c) says. Nothing has been applied." >&2
    return 1
  fi
  verdict=$(printf '%s' "$data" | base64 -d 2>/dev/null | jq -r --arg reg "$registry" '
    if (.auths | type) != "object" then "noauths"
    else
      [ .auths | to_entries[]
        | select((.key | sub("^[A-Za-z][A-Za-z0-9+.-]*://"; "") | sub("/.*$"; "")) == $reg) | .value ] as $hits
      | if ($hits | length) == 0 then "nohost \(.auths | length)"
        elif ($hits | map(select(type == "object" and (((.auth // "") | type == "string" and length > 0)
               or (((.username // "") | type == "string" and length > 0) and ((.password // "") | type == "string" and length > 0)))))
             | length) == 0 then "nocred"
        else "ok" end
    end' 2>/dev/null) || verdict=
  case $verdict in
    ok) echo "pull-secret: secret/${name} in ${ns} is kubernetes.io/dockerconfigjson with a credential for ${registry}" ;;
    nohost\ [0-9]*)
      echo "::error::secret/${name} in namespace ${ns} holds no credential for ${registry} (it names ${verdict#nohost } other registr(y/ies)), so the kubelet would pull from the private registry with none. Re-create it for ${registry} (deploy/README.md, operator step 4 (c)). Nothing has been applied." >&2
      return 1
      ;;
    nocred)
      echo "::error::secret/${name} in namespace ${ns} names ${registry} but carries neither an auth nor a username and a password for it. Re-create it (deploy/README.md, operator step 4 (c)). Nothing has been applied." >&2
      return 1
      ;;
    *)
      echo "::error::secret/${name} in namespace ${ns} does not hold a readable .dockerconfigjson with auths. Re-create it (deploy/README.md, operator step 4 (c)). Its content is not shown. Nothing has been applied." >&2
      return 1
      ;;
  esac
}

case $mode in
  kubeconfig-server) check_kubeconfig_server "${2:-}" "${3:-}" ;;
  tailnet)          check_tailnet          "${2:-}" "${3:-}" ;;
  pull-secret)      check_pull_secret      "${2:-}" "${3:-}" "${4:-}" ;;
  cloudflare)       check_cloudflare       "${2:-}" ;;
  operator-surface) check_operator_surface "${2:-}" ;;
  operator-host)    check_operator_host    "${2:-}" "${3:-}" ;;
  api-host)         check_api_host         "${2:-}" ;;
  redirect-hosts)   shift; check_redirect_hosts "$@" ;;
  db-role)          check_db_role          "${2:-}" ;;
  # 🔴 EVERY GATE RUNS, ALWAYS, AND THE RESULTS ARE COLLECTED. The previous spelling
  # was `check_cloudflare ...; check_db_role ...` under `set -e`, which meant a
  # failing FIRST gate skipped the second entirely -- measured: with a proxied host
  # stubbed in, db-role never executed. The run was red, so nothing was reported as
  # passing that had not passed; but a mode named "all" that silently runs one of two
  # checks promises a completeness it does not deliver, which is this card's signature
  # defect. `|| ...` keeps `set -e` from aborting between them.
  #
  # Since T119 "every gate" was five: the cloudflare gate on BOTH hosts (the customer
  # host, $2, and the operator host, $4 -- the deploy runs it once per host), the two
  # operator gates on the operator host, and db-role. Since OPS-1 it is seven: also
  # kubeconfig-server (first, offline -- the kubeconfig the later reads use) and api-host
  # on the API host, $5. Since OPS-2 it is eight: also pull-secret, in namespace $3 (the
  # Secret every new server pod pulls with). Since T261 it is nine: also redirect-hosts, the two
  # legacy hosts redirected to $2. tailnet is left out; the header says why.
  # TestVerifyDeployment_AllRunsEveryGate.
  #
  # Exit code: 1 if any gate found a VIOLATION, else 2 if any gate could not CHECK,
  # else 0. A violation outranks an unreadable gate because it is the definite result.
  all)
    cfhost=${2:-taptime.mt}; ophost=${4:-ops.taptime.mt}; apihost=${5:-api.taptime.mt}
    os=0; db=0; kc=0; ps=0
    check_kubeconfig_server || kc=$?
    check_cloudflare "$cfhost" || true
    cfw=$CF_OUTCOME
    check_cloudflare "$ophost" || true
    ocfw=$CF_OUTCOME
    # Its word is the probe's expectation, as in the deploy; with no word (a violation or
    # an unreadable Secret) the probe judges a 2xx only.
    osword=$(check_operator_surface "${3:-}") || os=$?
    check_operator_host "${osword:-}" "$ophost" || true
    check_db_role "${3:-}" || db=$?
    check_api_host "$apihost" || true
    check_redirect_hosts "$cfhost" || true
    check_pull_secret "${3:-}" || ps=$?
    # 🔴 cloudflare's WORD comes from CF_OUTCOME, not from its exit code, and that is
    # the fix for a measured defect: with the name unresolvable this gate prints
    # "Nothing about Cloudflare could be checked" and returns 0, and `all` then
    # labelled it `pass` and exited 0 -- announcing a check it had just been told did
    # not happen. The mirror case: a curl timeout (rc=28) returned 1 and was labelled
    # `VIOLATION`, which it is not; it is another UNCHECKED. operator-host has the same
    # two shapes and its own OH_OUTCOME; api-host's unresolvable name is the first shape
    # again, hence API_OUTCOME; redirect-hosts reports through RH_OUTCOME the same way. db-role, operator-surface, kubeconfig-server and pull-secret report three
    # states through their exit codes (0 pass / 1 violation / 2 could not run).
    # Named helpers, because an inline `case` inside "$( )" inside a double-quoted
    # string does not survive the surrounding `case` -- measured: the summary line
    # printed its own source text.
    _verdict() { case ${1:-} in 0) echo pass ;; 1) echo VIOLATION ;; *) echo UNCHECKED ;; esac; }
    _outcome() { case ${1:-} in pass) echo pass ;; violation) echo VIOLATION ;; *) echo UNCHECKED ;; esac; }
    words="kubeconfig-server=$(_verdict "$kc") cloudflare[$cfhost]=$(_outcome "$cfw") cloudflare[$ophost]=$(_outcome "$ocfw")"
    words="$words operator-surface=$(_verdict "$os") operator-host=$(_outcome "$OH_OUTCOME") db-role=$(_verdict "$db")"
    words="$words api-host[$apihost]=$(_outcome "$API_OUTCOME") redirect-hosts=$(_outcome "$RH_OUTCOME") pull-secret=$(_verdict "$ps")"
    echo "all: $words"
    # The exit code is read from the words above, so the two cannot disagree: a
    # violation outranks an unreadable gate.
    if [[ $words == *=VIOLATION* ]]; then exit 1; fi
    if [[ $words == *=UNCHECKED* ]]; then exit 2; fi
    ;;
  *) echo "unknown mode: $mode (expected cloudflare, operator-surface, operator-host, api-host, redirect-hosts, db-role, all, kubeconfig-server, tailnet or pull-secret)" >&2; exit 2 ;;
esac
