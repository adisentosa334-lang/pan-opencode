#!/bin/sh
# Rotate the phone's mobile IP from Termux.
# Order: Shizuku (rish) -> root (su) -> clear error.
# Wire it as: pan-opencode -rotate-cmd "./android-rotate.sh"

run_priv() {
  if command -v rish >/dev/null 2>&1; then
    RISH_APPLICATION_ID="${RISH_APPLICATION_ID:-com.termux}" rish -c "$1"
    return $?
  fi
  if command -v su >/dev/null 2>&1; then
    su -c "$1"
    return $?
  fi
  return 1
}

if run_priv 'svc data disable' 2>/dev/null; then
  sleep 2
  run_priv 'svc data enable'
  exit 0
fi

if run_priv 'cmd connectivity airplane-mode enable' 2>/dev/null; then
  sleep 3
  run_priv 'cmd connectivity airplane-mode disable'
  exit 0
fi

echo "Shizuku (rish) atau root tidak tersedia. Pakai ADB dari PC atau toggle manual." >&2
exit 1
