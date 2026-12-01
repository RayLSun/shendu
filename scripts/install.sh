#!/usr/bin/env bash
set -euo pipefail
VERSION="${SHENDU_VERSION:-0.1.0-local}"
PACKAGE_DIR="${SHENDU_PACKAGE_DIR:-./dist}"
INSTALL_DIR="${SHENDU_INSTALL_DIR:-${HOME}/.local/bin}"
case "$(uname -s)" in Darwin) os=darwin ;; Linux) os=linux ;; *) echo "unsupported OS: $(uname -s)" >&2; exit 2 ;; esac
case "$(uname -m)" in x86_64|amd64) arch=amd64 ;; arm64|aarch64) arch=arm64 ;; *) echo "unsupported arch: $(uname -m)" >&2; exit 2 ;; esac
archive="$PACKAGE_DIR/shendu_${VERSION}_${os}_${arch}.tar.gz"
[ -f "$archive" ] || { echo "missing package: $archive. Build one with scripts/build-release.sh or set SHENDU_PACKAGE_DIR." >&2; exit 2; }
checksums="$PACKAGE_DIR/checksums.txt"
[ -f "$checksums" ] || { echo "missing checksums: $checksums" >&2; exit 2; }
expected="$(awk -v file="$(basename "$archive")" '$2 == file {print $1}' "$checksums")"
[ -n "$expected" ] || { echo "checksum entry missing for $(basename "$archive")" >&2; exit 2; }
if command -v sha256sum >/dev/null 2>&1; then actual="$(sha256sum "$archive" | awk '{print $1}')"; else actual="$(shasum -a 256 "$archive" | awk '{print $1}')"; fi
[ "$actual" = "$expected" ] || { echo "checksum mismatch for $archive" >&2; exit 2; }
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
tar -C "$tmp" -xzf "$archive"
mkdir -p "$INSTALL_DIR"
install -m 0755 "$tmp/shendu_${VERSION}_${os}_${arch}/shendu" "$INSTALL_DIR/shendu"
printf 'installed %s\n' "$INSTALL_DIR/shendu"
