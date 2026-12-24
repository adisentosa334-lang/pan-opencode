#!/bin/sh
# windscribe-hop.sh: change the egress IP by rotating Windscribe accounts.
#
# Requirements:
#   - windscribe-cli installed (Windscribe Linux CLI-only build; wsctl also works)
#   - ws-accounts.txt next to this script: one "user pass" per line
#   - optional WS_LOCATION env (default: auto/best)
#
# PanRouter wiring (any machine, no warp-cli needed):
#   ./pan-opencode -rotate-cmd ./windscribe-hop.sh
#
# On a 429 free-limit the gateway calls this script; it first tries a cheap
# in-account IP rotation (Pro only, free plans skip it), then switches to the
# next account: logout + login + connect = new egress IP.
set -e
DIR=$(cd "$(dirname "$0")" && pwd)
ACC="$DIR/ws-accounts.txt"
STATE="$DIR/.ws-hop"
LOC="${WS_LOCATION:-}"
TIMEOUT="${WS_TIMEOUT:-60}"

# windscribe-cli refuses root; when the gateway calls this script as root,
# re-exec as the unprivileged Windscribe user.
if [ "$(id -u)" = "0" ] && [ -n "$(getent passwd wsuser 2>/dev/null)" ]; then
    su -s /bin/sh -c "export XDG_RUNTIME_DIR=/run/user/$(id wsuser); exec $0 $*" wsuser "$@"
    exit $?
fi
[ -z "${XDG_RUNTIME_DIR:-}" ] && {
    XDG_RUNTIME_DIR=/run/user/$(id -u)
    export XDG_RUNTIME_DIR
}

# CLI detection: current official CLI, fallback to legacy wsctl.
if command -v windscribe-cli >/dev/null 2>&1; then CLI=windscribe-cli; else CLI=wsctl; fi
case "$CLI" in
    windscribe-cli) LOC="${LOC:-best}" ;;
    *) [ -z "$LOC" ] && LOC=Auto ;;
esac

ip_of() {
    case "$CLI" in
        windscribe-cli)
            windscribe-cli status 2>/dev/null | sed -n 's/^IP:[[:space:]]*//p' | head -1 | sed 's/ (VPN)//;s/ (public)//' || true ;;
        *) wsctl connection ip 2>/dev/null || true ;;
    esac
}

hop_new_account() {
    local n idx line u p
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
    case "$CLI" in
        windscribe-cli)
            timeout 30 "$CLI" logout >/dev/null 2>&1 || true
            timeout 30 "$CLI" login "$u" "$p"
            timeout "$TIMEOUT" "$CLI" connect -n "$LOC" || timeout "$TIMEOUT" "$CLI" connect "$LOC"
            sleep 5
            windscribe-cli status >/dev/null 2>&1 || true ;;
        *)
            wsctl account logout >/dev/null 2>&1 || true
            wsctl account login "$u" "$p"
            wsctl connection connect "$LOC"
            sleep 3 ;;
    esac
    echo "windscribe-hop: account $((idx + 1))/$n active, egress $(ip_of || echo unknown)"
}

# 1) Cheap: in-account IP rotation (Pro/plan feature; free accounts fail it).
before=$(ip_of)
case "$CLI" in
    windscribe-cli)
        if [ -n "$before" ]; then
            timeout 30 "$CLI" ip rotate >/dev/null 2>&1 || true
            sleep 4
            after=$(ip_of)
            if [ -n "$before" ] && [ -n "$after" ] && [ "$before" != "$after" ]; then
                echo "windscribe-hop: IP rotated in current account ($before -> $after)"
                exit 0
            fi
        fi ;;
    *)
        if [ -n "$before" ]; then
            wsctl connection rotate >/dev/null 2>&1 || true
            sleep 2
            after=$(ip_of)
            if [ -n "$before" ] && [ -n "$after" ] && [ "$before" != "$after" ]; then
                echo "windscribe-hop: IP rotated in current account ($before -> $after)"
                exit 0
            fi
        fi ;;
esac

# 2) Switch to the next account (new IP even on free plans).
hop_new_account
