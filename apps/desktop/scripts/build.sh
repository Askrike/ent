#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")/.." && pwd)"
out="$here/dist"
jobs="${CARGO_BUILD_JOBS:-4}"
cargo_nice() { CARGO_BUILD_JOBS="$jobs" nice -n 15 cargo "$@"; }

linux() {
  cargo_nice build --release --manifest-path "$here/Cargo.toml"
  mkdir -p "$out"
  cp "$here/target/release/ent-desktop" "$out/ent-desktop-linux-x86_64"
  echo "built $out/ent-desktop-linux-x86_64"
}

compile_windows_shaders() {
  local dll="${D3DCOMPILER_DLL:-}"
  if [ -z "$dll" ] || [ ! -f "$dll" ]; then
    cat >&2 <<'MSG'
Windows release builds need gpui's D3D11 shaders compiled to .cso files, which only Microsoft's
HLSL compiler (fxc / d3dcompiler_47.dll) produces. Either:
  - set GPUI_SHADERS_DIR to a folder with the 16 .cso files from gpui_renderer_d3d11's OUT_DIR
    in any Windows build of gpui 0.3.0, or
  - set D3DCOMPILER_DLL to a 64-bit d3dcompiler_47.dll (it ships redistributable with the
    Windows SDK) and this script compiles them under Wine with tools/hlslc.c.
MSG
    exit 1
  fi
  local hlsl
  hlsl="$(ls -d "${CARGO_HOME:-$HOME/.cargo}"/registry/src/*/gpui_renderer_d3d11-0.3.0/src/shaders.hlsl | head -1)"
  local work="$here/target/shaders"
  mkdir -p "$work"
  x86_64-w64-mingw32-gcc -O2 -o "$work/hlslc.exe" "$here/tools/hlslc.c" -ld3dcompiler_47
  cp "$dll" "$work/d3dcompiler_47.dll"
  for module in quad opaque_quad shadow path_tile underline monochrome_sprite subpixel_sprite polychrome_sprite; do
    WINEDEBUG=-all WINEDLLOVERRIDES=d3dcompiler_47=n wine "$work/hlslc.exe" "$hlsl" "${module}_vertex" vs_4_1 "$work/${module}_vs.cso"
    WINEDEBUG=-all WINEDLLOVERRIDES=d3dcompiler_47=n wine "$work/hlslc.exe" "$hlsl" "${module}_fragment" ps_4_1 "$work/${module}_ps.cso"
  done
  export GPUI_SHADERS_DIR="$work"
}

windows() {
  rustup target add x86_64-pc-windows-gnu >/dev/null
  if [ -z "${GPUI_SHADERS_DIR:-}" ]; then
    cargo_nice fetch --manifest-path "$here/Cargo.toml" --target x86_64-pc-windows-gnu
    compile_windows_shaders
  fi
  cargo_nice build --release --manifest-path "$here/Cargo.toml" --target x86_64-pc-windows-gnu
  mkdir -p "$out"
  cp "$here/target/x86_64-pc-windows-gnu/release/ent-desktop.exe" "$out/ent-desktop-windows-x86_64.exe"
  echo "built $out/ent-desktop-windows-x86_64.exe"
}

windows_check() {
  rustup target add x86_64-pc-windows-gnu >/dev/null
  cargo_nice build --profile wincheck --manifest-path "$here/Cargo.toml" --target x86_64-pc-windows-gnu
  echo "built $here/target/x86_64-pc-windows-gnu/wincheck/ent-desktop.exe (placeholder shaders: proves the code compiles and links for Windows, cannot render)"
}

macos() {
  if [ "$(uname -s)" != "Darwin" ]; then
    cat >&2 <<'MSG'
macOS builds need Apple's SDK (AppKit, Metal, CoreText and friends) to link, and gpui compiles its
Metal shaders with xcrun. Apple licenses the SDK and Xcode only for use on Apple hardware, so this
target is built on a Mac: run `scripts/build.sh macos` there (Xcode command line tools installed).
MSG
    exit 1
  fi
  local targets=("$(uname -m | sed 's/arm64/aarch64/')-apple-darwin")
  if command -v rustup >/dev/null 2>&1; then
    targets=(aarch64-apple-darwin x86_64-apple-darwin)
  fi
  local binaries=()
  for target in "${targets[@]}"; do
    command -v rustup >/dev/null 2>&1 && rustup target add "$target" >/dev/null
    cargo build --release --manifest-path "$here/Cargo.toml" --target "$target"
    binaries+=("$here/target/$target/release/ent-desktop")
  done
  mkdir -p "$out"
  lipo -create -output "$out/ent-desktop-macos" "${binaries[@]}"
  macos_app "$out/ent-desktop-macos"
  echo "built $out/ent-desktop-macos and $out/ent.app"
}

macos_app() {
  local binary="$1" app="$out/ent.app"
  local version
  version="$(sed -n 's/^version = "\(.*\)"/\1/p' "$here/Cargo.toml" | head -1)"
  rm -rf "$app"
  mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
  cp "$binary" "$app/Contents/MacOS/ent"
  macos_icon "$app/Contents/Resources/ent.icns"
  cat > "$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key><string>ent</string>
  <key>CFBundleDisplayName</key><string>ent</string>
  <key>CFBundleIdentifier</key><string>com.askrike.ent.desktop</string>
  <key>CFBundleExecutable</key><string>ent</string>
  <key>CFBundleIconFile</key><string>ent</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$version</string>
  <key>CFBundleVersion</key><string>$version</string>
  <key>LSMinimumSystemVersion</key><string>13.0</string>
  <key>LSApplicationCategoryType</key><string>public.app-category.developer-tools</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSSupportsAutomaticGraphicsSwitching</key><true/>
</dict>
</plist>
PLIST
  codesign --force --deep --sign "${MACOS_SIGNING_IDENTITY:-$(macos_local_identity)}" "$app"
}

macos_local_identity() {
  local name="ent local code signing"
  local keychain="$HOME/Library/Keychains/login.keychain-db"
  if security find-certificate -c "$name" "$keychain" >/dev/null 2>&1; then
    echo "$name"
    return
  fi
  local dir pass
  dir="$(mktemp -d)"
  pass="$(openssl rand -hex 16)"
  cat > "$dir/cert.cnf" <<CNF
[req]
distinguished_name = dn
x509_extensions = ext
prompt = no
[dn]
CN = $name
[ext]
basicConstraints = critical,CA:false
keyUsage = critical,digitalSignature
extendedKeyUsage = critical,codeSigning
CNF
  if openssl req -x509 -newkey rsa:2048 -nodes -days 3650 -config "$dir/cert.cnf" -keyout "$dir/key.pem" -out "$dir/cert.pem" >/dev/null 2>&1 &&
    { openssl pkcs12 -export -legacy -inkey "$dir/key.pem" -in "$dir/cert.pem" -name "$name" -passout "pass:$pass" -out "$dir/identity.p12" >/dev/null 2>&1 ||
      openssl pkcs12 -export -inkey "$dir/key.pem" -in "$dir/cert.pem" -name "$name" -passout "pass:$pass" -out "$dir/identity.p12" >/dev/null 2>&1; } &&
    security import "$dir/identity.p12" -k "$keychain" -P "$pass" -T /usr/bin/codesign >/dev/null 2>&1; then
    echo "created the signing certificate \"$name\" in your login keychain, so the keychain keeps trusting ent across rebuilds; macOS may ask for your password once to trust it" >&2
    security add-trusted-cert -r trustRoot -p codeSign -k "$keychain" "$dir/cert.pem" >&2 || true
    rm -rf "$dir"
    echo "$name"
    return
  fi
  rm -rf "$dir"
  echo "could not create a local signing certificate, signing ad hoc: the keychain will ask again after every rebuild" >&2
  echo "-"
}

macos_icon() {
  local source="$here/../ios/Ent/Assets.xcassets/AppIcon.appiconset/icon-1024.png"
  local iconset="$here/target/ent.iconset"
  rm -rf "$iconset"
  mkdir -p "$iconset"
  for size in 16 32 128 256 512; do
    sips -z "$size" "$size" "$source" --out "$iconset/icon_${size}x${size}.png" >/dev/null
    sips -z $((size * 2)) $((size * 2)) "$source" --out "$iconset/icon_${size}x${size}@2x.png" >/dev/null
  done
  iconutil -c icns "$iconset" -o "$1"
}

bench() {
  linux
  "$here/target/release/ent-desktop" --bench-scroll "$@"
}

case "${1:-linux}" in
  linux) linux ;;
  windows) windows ;;
  windows-check) windows_check ;;
  macos) macos ;;
  bench) shift; bench "$@" ;;
  all) linux; windows; macos ;;
  *) echo "usage: scripts/build.sh [linux|windows|windows-check|macos|bench|all]" >&2; exit 2 ;;
esac
