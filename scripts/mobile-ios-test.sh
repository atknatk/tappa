#!/usr/bin/env bash
# Taptime iOS staff app (ADR 0045, M16-15) -- build, unit-test and measure the BUILT bundle.
#
# Four steps, in this order, and any failure stops the run:
#   1. `xcodebuild test` on a throwaway simulator this script creates and deletes -- Debug, then
#      Release (the Release run adds ENABLE_TESTABILITY=YES, which `@testable import` needs; it
#      changes no compilation condition, so DEBUG stays undefined there);
#   2. an UNSIGNED Release build for a generic iOS device (CODE_SIGNING_ALLOWED=NO);
#   3. the compiled Info.plist of BOTH builds, and the entitlements, against allow-lists;
#   4. the DEBUG-only screenshot mode is absent from the Release device binary (and, as the
#      control that the search can see it, present in the Debug simulator build).
#
# BUILD EVIDENCE. The run starts by printing the commit, the Xcode and SDK versions and the
# DerivedData path, so `scripts/mobile-ios-test.sh 2>&1 | tee <file>` is the evidence by itself.
#
# WHY STEP 3 READS BUILD OUTPUT. redline R2 reads source text; an xcconfig, an
# INFOPLIST_KEY_ build setting or a generator can merge a key the source plist never shows
# (M16-02 audit). So the gate is the plist Xcode wrote: `plutil -extract UIBackgroundModes`
# must find nothing, and the only usage-description keys and the only NSLocation keys are
# the ones the card allows. Allow-lists, not deny-lists: a key nobody thought to forbid
# still fails, and this file never has to spell the forbidden names (redline R1/R2 scan
# scripts/ too).
#
# NO APPLE ACCOUNT IS TOUCHED. No -allowProvisioningUpdates: the simulator build signs
# "to run locally" (no certificate, no profile) and the device build is not signed at all.
# Installing on a phone is the device tour's job (M16-18).
#
# THE SIMULATOR IS OURS ONLY. Other projects' simulators run on this machine; the script
# creates one device with a unique name, and the trap shuts down and deletes exactly that
# UDID. Nothing here enumerates or stops other devices.
#
# Knobs (environment):
#   IOS_DERIVED_DATA     DerivedData directory (default mobile/ios/build, git-ignored)
#   IOS_RESULTS_DIR      where the unit-test result bundles go (default $IOS_DERIVED_DATA/results)
#   IOS_SIM_RUNTIME      simulator runtime identifier (default: the newest available iOS)
#   IOS_SIM_DEVICE_TYPE  device type identifier (default: the runtime's first iPhone)
set -euo pipefail

cd "$(dirname "$0")/.."

PROJECT=mobile/ios/Taptime.xcodeproj
SCHEME=Taptime
SRC_ENTITLEMENTS=mobile/ios/Taptime/Taptime.entitlements
# The widget extension (M16-47): the home-screen widget and the lock-screen Live Activity.
WIDGET_SRC_ENTITLEMENTS=mobile/ios/TaptimeWidgets/TaptimeWidgets.entitlements
WIDGET_BUNDLE_ID=mt.taptime.app.widgets
APP_GROUP=group.mt.taptime.app
DD=${IOS_DERIVED_DATA:-mobile/ios/build}

BUNDLE_ID=mt.taptime.app
# iPhone 7's last iOS is 15.x (the CoreSimulator iPhone 7 profile carries maxRuntimeVersion
# 15.255.255; its last firmware is 15.8.8) and Xcode 26.3's iOS SDK accepts 15.0 as a
# deployment target (SDKSettings: MinimumDeploymentTarget 12.0). The pin is here so that a
# silent bump of IPHONEOS_DEPLOYMENT_TARGET fails the run instead of dropping iPhone 7.
MIN_OS=15.0
ALLOWED_USAGE=$'NFCReaderUsageDescription\nNSLocationWhenInUseUsageDescription'
ALLOWED_LOCATION=NSLocationWhenInUseUsageDescription
# The entitlements the card allows (associated domains, NFC reading -- value TAG, sources NDEF
# only -- and since M16-47 the App
# Group the widget reads) plus the three Xcode adds by itself when it processes them. App
# Attest is absent until Phase E (ADR 0045 2.7); aps-environment is absent for good (no push,
# M16-46 [G46-e]) -- an allow-list, so neither needs naming.
ALLOWED_SOURCE_ENTITLEMENTS=$'com.apple.developer.associated-domains\ncom.apple.developer.nfc.readersession.formats\ncom.apple.security.application-groups'
ALLOWED_BUILT_ENTITLEMENTS=$'application-identifier\ncom.apple.developer.associated-domains\ncom.apple.developer.nfc.readersession.formats\ncom.apple.developer.team-identifier\ncom.apple.security.application-groups\nget-task-allow'
# The extension: the App Group and nothing else.
ALLOWED_WIDGET_SOURCE_ENTITLEMENTS=com.apple.security.application-groups
ALLOWED_WIDGET_BUILT_ENTITLEMENTS=$'application-identifier\ncom.apple.developer.team-identifier\ncom.apple.security.application-groups\nget-task-allow'

fail() { echo "mobile-ios-test: FAIL: $*" >&2; exit 1; }

echo "mobile-ios-test: commit $(git rev-parse HEAD 2>/dev/null || echo unknown)$(git diff --quiet HEAD -- mobile/ios 2>/dev/null || echo ' (mobile/ios has uncommitted changes)')"
echo "mobile-ios-test: $(xcodebuild -version 2>/dev/null | tr '\n' ' '); iOS SDK $(xcrun --sdk iphoneos --show-sdk-version 2>/dev/null || echo unknown)"
echo "mobile-ios-test: DerivedData $DD"

# The app reads the plaque's NDEF URL and nothing below it (CLAUDE.md 4.7): the TAG entitlement
# would allow a raw tag session (ISO 7816, MIFARE), so no Swift source may open one.
check_nfc_sources() {
  local hits
  hits=$(grep -rn -E 'NFCTagReaderSession|NFCISO7816Tag|NFCMiFareTag|NFCFeliCaTag|NFCISO15693Tag' \
    --include='*.swift' mobile/ios || true)
  [[ -z $hits ]] || fail "a Swift source goes below NDEF:"$'\n'"$hits"
  echo "  NFC sources: NDEF reader session only"
}
check_nfc_sources

# No push (M16-46 [G46-e]): the reminder is the phone's own local notification, so no source
# under mobile/ registers for remote notifications or adds a notification service extension.
# The entitlement half (no aps-environment) is the allow-lists below, on the built bundles too.
# Build output (mobile/ios/build, Gradle's build/ and .gradle/) is SDK and generated text, not ours.
check_push_sources() {
  local hits
  hits=$(grep -rn -E 'registerForRemoteNotifications|UNNotificationServiceExtension' \
    --exclude-dir=build --exclude-dir=.gradle mobile || true)
  [[ -z $hits ]] || fail "a source under mobile/ reaches for push:"$'\n'"$hits"
  echo "  push sources: none (no remote-notification registration, no service extension)"
}
check_push_sources

command -v xcodebuild >/dev/null || fail "xcodebuild not found (Xcode is required; the iOS build runs locally, Q36 d)"

# top_keys <plist>: the top-level keys, one per line, sorted. `plutil -p` indents the first
# level by exactly two spaces.
top_keys() {
  plutil -p "$1" | sed -n 's/^  "\([^"]*\)" =>.*/\1/p' | LC_ALL=C sort
}

check_info_plist() { # check_info_plist <label> <Info.plist>
  local label=$1 plist=$2 keys usage location
  [[ -f $plist ]] || fail "$label: no Info.plist at $plist"
  plutil -lint -s "$plist" || fail "$label: Info.plist does not parse"
  if plutil -extract UIBackgroundModes raw "$plist" >/dev/null 2>&1; then
    fail "$label: UIBackgroundModes is present in the compiled Info.plist (CLAUDE.md 4.2)"
  fi
  keys=$(top_keys "$plist")
  usage=$(grep 'UsageDescription$' <<<"$keys" || true)
  [[ $usage == "$ALLOWED_USAGE" ]] \
    || fail "$label: usage-description keys are not exactly the allowed two:"$'\n'"$usage"
  location=$(grep '^NSLocation' <<<"$keys" || true)
  [[ $location == "$ALLOWED_LOCATION" ]] \
    || fail "$label: NSLocation keys are not exactly When-In-Use:"$'\n'"$location"
  [[ $(plutil -extract CFBundleIdentifier raw "$plist") == "$BUNDLE_ID" ]] \
    || fail "$label: CFBundleIdentifier is not $BUNDLE_ID"
  [[ $(plutil -extract MinimumOSVersion raw "$plist") == "$MIN_OS" ]] \
    || fail "$label: MinimumOSVersion is not $MIN_OS (iPhone 7, see MIN_OS)"
  echo "  $label Info.plist: no UIBackgroundModes; usage keys = the allowed two; MinimumOSVersion $MIN_OS"
}

# Entitlement keys contain dots, which plutil's key paths cannot address; the values are
# checked on the JSON form instead (plutil writes it compact; key order does not matter to
# a substring test).
check_entitlements() { # check_entitlements <label> <plist> <allowed-keys>
  local label=$1 plist=$2 allowed=$3 keys extra json
  [[ -f $plist ]] || fail "$label: no entitlements at $plist"
  keys=$(top_keys "$plist")
  extra=$(LC_ALL=C comm -23 <(printf '%s\n' "$keys") <(printf '%s\n' "$allowed"))
  [[ -z $extra ]] || fail "$label: entitlements outside the allow-list:"$'\n'"$extra"
  json=$(plutil -convert json -o - "$plist")
  [[ $json == *'"com.apple.developer.associated-domains":["applinks:taptime.mt"]'* ]] \
    || fail "$label: associated domains are not exactly applinks:taptime.mt"
  # TAG, not NDEF: App Store Connect refuses NDEF for a 15.0 target (ITMS-90778, measured
  # 2026-11-27). TAG would also allow a raw tag session, so the sources are held to the NDEF
  # reader session below (check_nfc_sources).
  [[ $json == *'"com.apple.developer.nfc.readersession.formats":["TAG"]'* ]] \
    || fail "$label: NFC reader formats are not exactly TAG"
  [[ $json == *'"com.apple.security.application-groups":["'"$APP_GROUP"'"]'* ]] \
    || fail "$label: the App Group is not exactly $APP_GROUP"
  echo "  $label entitlements: $(tr '\n' ' ' <<<"$keys")"
}

check_widget_entitlements() { # check_widget_entitlements <label> <plist> <allowed-keys>
  local label=$1 plist=$2 allowed=$3 keys extra json
  [[ -f $plist ]] || fail "$label: no entitlements at $plist"
  keys=$(top_keys "$plist")
  extra=$(LC_ALL=C comm -23 <(printf '%s\n' "$keys") <(printf '%s\n' "$allowed"))
  [[ -z $extra ]] || fail "$label: entitlements outside the allow-list:"$'\n'"$extra"
  json=$(plutil -convert json -o - "$plist")
  [[ $json == *'"com.apple.security.application-groups":["'"$APP_GROUP"'"]'* ]] \
    || fail "$label: the App Group is not exactly $APP_GROUP"
  echo "  $label entitlements: $(tr '\n' ' ' <<<"$keys")"
}

# The extension's compiled Info.plist: the WidgetKit extension point and nothing else of note --
# no background mode, no usage description, the app's deployment target.
check_widget_plist() { # check_widget_plist <label> <Info.plist>
  local label=$1 plist=$2 keys
  [[ -f $plist ]] || fail "$label: no widget extension at $plist (not embedded?)"
  plutil -lint -s "$plist" || fail "$label: widget Info.plist does not parse"
  if plutil -extract UIBackgroundModes raw "$plist" >/dev/null 2>&1; then
    fail "$label: UIBackgroundModes is present in the widget's Info.plist (CLAUDE.md 4.2)"
  fi
  keys=$(top_keys "$plist")
  [[ -z $(grep -e 'UsageDescription$' -e '^NSLocation' <<<"$keys" || true) ]] \
    || fail "$label: the widget declares a usage description or a location key"
  [[ $(plutil -extract NSExtension.NSExtensionPointIdentifier raw "$plist") == com.apple.widgetkit-extension ]] \
    || fail "$label: the extension point is not com.apple.widgetkit-extension"
  [[ $(plutil -extract CFBundleIdentifier raw "$plist") == "$WIDGET_BUNDLE_ID" ]] \
    || fail "$label: the widget's CFBundleIdentifier is not $WIDGET_BUNDLE_ID"
  [[ $(plutil -extract MinimumOSVersion raw "$plist") == "$MIN_OS" ]] \
    || fail "$label: the widget's MinimumOSVersion is not $MIN_OS"
  # App Store validation refuses an extension whose versions are not its app's. Both come from
  # the PROJECT-level MARKETING_VERSION / CURRENT_PROJECT_VERSION; a target-level copy that
  # drifts fails here, on the built bundles.
  local app_plist key
  app_plist="$(dirname "$plist")/../../Info.plist"
  for key in CFBundleShortVersionString CFBundleVersion; do
    [[ -n $(plutil -extract "$key" raw "$app_plist") && \
       $(plutil -extract "$key" raw "$plist") == $(plutil -extract "$key" raw "$app_plist") ]] \
      || fail "$label: the widget's $key is not the app's"
  done
  echo "  $label widget Info.plist: widgetkit extension point; no UIBackgroundModes; no usage keys; the app's versions"
}

# --- 0. source entitlements (cheap, before any build) ---------------------------------
check_entitlements source "$SRC_ENTITLEMENTS" "$ALLOWED_SOURCE_ENTITLEMENTS"
check_widget_entitlements widget-source "$WIDGET_SRC_ENTITLEMENTS" "$ALLOWED_WIDGET_SOURCE_ENTITLEMENTS"

# --- 1. unit tests on a throwaway simulator ---------------------------------------------
runtimes=$(xcrun simctl list runtimes -j)
runtime=${IOS_SIM_RUNTIME:-}
if [[ -z $runtime ]]; then
  n=$(plutil -extract runtimes raw -o - - <<<"$runtimes")
  for ((i = 0; i < n; i++)); do
    [[ $(plutil -extract "runtimes.$i.platform" raw -o - - <<<"$runtimes") == iOS ]] || continue
    [[ $(plutil -extract "runtimes.$i.isAvailable" raw -o - - <<<"$runtimes") == true ]] || continue
    runtime=$(plutil -extract "runtimes.$i.identifier" raw -o - - <<<"$runtimes")
    ri=$i
  done
  [[ -n $runtime ]] || fail "no available iOS simulator runtime (xcrun simctl list runtimes)"
fi
devtype=${IOS_SIM_DEVICE_TYPE:-}
if [[ -z $devtype ]]; then
  if [[ -z ${ri:-} ]]; then
    n=$(plutil -extract runtimes raw -o - - <<<"$runtimes")
    for ((i = 0; i < n; i++)); do
      [[ $(plutil -extract "runtimes.$i.identifier" raw -o - - <<<"$runtimes") == "$runtime" ]] && ri=$i
    done
    [[ -n ${ri:-} ]] || fail "runtime $runtime is not installed"
  fi
  m=$(plutil -extract "runtimes.$ri.supportedDeviceTypes" raw -o - - <<<"$runtimes")
  for ((j = 0; j < m; j++)); do
    if [[ $(plutil -extract "runtimes.$ri.supportedDeviceTypes.$j.productFamily" raw -o - - <<<"$runtimes") == iPhone ]]; then
      devtype=$(plutil -extract "runtimes.$ri.supportedDeviceTypes.$j.identifier" raw -o - - <<<"$runtimes")
      break
    fi
  done
  [[ -n $devtype ]] || fail "runtime $runtime offers no iPhone device type"
fi

udid=$(xcrun simctl create "taptime-ios-test-$$" "$devtype" "$runtime")
cleanup() {
  xcrun simctl shutdown "$udid" >/dev/null 2>&1 || true # not booted is fine
  xcrun simctl delete "$udid" >/dev/null 2>&1 || echo "mobile-ios-test: could not delete simulator $udid" >&2
}
trap cleanup EXIT
echo "mobile-ios-test: simulator $udid ($devtype, $runtime)"

# Each test run writes a result bundle. `-quiet` prints no reason when a run fails (the first
# hosted Release run, 2026-12-28, printed only "** TEST FAILED **"), so a failure prints the
# bundle's own summary: the failed tests with their messages, and any build errors.
RESULTS=${IOS_RESULTS_DIR:-$DD/results}
mkdir -p "$RESULTS"
explain() {
  echo "mobile-ios-test: result bundle $1" >&2
  { xcrun xcresulttool get test-results summary --path "$1" --compact 2>&1 || true; } | python3 -c '
import json, sys
raw = sys.stdin.read()
try:
    d = json.loads(raw)
except ValueError:
    print(raw[:4000]); sys.exit()
print("  result:", d.get("result"), "passed:", d.get("passedTests"), "failed:", d.get("failedTests"))
for f in d.get("testFailures", []):
    print("  FAILED", f.get("targetName"), f.get("testName"), "--", f.get("failureText"))
for i in d.get("topInsights", []):
    print("  insight:", i.get("text"))' >&2
  { xcrun xcresulttool get build-results --path "$1" --compact 2>&1 || true; } | python3 -c '
import json, sys
raw = sys.stdin.read()
try:
    d = json.loads(raw)
except ValueError:
    print(raw[:4000]); sys.exit()
for e in d.get("errors", []):
    print("  build error:", e.get("message"), e.get("sourceURL", ""))' >&2
}

rm -rf "$RESULTS/unit-debug.xcresult"
xcodebuild test -quiet -project "$PROJECT" -scheme "$SCHEME" -configuration Debug \
  -destination "id=$udid" -derivedDataPath "$DD" -resultBundlePath "$RESULTS/unit-debug.xcresult" \
  || { explain "$RESULTS/unit-debug.xcresult"; fail "xcodebuild test (Debug)"; }
echo "  unit tests (Debug): passed"

# The configuration App Store Connect receives, under the same tests. Its own DerivedData, so the
# testable Release products never stand in for the plain Release build that step 4 measures.
# Signed "to run locally" like the Debug run (no certificate, no profile): unsigned, the app
# carries no entitlements and the simulator keychain answers -34018 (measured, ios-ui run
# 52282068190: testTheRecordRoundTripsAndClears). Step 3 still reads the Debug build's entitlements.
rm -rf "$RESULTS/unit-release.xcresult"
xcodebuild test -quiet -project "$PROJECT" -scheme "$SCHEME" -configuration Release \
  -destination "id=$udid" -derivedDataPath "$DD/release-tests" -resultBundlePath "$RESULTS/unit-release.xcresult" \
  ENABLE_TESTABILITY=YES \
  || { explain "$RESULTS/unit-release.xcresult"; fail "xcodebuild test (Release)"; }
echo "  unit tests (Release, ENABLE_TESTABILITY=YES, signed to run locally): passed"

# --- 2. unsigned device build ------------------------------------------------------------
xcodebuild build -quiet -project "$PROJECT" -scheme "$SCHEME" -configuration Release \
  -destination 'generic/platform=iOS' -derivedDataPath "$DD" CODE_SIGNING_ALLOWED=NO \
  || fail "xcodebuild build (generic iOS device, unsigned)"
echo "  device build (Release, unsigned): built"

# --- 3. the built bundles ----------------------------------------------------------------
check_info_plist simulator "$DD/Build/Products/Debug-iphonesimulator/Taptime.app/Info.plist"
check_info_plist device "$DD/Build/Products/Release-iphoneos/Taptime.app/Info.plist"
check_widget_plist simulator "$DD/Build/Products/Debug-iphonesimulator/Taptime.app/PlugIns/TaptimeWidgets.appex/Info.plist"
check_widget_plist device "$DD/Build/Products/Release-iphoneos/Taptime.app/PlugIns/TaptimeWidgets.appex/Info.plist"
# The simulator build signs locally and writes the entitlements Xcode processed; the
# unsigned device build writes none, so this is the one built list there is.
check_entitlements simulator-built \
  "$DD/Build/Intermediates.noindex/Taptime.build/Debug-iphonesimulator/Taptime.build/Taptime.app-Simulated.xcent" \
  "$ALLOWED_BUILT_ENTITLEMENTS"
check_widget_entitlements widget-simulator-built \
  "$DD/Build/Intermediates.noindex/Taptime.build/Debug-iphonesimulator/TaptimeWidgets.build/TaptimeWidgets.appex-Simulated.xcent" \
  "$ALLOWED_WIDGET_BUILT_ENTITLEMENTS"

# --- 4. the screenshot mode and the review fixture are Debug-only ---------------------------
# ScreenshotMode.swift and ReviewFixture.swift (the UI test's in-memory server) are wholly inside
# `#if DEBUG`, and TaptimeApp reaches them only from its own `#if DEBUG` branch. The proof is the built bytes, not the source: every Mach-O file of the app
# bundle (an Xcode Debug build splits the code into Taptime.debug.dylib), read by `nm` for the
# symbols and by `strings` for the launch argument and the demo's strings. The Debug simulator
# build is the control: the same search must FIND them there, or it proves nothing.
SHOT_SYMBOLS='ScreenshotMode|ScreenshotDriver|DemoServer|DemoData|ReviewFixture|FixtureServer|FixtureCamera'
SHOT_STRINGS='-screenshotMode|ScreenshotMode\.swift|mt\.taptime\.app\.screenshot|screenshot-demo|-reviewFixture|review\.fixture\.invalid|mt\.taptime\.app\.reviewfixture'
shot_hits() { # shot_hits <app bundle> -> "<symbol hits> <string hits>"
  local app=$1 f syms=0 strs=0 n
  while IFS= read -r f; do
    file -b "$f" | grep -q 'Mach-O' || continue
    n=$(nm -a "$f" 2>/dev/null | grep -c -E "$SHOT_SYMBOLS" || true)
    syms=$((syms + n))
    n=$(strings -a "$f" | grep -c -E -e "$SHOT_STRINGS" || true)
    strs=$((strs + n))
  done < <(find "$app" -type f)
  echo "$syms $strs"
}
read -r dsyms dstrs <<<"$(shot_hits "$DD/Build/Products/Debug-iphonesimulator/Taptime.app")"
(( dsyms > 0 && dstrs > 0 )) \
  || fail "control: the Debug simulator build shows neither mode (symbols $dsyms, strings $dstrs) -- the search is blind"
read -r rsyms rstrs <<<"$(shot_hits "$DD/Build/Products/Release-iphoneos/Taptime.app")"
(( rsyms == 0 && rstrs == 0 )) \
  || fail "the Release device build carries a Debug-only mode (symbols $rsyms, strings $rstrs)"
echo "  screenshot mode + review fixture: Release device binary 0 symbols, 0 strings (control: Debug simulator $dsyms symbols, $dstrs strings)"

echo "mobile-ios-test: OK"
