# Plan: upgrade MyGo to v1.0.0-beta.15

Status: implemented, 2026-12-25 (see [Outcome](#outcome)). Decided: HTTP CONNECT bridge for remote
browsing. Out of scope: the updater plugin and translations beyond English.

## Where we are

- `go.mod` requires `github.com/egoist/mygo v0.11.1` and replaces it with `./third_party/mygo`.
- The vendored copy is pristine v0.11.1 with one patch: `Session.SetSOCKSProxy` (`session.go`,
  `internal/darwin/session.go`), used by `internal/desktop/browser.go:105` to send Browser panes of a
  remote machine through the rex SSH tunnel's SOCKS5 port.
- Commit `ae425571` decided *not* to adopt the 1.0 betas because they rewrite `ui`. This plan reverses
  that decision.
- Larik uses `mygo` (windows, menus, tray, dialogs, sessions, web views, notifications, secrets),
  `mygo/ui` (92 files), `mygo/ui/editor` (13), `mygo/ui/markdown` (2) and `mygo/plugins/terminal` (9).
  There is no `mygo.json`; Larik is built with plain `go build`, and `install.go` copies
  `libghostty-vt` into the app itself.

## What changes in 1.0

Measured against Larik with a scratch modfile and `mygo migrate-ui` (dry run):

| Area | Size |
|---|---|
| UI engine: immediate mode → retained, signal-based. `func(c *ui.Context)` views run **once**; state lives in `ui.NewSignal`; `if`/`for` become `ui.Show`/`ui.For`/`ui.Dynamic`; fluent style methods become `.Style(s.…)` from `mygo/style` | 186 `c *ui.Context` params, 571 `ui.X(c, …)` calls, 64 files to rewrite |
| `migrate-ui` TODOs left for a human | 974 total: ~400 style values that change (need a `func`/signal or `s.Dynamic`), 110 state-driven `if`s and 10 loops, 55 `Changed()`, 37 `TextInput(&x)`, 30 `Hovered()`, 29 `Clicked()`, 29 handlers writing view state, 23+16 `Switch`, 19 `Select`, 17 `Focus()`, 9+5 `Invalidate`, 7 `c.Services`, 3 `TreeItem`, 3 `Modal` |
| `ui/editor` | Completion/hover/find/go-to-line hooks lose `c`; panels style through `Style`; set a `State` field then call `Refresh()` |
| `plugins/terminal` | `Options.OnKey` now sees keys **before** window shortcuts, but on macOS Command keys still go to the app first. The Command+Left/Right → Control+A/E mapping must be re-checked |
| Sessions | Upstream now has `NewSessionWithOptions(SessionOptions{Proxy: &SessionProxyConfig{HTTPProxy: …}})`: **HTTP CONNECT only**, numeric IP, fixed when the session is created (reopening a name with other options fails), macOS still bypasses loopback |
| Top-level `mygo` API | Little breakage expected (menus, dialogs, windows); confirm once `ui` compiles |

Reference docs ship inside the module: `$(go env GOMODCACHE)/github.com/egoist/mygo@v1.0.0-beta.15/docs/`,
especially `ui/migration.md` (including its "Silent changes" section), `rfc/porting.md`, `i18n.md`,
`documents.md`, `native.md` (WatchFiles), `plugins/*.md`.

## Phases

The `ui` port has to land all at once: `internal/desktop` won't compile partway through. Do it in a
local worktree and land it on `main` when `go build`, `go vet`, `mygo vet` and `go test ./...` all pass.
Phases 4–7 are separate, smaller commits after that.

### Phase 1: dependency and fork removal

1. `go get github.com/egoist/mygo@v1.0.0-beta.15`; delete the `replace` line and `third_party/mygo/`.
2. Add the CLI as a tool: `go get -tool github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.15` (gives
   `go tool mygo migrate-ui|vet|generate`, no global install).
3. **Remote browser proxy without the fork** (decided 2026-12-24: HTTP CONNECT bridge). Have rex
   expose a small local **HTTP CONNECT** proxy that forwards into the existing SOCKS5 tunnel. Give
   each machine a port that stays the same across reconnects: upstream fixes the proxy when the
   session is created, and reopening a name with other options fails. Make the session with
   `mygo.NewSessionWithOptions(SessionOptions{Name: remoteBrowserSessionName(target), Proxy:
   &mygo.SessionProxyConfig{HTTPProxy: "http://127.0.0.1:<port>"}})`. Keep the proxy-alias handling
   from `5d140335`, because macOS still bypasses loopback. Plain `http://` requests come to the
   bridge in absolute-URI form on Linux and Windows, so the bridge handles both CONNECT and
   forwarding. Bind it to 127.0.0.1 only.
4. Re-check `internal/desktop/press_and_hold_darwin.go` and the rex OSC scanning against the new
   terminal plugin.

### Phase 2: mechanical rewrite

1. `go tool mygo migrate-ui -write internal` and commit the result in the worktree as its own step.
   That keeps the hand edits reviewable.
2. Fix `internal/desktop/pane/editor.go` against the new `ui/editor` hook signatures.

### Phase 3: hand port, by area (largest work)

Work through the TODOs in this order, so shared pieces settle first:

1. **Theme and shared style**: `style.go`, `themes.go`. Move the theme colors to `s.Palette` tokens
   or `s.LightDark`, and replace per-frame colors with `s.Of(...)` bundles and `s.Hover`/`s.Pressed`/
   `s.Focused` states (this removes most of the 30 `Hovered()` and 6 `Pressed()`). Watch the silent
   changes: `style.Color{}` literals draw nothing, and `.Mix` on palette tokens blends with black.
2. **App state → signals**: `state.go` (1.4k lines) is where the view reads plain fields. Turn
   what views show into `*ui.Signal`s/memos (workspaces, tabs, panes, focus, sidebar selection,
   attention/inbox, dialogs open). Replace `win.Invalidate`/`c.Services` from goroutines with
   `c := ui.Current()` + `c.Post` (control server, rex sessions, team dispatch, phone server).
3. **Shell**: `view.go`, `tabs.go`, `sidebar*.go`, `workspaces.go`, `empty_pane.go`, `transition.go`
   (`ui.Transition` now animates fewer properties by default), `undo_close.go`.
4. **Panes**: terminal plugin wrapper → browser (`browser.go`, web views) → Files (`files_*.go`,
   `plugins/files`) → Database (`database_pane.go`, `plugins/database/results.go`, `completion.go`)
   → Tasks/Team (`team_pane.go`, `team_settings.go`, `team_mention.go`).
5. **Secondary windows**: `settings_window.go`, `cheatsheet.go` (DialogBase/TextInputBase take
   signals), `phone_window.go`, `tray.go`, menus in `commands.go`/`shortcuts.go` (`c.Shortcut` →
   `ui.Shortcut`/`.OnShortcut`).
6. **Tests**: the immediate-mode tests in `internal/desktop/*_test.go` move to `ui.Tester`. Call
   `ui.TakeTurn(t)` in parallel tests, and note the Tester clock now starts at a fixed time.
7. `go tool mygo vet ./...` until clean: reads outside bindings, writes outside handlers, unstable
   `For` keys, Draw reading signals.

### Phase 4: adopt 1.0 widgets in place of hand-rolled ones

Swap where the built-in widget covers today's behavior, one commit per widget:

- Files sidebar: `ui.TreeItem` is gone; use `ui.Tree(roots, key, children, row)` with `.Expanded(set)`.
- Database results: `ui.GridView`/`ui.Table` (virtualized) for `plugins/database/results.go`.
- Cheatsheet / command list: `ui/command` palette (`command.NewState()`) if it fits the cheatsheet UX.
- Files "discard changes": `ui` diff viewer to show what will be discarded.
- Find in Files/Database editor: `ui` find bar; toasts via `c.AddToast` for transient errors.
- Spinners: `plugins/loading` indicators (no `mygo.Use` needed).

### Phase 5: languages (i18n)

1. Add `mygo.json` with `{"i18n": {"dir": "internal/desktop/locales", "source": "en"}}`. It stays
   inside `internal/desktop`, so `TestDesktopStaysOutOfTheAgent` still holds.
2. Extract Desktop's user-facing strings (menus, dialogs, settings, empty states, errors shown in
   panes) into `locales/en.json` (ARB + ICU plurals, e.g. tab/pane counts). Run `go tool mygo
   generate` and commit `catalog_gen.go`. Add a test or CI step that fails when the generated file is
   stale, because `go build` doesn't regenerate it.
3. Use the function form in views (`ui.Text(locales.Title)`) so text follows a language change
   without remaking the view.
4. Import MyGo's own string packs (`_ "github.com/egoist/mygo/locales/ja"`, `zh-Hans`, `zh-Hant`).
   Add a Settings → Language picker backed by `App.Languages()`/`App.SetLocale` ("" = system).
5. Use `mygo/i18n` (`FormatRelativeTime`, `FormatNumber`, `FormatList`) for times in the sidebar
   feed, inbox and database row counts.
6. Lay out with pseudo-locales `en-XA` (long text) and `ar-XB` (RTL): `go tool mygo dev -lang en-XA`
   is not available with `go build`, so expose it via an env var that calls `App.SetLocale`.
7. **Out of scope** (decided 2026-12-24): translating Larik's own catalog. Larik ships with `en`
   only, and the Language picker lists only what `App.Languages()` returns. Decide later who
   maintains translations.

### Phase 6: documents and files

- **Live Files pane**: use `mygo.WatchFiles` (native UI uses it directly, not the watch plugin) to
  refresh the tree and to flip the editor's `Disk` state on outside changes. Today that is only
  detected by `os.Stat` at save time (`plugins/files/edit.go:112`).
- **Recent files**: call `App.AddRecentDocument` when a file is opened or saved in the Files pane, so
  it shows in the Dock menu and File > Open Recent.
- **"Open in New Window"**: a Files-pane action that opens text/markdown in a document window built
  with `mygo.NewDocuments` (`Types` md/txt/json/…, `Read`/`Write` as text, autosave in place,
  recovery under `PathUserData/Recovery`, conflict handling, File-menu roles). The pane editor stays
  as it is; `NewDocuments` is one window per file and doesn't fit inside panes.
- Register `App.OnOpenFile` so files dropped on the Dock icon or opened from Finder go to that
  document window.

### Phase 7: official plugins

| Plugin | Decision |
|---|---|
| terminal | Already used; port to the 1.0 API (phase 3). |
| automation | **Adopt** behind an `e2e` build tag for `internal/desktop/integration` (drive the built app, PNG captures, wait-for-settle). Keep `larik desktop control` as the agent-facing interface (AGENTS.md invariant). |
| loading | Adopt (phase 4). |
| sfsymbols | Adopt on macOS for toolbar/sidebar icons, keeping today's SVGs as `.Fallback` for Linux. |
| updater | **Out of scope** (decided 2026-12-24). Larik has no auto-update today; adopting it needs signed update feeds (`docs/updates.md`) and `mygo build`-style packaging. |
| glass | Optional: macOS 26 sidebar material in place of `VibrancySidebar`; cosmetic, low priority. |
| watch | Not needed: native code calls `mygo.WatchFiles` directly. |
| sqlite | Keep `modernc.org/sqlite`: pure Go, works with plain `go build`; the plugin adds a native library to ship. |
| fetch, websocket, preferences | For pages; Larik's UI is native, so skip. |
| permissionflow, screencapture, audiocapture, render, game, lottie, camera | No current use case. |

### Phase 8: finish

- `gofmt`, `go vet ./...`, `go tool mygo vet ./...`, `go test ./...`, `scripts/test-diagnostics.py`.
- Manual pass in an isolated instance (`LARIK_DESKTOP_DIR=…`, `LARIK_DESKTOP_CONTROL` unset), on
  macOS and Linux (GTK 4.14+/WebKitGTK 6.0): terminal keys (Cmd+arrows, press-and-hold, IME), browser
  over a remote machine, Files edit/discard, Database results, settings, phone window, tray.
- Update README.md / `docs/` (language setting, Open in New Window, recent files), AGENTS.md (drop
  the "betas not adopted" note if one exists), and regenerate `THIRD_PARTY_NOTICES.txt`.
- `graphify update .`

## Risks

- **It's a beta.** The 1.0 API may still move before GA, and every later beta could break things
  again. Pin the exact tag and read release notes before each bump.
- **Silent changes** (see `docs/ui/migration.md`) compile but behave differently: `Focus()` once,
  `Tab()`/`Segment()` without index, `style.Color{}` literals, palette `.Mix`, views reading
  `c.Theme()` once. Each one needs an explicit check.
- **Remote browser proxy** rework (phase 1.3) is the one place where upstream does less than the
  fork does.
- **Size**: ~35k lines in `internal/desktop`. Phases 1–3 are the bulk of the work, and nothing ships
  until they're done.

## Outcome

Implemented on 2026-12-25. `go vet`, `go tool mygo vet`, `go tool mygo i18n check -generated`
and `go test ./...` pass. An isolated `-tags e2e` instance was driven over the automation socket
through every pane kind, Settings, Undo Close, Open Recent and the Files watch. That run found one
crash the unit tests had missed: switching database connections dropped the results' reactive
selection (fixed, with a test).

| Phase | Result |
|---|---|
| 1 | MyGo v1.0.0-beta.15; fork removed; remote Browser panes go through a loopback HTTP proxy front (`rex/proxy_front.go`) in front of the SSH SOCKS forward. |
| 2–3 | The whole of `internal/desktop` runs on the retained, signal-based UI; tests use `ui.Tester`. `pane.Rev` plus `a.bump()` connect Desktop's plain state to signals; `pane.Field` writes edits before `OnChange`. |
| 4 | Adopted: `ui.Tree` (Files, Database objects), `ui.Table` (results), editor find bar, the diff viewer (Files **Show changes**), toasts (Undo Close), the loading plugin's indicators. **Not adopted:** `ui/command` for the palette. Its rows have no icons or section headings, its shortcut column takes key bindings rather than labels such as "Tab 2", and it has no mode for activity. Keeping Larik's palette avoids losing those. |
| 5 | `mygo.json` and `internal/desktop/locales` (ARB, ICU plurals, CLDR numbers) with a first set of messages; CI and `TestGeneratedCatalogIsCurrent` keep `catalog_gen.go` current; `MYGO_LOCALE=en-XA`/`ar-XB` for layout checks. **Not done:** moving every remaining literal (incremental, see `docs/README.md`), the Language picker and MyGo's ja/zh string packs. With one catalog language, `App.Languages()` lists only English, so the picker would offer a single choice, and the packs would translate MyGo's controls while Larik stays English. Both should come with the first translation. |
| 6 | Files watches its preview and tree with `mygo.WatchFiles` (polling only as a fallback); edited and saved files become recent documents (Shell › Open Recent, the Dock); `OnOpenFile` shows files in a Files pane. **Not adopted:** `NewDocuments` "Open in New Window". It brings a document-window model with its own File-menu roles beside Larik's single window, for little gain over editing in the pane. |
| 7 | Adopted: loading, sfsymbols (pane header and Task Board buttons on macOS, SVG fallback), automation behind `-tags e2e`. Skipped as planned: updater, glass, watch, sqlite and the page-only plugins. |
| 8 | Docs (README, `docs/desktop.md`, `docs/README.md`), notices (now also packages' own NOTICE files), graphify. |

Later the same day Larik moved to beta.16, which needed no code changes; its tests, `mygo vet` and a
run of an isolated instance passed.

Follow-ups: move the remaining user-facing strings into the catalog; MyGo logs one DynamicOn in the
Files pane re-made on an identity-equal key, worth tracing; re-check the API on each later beta.

