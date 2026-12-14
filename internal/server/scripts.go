package server

const installWorkerScript = `#!/bin/sh
set -eu

BAT_URL="__BAT_URL__"
TOKEN="${BAT_JOIN_TOKEN:-}"
NAME=""
GROUP=""
INSECURE=""

while [ $# -gt 0 ]; do
  case "$1" in
    --token) TOKEN="$2"; shift 2 ;;
    --name) NAME="$2"; shift 2 ;;
    --group) GROUP="$2"; shift 2 ;;
    --url) BAT_URL="$2"; shift 2 ;;
    --insecure-http) INSECURE=1; shift ;;
    *) echo "unknown argument: $1" >&2; exit 1 ;;
  esac
done

say() { printf '\033[1;36m==>\033[0m %s\n' "$*"; }
die() { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }

case "$BAT_URL" in
  https://*) ;;
  http://localhost|http://localhost[:/]*|http://127.*|http://\[::1\]*) ;;
  http://*) [ -n "$INSECURE" ] || die "$BAT_URL uses plain http, so the binary and this worker's token would cross the network unencrypted. Use https, or add --insecure-http if the network in between is trusted." ;;
  *) die "$BAT_URL must start with https://" ;;
esac

[ "$(uname -s)" = "Linux" ] || die "ent workers run on Linux"
[ "$(id -u)" -eq 0 ] || die "run this script as root (pipe it to 'sudo sh')"

case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) die "unsupported architecture $(uname -m)" ;;
esac

if [ ! -e /dev/kvm ]; then
  die "/dev/kvm is missing. Enable virtualization (VT-x/AMD-V) in the BIOS, load the kvm module, or enable nested virtualization if this is a VM."
fi

say "Installing system packages"
if command -v apt-get >/dev/null 2>&1; then
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -qq
  apt-get install -y -qq qemu-utils iproute2 nftables iptables ca-certificates curl >/dev/null
elif command -v dnf >/dev/null 2>&1; then
  dnf install -y -q qemu-img iproute nftables iptables ca-certificates curl
elif command -v pacman >/dev/null 2>&1; then
  pacman -Sy --noconfirm --needed qemu-img iproute2 nftables iptables ca-certificates curl
else
  die "unsupported distribution: install qemu-img, iproute2, nftables and curl, then rerun"
fi

say "Downloading ent from $BAT_URL"
TMP="$(mktemp)"
curl -fsSL "$BAT_URL/download/bat-linux-$ARCH" -o "$TMP"
install -m 0755 "$TMP" /usr/local/bin/bat
ln -sfn bat /usr/local/bin/ent
rm -f "$TMP"

if [ -n "$TOKEN" ]; then
  say "Registering this server"
  BAT_JOIN_TOKEN="$TOKEN" /usr/local/bin/bat worker join --url "$BAT_URL" ${INSECURE:+--insecure-http} ${NAME:+--name "$NAME"} ${GROUP:+--group "$GROUP"}
else
  say "No join token given; updating the binary only"
  systemctl restart bat-worker 2>/dev/null || true
fi

say "Done. Follow the logs with: journalctl -fu bat-worker"
`

const installCLIScript = `#!/bin/sh
set -eu

BAT_URL="__BAT_URL__"

EXE=""
case "$(uname -s)" in
  Linux) OS=linux ;;
  Darwin) OS=darwin ;;
  MINGW*|MSYS*|CYGWIN*) OS=windows; EXE=.exe ;;
  *) echo "ent runs on Linux, macOS and Windows, not $(uname -s)" >&2; exit 1 ;;
esac

case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) echo "unsupported architecture $(uname -m)" >&2; exit 1 ;;
esac

DIR="${BAT_INSTALL_DIR:-$HOME/.local/bin}"
mkdir -p "$DIR"
TMP="$(mktemp)"
curl -fsSL "$BAT_URL/download/bat-$OS-$ARCH$EXE" -o "$TMP"
chmod +x "$TMP"
if [ "$OS" = windows ]; then
  for NAME in ent bat; do
    [ -e "$DIR/$NAME$EXE" ] || continue
    rm -f "$DIR/$NAME$EXE.old" "$DIR/$NAME$EXE".*.old 2>/dev/null || true
    OLD="$DIR/$NAME$EXE.old"
    [ -e "$OLD" ] && OLD="$DIR/$NAME$EXE.$$.old"
    mv -f "$DIR/$NAME$EXE" "$OLD" 2>/dev/null || true
  done
fi
mv -f "$TMP" "$DIR/ent$EXE"
if [ "$OS" = windows ]; then
  cp -f "$DIR/ent$EXE" "$DIR/bat$EXE"
else
  ln -sfn ent "$DIR/bat"
fi
printf '\033[32m✓\033[0m installed ent to %s\n' "$DIR/ent$EXE"

if [ "$OS" = windows ] && command -v powershell.exe >/dev/null 2>&1; then
  WINDIR_BAT="$(cygpath -w "$DIR")"
  powershell.exe -NoProfile -Command "\$d = '$WINDIR_BAT'; \$p = [Environment]::GetEnvironmentVariable('Path', 'User'); if ((\$p -split ';') -notcontains \$d) { [Environment]::SetEnvironmentVariable('Path', ((@(\$p, \$d) | Where-Object { \$_ }) -join ';'), 'User') }" >/dev/null 2>&1 || true
fi

case ":$PATH:" in
  *":$DIR:"*) ;;
  *)
    case "$(basename "${SHELL:-sh}")" in
      zsh) RC="${ZDOTDIR:-$HOME}/.zshrc"; LINE="export PATH=\"$DIR:\$PATH\"" ;;
      bash) if [ "$OS" = darwin ]; then RC="$HOME/.bash_profile"; else RC="$HOME/.bashrc"; fi; LINE="export PATH=\"$DIR:\$PATH\"" ;;
      fish) RC="$HOME/.config/fish/config.fish"; LINE="fish_add_path $DIR" ;;
      *) RC="$HOME/.profile"; LINE="export PATH=\"$DIR:\$PATH\"" ;;
    esac
    mkdir -p "$(dirname "$RC")"
    if ! grep -qsF "$LINE" "$RC"; then
      printf '\n%s\n' "$LINE" >> "$RC"
    fi
    printf '\033[32m✓\033[0m added %s to your PATH in %s\n' "$DIR" "$RC"
    BAT_NEW_PATH="$DIR"
    export BAT_NEW_PATH
    ;;
esac

if ! (: </dev/tty) 2>/dev/null; then
  echo "Run this next: ent login $BAT_URL"
  exit 0
fi

RUN=""
if [ "$OS" = windows ]; then
  case "$(tty </dev/tty 2>/dev/null)" in
    /dev/pty*) if command -v winpty >/dev/null 2>&1; then RUN=winpty; fi ;;
  esac
fi

$RUN "$DIR/ent$EXE" login "$BAT_URL" </dev/tty
exec $RUN "$DIR/ent$EXE" setup </dev/tty
`

const installCLIPowerShellScript = `& {
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

$BatUrl = '__BAT_URL__'
$Arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$Dir = if ($env:BAT_INSTALL_DIR) { $env:BAT_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\ent' }
New-Item -ItemType Directory -Force -Path $Dir | Out-Null
$Exe = Join-Path $Dir 'ent.exe'
$Tmp = "$Exe.download"
Invoke-WebRequest -UseBasicParsing -Uri "$BatUrl/download/bat-windows-$Arch.exe" -OutFile $Tmp
Remove-Item -Force -ErrorAction SilentlyContinue "$Exe.old", "$Exe.*.old"
$Old = if (Test-Path "$Exe.old") { "$Exe.$PID.old" } else { "$Exe.old" }
if (Test-Path $Exe) { Move-Item $Exe $Old }
Move-Item $Tmp $Exe
Copy-Item -Force $Exe (Join-Path $Dir 'bat.exe')
Write-Host "installed ent to $Exe"

$UserPath = [Environment]::GetEnvironmentVariable('Path', 'User')
if (($UserPath -split ';') -notcontains $Dir) {
  [Environment]::SetEnvironmentVariable('Path', ((@($UserPath, $Dir) | Where-Object { $_ }) -join ';'), 'User')
  Write-Host "added $Dir to your PATH"
}
if (($env:Path -split ';') -notcontains $Dir) { $env:Path = "$env:Path;$Dir" }

& $Exe login $BatUrl
if ($LASTEXITCODE -eq 0) { & $Exe setup }
}
`
