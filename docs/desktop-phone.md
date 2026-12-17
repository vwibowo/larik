# Larik on your phone

Larik Desktop can serve a phone app (a PWA) that lists your sessions on every
connected machine, shows what needs you, and opens any session as a real
terminal (wterm on the Ghostty core) that you can read and type into.

## Pair a phone

1. In Larik Desktop, choose **Pair a Phone…** in the menu bar icon or the
   command palette (⇧⌘P), or run `larik desktop phone pair`.
2. A window shows a QR code. Scan it with the phone's camera, on the same
   network: it opens Larik and pairs at once, with nothing to type. The window
   then says the phone paired.
3. Can't scan? Open the address under the code and type the 8-character code.

The QR code and the typed code pair one phone between them, once, for 10
minutes; 5 wrong tries end the pairing, and so does closing the window.
**New Code** starts a fresh one. The QR code's secret is in the part of the
address after `#`, which the browser never sends to a server; the app posts
it and then removes it from the address.

Both appear only on Desktop's screen, never in the command's output, so an
agent that runs the command cannot pair a phone by itself.

```sh
larik desktop phone list           # id, name, when paired, when last seen
larik desktop phone revoke <id>    # Desktop asks you to confirm
```

The server stays off until a phone is paired. Paired phones are kept in
`phones.json` in Desktop's data folder, as hashes of their tokens.

## What the phone sees

- **Sessions**: every terminal session on every connected machine, grouped by
  machine and tab, with what needs you first. Approve sends Enter (the
  highlighted answer of an agent's prompt) and Deny sends Esc.
- **A session**: the terminal at the size it has in Desktop. The phone never
  resizes it, so Desktop's layout stays as it is. Scroll sideways, or switch to
  fit-to-width to zoom out. A row of keys adds Esc, Tab, Ctrl-C and arrows.

## Security, for now

The server speaks **plain HTTP** on your local network: the phone's token and
your terminals' output can be read by anyone on the same network. Pair only on
networks you trust. Without trusted HTTPS the app also can't be installed to
the home screen or work offline. HTTPS (own certificate, or Tailscale) is
planned.

Requests that change something must carry `X-Larik: 1` and come from the
same origin; the token is an `HttpOnly`, `SameSite=Strict` cookie.

## Settings for development

| Variable | Effect |
| --- | --- |
| `LARIK_PHONE_ADDR` | Where the server listens; default `:7787`. |
| `LARIK_PHONE_WEB` | Serve the app from this folder instead of the built-in copy, to work on `web/mobile` without rebuilding. |

Serving `web/mobile` with any static server (for example
`python3 -m http.server` in that folder) shows the app with sample data,
since no phone server answers there.
