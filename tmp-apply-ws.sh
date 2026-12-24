#!/bin/sh
# Apply Windscribe egress for pan-opencode on this VPS.
# Strategy:
#  1. FirewallMode=Off permanently (SSH-in never gets cut).
#  2. Prefer shared proxy gateway on 127.0.0.1:1080 -> gateway pool mode.
#  3. If the proxy port does not come up (headless build limitation),
#     fall back to TUN egress: system routing carries the egress, gateway
#     runs direct. Only the gateway + cloudflared run on this box, so the
#     blast radius stays tiny.
# Egress rotation on 429: /opt/pan-opencode/ws-rotate.sh (ip rotate, no CAPTCHA).
set -e
WUID=1001
run_ws() { su - wsuser -c "export XDG_RUNTIME_DIR=/run/user/$WUID; $*"; }
CONF=/home/wsuser/.config/Windscribe/windscribe_cli.conf

sed -i "s/^ShareProxyGatewayEnabled=.*/ShareProxyGatewayEnabled=true/" $CONF
sed -i "s/^ShareProxyGatewayPort=.*/ShareProxyGatewayPort=1080/" $CONF
sed -i "s/^ShareProxyGatewayWhileConnected=.*/ShareProxyGatewayWhileConnected=true/" $CONF
sed -i "s/^FirewallMode=.*/FirewallMode=Off/" $CONF

run_ws "systemctl --user restart windscribe"
sleep 8
run_ws "timeout 60 windscribe-cli connect best" || echo "connect_warn"
sleep 8
echo "== status =="
run_ws "timeout 20 windscribe-cli status" | head -8

# probe the shared proxy gateway
PROXY_IP=""
sleep 5
PROXY_IP=$(curl -s -m 15 -x http://127.0.0.1:1080 https://api.ipify.org || echo "")
DIRECT_IP=$(curl -s -m 15 https://api.ipify.org || echo "")
echo "== proxy egress: ${PROXY_IP:-NONE} =="
echo "== direct egress: $DIRECT_IP =="

cd /opt/pan-opencode
pkill -x pan-opencode-v1 2>/dev/null || true
sleep 1
if [ -n "$PROXY_IP" ] && [ "$PROXY_IP" != "$DIRECT_IP" ]; then
    echo "MODE=proxy" > /tmp/ws-egress-mode
    setsid ./pan-opencode-v1 -listen 127.0.0.1:8787 \
      -proxy-pool "http://127.0.0.1:1080" \
      -rotate-cmd /opt/pan-opencode/ws-rotate.sh > /tmp/pan.log 2>&1 &
else
    echo "MODE=tun" > /tmp/ws-egress-mode
    setsid ./pan-opencode-v1 -listen 127.0.0.1:8787 \
      -rotate-cmd /opt/pan-opencode/ws-rotate.sh > /tmp/pan.log 2>&1 &
fi
sleep 4
if pgrep -x pan-opencode-v1 > /dev/null; then
    echo GATEWAY_UP
    cat /tmp/ws-egress-mode
    tail -4 /tmp/pan.log
else
    echo GATEWAY_FAIL
    tail -8 /tmp/pan.log
fi
echo "== status api =="
K=$(tr -d "\n" < api-key.txt 2>/dev/null || true)
[ -n "$K" ] && curl -s -m 15 -H "Authorization: Bearer $K" http://127.0.0.1:8787/api/status | head -c 400
echo
echo APPLY_DONE
