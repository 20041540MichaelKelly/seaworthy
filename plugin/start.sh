#!/bin/sh
# SPDX-License-Identifier: MIT
# Runs when a Claude Code session starts. Builds Seaworthy from this copy of the
# plugin, which takes a moment the first time and nothing after that, puts it on
# the path for this session, and lets it say what it expects.
input=$(cat)
git rev-parse --git-dir >/dev/null 2>&1 || exit 0
root=${CLAUDE_PLUGIN_ROOT:-$(cd "$(dirname "$0")/.." && pwd)}
bin=${CLAUDE_PLUGIN_DATA:-${XDG_CACHE_HOME:-$HOME/.cache}/seaworthy/plugin}/bin
mkdir -p "$bin"

# Apps started from a desktop often have a shorter path than a terminal does.
for d in /usr/local/go/bin /opt/homebrew/bin /usr/local/bin "$HOME/go/bin"; do
  case ":$PATH:" in *":$d:"*) ;; *) [ -d "$d" ] && PATH="$PATH:$d" ;; esac
done
export PATH

if ! command -v go >/dev/null; then
  echo "Seaworthy is installed but cannot run, because it needs Go 1.22 or later and there is none here. Tell the person once, with the address https://go.dev/dl, and then carry on without it."
  exit 0
fi
if ! why=$(cd "$root" && GOWORK=off GOFLAGS= go build -trimpath -buildvcs=false -o "$bin/seaworthy" ./cmd/seaworthy 2>&1); then
  echo "Seaworthy is installed but could not be built, so it is not running. Tell the person once, with the reason: $(printf %s "$why" | tail -n 3)"
  exit 0
fi
[ -z "$CLAUDE_ENV_FILE" ] || printf "export PATH='%s':\"\$PATH\"\n" "$bin" >>"$CLAUDE_ENV_FILE"
printf %s "$input" | "$bin/seaworthy" hook start
