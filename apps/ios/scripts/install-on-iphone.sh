#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")/.." && pwd)"
out="$here/build/device"
scratch="$(mktemp -d)"
trap 'rm -rf "$scratch"' EXIT

fail() {
  echo >&2
  echo "✗ $1" >&2
  shift
  for line in "$@"; do echo "  $line" >&2; done
  exit 1
}

step() {
  echo "› $1"
}

step "Checking Xcode"
developer_dir="$(xcode-select -p 2>/dev/null || true)"
case "$developer_dir" in
  *.app/Contents/Developer) ;;
  *)
    installed="$(ls -d /Applications/Xcode*.app 2>/dev/null | head -1 || true)"
    if [ -n "$installed" ]; then
      fail "Xcode is installed but not selected." "Run: sudo xcode-select -s $installed"
    fi
    fail "Xcode is not installed." "Install Xcode from the App Store (about 15 GB), open it once, then run this again." "The app needs iOS 26 or newer, so Xcode 26 or newer."
    ;;
esac
if ! xcodebuild -license check >/dev/null 2>&1; then
  fail "The Xcode license has not been accepted." "Run: sudo xcodebuild -license accept"
fi
if ! xcrun devicectl --version >/dev/null 2>&1; then
  fail "Xcode has not finished its first launch." "Open Xcode once and let it install its components, then run this again."
fi

if ! command -v xcodegen >/dev/null 2>&1; then
  command -v brew >/dev/null 2>&1 || fail "XcodeGen is required." "Install Homebrew from https://brew.sh, or XcodeGen from https://github.com/yonaskolb/XcodeGen."
  step "Installing XcodeGen"
  brew install xcodegen
fi

step "Finding your signing team"
team="${TEAM_ID:-}"
if [ -z "$team" ]; then
  teams="$(security find-identity -v -p codesigning | sed -n 's/.*"\(Apple Development: .*\)"$/\1/p' | while read -r identity; do
    security find-certificate -c "$identity" -p | openssl x509 -noout -subject -nameopt multiline | awk -F' = ' '/organizationalUnitName/ {print $2}'
  done | sort -u)"
  count="$(printf '%s' "$teams" | grep -c . || true)"
  if [ "$count" = 0 ]; then
    fail "No Apple Development certificate on this Mac." \
      "1. Open Xcode › Settings › Accounts and sign in with your Apple Account (a free one works)." \
      "2. Select it, click Manage Certificates…, then + › Apple Development." \
      "Then run this again."
  fi
  if [ "$count" -gt 1 ]; then
    fail "This Mac can sign for more than one team: $(echo "$teams" | tr '\n' ' ')" "Pick one: TEAM_ID=XXXXXXXXXX $0"
  fi
  team="$teams"
fi
echo "  team $team"

bundle="${BUNDLE_ID:-dev.ent.personal.$(echo "$team" | tr '[:upper:]' '[:lower:]')}"

step "Finding your iPhone"
xcrun devicectl list devices --json-output "$scratch/devices.json" >/dev/null 2>&1 || true
picked="$(/usr/bin/python3 - "$scratch/devices.json" "${DEVICE:-}" <<'PY'
import json, sys
path, wanted = sys.argv[1], sys.argv[2]
try:
    devices = json.load(open(path))["result"]["devices"]
except Exception:
    devices = []
phones = []
for d in devices:
    hw, dev, conn = d.get("hardwareProperties", {}), d.get("deviceProperties", {}), d.get("connectionProperties", {})
    if hw.get("platform") != "iOS" or hw.get("reality") != "physical":
        continue
    ids = {d.get("identifier"), hw.get("udid"), dev.get("name")}
    if wanted and wanted not in ids:
        continue
    reachable = conn.get("tunnelState") == "connected" or bool(conn.get("transportType"))
    phones.append((
        (reachable, conn.get("transportType") == "wired", conn.get("pairingState") == "paired"),
        hw.get("udid") or d.get("identifier"),
        dev.get("name", "iPhone"),
        conn.get("pairingState", ""),
        dev.get("developerModeStatus", ""),
        str(dev.get("osVersionNumber", "")),
    ))
phones.sort(reverse=True)
reachable = [p for p in phones if p[0][0]]
contenders = reachable or [p for p in phones if p[0][2]]
if not phones:
    print("none")
elif len(contenders) > 1 and not wanted:
    print("many\t" + ", ".join(p[2] for p in contenders))
else:
    _, udid, name, pairing, mode, version = phones[0]
    print("\t".join(["one", udid, name, pairing or "-", mode or "-", version or "-"]))
PY
)"
case "$picked" in
  none)
    fail "No iPhone found." \
      "Connect it with a USB cable that carries data, unlock it and tap Trust when it asks about this Mac." \
      "Then run this again."
    ;;
  many*)
    fail "More than one iPhone is connected: ${picked#many	}" "Pick one: DEVICE=\"<name>\" $0"
    ;;
esac
IFS=$'\t' read -r _ udid name pairing mode version <<<"$picked"
echo "  $name"
major="${version%%.*}"
if [ "$version" != - ] && [ "$major" -lt 26 ] 2>/dev/null; then
  fail "$name runs iOS $version, and ent needs iOS 26 or newer." "Update it in Settings › General › Software Update, then run this again."
fi
if [ "$pairing" != paired ]; then
  fail "$name has not trusted this Mac yet." "Unlock it, tap Trust when it asks about this Mac, enter its passcode, then run this again."
fi
if [ "$mode" != enabled ]; then
  fail "Developer Mode is off on $name." \
    "On the iPhone: Settings › Privacy & Security › Developer Mode (at the bottom) › On, then Restart." \
    "After the restart, unlock it and tap Turn On. Then run this again." \
    "If Developer Mode is not listed, open Xcode › Window › Devices and Simulators with the iPhone connected, then look again."
fi

cd "$here"
step "Generating Ent.xcodeproj"
xcodegen generate --spec project.yml --quiet

step "Building ent for $name as $bundle"
echo "  If macOS asks for the \"login\" keychain password for codesign, type your Mac login password and click Always Allow."
mkdir -p "$out"
if ! xcodebuild build \
  -project Ent.xcodeproj -scheme Ent -configuration Release \
  -destination 'generic/platform=iOS' -derivedDataPath "$out/DerivedData" \
  -allowProvisioningUpdates -allowProvisioningDeviceRegistration \
  DEVELOPMENT_TEAM="$team" PRODUCT_BUNDLE_IDENTIFIER="$bundle" \
  -quiet >"$out/build.log" 2>&1; then
  grep -E "error:" "$out/build.log" | sort -u | head -10 >&2 || true
  if grep -q "CodeSign failed" "$out/build.log"; then
    fail "Signing failed." \
      "If you clicked Deny, or the keychain password was refused, run this in Terminal and enter your Mac login password:" \
      "security set-key-partition-list -S apple-tool:,apple:,codesign: -s ~/Library/Keychains/login.keychain-db" \
      "Then run this again. Full log: $out/build.log"
  fi
  if grep -qiE "maximum number of apps|App ID limit" "$out/build.log"; then
    fail "Your free Apple Account has reached its limit of apps it can sign." "Delete another app you installed from Xcode from the iPhone, or wait 7 days. Full log: $out/build.log"
  fi
  fail "The build failed. Full log: $out/build.log"
fi
app="$out/DerivedData/Build/Products/Release-iphoneos/ent.app"

step "Installing on $name"
for attempt in 1 2 3 4 5 6 7 8 9 10 11 12; do
  if xcrun devicectl device install app --device "$udid" "$app" >"$out/install.log" 2>&1; then
    break
  fi
  if grep -q "locked" "$out/install.log" && [ "$attempt" -lt 12 ]; then
    [ "$attempt" = 1 ] && echo "  Unlock the iPhone to continue…"
    sleep 5
    continue
  fi
  cat "$out/install.log" >&2
  fail "Installing failed. Full log: $out/install.log"
done

step "Opening ent"
if ! xcrun devicectl device process launch --device "$udid" "$bundle" >"$out/launch.log" 2>&1; then
  echo
  if grep -q "explicitly trusted" "$out/launch.log"; then
    echo "ent is installed. Before it opens the first time, trust your developer profile on the iPhone:"
    echo "  Settings › General › VPN & Device Management › Apple Development: … › Trust"
    echo "Then tap ent on the home screen."
  else
    echo "ent is installed but could not be opened from here. Tap ent on the home screen."
  fi
fi

echo
echo "✓ ent is on $name."
echo "  A free Apple Account's signature lasts 7 days: run this script again to renew it."
