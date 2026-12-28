#!/usr/bin/env bash
# Taptime iOS staff app -- App Review's path as a UI test, with a screenshot of every step (build 4,
# 2026-12-28). Runs by hand on a Mac with Xcode and in .github/workflows/ios-ui.yml.
#
#   1. an UNSIGNED simulator build of the app, Debug and Release (CODE_SIGNING_ALLOWED=NO);
#   2. the TaptimeUITests scheme (ReviewPathUITests) on a throwaway simulator this script creates and
#      deletes, unsigned, with a result bundle;
#   3. every screenshot the test attached, exported from the result bundle under its step's name.
#
# The test runs the DEBUG app with -reviewFixture (mobile/ios/Taptime/ReviewFixture.swift): the real
# screens over an in-memory server with invented names. The simulator has no camera or NFC, so the QR
# clock-in step sends the same server request the camera link would send, and the test checks the
# screen that results. No Apple account, no certificate, no network service is used.
#
# THE SIMULATOR IS OURS ONLY: one device with a unique name; the trap shuts down and deletes exactly
# that UDID. Nothing here enumerates or stops other devices.
#
# Knobs (environment):
#   IOS_UI_OUT           output directory (default mobile/ios/build/ui, git-ignored): the result
#                        bundle, the exported screenshots, the logs
#   IOS_DERIVED_DATA     DerivedData directory (default mobile/ios/build/ui-dd)
#   IOS_SIM_RUNTIME      simulator runtime identifier (default: the newest available iOS)
#   IOS_SIM_DEVICE_TYPE  device type identifier (default: the runtime's largest "Pro Max", else its
#                        first iPhone)
set -euo pipefail

cd "$(dirname "$0")/.."

PROJECT=mobile/ios/Taptime.xcodeproj
OUT=${IOS_UI_OUT:-mobile/ios/build/ui}
DD=${IOS_DERIVED_DATA:-mobile/ios/build/ui-dd}
RESULT=$OUT/ReviewPath.xcresult
SHOTS=$OUT/screenshots

fail() { echo "mobile-ios-uitest: FAIL: $*" >&2; exit 1; }
command -v xcodebuild >/dev/null || fail "xcodebuild not found"

mkdir -p "$OUT"
rm -rf "$RESULT" "$SHOTS"
echo "mobile-ios-uitest: commit $(git rev-parse HEAD 2>/dev/null || echo unknown)"
echo "mobile-ios-uitest: $(xcodebuild -version | tr '\n' ' ')"

# --- 1. unsigned simulator builds ---------------------------------------------------------------
for config in Debug Release; do
  xcodebuild build -quiet -project "$PROJECT" -scheme Taptime -configuration "$config" \
    -destination 'generic/platform=iOS Simulator' -derivedDataPath "$DD" CODE_SIGNING_ALLOWED=NO \
    || fail "xcodebuild build ($config, simulator, unsigned)"
  echo "  simulator build ($config, unsigned): built"
done

# --- 2. the UI test on a throwaway simulator ----------------------------------------------------
runtime=${IOS_SIM_RUNTIME:-$(xcrun simctl list runtimes -j | python3 -c '
import json, sys
rs = [r for r in json.load(sys.stdin)["runtimes"] if r.get("platform") == "iOS" and r.get("isAvailable")]
print(rs[-1]["identifier"] if rs else "")')}
[[ -n $runtime ]] || fail "no available iOS simulator runtime"
devtype=${IOS_SIM_DEVICE_TYPE:-$(xcrun simctl list runtimes -j | RUNTIME=$runtime python3 -c '
import json, os, sys
r = next(r for r in json.load(sys.stdin)["runtimes"] if r["identifier"] == os.environ["RUNTIME"])
phones = [d for d in r.get("supportedDeviceTypes", []) if d.get("productFamily") == "iPhone"]
big = [d for d in phones if d["name"].endswith("Pro Max")]
pick = (big or phones or [{"identifier": ""}])[-1]
print(pick["identifier"])')}
[[ -n $devtype ]] || fail "runtime $runtime offers no iPhone device type"

udid=$(xcrun simctl create "taptime-ios-uitest-$$" "$devtype" "$runtime")
cleanup() {
  xcrun simctl shutdown "$udid" >/dev/null 2>&1 || true
  xcrun simctl delete "$udid" >/dev/null 2>&1 || echo "mobile-ios-uitest: could not delete simulator $udid" >&2
}
trap cleanup EXIT
echo "mobile-ios-uitest: simulator $udid ($devtype, $runtime)"

status=0
xcodebuild test -project "$PROJECT" -scheme TaptimeUITests -configuration Debug \
  -destination "id=$udid" -derivedDataPath "$DD" -resultBundlePath "$RESULT" CODE_SIGNING_ALLOWED=NO \
  > "$OUT/uitest.log" 2>&1 || status=$?
grep -E 'Test (Case|Suite)|error:|failed|passed' "$OUT/uitest.log" | tail -40 || true

# --- 3. the screenshots, named by step (also when the test failed: they show where) -------------
if [[ -d $RESULT ]]; then
  mkdir -p "$SHOTS/raw"
  if xcrun xcresulttool export attachments --path "$RESULT" --output-path "$SHOTS/raw" >/dev/null 2>&1; then
    python3 - "$SHOTS" <<'PY'
import json, os, shutil, sys
out = sys.argv[1]
raw = os.path.join(out, "raw")
with open(os.path.join(raw, "manifest.json")) as f:
    manifest = json.load(f)
n = 0
for test in manifest:
    for a in test.get("attachments", []):
        src = os.path.join(raw, a["exportedFileName"])
        name = a.get("suggestedHumanReadableName") or a["exportedFileName"]
        if not name.lower().endswith(".png"):
            name += ".png"
        shutil.copyfile(src, os.path.join(out, name.replace("/", "-")))
        n += 1
print(f"  screenshots exported: {n}")
PY
  else
    echo "mobile-ios-uitest: xcresulttool could not export the attachments" >&2
  fi
fi

[[ $status -eq 0 ]] || fail "xcodebuild test (TaptimeUITests) exited $status -- see $OUT/uitest.log"
echo "mobile-ios-uitest: OK"
