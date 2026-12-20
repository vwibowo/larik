# Plan: an understandable, complete `/config` for larik-rook

Status: implemented in the working tree. The shared `internal/configui` editor is available through `/config` and
`larik-rook config`; schema/persistence live in `internal/config`. Runtime and UI tests cover schema completeness, draft
isolation, wizards, conflict-safe saving, optional values, secret masking, recovery, no-auth behavior and display settings.
The configuration hub deliberately leaves external agents' own configuration to those tools and home selection to the
launch environment. This document records the design; see README for the implemented user workflow.

## 1. Goal and scope

Make `/config` the single, keyboard-friendly place to configure larik-rook without editing JSON or memorizing field names.

- Every field in `internal/config.Config`, including every nested setting and dynamic map entry, must be editable.
- Use **On / Off** for true two-state settings, **guided wizards** for related or complex settings, and **free-text inputs with example placeholders** for values people type.
- Use labeled choices for enums. Never make people type implementation values such as `completions` or `inherit` when they can choose a description.
- Include authentication and folder trust management even though these live outside `config.json`.
- Surface instruction/skill configuration and storage locations in the same hub; distinguish editable settings from external content and launch-time environment.
- Keep existing JSON files, CLI flags, `/model`, `/provider`, `/trust`, and headless usage compatible. Do not introduce repository-supplied application configuration.

Success means a new user can select a provider, sign in, set a budget, configure command restrictions, and add an MCP server using only the UI. Advanced users can still edit every supported field.

## 2. Existing code and constraints

Relevant implementation points:

- `internal/config/config.go`: defaults, schema, home resolution, strict loading; no config save API yet.
- `cmd/larik-rook/main.go`: applies CLI/resume overrides, builds providers, constructs confinement and sessions, wires TUI hooks.
- `internal/tui/tui.go`, `picker.go`, `suggest.go`: command dispatch, modal lists, key routing, shared command/help registry.
- `internal/setup/setup.go`: resolves catalog defaults and credentials; **mutates the supplied configuration** when resolving model/context values.
- `internal/compaction`, `internal/sandbox`, `internal/mcp`: nested settings and effective defaults/validation.
- `internal/auth`, `internal/agentsmd`, `internal/skills`: separate credential storage, folder trust, and instruction discovery.

Important constraints to preserve:

1. Unknown JSON keys are errors, particularly for safety-related settings.
2. Provider/API transcript formats are not interchangeable. `/provider` currently creates a new session; `/model` has compatibility restrictions.
3. The sandbox is macOS-only, opt-in, and not a strong security boundary. It does not confine delegated agents' tools.
4. Model commands must not acquire a new way to write configuration, credentials, or trust decisions.
5. Existing worktree changes must not be overwritten while implementing this plan.

## 3. Entry points and screen structure

Add `/config` to slash completion and `/help`: **“configure larik-rook”**. Optionally accept `/config <section-or-setting>` for direct navigation; the full UI must work without arguments.

```text
Configuration
Saved defaults: ~/.larik-rook/config.json
Changes: 0                         Search settings…

  Provider & model                 OpenAI · model default
  Sign-in & API keys               API key available
  Responses & context              Streaming On · images Automatic
  Limits & command execution       1,000 turns · no cost limit
  Interface                        Turn status On
  Compaction                       Early compaction Off
  Sandbox & environment            Sandbox Off · inherit environment
  MCP servers                      2 configured
  Delegated agents                 ACP / Claude Code
  Instructions, skills & trust     Current folder not trusted
  Advanced                         API overrides · extra request fields

  Review & save                    No changes
  Discard changes
```

Interaction rules:

- Arrow keys move; Enter opens/edits; Space switches a highlighted toggle; Tab/Shift+Tab move through form controls.
- Search matches friendly labels, descriptions, and JSON paths, including nested fields and advanced settings.
- A field shows its current value, short explanation, default, and effect timing. Technical JSON paths are secondary details, not primary labels.
- Clearly distinguish **Saved default**, **Running value**, and **Draft change** when different. Show value sources: built-in, catalog, saved config, CLI flag, resumed session, or session switch.
- Keep advanced settings discoverable under an Advanced section, never inaccessible or omitted from search.
- Esc goes back; leaving a dirty draft asks **Keep editing / Discard changes / Review & save**, with Keep editing selected.
- Editing changes only an in-memory draft. Save is explicit; no provider switches, commands, or network probes occur just by browsing.
- Preserve the chat input draft, scroll position, and history while the config screen is open. Config field values must never enter chat history or the model transcript.
- Retain the current rule that commands cannot open while a turn or `!command` is running. Explain: “Wait for the task to finish, or press Ctrl+C to stop it.” Guard direct command dispatch too, not only submission.
- Support small terminals through scrolling and wrapping; never depend only on color or an unlabeled checkbox.

### Standard field presentation

```text
Command timeout
How long a model shell command may run before it is stopped.
Value: [120                              ] seconds
Example placeholder when empty: e.g. 120
Default: 120 seconds · Applies: next task
[Use default]  [Back]  [Done]
```

Placeholders are examples, never silently submitted values. Existing values are prefilled and editable. Errors appear beside the field and explain how to fix it.

## 4. Control conventions

| Value type | Control and behavior |
| --- | --- |
| Boolean | Explicit **On / Off**, with an explanation of what Off actually does. |
| Optional boolean | **Automatic** plus an override On/Off control; preserve `null`, `false`, and `true` distinctly. |
| Enum | Picker with plain-language labels, technical values in details if useful. |
| Text/path/number | Input with a meaningful example placeholder, units, inline validation, and a separate Use default action. |
| Optional limit | **Limit On / Off** plus a numeric input when On; Off is explicitly “No limit.” |
| Catalog-derived value | **Automatic / Custom**; show the resolved value and source without saving it as an override. |
| Ordered list | Add/edit/remove/reorder rows with examples; do not split arguments on spaces. |
| Key/value map | Row editor; validate duplicate/empty keys; mask likely secret values. |
| Arbitrary JSON | Validated object editor with a minimal example, readable formatting, and field-specific parse errors. |
| Related complex values | Wizard with steps, Back/Next, final review, and cancel with no side effects. |

“Use default” removes the saved override. “No limit” and “Automatic” retain their distinct schema meanings. Empty text is not a universal synonym for zero, null, or default.

## 5. Complete settings inventory

Effect codes: **N** = next task, while idle; **R** = next application launch; **M** = next MCP invocation, with discovery notes refreshed for the next session. These are the initial conservative effect rules, not promises of arbitrary live reconfiguration.

### Provider & model / advanced connection settings

| JSON key | Label / control | Example or guidance | Effect |
| --- | --- | --- | --- |
| `provider` | Provider picker in setup wizard | API provider, Antigravity, Claude Code, or supported custom ACP setup | R |
| `model` | Searchable model picker + custom ID input | `e.g. sonnet`; “Provider default” saves no model override | R |
| `auth` | Authentication method picker | Automatic / ChatGPT / API key / No authentication | R |
| `api_type` | API protocol picker, advanced wizard | Responses / Chat Completions / Anthropic Messages / ACP | R |
| `api_base` | Endpoint input, Automatic / Custom | `e.g. https://gateway.example.com/v1` | R |
| `api_key_env` | API key variable-name input | `e.g. OPENAI_API_KEY`; not a secret-value input | R |

Provider wizard: select provider → select/default model → authentication → optional endpoint/protocol overrides → review. Switching providers offers to clear connection overrides belonging to the previous provider. Preview resolved values without persisting catalog fallbacks.

Saving a provider/model default does **not** switch the current conversation. Offer explicit navigation to the existing `/model` or `/provider` action only after save, explaining compatibility and whether a new session will be created. Do not silently carry a transcript to another API type.

### Responses, context, and interface

| JSON key | Label / control | Example or guidance | Effect |
| --- | --- | --- | --- |
| `stream` | Stream responses, On / Off | Explain whether text appears progressively or after completion | R |
| `reasoning_effort` | Reasoning effort, suggested choices + custom text | `e.g. high`; show provider/model support, allow provider-specific values | R |
| `max_output_tokens` | Output token limit, On / Off + integer | `e.g. 8192`; Off means provider/model default, not unlimited output | R |
| `context_window` | Context capacity, Automatic / Custom integer | `e.g. 128000`; Automatic follows catalog/agent | R |
| `vision` | Image input, Automatic + override On / Off | Explain that a forced value persists across `/model` switches | R |
| `request_extra` | Extra request fields, advanced JSON object editor | `e.g. {"temperature": 0.2}`; provider-dependent | R |
| `request_max_retries` | API status-error retries, integer | `e.g. 4`; 0 means no status-error retries, not no connection retries | N |
| `status_line` | Per-turn status output, On / Off | Explain the actual affected output; do not imply it hides the TUI meter unless implemented | N |

Before wiring these controls, audit their consumers. For example, `stream` currently has no obvious runtime consumer, and `auth: none` still encounters the API-key check in `setup.Build`. Implement/test the intended semantics or show a precise unsupported-state explanation; never ship an apparently working toggle that does nothing. Keep no-auth endpoints explicit and do not silently attach stored credentials.

### Limits & command execution

| JSON key | Label / control | Example or guidance | Effect |
| --- | --- | --- | --- |
| `workdir` | Default working folder, path input | `e.g. ~/Code/my-project`; Use current launch folder removes override | R |
| `bash_timeout_s` | Command timeout, seconds input | `e.g. 120` | N |
| `tool_output_max_chars` | Visible command output, character count input | `e.g. 40000`; explain full-output file limits separately | N |
| `max_turns` | Turns per message, Limit On / Off + integer | `e.g. 100`; Off maps to existing unlimited semantics | N |
| `max_cost_usd` | Session cost limit, Limit On / Off + USD input | `e.g. 5.00`; explain reported-cost coverage and possible overshoot | N |

Explain that command limits apply to larik-rook's own tool, not automatically to delegated agents' tools. Warn when a new cost limit is already below the running session's reported spend.

### Compaction wizard

| JSON key | Label / control | Example or guidance | Effect |
| --- | --- | --- | --- |
| `compaction.enabled` | Compact before overflow, On / Off | **Off still permits last-resort overflow compaction** | N |
| `compaction.threshold_tokens` | Early-compaction threshold, Automatic / Custom | `e.g. 100000`; Automatic = window minus reserve | N |
| `compaction.reserve_tokens` | Tokens reserved for reply, integer | `e.g. 16384` | N |
| `compaction.keep_recent_tokens` | Recent context kept intact, integer | `e.g. 20000` | N |

Steps: explain summarization → choose early compaction → token settings → show effective threshold and review. Display effective defaults from `compaction.Settings.Fill`, not misleading raw zero values. Warn about inconsistent sizes; note settings that cannot apply to delegated agents.

### Sandbox & environment wizard

| JSON key | Label / control | Example or guidance | Effect |
| --- | --- | --- | --- |
| `sandbox.mode` | Limit model shell commands, On / Off | On = `project`, Off = `off`; show macOS requirement | R |
| `sandbox.network` | Command network access picker | All / This machine only / None | R |
| `sandbox.write` | Additional writable folders, path list | `e.g. ~/Code/shared` | R |
| `sandbox.deny_read` | Additional blocked read paths, path list | `e.g. ~/Private` | R |
| `sandbox.allow_read` | Exceptions to blocked reads, path list | `e.g. ~/.ssh`; show a security warning | R |
| `sandbox.allow_sockets` | Allowed Unix sockets, path list | `e.g. ~/.docker/run/docker.sock`; warn about authority granted | R |
| `sandbox.allow_agents` | Allow unconfined delegated agents, On / Off | Explicitly explain that their tools are not sandboxed | R |
| `bash_env.mode` | Environment inheritance picker | Inherit everything / Filter secret-looking names / Minimal environment | R |
| `bash_env.allow` | Additional allowed variable names/globs, list | `e.g. MY_TOOL_*` | R |
| `bash_env.deny` | Blocked variable names/globs, list | `e.g. PRIVATE_*`; deny wins | R |

Steps: choose command restrictions → network/files/socket exceptions → environment policy → delegated-agent warning → review. Keep exceptions available while sandbox is Off, marked inactive. Show the existing process-table/secret caveat and that the user's own `!command` is not confined. Validate with existing confinement and delegated-agent checks; never downgrade to unconfined execution after a validation failure.

### Delegated agents wizard

For **each** prefix `acp` and `claude`, expose all four fields:

| JSON keys | Control | Example or guidance | Effect |
| --- | --- | --- | --- |
| `acp.command`, `claude.command` | Executable input | `e.g. agy`, `e.g. claude`; show effective defaults | R |
| `acp.args`, `claude.args` | Ordered argument list | ACP default `acp`; Claude extra arguments, e.g. `--add-dir`, `../shared` | R |
| `acp.env`, `claude.env` | Key/value editor | Key `e.g. TOOL_MODE`, value `e.g. production`; mask secrets | R |
| `acp.permission`, `claude.permission` | Permission-policy picker | Ask each time / Always allow / Always deny | R |

Explain that Ask denies unanswered requests in headless mode. Always allow requires an explicit risk confirmation. Check executable availability without starting it. Preserve default-vs-empty argument behavior. Do not promise `${VAR}` expansion for agent environment maps unless it is actually supported; MCP expansion is separate. External agents' own settings remain owned by those tools, with clear instructions for accessing them.

### MCP server wizard

The server-name map `mcp_servers` supports add, edit, rename, and remove with confirmation. Do not invent an enabled flag that the current schema cannot represent; adding a persistent On/Off server feature would require an explicit schema and client change.

Expose every `mcp_servers.<name>` field:

| Field | Control | Example placeholder | Effect |
| --- | --- | --- | --- |
| Server name (map key) | Unique-name input | `e.g. docs` | M |
| `command` | Local executable input, stdio branch | `e.g. npx` | M |
| `args` | Ordered argument list | `e.g. -y` (one argument per row) | M |
| `env` | Key/value editor | `e.g. TOKEN` / `e.g. ${MY_TOKEN}` | M |
| `cwd` | Working-folder input | `e.g. ~/Code/my-project` | M |
| `url` | HTTP endpoint input, HTTP branch | `e.g. https://example.com/mcp` | M |
| `headers` | Key/value editor | `e.g. Authorization` / `e.g. Bearer ${DOCS_TOKEN}` | M |

Steps: name → Local process or HTTP → transport details → environment or headers → review → optional Test connection. Require exactly one transport. Switching transport explicitly clears incompatible transport fields after confirmation. Test is opt-in, cancellable, time-bounded, and warns that it starts a program or contacts a server; never call server tools as a test. Preserve redirect refusal and never display expanded secret values.

### Sign-in, instructions, skills, trust, and storage

- **Authentication:** show credential availability/source without revealing values. Offer ChatGPT sign-in/sign-out and add/replace/remove saved API keys through existing `auth.Store` and login flows. Secret input is masked; credential changes are explicitly confirmed actions, separate from the config draft transaction. Explain that exported environment keys can override stored keys and must be changed in the launching shell.
- **Folder trust:** show the canonical exact folder and trusted-folder list; support trust/untrust through `agentsmd`, not a new boolean in `config.json`. Confirm trust independently, refresh badges/skills, and explain when instruction context takes effect. Browsing a project must never trust it automatically.
- **Instructions and skills:** list personal/project sources and load/trust status. Provide guided create/edit/remove actions for owned `AGENTS.md` and `SKILL.md` files, with example templates and validation. File writes are separate confirmed actions, scoped to the selected source; do not execute instructions while editing them. Warn before overwriting project files and clearly identify symlink targets. Keep existing size/name limits and trust rules. Updated context normally takes effect in a new session, not by silently rewriting an existing transcript.
- **Storage:** show resolved config/auth/instruction/skill paths and `$LARIK_ROOK_HOME`. Home selection is a bootstrap environment setting: show an example (`LARIK_ROOK_HOME=~/rook-profile larik-rook`) and explain that it must be set before launch. Do not pretend moving the home directory is an ordinary live setting or silently migrate credentials/sessions.

## 6. Save and application semantics

Maintain separate state objects:

1. **Persisted document:** exact explicit settings read from disk, before defaults or setup mutation.
2. **Effective runtime snapshot:** resolved values plus CLI, resume, and session-switch overrides.
3. **Draft document:** deep copy of persisted explicit settings, plus dirty paths and baseline fingerprint.

This avoids saving a catalog-selected model/window, current working folder, `--provider`/`--model`, or resumed-session values as unintended defaults.

Save flow:

1. Validate field values and cross-field combinations. No paid API request or agent startup is necessary to save.
2. Show a readable diff, with masked secrets and effect timing for every change.
3. Require confirmation for relaxing command restrictions, unconfined delegated agents, broad read/write/socket exceptions, or always-allow permissions.
4. Detect external edits since opening. If changed, refuse blind overwrite and offer reload/review; preserve the user's draft. Serialize saves using a lock around the read/check/write operation.
5. Write only the intended explicit document, preserving unrelated fields and supported false/zero/null values. Use a unique temporary file in the same directory, mode 0600, sync/close, and atomic rename; clean up failed temporary files. Never truncate the original first.
6. If save fails, keep the draft and leave runtime state untouched. Report an actionable error without printing secrets.
7. Apply only **N** fields through one idle-only callback that updates the authoritative runtime snapshot, agent config, and dependent UI state. Never mutate a running agent goroutine.
8. Keep **R** changes pending for the next process launch. Do not let later `/model` or `/provider` calls accidentally consume some pending fields from a captured config copy. Show a persistent “Saved; restart required” summary for differences, and do not claim stronger sandbox protection is active yet.
9. Explain the **M** exception: MCP CLI subprocesses reload the saved config, so the next invocation sees server changes; existing model discovery notes may remain stale until a new session. Do not claim atomic application across an already-running MCP process.

Example confirmation:

> Saved 4 changes. Command timeout and cost limit apply to your next task. Provider and sandbox settings require a restart. Your current conversation has not switched providers.

Reset actions: per field, per section, and all settings. All-reset is confirmed, resets only `config.json` overrides, and never signs out, deletes instruction files, revokes trust, or deletes sessions.

## 7. Validation and implementation design

### Configuration metadata and persistence

Add a registry in `internal/config` describing path, label, description, control type, example, units, effective default/source, effect timing, sensitivity, and validator. Keep domain validation outside TUI rendering. Dynamic map entries use reusable child schemas.

- Cover every JSON field with a schema-coverage test, including all nested types and MCP map values; fail when a new field has no UI metadata.
- Add explicit-document load/save helpers rather than marshaling the post-`setup.Build` runtime `Config`.
- Preserve strict unknown-key handling; reject trailing JSON documents and malformed field values rather than rewriting them away.
- Make default/null/zero semantics intentional, especially nullable pointers, unlimited turns, and compaction's filled defaults.
- Validate positive counts/timeouts where required, nonnegative retry counts, finite monetary values, valid enum values, environment names/globs, JSON object shape, and transport-specific fields.
- Validate endpoint schemes and flag credential-bearing URLs/plain HTTP appropriately; preserve supported loopback gateways.
- Separate errors from warnings: unknown catalog model IDs may be valid custom models; absent credentials need not block saving a future setup; unsupported sandbox execution must not be accepted as active protection.
- Audit all current fields for actual functional behavior and provider support before asserting they are supported. Never silently translate or discard an existing setting.

### TUI and application wiring

Suggested files and changes:

- `internal/config/schema.go`, `validate.go`, `save.go` and tests: metadata, explicit documents, validation, conflict-safe persistence.
- `internal/tui/config.go`, `config_fields.go`, `config_wizard.go` and tests: a dedicated nested screen model with section/list/editor/wizard/review states. Reuse picker styling but avoid chains of callbacks that lose navigation or draft state.
- `internal/tui/tui.go`: modal state, input/render/resize routing, slash dispatch, chat restoration. Config input must not fall through to chat submission, shell execution, rewind, or skill invocation.
- `internal/tui/suggest.go`: register `/config` once so completion/help remain consistent.
- `cmd/larik-rook/main.go`: config read/save/apply hooks plus authoritative runtime state shared by provider/model/session closures. Keep filesystem and credential side effects out of rendering code.
- `internal/auth`, `internal/agentsmd`, `internal/skills`: reuse existing operations and add only necessary management APIs. Suspend/restore the TUI correctly for browser login or external file editing; route subprocess work through cancellable asynchronous messages.
- `README.md`: document `/config`, controls, scope, source precedence, timing, restart requirements, and advanced overrides.

Provide `larik-rook config` as an additional entry to the same UI **before provider construction or session creation**. This is needed to configure a fresh installation with no credentials or repair a bad provider setup. Malformed config opens a clear diagnostic/explicit repair flow; never overwrite it with defaults automatically. This entry point must work without a model API call or configured provider.

## 8. Delivery sequence

1. **Inventory and semantic audit:** finalize metadata for every existing field, effect timing, defaults, and provider support; address misleading/no-op settings. Output: reviewed schema and coverage test.
2. **Persistence foundation:** explicit documents, deep-copy drafts, validation, conflict detection, atomic saving, default/reset behavior. Output: tested non-UI configuration APIs.
3. **Core configuration UI:** `/config`, search/categories, toggles/pickers/text/list/map/JSON editors, review/save/discard, config-only CLI entry. Output: all simple and advanced fields reachable.
4. **Complex wizards:** provider/auth, compaction, sandbox/environment, ACP/Claude, MCP; safe opt-in connection tests. Output: no JSON editing needed for common setups.
5. **Application and ancillary configuration:** next-task application, pending-restart badges, consistent hooks, credentials, trust, instruction/skill management. Output: behavior matches timing and security explanations.
6. **Polish and release validation:** narrow-terminal behavior, accessibility, error copy, docs, full regression suite, manual onboarding and recovery checks.

The feature is complete only after full inventory coverage, not merely after adding the slash command or a subset of popular settings.

## 9. Acceptance tests

- `/config` appears in `/` suggestions and `/help`; a same-named skill cannot shadow it.
- Every current `Config` field and every nested/dynamic field is reachable and round-trips correctly.
- Every free-text input has an example placeholder; placeholders are never saved as entered values.
- Two-state values use On/Off; Automatic and No limit preserve optional semantics correctly.
- Wizards support Back, cancel, and review without partial writes, automatic command execution, or network traffic.
- Saving one setting does not persist CLI overrides, resolved catalog values, or unrelated draft changes.
- False/zero/null/empty lists and omitted fields survive according to documented semantics; reset removes overrides.
- Malformed config, invalid numbers/enums/URLs/JSON, missing executables, unsupported sandbox platforms, and incompatible agent safety settings get actionable errors.
- Interrupted/failed writes preserve the original; concurrent edits are not silently overwritten; saved files are private.
- No secret is exposed through screenshots by default, errors, diffs, logs, chat history, transcript, or clipboard side effects.
- No draft escapes into a running task. Next-task changes update all consumers; restart-only changes remain visibly pending even after `/model`, `/provider`, resume, and fork.
- MCP transport switch clears incompatible fields; connection tests are explicit, bounded, and never call tools.
- Existing JSON configs, CLI flags, headless behavior, session compatibility rules, trust boundaries, and sandbox protections regressions are tested.
- A new user can configure a provider and credentials from `larik-rook config` without already having a valid model setup.
- A manual usability pass confirms a person can enable a budget, understand compaction Off, add an HTTP MCP server, and recognize pending sandbox changes without reading JSON or source code.

Validation: `go test ./...`, `go test -race ./...`, `go vet ./...`, and a build of `bin/larik-rook` pass. Tests use
isolated temporary configuration/credential folders and loopback HTTP servers; no real provider sign-in or external MCP
tool invocation was performed. A live-terminal smoke test could not run because this environment could not allocate a
PTY ("out of pty devices"); keyboard-driven model tests and terminal-size bounds tests pass.
