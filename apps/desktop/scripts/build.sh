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
  for target in aarch64-apple-darwin x86_64-apple-darwin; do
    rustup target add "$target" >/dev/null
    cargo build --release --manifest-path "$here/Cargo.toml" --target "$target"
  done
  mkdir -p "$out"
  lipo -create -output "$out/ent-desktop-macos-universal" \
    "$here/target/aarch64-apple-darwin/release/ent-desktop" \
    "$here/target/x86_64-apple-darwin/release/ent-desktop"
  echo "built $out/ent-desktop-macos-universal"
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
