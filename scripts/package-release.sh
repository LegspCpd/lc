#!/bin/sh
# Package Linux and Android CI cross-build outputs as tar.gz archives.
# This only archives files; it never executes a target binary.
set -eu

VERSION="${1:?usage: package-release.sh VERSION STAGING_DIR DIST_DIR}"
STAGING="${2:?missing staging directory}"
DIST="${3:-dist}"
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)

# The released v2.50.0 self-updater rejects archives with more than 64 members.
# Keep new archives within that ceiling so older installations can upgrade;
# newer self-updaters accept more entries, but this packaging contract stays.
LEGACY_ARCHIVE_ENTRY_LIMIT=64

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
android/amd64
android/arm64
android/386
android/arm
'

for target in $targets; do
  os=${target%/*}
  arch=${target#*/}
  stem="lc-${os}-${arch}"
  source_file="$STAGING/$stem"
  server_file="$STAGING/lcd-${os}-${arch}"
  archive="$stem.tar.gz"
  for compiled in "$source_file" "$server_file"; do
    if [ ! -f "$compiled" ]; then
      echo "missing compiled binary: $compiled" >&2
      exit 1
    fi
  done

  pkg="$WORK/$stem"
  mkdir -p "$pkg/docs"
  cp "$source_file" "$pkg/lc"
  cp "$server_file" "$pkg/lcd"
  chmod 0755 "$pkg/lc" "$pkg/lcd"
  if [ "$os" = linux ]; then
    cp "$ROOT/scripts/lc-user" "$pkg/lc-user"
    chmod 0755 "$pkg/lc-user"
  fi
  cp "$ROOT/LICENSE" "$ROOT/README.md" "$pkg/"
  # Ship the operator runbooks plus the note for this exact version only.
  # Historical release notes remain in the repository and on the Releases page;
  # bundling all of them had pushed the v2.50.0 archive to 65 tar entries.
  for doc in "$ROOT"/docs/*.md; do
    [ -f "$doc" ] || continue
    case "$doc" in
      */RELEASE_*.md) continue ;;
    esac
    cp "$doc" "$pkg/docs/"
  done
  release_note="$ROOT/docs/RELEASE_${VERSION}.md"
  if [ -f "$release_note" ]; then
    cp "$release_note" "$pkg/docs/"
  fi

  tar -C "$WORK" -czf "$DIST/$archive" "$stem"
  entries=$(tar -tzf "$DIST/$archive" | wc -l | tr -d ' ')
  if [ "$entries" -gt "$LEGACY_ARCHIVE_ENTRY_LIMIT" ]; then
    echo "archive $archive has $entries entries; the v2.50.0 self-updater accepts at most $LEGACY_ARCHIVE_ENTRY_LIMIT" >&2
    exit 1
  fi
  (cd "$DIST" && sha256sum "$archive" > "$archive.sha256")
done

(cd "$DIST" && sha256sum *.tar.gz > SHA256SUMS)
cp "$ROOT/scripts/install.sh" "$DIST/install.sh"
chmod 0755 "$DIST/install.sh"
printf 'Packaged %s: %s\n' "$VERSION" "$(find "$DIST" -type f | wc -l)"
