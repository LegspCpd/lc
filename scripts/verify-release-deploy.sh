#!/usr/bin/env bash
# CI verification for an already-published release on a throwaway Ubuntu runner.
# Run as root with LC_VERSION set to the exact tag. All state is removed on exit.
set -euo pipefail

: "${LC_VERSION:?LC_VERSION must be the exact published tag}"
[ "$(id -u)" -eq 0 ] || { echo "verify-release-deploy: run as root" >&2; exit 1; }
case "$LC_VERSION" in v*) ;; *) echo "verify-release-deploy: LC_VERSION must start with v" >&2; exit 1 ;; esac

service=lc-release-smoke
service_user=lcreleasesmoke
service_group=lcreleasesmoke
work=/var/lib/lc-release-smoke
bin=/opt/lc-release-smoke/bin
env_file=/etc/lc-release-smoke/lc.env
unit=/etc/systemd/system/$service.service
relay_port=25443
panel_port=23095
health_url="http://127.0.0.1:${panel_port}/api/health"
update_tmp=

remove_install() {
  systemctl disable --now "$service.service" >/dev/null 2>&1 || true
  rm -f "$unit" "$env_file" || true
  rm -rf /opt/lc-release-smoke "$work" || true
  userdel "$service_user" >/dev/null 2>&1 || true
  groupdel "$service_group" >/dev/null 2>&1 || true
  systemctl daemon-reload >/dev/null 2>&1 || true
  systemctl reset-failed "$service.service" >/dev/null 2>&1 || true
  return 0
}

finish() {
  rc=$?
  trap - EXIT HUP INT TERM
  if [ "$rc" -ne 0 ]; then
    journalctl -u "$service.service" -n 80 --no-pager >&2 || true
    systemctl status "$service.service" --no-pager >&2 || true
  fi
  remove_install
  if [ -n "$update_tmp" ]; then rm -rf "$update_tmp" || true; fi
  exit "$rc"
}

deploy() {
  LC_VERSION="$LC_VERSION" LC_ARCH=amd64 LC_HOST="$1" \
    LC_PORT="$relay_port" LC_PANEL_PORT="$panel_port" \
    LC_BIN_DIR="$bin" LC_DATA_DIR="$work" LC_ENV_FILE="$env_file" \
    LC_UNIT_FILE="$unit" LC_SERVICE_NAME="$service" \
    LC_SERVICE_USER="$service_user" LC_SERVICE_GROUP="$service_group" \
    sh scripts/deploy.sh
}

state_hash() {
  sha256sum "$work/panel.json" "$work/server.json" "$work/server.key" \
    "$work/fullchain.pem" "$work/privkey.pem" | awk '{print $1}'
}

remove_install
trap finish EXIT HUP INT TERM

# First deployment: the exact published binaries, a fresh service and first boot.
deploy localhost
curl -fsS "$health_url" | grep -F '"status":"ok"'
test "$(curl -sS -o /dev/null -w '%{http_code}' "http://127.0.0.1:${panel_port}/api/overview")" = 401
test "$(systemctl is-active "$service.service")" = active
grep -F "ExecStart=$bin/lcd" "$unit"
grep -Fx "AmbientCapabilities=CAP_NET_BIND_SERVICE" "$unit"
grep -Fx "CapabilityBoundingSet=CAP_NET_BIND_SERVICE" "$unit"
grep -Fx 'LC_HOST=localhost' "$env_file"
"$bin/lc" version | grep -F "lc $LC_VERSION"
"$bin/lcd" -version | grep -F "lcd $LC_VERSION"

# A second deployment must keep configuration, administrator state and identities.
state_before=$(state_hash)
deploy must-not-overwrite.invalid
grep -Fx 'LC_HOST=localhost' "$env_file"
test "$(curl -fsS "$health_url" | grep -c '"status":"ok"')" = 1
test "$(systemctl is-active "$service.service")" = active
test "$(state_hash)" = "$state_before"
"$bin/lc" version | grep -F "lc $LC_VERSION"
"$bin/lcd" -version | grep -F "lcd $LC_VERSION"

# Exercise the public update metadata and transactional replacement on the
# published Linux binary. Seed an isolated directory with an older public
# release, then let this release refresh both binaries from its own Release.
update_tmp=$(mktemp -d /tmp/lc-self-update-smoke.XXXXXX)
seed_dir="$update_tmp/bin"
seed_tag=v2.6.0
LC_VERSION="$seed_tag" LC_ARCH=amd64 LC_INSTALL_DIR="$seed_dir" sh scripts/install.sh
"$seed_dir/lc" version | grep -F "lc $seed_tag"
"$seed_dir/lcd" -version | grep -F "lcd $seed_tag"
case "$LC_VERSION" in
  *-*) ;; # A prerelease is not the latest stable channel.
  *) "$bin/lc" update -check | grep -F "lc is up to date ($LC_VERSION; checked $LC_VERSION)" ;;
esac
"$bin/lc" update -version "$LC_VERSION" -force -bin-dir "$seed_dir" | grep -F "updated lc and lcd to $LC_VERSION"
"$seed_dir/lc" version | grep -F "lc $LC_VERSION"
"$seed_dir/lcd" -version | grep -F "lcd $LC_VERSION"
if find "$seed_dir" -maxdepth 1 -name '.lc-*' -print -quit | grep -q .; then
  echo "verify-release-deploy: self-update left staging or rollback files" >&2
  exit 1
fi

echo "Verified published $LC_VERSION: pinned binaries, first install, systemd startup, loopback auth boundary, health, idempotent redeploy and public-release self-update."
