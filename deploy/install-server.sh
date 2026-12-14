#!/bin/sh
set -eu

REPO="Askrike/ent"
IMAGE="${BAT_IMAGE:-ghcr.io/askrike/ent:latest}"
DIR="${BAT_DIR:-/opt/bat}"
TARGET=""
ADMIN=""
EMAIL=""
SECRET_KEY=""
WORKER=ask

usage() {
  cat <<USAGE
Install the ent control plane on this server.

  curl -fsSL https://raw.githubusercontent.com/$REPO/main/deploy/install-server.sh | sudo sh -s -- ent.example.com

Point ent.example.com and *.ent.example.com at this server first.

Options:
  --admin <github-user>  only this GitHub account can become the admin
  --email <address>      contact address for Let's Encrypt
  --worker               also run sandboxes on this machine, without asking
  --no-worker            do not run sandboxes on this machine
  --dir <path>           where to keep docker-compose.yml (default /opt/bat)
  --secret-key <path>    keep the key that encrypts secrets in the database in
                         this host file, outside the data volume, mounted as a
                         Docker secret (created if missing)

Give http://localhost:8080 instead of a domain to try ent without HTTPS.
Run the same command again to update.
USAGE
}

while [ $# -gt 0 ]; do
  case "$1" in
    --admin) ADMIN="${2#@}"; shift 2 ;;
    --email) EMAIL="$2"; shift 2 ;;
    --worker) WORKER=yes; shift ;;
    --no-worker) WORKER=no; shift ;;
    --dir) DIR="$2"; shift 2 ;;
    --secret-key) SECRET_KEY="$2"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    -*) printf 'unknown option: %s\n\n' "$1" >&2; usage >&2; exit 1 ;;
    *) TARGET="$1"; shift ;;
  esac
done

if [ -t 1 ]; then
  BOLD="$(printf '\033[1m')" CYAN="$(printf '\033[36m')" GREEN="$(printf '\033[32m')" YELLOW="$(printf '\033[33m')" RED="$(printf '\033[31m')" DIM="$(printf '\033[2m')" RESET="$(printf '\033[0m')"
else
  BOLD="" CYAN="" GREEN="" YELLOW="" RED="" DIM="" RESET=""
fi
say() { printf '%s›%s %s\n' "$CYAN" "$RESET" "$*"; }
ok() { printf '%s✓%s %s\n' "$GREEN" "$RESET" "$*"; }
warn() { printf '%s!%s %s\n' "$YELLOW" "$RESET" "$*"; }
die() { printf '%s✗ %s%s\n' "$RED" "$*" "$RESET" >&2; exit 1; }
can_ask() { [ -t 1 ] && (exec </dev/tty) 2>/dev/null; }
ask() { printf '%s' "$1" >/dev/tty; read -r REPLY </dev/tty || REPLY=""; }

[ "$(uname -s)" = Linux ] || die "the ent server runs on Linux"
[ "$(id -u)" -eq 0 ] || die "run this as root: pipe it to 'sudo sh -s -- <domain>'"

if [ -f "$DIR/.env" ] && [ -z "$TARGET" ]; then
  TARGET="$(sed -n 's/^BAT_PUBLIC_URL=//p' "$DIR/.env")"
fi
if [ -f "$DIR/.env" ] && [ -z "$SECRET_KEY" ]; then
  SECRET_KEY="$(sed -n 's/^BAT_SECRET_KEY_HOST_FILE=//p' "$DIR/.env")"
fi
case "$SECRET_KEY" in
  ""|/*) ;;
  *) SECRET_KEY="$(pwd)/$SECRET_KEY" ;;
esac
if [ -z "$TARGET" ]; then
  can_ask || { usage >&2; exit 1; }
  printf '%sWhich domain should ent use?%s It and every name under it must point at this server.\n' "$BOLD" "$RESET" >/dev/tty
  ask "Domain (e.g. ent.example.com): "
  TARGET="$REPLY"
fi

TARGET="$(printf '%s' "$TARGET" | tr -d '[:space:]')"
TARGET="${TARGET%/}"
case "$TARGET" in
  http://*)
    TLS=0
    URL="$TARGET"
    HOSTPORT="${TARGET#http://}"
    case "$HOSTPORT" in
      *:*) PORT="${HOSTPORT##*:}" ;;
      *) PORT=80 ;;
    esac
    DOMAIN="${HOSTPORT%%:*}"
    case "$DOMAIN" in
      localhost|127.*) PUBLISH="127.0.0.1:$PORT" ;;
      *) PUBLISH="$PORT" ;;
    esac
    ;;
  *)
    TLS=1
    DOMAIN="${TARGET#https://}"
    DOMAIN="${DOMAIN%%/*}"
    URL="https://$DOMAIN"
    ;;
esac
printf '%s' "$DOMAIN" | grep -Eq '^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$' || die "'$TARGET' is not a domain name"

resolve() {
  getent ahostsv4 "$1" 2>/dev/null | awk 'NR == 1 { print $1 }'
}

listener_on() {
  ss -Hltnp "sport = :$1" 2>/dev/null | sed -n 's/.*users:(("\([^"]*\)".*/\1/p' | head -n 1
}

if [ "$TLS" = 1 ]; then
  say "Checking DNS for $DOMAIN"
  MAIN_IP="$(resolve "$DOMAIN")"
  WILD_IP="$(resolve "bat-check-$$.$DOMAIN")"
  if [ -z "$MAIN_IP" ]; then
    die "$DOMAIN does not resolve yet. At your DNS provider, add two A records with this server's public IP address, then run this again:

    $DOMAIN      A   <public IP>
    *.$DOMAIN    A   <public IP>

  New records can take a few minutes to show up."
  fi
  ok "$DOMAIN points at $MAIN_IP"
  if [ -z "$WILD_IP" ]; then
    warn "*.$DOMAIN does not resolve, so preview URLs like https://<sandbox>-3000.$DOMAIN will not work. Add an A record for *.$DOMAIN pointing at $MAIN_IP."
  elif [ "$WILD_IP" != "$MAIN_IP" ]; then
    warn "*.$DOMAIN points at $WILD_IP, not $MAIN_IP. Preview URLs go to whatever runs there."
  else
    ok "*.$DOMAIN points there too"
  fi
  PORTS="80 443"
else
  PORTS="$PORT"
  if [ "$PUBLISH" = "$PORT" ]; then
    warn "$URL is plain HTTP, so sign-in cookies and tokens cross the network unencrypted. Use it only on a network you trust, or give a domain to get HTTPS."
  fi
fi

if [ -f "$DIR/docker-compose.yml" ] && command -v docker >/dev/null 2>&1; then
  docker compose -f "$DIR/docker-compose.yml" stop >/dev/null 2>&1 || true
fi
for port in $PORTS; do
  owner="$(listener_on "$port")"
  if [ -n "$owner" ]; then
    die "port $port is already in use by $owner. ent needs ports $PORTS. Stop $owner, or run ent behind your existing proxy: https://github.com/$REPO/blob/main/docs/self-hosting.md#behind-a-reverse-proxy"
  fi
done

if ! command -v docker >/dev/null 2>&1; then
  say "Installing Docker"
  curl -fsSL https://get.docker.com | sh >/dev/null 2>&1 || die "could not install Docker; install it (https://docs.docker.com/engine/install/) and run this again"
  ok "installed Docker"
fi
docker compose version >/dev/null 2>&1 || die "Docker Compose is missing; install the docker-compose-plugin package and run this again"

mkdir -p "$DIR"
cd "$DIR"

say "Getting the ent image"
if docker pull -q "$IMAGE" >/dev/null 2>&1; then
  ok "pulled $IMAGE"
elif docker image inspect "$IMAGE" >/dev/null 2>&1; then
  ok "using $IMAGE, already on this machine"
else
  say "No published image to pull; building ent from source instead, which takes about five minutes"
  IMAGE="ent:local"
  docker build -q -t "$IMAGE" "https://github.com/$REPO.git#main" >/dev/null || die "could not build ent from https://github.com/$REPO"
  ok "built $IMAGE"
fi

if [ -n "$SECRET_KEY" ]; then
  if [ ! -s "$SECRET_KEY" ]; then
    mkdir -p "$(dirname "$SECRET_KEY")"
    (umask 077 && head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n' > "$SECRET_KEY") || die "could not create the secret key $SECRET_KEY"
    ok "created the secret key $SECRET_KEY; back it up apart from the server's data"
  fi
  chmod 600 "$SECRET_KEY"
  cat > secret-key.yml <<YAML
services:
  ent:
    environment:
      BAT_SECRET_KEY_FILE: /run/secrets/ent_secret_key
    secrets:
      - ent_secret_key

secrets:
  ent_secret_key:
    file: $SECRET_KEY
YAML
else
  rm -f secret-key.yml
fi

{
  echo "BAT_IMAGE=$IMAGE"
  echo "BAT_PUBLIC_URL=$URL"
  echo "BAT_ADMIN_GITHUB=$ADMIN"
  echo "BAT_ACME_EMAIL=$EMAIL"
  if [ -n "$SECRET_KEY" ]; then
    echo "BAT_SECRET_KEY_HOST_FILE=$SECRET_KEY"
    echo "COMPOSE_FILE=docker-compose.yml:secret-key.yml"
  fi
} > .env
chmod 600 .env

if [ "$TLS" = 1 ]; then
  cat > docker-compose.yml <<'YAML'
services:
  ent:
    image: ${BAT_IMAGE}
    restart: unless-stopped
    ports:
      - "80:80"
      - "443:443"
    environment:
      BAT_PUBLIC_URL: ${BAT_PUBLIC_URL}
      BAT_ADDR: ":443"
      BAT_TLS: "1"
      BAT_ADMIN_GITHUB: ${BAT_ADMIN_GITHUB}
      BAT_ACME_EMAIL: ${BAT_ACME_EMAIL}
    volumes:
      - bat-data:/data

volumes:
  bat-data:
YAML
else
  cat > docker-compose.yml <<YAML
services:
  ent:
    image: \${BAT_IMAGE}
    restart: unless-stopped
    ports:
      - "$PUBLISH:8080"
    environment:
      BAT_PUBLIC_URL: \${BAT_PUBLIC_URL}
      BAT_ADMIN_GITHUB: \${BAT_ADMIN_GITHUB}
    volumes:
      - bat-data:/data

volumes:
  bat-data:
YAML
fi

docker compose run --rm --no-deps --user 0 --entrypoint chown ent -R 10001:10001 /data >/dev/null 2>&1 || warn "could not hand the data volume to the ent user; if ent fails to start, run: docker compose -f $DIR/docker-compose.yml run --rm --user 0 --entrypoint chown ent -R 10001:10001 /data"

say "Starting ent"
docker compose up -d --remove-orphans >/dev/null 2>&1 || die "docker compose up failed; see: docker compose -f $DIR/docker-compose.yml logs ent"

reachable() {
  curl -fsS --max-time 10 "$URL/api/v1/status" 2>/dev/null | grep -q '"version"'
}

if [ "$TLS" = 1 ]; then
  say "Waiting for the HTTPS certificate from Let's Encrypt"
else
  say "Waiting for ent to answer at $URL"
fi
tries=0
until reachable; do
  tries=$((tries + 1))
  if [ "$tries" -ge 40 ]; then
    if [ "$TLS" = 1 ] && curl -fsSk --max-time 10 --resolve "$DOMAIN:443:127.0.0.1" "$URL/api/v1/status" >/dev/null 2>&1; then
      die "ent is running, but $URL does not work from outside yet: Let's Encrypt could not get a certificate. Check that ports 80 and 443 are open to the internet in your firewall or cloud security group and that $DOMAIN points at this server, then run this again. Logs: docker compose -f $DIR/docker-compose.yml logs ent"
    fi
    docker compose logs --tail 20 ent >&2 || true
    die "ent did not start; the last lines of its log are above"
  fi
  sleep 3
done
ok "$URL answers"

SETUP_LINK="$(docker compose exec -T ent ent server setup-link 2>/dev/null || true)"

worker_state=""
INSECURE=""
[ "$TLS" = 1 ] || INSECURE="--insecure-http"
if [ -f /var/lib/bat/worker.json ]; then
  if [ "$WORKER" != no ]; then
    say "Updating the worker on this machine"
    curl -fsSL "$URL/install.sh" | sh -s -- $INSECURE >/dev/null 2>&1 && worker_state=updated || warn "could not update the worker; run: curl -fsSL $URL/install.sh | sudo sh -s -- $INSECURE"
  fi
elif [ "$WORKER" != no ]; then
  if [ ! -e /dev/kvm ]; then
    worker_state=nokvm
  else
    if [ "$WORKER" = ask ] && can_ask; then
      printf '\n%sThis machine can run sandboxes too.%s Sandboxes are VMs that use its CPU, memory and disk.\n' "$BOLD" "$RESET" >/dev/tty
      ask "Run sandboxes on this machine? [Y/n] "
      case "$REPLY" in
        n*|N*) WORKER=no ;;
      esac
    fi
    if [ "$WORKER" != no ]; then
      say "Adding this machine as a worker"
      JOIN="$(docker compose exec -T ent ent server join-command)"
      TOKEN="$(printf '%s' "$JOIN" | grep -o 'batjoin_[0-9a-f]*' | head -n 1)"
      if curl -fsSL "$URL/install.sh" | BAT_JOIN_TOKEN="$TOKEN" sh -s -- $INSECURE >/tmp/bat-worker-install.log 2>&1; then
        worker_state=joined
        ok "this machine is a worker"
      else
        warn "could not add this machine as a worker; see /tmp/bat-worker-install.log"
      fi
    fi
  fi
fi

printf '\n%s✓ ent is ready at %s%s\n\n' "$BOLD$GREEN" "$URL" "$RESET"
if [ -n "$SETUP_LINK" ]; then
  printf '  %sFinish setting up in your browser.%s This link creates the GitHub App that signs people in and makes you the admin:\n\n' "$BOLD" "$RESET"
  printf '    %s%s%s\n\n' "$CYAN" "$SETUP_LINK" "$RESET"
else
  printf '  Sign in at %s%s%s\n\n' "$CYAN" "$URL" "$RESET"
fi
case "$worker_state" in
  joined) printf '  This machine runs sandboxes. It builds the sandbox image once, in about 10 to 15 minutes; the Workers page shows how far it is.\n\n' ;;
  updated) printf '  The worker on this machine is updated.\n\n' ;;
  nokvm) printf '  This machine has no /dev/kvm, so it cannot run sandboxes itself. In the dashboard, open Workers, then Add worker, for a Linux server with KVM.\n\n' ;;
  *) [ -n "$SETUP_LINK" ] && printf '  To run sandboxes, open Workers, then Add worker, in the dashboard and run the command it shows on a Linux server with KVM.\n\n' ;;
esac
printf '  Then, on your own computer, install the CLI:\n\n'
printf '    %scurl -fsSL %s/install-cli.sh | sh%s\n\n' "$CYAN" "$URL" "$RESET"
if [ -n "$SECRET_KEY" ]; then
  printf '  %sSecrets in the database are encrypted with %s. Keep a copy of it apart from your backups: without it they cannot be read.%s\n' "$DIM" "$SECRET_KEY" "$RESET"
fi
printf '  %sTo update later, run this install command again. Settings live in %s.%s\n' "$DIM" "$DIR" "$RESET"
