# larik-rook

A Go port of the ideas in [microsoft/FreeHand](https://github.com/microsoft/FreeHand): an agent harness that leaves
the decisions to the model. One `bash` tool, a ~100-word runtime prompt, a context the model edits itself
(`transcript.json`), and a meter after every turn. No plan mode, todo tool, sub-agents or approval prompts.

> **No sandbox.** The model's commands run with your permissions and nothing asks first. Use a container or VM
> for code you do not trust.

## Use

```bash
go build -o bin/larik-rook ./cmd/larik-rook
larik-rook login                 # Sign in with ChatGPT (plan usage); or: login key OPENAI_API_KEY
larik-rook                       # interactive (Bubble Tea)
larik-rook -c                    # continue the newest session in this folder
larik-rook -p "fix the test"     # headless: activity on stderr, final reply on stdout
larik-rook models [provider]     # catwalk's catalog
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

Rewind: `/rewind`, or Esc twice on an empty input, lists your earlier messages. Choosing one takes the conversation back
to before it and puts the message in the input to edit. If that turn changed files you can restore them too (the turn
and every later one are taken back, around edits you made since, like `/undo`) or keep them as they are; the model is
told which. Rewind and `/undo` use the same snapshots, so a turn already undone is not undone twice.

Skills: a folder `~/.larik-rook/skills/<name>/SKILL.md` (a `---` header with `name` and `description`, then the
instructions) is listed to the model by name, description and path in the first message; it reads the file with bash
when a task matches, so an unused skill costs one line. A project's `.larik-rook/skills` loads only from a trusted
folder (`larik-rook trust`, `/trust`), like its AGENTS.md. You can also run one yourself: `/name [task]` in the
interface. `larik-rook skills` lists what a session here would offer.

Typing helps you along: `/` lists the commands (and `/model ` lists models), `@` searches files and folders under the
working folder (or complete a path like `@src/`), and `!cmd` runs a shell command yourself and tells the model what it
printed. ↑↓ choose, Tab completes, Enter accepts, Esc closes.

Commands: `/model [provider/model]` (a picker; same API type only), `/resume [N]` (a picker), `/fork`, `/undo`,
`/trust`, `/help`, `/quit`. Ctrl+C interrupts a turn. Typing while the model works queues a message for its next call.

`~/.larik-rook/AGENTS.md` is always read. A project's `AGENTS.md` is repository content, so it loads only from a
folder you trusted with `trust` or `/trust`; trusting a folder does not trust its parents or subfolders.

Providers come from [catwalk](https://github.com/charmbracelet/catwalk) (embedded, offline): OpenAI Responses and
Chat Completions through `openai-go`, Anthropic Messages through `anthropic-sdk-go`.

## Files

`~/.larik-rook/` (or `$LARIK_ROOK_HOME`): `auth.json` (0600), `config.json`, `sessions/<id>/` (transcript, meta, info,
outputs, snapshots list), `snapshots/` (private git repos for undo), `mcp-out/`.

## config.json

All keys are optional.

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

- **Compaction** is a last resort: it summarizes older context once when a request would overflow the window. When there is
  nothing to cut at (one message and one huge result), or what is kept is itself bigger than the window, oversized texts are
  cut down instead: the head and tail stay, the middle goes, and the full text is saved in `outputs/cut-*.txt` for the
  model to read with bash. No model call is needed for that.
  `enabled: true` also compacts at the threshold. The full earlier conversation is archived under `outputs/`.
- **MCP servers** are only read from your own config, never from a repository. HTTP redirects are not followed.

## Credit

The design follows FreeHand (MIT, Microsoft); its compaction approach is in turn adapted from
[pi](https://github.com/badlogic/pi-mono) (MIT). This is a fresh implementation, not a copy of their code.

## License

MIT, see [LICENSE](LICENSE).
