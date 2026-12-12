#!/bin/bash
set -euo pipefail

export DEBIAN_FRONTEND=noninteractive
export NEEDRESTART_SUSPEND=1
export NEEDRESTART_MODE=l
TOTAL=13
ARCH="$(dpkg --print-architecture)"

step() {
  echo "BAT_STEP $1/$TOTAL $2"
  echo "BAT_STEP $1/$TOTAL $2" > /dev/ttyS0 2>/dev/null || true
}

retry() {
  local n=0
  until "$@"; do
    n=$((n + 1))
    if [ "$n" -ge 5 ]; then
      return 1
    fi
    sleep $((n * 5))
  done
}

step 1 "Updating base system"
systemctl disable --now unattended-upgrades.service apt-daily.timer apt-daily-upgrade.timer 2>/dev/null || true
systemctl disable snapd.service snapd.socket snapd.seeded.service 2>/dev/null || true
echo 'APT::Get::Assume-Yes "true"; DPkg::Lock::Timeout "600";' > /etc/apt/apt.conf.d/90bat
mkdir -p /etc/needrestart/conf.d
echo "\$nrconf{restart} = 'l';" > /etc/needrestart/conf.d/90-bat.conf
retry apt-get update -q
retry apt-get -y -q -o Dpkg::Options::=--force-confold upgrade

step 2 "Installing developer tools"
retry apt-get install -y -q --no-install-recommends \
  build-essential pkg-config git git-lfs curl wget ca-certificates gnupg lsb-release software-properties-common \
  jq ripgrep fd-find unzip zip xz-utils tmux screen htop vim nano less file tree rsync openssh-client \
  openssh-server sqlite3 python3 python3-pip python3-venv python3-dev pipx ffmpeg imagemagick \
  net-tools iproute2 iputils-ping dnsutils lsof strace sudo locales bash-completion man-db \
  libssl-dev zlib1g-dev libffi-dev libsqlite3-dev cloud-guest-utils
ln -sf /usr/bin/fdfind /usr/local/bin/fd

step 3 "Creating the sandbox user"
if ! id user >/dev/null 2>&1; then
  useradd -m -s /bin/bash -G sudo user
fi
echo "user ALL=(ALL) NOPASSWD:ALL" > /etc/sudoers.d/90-bat-user
chmod 0440 /etc/sudoers.d/90-bat-user
passwd -d user >/dev/null
loginctl enable-linger user || true

step 4 "Installing Docker"
retry sh -c "curl -fsSL https://get.docker.com | sh"
usermod -aG docker user
systemctl enable docker containerd

step 5 "Installing GitHub CLI"
install -d -m 0755 /etc/apt/keyrings
retry curl -fsSL https://cli.github.com/packages/githubcli-archive-keyring.gpg -o /etc/apt/keyrings/githubcli-archive-keyring.gpg
chmod go+r /etc/apt/keyrings/githubcli-archive-keyring.gpg
echo "deb [arch=$ARCH signed-by=/etc/apt/keyrings/githubcli-archive-keyring.gpg] https://cli.github.com/packages stable main" > /etc/apt/sources.list.d/github-cli.list
retry apt-get update -q
retry apt-get install -y -q gh

step 6 "Installing Node.js, pnpm and Bun"
retry sh -c "curl -fsSL https://deb.nodesource.com/setup_24.x | bash -"
retry apt-get install -y -q nodejs
retry npm install -g pnpm@latest @playwright/mcp@latest
retry sudo -u user -H bash -c "curl -fsSL https://bun.sh/install | bash"

step 7 "Installing Go, Rust and uv"
GO_VERSION="$(curl -fsSL 'https://go.dev/VERSION?m=text' | head -n1)"
retry curl -fsSL "https://go.dev/dl/${GO_VERSION}.linux-${ARCH}.tar.gz" -o /tmp/go.tgz
rm -rf /usr/local/go
tar -C /usr/local -xzf /tmp/go.tgz
rm -f /tmp/go.tgz
retry sudo -u user -H bash -c "curl --proto '=https' --tlsv1.2 -fsSL https://sh.rustup.rs | sh -s -- -y --profile minimal"
retry sudo -u user -H bash -c "curl -LsSf https://astral.sh/uv/install.sh | sh"

step 8 "Installing Claude Code"
retry sudo -u user -H bash -c "curl -fsSL https://claude.ai/install.sh | bash"
ln -sf /home/user/.local/bin/claude /usr/local/bin/claude

step 9 "Installing the desktop"
retry apt-get install -y -q --no-install-recommends \
  xfce4 xfce4-terminal xfce4-taskmanager thunar mousepad tigervnc-standalone-server tigervnc-tools \
  dbus-x11 x11-xserver-utils x11-utils xdotool wmctrl xclip xsel \
  fonts-noto fonts-noto-color-emoji fonts-jetbrains-mono fonts-liberation adwaita-icon-theme-full elementary-xfce-icon-theme || \
retry apt-get install -y -q --no-install-recommends \
  xfce4 xfce4-terminal thunar mousepad tigervnc-standalone-server tigervnc-tools \
  dbus-x11 x11-xserver-utils x11-utils xdotool wmctrl xclip xsel fonts-noto fonts-noto-color-emoji fonts-liberation

step 10 "Installing Chrome"
if [ "$ARCH" = "amd64" ]; then
  retry curl -fsSL https://dl.google.com/linux/direct/google-chrome-stable_current_amd64.deb -o /tmp/chrome.deb
  retry apt-get install -y -q /tmp/chrome.deb
  rm -f /tmp/chrome.deb
  CHROME=/usr/bin/google-chrome-stable
  POLICY_DIR=/etc/opt/chrome/policies/managed
else
  retry apt-get install -y -q chromium-browser || retry apt-get install -y -q chromium
  CHROME="$(command -v chromium-browser || command -v chromium)"
  POLICY_DIR=/etc/chromium/policies/managed
fi
mkdir -p "$POLICY_DIR"
cat > "$POLICY_DIR/bat.json" <<JSON
{
  "ExtensionInstallForcelist": ["fcoeoabgfenejglbffodgkkbkcdhcgfn;https://clients2.google.com/service/update2/crx"],
  "DefaultBrowserSettingEnabled": false,
  "MetricsReportingEnabled": false,
  "PromotionalTabsEnabled": false,
  "BrowserSignin": 1,
  "PasswordManagerEnabled": false,
  "PasswordLeakDetectionEnabled": false
}
JSON
ln -sf "$CHROME" /usr/local/bin/bat-chrome-binary

step 11 "Installing browser and Android testing tools"
retry npm install -g chrome-devtools-mcp@latest agent-browser@latest @playwright/cli@latest agent-device@latest
export PLAYWRIGHT_BROWSERS_PATH=/opt/ms-playwright
install -d -m 0755 "$PLAYWRIGHT_BROWSERS_PATH"
PLAYWRIGHT_CORE="$(find "$(npm root -g)/@playwright/cli" -path '*/playwright-core/cli.js' | head -n1)"
retry node "$PLAYWRIGHT_CORE" install-deps webkit firefox
retry node "$PLAYWRIGHT_CORE" install webkit firefox
chown -R user:user "$PLAYWRIGHT_BROWSERS_PATH"
retry apt-get install -y -q --no-install-recommends scrcpy
for release in $(ls /lib/modules); do
  apt-get install -y -q --allow-change-held-packages "linux-modules-extra-$release" || echo "no extra kernel modules for $release"
done
retry curl -fsSL https://dl.google.com/android/repository/platform-tools-latest-linux.zip -o /tmp/platform-tools.zip
rm -rf /opt/platform-tools
unzip -q /tmp/platform-tools.zip -d /opt
rm -f /tmp/platform-tools.zip
ln -sf /opt/platform-tools/adb /usr/local/bin/adb
systemctl start docker
retry docker pull redroid/redroid:14.0.0-latest

step 12 "Configuring båt services"
install -d -m 0755 /usr/local/lib/bat /etc/bat
cat > /usr/local/lib/bat/load-agent <<'SH'
#!/bin/sh
set -e
[ -e /run/bat/agent-loaded ] && exit 0
mkdir -p /run/bat/seed
DEV="$(blkid -L batagent 2>/dev/null || true)"
if [ -z "$DEV" ]; then
  udevadm settle --timeout=10 2>/dev/null || true
  DEV="$(blkid -L batagent 2>/dev/null || blkid -L cidata 2>/dev/null || blkid -L CIDATA 2>/dev/null || true)"
fi
if [ -n "$DEV" ]; then
  mount -o ro "$DEV" /run/bat/seed 2>/dev/null || true
  if [ -f /run/bat/seed/bat-agent ] && ! cmp -s /run/bat/seed/bat-agent /usr/local/bin/bat-agent; then
    install -m 0755 /run/bat/seed/bat-agent /usr/local/bin/bat-agent.new
    mv /usr/local/bin/bat-agent.new /usr/local/bin/bat-agent
  fi
  umount /run/bat/seed 2>/dev/null || true
fi
ln -sf /usr/local/bin/bat-agent /usr/local/bin/expose
test -x /usr/local/bin/bat-agent
touch /run/bat/agent-loaded
SH
chmod 0755 /usr/local/lib/bat/load-agent

cat > /etc/systemd/system/bat-init.service <<'UNIT'
[Unit]
Description=båt early boot configuration
DefaultDependencies=no
ConditionKernelCommandLine=bat.ip
After=systemd-remount-fs.service
Before=network-pre.target systemd-networkd.service systemd-resolved.service bat-agent.service
Wants=network-pre.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/local/lib/bat/load-agent
ExecStart=/usr/local/bin/bat-agent init

[Install]
WantedBy=sysinit.target
UNIT

cat > /etc/systemd/system/bat-agent.service <<'UNIT'
[Unit]
Description=båt guest agent
DefaultDependencies=no
After=local-fs.target bat-init.service systemd-networkd.service systemd-resolved.service
Conflicts=shutdown.target
Before=shutdown.target

[Service]
ExecStartPre=-/sbin/modprobe -a vmw_vsock_virtio_transport isofs
ExecStartPre=/usr/local/lib/bat/load-agent
ExecStart=/usr/local/bin/bat-agent serve
Restart=always
RestartSec=1

[Install]
WantedBy=multi-user.target
UNIT

cat > /etc/systemd/system/bat-xvnc.service <<'UNIT'
[Unit]
Description=båt virtual display
After=network.target

[Service]
User=user
ExecStart=/usr/bin/Xvnc :1 -geometry 1920x1080 -depth 24 -SecurityTypes None -localhost yes -rfbport 5901 -AlwaysShared -AcceptSetDesktopSize=1 -UseBlacklist=0 -desktop bat
Restart=always
RestartSec=2

[Install]
WantedBy=multi-user.target
UNIT

cat > /etc/systemd/system/bat-desktop.service <<'UNIT'
[Unit]
Description=båt desktop session
After=bat-xvnc.service
Requires=bat-xvnc.service

[Service]
User=user
Environment=DISPLAY=:1
Environment=HOME=/home/user
WorkingDirectory=/home/user
ExecStartPre=/bin/sh -c 'for i in $(seq 1 50); do [ -e /tmp/.X11-unix/X1 ] && break; sleep 0.2; done; xset s off s noblank || true'
ExecStart=/usr/bin/dbus-launch --exit-with-session /usr/bin/startxfce4
Restart=always
RestartSec=3

[Install]
WantedBy=multi-user.target
UNIT

cat > /usr/local/bin/bat-chrome <<'SH'
#!/bin/sh
export DISPLAY="${DISPLAY:-:1}"
DATA="$HOME/.config/bat-chrome"
mkdir -p "$DATA" "$HOME/.config/google-chrome/NativeMessagingHosts"
[ -e "$DATA/NativeMessagingHosts" ] || ln -s "$HOME/.config/google-chrome/NativeMessagingHosts" "$DATA/NativeMessagingHosts"
exec /usr/local/bin/bat-chrome-binary --user-data-dir="$DATA" --remote-debugging-port=9222 --remote-debugging-address=127.0.0.1 --no-first-run --no-default-browser-check --password-store=basic --disable-dev-shm-usage --start-maximized --disable-background-timer-throttling --disable-renderer-backgrounding --disable-backgrounding-occluded-windows --disable-features=CalculateNativeWinOcclusion "$@"
SH
chmod 0755 /usr/local/bin/bat-chrome

cat > /usr/local/bin/bat-browser-mcp <<'SH'
#!/bin/sh
export DISPLAY="${DISPLAY:-:1}"
if ! curl -fsS --max-time 1 http://127.0.0.1:9222/json/version >/dev/null 2>&1; then
  nohup /usr/local/bin/bat-chrome >/dev/null 2>&1 &
  for i in $(seq 1 60); do
    curl -fsS --max-time 1 http://127.0.0.1:9222/json/version >/dev/null 2>&1 && break
    sleep 0.5
  done
fi
exec playwright-mcp --cdp-endpoint http://127.0.0.1:9222 --isolated --timeout-action 15000 --caps vision,pdf --init-page /usr/local/lib/bat/browser-init-page.ts --output-dir "$HOME/.cache/bat-browser" "$@"
SH
chmod 0755 /usr/local/bin/bat-browser-mcp

cat > /usr/local/lib/bat/browser-init-page.ts <<'TS'
export default async ({ page }) => {
  await page.bringToFront()
}
TS

install -d -o user -g user /home/user/.config/autostart /home/user/Desktop
cat > /home/user/.config/autostart/bat-chrome.desktop <<'DESKTOP'
[Desktop Entry]
Type=Application
Name=Chrome
Exec=/usr/local/bin/bat-chrome
X-GNOME-Autostart-enabled=true
DESKTOP
for f in light-locker xscreensaver xfce4-screensaver xfce4-power-manager; do
  printf '[Desktop Entry]\nHidden=true\n' > "/home/user/.config/autostart/$f.desktop"
done
cat > /home/user/Desktop/chrome.desktop <<'DESKTOP'
[Desktop Entry]
Type=Application
Name=Chrome
Icon=google-chrome
Exec=/usr/local/bin/bat-chrome
DESKTOP
chmod +x /home/user/Desktop/chrome.desktop
chown -R user:user /home/user/.config /home/user/Desktop

cat > /etc/profile.d/bat.sh <<'SH'
if [ -r /etc/bat/env ]; then
  set -a
  . /etc/bat/env
  set +a
fi
if [ -f "$HOME/.claude/.credentials.json" ]; then
  unset CLAUDE_CODE_OAUTH_TOKEN
fi
case ":$PATH:" in
  *":$HOME/.local/bin:"*) ;;
  *) PATH="$HOME/.local/bin:$HOME/.cargo/bin:$HOME/go/bin:$HOME/.bun/bin:/usr/local/go/bin:$PATH" ;;
esac
export PATH
export DISPLAY="${DISPLAY:-:1}"
export PLAYWRIGHT_BROWSERS_PATH="${PLAYWRIGHT_BROWSERS_PATH:-/opt/ms-playwright}"
SH
grep -q 'profile.d/bat.sh' /etc/bash.bashrc || echo '[ -r /etc/profile.d/bat.sh ] && . /etc/profile.d/bat.sh' >> /etc/bash.bashrc

cat > /etc/motd <<'MOTD'

  båt sandbox · persistent microVM
  · claude          Claude Code, signed in with your subscription
  · gh, git         authenticated with your GitHub App
  · expose <port>   get a preview URL for a port
  · desktop         XFCE + Chrome on display :1 (open it from the dashboard)
  · bat-android     an Android 14 phone in this sandbox, mirrored on the desktop

MOTD
chmod -x /etc/update-motd.d/* 2>/dev/null || true

systemctl enable bat-init.service bat-agent.service bat-xvnc.service bat-desktop.service
for unit in apport.service ModemManager.service multipathd.service multipathd.socket lxd-installer.socket \
  snapd.apparmor.service lvm2-monitor.service dm-event.socket lvm2-lvmpolld.socket iscsid.socket open-iscsi.service \
  grub-common.service grub-initrd-fallback.service keyboard-setup.service setvtrgb.service console-setup.service \
  e2scrub_reap.service e2scrub_all.timer rsyslog.service sysstat.service sysstat-collect.timer sysstat-summary.timer \
  motd-news.timer fwupd-refresh.timer man-db.timer update-notifier-download.timer update-notifier-motd.timer \
  dpkg-db-backup.timer systemd-networkd-wait-online.service getty@tty1.service; do
  systemctl mask "$unit" 2>/dev/null || true
done
apt-mark hold $(dpkg-query -W -f '${Package}\n' 'linux-image-*' 'linux-modules-*' 'linux-generic*' 'linux-virtual*' 'linux-headers-*' 2>/dev/null) >/dev/null 2>&1 || true
systemctl set-default multi-user.target

step 13 "Cleaning up"
apt-get autoremove -y -q
apt-get clean
rm -rf /var/lib/apt/lists/* /tmp/* /var/tmp/* /root/.cache /home/user/.cache /home/user/.npm
rm -f /etc/ssh/ssh_host_*
truncate -s 0 /etc/machine-id
rm -f /var/lib/dbus/machine-id
rm -f /etc/netplan/50-cloud-init.yaml
cloud-init clean --logs --seed
fstrim -av || true
sync
echo "provision complete"
