#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
VERSION="${1:-${SHENDU_VERSION:-0.1.0-local}}"
DIST="${SHENDU_DIST_DIR:-$ROOT/dist}"
TARGETS="${SHENDU_TARGETS:-darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64 windows/arm64}"

cd "$ROOT"
command -v pnpm >/dev/null 2>&1 || { echo "missing dependency: pnpm" >&2; exit 2; }
command -v go >/dev/null 2>&1 || { echo "missing dependency: go" >&2; exit 2; }
(cd web && pnpm install --frozen-lockfile && pnpm build)
mkdir -p "$DIST"

for target in $TARGETS; do
  GOOS="${target%/*}"
  GOARCH="${target#*/}"
  name="shendu_${VERSION}_${GOOS}_${GOARCH}"
  stage="$DIST/$name"
  rm -rf "$stage"
  mkdir -p "$stage"
  binary="shendu"
  if [ "$GOOS" = "windows" ]; then binary="shendu.exe"; fi
  echo "building $name"
  CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" go build -trimpath -o "$stage/$binary" ./cmd/shendu
  cp README.md "$stage/README.md"
  if [ -f LICENSE ]; then cp LICENSE "$stage/LICENSE"; fi
  cat > "$stage/INSTALL.txt" <<'INSTALL'
This archive is a local build artifact. It is not evidence of a public release.
Run `shendu version`, then `shendu init --auto --dry-run --json` in the target Agent shell.
The binary embeds the Web UI built by scripts/build-release.sh.
INSTALL
  if [ "$GOOS" = "windows" ]; then
    python3 - "$stage" "$DIST/$name.zip" <<'PY'
import os, sys, zipfile
stage, output = sys.argv[1:]
with zipfile.ZipFile(output, 'w', zipfile.ZIP_DEFLATED) as archive:
    for root, _, files in os.walk(stage):
        for name in sorted(files):
            path = os.path.join(root, name)
            archive.write(path, os.path.relpath(path, stage))
PY
    rm -rf "$stage"
  else
    tar -C "$DIST" -czf "$DIST/$name.tar.gz" "$name"
    rm -rf "$stage"
  fi
done

cd "$DIST"
: > checksums.txt
for archive in shendu_"$VERSION"_*; do
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$archive" >> checksums.txt
  else
    shasum -a 256 "$archive" >> checksums.txt
  fi
done
cat > VERSION.txt <<VERSIONFILE
version=$VERSION
built_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)
targets=$TARGETS
public_release=false
VERSIONFILE
printf 'artifacts written to %s\n' "$DIST"
