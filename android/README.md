# Android relay

The phone tunnel used here:

- hostname: `opencode-phone.renunganbot.qzz.io`
- tunnel: `pan-opencode-phone`
- config: `cloudflared.example.yml`

Credentials are never committed. Export them from the machine that created the
tunnel and copy them to Termux as `credentials.json`.

Use `termux-start.sh` and `android-rotate.sh` from the repo, or take the phone
bundle from the project owner.
