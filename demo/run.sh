#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Builds the made-up repository and works out its plan. Package data is a saved copy,
# so the result is the same every time. Usage: demo/run.sh [REPO DIR] [OUT DIR]
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
dir="${1:-/tmp/ctv-ad-server}" out="${2:-/tmp/plan}"
[ -e "$dir" ] || "$here/make.sh" "$dir"
export CUSTOMS_REGISTRY_FIXTURE="$here/registry.json" CUSTOMS_NOW=2026-12-22T09:00:00Z SEAWORTHY_OSV_FILE="$here/vulnerabilities.json"
"${SEAWORTHY:-$here/../seaworthy}" plan --repo "$dir" --tickets "$here/tickets.json" --qa hana/shop-overlay="$here/qa/shop-overlay" --out "$out"
echo "Open $out/board.html for the page."
