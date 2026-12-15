# Desktop plugin panes: implementation plan

Status: proposal, nothing built yet. Written 2026-12-15.

## Goal

Let people (and the agent, through a skill) add their own pane kinds to Larik
Desktop without recompiling it. A plugin shows up as a button in the empty-pane
chooser, opens in a pane, is saved and restored with the workspace, and can be
driven through `larik desktop control` like the built-in panes.

The motivating example is a **system monitor**: it needs CPU, memory and process
data that a web page cannot read, so a plugin may bring a small local server
written for Bun or Node. That server lives and dies with its pane.

## What exists today

| Piece | Where | Note |
| --- | --- | --- |
| Pane catalog | `internal/desktop/pane/registry.go` | `pane.Plugin{Kind, Name, Detail, Glyph, Shortcut, Default, Key, Actions, ControlLane, Settings}`. Built from `NewRegistry(...)` in `plugins.go`, validated at startup (panics on a bad catalog). |
| Host bindings | `internal/desktop/plugins.go` | `desktopPluginBinding{open, restore, render, keys}` per kind. `mustPaneBindings` panics if a registered kind has no binding. |
| Chooser | `internal/desktop/empty_pane.go` | Loops `panePlugins.All()`, so any registered kind gets a button, a row and a shortcut hint. The browser row is hidden when `prefs.browserOn()` is false. |
| Persistence | `state.go` `savedNode{Kind, Data json.RawMessage}` | `Data` is per-plugin opaque JSON. Restore calls `binding.restore`. Unknown kinds are kept (`unavailableKind/Data`). |
| Instance lifecycle | `pane.Instance{Kind, Save, Close}` | `Close` is the hook that must stop a plugin's server. |
| Webview | `browser.go`, `a.win.NewWebView(mygo.WebViewOptions{...})` | `Page: mygo.PageOptions{Untrusted: true}` is used for web content. |
| Control CLI | `control*.go`, `docs/desktop-control.md`, `ControlHelp()` | Actions come from `plugin.Actions`; requests are `controlRequest`. Agents get a revocable token (`control_access.go`). |
| Agent skill | `internal/skills/builtin/larik-desktop/SKILL.md` | Built-in skill describing the control commands. |

## Findings that shape the design

1. **Untrusted webview pages cannot call Go.** MyGo rejects Go method calls from
   a page created with `PageOptions.Untrusted` (`ipc.go`: "this page is
   untrusted ... and may not call Go methods") and caps posted messages at 4 KiB.
   Plugin pages are third-party or LLM-written code, so they must stay
   untrusted. **The plugin bridge therefore cannot be a MyGo IPC binding. It is
   HTTP on loopback.**
2. The registry is immutable after construction (`All()` returns copies) and the
   binding map is a package-level `var`. Dynamic plugins need a registry that can
   be built from built-ins plus discovered plugins, then frozen for the
   lifetime of the process (reload = restart of discovery, see Phase 3).
3. `mustPaneBindings` panics on a missing binding. Plugin kinds share **one**
   generic binding, so it must be keyed by kind prefix, not by exact kind.

## Design

### Plugin folder

```
~/.larik/desktop/plugins/<id>/        (user)
<project>/.larik/desktop/plugins/<id>/ (project; phase 5, off by default)
  plugin.json
  index.html  app.js  style.css       (static UI)
  server.ts                           (optional, runtime = bun | node)
```

```json
{
  "id": "system-monitor",
  "name": "System Monitor",
  "detail": "CPU, memory, disks and top processes",
  "icon": "activity",
  "shortcut": "⌘M",
  "runtime": "bun",
  "start": "server.ts",
  "permissions": ["terminal.read"],
  "version": 1
}
```

- `id`: `^[a-z][a-z0-9-]{0,39}$`; pane kind is `plugin:<id>` so it can never
  collide with a built-in kind.
- `runtime`: `none` (default, static page), `bun`, or `node`.
- `start`: entry file relative to the folder; required unless `runtime` is
  `none`; must stay inside the folder (no `..`, no symlink escape).
- `icon`: a name from the existing `icon()` glyph set; unknown falls back to a
  generic plugin glyph.
- `shortcut`: optional; conflicts with a built-in or another plugin are
  dropped, not fatal.
- Unknown manifest fields are ignored; `version` gates future changes.

### How a plugin pane runs

**Static plugin (`runtime: none`).** The host runs one loopback HTTP file server
for all static plugins, serving `/p/<id>/<instance-token>/…` from the plugin
folder, read-only, with a fixed CSP (`default-src 'self'`, no remote scripts
unless `network` is granted). The pane loads that URL in an untrusted webview.

**Runtime plugin (`bun`/`node`).** On pane open the host:

1. Resolves the runtime on `PATH` (and common install dirs such as
   `~/.bun/bin`). If missing, the pane shows a clear message and a link, and
   nothing is spawned.
2. Picks a free port on `127.0.0.1` and a random token.
3. Starts `bun run <start>` (or `node <start>`) with cwd = plugin folder,
   a minimal environment plus `LARIK_PLUGIN_PORT`, `LARIK_PLUGIN_TOKEN`,
   `LARIK_PLUGIN_ID`, in its **own process group**, with **stdin kept open as a
   pipe** (the child exits on EOF, which covers a Larik crash on macOS where
   there is no parent-death signal).
4. Waits up to ~10 s for the port to accept connections, then loads
   `http://127.0.0.1:<port>/?token=<token>`. Failure shows the last lines of the
   captured stderr/stdout and a Restart button.
5. On `Close()`, app quit, or workspace close: close stdin, SIGTERM the group,
   SIGKILL after a short grace period. Windows uses a job object instead of a
   process group.

Each pane instance gets its own process and port.

### Bridge (what a plugin may do)

Because pages are untrusted, capabilities are reached over HTTP:

- **Runtime plugins** get capabilities server-side: the host exports
  `LARIK_DESKTOP_CONTROL` and a plugin-scoped agent token so `server.ts` can
  call the same control socket `larik desktop control` uses. Only the actions
  listed in `permissions` are honored; the host enforces this, not the plugin.
- **Static plugins** get `POST /api/<op>` on the host file server, gated by the
  instance token, `Host`/`Origin` checks and `permissions`.

Permission names (initial set, all deny-by-default): `terminal.read`,
`terminal.send`, `files.read`, `network`, `storage` (a per-plugin JSON store
under `~/.larik/desktop/plugin-data/<id>/`). Reading system stats needs no
permission for a runtime plugin because it is just code running as the user;
that is exactly why the **launch trust prompt** below matters.

### Trust

- First launch of a plugin with `runtime != none`, or with any permission:
  confirmation dialog showing the plugin name, folder, runtime, command, and the
  permission list. Stored as `{id, sha256 of manifest + entry files}` in
  `~/.larik/desktop/plugin-trust.json`. A changed hash asks again.
- Plugins written by the agent in the same session are not auto-trusted.
- Runtime plugins run with the user's full rights. Bun has no permission model;
  with Node >= 22 the host adds `--permission` with a read allowlist when the
  plugin declares none of `files.read`/`network`. This is best effort and is
  documented as such, not advertised as a sandbox.
- Loopback hardening for every plugin server the host starts: bind
  `127.0.0.1` only, require the token, reject unexpected `Host`/`Origin`.
  The plugin template and the skill include the same checks for plugin-owned
  servers.
- Project-level plugins are off by default and need an explicit per-project
  opt-in, for the same reason `.larik/settings.json` cannot set sensitive keys.

### Registry changes

- `pane.Plugin` gains `Source` (`builtin` | `user` | `project`), `Dir`,
  `Runtime`, `Permissions`. `NewRegistry` keeps validating kinds, defaults and
  actions; new rule: only built-ins may be `Default`.
- `plugins.go` builds `panePlugins` from `builtins + discover()`. A broken
  plugin is **skipped with a visible warning** in Settings, never a panic
  (built-in validation still panics, since that is a programming error).
- `paneBindings` lookup becomes `bindingFor(kind)`: exact match, else the
  generic binding when `strings.HasPrefix(kind, "plugin:")`.
- `ControlHelp()` / `ControlOpenKindKnown()` already read the registry, so
  `larik desktop control pane open plugin:system-monitor` works for free.
  Actions for plugin panes: `reload`, `restart`, `logs`, `snapshot`, `click`,
  `eval` (reusing the browser page-lane actions on the plugin webview).
- Saved layout: `savedNode{Kind: "plugin:<id>", Data: {…}}`. If the plugin was
  removed, the existing `unavailableKind/Data` path keeps the pane's data and
  shows "plugin not installed".

## Files to add or change

New package `internal/desktop/plugins/custom`:

- `manifest.go` – parse and validate `plugin.json` (id, paths, runtime, perms).
- `discover.go` – scan plugin dirs, return `[]Manifest` plus `[]Problem`.
- `trust.go` – hash and trust store.
- `runtime.go` – resolve `bun`/`node`, spawn, readiness wait, log ring buffer,
  group kill, stdin watchdog (build-tagged `runtime_unix.go` / `runtime_windows.go`).
- `server.go` – host loopback file server and `/api` for static plugins.
- `state.go` – `pane.Instance` implementation (`Kind() == "plugin:<id>"`,
  `Save`, `Close` stops the process).
- `*_test.go` for each.

Existing files:

- `internal/desktop/pane/registry.go` – new fields, "only built-ins default".
- `internal/desktop/plugins.go` – build registry from discovery, `bindingFor`.
- `internal/desktop/custom_pane.go` (new) – open/restore/render, trust dialog,
  missing-runtime and failure views, Restart button.
- `internal/desktop/empty_pane.go` – no change expected besides a "Plugins"
  divider if the list is long; confirm during Phase 1.
- `internal/desktop/control*.go` – plugin actions; `controlRequest` gains no
  new field if `Text`/`Path`/`Limit` suffice.
- `internal/desktop/state.go` – restore path for `plugin:` kinds.
- `internal/desktop/settings*` – "Plugins" page: list, enable/disable, remove,
  problems, trust status.
- `internal/skills/builtin/larik-desktop-plugins/SKILL.md` (new) and
  `docs/desktop-plugins.md` (new, user and author docs); update
  `docs/desktop-control.md`, `docs/desktop.md`, `docs/security.md`, README.

## Phases

**Phase 0: spike (about half a day, throwaway).** Confirm on macOS: (a) an
untrusted webview can load `http://127.0.0.1:<port>`; (b) process-group kill and
the stdin-EOF watchdog stop a `bun` server in both normal close and
`kill -9` of Larik; (c) `NewWebView` works from a pane that is created after
the empty chooser (same path as the browser). Decide Windows behavior before
Phase 2 ships (job object vs. documenting it as unsupported at first).

**Phase 1: static plugins.** Manifest, discovery, registry changes, generic
binding, host file server, chooser button, save/restore, `plugin list` and
`pane open plugin:<id>` in the control CLI. Ships with one static example.
Acceptance: dropping a folder in the plugins dir and restarting Desktop shows
a button; the pane survives a restart; a bad manifest shows a warning, not a
crash.

**Phase 2: runtime plugins (Bun/Node).** `runtime.go`, readiness, logs, trust
prompt, missing-runtime view, Restart. Ships with the **System Monitor** example
(`os.cpus/totalmem/loadavg`, `ps`/`top` for processes, a canvas chart, no
dependencies). Acceptance: closing the pane, quitting Desktop, and `kill -9`
of Desktop each leave no `bun` process behind; two monitor panes use two ports;
a failing server shows its log.

**Phase 3: bridge and agent workflow.** `/api` and control-socket access with
permissions; `larik desktop control plugin list|reload|new|remove`; the
`larik-desktop-plugins` skill (manifest reference, loopback hardening snippet,
the system monitor as a worked example). Acceptance: from a clean session the
agent can create a plugin from a one-line request, reload, open it, take a
snapshot, read the log, and fix an error it introduced.

**Phase 4: Settings page and polish.** Plugins page, enable/disable, trust
reset, problems list, icon set, docs, README and `docs/security.md` updates.

**Phase 5 (optional).** Project-level plugins with per-project opt-in; a
`plugin install <git-url>` flow that always shows the trust prompt.

## Tests

- Manifest: valid, every invalid field, path traversal, symlink escape, id
  collisions with built-ins, unknown fields ignored.
- Registry: plugin kinds never shadow built-ins; only built-ins default;
  bad plugin skipped; `ControlHelp` lists plugin kinds.
- Runtime (using a tiny fake runtime script, no real Bun needed in CI):
  readiness timeout, early exit shows the log, Close kills the group, stdin
  watchdog exits the child, port is loopback only, token required, bad
  `Host`/`Origin` rejected, runtime missing yields the message and spawns nothing.
- Trust: first run asks, changed file asks again, agent-created plugin is not
  auto-trusted.
- Permissions: each denied op returns an error; granted op works; control
  token scope cannot reach other panes' secrets (database profiles stay behind
  their own agent switch).
- Persistence: save/restore round trip, plugin removed while saved.
- A manual checklist in the PR for what unit tests cannot cover (real
  webview, real Bun, real `kill -9`), in line with how the TUI work was verified.

## Risks and open questions

- **Trust model is the main risk.** A runtime plugin is arbitrary code with the
  user's rights, and the agent will be writing them. The trust prompt and hash
  pinning are required, not optional. Decision needed: allow the agent to also
  *launch* a plugin it just created without a prompt if the user explicitly
  asked for it in that turn? Default proposal: no, always prompt once.
- **Bun and Node differences.** Bun is preferred (zero-install, auto-install of
  imports). Node needs `npm install` for dependencies; the skill should steer
  toward dependency-free plugins. Decision needed: support Node in Phase 2 or
  Bun only first? Proposal: both, since only the spawn arguments differ.
- **Linux/Windows webview limits** are the same as the browser pane (WebKitGTK,
  WebView2). Process-group handling on Windows needs a job object; may ship
  macOS and Linux first.
- **Network access default.** Proposal: off (CSP blocks remote origins) unless
  `network` is declared and approved.
- **Hot reload.** Phase 1 discovers at startup only; a `plugin reload` command
  (Phase 3) re-scans and rebuilds the registry for *new* panes. Panes already
  open keep their code until closed.
- **graphify and docs rules** apply as usual: run `graphify update .` after
  code changes; keep `docs/desktop-control.md` and `ControlHelp()` in step.
