# Larik internals

These docs are for contributors. For usage (flags, commands, config keys), see the [top-level README](../README.md).

One binary, `larik`, holds two programs that share almost no code:

- **The agent** (`larik`, `larik -p`, `larik config` …): a Go port of [microsoft/FreeHand](https://github.com/microsoft/FreeHand).
  One `bash` tool, a ~100-word runtime prompt, a transcript the model may edit, and a meter after every turn.
- **Larik Desktop** (`larik desktop …`): a window of tiled terminal, browser, Files and Database panes, built with
  [MyGo](https://mygo.run/docs) 1.0 on a session server modeled on Superlogical's Rex.

They talk only through terminal protocols and the `larik desktop control` CLI: the agent reports its state with
OSC 7501 and how to resume it with OSC 7577, and it drives Desktop's panes through `larik desktop control`, which its
built-in `larik-desktop` skill describes. `internal/desktop` must not import agent packages;
`TestDesktopStaysOutOfTheAgent` enforces that.

## Package map

```
cmd/larik              entry point: the agent's flags and subcommands; `desktop` hands off to internal/desktop
internal/larikdir      ~/.config/larik and ~/.local/share/larik, shared by both

agent
internal/agent         the loop: send the transcript, run the bash calls, append results and the meter line
internal/provider      model APIs adapted to the loop (OpenAI, Anthropic, agy over ACP, Claude Code CLI)
internal/catalog       provider/model → endpoint, API type, prices, context window (catwalk, offline)
internal/setup         config + catalog + credentials → a ready provider
internal/config        config.json over built-in defaults; Home is ~/.config/larik or $LARIK_HOME
internal/configui      the settings editor behind /config and `larik config`
internal/auth          credentials (0600) and Sign in with ChatGPT
internal/session       one conversation: transcript.json, meta.json, outputs/
internal/compaction    summarizing old context
internal/snapshots     per-turn undo
internal/subagents     bounded read-only workers
internal/sandbox       opt-in Seatbelt confinement and environment filtering for the model's commands
internal/agentsmd      AGENTS.md discovery and folder trust
internal/skills        SKILL.md discovery, including the built-in larik-desktop skill
internal/mcp           MCP client for `larik mcp`
internal/acp           Agent Client Protocol client
internal/claudecli     Claude Code CLI over stream-json
internal/attach        images a message refers to
internal/termproto     OSC 7501 status and OSC 7577 resume reports
internal/telemetry     local timing spans
internal/trace         session trace writer and reader (trace.jsonl)
internal/traceweb      the larik trace web server
internal/theme, tui    the Bubble Tea interface

desktop
internal/desktop       the app: tabs, panes, sidebar, settings, Task Board, control CLI
internal/desktop/rex   the session server: ptys, OSC 7501/7577 records, remote machines
internal/desktop/team  Workspaces: roles, agents, task dispatch
internal/desktop/skill the larik-desktop skill text
internal/desktop/locales the catalog of Desktop's messages (en.json) and its generated functions
internal/desktop/plugins, pane, integration
internal/status        OSC 7501 states Desktop reads
web/mobile             the phone UI
web/trace              the trace inspector UI
```

## Desktop's messages

Desktop's user-facing text is moving into `internal/desktop/locales/en.json`, an ARB catalog of ICU messages
(plurals, numbers) that `go tool mygo generate` turns into typed functions in `catalog_gen.go`. Add a message there,
with a description for translators, rather than a literal in the view; pass the function itself where an element
takes one (`ui.Text(locales.FilesEditing)`), so the text follows a change of language. `go build` does not regenerate
the functions: run `go tool mygo generate` after editing the catalog and commit both files. CI runs
`go tool mygo i18n check -generated`, and `TestGeneratedCatalogIsCurrent` fails when a key has no function. Format
numbers with `locales.Number` and `locales.Compact`.

Desktop ships English only. To check layouts for longer or right-to-left text, run it with a pseudo-locale:
`MYGO_LOCALE=en-XA larik desktop` accents and lengthens every catalog message (text that stays plain is not in the
catalog yet), and `MYGO_LOCALE=ar-XB` lays the window out right to left.

## Docs

| Doc | Read it to learn |
|---|---|
| [Desktop app](desktop.md) | Pane types, commands, restart and resume, other machines, the Task Board |
| [Desktop control for agents](desktop-control.md) | The shared JSON CLI and how other agent harnesses build adapters |
| [Desktop phone](desktop-phone.md) | Pairing a phone and what it can do |
| [Desktop performance](desktop-performance.md) | Sidebar and Changes pane benchmarks and idle limits |
| [Desktop plugins plan](desktop-plugins-plan.md) | The pane plugin design |
| [plans/](plans/) | Design notes for agent features, including [the merge of larik-rook](plans/merge-into-larik-hardness.md) |
| [testing/](testing/) | Results of the agent's end-to-end and smoke tests |
