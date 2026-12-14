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

shaders_dir="$here/assets/d3d11-shaders"

compile_windows_shaders() {
  local work="$here/target/shaders"
  local nupkg="$work/d3dx.nupkg"
  mkdir -p "$work/run" "$shaders_dir"
  curl -fsSL -o "$nupkg" https://api.nuget.org/v3-flatcontainer/microsoft.dxsdk.d3dx/9.29.952.8/microsoft.dxsdk.d3dx.9.29.952.8.nupkg
  unzip -o -q -j "$nupkg" build/native/release/bin/x64/D3DCompiler_43.dll -d "$work/run"
  mv "$work/run/D3DCompiler_43.dll" "$work/run/d3dcompiler_43.dll"
  x86_64-w64-mingw32-gcc -O2 -o "$work/run/hlslc.exe" "$here/tools/hlslc.c" -ld3dcompiler_43
  local hlsl
  hlsl="$(ls -d "${CARGO_HOME:-$HOME/.cargo}"/registry/src/*/gpui_renderer_d3d11-0.3.0/src/shaders.hlsl | head -1)"
  for module in quad opaque_quad shadow path_tile underline monochrome_sprite subpixel_sprite polychrome_sprite; do
    for stage in vertex:vs fragment:ps; do
      WINEDEBUG=-all WINEPREFIX="$work/wineprefix" WINEDLLOVERRIDES=d3dcompiler_43=n \
        wine "$work/run/hlslc.exe" "$hlsl" "${module}_${stage%%:*}" "${stage##*:}_4_1" "$shaders_dir/${module}_${stage##*:}.cso"
    done
  done
}

windows() {
  rustup target add x86_64-pc-windows-gnu >/dev/null
  if [ "${1:-}" = "--recompile-shaders" ]; then
    cargo_nice fetch --manifest-path "$here/Cargo.toml" --target x86_64-pc-windows-gnu
    compile_windows_shaders
  fi
  GPUI_SHADERS_DIR="${GPUI_SHADERS_DIR:-$shaders_dir}" cargo_nice build --release --manifest-path "$here/Cargo.toml" --target x86_64-pc-windows-gnu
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
  for target in aarch64-apple-darwin x86_64-apple-darwin; do
    rustup target add "$target" >/dev/null
    cargo build --release --manifest-path "$here/Cargo.toml" --target "$target"
  done
  mkdir -p "$out"
  lipo -create -output "$out/ent-desktop-macos-universal" \
    "$here/target/aarch64-apple-darwin/release/ent-desktop" \
    "$here/target/x86_64-apple-darwin/release/ent-desktop"
  bundle_macos "$out/ent-desktop-macos-universal"
  echo "built $out/ent-desktop-macos-universal and $out/ent.app"
}

bundle_macos() {
  local app="$out/ent.app"
  local iconset="$here/target/ent.iconset"
  rm -rf "$app" "$iconset"
  mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources" "$iconset"
  cp "$1" "$app/Contents/MacOS/ent-desktop"
  for px in 16 32 128 256 512; do
    sips -z "$px" "$px" "$here/assets/app/icon-512.png" --out "$iconset/icon_${px}x${px}.png" >/dev/null
    double=$((px * 2))
    if [ "$double" -le 512 ]; then
      sips -z "$double" "$double" "$here/assets/app/icon-512.png" --out "$iconset/icon_${px}x${px}@2x.png" >/dev/null
    fi
  done
  iconutil -c icns "$iconset" -o "$app/Contents/Resources/ent.icns"
  version="$(sed -n 's/^version = "\(.*\)"/\1/p' "$here/Cargo.toml" | head -1)"
  cat > "$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key><string>ent</string>
  <key>CFBundleDisplayName</key><string>ent</string>
  <key>CFBundleIdentifier</key><string>dev.ent.desktop</string>
  <key>CFBundleExecutable</key><string>ent-desktop</string>
  <key>CFBundleIconFile</key><string>ent</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$version</string>
  <key>CFBundleVersion</key><string>$version</string>
  <key>LSMinimumSystemVersion</key><string>12.0</string>
  <key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
PLIST
}

bench() {
  linux
  "$here/target/release/ent-desktop" --bench-scroll "$@"
}

case "${1:-linux}" in
  linux) linux ;;
  windows) shift; windows "$@" ;;
  windows-check) windows_check ;;
  macos) macos ;;
  bench) shift; bench "$@" ;;
  all) linux; windows; macos ;;
  *) echo "usage: scripts/build.sh [linux|windows|windows-check|macos|bench|all]" >&2; exit 2 ;;
esac
