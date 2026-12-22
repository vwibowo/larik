# More informative status bar

Status: essential scope implemented. P1/P2 enhancements remain deferred.

## Implementation result

- Added requested-effort/auth/model-override descriptors in `internal/provider/status.go` and resolved auth categories in
  setup. No credentials or raw request extras are passed to the UI.
- Added constructed shell-policy summaries in `internal/sandbox/status.go`, including independent environment mode and
  copied exception lists. Delegated tools and user shell commands are labeled outside the model-shell sandbox.
- Added a fixed single-row, terminal-cell-aware footer layout and read-only `/status` in `internal/tui/status.go`.
  It supports inspection during tasks, safe draft/scroll restoration, and approval-prompt precedence.
- Added persisted context/cost provenance, conservative unknown/partial-cost labeling, history-change estimates, and
  parent-context preservation around worker accounting. Existing accounting totals and request payloads are unchanged.
- Added regression coverage for runtime/wire precedence, authority, metrics, switching, status interaction, and terminal
  sizes down to 1×1. README documents the status labels and caveats.
- Validation: `go test ./...`, `go test -race ./...`, `go vet ./...`, normal CLI build, and `git diff --check` passed.
  Verification used synthetic providers and temporary sessions; no personal configuration or credentials were changed.

Review follow-up: footer fitting now reserves omission-marker space only when compact fields actually overflow, and
expands fields into the complete available row otherwise. Exact-fit, Unicode, true-overflow and warning-priority cases
have direct regression assertions. User `!commands` now reset task/stage/activity clocks and clear stale timing traces,
so prior model-task/idle time does not leak into command elapsed/quiet indicators.

Deferred: persistent auth/workdir badges, queue-delivery counters, live worker allowance, Git/MCP health, customization,
and additional telemetry. Current subagent configuration/session totals are available in `/status` without new polling.

The design and rationale below are retained as the implementation reference.

## Recommendation

Yes: add **active reasoning effort, shell sandbox scope, and effective shell network policy** first. Improve context and
cost labeling at the same time. Keep trust/restart warnings visible, and add a read-only `/status` inspector for information
that cannot fit in the footer. Do not turn the bar into a second dashboard or make it taller as a task progresses.

The footer should answer four questions at a glance:

1. **What is running?** Provider/model and requested reasoning effort.
2. **What authority does it have?** Shell sandbox, command-network restrictions, and delegated-agent exceptions.
3. **How much capacity is left?** Context usage and any configured cost guard.
4. **Is something important different from what I expect?** Pending restart, project instructions not loaded, unknown usage.

Updated design: one fixed footer row at every terminal size, with priority-fitted compact forms and overflow in `/status`. Keep the
existing activity row above the input for transient work, retries, permission requests, and interrupt guidance.

## Current implementation and gaps

| Finding | Source | Consequence |
| --- | --- | --- |
| Footer contains provider/model, a ten-cell context bar and token counts, cost when prices/history exist, task or session time | `internal/tui/tui.go`, `meter()` | Useful foundation; extend rather than replace these metrics. |
| Trust warning is prepended; restart reminder is appended; final string uses `MaxWidth` | `internal/tui/tui.go`, `meter()` | Width pressure can remove important trailing information. Use priority-aware layout, not truncation of the joined string. |
| Safety is an informational history block shown at startup, not pinned | `internal/tui/tui.go`, `Options.Safety`, `newModel()` | Sandbox/network state can scroll out of sight; Off has no safety banner at all. |
| Layout explicitly budgets one meter row and one activity row | `internal/tui/tui.go`, `layout()` | Any extra row must be included in viewport-height calculations. |
| Activity already has stage, stage elapsed time, quiet time, and Ctrl+C hint | `internal/tui/performance.go`; `internal/tui/tui.go`, `View()` | Do not duplicate this in the footer. |
| Native setup assigns effort only to Responses/Completions; request extras override body fields afterward | `internal/setup/setup.go`; `internal/provider/{responses,completions,anthropic}.go`, `body()` | Reading `Cfg.ReasoningEffort` alone can display an inactive or overridden setting. |
| Sandbox and environment restrictions are independent; delegated agents run their own tools | `internal/sandbox/sandbox.go`; `cmd/larik-rook/main.go`, `applyAgentEnv()`, `delegatedSafety()` | A generic green “safe” badge would be misleading. Show scope explicitly. |
| Running settings and saved defaults are separate; some saved changes require restart | `internal/tui/tui.go`, `/config`; `internal/config/schema.go`; `cmd/larik-rook/main.go`, `runTUI()` | A saved sandbox/effort change must not change the active badge. |
| `LastContext` is normally last-request input usage, but is also assigned estimates after compaction/transcript changes | `internal/agent/agent.go`, `account()`, compaction/edit paths | It is not a continuously measured size of the next request. Add provenance instead of false precision. |
| TUI cost formatting does not currently check `CostKnown`; the model-facing `StatusLine()` does | `internal/tui/tui.go`, `meter()`; `internal/agent/agent.go`, `StatusLine()` | Preserve unknown/partial cost distinctions, especially after history changes. |

## Information inventory and priority

**P0 = initial release; P1 = follow-up; P2 = optional/deferred.** “Details” means `/status`, not hidden permanently.

| Information | Priority / placement | Proposed display and behavior |
| --- | --- | --- |
| Active provider/model | P0 / footer | Keep current identity. Shorten provider first when necessary, with full ID in details. Distinguish delegated agent identity from a directly selected model. |
| Reasoning effort | P0 / footer when applicable | `effort high`, `effort medium`, etc. Display the requested value actually sent, not an assurance that the provider honored it. Omitted parameter: `effort default`. Unsupported/agent-managed routes: omit from compact bar; explain in details. |
| Shell confinement | P0 / footer, high priority | `shell project`, `shell unrestricted`, or `agent unconfined`. Always explicit, including Off. Never label sandbox On as complete protection. |
| Shell network policy | P0 / normal footer | `net all`, `net local`, `net none` only when enforced by the shell sandbox. With sandbox Off, omit compact badge and explain “not restricted by larik-rook” in details. |
| Context percentage and counts | P0 / footer | Prefer `ctx 42% 84k/200k`; remove decorative bar before useful text. Unknown denominator: `ctx 84k`; no measurement yet: `ctx —`. Prefix estimates with `~`. |
| Cost / cost guard | P0 / footer | `est $0.12`, or `est $0.12/$5` when a configured monetary guard applies. Label partial/unknown cost explicitly; never imply unknown is free. ChatGPT route identifies this as a catalog estimate, not a charge against the subscription. |
| Trust and restart warnings | P0 / pinned warning area | Preserve `instructions off · /trust` and `restart required`. Reserve space before optional fields. Details list pending fields, separate from active settings. |
| Task/session time | P0 / footer when room | Preserve current task time while running and session time while idle; drop before context/safety/effort. |
| Shell environment policy | P0 / details; P1 / wide footer | `env inherit`, `env filter`, `env clean`. Show on wider terminals if room; filtering alone must never imply filesystem isolation. |
| Effective permission policy | P0 / details; footer alongside delegated warning if room | Native shell: no approval prompts. Delegated: effective `ask`, `allow`, or `deny` from provider instance, not a blanket “asks here.” These govern requests the external agent actually makes. |
| Authentication/billing route | P0 / details; P1 / wide footer | `ChatGPT`, `API key`, `no auth`, or `agent-managed`. Do not show account names, credential values, or token contents. |
| Workdir and session identity | P0 / details; P1 / optional footer | Workdir and short session ID/title help after resume/fork and with multiple terminals. Show basename only in optional footer; full path in details. |
| Limits and compaction policy | P0 / details; P1 / conditional warnings | Show cost guard, task deadline, command timeout, per-task model-call cap, and early/overflow compaction mode. Surface approaching limits only with trustworthy counters. |
| Queued messages | P1 / activity or conditional badge | `queued 1` only if the agent emits queue accepted/drained state; do not infer delivery from a local counter alone. |
| Read-only subagents | P1 / activity/details | Existing activity already says “running read-only subagents.” Add active/remaining task allowance only with events; put configuration and session usage totals in details. |
| Git branch / dirty summary | P2 / opt-in | Useful workspace context, but lower value than authority and resource state. Requires cached asynchronous Git reads, not subprocesses on every render. Never stage or change repository state. |
| MCP / skills counts | P2 / details only | Configuration counts are not live connection health. Do not launch servers or scan the filesystem to paint a badge. |
| Tokens/sec, cache ratio, retry totals, undo availability | P2 / details or existing activity | Useful diagnostics, but not persistent essentials. Do not invent performance or recoverability guarantees from incomplete events. |

## Truthful field semantics

### Effort and active model

- Build a small sanitized runtime descriptor alongside the active provider. Responses uses `reasoning.effort`; Completions
  uses `reasoning_effort`. Apply the same precedence as request construction, including `request_extra` overrides.
- Reuse a pure settings resolver with request construction where possible, so display and wire behavior cannot drift.
  `request_extra` replaces top-level fields, not a recursive merge. If it replaces `reasoning` without an effort, the old
  configured effort is not still active. Unknown/custom shapes should say `effort custom` with a safe explanation.
- Anthropic Messages does not consume the generic effort field today. Show supported, explicitly recognized thinking
  settings in details; do not translate them into low/medium/high without a defined adapter mapping. External agents own
  their reasoning settings; say `agent-managed`, not the harness default `high`.
- The descriptor should also flag advanced request overrides of `model`, output limits, etc. If a wire-level model override
  differs from the selected model, show that distinction and warn that context/prices may correspond to the selected model.
- Use configured/catalog capabilities only as hints, not evidence that a request value was accepted. No new probe requests.

### Sandbox, network, environment, and permissions

- Obtain a structured, immutable summary from the **constructed** `sandbox.Confinement`, not parsed `Describe()` text or
  newly saved JSON. Its mode/network settings are private today; add a narrow read-only summary accessor.
- `shell project` means the macOS model-shell sandbox, not confinement of the entire app. Details describe project/session/
  temporary/cache writes and configured exceptions, restricted credential reads, and socket allowances. If write/read/socket
  exceptions exist, use `shell project+` and explain them. Avoid showing sensitive paths in the footer.
- `net none` describes sandboxed commands only. It does not disable the harness's model API traffic; it does not establish
  a restriction on external agents or every MCP process. No sandbox means no harness-enforced network restriction, even if
  saved `sandbox.network` says `none`.
- Delegated ACP/Claude tools must show `agent unconfined` even if the harness confinement object is enabled. Environment
  filtering can still apply at agent launch, with agent-specific sign-in variables retained. Show that separately.
- User `!commands` bypass the model-shell sandbox. While one runs, the activity label must clearly say **user shell · not
  sandboxed**, rather than letting a pinned `shell project` badge imply protection. Details retain the model-shell policy.
- Read effective delegated permission from the active provider, including defaults. The existing startup prose must not be
  treated as authoritative for `allow`/`deny`; inspect actual provider behavior and test each policy.
- Keep the existing warning that this sandbox/environment filtering is not a strong security boundary. No new permissions,
  approvals, policy enforcement, or security guarantees are introduced by the status work.

### Context, cost, and limits

- Add context source/freshness metadata: `provider-reported`, `estimated`, or `unknown`, with a last-updated turn. Existing
  session files remain readable; old provenance that cannot be recovered safely is `unknown`, not silently exact.
- Context percentage uses the currently active window when known and positive. Do not manufacture a percentage without a
  denominator. Preserve counts above 100% even if a visual bar is clamped. Explain that last-request input excludes later
  tool results and unsent input; do not re-tokenize the transcript during rendering.
- Resolve context warning thresholds from active compaction settings (including reserve/explicit threshold), not only an
  arbitrary percentage. Distinguish early compaction On from overflow-only behavior; Off is not “never compact.”
- Honor `CostKnown`. Distinguish catalog-estimated cost, provider-reported cost, partial totals, and unknown cost. If current
  accounting cannot establish completeness across provider/model changes, display uncertainty instead of a misleading total.
  Check the current accounting paths before adding a provenance field; a positive subtotal alone is not completeness.
- Cost limits are session-accounted guards, not guaranteed billing ceilings: already in-flight, failed, or unreported work
  may not be included. No account quota/remaining subscription badge without real provider data.
- `MaxTurns` is per user task, while `Meta.Turn` is cumulative. A future `step 3/20` needs a task-relative baseline/event;
  do not divide the session turn number by the task cap. Delegated internal tool/model steps are not observed as native turns.

## Layout and interaction

### Proposed examples

Illustrative values, not real session telemetry. The layout engine fits measured terminal-cell widths.

Wide terminal (target around 120 columns, normal height):

```text
openai/gpt-… · effort high · shell project · net all · ctx 42% · est $0.12/$5 · task 24s · +
```

Ordinary terminal (target around 80 columns):

```text
openai/gpt-… · eff high · shell proj · ctx 42% · est $0.12 · +
```

Compact/short terminal (target around 40 columns, one row):

```text
shell project · effort high · ctx 42% · +
```

Warnings take precedence over optional data; `+` indicates more details via `/status`. At extremely small widths use a
short warning summary such as `WARN 2 · /status` rather than pretending every fact fits. The inspector always provides
full values. Exact abbreviation thresholds should be selected by width tests and a manual usability pass.

Rules:

1. Lay out **segments**, each with full/compact forms and priority. Measure ANSI-aware terminal-cell widths, not bytes or
   rune counts. Clip individual identity/path segments safely; never cut a whole joined bar and hope the important bits fit.
2. Always use one row. Reserve compact forms by priority, then expand selected fields when space permits. Extra details
   remain available in `/status`; terminal resizing must never add a footer row.
3. Reserved warning slots come first, then shell scope, context, effort, model, cost, network, time, and optional fields.
   Context/cost-limit alerts get warning priority. Network/permission restrictions can promote their badges above defaults.
4. Multiple warnings use a compact count plus highest-priority message if full text will not fit. Do not discard warnings
   from the underlying snapshot. Do not depend on color, Unicode shields/locks, animation, or mouse hover for meaning.
5. Keep the allocated footer height at one row. Task events, warnings and terminal resizes only replace/fold segments;
   maintain input, suggestions, picker, and scrolled viewport state.
6. Preserve the existing activity row and Ctrl+C behavior. Avoid additional refresh loops or subprocesses; use existing
   ticks for elapsed time, events for usage, and snapshots for runtime settings.

### `/status` inspector

Add a scrollable, read-only pane, opened through `/status`, listed in completion and `/help`, and closed with Esc. Reuse
existing TUI picker/viewport patterns where practical; do not reuse the editable configuration form as a status screen.

Sections: **Runtime**, **Authority**, **Usage & limits**, **Workspace/session**, **Saved changes requiring restart**.
Include full provider/model/API route, effort source, auth category, context provenance/window, cost caveats, active
compaction policy, environment policy, delegated permission, sandbox exceptions, workdir/session identity, and warnings.
Provide a hint to `/config` for changes; status inspection itself never saves anything.

Allow inspection during a task using UI-owned snapshots, without blocking streaming or sending a message to the model.
This requires a deliberate exception to the current “slash commands wait while running” rule for `/status` only. Do not
open `/config` during a task. Preserve any unsent draft and scroll position, continue handling agent events underneath,
and retain permission prompts as higher-priority interactions. No credentials, raw headers, URL userinfo/query strings,
environment values, prompts, or transcript excerpts are rendered by the inspector.

## Implementation plan

### 1. Runtime descriptor and metric semantics

- Add a minimal sanitized descriptor in setup/provider plumbing for active identity, requested effort/provenance, auth
  category, delegated status and permission. Avoid passing whole config/request bodies/secrets into the UI.
- Add confinement summary accessor; pass active shell policy separately from saved defaults and existing startup prose.
- Update descriptor on successful `/model`, `/provider`, initial/continued startup and relevant session changes. Preserve
  old descriptor on failure. `/resume`/`/fork` use the provider actually retained, not blindly the historical session label.
- Audit `Agent.Switch()` (currently changes provider/prices/window, not all `Cfg` fields) and `runTUI()`'s captured setup
  values. Do not infer active effort/auth/provider from possibly stale `a.Cfg`, `Options.Safety`, or saved config.
- Add context provenance events/persistence where needed and truthful cost-state handling. Keep migration backward-compatible.
  New status metadata must not alter request payloads, accounting totals, transcript format, or security enforcement.

### 2. Responsive footer

- Extract segment generation/layout from `tui.go` into a focused status module; introduce a UI-owned status snapshot.
- Implement fixed single-row mode, compact forms, warning priority, and full-display-width fitting. Update viewport sizing.
- Ship P0 badges; preserve context/cost/time and existing warning behavior with clearer labels.

### 3. Details and lifecycle coverage

- Add `/status` to command/completion/help and a read-only pane with safe mid-task access, draft preservation, permission
  precedence and Esc restoration. Link `/config` as the editing route without changing configuration behavior.
- Keep active and pending sections separate. Saving effort/sandbox changes changes only the pending reminder until restart;
  next-task limits/compaction changes update only when existing application rules allow.
- Reset/rebind usage and identity consistently across provider/model changes, resume, fork, rewind and undo where applicable.
  Do not mark trusted instructions as loaded into the current transcript merely because future sessions now trust the folder.

### 4. Validate and document

- Add rendering and lifecycle tests below; run normal Go test/vet/race checks using fake providers and temporary sessions.
- Update README interface/config/sandbox descriptions with examples and `/status` help. No personal config edits, paid API
  calls, provider health probes, or delegated-process launches are required to validate this feature.
- After usability review, consider P1 fields using the same descriptor/segment system. Defer custom ordering/themes, Git
  polling, new telemetry dashboards, mouse actions, and a new family of status configuration settings.

## Acceptance criteria and tests

- **Accuracy:** Responses/Completions effort with omitted/custom values and top-level request overrides; Messages and
  delegated “not managed here”; active model overrides; API key/ChatGPT/no-auth/agent-managed routes. Compare descriptor
  with synthetic request bodies without logging credentials or executing requests.
- **Authority:** sandbox Off/project, default/all/local/none network, filter/clean/inherit environment, configured exceptions,
  delegated allow-agents bypass, each delegated permission policy, and user `!command` scope. Linux never claims Seatbelt
  confinement; unsupported sandbox setup still fails rather than silently downgrading.
- **Metrics:** no context yet, unknown/zero window, provider input versus post-compaction estimates, >100% context, provider
  cost versus catalog estimates, `CostKnown=false`, unknown prices, historical subtotal, plan-route caveat, cost-guard scope,
  task-relative limits, and worker usage that does not replace parent context.
- **Lifecycle:** successful/failed model/provider switch, save/cancel/revert/restart-required config, CLI overrides, continue,
  resume/fork, rewind/undo, trust after a conversation has started, streaming/cancel/retry, and live permission prompts while
  status is open. No stale “sandbox project” badge for delegated tools after a provider switch.
- **Layout:** width 20/40/60/80/120/160 and short/normal/tall heights; multiple warnings; long IDs/paths; CJK, combining marks,
  emoji and ANSI styles. Assert every row fits the actual viewport, allocated height is stable, and existing full-screen
  height tests still pass. Review the existing minimum-size clamp explicitly rather than assuming physical terminals >= 20x8.
- **Interaction:** `/status` appears in completion/help; opens while idle/working; Esc restores draft and scroll position;
  permission decisions remain accessible; inspector input never enters conversation history or steers the model.
- **Performance/privacy:** no I/O in `View()`/`meter()`, no network calls or MCP discovery for status, no secrets in rendered
  text, no data races from reading mutable provider/session fields during streaming. Use copied event payloads/snapshots;
  run `go test ./...`, `go test -race ./...`, `go vet ./...` and a normal binary build.

Done means a person can identify the requested effort, shell authority, context pressure, cost meaning and pending restart
without scrolling the conversation or opening JSON, while a narrow terminal still leaves room to read and type.
