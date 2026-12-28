#!/bin/sh
# Package CI cross-build outputs. This only archives files; it never executes a target binary.
set -eu

VERSION="${1:?usage: package-release.sh VERSION STAGING_DIR DIST_DIR}"
STAGING="${2:?missing staging directory}"
DIST="${3:-dist}"
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)

# Archive commands run from a temporary work directory. Resolve the output
# directory against the caller's cwd first so dist/ always receives archives.
case "$DIST" in
  /*) ;;
  *) DIST="$(pwd)/$DIST" ;;
esac

rm -rf "$DIST"
mkdir -p "$DIST"
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT HUP INT TERM

targets='
linux/amd64
linux/arm64
linux/386
linux/arm
linux/loong64
linux/mips
linux/mipsle
linux/mips64
linux/mips64le
linux/ppc64
linux/ppc64le
linux/riscv64
linux/s390x
windows/amd64
windows/arm64
windows/386
'

for target in $targets; do
  os=${target%/*}
  arch=${target#*/}
  stem="lc-${os}-${arch}"
  if [ "$os" = windows ]; then
    source_file="$STAGING/$stem.exe"
    server_file="$STAGING/lcd-${os}-${arch}.exe"
    binary=lc.exe
    server_binary=lcd.exe
    archive="$stem.zip"
  else
    source_file="$STAGING/$stem"
    server_file="$STAGING/lcd-${os}-${arch}"
    binary=lc
    server_binary=lcd
    archive="$stem.tar.gz"
  fi
  for compiled in "$source_file" "$server_file"; do
    if [ ! -f "$compiled" ]; then
      echo "missing compiled binary: $compiled" >&2
      exit 1
    fi
  done

  pkg="$WORK/$stem"
  mkdir -p "$pkg/docs"
  cp "$source_file" "$pkg/$binary"
  cp "$server_file" "$pkg/$server_binary"
  chmod 0755 "$pkg/$binary"
  chmod 0755 "$pkg/$server_binary"
  cp "$ROOT/LICENSE" "$ROOT/README.md" "$pkg/"
  for doc in "$ROOT"/docs/*.md; do
    [ -f "$doc" ] && cp "$doc" "$pkg/docs/"
  done

  if [ "$os" = windows ]; then
    (cd "$WORK" && zip -q -r "$DIST/$archive" "$stem")
  else
    tar -C "$WORK" -czf "$DIST/$archive" "$stem"
  fi
  (cd "$DIST" && sha256sum "$archive" > "$archive.sha256")
done

(cd "$DIST" && sha256sum *.tar.gz *.zip > SHA256SUMS)
printf 'Packaged %s: %s\n' "$VERSION" "$(find "$DIST" -type f | wc -l)"
