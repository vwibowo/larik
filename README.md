# larik-rook

A Go port of the ideas in [microsoft/FreeHand](https://github.com/microsoft/FreeHand): an agent harness that leaves
the decisions to the model. One `bash` tool, a ~100-word runtime prompt, a context the model edits itself
(`transcript.json`), and a meter after every turn. No plan mode, todo tool, sub-agents or approval prompts.

> **No sandbox by default.** The model's commands run with your permissions and nothing asks first. An opt-in macOS
> sandbox and environment filter narrow that (see [Limiting what the model can do](#limiting-what-the-model-can-do-opt-in));
> neither is a security boundary. Use a container or VM for code you do not trust.
>
> **Platforms.** macOS and Linux. The Seatbelt sandbox works on macOS only.

## Use

```bash
go build -o bin/larik-rook ./cmd/larik-rook
larik-rook login                 # Sign in with ChatGPT (plan usage); or: login key OPENAI_API_KEY
larik-rook                       # interactive (Bubble Tea)
larik-rook -c                    # continue the newest session in this folder
larik-rook -p "fix the test"     # headless: activity on stderr, final reply on stdout
larik-rook providers             # every provider: the agents agy and claude-code, then the catalog
larik-rook --provider claude-code   # or: --provider agy, --provider anthropic [--model sonnet]
larik-rook models [provider]     # catwalk's catalog (models agy / models claude-code say how theirs are listed)
larik-rook undo                  # take back the last turn's file changes
larik-rook trust | untrust       # let this folder's AGENTS.md load (or stop)
larik-rook mcp list|tools|call   # MCP servers, reached by the model through bash
```

The interface is full-screen: a scrollable message view (mouse wheel, PgUp/PgDn), and below it a bordered input
box (Enter sends, Shift+Enter or Alt+Enter adds a line, ↑/↓ browse earlier input) and the meter. Because it uses the
alternate screen, select text with Shift-drag (Option-drag in some macOS terminals).

Images: write `@shot.png` (or `@"my shot.png"`, `@~/Desktop/a.png`) in a message, or drop an image file on the
terminal, and the file goes to the model as an image (png, jpeg, gif or webp, up to 5 MB). It is stored inline in
`transcript.json` in the API's own format. If the catalog says the model has no vision the path is sent as text instead;
set `"vision": true` in config.json for a model the catalog does not know. Works with `-p` too.

Sessions: `/rename <title>` retitles the current one (a bare `/rename` starts from the current title). `/delete` lists the
other sessions of this folder and asks before removing one; keep is the default answer. It deletes the session's
conversation and outputs only, never project files; the folder's undo history is shared and stays. From the shell:
`larik-rook sessions` lists this folder's sessions by id, `sessions rename ID TITLE`, `sessions delete ID`.

One larik-rook at a time may have a session open (a lock file, `session.lock`, in its folder; the system drops it when
the process ends, even after a crash). Starting with `-c` on a session open elsewhere
fails with "open in another larik-rook"; `/resume` and `/fork` fail the same way and leave you in the current session;
`/delete` and `sessions delete` refuse a session in use.

Rewind: `/rewind`, or Esc twice on an empty input, lists your earlier messages. Choosing one takes the conversation back
to before it and puts the message in the input to edit. If that turn changed files you can restore them too (the turn
and every later one are taken back, around edits you made since, like `/undo`) or keep them as they are; the model is
told which. Rewind and `/undo` use the same snapshots, so a turn already undone is not undone twice.

Undo is recorded per turn, and you are told when it cannot be: if the checkpoint fails, or if another turn is running
in the same folder (its edits could not be told apart from this turn's), the turn gets a notice and no undo record.

Skills: a folder `~/.larik-rook/skills/<name>/SKILL.md` (a `---` header with `name` and `description`, then the
instructions) is listed to the model by name, description and path in the first message; it reads the file with bash
when a task matches, so an unused skill costs one line. A project's `.larik-rook/skills` loads only from a trusted
folder (`larik-rook trust`, `/trust`), like its AGENTS.md. You can also run one yourself: `/name [task]` in the
interface. `larik-rook skills` lists what a session here would offer.

Typing helps you along: `/` lists the commands (and `/model ` lists models), `@` searches files and folders under the
working folder (or complete a path like `@src/`), and `!cmd` runs a shell command yourself and tells the model what it
printed. ↑↓ choose, Tab completes, Enter accepts, Esc closes.

Commands: `/model [provider/model]` (a picker; same API type only), `/provider [name]` (a picker of every provider, agents
first; it starts a **new session** on the one you choose, because a transcript cannot move between providers; `/resume`
goes back), `/resume [N]` (a picker), `/fork`, `/undo`,
`/trust`, `/help`, `/quit`. Ctrl+C interrupts a turn. Typing while the model works queues a message for its next call.

`~/.larik-rook/AGENTS.md` is always read. A project's `AGENTS.md` is repository content, so it loads only from a
folder you trusted with `trust` or `/trust`; trusting a folder does not trust its parents or subfolders.

Providers come from [catwalk](https://github.com/charmbracelet/catwalk) (embedded, offline): OpenAI Responses and
Chat Completions through `openai-go`, Anthropic Messages through `anthropic-sdk-go`. A different kind of provider,
Google's Antigravity agent `agy` over ACP and the Claude Code CLI, is described [below](#google-antigravity-agy-over-acp).

## Files

`~/.larik-rook/` (or `$LARIK_ROOK_HOME`): `auth.json` (0600), `config.json`, `sessions/<id>/` (transcript, meta, info,
outputs, snapshots list, `session.lock`, and `acp_session.json` or `claude_session.json` when agy or Claude Code is used), `snapshots/` (private git repos for undo), `mcp-out/`.

The model may edit `transcript.json` through bash; the edit is loaded before the next call. The last transcript the API
accepted is kept as `transcript.last_good.json`. If the API rejects an edited transcript, larik-rook restores that copy
and tells the model. This also holds across a restart: the unaccepted edit is remembered in `meta.json`, and the
recovery copy is not overwritten by it.

A command's output goes to `sessions/<id>/outputs/tNNN_cK.txt` (turn, call). The file keeps the first 32 MiB; beyond that
the start is on disk and the last `tool_output_max_chars` characters are still shown to the model, with a note of how
much was not saved.

## config.json

All keys are optional, but an unknown key is an error: larik-rook will not start, and names the key. This catches typos such
as `"sandbx"`, which would otherwise leave the protection you meant to turn on silently off.

```json
{
  "provider": "openai", "model": "", "reasoning_effort": "high",
  "bash_timeout_s": 120, "tool_output_max_chars": 40000, "max_turns": 1000, "max_cost_usd": null,
  "compaction": {"enabled": false, "threshold_tokens": null, "reserve_tokens": 16384, "keep_recent_tokens": 20000},
  "mcp_servers": {
    "files": {"command": "npx", "args": ["-y", "some-mcp-server"], "env": {"TOKEN": "${MY_TOKEN}"}},
    "docs":  {"url": "https://example.com/mcp", "headers": {"Authorization": "Bearer ${DOCS_TOKEN}"}}
  }
}
```

- **All keys** (defaults in brackets). `provider` ["openai"], `model` [""], `api_type` ["responses"; `responses`, `completions`
  or `messages`], `api_base` ["https://api.openai.com/v1"], `api_key_env` ["OPENAI_API_KEY"], `auth` ["auto"; `auto`, `chatgpt`,
  `api_key` or `none`], `stream` [true], `reasoning_effort` ["high"], `max_output_tokens` [unset], `workdir` [the current
  folder], `bash_timeout_s` [120], `tool_output_max_chars` [40000], `status_line` [true], `max_turns` [1000, per message],
  `max_cost_usd` [unset], `context_window` [from the catalog], `vision` [from the catalog], `request_extra` [none; extra
  fields added to every API request], `request_max_retries` [4], `compaction`, `sandbox`, `bash_env`, `mcp_servers`,
  `acp` (see the agy section), `claude` (see the Claude Code section).
- **`/model` and these settings.** `context_window` in config applies only to the model you started with: after `/model`,
  the new model's catalog window is used. `vision` in config is not reset, so a forced `true` or `false` stays in force for
  the model you switch to; after switching to a model with different image support, check `vision`.
- **Compaction** is a last resort: it summarizes older context once when a request would overflow the window. When there is
  nothing to cut at (one message and one huge result), or what is kept is itself bigger than the window, oversized texts are
  cut down instead: the head and tail stay, the middle goes, and the full text is saved in `outputs/cut-*.txt` for the
  model to read with bash. No model call is needed for that.
  `enabled: true` also compacts at the threshold. The full earlier conversation is archived under `outputs/`.
- **MCP servers** are only read from your own config, never from a repository. HTTP redirects are not followed.

## Limiting what the model can do (opt-in)

By default the model's `bash` runs with your full user permissions: no sandbox, no approval prompts. That is FreeHand's
design, and it means a mistake or a prompt injection can do whatever you can do. Two opt-in settings in `config.json`
narrow that on macOS. Neither is a security boundary against a determined attacker (see the limits below); for code you
do not trust, use a VM or container.

```json
"sandbox": {"mode": "project", "network": "all", "write": [], "deny_read": [], "allow_read": [], "allow_sockets": []},
"bash_env": {"mode": "filter", "allow": [], "deny": []}
```

- `sandbox.mode: "project"` runs the model's commands under Seatbelt (`sandbox-exec`). Writes are allowed only in the working
  folder, the session folder, temp folders, tool caches (`~/Library/Caches`, `~/.cache`, `~/.npm`, `~/go/pkg`, `~/.cargo`)
  and anything in `write`. `~/.larik-rook` itself is not writable, so the model cannot edit `config.json` or trust a folder.
  Reads are refused for `~/.ssh`, `~/.aws`, `~/.gnupg`, `~/.kube`, `~/.config/gh`, keychains, browser profiles, shell history
  and `auth.json`, plus `deny_read`; `allow_read` exempts one (say `~/.ssh` when you push over ssh). Unix sockets are refused
  (ssh-agent, the Docker socket) except `allow_sockets`. `network` is `all`, `local` (this machine only) or `none`; it
  does not affect the model API calls, which the harness makes. A bad value, a mistyped key, or `project` off macOS, stops
  larik-rook from starting rather than running unconfined. The model is told the limits in its first message.
- `sandbox.allow_agents: true` lets the agents agy and Claude Code be used while these limits are on. They run their
  own tools, which neither setting can confine; without this key, picking one (`--provider`, `/provider`) is refused.
- `bash_env.mode`: `inherit` (default), `filter` (drop names that look like credentials: `*KEY*`, `*TOKEN*`, `*SECRET*`,
  `*PASSWORD*`, `*AUTH*`, `AWS_*`, `OPENAI_*`, ...; `allow` exempts, `deny` adds) or `clean` (pass only PATH, HOME, locale and
  common toolchain variables, plus `allow`).
- Your own `!command` input is never confined; it is you.

Limits you should know: the kernel lets a process read the environment its parent started with, so a command can still
read secrets you exported before starting larik-rook (it lists their names at startup). Keep keys in `auth.json`
(`larik-rook login key NAME`) and the sandbox hides that file. A narrow `network` setting also stops `git push` and package
installs. Apple marks `sandbox-exec` deprecated, though it still works. The temp folders are writable, so a command can
leave files there.

## Google Antigravity (`agy`) over ACP

`"provider": "agy"` (or `--provider agy`) hands each turn to Google's Antigravity CLI through the Agent Client Protocol:
larik-rook starts `agy acp`, sends your message, streams what the agent says and shows the commands it runs. You need
`agy` installed and signed in (run `agy` once yourself); it signs in and bills on its own, so larik-rook asks for no key.

```json
{"provider": "agy", "model": "gemini-helium-high", "acp": {"permission": "ask"}}
```

`model` is optional (the agent's own choice); `/model` lists the agent's models. `acp` has `command` (default `agy`),
`args` (default `["acp"]`), `env`, and `permission`. Another ACP agent can be used with `"api_type": "acp"` and
`acp.command`.

Start it with `larik-rook --provider agy`, or from inside larik-rook with `/provider`. It does not appear in `/model` or
`larik-rook models`, which list model APIs; `larik-rook providers` lists the agents.

**This is a different mode.** The agent runs its own loop and its own tools; larik-rook's `bash` tool is not used.

- **What you keep:** sessions and `/resume` or `-c` (they reopen the same agent conversation), `/fork` (the copy starts
  a new agent conversation and is given a recap of the earlier messages), per-turn undo (the checkpoint is taken before
  the agent starts, and `/undo` restores what it changed), steering, `@image` attachments, the token meter and the
  context size (no cost: agy has no price here).
- **The sandbox does not apply.** It confines larik-rook's own `bash` tool, not an agent's tools. larik-rook refuses to
  start an agent while the sandbox or `bash_env` is on, rather than pretend, unless you accept that with
  `"sandbox": {"allow_agents": true}`; the limits then stay on for model providers, the agent runs unconfined, and you
  are told so (the `<sandbox>` note is not sent to it).
- **`bash_env` does apply, to the agent's environment.** With `filter` or `clean`, the agent process starts with the
  environment `bash_env` makes, so neither it nor the tools it runs inherit your other secrets. Its own sign-in variables
  are kept (`ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `CLAUDE_CODE_OAUTH_TOKEN` for Claude Code; `GEMINI_API_KEY`,
  `GOOGLE_API_KEY`, `GOOGLE_APPLICATION_CREDENTIALS` for agy); anything else it needs, such as Bedrock or Vertex credentials,
  goes in `bash_env.allow`. `bash_env.deny` wins. With `bash_env` off the agent inherits everything. The caveat below about
  the process table still holds. Claude Code adds its own `CLAUDE_CODE_MESSAGING_*` variables for its tools.
- **Also not applying:** compaction, editing `transcript.json` (it is not loaded back), `/rewind`, and the runtime prompt.
  `AGENTS.md` and skills are still sent in the first message.
- **Permissions.** The agent asks before it runs a command or edits a file. In the interface a list names the command:
  allow it once, deny it, or Esc (denies). With `-p` nobody can answer, so requests are denied unless you set
  `acp.permission` to `"allow"`, which approves everything and lets the agent act with your full permissions. `"deny"`
  refuses everything; `"ask"` is the default. The startup line says which applies.
- **Failure:** if the agent process ends, the next message starts it again and resumes the conversation.

## Claude Code CLI

`"provider": "claude-code"` (or `--provider claude-code`) hands each turn to your installed `claude` CLI. larik-rook runs
one `claude -p --input-format stream-json --output-format stream-json` process per session, sends your messages, streams
its text, shows the tools it runs, and answers its permission requests. Claude Code signs in and bills as it normally
does (your subscription or key); larik-rook asks for none.

```json
{"provider": "claude-code", "model": "sonnet", "claude": {"permission": "ask", "args": ["--add-dir", "../shared"]}}
```

`model` is optional (an alias such as `opus`, `sonnet`, `haiku`, or a full id); `/model` lists the aliases and switches the
running process. `claude` has `command` (default `claude`), `args` (extra arguments for it), `env` and `permission`.

It is the same kind of mode as agy: **the agent runs its own loop and tools**, so the points in the agy section apply here
too (what you keep, what does not apply, how permissions work, `-p` denies by default). What differs:

- **Cost is real.** Claude Code reports what each turn cost, and the meter shows the running total.
- **It is your normal Claude Code.** It reads your user and project settings, `CLAUDE.md` files, hooks, plugins and MCP
  servers as it does in a terminal, so those rules apply and can change what it does. Use `claude.args` (for example
  `--setting-sources`, `--permission-mode`) to narrow that.
- **Resume** is by Claude Code's own session id, kept in `claude_session.json`; if Claude Code no longer has that
  conversation, a new one starts with a recap of the earlier messages and you are told. `/fork` starts its own
  conversation the same way.
- **Version.** The stream-json messages are Claude Code's own protocol, not a published standard; this was built and
  checked against `claude` 2.1.352 and may need an update if a later version changes them.

## Credit

The design follows FreeHand (MIT, Microsoft); its compaction approach is in turn adapted from
[pi](https://github.com/badlogic/pi-mono) (MIT). This is a fresh implementation, not a copy of their code.

## License

MIT, see [LICENSE](LICENSE).
