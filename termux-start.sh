#!/bin/sh
# Start pan-opencode as a phone relay in Termux.
# Usage: ./termux-start.sh [cloudflared.yml]
set -eu

cd "$(dirname "$0")"
TUNNEL_CONFIG="${1:-cloudflared.yml}"
BIN="./pan-opencode-linux-arm64"
CF="./cloudflared"

command -v termux-wake-lock >/dev/null 2>&1 && termux-wake-lock || true

if [ ! -x "$BIN" ]; then
  echo "missing $BIN. Download the linux-arm64 release asset." >&2
  exit 1
fi

ARGS="-listen 127.0.0.1:8787 -rotate-cmd ./android-rotate.sh"
if [ -x "$CF" ] && [ -f "$TUNNEL_CONFIG" ]; then
  exec "$BIN" $ARGS -tunnel -tunnel-config "$TUNNEL_CONFIG" -cloudflared "$CF"
fi

echo "cloudflared atau $TUNNEL_CONFIG tidak ada; jalan tanpa tunnel." >&2
exec "$BIN" $ARGS
