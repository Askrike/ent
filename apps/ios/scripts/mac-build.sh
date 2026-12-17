#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")/.." && pwd)"
out="$here/build"
shots="$here/screenshots"
device="${SIMULATOR:-}"

need() {
  command -v "$1" >/dev/null 2>&1 || { echo "$1 is required: $2" >&2; exit 1; }
}

need xcodebuild "install Xcode 26 or newer from the App Store, then run xcode-select -s /Applications/Xcode.app"
if ! command -v xcodegen >/dev/null 2>&1; then
  need brew "install Homebrew from https://brew.sh or XcodeGen from https://github.com/yonaskolb/XcodeGen"
  brew install xcodegen
fi

cd "$here"
rm -rf "$out" "$shots"
mkdir -p "$out" "$shots"

echo "› Generating Ent.xcodeproj"
xcodegen generate --spec project.yml --quiet

echo "› Unit tests for EntKit on macOS"
(cd EntKit && swift test --parallel)

if [ -z "$device" ]; then
  device="$(xcrun simctl list devices available -j | /usr/bin/python3 -c '
import json, sys, re
data = json.load(sys.stdin)["devices"]
best = None
for runtime, devices in data.items():
    match = re.search(r"iOS-(\d+)-(\d+)", runtime)
    if not match:
        continue
    version = (int(match.group(1)), int(match.group(2)))
    for d in devices:
        if d["name"].startswith("iPhone") and "Pro" in d["name"] and "Max" not in d["name"]:
            key = (version, d["name"])
            if best is None or key > best[0]:
                best = (key, d["udid"])
print(best[1] if best else "")
')"
fi
if [ -z "$device" ]; then
  runtime="$(xcrun simctl list runtimes available | awk '/^iOS / {id=$NF} END {print id}')"
  model="$(xcrun simctl list devicetypes | awk -F'[()]' '/iPhone [0-9]+ Pro \(/ && !id {id=$2} END {print id}')"
  if [ -n "$runtime" ] && [ -n "$model" ]; then
    echo "› Creating an iPhone Pro simulator"
    device="$(xcrun simctl create "iPhone Pro" "$model" "$runtime")"
  fi
fi
if [ -z "$device" ]; then
  echo "No iPhone Pro simulator found. Create one in Xcode › Settings › Platforms, or set SIMULATOR to a simulator UDID." >&2
  exit 1
fi
echo "› Using simulator $device"
xcrun simctl boot "$device" 2>/dev/null || true
xcrun simctl bootstatus "$device" -b >/dev/null

common=(-project Ent.xcodeproj -scheme Ent -destination "id=$device" -derivedDataPath "$out/DerivedData" CODE_SIGNING_ALLOWED=NO)

echo "› Building for the iOS Simulator (Release, to check optimized code)"
xcodebuild build "${common[@]}" -configuration Release -quiet

echo "› Building for testing"
xcodebuild build-for-testing "${common[@]}" -quiet

export_shots() {
  local result="$1" target="$2"
  mkdir -p "$target"
  xcrun xcresulttool export attachments --path "$result" --output-path "$target" >/dev/null
  if [ -f "$target/manifest.json" ]; then
    /usr/bin/python3 - "$target" <<'PY'
import json, os, sys
folder = sys.argv[1]
for test in json.load(open(os.path.join(folder, "manifest.json"))):
    for attachment in test.get("attachments", []):
        name = attachment.get("suggestedHumanReadableName", "")
        exported = attachment.get("exportedFileName", "")
        if not exported or not name:
            continue
        stem = name.split("_0_")[0].split(".")[0]
        source = os.path.join(folder, exported)
        if os.path.exists(source):
            os.replace(source, os.path.join(folder, stem + os.path.splitext(exported)[1]))
PY
  fi
}

status=0
for appearance in light dark; do
  echo "› UI tests in $appearance mode"
  xcrun simctl ui "$device" appearance "$appearance"
  result="$out/ui-$appearance.xcresult"
  only=(-only-testing:EntUITests/EntUITests/testSignInScreen -only-testing:EntUITests/EntUITests/testSignInWithOwnServer -only-testing:EntUITests/EntUITests/testGoingBackFromYourOwnServerToTheHostedOne -only-testing:EntUITests/EntUITests/testSignInOpensOnYourOwnServerWhenYouCameFromOne -only-testing:EntUITests/EntUITests/testFollowAndSteerSessions -only-testing:EntUITests/EntUITests/testSandboxesAndSettings -only-testing:EntUITests/EntUITests/testRoutines -only-testing:EntUITests/EntUITests/testSandboxManagement)
  if [ "$appearance" = light ]; then
    only+=(-only-testing:EntUITests/EntUITests/testLongTranscriptScrolling -only-testing:EntUITests/EntUITests/testLaunchPerformance)
  fi
  if ! xcodebuild test-without-building "${common[@]}" "${only[@]}" -resultBundlePath "$result" -quiet; then
    status=1
  fi
  export_shots "$result" "$shots/$appearance"
done
xcrun simctl ui "$device" appearance light

echo "› Accessibility check at the largest Dynamic Type size"
xcrun simctl ui "$device" content_size accessibility-extra-extra-extra-large
result="$out/ui-large-type.xcresult"
if ! xcodebuild test-without-building "${common[@]}" -only-testing:EntUITests/EntUITests/testFollowAndSteerSessions -resultBundlePath "$result" -quiet; then
  status=1
fi
export_shots "$result" "$shots/large-type"
xcrun simctl ui "$device" content_size large

echo
echo "Screenshots: $shots"
echo "Results:     $out/*.xcresult (open in Xcode for launch time and scroll hitch metrics)"
exit $status
