# Plan: replace the Larik agent in larik-hardness with larik-rook

Status: done on branch `rook-merge` (2026-12-22); the old agent is tagged `pre-rook-merge`. See "Outcome" at the end.

## Goal

`larik-hardness` keeps **Larik Desktop** (the app, `larik desktop …` CLI, its install path) and drops the old Larik
agent harness and its TUI. `larik-rook` (this repo) becomes the agent that ships in the same repo and binary.

## What the review found

### Desktop is loosely coupled to the old agent

`internal/desktop/...` (~32k LOC, plus `web/mobile` and `third_party/mygo`) imports only four non-desktop packages:

| Package | What Desktop uses | Plan |
|---|---|---|
| `internal/config` | `DataDir()`, `DesktopDatabasePath()` (and `config.Driver`/`HasPassword` are local vars in the DB pane, not the package) | Move the two funcs into a small `internal/desktop/paths` (or `internal/larikdirs`) package; delete the rest of `config` |
| `internal/session` | `session.Index` in `agent_restore.go` only, to reopen interrupted *larik TUI* sessions per pane | Delete that path. rook sends OSC 7577 resume reports, and `desktop/rex/resume.go` already handles 7577 for any program. Keep the `claude`/`codex` `knownResumes` table |
| `internal/status` | OSC 7501 states (`Blocked`, `Done`, `Permission`, …) | Keep; it has no larik imports. rook's `internal/termproto` speaks the same protocol |
| `web/mobile` | phone UI assets | Keep |

`session` is the only import that drags in the agent world (`llm`, `tools`, `hooks`, `lsp`, `permission`, `worktree`,
`web`, `audio`). Cutting `agent_restore.go`'s larik branch removes all of that from Desktop's closure.

Desktop's leaf helpers it keeps: `filelock`, `procgroup`, `pathpolicy`, `textutil` (no larik imports).

Reverse direction (things that import Desktop): only `cmd/larik/desktop.go`, `internal/tui/database.go` (`/db`), and an
architecture test in `internal/agent`. All three go away or move.

### Binary-name assumptions inside Desktop

Desktop assumes it lives in a binary called `larik`:

- `rex/remote.go`: runs `larik desktop remote-ensure` over ssh on remote machines (`LarikPath`).
- `rex` server / spawn / `team.go`: re-exec `os.Executable()` (so Desktop must be a subcommand of whatever binary ships).
- `team.go`: tells teammates to use `larik desktop control --agent team`.
- `install.go`: macOS bundle links `Contents/MacOS/larik`; Linux `larik.desktop` launcher.
- The `larik-desktop` skill in `~/.larik-rook/skills` already calls `larik desktop control --agent larik-rook`.

So the simplest merge keeps the binary named `larik`, with rook as its agent and `desktop` as a subcommand.

### Other things in larik-hardness that are agent-side (to delete or decide)

`internal/{agent,app,tui,llm,providers,tools,permission,sandbox,session,checkpoint,subagent,worktree,termgfx,mcp,lsp,
hooks,skills,web,headless,server,bench,trace,schedule,memory,telemetry,chatgpt,claudeagent,clipboard,audio,osc,release,
browser,config}`; `cmd/larik/{bench,mcp,serve,sessions,trace,web,schedule}.go`; `benchmarks/` (208 MB),
`dist/` (5.8 GB, build output), `action.yml` + `scripts/ci-*.sh` (GitHub review action runs `larik -p`),
`scripts/compare_agents*.py`, `regrade_*`, `verify_*`, `docs/` agent pages, `website/` (generated from README+docs).

### Incompatibilities to resolve

- **Windows**: Desktop builds for `windows/amd64` (`rex/pty_windows.go`, release script); rook does not
  (`syscall.Flock` in `internal/agentsmd`, and others — 29 errors). Decided: drop Windows (step 3b).
- **Module path**: hardness is `module larik` (Go 1.27.3); rook is `module larik-rook` (Go 1.27.1). Rook's imports
  get rewritten `larik-rook/internal/...` → `larik/internal/...`.
- **Name clashes** under `internal/`: both have `agent`, `config`, `mcp`, `sandbox`, `session`, `skills`, `telemetry`,
  `tui`. Since hardness's copies are deleted first, rook's land in their place with no clash.
- **Dependency versions**: bubbletea v2.3.0 → v2.4.1, lipgloss, x/ansi, x/term differ. `go mod tidy` takes the higher
  versions; Desktop's UI (it renders through mygo/its own `ui`, plus some charm packages) must be re-tested.
- **State dirs**: rook uses `~/.larik-rook` (`$LARIK_ROOK_HOME`); old larik used `~/.config/larik` and
  `~/.local/share/larik`; Desktop's DB file sits in `~/.config/larik`. Decided: everything goes to `~/.config/larik`
  (see "State layout" below); breaking changes are acceptable.

## State layout (decided)

rook's single home moves from `~/.larik-rook` to `~/.config/larik`, shared with Desktop.

- `config.Home()` → `$LARIK_HOME`, else `$XDG_CONFIG_HOME/larik`, else `~/.config/larik`. `LARIK_ROOK_HOME` is dropped
  (43 references to `LARIK_ROOK_HOME`/`.larik-rook` across code, docs and scripts get updated).
- Rook keeps its layout inside that home: `config.json`, `auth.json`, `trusted.json`, `history`, `host_id`,
  `sessions/`, `snapshots/`, `skills/`, plus the `.lock` files.
- Desktop's files sit alongside with no name clash: `desktop-databases.json` (+ lock) in `~/.config/larik`. Desktop's
  runtime data stays in `~/.local/share/larik/desktop` (and `browser-profile/`, `runtime/` …) so layouts, browser
  sign-ins and grants survive. Only its two path helpers move out of the old `config` package.
- **The one real collision is `~/.config/larik/config.json`.** It holds old-larik agent settings (`providers`,
  `roles`, `fallbacks`, `keybindings`, …) and rook's decoder rejects unknown fields (`DisallowUnknownFields` in
  `internal/config/save.go`), so rook would refuse to start. On first run, if `config.json` doesn't decode as rook's
  config but does parse as JSON with old-larik keys, rename it to `config.json.old-larik` and print a notice once.
  Rook then starts on defaults (`larik config`, `larik login`).
- `~/.config/larik/skills/` already exists from old larik. The `SKILL.md` format is the same (`name` + `description`
  header), so rook just loads what's there. Check for format drift during step 9.
- Old-larik leftovers that nothing reads any more: `~/.config/larik/{projects,themes,chatgpt-auth.json,schedules.json,
  status.sh,sidebar.sh}` and `~/.local/share/larik/{sessions,checkpoints,history,memory,worktrees,pastes,logs,
  catwalk.json}`. Leave them in place; README tells users they can delete them. A `larik desktop cleanup-classic`-style
  command could do this later.
- No automatic migration from `~/.larik-rook` (breaking is accepted). README gives the manual move:
  `mv ~/.larik-rook/{auth.json,config.json,trusted.json,sessions,snapshots,history} ~/.config/larik/` (after moving any
  old `config.json` aside), and merging `skills/` by hand. Session folders are keyed by project path, so they keep
  working.

## Steps

Each step ends with `go build ./... && go test ./...` green, and is its own commit.

1. **Branch in larik-hardness** (`rook-merge`). Tag the current head (`pre-rook-merge`) so the old agent stays
   recoverable.
2. **Cut Desktop loose from the agent** (still in the old tree, so tests prove nothing else broke):
   - Add `internal/desktop/dirs` (or similar) with `ConfigDir`, `DataDir`, `DesktopDatabasePath` copied from `config`,
     same paths. Point `cleanup.go`, `migration.go`, `agent_restore.go`, DB store at it.
   - Remove the larik-session branch of `agent_restore.go` (`resumableAgentSessions`) and its tests; rely on OSC 7577.
   - Move `/db` out of the TUI (it disappears with the TUI; `larik desktop open --database` stays).
   - Add a Go test asserting `go list -deps ./internal/desktop/...` has no `larik/internal/{agent,app,tui,session,llm,
     tools}` — replaces `internal/agent/architecture_test.go`.
3. **Delete the old agent and its features.** All of them go, with nothing kept:
   - `internal/{agent,app,tui,llm,providers,tools,permission,sandbox,session,checkpoint,subagent,worktree,termgfx,mcp,
     lsp,hooks,skills,web,headless,server,bench,trace,schedule,memory,telemetry,chatgpt,claudeagent,clipboard,audio,osc,
     release,browser,config}`.
   - `cmd/larik/{main,bench,bench_test,mcp,mcp_test,serve,serve_shutdown_test,sessions,trace,web,schedule,
     freehand_test}.go`.
   - Repo level: `action.yml`, `scripts/ci-install.sh`, `scripts/ci-review.sh`, `scripts/{compare_agents,
     analyze_agent_compare,extended_tasks,measure_agent_startup,regrade_*,retry_compare_cases}.py`,
     `scripts/{audit_dashboard,verify_dashboard,verify_game}.cjs`, `scripts/compare_agents_*.txt`, `benchmarks/`,
     `website/`, `RELEASE_NOTES.md` (start a new changelog), `dist/` (build output; also add it to `.gitignore`), and
     the agent pages in `docs/` (agent-loop, architecture, comparison, contributing-guide, core-*, dependency-audit,
     extensibility, opencode-*, providers, server-mode, state-and-persistence, tools-and-permissions, quickstart,
     security).
   - Keep: `cmd/larik/{desktop.go,desktop_control_test.go,detach_unix.go}`, `internal/{desktop,status,filelock,
     procgroup,pathpolicy,textutil}`, `web/mobile`, `third_party/mygo`, `docs/desktop*.md`, `LICENSE`,
     `scripts/{install.sh,get-larik.sh,package-release.sh,gen-notices.sh,gen-mermaid-notices.py}`,
     `THIRD_PARTY_NOTICES.txt` (regenerated in step 7).
   - Check `gen-notices.sh` and `package-release.sh` for references to `website/`, and drop those references.
3b. **Drop Windows** (separate commit, so it can be reverted alone):
   - Delete `cmd/larik/detach_windows.go`, `internal/desktop/rex/{pty,server,proc}_windows.go`,
     `internal/procgroup/procgroup_windows.go`, `internal/filelock/filelock_windows.go`,
     `internal/status/alive_windows.go`.
   - Change `//go:build !windows` / `unix` tags on their siblings to plain files, or keep `unix` so the build fails
     clearly on Windows.
   - Remove the `runtime.GOOS == "windows"` branches in `internal/desktop/{cleanup,control_run,host,view,state,
     commands}.go` and `plugins/browser/shortcuts.go`.
   - Remove `windows/amd64` from `package-release.sh`, the Windows hint in `get-larik.sh`, and the Windows line in
     the README.
4. **Import rook with its full history** (89 commits):
   - In larik-hardness: `git remote add rook ../larik-freehand && git fetch rook`.
   - In a branch of rook, `git mv` everything to its final place first: `internal/*` → `internal/*`,
     `cmd/larik-rook/*` → `cmd/larik/*`, `docs/plans` → `docs/plans`, `docs/testing` → `docs/testing`. Leave rook's
     `README.md`, `go.mod`, `go.sum` and `LICENSE` out, since they collide; their content is merged by hand.
   - `git merge --allow-unrelated-histories rook/<that branch>`. Resolve collisions: `go.mod` (keep `module larik`,
     go 1.27.3, union of requires), `README.md`, `LICENSE` (same?), `.gitignore`. `git log --follow` then works on
     moved files.
   - Delete rook's `bin/` (`larik-rook-race` is a build artifact) and its `graphify-out/` if it's tracked.
   - Rewrite imports `larik-rook/` → `larik/` (`gofmt -r` or sed across `*.go`); `go mod tidy`.
   - `git remote remove rook`.
5. **One entry point and state move**: rook's `main.go` dispatch gains `case "desktop": return runDesktop(args)`. Fold
   the desktop usage line into rook's usage text. Rename user-visible `larik-rook` strings to `larik` (usage, version,
   OSC 7577 resume argv `larik -r ID`, lock-file error "open in another larik", `--agent larik` in the skill). Move
   `config.Home()` to `~/.config/larik` and add the old-config set-aside, both per "State layout", with tests for
   `$LARIK_HOME`, `$XDG_CONFIG_HOME` and an old-larik `config.json`.
6. **Wire rook into Desktop**:
   - `programs.go`: a tile for the rook agent (the existing `larik` glyph fits).
   - `team/agents.go` + `integration.Agents()`: add `larik` as a role agent (`larik -p "$LARIK_TASK_PROMPT"` or
     TUI with `--prompt`), alongside claude/codex.
   - Verify a rook TUI in a Desktop terminal pane shows working/blocked/done (OSC 7501) and comes back after a Desktop
     restart (OSC 7577).
   - Ship the `larik-desktop` skill with the binary (embedded), not just in `~/.larik-rook/skills`.
7. **Build, install, release**: `scripts/install.sh`, `get-larik.sh`, `package-release.sh` still build `./cmd/larik`
   → `larik`; release targets are darwin/arm64, darwin/amd64, linux/amd64, linux/arm64 (the check against
   `website/site.json` goes away with the website); regenerate `THIRD_PARTY_NOTICES.txt` (rook adds glamour,
   ultraviolet, catwalk …). `larik desktop install` (bundle / .desktop launcher) unchanged.
8. **Docs**: new README = rook's README (renamed) + the kept Desktop sections (`larik desktop`, install, control,
   phone, database, browser). Keep `docs/desktop*.md`, `docs/desktop-control.md`; drop agent docs; rewrite AGENTS.md
   (layout, invariants from rook). README states the breaking changes: new state dir, old features removed (GitHub
   action, `schedule`, `bench`, `trace`, `web`, `serve`, `sessions --all`, `/db` in the TUI), and Windows dropped.
9. **Verify end to end** on macOS and Linux: fresh install via `scripts/install.sh`; `larik`, `larik -p`, `larik
   login`, `larik desktop`, `larik desktop install`, `larik desktop control … workspace list`, remote machine
   (`remote-ensure`), Task Board team run with a rook role, phone pairing, Desktop restart resume.
10. **Retire larik-freehand**: archive the repo / README pointer to larik-hardness.

## Decisions (all settled 2026-12-22)

1. Binary is `larik`; state lives in `~/.config/larik`; breaking changes are OK.
2. The old `config.json` is renamed to `config.json.old-larik`. Other old-larik leftovers stay in place, and the README
   says how to remove them. No automatic migration from `~/.larik-rook`.
3. Rook's 89 commits are merged in with history (unrelated-histories merge).
4. Windows is dropped; macOS and Linux only.
5. Every old non-TUI feature is removed: the GitHub review action, `schedule`, `bench`, `trace`, `web`, `serve`, the
   website, `benchmarks/` and the comparison scripts.

## Outcome

Done as planned, with these differences:

- `internal/status` shrank to the OSC 7501 `State`/`Kind` constants; its status files and tracker went with the old
  agent. Desktop's `resumedAgent` flag went with the larik-session restore it served.
- Desktop's folder helpers live in `internal/larikdir`, which rook's `config.Home()` uses too, rather than in a
  Desktop-only package.
- The larik-desktop skill text moved to `internal/desktop/skill`; rook lists it as a built-in skill, written to
  `~/.config/larik/builtin-skills/larik-desktop/SKILL.md`.
- `scripts/install.sh` had built from `scripts/` instead of the repository root; fixed.
- Gitignored local files (`dist/`, `benchmarks/`, `AGENTS.md`, comparison scripts, `docs/opencode-*.md`) were not
  deleted from disk.
- Not verified here: a live Desktop window (OSC 7501 tiles, OSC 7577 resume after a restart, a Task Board run with a
  larik role, phone pairing, remote machines), and Linux. Unit tests cover the protocols on both sides.
