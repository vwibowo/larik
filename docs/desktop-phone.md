# Larik on your phone

Larik Desktop can serve a phone app (a PWA) that lists your sessions on every
connected machine, shows what needs you, and opens any session as a real
terminal (wterm on the Ghostty core) that you can read and type into.

## Pair a phone

1. In Larik Desktop, choose **Pair a Phone…** in the menu bar icon or the
   command palette (⇧⌘P), or run `larik desktop phone pair`.
2. **A phone's first time:** choose **First Time on This Phone?** and scan
   that QR code. It opens a setup page that installs Larik's certificate (see
   [HTTPS](#https)); then go **Back to Pairing**.
3. Scan the pairing QR code with the phone's camera, on the same network: it
   opens Larik and pairs at once, with nothing to type. The window then says
   the phone paired.
4. Can't scan? Open the `https://` address under the code and type the
   8-character code.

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

## Notifications

A paired phone can get a notification when an agent waits on you (asks
permission or a question), even with the app closed; and, if you choose,
when one finishes or fails. Tapping it opens that session.

Turn them on in the app's **Machines** tab (or from the prompt on **Needs
you**). On iPhone and iPad this needs iOS 16.4 or later, and Larik added to
the Home Screen (Share › Add to Home Screen) and opened from there: Safari
shows web notifications only to such apps. **Send a Test** checks that they
arrive.

Desktop sends a notification where it would show its own, by its own rule:
not when you are at the computer typing in the pane you look at, but even
when its window has focus, since you may have walked away. A session's
newer notification replaces its older one.

They travel through the phone's push service (Apple's, Google's, Mozilla's
or Microsoft's), so Desktop needs the internet for them. Each is encrypted
for the phone alone (RFC 8291), so the service carries only ciphertext, and
signed with Desktop's key (`phone-push-key.pem`, RFC 8292). Desktop sends
only to those services' addresses. `larik desktop phone list` shows which
phones have notifications on; unpairing a phone ends them.

## HTTPS

The server speaks HTTPS, with a certificate from Larik's own certificate
authority (CA), which Desktop makes the first time it starts the server and
keeps in its data folder (`phone-ca.pem`, and `phone-ca-key.pem`, readable
only by you). A phone installs that CA once, from the setup page:

- **iPhone and iPad:** download it and choose Allow; in Settings, tap
  Profile Downloaded and Install; then in Settings › General › About ›
  Certificate Trust Settings, turn on *Larik Desktop on …*.
- **Android:** download it, then in Settings search for *CA certificate*
  and install `larik-ca.crt`.

The setup page checks whether the phone trusts the certificate yet, and
checks again when you come back from Settings. Compare the SHA-256
fingerprint the phone's settings show with the one Desktop's window shows.

The CA carries name constraints: it can vouch only for private addresses
(10/8, 172.16/12, 192.168/16, 100.64/10, loopback, link-local and their IPv6
kin) and `.local` names. Even someone with its key could not use it to pose
as a site on the internet. The server's own certificate names this
computer's current addresses and is made again when they change.

On the same port, plain HTTP serves only the setup page and the
certificate, refuses the API, and sends everything else to HTTPS. The
pairing secret is only ever in an `https://` address.

Requests that change something must carry `X-Larik: 1` and come from the
same origin; the token is an `HttpOnly`, `SameSite=Strict`, `Secure` cookie.

## Settings for development

| Variable | Effect |
| --- | --- |
| `LARIK_PHONE_ADDR` | Where the server listens; default `:7787`. |
| `LARIK_PHONE_WEB` | Serve the app (and setup page) from this folder instead of the built-in copy, to work on `web/mobile` without rebuilding. |

Serving `web/mobile` with any static server (for example
`python3 -m http.server` in that folder) shows the app with sample data,
since no phone server answers there.
