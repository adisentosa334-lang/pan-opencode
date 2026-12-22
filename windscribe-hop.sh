#!/bin/sh
# windscribe-hop.sh: change the egress IP by rotating Windscribe accounts.
#
# Requirements:
#   - wsctl installed (Windscribe Linux client, TUN or proxy mode)
#   - ws-accounts.txt next to this script: one "user pass" per line
#   - optional WS_LOCATION env (default: Auto)
#
# PanRouter wiring (any machine, no warp-cli needed):
#   ./pan-opencode -rotate-cmd ./windscribe-hop.sh
#   and/or add the Windscribe local proxy to the pool:
#   ./pan-opencode -proxy-pool "socks5://127.0.0.1:1080" -rotate-cmd ./windscribe-hop.sh
#
# On a 429 free-limit the gateway calls this script; it first tries a cheap
# in-account IP rotation, then switches to the next account and reconnects.
set -e
DIR=$(cd "$(dirname "$0")" && pwd)
ACC="$DIR/ws-accounts.txt"
STATE="$DIR/.ws-hop"
LOC="${WS_LOCATION:-Auto}"

ip_of() { curl -s -m 8 https://cloudflare.com/cdn-cgi/trace | sed -n 's/^ip=//p'; }

# 1) Cheap: multi-IP rotation within the current account.
before=$(ip_of || true)
wsctl connection rotate >/dev/null 2>&1 || true
sleep 2
after=$(ip_of || true)
if [ -n "$before" ] && [ -n "$after" ] && [ "$before" != "$after" ]; then
    echo "windscribe-hop: IP rotated in current account ($before -> $after)"
    exit 0
fi

# 2) Switch to the next account.
n=$(grep -c . "$ACC" 2>/dev/null || echo 0)
if [ "$n" -le 0 ]; then
    echo "windscribe-hop: no accounts in $ACC" >&2
    exit 1
fi
idx=$(cat "$STATE" 2>/dev/null || echo 0)
idx=$(( (idx + 1) % n ))
echo "$idx" > "$STATE"

line=$(sed -n "$((idx + 1))p" "$ACC")
u=${line%% *}
p=${line#* }
wsctl account logout >/dev/null 2>&1 || true
wsctl account login "$u" "$p"
wsctl connection connect "$LOC"
sleep 3
new=$(ip_of || true)
echo "windscribe-hop: account $((idx + 1))/$n active, egress ${new:-unknown}"
