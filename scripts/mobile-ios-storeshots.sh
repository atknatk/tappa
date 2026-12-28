#!/usr/bin/env bash
# Taptime iOS staff app -- the App Store screenshots, from the DEBUG screenshot mode
# (mobile/ios/Taptime/ScreenshotMode.swift: invented person "Alex Morgan" at "Taptime Demo", canned
# answers, nothing leaves the simulator).
#
# Two classes at the exact App Store pixel sizes: 6.9" (1320x2868) and 6.7" (1290x2796), five shots
# each -- tap, result, today, hours, settings; the sixth (missing) is not shot (store doc,
# 2026-12-11). The device types are picked from the runtime's own list, the first available of each
# class's preference; the list the runtime offers is printed, and a size that does not match fails
# the run instead of producing a wrong-sized image.
#
# Runs on a GitHub-hosted runner (.github/workflows/ios-ui.yml), not by hand on a shared Mac. Each
# simulator is created here with a unique name and deleted by the trap -- nothing else is touched.
#
# Knobs (environment):
#   IOS_DERIVED_DATA   DerivedData holding a Debug simulator build (default mobile/ios/build/ui-dd);
#                      built here when the app is missing
#   IOS_STORE_OUT      output directory (default mobile/ios/build/store)
#   IOS_SIM_RUNTIME    simulator runtime identifier (default: the newest available iOS)
set -euo pipefail

cd "$(dirname "$0")/.."

PROJECT=mobile/ios/Taptime.xcodeproj
DD=${IOS_DERIVED_DATA:-mobile/ios/build/ui-dd}
OUT=${IOS_STORE_OUT:-mobile/ios/build/store}
APP="$DD/Build/Products/Debug-iphonesimulator/Taptime.app"
SHOTS=(tap result today hours settings)

fail() { echo "mobile-ios-storeshots: FAIL: $*" >&2; exit 1; }

if [[ ! -d $APP ]]; then
  xcodebuild build -quiet -project "$PROJECT" -scheme Taptime -configuration Debug \
    -destination 'generic/platform=iOS Simulator' -derivedDataPath "$DD" CODE_SIGNING_ALLOWED=NO \
    || fail "xcodebuild build (Debug, simulator, unsigned)"
fi
[[ -d $APP ]] || fail "no Debug simulator app at $APP"
mkdir -p "$OUT"

runtime=${IOS_SIM_RUNTIME:-$(xcrun simctl list runtimes -j | python3 -c '
import json, sys
rs = [r for r in json.load(sys.stdin)["runtimes"] if r.get("platform") == "iOS" and r.get("isAvailable")]
print(rs[-1]["identifier"] if rs else "")')}
[[ -n $runtime ]] || fail "no available iOS simulator runtime"
echo "mobile-ios-storeshots: runtime $runtime; iPhone device types it offers:"
xcrun simctl list runtimes -j | RUNTIME=$runtime python3 -c '
import json, os, sys
r = next(r for r in json.load(sys.stdin)["runtimes"] if r["identifier"] == os.environ["RUNTIME"])
for d in r.get("supportedDeviceTypes", []):
    if d.get("productFamily") == "iPhone":
        print("  " + d["name"])'

# pick <preferred device type names...>: the first one the runtime offers, as an identifier.
pick() {
  xcrun simctl list runtimes -j | RUNTIME=$runtime python3 -c '
import json, os, sys
r = next(r for r in json.load(sys.stdin)["runtimes"] if r["identifier"] == os.environ["RUNTIME"])
have = {d["name"]: d["identifier"] for d in r.get("supportedDeviceTypes", [])}
for want in sys.argv[1:]:
    if want in have:
        print(have[want]); break' "$@"
}

created=()
cleanup() {
  for u in "${created[@]:-}"; do
    [[ -n $u ]] || continue
    xcrun simctl shutdown "$u" >/dev/null 2>&1 || true
    xcrun simctl delete "$u" >/dev/null 2>&1 || echo "mobile-ios-storeshots: could not delete simulator $u" >&2
  done
}
trap cleanup EXIT

# shoot <class> <width> <height> <preferred device names...>
shoot() {
  local class=$1 w=$2 h=$3 devtype udid i=1 f size
  shift 3
  devtype=$(pick "$@")
  [[ -n $devtype ]] || fail "$class\": none of [$*] on $runtime"
  udid=$(xcrun simctl create "taptime-storeshots-$class-$$" "$devtype" "$runtime")
  created+=("$udid")
  echo "mobile-ios-storeshots: $class\" on $devtype ($udid)"
  xcrun simctl boot "$udid"
  xcrun simctl bootstatus "$udid" -b >/dev/null
  xcrun simctl status_bar "$udid" override --time 9:41 --dataNetwork wifi --wifiMode active --wifiBars 3 \
    --cellularMode active --cellularBars 4 --batteryState charged --batteryLevel 100
  xcrun simctl install "$udid" "$APP"
  for s in "${SHOTS[@]}"; do
    xcrun simctl terminate "$udid" mt.taptime.app >/dev/null 2>&1 || true
    xcrun simctl launch "$udid" mt.taptime.app -screenshotMode "$s" \
      -AppleLanguages "(en-GB)" -AppleLocale en_GB >/dev/null
    # The first launch after install is the slow one; each shot then settles its own animations.
    if [[ $i == 1 ]]; then sleep 15; else sleep 8; fi
    f="$OUT/store-$class-$i-$s.png"
    xcrun simctl io "$udid" screenshot --type=png "$f" >/dev/null 2>&1 || fail "screenshot $f"
    size=$(sips -g pixelWidth -g pixelHeight "$f" | awk '/pixelWidth/{w=$2} /pixelHeight/{h=$2} END{print w "x" h}')
    echo "  $(basename "$f") $size"
    [[ $size == "${w}x${h}" ]] || fail "$(basename "$f") is $size, App Store $class\" wants ${w}x${h}"
    i=$((i + 1))
  done
  xcrun simctl shutdown "$udid" >/dev/null 2>&1 || true
}

shoot 6.9 1320 2868 "iPhone 16 Pro Max" "iPhone 17 Pro Max"
shoot 6.7 1290 2796 "iPhone 16 Plus" "iPhone 15 Pro Max" "iPhone 15 Plus" "iPhone 14 Pro Max"
echo "mobile-ios-storeshots: $(ls "$OUT"/store-*.png | wc -l | tr -d ' ') images in $OUT"
