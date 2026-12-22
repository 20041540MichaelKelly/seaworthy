#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Builds the files for a release from a tagged, clean checkout. Usage: ./release.sh v0.1.0 [OUT DIR]
set -euo pipefail
cd "$(dirname "$0")"
v="$1" out="$(mkdir -p "${2:-dist}" && cd "${2:-dist}" && pwd)"
[ "$(git rev-parse HEAD)" = "$(git rev-parse "$v^{commit}")" ] && [ -z "$(git status --porcelain)" ] || { echo "check out $v with nothing changed first" >&2; exit 1; }
when="$(git log -1 --format=%cI)"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
for t in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
  os="${t%/*}" arch="${t#*/}"
  d="$tmp/seaworthy_${v#v}_${os}_${arch}"
  mkdir -p "$d"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags "-s -w -X main.release=$v" -o "$d/seaworthy" ./cmd/seaworthy
  cp LICENSE README.md "$d/"
  cp internal/render/fonts/LICENSE "$d/LICENSE-B612-font"
  find "$d" -exec touch -d "$when" {} +
  tar -C "$tmp" --sort=name --owner=0 --group=0 --numeric-owner -c "$(basename "$d")" | gzip -n > "$out/$(basename "$d").tar.gz"
done
(cd "$out" && sha256sum seaworthy_* > checksums.txt && cat checksums.txt)
