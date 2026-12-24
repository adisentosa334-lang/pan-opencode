#!/bin/sh
# ws-recover.sh: restore the full Windscribe + pan-opencode egress stack
# on a freshly (re)built VPS. Run as root, over SSH.
#
#   ssh root@vps 'curl -fsSL <this script> | sh'   (or scp + sh)
#
# What it does:
#   1. installs pan-opencode (linux amd64, GOAMD64=v1 build)
#   2. installs windscribe-cli (CLI-only headless build)
#   3. creates wsuser + linger + runtime dir
#   4. writes ws-rotate.sh (429 -> ip rotate, no CAPTCHA, no disconnect)
#   5. writes apply-ws.sh (proxy 1080 + FirewallMode=Off + gateway start)
#   6. starts the login waiter: as soon as you `windscribe-cli login`,
#      everything wires itself up
#
# You still must do ONE manual login (CAPTCHA is a human-only gate):
#   su - wsuser
#   export XDG_RUNTIME_DIR=/run/user/$(id -u wsuser)
#   windscribe-cli login        # + CAPTCHA by hand
# NEVER `windscribe-cli logout` (burns the session -> CAPTCHA again).

set -e
VPS="${1:-}"   # optional: Windscribe account credentials file (user \n pass)
WSUID=$(id -u wsuser 2>/dev/null || echo 1001)

# 1. gateway
mkdir -p /opt/pan-opencode
cd /opt/pan-opencode
if [ ! -x pan-opencode-v1 ]; then
  curl -fsSL -o pan-opencode \
    https://github.com/adisentosa334-lang/pan-opencode/releases/latest/download/pan-opencode-linux-amd64
  chmod +x pan-opencode && mv pan-opencode pan-opencode-v1
fi
# release ships default amd64; if it crashes with Illegal instruction the
# CPU is pre-AVX — rebuild with GOAMD64=v1 (see release README).

# 2. windscribe CLI (skip if present)
if ! which windscribe-cli >/dev/null 2>&1; then
  VER=$(curl -fsSL "https://api.github.com/repos/Windscribe/Desktop-App/releases/latest" \
        | grep -oE '"tag_name":\s*"[^"]+"' | head -1 | cut -d'"' -f4 | tr -d v)
  curl -fsSL -o /tmp/ws-cli.deb \
    "https://github.com/Windscribe/Desktop-App/releases/download/v$VER/windscribe-cli_${VER}_amd64.deb"
  apt-get install -y -q /tmp/ws-cli.deb >/dev/null
fi

# 3. user
getent passwd wsuser >/dev/null || useradd -m wsuser
loginctl enable-linger wsuser 2>/dev/null || true
mkdir -p "/run/user/$WSUID"
chown "wsuser:" "/run/user/$WSUID"; chmod 700 "/run/user/$WSUID"

if [ -n "$VPS" ] && [ -f "$VPS" ]; then
  cp "$VPS" /home/wsuser/.ws-creds
  chown wsuser: /home/wsuser/.ws-creds
  chmod 600 /home/wsuser/.ws-creds
fi

# 4. rotator
cat > /opt/pan-opencode/ws-rotate.sh <<"ROT"
#!/bin/sh
# 429 rotator: fresh Windscribe egress IP, no CAPTCHA, no disconnect.
set -e
WUID=$(id -u wsuser)
run_ws() { su - wsuser -c "export XDG_RUNTIME_DIR=/run/user/$WUID; $*"; }
if run_ws "timeout 30 windscribe-cli ip rotate" >/dev/null 2>&1; then
    echo "ws-rotate: IP rotated in place"
    exit 0
fi
run_ws "timeout 30 windscribe-cli disconnect" >/dev/null 2>&1 || true
sleep 4
run_ws "timeout 60 windscribe-cli connect best"
sleep 5
echo "ws-rotate: reconnected, egress $(run_ws 'timeout 15 windscribe-cli status' 2>/dev/null | grep -m1 IP | sed 's/.*IP:\s*//')"
ROT
chmod +x /opt/pan-opencode/ws-rotate.sh

# 5. apply script
cat > /opt/pan-opencode/apply-ws.sh <<"APPLY"
#!/bin/sh
# Wire Windscribe as proxy-only egress + start the gateway.
set -e
WUID=$(id -u wsuser)
run_ws() { su - wsuser -c "export XDG_RUNTIME_DIR=/run/user/$WUID; $*"; }
CONF=/home/wsuser/.config/Windscribe/windscribe_cli.conf
[ -f "$CONF" ] || exit 0
sed -i "s/^ShareProxyGatewayEnabled=.*/ShareProxyGatewayEnabled=true/" "$CONF"
sed -i "s/^ShareProxyGatewayPort=.*/ShareProxyGatewayPort=1080/" "$CONF"
sed -i "s/^ShareProxyGatewayWhileConnected=.*/ShareProxyGatewayWhileConnected=true/" "$CONF"
sed -i "s/^FirewallMode=.*/FirewallMode=Off/" "$CONF"
# HARD RULE: no service restart here - a restart in the CLI-only build
# drops the login session. Saved conf changes apply on the next command.
sleep 4
run_ws "timeout 30 windscribe-cli firewall off" || true
run_ws "timeout 60 windscribe-cli connect best" || echo "connect_warn"
sleep 8
run_ws "timeout 30 windscribe-cli firewall off" || true
PROXY_IP=$(curl -s -m 15 -x http://127.0.0.1:1080 https://api.ipify.org || echo "")
DIRECT_IP=$(curl -s -m 15 https://api.ipify.org || echo "")
echo "== proxy egress: ${PROXY_IP:-NONE} | direct egress: $DIRECT_IP =="
cd /opt/pan-opencode
pkill -x pan-opencode-v1 2>/dev/null || true
sleep 1
if [ -n "$PROXY_IP" ] && [ "$PROXY_IP" != "$DIRECT_IP" ]; then
  echo MODE=proxy > /tmp/ws-egress-mode
  setsid ./pan-opencode-v1 -listen 127.0.0.1:8787 \
    -proxy-pool "http://127.0.0.1:1080" \
    -rotate-cmd /opt/pan-opencode/ws-rotate.sh > /tmp/pan.log 2>&1 &
else
  echo MODE=tun > /tmp/ws-egress-mode
  setsid ./pan-opencode-v1 -listen 127.0.0.1:8787 \
    -rotate-cmd /opt/pan-opencode/ws-rotate.sh > /tmp/pan.log 2>&1 &
fi
sleep 4
pgrep -x pan-opencode-v1 && echo GATEWAY_UP || { echo GATEWAY_FAIL; tail -8 /tmp/pan.log; }
K=$(tr -d "\n" < api-key.txt 2>/dev/null || true)
[ -n "$K" ] && curl -s -m 15 -H "Authorization: Bearer $K" http://127.0.0.1:8787/api/status | head -c 400
echo; echo APPLY_DONE
APPLY
chmod +x /opt/pan-opencode/apply-ws.sh

# 6. login waiter
cat > /tmp/wait-login.sh <<"WAIT"
#!/bin/sh
for i in $(seq 1 120); do
  S=$(su - wsuser -c "export XDG_RUNTIME_DIR=/run/user/$(id -u wsuser); timeout 20 windscribe-cli status" 2>/dev/null | grep -m1 "Login:")
  case "$S" in
    *"Logged in"*)
      echo "LOGIN_DETECTED attempt=$i"
      /opt/pan-opencode/apply-ws.sh > /tmp/apply-ws.out 2>&1
      echo "APPLY_RAN rc=$?"
      exit 0;;
  esac
  sleep 30
done
echo TIMEOUT
WAIT
chmod +x /tmp/wait-login.sh
rm -f /tmp/wait-login.out
setsid /tmp/wait-login.sh > /tmp/wait-login.out 2>&1 < /dev/null &

echo
echo "=== RECOVERY DONE ==="
echo "Now do the one manual login (CAPTCHA):"
echo "  su - wsuser"
echo "  export XDG_RUNTIME_DIR=/run/user/$WSUID"
echo "  windscribe-cli login"
echo "The waiter auto-wires proxy + gateway when it sees 'Logged in'."
echo "Then test: curl -s http://127.0.0.1:8787/healthz"
