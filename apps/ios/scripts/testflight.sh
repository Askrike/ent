#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")/.." && pwd)"
out="$here/build/release"

missing=()
for name in TEAM_ID ASC_KEY_ID ASC_ISSUER_ID ASC_KEY_PATH; do
  [ -n "${!name:-}" ] || missing+=("$name")
done
if [ ${#missing[@]} -gt 0 ]; then
  echo "Set ${missing[*]}." >&2
  echo "TEAM_ID is the paid Apple Developer team ID; ASC_KEY_ID, ASC_ISSUER_ID and ASC_KEY_PATH (the AuthKey_*.p8 file) come from an App Store Connect API key with the App Manager role." >&2
  exit 1
fi
[ -f "$ASC_KEY_PATH" ] || { echo "No key file at $ASC_KEY_PATH" >&2; exit 1; }

if ! command -v xcodegen >/dev/null 2>&1; then
  command -v brew >/dev/null 2>&1 || { echo "Install XcodeGen: https://github.com/yonaskolb/XcodeGen" >&2; exit 1; }
  brew install xcodegen
fi

build_number="${BUILD_NUMBER:-$(date -u +%Y%m%d%H%M)}"
auth=(-allowProvisioningUpdates -authenticationKeyPath "$ASC_KEY_PATH" -authenticationKeyID "$ASC_KEY_ID" -authenticationKeyIssuerID "$ASC_ISSUER_ID")

cd "$here"
rm -rf "$out"
mkdir -p "$out"

echo "› Generating Ent.xcodeproj"
xcodegen generate --spec project.yml --quiet

echo "› Archiving build $build_number"
xcodebuild archive \
  -project Ent.xcodeproj -scheme Ent -configuration Release \
  -destination generic/platform=iOS \
  -archivePath "$out/Ent.xcarchive" \
  DEVELOPMENT_TEAM="$TEAM_ID" CURRENT_PROJECT_VERSION="$build_number" \
  "${auth[@]}" -quiet

cat > "$out/ExportOptions.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>method</key><string>app-store-connect</string>
  <key>destination</key><string>${DESTINATION:-upload}</string>
  <key>teamID</key><string>$TEAM_ID</string>
  <key>signingStyle</key><string>automatic</string>
  <key>manageAppVersionAndBuildNumber</key><false/>
  <key>uploadSymbols</key><true/>
  <key>testFlightInternalTestingOnly</key><false/>
</dict>
</plist>
PLIST

echo "› Exporting and uploading to App Store Connect"
xcodebuild -exportArchive \
  -archivePath "$out/Ent.xcarchive" \
  -exportOptionsPlist "$out/ExportOptions.plist" \
  -exportPath "$out/export" \
  "${auth[@]}"

echo
echo "Uploaded build $build_number. It appears in App Store Connect › TestFlight after processing, usually 5 to 15 minutes."
