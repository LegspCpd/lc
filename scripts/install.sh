#!/bin/sh
# Install published Linux or Android binaries.
# Overrides: LC_REPO, LC_VERSION, LC_ARCH, LC_OS, LC_INSTALL_DIR,
# LC_SKIP_DEPS, LC_NO_ELEVATE, LC_INSTALL_USER_HELPER. LC_INSTALL_BASE_URL is an
# internal/CI and mirror hook for staging artifacts that have not been published
# to GitHub Releases yet.
set -eu

REPO="${LC_REPO:-LegspCpd/lc}"
INSTALL_DIR="${LC_INSTALL_DIR:-${HOME}/.local/bin}"
SKIP_DEPS="${LC_SKIP_DEPS:-0}"
NO_ELEVATE="${LC_NO_ELEVATE:-0}"
INSTALL_USER_HELPER="${LC_INSTALL_USER_HELPER:-1}"
arch="${LC_ARCH:-}"
os="${LC_OS:-}"

case "$SKIP_DEPS" in 0|1) ;; *) echo "LC_SKIP_DEPS must be 0 or 1." >&2; exit 1 ;; esac
case "$NO_ELEVATE" in 0|1) ;; *) echo "LC_NO_ELEVATE must be 0 or 1." >&2; exit 1 ;; esac
case "$INSTALL_USER_HELPER" in 0|1) ;; *) echo "LC_INSTALL_USER_HELPER must be 0 or 1." >&2; exit 1 ;; esac

have_downloader() {
  command -v curl >/dev/null 2>&1 || command -v wget >/dev/null 2>&1
}

have_sha256() {
  command -v sha256sum >/dev/null 2>&1 || command -v shasum >/dev/null 2>&1
}

as_root() {
  if [ "$(id -u)" -eq 0 ]; then
    "$@"
  elif [ "$NO_ELEVATE" = 1 ]; then
    return 1
  elif command -v sudo >/dev/null 2>&1; then
    sudo "$@"
  else
    return 1
  fi
}

# Binary installation only needs a downloader, tar and a SHA-256 tool. Install
# those prerequisites rather than failing halfway through an otherwise
# supported Linux/Android system. LC_SKIP_DEPS=1 keeps this strictly offline.
if [ "$SKIP_DEPS" != 1 ] && { ! have_downloader || ! command -v tar >/dev/null 2>&1 || ! have_sha256; }; then
  if [ "$NO_ELEVATE" = 1 ] && [ "$(id -u)" -ne 0 ] && [ -z "${TERMUX_VERSION:-}" ]; then
    echo "Missing curl/wget, tar, or a SHA-256 tool. LC_NO_ELEVATE=1 forbids sudo; ask your user package manager or administrator to provide them, then rerun without granting this installer elevated privileges." >&2
    exit 1
  fi
  packages=""
  have_downloader || packages="$packages curl"
  command -v tar >/dev/null 2>&1 || packages="$packages tar"
  have_sha256 || packages="$packages coreutils"
  if [ -n "${TERMUX_VERSION:-}" ] && command -v pkg >/dev/null 2>&1; then
    echo "Installing bootstrap dependencies with Termux pkg:$packages"
    pkg install -y $packages ca-certificates
  elif command -v apt-get >/dev/null 2>&1; then
    echo "Installing bootstrap dependencies with apt-get:$packages ca-certificates"
    as_root env DEBIAN_FRONTEND=noninteractive apt-get update -qq || true
    as_root env DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends $packages ca-certificates
  elif command -v dnf >/dev/null 2>&1; then
    echo "Installing bootstrap dependencies with dnf:$packages ca-certificates"
    as_root dnf install -y -q $packages ca-certificates
  elif command -v yum >/dev/null 2>&1; then
    echo "Installing bootstrap dependencies with yum:$packages ca-certificates"
    as_root yum install -y -q $packages ca-certificates
  elif command -v apk >/dev/null 2>&1; then
    echo "Installing bootstrap dependencies with apk:$packages ca-certificates"
    as_root apk add --no-cache $packages ca-certificates
  elif command -v pacman >/dev/null 2>&1; then
    echo "Installing bootstrap dependencies with pacman:$packages ca-certificates"
    as_root pacman -Sy --noconfirm --needed $packages ca-certificates
  elif command -v zypper >/dev/null 2>&1; then
    echo "Installing bootstrap dependencies with zypper:$packages ca-certificates"
    as_root zypper --non-interactive --quiet install $packages ca-certificates
  else
    echo "Missing downloader/tar/SHA-256 tooling and no supported package manager is usable. Install curl, tar and coreutils, or set LC_SKIP_DEPS=1 after installing them." >&2
    exit 1
  fi
fi

have_downloader || { echo "curl or wget is required." >&2; exit 1; }
command -v tar >/dev/null 2>&1 || { echo "tar is required." >&2; exit 1; }
have_sha256 || { echo "A SHA-256 tool (sha256sum or shasum) is required." >&2; exit 1; }

if [ -z "$arch" ]; then
  machine="${TERMUX_ARCH:-$(uname -m)}"
  case "$machine" in
    x86_64|amd64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    i386|i486|i586|i686) arch=386 ;;
    arm|armv7l|armv7*|armv8l) arch=arm ;;
    loongarch64|loong64) arch=loong64 ;;
    mips) arch=mips ;;
    mipsel|mipsle) arch=mipsle ;;
    mips64) arch=mips64 ;;
    mips64el|mips64le) arch=mips64le ;;
    ppc64) arch=ppc64 ;;
    ppc64le) arch=ppc64le ;;
    riscv64) arch=riscv64 ;;
    s390x) arch=s390x ;;
    *)
      echo "Unsupported machine '$machine'. Set LC_ARCH to a published archive architecture." >&2
      exit 1
      ;;
  esac
fi

if [ -z "$os" ]; then
  kernel=$(uname -s 2>/dev/null || true)
  case "$kernel" in
    Linux|Android) ;;
    *)
      echo "Unsupported operating system '$kernel'; only Linux and Android are supported." >&2
      exit 1
      ;;
  esac
  os=linux
  if [ "$kernel" = "Android" ] || [ -n "${TERMUX_VERSION:-}" ] ||
     [ -n "${ANDROID_ROOT:-}" ] || [ -n "${ANDROID_DATA:-}" ]; then
    os=android
  fi
fi

case "$os:$arch" in
  linux:amd64|linux:arm64|linux:386|linux:arm|linux:loong64|linux:mips|linux:mipsle|linux:mips64|linux:mips64le|linux:ppc64|linux:ppc64le|linux:riscv64|linux:s390x) ;;
  android:amd64|android:arm64|android:386|android:arm) ;;
  android:*)
    echo "Unsupported Android architecture '$arch'; use amd64, arm64, 386, or arm." >&2
    exit 1
    ;;
  *)
    echo "Unsupported platform '$os/$arch'." >&2
    exit 1
    ;;
esac

tag="${LC_VERSION:-latest}"
if [ -n "${LC_INSTALL_BASE_URL:-}" ]; then
  # Staging-only hook: workflows serve checksum-verified archives here before
  # a tag is published. Normal installs always use the GitHub Release below.
  base="${LC_INSTALL_BASE_URL%/}"
elif [ "$tag" = latest ]; then
  base="https://github.com/${REPO}/releases/latest/download"
else
  case "$tag" in v*) ;; *) tag="v${tag}" ;; esac
  base="https://github.com/${REPO}/releases/download/${tag}"
fi

archive="lc-${os}-${arch}.tar.gz"
tmp=$(mktemp -d "${TMPDIR:-/tmp}/lc-install.XXXXXX")
trap 'rm -rf "$tmp"' EXIT HUP INT TERM

download() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --retry 3 --retry-delay 2 "$1" -o "$2"
  elif command -v wget >/dev/null 2>&1; then
    wget -q -O "$2" "$1"
  else
    echo "curl or wget is required." >&2
    exit 1
  fi
}

echo "Downloading ${tag} for ${os}/${arch}..."
download "${base}/${archive}" "${tmp}/${archive}"
download "${base}/${archive}.sha256" "${tmp}/${archive}.sha256"

if command -v sha256sum >/dev/null 2>&1; then
  (cd "$tmp" && sha256sum -c "${archive}.sha256")
elif command -v shasum >/dev/null 2>&1; then
  (cd "$tmp" && shasum -a 256 -c "${archive}.sha256")
else
  echo "A SHA-256 tool (sha256sum or shasum) is required." >&2
  exit 1
fi

tar -xzf "${tmp}/${archive}" -C "$tmp"
mkdir -p "$INSTALL_DIR"
for name in lc lcd; do
  binary="${tmp}/lc-${os}-${arch}/${name}"
  if [ ! -f "$binary" ]; then
    echo "Archive is missing ${name}." >&2
    exit 1
  fi
  cp "$binary" "${INSTALL_DIR}/.${name}-install.$$"
  chmod 0755 "${INSTALL_DIR}/.${name}-install.$$"
  mv -f "${INSTALL_DIR}/.${name}-install.$$" "${INSTALL_DIR}/${name}"
  echo "Installed ${INSTALL_DIR}/${name}"
done
# The optional user-space lifecycle helper is shipped only with Linux
# archives. Older releases do not contain it; binary-only installation stays
# backward compatible. It is never needed for foreground lc/lcd usage.
if [ "$INSTALL_USER_HELPER" = 1 ] && [ -f "${tmp}/lc-${os}-${arch}/lc-user" ]; then
  cp "${tmp}/lc-${os}-${arch}/lc-user" "${INSTALL_DIR}/.lc-user-install.$$"
  chmod 0755 "${INSTALL_DIR}/.lc-user-install.$$"
  mv -f "${INSTALL_DIR}/.lc-user-install.$$" "${INSTALL_DIR}/lc-user"
  echo "Installed ${INSTALL_DIR}/lc-user"
fi
case ":${PATH:-}:" in
  *":${INSTALL_DIR}:"*) ;;
  *)
    echo "Add it to PATH for future shells:"
    echo "  export PATH=\"${INSTALL_DIR}:\$PATH\""
    ;;
esac
