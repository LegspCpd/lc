#!/bin/sh
# Install a published Linux binary. Overrides: LC_REPO, LC_VERSION, LC_ARCH, LC_INSTALL_DIR.
set -eu

REPO="${LC_REPO:-LegspCpd/lc}"
INSTALL_DIR="${LC_INSTALL_DIR:-${HOME}/.local/bin}"
arch="${LC_ARCH:-}"

if [ -z "$arch" ]; then
  machine=$(uname -m)
  case "$machine" in
    x86_64|amd64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    i386|i486|i586|i686) arch=386 ;;
    armv7l|armv7*) arch=arm ;;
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

case "$arch" in
  amd64|arm64|386|arm|loong64|mips|mipsle|mips64|mips64le|ppc64|ppc64le|riscv64|s390x) ;;
  *) echo "Unsupported architecture '$arch'." >&2; exit 1 ;;
esac

tag="${LC_VERSION:-latest}"
if [ "$tag" = latest ]; then
  base="https://github.com/${REPO}/releases/latest/download"
else
  case "$tag" in v*) ;; *) tag="v${tag}" ;; esac
  base="https://github.com/${REPO}/releases/download/${tag}"
fi

archive="lc-linux-${arch}.tar.gz"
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

echo "Downloading ${tag} for linux/${arch}..."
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
  binary="${tmp}/lc-linux-${arch}/${name}"
  if [ ! -f "$binary" ]; then
    echo "Archive is missing ${name}." >&2
    exit 1
  fi
  cp "$binary" "${INSTALL_DIR}/.${name}-install.$$"
  chmod 0755 "${INSTALL_DIR}/.${name}-install.$$"
  mv -f "${INSTALL_DIR}/.${name}-install.$$" "${INSTALL_DIR}/${name}"
  echo "Installed ${INSTALL_DIR}/${name}"
done
case ":${PATH:-}:" in
  *":${INSTALL_DIR}:"*) ;;
  *)
    echo "Add it to PATH for future shells:"
    echo "  export PATH=\"${INSTALL_DIR}:\$PATH\""
    ;;
esac
