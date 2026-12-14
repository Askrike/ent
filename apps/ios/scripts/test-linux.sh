#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")/.." && pwd)"
swift_bin="${SWIFT:-$(command -v swift || echo /opt/swift/usr/bin/swift)}"
if [ ! -x "$swift_bin" ]; then
  echo "Swift is not installed. Get the toolchain for your distribution from https://www.swift.org/install/linux/ (6.0 or newer)." >&2
  exit 1
fi

cd "$here/EntKit"
if [ "${1:-}" = "--live" ]; then
  if [ -z "${ENT_LIVE_URL:-}" ] || [ -z "${ENT_LIVE_TOKEN:-}" ]; then
    echo "Set ENT_LIVE_URL and ENT_LIVE_TOKEN to run the live tests; add ENT_LIVE_E2E=1 to also create, steer and delete a test sandbox." >&2
    exit 1
  fi
fi
nice -n 10 "$swift_bin" test --parallel
