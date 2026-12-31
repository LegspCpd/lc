#!/bin/sh
# One-command Linux deployment for lc (systemd).
#
# Bootstrap as root, for example:
#   curl -fsSL https://raw.githubusercontent.com/LegspCpd/lc/main/scripts/deploy.sh \
#     | sudo env LC_HOST=relay.example.com sh
#
# Overrides (all optional; interactive first installs prompt for the address
# and ports, while non-interactive installs auto-detect a primary IP):
#   LC_REPO, LC_VERSION, LC_ARCH, LC_HOST, LC_PORT, LC_PANEL_PORT, LC_NONINTERACTIVE,
#   LC_BIN_DIR, LC_DATA_DIR, LC_ENV_FILE, LC_UNIT_FILE, LC_SERVICE_NAME,
#   LC_SERVICE_USER, LC_SERVICE_GROUP, LC_SKIP_DEPS, LC_SKIP_START.
# LC_INSTALL_BASE_URL and LC_INSTALLER_URL are internal/CI and mirror hooks.
set -eu

REPO="${LC_REPO:-LegspCpd/lc}"
VERSION="${LC_VERSION:-latest}"
HOST="${LC_HOST:-}"
HOST_EXPLICIT="${LC_HOST:+1}"
PORT="${LC_PORT:-443}"
PORT_EXPLICIT="${LC_PORT:+1}"
PANEL_PORT="${LC_PANEL_PORT:-2095}"
PANEL_PORT_EXPLICIT="${LC_PANEL_PORT:+1}"
NONINTERACTIVE="${LC_NONINTERACTIVE:-0}"
BIN_DIR="${LC_BIN_DIR:-/usr/local/bin}"
DATA_DIR="${LC_DATA_DIR:-/var/lib/lc}"
ENV_FILE="${LC_ENV_FILE:-/etc/lc/lc.env}"
UNIT_FILE="${LC_UNIT_FILE:-/etc/systemd/system/lc.service}"
SERVICE_NAME="${LC_SERVICE_NAME:-lc}"
SERVICE_USER="${LC_SERVICE_USER:-lc}"
SERVICE_GROUP="${LC_SERVICE_GROUP:-$SERVICE_USER}"
SKIP_DEPS="${LC_SKIP_DEPS:-0}"
SKIP_START="${LC_SKIP_START:-0}"

die() {
  printf 'lc deploy: %s\n' "$*" >&2
  exit 1
}

valid_port() {
  case "$1" in ''|*[!0-9]*) return 1 ;; esac
  [ "$1" -ge 1 ] && [ "$1" -le 65535 ]
}

valid_path() {
  case "$1" in
    /|'') return 1 ;;
    /*) ;;
    *) return 1 ;;
  esac
  case "$1" in *[!A-Za-z0-9._/-]*|*..*) return 1 ;; esac
  return 0
}

valid_host() {
  host="$1"
  [ "${#host}" -le 253 ] || return 1
  case "$host" in
    [!A-Za-z0-9]*|*[!A-Za-z0-9]|*[!A-Za-z0-9.:-]*) return 1 ;;
  esac
  case "$host" in
    *:*)
      # Colons are accepted only for unbracketed IPv6-style literals, never
      # for a host:port suffix. Valid public IPv6 literals have 2+ colons.
      case "$host" in *:*:*) ;; *) return 1 ;; esac
      case "$host" in *[!0-9A-Fa-f:]*) return 1 ;; esac
      ;;
  esac
  return 0
}

detect_primary_address() {
  detected=""
  if command -v ip >/dev/null 2>&1; then
    detected=$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for (i=1; i<=NF; i++) if ($i=="src") {print $(i+1); exit}}' || true)
  fi
  if [ -z "$detected" ] && command -v hostname >/dev/null 2>&1; then
    detected=$(hostname -I 2>/dev/null | awk '{print $1}' || true)
  fi
  if [ -z "$detected" ] || ! valid_host "$detected"; then
    detected=127.0.0.1
  fi
  printf '%s\n' "$detected"
}

INTERACTIVE=0
if [ "$NONINTERACTIVE" != 1 ] && [ -z "${CI:-}" ] && ( exec 3</dev/tty ) 2>/dev/null; then
  INTERACTIVE=1
fi

ask_default() {
  prompt="$1"
  default="$2"
  answer=""
  printf '%s [%s]: ' "$prompt" "$default" >/dev/tty
  if IFS= read -r answer </dev/tty; then
    [ -n "$answer" ] || answer="$default"
  else
    answer="$default"
  fi
  printf '%s\n' "$answer"
}

download() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --retry 3 --retry-delay 2 "$1" -o "$2"
  else
    wget -q -O "$2" "$1"
  fi
}

[ "$(id -u)" -eq 0 ] || die "run as root (for example: curl ... | sudo env LC_HOST=relay.example.com sh)"
[ "$(uname -s 2>/dev/null || true)" = Linux ] || die "systemd deployment is supported only on Linux; Android/Termux users should use scripts/install.sh"
if [ -n "${TERMUX_VERSION:-}" ] || [ -n "${ANDROID_ROOT:-}" ] || [ -n "${ANDROID_DATA:-}" ]; then
  die "Android/Termux does not use systemd; use scripts/install.sh with LC_OS=android"
fi

case "$REPO" in
  ''|/*|*/|*[!A-Za-z0-9._/-]*|*/*/*) die "LC_REPO must look like owner/repository" ;;
esac
case "$REPO" in */*) ;; *) die "LC_REPO must look like owner/repository" ;; esac
case "$VERSION" in ''|*[!A-Za-z0-9._-]*|.*) die "invalid LC_VERSION" ;; esac
case "$PORT" in *[!0-9]*) die "invalid LC_PORT: $PORT" ;; esac
case "$PANEL_PORT" in *[!0-9]*) die "invalid LC_PANEL_PORT: $PANEL_PORT" ;; esac
valid_port "$PORT" || die "LC_PORT must be in 1..65535"
valid_port "$PANEL_PORT" || die "LC_PANEL_PORT must be in 1..65535"
[ "$PORT" != "$PANEL_PORT" ] || die "LC_PORT and LC_PANEL_PORT must differ"

case "$SERVICE_NAME" in ''|[!a-z0-9]*|*[!a-z0-9_.-]*) die "invalid LC_SERVICE_NAME" ;; esac
case "$SERVICE_NAME" in *.service) die "LC_SERVICE_NAME must not include the .service suffix" ;; esac
case "$SERVICE_USER" in ''|[!a-z_]*|*[!a-z0-9_-]*) die "invalid LC_SERVICE_USER" ;; esac
case "$SERVICE_GROUP" in ''|[!a-z_]*|*[!a-z0-9_-]*) die "invalid LC_SERVICE_GROUP" ;; esac
case "$SKIP_DEPS" in 0|1) ;; *) die "LC_SKIP_DEPS must be 0 or 1" ;; esac
case "$SKIP_START" in 0|1) ;; *) die "LC_SKIP_START must be 0 or 1" ;; esac
case "$NONINTERACTIVE" in 0|1) ;; *) die "LC_NONINTERACTIVE must be 0 or 1" ;; esac

for path in "$BIN_DIR" "$DATA_DIR" "$ENV_FILE" "$UNIT_FILE"; do
  valid_path "$path" || die "path must be absolute, contain no '..' or whitespace, and not be /: $path"
done
[ ! -f "$ENV_FILE" ] || [ -r "$ENV_FILE" ] || die "cannot read existing $ENV_FILE"

# First installation bootstraps only what the data plane needs to start:
# public address (domain or literal IP), relay port and loopback dashboard
# port. Administrator creation, clients, transports, notifications and every
# later protocol choice live in the web dashboard, never in this script.
if [ ! -f "$ENV_FILE" ]; then
  if [ -z "$HOST" ]; then HOST=$(detect_primary_address); fi
  if [ "$INTERACTIVE" = 1 ]; then
    printf '\nlc first-install bootstrap\n' >/dev/tty
    printf 'Press Enter to accept each default. All later settings are managed in the dashboard.\n\n' >/dev/tty
    if [ -z "$HOST_EXPLICIT" ]; then
      while :; do
        candidate=$(ask_default "Public address (domain or literal IP; no scheme/port)" "$HOST")
        case "$candidate" in *[!A-Za-z0-9.:-]*|'') die "invalid public address: $candidate" ;; esac
        if valid_host "$candidate"; then HOST="$candidate"; break; fi
        printf 'Invalid address. Use a hostname, IPv4, or bare IPv6 literal.\n' >/dev/tty
      done
    fi
    if [ -z "$PORT_EXPLICIT" ]; then
      while :; do
        candidate=$(ask_default "Public relay TCP port" "$PORT")
        case "$candidate" in ''|*[!0-9]*) printf 'Port must be numeric.\n' >/dev/tty; continue ;; esac
        if valid_port "$candidate"; then PORT="$candidate"; break; fi
        printf 'Port must be in 1..65535.\n' >/dev/tty
      done
    fi
    if [ -z "$PANEL_PORT_EXPLICIT" ]; then
      while :; do
        candidate=$(ask_default "Local dashboard port (loopback only; use SSH tunnel)" "$PANEL_PORT")
        case "$candidate" in ''|*[!0-9]*) printf 'Port must be numeric.\n' >/dev/tty; continue ;; esac
        if valid_port "$candidate"; then PANEL_PORT="$candidate"; break; fi
        printf 'Port must be in 1..65535.\n' >/dev/tty
      done
    fi
  fi
fi
if [ -n "$HOST" ]; then
  valid_host "$HOST" || die "LC_HOST must be a hostname or IP literal (no URL scheme, port suffix, spaces, or leading/trailing punctuation)"
fi

if [ "$SKIP_START" != 1 ]; then
  command -v systemctl >/dev/null 2>&1 || die "systemctl was not found; this command requires a systemd-based Linux. Use scripts/install.sh for binaries only."
fi

if [ "$SKIP_DEPS" != 1 ]; then
  need_deps=0
  command -v tar >/dev/null 2>&1 || need_deps=1
  if ! command -v curl >/dev/null 2>&1 && ! command -v wget >/dev/null 2>&1; then need_deps=1; fi
  if ! command -v sha256sum >/dev/null 2>&1 && ! command -v shasum >/dev/null 2>&1; then need_deps=1; fi
  if [ "$need_deps" = 1 ]; then
    echo "Installing bootstrap dependencies (curl, tar, SHA-256, CA certificates)..."
    if command -v apt-get >/dev/null 2>&1; then
      DEBIAN_FRONTEND=noninteractive apt-get update -qq
      DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends curl tar coreutils ca-certificates
    elif command -v dnf >/dev/null 2>&1; then
      dnf install -y -q curl tar coreutils ca-certificates
    elif command -v yum >/dev/null 2>&1; then
      yum install -y -q curl tar coreutils ca-certificates
    elif command -v apk >/dev/null 2>&1; then
      apk add --no-cache curl tar coreutils ca-certificates
    elif command -v pacman >/dev/null 2>&1; then
      pacman -Sy --noconfirm --needed curl tar coreutils ca-certificates
    elif command -v zypper >/dev/null 2>&1; then
      zypper --non-interactive --quiet install curl tar coreutils ca-certificates
    else
      die "missing curl/wget, tar, or SHA-256 tooling and no supported package manager was found"
    fi
  fi
fi

command -v tar >/dev/null 2>&1 || die "tar is required (or set LC_SKIP_DEPS=0 so it can be installed)"
if ! command -v curl >/dev/null 2>&1 && ! command -v wget >/dev/null 2>&1; then
  die "curl or wget is required"
fi
if ! command -v sha256sum >/dev/null 2>&1 && ! command -v shasum >/dev/null 2>&1; then
  die "sha256sum or shasum is required"
fi

tmp=$(mktemp -d "${TMPDIR:-/tmp}/lc-deploy.XXXXXX")
cleanup() { rm -rf "$tmp"; }
trap cleanup EXIT HUP INT TERM

echo "Fetching the verified release installer..."
installer_url="${LC_INSTALLER_URL:-https://raw.githubusercontent.com/${REPO}/main/scripts/install.sh}"
download "$installer_url" "$tmp/install.sh"
echo "Installing lc ${VERSION} into ${BIN_DIR}..."
LC_INSTALL_USER_HELPER=0 LC_REPO="$REPO" LC_VERSION="$VERSION" LC_OS=linux LC_ARCH="${LC_ARCH:-}" \
  LC_INSTALL_DIR="$BIN_DIR" LC_INSTALL_BASE_URL="${LC_INSTALL_BASE_URL:-}" \
  sh "$tmp/install.sh"
[ -x "$BIN_DIR/lc" ] && [ -x "$BIN_DIR/lcd" ] || die "installed binaries are missing from $BIN_DIR"
"$BIN_DIR/lcd" -version

# Create a dedicated unprivileged service account. Alpine/BusyBox fallbacks
# keep the script usable beyond shadow-utils based distributions.
nologin=$(command -v nologin 2>/dev/null || true)
[ -n "$nologin" ] || nologin=/sbin/nologin
if command -v getent >/dev/null 2>&1; then
  if ! getent group "$SERVICE_GROUP" >/dev/null 2>&1; then
    command -v groupadd >/dev/null 2>&1 || die "groupadd is required to create $SERVICE_GROUP"
    groupadd --system "$SERVICE_GROUP"
  fi
else
  if ! grep -q "^${SERVICE_GROUP}:" /etc/group; then
    command -v addgroup >/dev/null 2>&1 || die "addgroup is required to create $SERVICE_GROUP"
    addgroup -S "$SERVICE_GROUP"
  fi
fi
if ! id -u "$SERVICE_USER" >/dev/null 2>&1; then
  if command -v useradd >/dev/null 2>&1; then
    useradd --system --gid "$SERVICE_GROUP" --no-create-home --home-dir "$DATA_DIR" --shell "$nologin" "$SERVICE_USER"
  else
    command -v adduser >/dev/null 2>&1 || die "useradd or adduser is required to create $SERVICE_USER"
    adduser -S -D -H -h "$DATA_DIR" -s "$nologin" -G "$SERVICE_GROUP" "$SERVICE_USER"
  fi
fi

mkdir -p "$DATA_DIR" "$(dirname "$ENV_FILE")" "$(dirname "$UNIT_FILE")"
chown -R "$SERVICE_USER:$SERVICE_GROUP" "$DATA_DIR"
chmod 0700 "$DATA_DIR"

if [ ! -f "$ENV_FILE" ]; then
  env_tmp="${ENV_FILE}.tmp.$$"
  (
    umask 022
    cat >"$env_tmp" <<EOF
# Generated by lc deploy on first installation. Preserved by later upgrades.
LC_DATA_DIR=$DATA_DIR
LC_HOST=$HOST
LC_RELAY_LISTEN=:$PORT
LC_PANEL_LISTEN=127.0.0.1:$PANEL_PORT
LC_TLS_CERT=
LC_TLS_KEY=
# Optional remote dashboard HTTPS. Empty listener keeps HTTP loopback only.
# Leave the two certificate paths empty to reuse the relay certificate.
LC_PANEL_TLS_LISTEN=
LC_PANEL_TLS_CERT=
LC_PANEL_TLS_KEY=
LC_PANEL_TLS_CLIENT_CA=
# Optional dashboard TLS reload interval in seconds (1..86400; 0/empty off).
# Only an explicit dashboard cert/key pair and/or explicit client CA reload.
LC_PANEL_TLS_RELOAD_SECONDS=

# Optional experimental in-memory administrator sign-in failure throttle.
# Failures 1..100 enables it (0/empty disables); seconds 1..86400 sets the
# temporary lockout window and falls back to 300 when empty.
LC_LOGIN_THROTTLE_FAILURES=
LC_LOGIN_THROTTLE_SECONDS=
EOF
  )
  chmod 0644 "$env_tmp"
  mv -f "$env_tmp" "$ENV_FILE"
  echo "Wrote first-boot configuration to ${ENV_FILE}."
else
  echo "Preserving existing configuration in ${ENV_FILE}."
fi

unit_tmp="${UNIT_FILE}.tmp.$$"
(
  umask 022
  cat >"$unit_tmp" <<EOF
[Unit]
Description=lc encrypted relay and dashboard (${SERVICE_NAME})
Documentation=https://github.com/${REPO}
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=${SERVICE_USER}
Group=${SERVICE_GROUP}
EnvironmentFile=${ENV_FILE}
ExecStart=${BIN_DIR}/lcd
Restart=on-failure
RestartSec=2s
TimeoutStopSec=15s
LimitNOFILE=1048576
UMask=0077
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictSUIDSGID=true
LockPersonality=true
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
ReadWritePaths=${DATA_DIR}

[Install]
WantedBy=multi-user.target
EOF
)
chmod 0644 "$unit_tmp"
mv -f "$unit_tmp" "$UNIT_FILE"

if [ "$SKIP_START" = 1 ]; then
  echo "Installed binaries, configuration and ${UNIT_FILE}; LC_SKIP_START=1 so the service was not enabled or started."
  echo "To enable it later: systemctl daemon-reload && systemctl enable --now ${SERVICE_NAME}.service"
  exit 0
fi

systemctl daemon-reload
systemctl enable "${SERVICE_NAME}.service"
systemctl restart "${SERVICE_NAME}.service"

panel_listen=$(sed -n 's/^[[:space:]]*LC_PANEL_LISTEN=//p' "$ENV_FILE" | tail -n 1 | tr -d '"')
health_port=${panel_listen##*:}
case "$health_port" in ''|*[!0-9]*) health_port=$PANEL_PORT ;; esac
health_url="http://127.0.0.1:${health_port}/api/health"
attempt=0
health=''
while [ "$attempt" -lt 30 ]; do
  if command -v curl >/dev/null 2>&1; then
    health=$(curl -fsS --max-time 2 "$health_url" 2>/dev/null || true)
  else
    health=$(wget -q -T 2 -O - "$health_url" 2>/dev/null || true)
  fi
  case "$health" in *'"status":"ok"'*) break ;; esac
  attempt=$((attempt + 1))
  sleep 1
done
case "$health" in
  *'"status":"ok"'*) ;;
  *)
    journalctl -u "${SERVICE_NAME}.service" -n 40 --no-pager >&2 || true
    die "service did not become healthy at ${health_url}; inspect: systemctl status ${SERVICE_NAME}.service"
    ;;
esac

cat <<EOF
lc is installed and healthy as ${SERVICE_NAME}.service.
  Public relay : TLS on ${PORT}; clients use host/address recorded at bootstrap
  Dashboard    : http://127.0.0.1:${health_port}/ (loopback only; no remote exposure)
  SSH tunnel   : ssh -N -L ${health_port}:127.0.0.1:${health_port} <user>@<server>
  Status/logs  : systemctl status ${SERVICE_NAME}.service ; journalctl -u ${SERVICE_NAME}.service -f
  Data/config  : ${DATA_DIR} ; ${ENV_FILE} ; ${UNIT_FILE}
Finish administrator setup and all remaining configuration in the dashboard through the SSH tunnel.
EOF
