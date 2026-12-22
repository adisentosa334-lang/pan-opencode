# pan-opencode

OpenAI-compatible gateway to OpenCode (`opencode.ai`) with rotating egress and a
Cloudflare tunnel so PanRouter-Go can call it from anywhere.

## What it does

- `GET /v1/models` proxies `https://opencode.ai/zen/v1/models` (cached 10 min) and marks free ids with `"free": true` plus a `[FREE]` name suffix. IDs are unchanged so routing stays correct.
- `POST /v1/chat/completions`, `/v1/responses`, `/v1/messages` forward to the
  right OpenCode lane (free keyless gate for `-free` / `big-pickle` models,
  `/zen/v1` for keyed models), streaming SSE passthrough.
- All upstream traffic goes through `-proxy` (default `auto`: the openhop
  proxy at `http://127.0.0.1:41987` when it is listening, otherwise direct).
- On `429 FreeUsageLimitError`: rotates egress (Cloudflare WARP hop via
  `warp-cli`, Tor NEWNYM, or `-rotate-cmd`), closes idle connections, retries
  the request.
- Optional Cloudflare tunnel (`-tunnel`): quick `trycloudflare.com` URL, or
  named tunnel with `CLOUDFLARE_TUNNEL_TOKEN`.
- Free-tier shape guard: for `-free` / `big-pickle` models the gateway forces
  the wire shape the upstream gate requires — `stream: true`, `bash` + `read`
  tools, an `<env>` block in the system prompt, and a canonical descending
  `x-opencode-session` id — so any OpenAI-compatible client works keyless.
- Egress quota ledger: the free tier meters per egress block (IPv6 `/64`,
  IPv4 address), not per address, and resets 00:00 UTC. A block that returns
  `429 FreeUsageLimitError` is parked until its `Retry-After` (or midnight
  UTC); rotation then moves the request to a different block instead of
  re-hammering the spent one. Sticky per-block session ids keep prompt-cache
  affinity. State persists in `pan-ledger.json` and rolls over daily.
- Proxy pool mode (`-proxy-pool "http://host:port socks5://host2:port2 ..."`
  or `PANOPENCODE_PROXY_POOL`, or the dashboard "Proxy pool" mode). One proxy
  = one egress block = one daily budget. On `429` the gateway advances to
  the next proxy, so it works anywhere — local WARP MASQUE lane, residential
  pool, VPS exits — with no `warp-cli` and no root on the host.

## Run

```powershell
# named tunnel (created: pan-opencode -> opencode.renunganbot.qzz.io)
.\pan-opencode.exe -tunnel -tunnel-config cloudflared.yml

# quick tunnel (trycloudflare.com; note: DNS for quick tunnels did not resolve here)
.\pan-opencode.exe -tunnel

# direct upstream (no proxy), quick tunnel
.\pan-opencode.exe -proxy direct -tunnel

# custom rotator command
.\pan-opencode.exe -rotate-cmd "python C:\path\to\openhop\src\zen_hop.py" -tunnel

# proxy pool: one exit per line/whitespace; 429 rotates to the next exit
.\pan-opencode.exe -proxy-pool "http://127.0.0.1:41987 socks5://vps:40002" -tunnel
```

First run creates `api-key.txt` (incoming API key) and prints it. Protect the
public tunnel: every `/v1/*` request needs `Authorization: Bearer <key>` or
`X-API-Key: <key>`.

`cloudflared.example.yml` shows the named tunnel shape. Copy it to
`cloudflared.yml`, set the tunnel UUID, credentials path, and hostname. Do not
commit `cloudflared.yml` or the credentials JSON.

## Windscribe multi-account rotator

`windscribe-hop.sh` (shipped in releases; POSIX sh — Linux/VPS native, runs
in WSL2/Termux too; on bare Windows swap the `wsctl` calls for `wscmd`)
gives the gateway a rotating, non-shared egress: each Windscribe account is
its own /32 pool, and the script falls through accounts when the current
one's IPs are exhausted or multi-IP rotation is unavailable.

```sh
# 1. Install the Windscribe client + CLI (wsctl on Linux/WSL/Termux, wscmd on Windows)
# 2. Fill ws-accounts.txt next to the script, one account per line:
#      user1 password1
#      user2 password2
# 3. Point the gateway at it
./pan-opencode -rotate-cmd ./windscribe-hop.sh
# optional: run the client in proxy mode and add its SOCKS port to the pool
./pan-opencode -proxy-pool "socks5://127.0.0.1:1080" -rotate-cmd ./windscribe-hop.sh
```

On every `429 FreeUsageLimitError` the gateway runs the script; it first
tries an in-account `connection rotate` (new IP, same /32 family), then
switches to the next account (new /32 = new daily free-tier budget).
`ws-accounts.txt` is gitignored — never commit it.


Open `http://127.0.0.1:8787/` or `https://opencode.renunganbot.qzz.io/`. The
panel asks for the API key from `api-key.txt` (or the key printed at startup),
then shows the sidebar sections: Ringkasan, Egress, WARP, Tor, API dan Tunnel,
Pengaturan, Log.

- Egress mode: auto (openhop proxy 127.0.0.1:41987 when listening), HTTP proxy,
  Tor SOCKS5, or direct. Saved to `config.json` and applied live.
- WARP: status, connect, disconnect, new IP (hop), rotate keys, endpoint reset.
- Tor: SOCKS/control port status and circuit rotate (SIGNAL NEWNYM).
- **OpenCode**: CLI path and version, auth.json location, credentials list (masked), import API key from the OpenCode CLI, save or test a key, copy the interactive login command.
- **API dan Tunnel**: copy/regenerate API key, copy public base URL for PanRouter.
- Pengaturan: max retries, rotate command, public URL override.
- Log: last 300 server log lines.

## PanRouter-Go setup

Add a custom provider node (Dashboard → Providers → Add custom):

- Type: OpenAI-compatible chat
- Base URL: `https://opencode.renunganbot.qzz.io/v1`
- API key: contents of `api-key.txt`
- Proxy pool: none (PanRouter hits the public URL; rotation happens inside pan-opencode)

## Relay

pan-opencode is the relay. PanRouter-Go points at this service, and this
service owns the outbound egress to OpenCode.

```text
PanRouter-Go
  -> https://<named-tunnel-hostname>/v1   (Cloudflare edge)
  -> cloudflared on the phone or PC
  -> pan-opencode 127.0.0.1:8787
  -> egress: direct / openhop proxy / Tor / custom proxy
  -> opencode.ai
```

The tunnel is only the inbound path. The outbound IP is whatever the chosen
egress uses.

## Build

```sh
go test ./...
go build -o pan-opencode .
GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o pan-opencode-linux-arm64 .
```

GitHub Actions also builds both Linux targets and a Windows binary on every
push, and publishes them to Releases when a `v*` tag is pushed.

## Android (Termux)

Binary Linux arm64 tersedia dari GitHub Releases
(<https://github.com/adisentosa334-lang/pan-opencode/releases/latest>).
Di Termux:

```sh
pkg install ca-certificates curl
mkdir -p ~/pan-opencode && cd ~/pan-opencode
BASE=https://github.com/adisentosa334-lang/pan-opencode/releases/latest/download
curl -fL -o pan-opencode-linux-arm64 "$BASE/pan-opencode-linux-arm64"
curl -fL -o android-rotate.sh "$BASE/android-rotate.sh"
curl -fL -o termux-start.sh "$BASE/termux-start.sh"
chmod +x pan-opencode-linux-arm64 android-rotate.sh termux-start.sh
```

### Tunnel relay

Di PC, buat named tunnel sekali:

```sh
cloudflared tunnel create pan-opencode-phone
cloudflared tunnel route dns pan-opencode-phone panopencode.example.com
```

Salin `cloudflared` (linux arm64), file credentials `<uuid>.json`, dan
`cloudflared.example.yml` ke folder Termux, lalu isi `cloudflared.yml`:

```yaml
tunnel: <uuid>
credentials-file: /data/data/com.termux/files/home/pan-opencode/credentials.json
protocol: auto
ingress:
  - hostname: panopencode.example.com
    service: http://127.0.0.1:8787
  - service: http_status:404
```

Jalankan:

```sh
chmod +x cloudflared
termux-wake-lock
./termux-start.sh cloudflared.yml
```

PanRouter-Go memakai `https://panopencode.example.com/v1` dengan API key dari
`api-key.txt`. Dashboard ada di URL yang sama.

### Rotasi IP dengan mode pesawat

`android-rotate.sh` mencoba Shizuku (`rish`), lalu root (`su`), lalu berhenti
dengan pesan. Script mematikan data seluler 2 detik, lebih ringan daripada
airplane mode. Kalau tidak tersedia, fallback-nya airplane mode.

Supaya IP benar-benar berubah:

1. Matikan Wi-Fi. Kalau Wi-Fi tetap hidup, IP publik kembali ke router yang sama.
2. Pakai data seluler.
3. Biarkan `termux-start.sh` jalan dengan `-rotate-cmd ./android-rotate.sh`.
4. Saat OpenCode membalas `429 FreeUsageLimitError`, script men-toggle data
   seluler. Tunggu koneksi kembali, lalu request diulang oleh gateway.
5. Kalau IP tetap sama, seluler memakai CGNAT. Ulangi toggle atau pindah mode
   ke Tor/custom proxy.

Tanpa Shizuku/root, jalankan manual dari Termux lain atau ADB dari PC:

```sh
rish -c 'svc data disable; sleep 2; svc data enable'
# atau dari PC:
adb shell svc data disable; sleep 2; adb shell svc data enable
```

### Shizuku

Shizuku memberi izin ADB tanpa root:

1. Install Shizuku, start lewat wireless debugging atau root.
2. Export `rish` dan `rish_shizuku.dex` dari Shizuku ke Download.
3. Di Termux: `cp /sdcard/Download/rish* ~/pan-opencode/`, `chmod +x rish`, `chmod 400 rish_shizuku.dex`.
4. Set `export RISH_APPLICATION_ID=com.termux`, tes `rish -c 'id'` harus UID 2000.
5. `android-rotate.sh` otomatis memakai `rish` kalau ada.

Shizuku berhenti setelah reboot. Start ulang tiap boot. Kecualikan Termux dan
Shizuku dari battery optimization.

### Tanpa tunnel

```sh
./pan-opencode-linux-arm64 -listen 127.0.0.1:8787 -rotate-cmd ./android-rotate.sh
```

Buka `http://127.0.0.1:8787/` di browser HP.

Yang berubah di Android:

- `warp-cli` tidak ada. Pakai Tor (`pkg install tor`, jalankan, set mode Tor
  SOCKS5 `127.0.0.1:9050`) atau proxy HTTP/SOCKS lain.
- `cloudflared` arm64 bisa diunduh dan dipakai dengan `-cloudflared` atau
  named tunnel `-tunnel-config`. `protocol: auto` memakai QUIC; ganti ke
  `protocol: http2` kalau operator memblokir UDP 7844. Kalau error sertifikat,
  set `SSL_CERT_FILE="$PREFIX/etc/tls/cert.pem"`.
- Airplane mode tidak bisa diubah aplikasi biasa. Dengan root, pakai
  `android-rotate.sh` lewat `-rotate-cmd "./android-rotate.sh"`. Tanpa root,
  pakai ADB dari PC atau toggle manual.
- Login OpenCode CLI biasanya tidak ada; isi API key langsung di sidebar
  OpenCode atau pakai key `public` untuk free tier.

## Env vars

| Env | Default | Purpose |
|---|---|---|
| `PANOPENCODE_LISTEN` | `127.0.0.1:8787` | listen address |
| `PANOPENCODE_PROXY` | `auto` | upstream HTTP proxy; `auto` uses `http://127.0.0.1:41987` when listening, `direct` disables |
| `PANOPENCODE_UPSTREAM` | `https://opencode.ai` | upstream origin |
| `OPENCODE_API_KEY` | `public` | upstream OpenCode key |
| `PANOPENCODE_API_KEY` | generated file | incoming API key |
| `PANOPENCODE_ROTATE_CMD` | empty | shell command run on free-limit |
| `PANOPENCODE_PROXY_POOL` | empty | whitespace/newline-separated exit proxies; enables pool mode, rotates on 429 |
| `CLOUDFLARE_TUNNEL_TOKEN` | empty | named tunnel token |
| `CLOUDFLARED` | `C:\cloudflared\cloudflared.exe` | cloudflared binary |
| `WARP_CLI` | auto | warp-cli binary |
