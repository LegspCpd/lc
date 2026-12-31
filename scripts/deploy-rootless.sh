#!/bin/sh
# One-command, user-space deployment for lc on Linux. Never uses sudo, setuid,
# capabilities or privileged ports. The same verified binaries are used by the
# root-assisted installer; only the deployment profile and paths differ.
#
#   curl -fsSL https://raw.githubusercontent.com/LegspCpd/lc/main/scripts/deploy-rootless.sh \
#     | env LC_HOST=relay.example.com sh
#
# Optional: LC_REPO LC_VERSION LC_ARCH LC_HOST LC_PORT LC_PANEL_PORT
# LC_BIN_DIR LC_DATA_DIR LC_STATE_DIR LC_ENV_FILE LC_UNIT_FILE LC_SERVICE_NAME
# LC_NONINTERACTIVE LC_SKIP_START LC_SERVICE_MANAGER=auto|systemd-user|background
# LC_INSTALL_BASE_URL LC_INSTALLER_URL (staging/mirror hooks).
# Re-run to upgrade binaries and restart. Manage with: lc-user --help
set -eu

die() { printf 'lc deploy-rootless: %s\n' "$*" >&2; exit 1; }

[ "$(id -u)" -ne 0 ] || die "run as an ordinary user, never with sudo/root; this installer refuses elevation"
[ -n "${HOME:-}" ] || die "HOME is not set"
[ "$(uname -s 2>/dev/null || true)" = Linux ] || die "rootless service deployment is for Linux; Android/Termux users should use scripts/install.sh"
if [ -n "${TERMUX_VERSION:-}" ] || [ -n "${ANDROID_ROOT:-}" ] || [ -n "${ANDROID_DATA:-}" ]; then
  die "Android/Termux does not use this Linux service installer; use scripts/install.sh for Android binaries"
fi

REPO="${LC_REPO:-LegspCpd/lc}"
VERSION="${LC_VERSION:-latest}"
HOST="${LC_HOST:-}"
HOST_EXPLICIT="${LC_HOST:+1}"
# Non-privileged, distinct-from-root defaults allow both installations to
# coexist on one host without sharing their data or dashboard port.
PORT="${LC_PORT:-8443}"
PORT_EXPLICIT="${LC_PORT:+1}"
PANEL_PORT="${LC_PANEL_PORT:-2096}"
PANEL_PORT_EXPLICIT="${LC_PANEL_PORT:+1}"
NONINTERACTIVE="${LC_NONINTERACTIVE:-0}"
SKIP_START="${LC_SKIP_START:-0}"
SERVICE_MANAGER="${LC_SERVICE_MANAGER:-auto}"
SERVICE_NAME="${LC_SERVICE_NAME:-lc}"
BIN_DIR="${LC_BIN_DIR:-${HOME}/.local/bin}"
DATA_DIR="${LC_DATA_DIR:-${XDG_DATA_HOME:-${HOME}/.local/share}/lc}"
STATE_DIR="${LC_STATE_DIR:-${XDG_STATE_HOME:-${HOME}/.local/state}/lc}"
ENV_FILE="${LC_ENV_FILE:-${XDG_CONFIG_HOME:-${HOME}/.config}/lc/lc.env}"
UNIT_FILE="${LC_UNIT_FILE:-${XDG_CONFIG_HOME:-${HOME}/.config}/systemd/user/${SERVICE_NAME}.service}"

valid_port() {
  case "$1" in ''|*[!0-9]*) return 1 ;; esac
  [ "$1" -ge 1 ] && [ "$1" -le 65535 ]
}

valid_path() {
  case "$1" in
    /|''|*/) return 1 ;;
    /*) ;;
    *) return 1 ;;
  esac
  case "$1" in *[!A-Za-z0-9._/-]*|*..*) return 1 ;; esac
  return 0
}

is_within() {
  case "$1" in "$2"|"$2"/*) return 0 ;; *) return 1 ;; esac
}

# DATA_DIR and STATE_DIR are recursively removed by lc-user uninstall. Refuse
# shallow system paths, symlinks and anything already holding unrelated files.
# A marker written by this installer makes a later upgrade an explicit adoption.
check_managed_dir() {
  label="$1"
  dir="$2"
  case "$dir" in
    "$HOME"|/home|/tmp|/tmp/*|/var/tmp|/var/tmp/*|/usr|/usr/local|/etc|/var|/opt)
      die "$label=$dir is a home, temporary, or system directory; choose a dedicated lc directory" ;;
  esac
  [ ! -L "$dir" ] || die "$label=$dir must not be a symbolic link"
  if [ -e "$dir" ]; then
    [ -d "$dir" ] || die "$label=$dir exists but is not a directory"
    if [ ! -f "$dir/.lc-rootless-install" ] &&
       [ -n "$(find "$dir" -mindepth 1 -maxdepth 1 -print -quit 2>/dev/null)" ]; then
      die "$label=$dir already contains files and was not created by the rootless installer; refusing to adopt it for managed deletion"
    fi
  fi
}

valid_host() {
  host="$1"
  [ "${#host}" -le 253 ] || return 1
  case "$host" in
    [!A-Za-z0-9]*|*[!A-Za-z0-9]|*[!A-Za-z0-9.:-]*) return 1 ;;
  esac
  case "$host" in
    *:*)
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
  if [ -z "$detected" ] || ! valid_host "$detected"; then detected=127.0.0.1; fi
  printf '%s\n' "$detected"
}

case "$REPO" in ''|/*|*/|*[!A-Za-z0-9._/-]*|*/*/*) die "LC_REPO must look like owner/repository" ;; esac
case "$REPO" in */*) ;; *) die "LC_REPO must look like owner/repository" ;; esac
case "$VERSION" in ''|*[!A-Za-z0-9._-]*|.*) die "invalid LC_VERSION" ;; esac
case "$PORT" in *[!0-9]*) die "invalid LC_PORT: $PORT" ;; esac
case "$PANEL_PORT" in *[!0-9]*) die "invalid LC_PANEL_PORT: $PANEL_PORT" ;; esac
valid_port "$PORT" || die "LC_PORT must be in 1..65535"
valid_port "$PANEL_PORT" || die "LC_PANEL_PORT must be in 1..65535"
[ "$PORT" -ge 1024 ] || die "LC_PORT must be >=1024 for the rootless profile; privileged ports are not supported"
[ "$PANEL_PORT" -ge 1024 ] || die "LC_PANEL_PORT must be >=1024 for the rootless profile"
[ "$PORT" != "$PANEL_PORT" ] || die "LC_PORT and LC_PANEL_PORT must differ"
case "$NONINTERACTIVE" in 0|1) ;; *) die "LC_NONINTERACTIVE must be 0 or 1" ;; esac
case "$SKIP_START" in 0|1) ;; *) die "LC_SKIP_START must be 0 or 1" ;; esac
case "$SERVICE_MANAGER" in auto|systemd-user|background) ;; *) die "LC_SERVICE_MANAGER must be auto, systemd-user, or background" ;; esac
case "$SERVICE_NAME" in ''|[!a-z0-9]*|*[!a-z0-9_.-]*) die "invalid LC_SERVICE_NAME" ;; esac
case "$SERVICE_NAME" in *.service) die "LC_SERVICE_NAME must not include the .service suffix" ;; esac
for path in "$BIN_DIR" "$DATA_DIR" "$STATE_DIR" "$ENV_FILE" "$UNIT_FILE"; do
  valid_path "$path" || die "path must be absolute, contain no '..', whitespace, or trailing slash, and not be /: $path"
done
check_managed_dir LC_DATA_DIR "$DATA_DIR"
check_managed_dir LC_STATE_DIR "$STATE_DIR"
if is_within "$DATA_DIR" "$STATE_DIR" || is_within "$STATE_DIR" "$DATA_DIR"; then
  die "LC_DATA_DIR and LC_STATE_DIR must not overlap"
fi
for managed in "$DATA_DIR" "$STATE_DIR"; do
  for other in "$BIN_DIR" "$ENV_FILE" "$UNIT_FILE"; do
    if is_within "$other" "$managed" || is_within "$managed" "$other"; then
      die "managed directory $managed must not overlap $other"
    fi
  done
done
[ ! -e "$ENV_FILE" ] || [ -r "$ENV_FILE" ] || die "cannot read existing $ENV_FILE"
if [ -e "$ENV_FILE" ]; then
  grep -Eq '^LC_PROFILE=rootless$' "$ENV_FILE" || die "existing $ENV_FILE is not a generated rootless configuration; refusing to reuse it"
fi

INTERACTIVE=0
if [ "$NONINTERACTIVE" != 1 ] && [ -z "${CI:-}" ] && ( exec 3</dev/tty ) 2>/dev/null; then INTERACTIVE=1; fi

ask_default() {
  prompt="$1"
  default="$2"
  answer=""
  printf '%s [%s]: ' "$prompt" "$default" >/dev/tty
  if IFS= read -r answer </dev/tty; then [ -n "$answer" ] || answer="$default"; else answer="$default"; fi
  printf '%s\n' "$answer"
}

# Only first installation asks for bootstrap values. All later configuration
# belongs to the dashboard, and upgrades preserve the existing file/state.
if [ ! -f "$ENV_FILE" ]; then
  if [ -z "$HOST" ]; then HOST=$(detect_primary_address); fi
  if [ "$INTERACTIVE" = 1 ]; then
    printf '\nlc rootless first-install bootstrap (no sudo, ports >=1024)\n' >/dev/tty
    printf 'Press Enter to accept each default. Relay transports, clients, shaping and webhooks are managed in the dashboard.\n' >/dev/tty
    printf 'Optional custom TLS certificate paths are edited in the generated env file as documented.\n\n' >/dev/tty
    if [ -z "$HOST_EXPLICIT" ]; then
      while :; do
        candidate=$(ask_default "Public address (domain or literal IP; no scheme/port)" "$HOST")
        if valid_host "$candidate"; then HOST="$candidate"; break; fi
        printf 'Invalid address. Use a hostname, IPv4, or bare IPv6 literal.\n' >/dev/tty
      done
    fi
    if [ -z "$PORT_EXPLICIT" ]; then
      while :; do
        candidate=$(ask_default "Public relay TCP port (>=1024)" "$PORT")
        case "$candidate" in ''|*[!0-9]*) printf 'Port must be numeric.\n' >/dev/tty; continue ;; esac
        if valid_port "$candidate" && [ "$candidate" -ge 1024 ]; then PORT="$candidate"; break; fi
        printf 'Rootless ports must be in 1024..65535.\n' >/dev/tty
      done
    fi
    if [ -z "$PANEL_PORT_EXPLICIT" ]; then
      while :; do
        candidate=$(ask_default "Local dashboard port (>=1024, loopback only)" "$PANEL_PORT")
        case "$candidate" in ''|*[!0-9]*) printf 'Port must be numeric.\n' >/dev/tty; continue ;; esac
        if valid_port "$candidate" && [ "$candidate" -ge 1024 ]; then PANEL_PORT="$candidate"; break; fi
        printf 'Rootless ports must be in 1024..65535.\n' >/dev/tty
      done
    fi
  fi
fi
if [ -n "$HOST" ]; then valid_host "$HOST" || die "LC_HOST must be a hostname or IP literal"; fi

# Rootless never delegates dependency installation to a package manager that
# could ask for or use sudo. Check before touching the installation directory.
have_downloader=0
command -v curl >/dev/null 2>&1 || command -v wget >/dev/null 2>&1 || have_downloader=1
command -v tar >/dev/null 2>&1 || have_downloader=1
if ! command -v sha256sum >/dev/null 2>&1 && ! command -v shasum >/dev/null 2>&1; then have_downloader=1; fi
if [ "$have_downloader" = 1 ]; then
  die "missing curl/wget, tar, or SHA-256 tooling. Rootless deployment never runs sudo; install these bootstrap tools as your normal user or ask an administrator, then rerun."
fi

download() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --retry 3 --retry-delay 2 "$1" -o "$2"
  else
    wget -q -O "$2" "$1"
  fi
}

tmp=$(mktemp -d "${TMPDIR:-/tmp}/lc-rootless-deploy.XXXXXX")
cleanup() { rm -rf "$tmp"; }
trap cleanup EXIT HUP INT TERM

echo "Fetching the verified release installer..."
installer_url="${LC_INSTALLER_URL:-https://raw.githubusercontent.com/${REPO}/main/scripts/install.sh}"
download "$installer_url" "$tmp/install.sh"
echo "Installing lc ${VERSION} into ${BIN_DIR} without elevation..."
LC_NO_ELEVATE=1 LC_SKIP_DEPS=1 LC_REPO="$REPO" LC_VERSION="$VERSION" LC_OS=linux LC_ARCH="${LC_ARCH:-}" \
  LC_INSTALL_DIR="$BIN_DIR" LC_INSTALL_BASE_URL="${LC_INSTALL_BASE_URL:-}" \
  sh "$tmp/install.sh"
for binary in lc lcd lc-user; do
  [ -x "${BIN_DIR}/${binary}" ] || die "installed ${binary} is missing from ${BIN_DIR}"
done
"${BIN_DIR}/lc" version
"${BIN_DIR}/lcd" -version

ENV_PARENT=$(dirname "$ENV_FILE")
UNIT_PARENT=$(dirname "$UNIT_FILE")
(umask 077; mkdir -p "$DATA_DIR" "$STATE_DIR" "$ENV_PARENT" "$UNIT_PARENT")
chmod 0700 "$DATA_DIR" "$STATE_DIR"
printf '%s\n' "lc rootless installation; removed only by lc-user uninstall" >"${DATA_DIR}/.lc-rootless-install"
printf '%s\n' "lc rootless runtime state; removed only by lc-user uninstall" >"${STATE_DIR}/.lc-rootless-install"
chmod 0600 "${DATA_DIR}/.lc-rootless-install" "${STATE_DIR}/.lc-rootless-install"

if [ ! -f "$ENV_FILE" ]; then
  env_tmp="${ENV_FILE}.tmp.$$"
  (
    umask 077
    cat >"$env_tmp" <<EOF
# Generated by lc deploy-rootless on first installation. Preserved on upgrade.
LC_PROFILE=rootless
LC_DATA_DIR=$DATA_DIR
LC_HOST=$HOST
LC_RELAY_LISTEN=:$PORT
LC_PANEL_LISTEN=127.0.0.1:$PANEL_PORT
LC_TLS_CERT=
LC_TLS_KEY=
# Optional remote dashboard HTTPS on an address in ports 1024..65535.
# Empty listener keeps HTTP loopback only; empty keypair reuses relay TLS.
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
  chmod 0600 "$env_tmp"
  mv -f "$env_tmp" "$ENV_FILE"
  echo "Wrote first-boot rootless configuration to ${ENV_FILE}."
else
  echo "Preserving existing configuration in ${ENV_FILE}."
fi

env_value() { sed -n "s/^[[:space:]]*$1=//p" "$ENV_FILE" | tail -n 1 | tr -d '"'; }
for key in LC_RELAY_LISTEN LC_PANEL_LISTEN; do
  value=$(env_value "$key")
  configured_port=${value##*:}
  case "$configured_port" in ''|*[!0-9]*) die "${key} in ${ENV_FILE} has no numeric port" ;; esac
  valid_port "$configured_port" && [ "$configured_port" -ge 1024 ] || die "${key} in ${ENV_FILE} uses privileged or invalid port ${configured_port}; rootless requires 1024..65535"
done
panel_configured_port=$(env_value LC_PANEL_LISTEN)
panel_configured_port=${panel_configured_port##*:}
relay_configured_port=$(env_value LC_RELAY_LISTEN)
relay_configured_port=${relay_configured_port##*:}
[ "$panel_configured_port" != "$relay_configured_port" ] || die "relay and dashboard ports in ${ENV_FILE} must differ"

unit="${SERVICE_NAME}.service"
userctl() {
  LC_SERVICE_NAME="$SERVICE_NAME" LC_UNIT_FILE="$UNIT_FILE" LC_STATE_DIR="$STATE_DIR" \
  LC_ENV_FILE="$ENV_FILE" LC_DATA_DIR="$DATA_DIR" LC_BIN_DIR="$BIN_DIR" \
    "${BIN_DIR}/lc-user" "$@"
}
systemd_works() {
  command -v systemctl >/dev/null 2>&1 && systemctl --user show-environment >/dev/null 2>&1
}

existing=""
[ ! -r "${STATE_DIR}/manager" ] || existing=$(cat "${STATE_DIR}/manager")
case "$SERVICE_MANAGER" in
  auto)
    if [ "$existing" = systemd-user ]; then
      systemd_works || die "this installation already uses systemd --user, but its manager is unavailable here; run from the login session or set LC_SERVICE_MANAGER=background explicitly"
      desired=systemd-user
    elif [ "$existing" = background ]; then
      desired=background
    elif systemd_works; then
      desired=systemd-user
    else
      desired=background
    fi
    ;;
  systemd-user)
    systemd_works || die "LC_SERVICE_MANAGER=systemd-user requested, but no working user systemd manager is reachable"
    desired=systemd-user
    ;;
  background) desired=background ;;
esac

if [ -n "$existing" ] && [ "$existing" != "$desired" ]; then
  echo "Switching service manager from ${existing} to ${desired}..."
  userctl stop || die "could not stop lc under the previous manager"
  if [ "$existing" = systemd-user ]; then
    systemctl --user disable "$unit" >/dev/null 2>&1 || true
    rm -f "$UNIT_FILE"
    systemctl --user daemon-reload >/dev/null 2>&1 || true
  fi
fi

if [ "$desired" = systemd-user ]; then
  unit_tmp="${UNIT_FILE}.tmp.$$"
  (
    umask 077
    cat >"$unit_tmp" <<EOF
[Unit]
Description=lc rootless encrypted relay and dashboard (${SERVICE_NAME})
Documentation=https://github.com/${REPO}
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
EnvironmentFile=${ENV_FILE}
ExecStart=${BIN_DIR}/lcd -profile rootless
Restart=on-failure
RestartSec=2s
TimeoutStopSec=15s
UMask=0077
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectKernelTunables=true
ProtectControlGroups=true
RestrictSUIDSGID=true
LockPersonality=true
# Non-root systemd --user managers may inherit an empty bounding-set policy.
# When a sandbox option is active they try to enforce it with
# PR_CAPBSET_DROP, which an unprivileged manager can reject with
# status=218/CAPABILITIES before exec. ~ resets the *bounding mask* to the
# full set without granting capabilities: the caller's effective/permitted
# sets stay empty, and NoNewPrivileges/RestrictSUIDSGID prevent gaining any.
# Keep the mask full: in particular do not add ProtectKernelModules, which
# makes systemd clear CAP_SYS_MODULE from the mask and re-enter the failing
# drop path. An ordinary UID cannot load kernel modules in the first place.
CapabilityBoundingSet=~
ReadWritePaths=${DATA_DIR}

[Install]
WantedBy=default.target
EOF
  )
  chmod 0600 "$unit_tmp"
  mv -f "$unit_tmp" "$UNIT_FILE"
fi
printf '%s\n' "$desired" >"${STATE_DIR}/manager"
chmod 0600 "${STATE_DIR}/manager"

if [ "$SKIP_START" = 1 ]; then
  echo "Installed binaries, configuration and ${ENV_FILE} with service manager ${desired}; LC_SKIP_START=1 so it was not enabled or started."
  echo "Start later as this user with: ${BIN_DIR}/lc-user start"
  exit 0
fi

if [ "$desired" = systemd-user ]; then
  systemctl --user daemon-reload
  systemctl --user enable "$unit" >/dev/null
  systemctl --user restart "$unit"
else
  userctl restart
fi

health_url="http://127.0.0.1:${panel_configured_port}/api/health"
attempt=0
health=''
healthy=0
while [ "$attempt" -lt 30 ]; do
  if command -v curl >/dev/null 2>&1; then
    health=$(curl -fsS --max-time 2 "$health_url" 2>/dev/null || true)
  else
    health=$(wget -q -T 2 -O - "$health_url" 2>/dev/null || true)
  fi
  # Go sorts JSON object keys, so profile precedes status in this response.
  case "$health" in
    *'"status":"ok"'*)
      case "$health" in *'"profile":"rootless"'*) healthy=1 ;; esac
      ;;
  esac
  [ "$healthy" = 0 ] || break
  attempt=$((attempt + 1))
  sleep 1
done
if [ "$healthy" != 1 ]; then
  echo "lc rootless did not become healthy at ${health_url}; last ${desired} logs follow:" >&2
  userctl logs >&2 || true
  die "rootless startup failed; inspect: ${BIN_DIR}/lc-user status ; ${BIN_DIR}/lc-user logs"
fi

echo "lc is installed and healthy in the ROOTLESS profile as ${USER_ID:-$(id -un)}."
echo "  Relay TCP/UDP: port ${relay_configured_port} (unprivileged)"
echo "  Dashboard    : http://127.0.0.1:${panel_configured_port}/ (loopback only)"
echo "  Manager      : ${desired}${desired:+ (no root, no capabilities, no low ports)}"
if [ "$desired" = systemd-user ]; then
  echo "  Status/logs  : ${BIN_DIR}/lc-user status ; ${BIN_DIR}/lc-user logs"
  linger=""
  if command -v loginctl >/dev/null 2>&1; then linger=$(loginctl show-user "$(id -un)" -p Linger --value 2>/dev/null || true); fi
  case "$linger" in
    1|yes) echo "  Boot start   : user lingering is enabled for $(id -un)." ;;
    *) echo "  Boot start   : enabled for this user manager; starts at login. Headless boot without a login requires an administrator to enable lingering separately (sudo loginctl enable-linger $(id -un)); this installer never uses sudo." ;;
  esac
else
  echo "  Status/logs  : ${BIN_DIR}/lc-user status ; ${BIN_DIR}/lc-user logs"
  echo "  Boot/autologin: no usable user systemd session was found, so lc runs as a supervised background process. Start it after reboot with: ${BIN_DIR}/lc-user start"
  echo "  Optional     : in a real login session rerun with LC_SERVICE_MANAGER=systemd-user to use user-level systemd."
fi
echo "  Data/config  : ${DATA_DIR} ; ${ENV_FILE} ; ${STATE_DIR}"
echo "  Finish setup : open the dashboard through an SSH tunnel: ssh -N -L ${panel_configured_port}:127.0.0.1:${panel_configured_port} <user>@<server>"
