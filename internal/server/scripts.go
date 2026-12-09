package server

const installWorkerScript = `#!/bin/sh
set -eu

BAT_URL="__BAT_URL__"
TOKEN=""
NAME=""

while [ $# -gt 0 ]; do
  case "$1" in
    --token) TOKEN="$2"; shift 2 ;;
    --name) NAME="$2"; shift 2 ;;
    --url) BAT_URL="$2"; shift 2 ;;
    *) echo "unknown argument: $1" >&2; exit 1 ;;
  esac
done

say() { printf '\033[1;36m==>\033[0m %s\n' "$*"; }
die() { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }

[ "$(uname -s)" = "Linux" ] || die "bat workers run on Linux"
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

say "Downloading bat from $BAT_URL"
TMP="$(mktemp)"
curl -fsSL "$BAT_URL/download/bat-linux-$ARCH" -o "$TMP"
install -m 0755 "$TMP" /usr/local/bin/bat
rm -f "$TMP"

if [ -n "$TOKEN" ]; then
  say "Registering this server"
  /usr/local/bin/bat worker join --url "$BAT_URL" --token "$TOKEN" ${NAME:+--name "$NAME"}
else
  say "No --token given; updating the binary only"
  systemctl restart bat-worker 2>/dev/null || true
fi

say "Done. Follow the logs with: journalctl -fu bat-worker"
`

const installCLIScript = `#!/bin/sh
set -eu

BAT_URL="__BAT_URL__"
BAT_INVITE="__BAT_INVITE__"

case "$(uname -s)" in
  Linux) OS=linux ;;
  Darwin) OS=darwin ;;
  *) echo "bat runs on Linux and macOS, not $(uname -s)" >&2; exit 1 ;;
esac

case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) echo "unsupported architecture $(uname -m)" >&2; exit 1 ;;
esac

DIR="${BAT_INSTALL_DIR:-$HOME/.local/bin}"
mkdir -p "$DIR"
TMP="$(mktemp)"
curl -fsSL "$BAT_URL/download/bat-$OS-$ARCH" -o "$TMP"
chmod +x "$TMP"
mv -f "$TMP" "$DIR/bat"
printf '\033[32m✓\033[0m installed bat to %s\n' "$DIR/bat"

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
  echo "Run this next: bat login $BAT_URL"
  exit 0
fi

if [ -n "$BAT_INVITE" ]; then
  "$DIR/bat" login "$BAT_URL" --invite "$BAT_INVITE" </dev/tty
else
  "$DIR/bat" login "$BAT_URL" </dev/tty
fi
exec "$DIR/bat" setup </dev/tty
`

const expiredInviteScript = `#!/bin/sh
echo "This båt invite was already used or has expired. Ask the admin of the server for a new one." >&2
exit 1
`
