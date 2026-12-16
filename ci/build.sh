#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

VERSION="${1:?usage: ci/build.sh <version>}"
: "${ENT_RELEASE_SIGNING_KEY:?set ENT_RELEASE_SIGNING_KEY}"
export ENT_RELEASE_SIGNING_KEY
RELEASE_PUBLIC_KEY="$(go run ./cmd/ent release public-key)"
ENT_BUILD="$(git rev-parse --short=7 HEAD)"
TARGET="${CARGO_TARGET_DIR:-apps/desktop/target}"
export ENT_BUILD ENT_RELEASE_PUBLIC_KEY="$RELEASE_PUBLIC_KEY"

rm -rf dist dist-desktop
make dist VERSION="$VERSION" RELEASE_PUBLIC_KEY="$RELEASE_PUBLIC_KEY" >/dev/null

mkdir -p dist-desktop
cargo build --quiet --release --manifest-path apps/desktop/Cargo.toml
cp "$TARGET/release/ent-desktop" dist-desktop/ent-desktop-linux-x86_64
GPUI_SHADERS_DIR="$PWD/apps/desktop/assets/d3d11-shaders" cargo build --quiet --release --target x86_64-pc-windows-gnu --manifest-path apps/desktop/Cargo.toml
cp "$TARGET/x86_64-pc-windows-gnu/release/ent-desktop.exe" dist-desktop/ent-desktop-windows-x86_64.exe
cp dist-desktop/ent-desktop-linux-x86_64 dist-desktop/ent-desktop-windows-x86_64.exe dist/

make sign manifest VERSION="$VERSION" RELEASE_PUBLIC_KEY="$RELEASE_PUBLIC_KEY" >/dev/null
(cd dist && sha256sum ent-* manifest.json > checksums.txt)

python3 - "$ENT_BUILD" dist-desktop <<'PY'
import datetime, hashlib, json, os, sys
build, folder = sys.argv[1], sys.argv[2]
files = {}
for name in sorted(os.listdir(folder)):
    data = open(os.path.join(folder, name), "rb").read()
    files[name] = {"sha256": hashlib.sha256(data).hexdigest(), "size": len(data)}
manifest = {"build": build, "date": datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%d %H:%M"), "files": files}
open(os.path.join(folder, "ent-desktop.json"), "w").write(json.dumps(manifest, indent=2) + "\n")
PY
go run -ldflags "-X github.com/Askrike/ent/internal/version.Version=v0.1.0-desktop.$ENT_BUILD" ./cmd/ent release sign dist-desktop/ent-desktop.json
echo "built $VERSION ($ENT_BUILD) into dist/ and dist-desktop/"
