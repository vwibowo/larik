# Tools and permissions

This page covers the tools the model sees and how each call is authorized. The [core runtime contract](core-runtime.md) is the short summary; this page goes into the code. The specialized-tool harness that came before it (`read`/`write`/`edit`/`multi_edit`, `grep`/`glob`, `todo_write`, `exit_plan_mode`, `run_code` scripts and the `auto` permission mode) was removed from the model in v3. Its history is in the [changelog](../website/content/changelog.md).

The classic `desktop_page_*` and `desktop_db_*` agent tools have also been retired. Larik Desktop keeps native Browser and Database panes, and TUI `/db` opens a Database pane in the running window.

## The Tool interface

Every capability the model can use, built in or not, implements three methods ([tool.go](../internal/tools/tool.go)):

```go
type Tool interface {
    Spec() llm.ToolSpec                                            // name, description, JSON Schema
    ReadOnly() bool                                                // never modifies state
    Run(ctx context.Context, env *Env, input json.RawMessage) Result
}

type Result struct {
    Content string      // what the model sees
    IsError bool
    Display string      // richer rendering for the UI only, e.g. a diff
    Images  []llm.Block // image or document blocks sent with Content
}
```

`ReadOnly` does double duty: read-only calls are allowed by the mode (deny rules still apply) and may run in parallel. A tool whose answer depends on its input implements `ReadOnlyFor(input)` instead: `task` is read-only except for `spawn` with `kind: "build"` and `integrate`. A tool that changes nothing locally but still needs approval, like `web_fetch`, implements `ConcurrencySafe() bool` to run in parallel anyway.

## Default tools

`agent.CoreTools` ([freehand.go](../internal/agent/freehand.go)) declares four schemas. A test pins their combined size (`TestDefaultToolBudget`).

| Tool | Read-only | What it does |
|---|---|---|
| `bash` | no | Runs a command with bash in the working directory ([bash.go](../internal/tools/bash.go)). Arguments: `command`, `description` (shown to the user, optional at run time), `timeout_s` (default 120; zero disables the deadline), `background` (returns a task id; the model is told when it exits), `raw_output` (skip output filtering) and `checkpoint_paths` (files to snapshot for `/undo` before running). Runs with the user account's file and network access, with `NO_COLOR=1`, `PAGER=cat` and `GIT_PAGER=cat` and a scrubbed credential environment; cancellation kills the whole process group. Escape codes and `\r` redraws are stripped. Long output keeps its head and tail (about 30 KB), and the exact output stays in a private file whose path the result gives. Reading, searching and editing files, MCP (`larik mcp`) and web research (`larik web`) all happen here |
| `task` | except `spawn` with `kind: "build"` and `integrate` | Spawns research or build children and lists, waits for, cancels, diffs and integrates them. See [Parallel tasks](core-runtime.md#parallel-tasks) |
| `context` | yes | `status` reports the editable context file, its scratch directory and usage; `reload` loads edits to it; `compact` queues a summary after the current batch. See [Context management](core-runtime.md#context-management) |
| `ask_user` | yes | Puts a question to the user and waits for the answer. It always asks, in every mode, yolo included; only a deny rule turns it off. A dismissed question tells the model to go on with its best judgment |

`bash` records the files a command changes in a git repository for `/undo` by comparing `git status` before and after; `checkpoint_paths` covers files git ignores or work outside a repository ([state](state-and-persistence.md#checkpoints-and-undo)).

Output compression (`token_saver`, on by default; turn it off in personal settings or `/config`) shortens recognized successful output after the command runs. Unknown formats, failures, timeouts and diagnostics keep their original text. The exact stdout and stderr are kept in a private per-session directory (`0700`, files `0600`), across resume and forks, and the result names the file so the model can read it with Bash. `raw_output: true` on a call skips the filter. Byte savings are estimates; session token and cost totals come from provider usage.

## Add-ons

Optional tool groups are chosen per session with `--tools` (`raw_output,lsp,mcp,notebook,memory,web,skills`, or `none`) and are fixed on resume; a fork may choose others ([addons.go](../internal/tools/addons.go)). `App.loadTools` ([app.go](../internal/app/app.go)) builds the registry:

| Add-on | What the model gets |
|---|---|
| `raw_output` | The declared tool `raw_output`: reads a byte range (`offset`, `limit` up to 20,000) of a previous bash call's saved output by `tool_call_id`, without rerunning the command |
| `mcp` | No tools. The system prompt names the enabled servers, and the model runs `larik mcp list\|describe\|call\|resources\|read` from Bash. See [MCP through Bash](core-runtime.md#mcp-through-bash) |
| `lsp` | `lsp` (read-only: definition, references, hover, symbols, diagnostics, code actions) and `apply_code_action` (writes; treated like a file edit). See [Language servers](extensibility.md#language-servers) |
| `notebook` | `notebook_edit`: edits Jupyter cells, with an undo snapshot and LSP diagnostics when a server is running |
| `memory` | `memory`: saves, reads, lists and deletes notes kept across sessions; see [state](state-and-persistence.md#memory) |
| `web` | `web_fetch` and `web_search` (concurrency-safe, ask before running); see [security](security.md#web-tools). `larik web search` and `larik web fetch` work from Bash without the add-on |
| `skills` | `skill`: loads a skill's full instructions. The skill index goes in the system prompt |

Every add-on except `raw_output` is **deferred**: its tools sit behind two fixed schemas, `tool_search` (finds deferred tools and returns their definitions) and `call_tool` (runs one by name). The declared tool list never changes within a context, so the prompt cache holds. `call_tool` is unwrapped with `Registry.ResolveCall` before authorization, so hooks, rules, the trace and the events see the deferred tool's own name and input ([extensibility](extensibility.md#mcp-servers)).

## Env: the shared state tools run in

`tools.Env` ([tool.go](../internal/tools/tool.go)) is created per agent and connects tools to the rest of Larik without tools importing those packages:

| Field | Set by | Used for |
|---|---|---|
| `Cwd` | agent | Resolving relative paths |
| `BeforeWrite(path) error` | agent → `checkpoint.Store.Capture` | Snapshot before a write (bash `checkpoint_paths`, `notebook_edit`, `apply_code_action`); failure stops the write |
| `RecordOriginal(...)` | agent → `checkpoint.Store.Record` | Keep a file's original state for a change found only after a shell command ran |
| `Diagnostics(ctx, path)` | agent → `lsp.Manager.Diagnostics` | Compiler errors appended to `notebook_edit` and `apply_code_action` results |
| `SecretPaths` | app | Credential files the tools must not expose |

## Execution order

`runTools` ([runtools.go](../internal/agent/runtools.go)) handles all tool calls from one model response in two phases:

1. **Authorize, in order.** Each call goes through `prepare` and `authorize`, one at a time, because asking the user is interactive. Unknown tools, malformed input and denials become error results immediately.
2. **Execute, batched.** Approved calls are grouped into runs of consecutive parallel-safe calls. Each run executes concurrently; anything else (a `bash` command, a build task) runs alone. Results are placed at their original index.

```mermaid
flowchart LR
    subgraph response["Model response: 5 tool calls"]
        direction LR
        t1["task list"] --> c1["context status"] --> b1["bash: go test"] --> s1["skill a"] --> s2["lsp hover"]
    end
    subgraph run["Execution"]
        direction LR
        g1["batch 1 (parallel)<br/>task list ∥ context status"] --> g2["bash: go test"] --> g3["batch 2 (parallel)<br/>skill a ∥ lsp hover"]
    end
    response --> run
```

The results go back as one user message with a `tool_result` block per call, in the original order, so every call gets exactly one result, errors and cancellation included. After each tool runs, `PostToolUse` hooks can append feedback or context to the result, or halt the turn.

## Argument validation

Every call's arguments are checked before the tool runs. `prepare` calls `validateInput` before `authorize`, so a malformed call comes back to the model as `INVALID_ARGUMENTS: …` naming what was wrong, without asking the user and without the tool running. It is recorded as a `FaultInvalidArguments`, which `larik bench` counts. A tool that implements `tools.InputValidator` judges its own arguments: `bash` does, so a call without `description` still runs, and MCP tools check against the server's `inputSchema` (`larik mcp call` validates the same way before calling). Every other tool is held to the schema in its own `Spec` by `tools.ValidateAgainstSchema` (`github.com/google/jsonschema-go`, compiled once per distinct schema and cached). This matters most for deferred tools reached through `call_tool`, whose schema the API never enforces.

Two things are deliberately not enforced. A schema that can't be compiled (a remote `$ref`, anything that isn't an object) isn't applied, so the tool stays the judge rather than every call being refused. And a property whose value is `null` is dropped before validating, because unmarshalling into the tool's own struct does the same: models routinely send `null` for an argument they are not using. A `null` where the schema requires a value still fails, as a missing one.

## Authorization

`authorize` ([runtools.go](../internal/agent/runtools.go)) combines hooks, rules and the mode. The precedence is:

**hook deny > rule deny > hook allow / ask > mode, grants and allow rules > ask the user**

```mermaid
flowchart TD
    start(["tool call"]) --> pre["PreToolUse hooks"]
    pre -->|"continue: false"| halt(["deny + halt turn"])
    pre -->|"exit 2 or deny"| hdeny(["deny: blocked by hook"])
    pre -->|"updatedInput"| rewrite["replace input"]
    pre --> decide
    rewrite --> decide["permission.Decide"]
    decide -->|"Deny"| rdeny(["deny: rule or mode"])
    decide --> hookallow{"hook said allow?"}
    hookallow -->|yes| run(["run"])
    hookallow -->|"hook said ask"| ask
    hookallow -->|no| d{"Decide result"}
    d -->|Allow| run
    d -->|Ask| ask["emit EvPermission<br/>+ Notification hook"]
    ask -->|"allow"| grant["Remember exact call"] --> run
    ask -->|"always allow"| scope["SaveScope(rule)<br/>session grants file"] --> run
    ask -->|"deny + feedback"| udeny(["deny: user feedback to model"])
    ask -->|"ctx cancelled"| intr(["interrupted"])
```

Every outcome except a read-only call allowed by rules or mode is appended to the session file as a `decision` entry (tool call id, answer such as `allow (hook)`, `deny (rule)` or `always allow`, reason, the rule that would cover it), so the transcript says who approved what.

### Modes

There are four modes ([permission.go](../internal/permission/permission.go)). Only the user changes them; tightening cancels active work first.

| Mode | Purpose | Project mutations | Unknown Bash |
|---|---|---|---|
| `build` (default) | Make changes | Allowed inside the project | By [shell approval level](#shell-approval-levels): Ask (strict) or Allow unless dangerous (relaxed, the default) |
| `plan` | Produce a plan and stop | Denied | Denied |
| `chat` | Answer conversationally | Denied | Denied |
| `yolo` | Unattended work | Allowed | Allowed |

In plan mode each prompt carries a short `<system-note>` saying so (in the user message, not the system prompt, so the cached prefix doesn't change), and the first prompt after plan mode ends says it has ended. A plan-mode denial tells the model to present its plan and stop; there is no model-driven plan exit. Plan and Chat still allow writes to the editable context file and its scratch directory.

### permission.Decide

`Checker.Decide`, in order:

1. `ask_user` → Deny if a deny rule matches, otherwise Ask, in every mode.
2. Mode **yolo** → Allow. Hooks, argument validation, cancellation and resource limits still apply.
3. `bash` → the shell inspector (below). If it allows the call but the model set `approval_reason`, Ask with that reason. An Ask becomes Allow when this exact call was granted before in the session.
4. A file-writing tool (`notebook_edit`, `apply_code_action`, …) outside the project, through a symlink, or to a protected project file → Deny.
5. Any **deny rule** matches → Deny.
6. `memory` → Plan/Chat deny saves and deletes; user-scoped saves, replacements and deletes Ask unless a personal allow rule covers them; everything else is allowed.
7. Tool is **read-only** → Allow.
8. Mode **plan** or **chat** → Deny, except `web_fetch`/`web_search`, which fall through to ask (research is part of planning).
9. Any **allow rule** matches → Allow.
10. Build mode: `task` writers and file edits inside the working directory → Allow.
11. Otherwise → **Ask**.

### Bash inspection

`decideShell` ([shell.go](../internal/permission/shell.go)) parses the command with `mvdan.cc/sh/v3/syntax` and walks every command in it, including compound statements, pipelines and nested commands. Invalid Bash is denied. Then:

- **Dynamic execution** (command or process substitution, function definitions), non-literal arguments, environment overrides and executables named by path → Ask at the strict level (Deny in Plan/Chat). At the relaxed and model levels the commands inside are judged on their own; see [Shell approval levels](#shell-approval-levels).
- **Redirects** to `/dev/null`, fd duplication, here-documents and input are fine. A redirect to a file outside the project asks; in Plan/Chat any file redirect is denied except to the context file and scratch directory.
- **Recognized reads** (`ls`, `cat`, `head`, `rg`, `grep`, `find`, `tree`, `diff`, `sort`, `jq`, `git status|diff|log|show|grep|blame`, `go doc|list|env`, `larik web search|fetch`, `larik mcp list|describe|resources|read`, …) → Allow, unless an argument names a credential path or an option that writes or executes. Options are judged per command: `grep -i` and `rg -o` are reads, while `find -exec|-delete`, `sort -o`, `xxd -r`, `go env -w`, `rg --pre` and any `--output…`/`--exec…` option ask.
- **`sed` and `awk`** are reads when their program can only print: a `sed` script of `p`, `d`, `q`, `=` and `s///` without the `w`/`e` flags, and an `awk` program with no `system`, `getline`, pipe, `>` redirection or `ENVIRON`. `sed -i` with such a script is a project file operation (below). Anything else asks.
- **Recognized builds** (`go build|test|vet`, `cargo build|test|check`, `npm|pnpm|yarn run build|test`) → Allow in Build. They execute repository code with account privileges.
- **Project file operations** (`mkdir`, `touch`, `cp`, `mv`, `rm` of one literal path, `sed -i` with a script of the kind above) → Allow in Build when every path stays in the project and out of `.git`.
- **`larik mcp call SERVER TOOL`** is judged as `mcp__SERVER__TOOL`: a deny rule stops it, a personal allow rule permits it in every mode, otherwise it asks in Build and is denied in Plan/Chat. Server annotations never grant authority.
- **Anything else** → Deny in Plan/Chat. In Build it depends on the shell approval level (below).

#### Shell approval levels

`shell_approval` decides what Build does with commands the inspector doesn't recognize, such as `python3 script.py`, `bash run.sh` or `./tool`:

| Level | Unrecognized commands | Asks about |
|---|---|---|
| `strict` | Ask | everything above |
| `relaxed` (default) | Allow | the danger list, the floor, and `approval_reason` |
| `model` | Allow | the floor and `approval_reason` |

- **Danger list** (relaxed): `rm -r`/`-f` and deletes outside the project, destructive or remote Git (`push`, `reset --hard`, `clean`, `checkout --`, `restore`, `rebase`, `branch -D`, `stash drop`, …), `eval`, remote access (`ssh`, `scp`, `rsync`, `nc`), `kill`, recursive or outside `chmod`/`chown`, system tools (`launchctl`, `systemctl`, `osascript`, `crontab`, `defaults`, `diskutil`, …), uploads with `curl`/`wget`, publishing and global installs (`npm publish`, `npm i -g`, `cargo publish|install`, `pip install` outside a virtualenv, `brew install`), `gh` commands other than reads, `docker`/`kubectl`/cloud CLIs other than reads, and database clients. Wrappers (`env`, `nohup`, `timeout`, `xargs`, …) are looked through, so `env git push` is judged as `git push`.
- **Floor** (every level): `sudo`/`doas`/`su`, the keychain (`security`), piping into an interpreter (`curl … | sh`), running or evaluating a generated script, credential paths, and writes or redirects outside the project.
- **Nested shells**: the script of `bash -c '…'` or a shell here-document is inspected like a typed command, so wrapping hides nothing.
- **`approval_reason`**: the bash tool's optional field. The model sets it for a risky command Larik may not recognize, and the prompt shows its words as the reason. It can only add a question, never remove one.

Deny rules and the Plan/Chat restrictions apply at every level. Personal settings may choose any level. A shared project file may only set `strict`, and then it wins. A skill's inline `` !`command` `` is always judged at `strict`, because no model chose it. The composer's top border shows the level in Build mode (`shell: relaxed`, with `strict` in plain text and `model` in the warning color), where it applies; Plan, Chat and Yolo don't show it. `/approval` prints the current level, what each level does and whether a project pins it; `/approval strict|relaxed|model` sets and saves it (`default` is `relaxed`), unless a project requires `strict`. `/settings` → Shell approval does the same.

Deny and allow rules are checked against each simple command in the line, by its source text. An allow rule lifts only the question that command raised itself, so after `bash(tsc*)` is approved, `tsc --noEmit | head` runs while `tsc && rm -rf src` still asks about `rm`. A substitution or a redirect out of the project is not any one command's question: only a rule naming the exact line, or the exact call granted earlier in the session, covers it. Rules never lift a deny or a read-only mode.

"Yes, and don't ask again" offers the rule `permission.SuggestRule` builds from the command that needed approval, not from the first word of the line: `bash(npx*)` for `cat a | npx prettier`, `bash(git commit*)` for a commit, the exact command for families where a prefix would be too broad (interpreters, `rm`, `curl`, `make`, `go`, `docker`, …), and the exact line when the question came from a substitution or redirect. Inspection is **advisory, not an OS sandbox**: an approved program can do things the inspector cannot see.

### Rules

Rules are `tool` or `tool(pattern)`, set under `permissions` in configuration. Shared project configuration can only add deny rules and tighten; personal files hold allow rules. The pattern matches a *subject* taken from the input ([permission.go](../internal/permission/permission.go)):

| Tool | Subject | Pattern style | Example |
|---|---|---|---|
| `bash` | each command in the line | `*` wildcard | `bash(go test*)` |
| `edit`, `notebook_edit`, `apply_code_action`, `read` | the path, relative to cwd when inside it | doublestar glob | `edit(docs/**)` |
| `web_fetch` | the URL's host | `domain:` plus subdomains | `web_fetch(domain:go.dev)` |
| `mcp__server__tool` | none | whole tool, or `mcp__server` for all its tools | `mcp__github` |

`edit(...)` rules also cover `notebook_edit` and `apply_code_action`, while explicit rules for those tools still work. `read(...)` deny rules apply to `@` mentions. The bare rule `bash` allows every command. Deny rules match the command as written, so `/bin/rm` or `command rm` isn't `rm*` (an executable named by path asks anyway).

**Approvals.** "Allow" records an exact grant: a hash of the project, the tool, the command or input, and the content of every script or executable the command names, so a changed script needs approval again. "Always allow" saves the proposed scope (`SuggestRule`: the command's leading words for Bash, the tool name or domain otherwise). Both live in the private `<session>.jsonl.grants.json` file, never in project configuration. Resume keeps them; children share the policy; forks and new sessions start fresh. For higher-risk Bash command families Larik offers no standing scope, since a prefix grant could authorize unrelated commands.

`Checker.WithCwd` gives a worktree child a checker that shares the parent's mode and rules but resolves paths against the worktree; `Checker.Restricted` gives research children a checker that can only be tighter than the parent's.

### The permission round trip

```mermaid
sequenceDiagram
    participant A as authorize (agent goroutine)
    participant F as Front end
    participant U as User
    A->>A: reply := make(chan PermissionReply, 1)
    A->>F: EvPermission{ToolName, Input, SuggestedRule, Reason, Reply}
    F->>U: show prompt (TUI)
    Note over A: blocks on select(reply, ctx.Done)
    U->>F: allow / always / deny + reason
    F->>A: reply <- PermissionReply{...}
    A->>A: run, or return denial text to the model
```

The agent goroutine blocks until someone answers or the turn is cancelled. Headless mode (`-p`) answers "deny" at once and exits nonzero when approval was required; trusted personal rules or yolo authorize intentional unattended work.
