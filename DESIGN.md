# pan-opencode design direction

Working direction written for the pan-opencode control panel. It is a local
operator tool for one person, not a marketing page.

- Product: control panel for the pan-opencode gateway (egress, WARP, Tor, API key, tunnel).
- Audience: single technical operator running PanRouter-Go.
- Mood: calm operations console. Dense enough to scan, no decoration that does not carry state.

## Dials

ENERGY 1 / RHYTHM 1 / MOTION 1

## Decisions

- Dark neutral base: the tool sits next to terminals and cloudflared logs, and the operator reads it for long stretches. Neutral greys keep status colors readable.
- Accent amber (#e0a43a): one signal color for primary actions and active navigation. Status uses green, amber and red only as semantic state, not decoration.
- System sans for labels and copy: fast, local, no webfont dependency. Monospace only for keys, URLs, IPs and raw command output so values align and are easy to copy.
- Sidebar with anchor sections: the page has seven real sections; the sidebar is the only navigation and every link targets an existing section.
- Flat panels with 1px borders and 6px radius: separation by structure, no floating shadows or glass.
- No icons: labels are already short, and generic icon sets add noise without meaning.
- Motion limited to focus and state feedback: nothing moves unless the operator triggered it.
