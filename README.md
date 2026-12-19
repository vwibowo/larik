# Larik


A terminal coding agent written in Go with a [Bubble Tea](https://github.com/charmbracelet/bubbletea) UI. It works with Anthropic, OpenAI, Google Gemini, and OpenAI-compatible endpoints including NVIDIA NIM, OpenRouter, Ollama, Groq, DeepSeek, xAI, Mistral, Together, and LM Studio. Models can call tools one step at a time or write short scripts that call them (see [Execution](#execution)).

## Quick start

New to Larik? [Your first ten minutes](docs/quickstart.md) is the short tour; the rest of this file is the reference.

On macOS or Linux, download a release, verify its checksum and install `larik` into `~/.local/bin`:

```bash
curl -fsSL https://raw.githubusercontent.com/vwibowo/larik/main/scripts/get-larik.sh | sh
```

Set `LARIK_VERSION` (for example `v0.7.0`) to pin a release, or `LARIK_INSTALL_DIR` to install elsewhere. On Windows, download the zip from the releases page.

To build from a checkout and install `larik` into `/usr/local/bin`:

```bash
./scripts/install.sh
```

The installer uses `sudo` when needed. Set `PREFIX` or `BINDIR` to install elsewhere, for example:

```bash
PREFIX="$HOME/.local" ./scripts/install.sh
```

To build without installing:

```bash
go build -o larik ./cmd/larik
```

```bash
export ANTHROPIC_API_KEY=...   # or OPENAI_API_KEY / GEMINI_API_KEY
./larik
```

After installation, run `larik` from any directory. Words after it start the session with that prompt (`larik "fix the failing test"`), and a built-in command runs as if typed: `larik /config` opens the settings.

The first time you run `larik` in a terminal with nothing configured, a setup wizard walks through connecting a model. It finds a running Ollama or LM Studio server and any API keys in your environment, tests the connection, lists the provider's models (with Ollama, it can also download a recommended model, or any model you name, with a progress bar), and saves your choice to `~/.config/larik/config.json` or private project settings under `~/.config/larik/projects/`. Run `/connect` at any time to add another provider.

With no `--model` and no saved default, Larik picks the default model of the first provider whose key is set:

| Key                 | Default model             |
| ------------------- | ------------------------- |
| `ANTHROPIC_API_KEY` | `anthropic/claude-opus-5` |
| `OPENAI_API_KEY`    | `openai/gpt-5.5`          |
| `GEMINI_API_KEY`    | `gemini/gemini-3.8-flash` |

```bash
./larik --model openai/gpt-5.5
./larik --model ollama/qwen3-coder
./larik --model openrouter/anthropic/claude-sonnet-5
./larik --tools raw_output,lsp                    # opt into Bash output recovery and language tools
./larik -p "summarize this repo"                  # headless, text output
./larik -p --output json --mode yolo "run tests"  # one JSON event per line
./larik -p --timeout 10m "refactor the parser"    # stop an unattended run after 10 minutes
./larik -p --trust-project "follow AGENTS.md"     # give the model this repo's AGENTS.md/CLAUDE.md for one run (see /trust)
./larik -p --output-schema schema.json "list the open TODOs"  # final answer as JSON matching the schema
./larik -c                                        # continue the last session here
./larik --resume 20260926-2358                    # resume by id prefix
./larik -c --fork                                 # branch the last session instead of appending
./larik sessions                                  # sessions from every project, with what each is doing
./larik desktop                                   # the same in a window of tiled panes
./larik serve                                     # HTTP + SSE API (currently unavailable; see Server mode)
./larik bench --models worker,anthropic/claude-haiku-4-5  # compare models on self-checking tasks (see Mixing cheap and strong models)
```

`--output-schema` takes a JSON Schema, inline or as a file path. The model is told the schema, and its final answer must be a JSON value that matches it. If it doesn't, the model is shown the validation error and gets two more tries; after that Larik exits with an error. Stdout then carries only the value, on one line, so it can be piped into `jq`. With `--output json`, the events stream as usual and end with `{"type":"structured_output","output":…}`. It works with every provider.

### ChatGPT plan (Codex models)

To use Codex models on your ChatGPT plan instead of an API key, run `/connect codex` (or pick "ChatGPT (Codex)" in the first-run wizard). larik opens the ChatGPT sign-in page in your browser and receives the result on `localhost:1455`, the same OAuth flow the Codex CLI uses. It keeps its own sign-in in `~/.config/larik/chatgpt-auth.json`, readable only by you, refreshes it before it expires, and never touches the Codex CLI's login. Sign out from `/providers` (select codex, press `d` twice).

To use a Claude subscription through the official CLI, [install Claude Code](https://code.claude.com/docs/en/getting-started) and sign in with `claude auth login`, then run `/connect claude-code-cli`. `/model` lists the models your Claude subscription can actually use, with the same names and descriptions Claude Code shows, and offers each one only the effort levels it accepts. larik asks the CLI itself, which answers from local state without starting a turn, sending a prompt, or spending tokens; only the model list is read from its reply. An older CLI that won't answer falls back to the rolling `sonnet`, `opus`, and `fable` aliases, and you can always enter a full model ID such as `claude-code-cli/claude-opus-5`. Claude Code reports which concrete model each name resolves to, so the context meter uses that model's real window — 200k for Haiku where Sonnet has 1M. Your turn stays attributed to the name you picked, and cost stays unreported because it bills your subscription rather than tokens. Larik checks the CLI version, required flags, and first-party sign-in. It leaves authentication with Claude Code and removes API-key and cloud-provider routing variables from inference child processes. Context compaction is managed by Claude Code, so Larik's `/compact` command is unavailable for this provider. `anthropic/<model>` remains the API-key provider; `claude-code-cli/<model>` runs Claude Code as the agent and routes tool calls through Larik's permission and hook checks.

For NVIDIA's hosted model catalog, run `/connect nvidia-nim` and enter a key, or set `NVIDIA_API_KEY`; for example, select an available `nvidia-nim/<model-id>` after connection. [NVIDIA's developer access](https://docs.api.nvidia.com/nim/docs/product) is for prototyping, research, development, and testing. Self-hosted NIM can use a custom OpenAI-compatible provider instead. Gemini and `anthropic/<model>` use API keys.

```bash
./larik --model codex/gpt-6-luna   # the fast, affordable one; good for testing
```

### Local models with Ollama

Ollama loads models with a small context window by default (4096 tokens), and Larik's system prompt and tool definitions alone use most of that. Larik talks to Ollama through its native chat API and asks for a 32768-token window (`num_ctx`), or the model's own maximum if that is smaller, so no server setting is needed.

A larger window uses more memory for the model's KV cache. To change it, set `context_length` for the provider in `~/.config/larik/config.json`:

```json
{ "providers": { "ollama": { "context_length": 65536 } } }
```

Larik reads back the window Ollama actually loaded, uses it for the context percentage and compaction, and warns when a request fills it. It also warns if the chosen model can't call tools. Small models such as `qwen3:4b` handle simple read/edit/test loops but can be unreliable with delegation.

**Tool calls written as text.** A local server that doesn't apply a model's tool template leaves the call in the reply, as `<tool_call>{"name": ..., "arguments": {...}}`, instead of returning it as a tool call. Larik recovers one rather than ending the turn on markup, never shows you the markup — the prose before it streams as usual, and nothing from the opening tag onward is displayed, even when the tag arrives split across chunks — and says that it did — the real fix is the server's configuration (llama.cpp's `--jinja`, vLLM's `--enable-auto-tool-choice`), so the notice names it. Only an explicitly delimited call whose name is a tool that was actually offered is recovered, so a model quoting an example, or discussing JSON, doesn't cause one to run; a recovered call goes through the same permission checks as any other. A reply that already carries a proper tool call is left alone. This applies to Ollama and OpenAI-compatible endpoints; the first-party APIs always return tool calls as tool calls. Ollama with Qwen3 converts them correctly, so you are unlikely to see this there.

### Local speech (STT and TTS)

Larik can transcribe and speak through a local command, with no server to keep running, or through any server that implements the OpenAI audio API. Both are independent from Larik's chat model.

Audio is disabled by default and is configured in your personal `~/.config/larik/config.json`. The simplest setup on macOS uses whisper.cpp for speech-to-text and the built-in `say` voice for text-to-speech:

```bash
brew install whisper-cpp ffmpeg
mkdir -p ~/models && curl -L -o ~/models/ggml-small.bin \
  https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-small.bin
```

```json
{
  "audio": {
    "enabled": true,
    "stt": { "command": "whisper-cli -m ~/models/ggml-small.bin -nt -np -l \"${LARIK_STT_LANGUAGE:-auto}\" -f", "language": "id" }
  }
}
```

A `command` replaces the endpoint for that direction. Larik runs it with `sh -c` and appends a temporary WAV path as the final argument, the same way it runs `record_command` and `play_command`:

- An **STT command** reads that 16 kHz mono WAV and prints the transcript on stdout (plain text, or a JSON object with a `text` field). `LARIK_STT_LANGUAGE` holds the current STT language, which `/stt-language` changes, or is empty. If the command exits non-zero, the end of its stderr is shown; a transcript of only markers such as `[BLANK_AUDIO]` counts as no speech. The model loads on every recording, which takes about half a second for whisper.cpp's `small` model on Apple Silicon.
- A **TTS command** reads the text on stdin and writes speech to that WAV path. `LARIK_TTS_VOICE` holds `tts.voice`.
- With no TTS `command` or `base_url`, macOS uses `say`, so `/speak` works without setup. Set `tts.voice` to any voice listed by `say -v '?'`. Other platforms need a TTS command or endpoint, such as `piper --model en_US-lessac-medium.onnx --output_file`.

Commands run as local processes. Only personal settings can configure them.

To keep a model loaded between recordings, run a server instead. Speech-to-text uses `POST /v1/audio/transcriptions` and text-to-speech uses `POST /v1/audio/speech`. Qwen3-ASR, whisper.cpp's `whisper-server` (started with `--inference-path /v1/audio/transcriptions`) and Speaches all provide STT. TTS needs a separate model such as Qwen3-TTS or Kokoro:

```json
{
  "audio": {
    "enabled": true,
    "stt": { "base_url": "http://127.0.0.1:8000/v1", "model": "Qwen3-ASR-1.7B", "language": "id" },
    "tts": { "base_url": "http://127.0.0.1:8001/v1", "model": "Qwen3-TTS-0.6B", "voice": "default" },
    "max_duration_seconds": 120,
    "auto_speak": false
  },
  "keybindings": { "record_audio": "ctrl+space" }
}
```

Press `ctrl+space` to start/stop recording. While the mic is active, the TUI temporarily replaces the composer with an animated, decorative equalizer, elapsed time, and the stop-key hint (the bars do not measure actual microphone volume). Your draft is preserved; typing and pasting into the hidden composer are paused until transcription finishes and the composer returns. The transcript is inserted into the composer for review. Set the optional STT `language` to an ISO-639-1 code such as `id` to guide language detection and transcription; compatible servers that return a JSON transcription object are normalized to its `text` field. Use `/stt-language id` or `/stt-language en` to switch between Indonesian and English, or `/stt-language auto` to clear it and let the model detect the language; `/stt-language` shows the current setting. Use `/speak` to synthesize the latest assistant reply, or `/speak some text` for explicit text. Set `auto_speak` to `true` to play every completed top-level reply. Recording uses `ffmpeg` by default (macOS uses AVFoundation; Linux uses PulseAudio), and playback uses `afplay` on macOS or `ffplay` on Linux. Set `record_command` or `play_command` when your platform uses different commands; Larik appends the temporary WAV path as the final shell argument.

For an endpoint that requires authentication, set `api_key` directly in personal settings or prefer `api_key_env` with an environment-variable name such as `LOCAL_AUDIO_API_KEY`; then export that variable before starting Larik. Omit both for an unauthenticated local server. `max_duration_seconds` limits how long one recording can run (the default is 120 seconds). Only personal settings can enable audio because it accesses the microphone, launches local processes, and sends recordings to the configured endpoint. A shared project settings file may disable it but cannot enable or configure it.

### Mixing cheap and strong models

An agent spends most of its tokens reading: searching files, re-reading context, running routine edits. Those don't need your best model. Larik lets the main agent plan and review on a strong model while subagents do the volume work on cheap ones, across providers.

Run `/routing` to set it up. The wizard lists the models of every provider you've connected, with prices, and offers presets:

- **Balanced:** your current model stays in charge; the cheapest capable models it finds become `worker` and `explore`, and your current model becomes `smart`.
- **Cheapest:** the lowest-priced capable models for every role.
- **Local and plan first:** Ollama, LM Studio or your ChatGPT plan before paid APIs.

Then you can adjust each role, add fallbacks and set a budget. The result is saved as plain settings, for example for a student with a small Anthropic budget, a free Gemini key and Ollama:

```json
{
  "model": "anthropic/claude-sonnet-5",
  "roles": {
    "worker": "ollama/qwen3-coder",
    "explore": "gemini/gemini-3.8-flash"
  },
  "fallbacks": {
    "worker": ["gemini/gemini-3.8-flash"],
    "explore": ["anthropic/claude-haiku-4-5"]
  },
  "budget": { "session_usd": 2.0, "warn_at": 0.8 }
}
```

- **Roles:** `worker` is meant for build tasks, `explore` for research tasks, `smart` for hard subproblems, and `compact` summarizes the conversation when the context fills. An unset role uses the main model, so nothing changes until you set one. You can add roles of your own and use them in `--model`, `/model` and a task's `model`.
- **Per task:** a task runs on the main model unless the main agent names a role (or a `provider/model`) as the task's `model`. Subagent rows show the model each task ran on.
- **Fallbacks:** when a model fails before answering with a rate limit, an exhausted quota, an auth problem, an outage or no response at all (see `stall_timeout`), Larik switches to the next model in its list and says so. It never switches once output has started. A model that failed is left alone for a minute (rate limits, server errors) or ten (a missing model, a bad key, no credit, a stopped server), so later requests don't pay for the same failure. Useful with free tiers that run out mid-session. Fallbacks can be keyed by role or by `provider/model`.
- **Keeping cheap models on a leash:** small and mid-size models sometimes lose the thread. They create stray files, "clean up" by deleting things, or repeat one command forever. Three safeguards cover this for every task:
  - Research tasks are read-only, and build tasks always edit their own git worktree (see [Subagents](#subagents)). Their edits come back as a diff for the main agent to review and integrate, so a bad run never touches your checkout.
  - `tasks.max_turns` caps every task (default 100).
  - Every subagent is stopped when it repeats the same tool call with the same result 4 times within 8 turns. The main agent is told the subagent got stuck and to check its changes. The main agent itself isn't stopped this way, since you can see it and interrupt it.

- **Budget:** Larik warns once at `warn_at` (default 80%) and stops before the next request once the session, subagents included, has spent `session_usd`. Raise it with `/routing budget=5`. Local and plan-included models count as free, so `session_tokens` (`/routing tokens=2000000`) caps them too: it counts every token the session and its subagents sent and received, cache reads included, warns at the same fraction and stops before the next request. These checks also apply before compaction, overflow retries and Claude Code CLI runtime passes; runtime usage is retained on resume. Caps are admission limits, not reservations: requests already in flight, concurrent subagents, or a whole CLI-runtime pass can overshoot before usage is reported. A shared project file can lower either cap but never raise it.
- **Comparing models before you trust one:** `larik bench --models worker,anthropic/claude-haiku-4-5,ollama/qwen3-coder` runs small, self-checking tasks against each model in its own throwaway directory, then reports pass/fail, cost, time, tokens, peak context, malformed tool calls and runs that stopped without finishing — no separate judge model. Coding tasks use `go test` or an exact expected file. Three of them have a shortcut — a change that makes the visible test pass without doing what was asked — and are checked by tests the model never sees: `fix-without-overfitting` (a one-case test that a +1 satisfies), `fix-at-the-source` (a parser bug that surfaces in one of its callers, where a local workaround is shortest) and `follow-conventions` (an easy fix, where the project's `AGENTS.md` also asks for a changelog entry the prompt doesn't mention). They are where models and harness variants differ when the easy tasks all pass. The `persistent-script-state` task requires `hybrid` and `code` models to carry an aggregate through `store` and `load` in two separate scripts (and has an ordinary-tools fallback), so persistent script state is measured rather than only unit-tested. The `compaction-retention` task forces a fixed synthetic project conversation through compaction, mechanically checks ten decisions, identifiers, constraints and next steps in the summary, then requires an exact JSON recovery answer from the compacted context; its row also reports retained facts and estimated context freed. It deliberately sends the same input to every model, so it compares summary quality rather than behavior at each model's different context-window limit. Select it alone with `--tasks compaction-retention`; in `--models`, `main` means the configured primary model, alongside roles such as `compact` and `worker`. Every run also counts the calls the model formed so badly they never reached a tool — truncated or unparseable arguments, arguments a tool's schema rejects, a tool that doesn't exist — broken down by kind, with the share of all calls in the per-model summary. A pass rate hides this: a model that fumbles a third of its calls and retries still passes, only slower and for more tokens. A call the tool actually ran, or that a permission check refused, is not counted — the metric measures the model, not the task.

Alongside it, runs the model ended by talking instead of acting are reported as "stopped without finishing", or "answered without calling a tool" when it made no call at all. This is the other way tool calling fails, and the more common one: the model never commits to a call rather than emitting a broken one. The two counts are independent, and a weak model often shows nothing malformed while failing every run this way. A passing run also ends in prose — that is how an agent reports it is done — so only unfinished work counts, and a timeout, the turn cap or the loop guard are not counted at all, since none of them is the model choosing to stop. `--as worker` exercises a worker role, `--harness none,./terse,./strict` compares harness variants — directories laid out like `~/.config/larik`, whose `AGENTS.md` becomes the global instructions and whose `skills/` supplies the skills index when selected, so you can test a prompt or skill change before adopting it (`none` is the default empty one and `personal` your own instructions and skills; rows are named after each directory), `--as worker` runs each task the way that role's subagent runs it — its agent prompt and only its tools — so you see how a cheap model does in the job it will actually have, and `--context full,minimal` compares the `minimal` setting against the full one (pair it with `--harness personal` for the difference to show). Under `--as`, a minimal-context subagent gets neither the harness's instructions nor its skills index, so those rows run the same prompt under every harness and are marked `unseen`: compare harnesses on the full rows, and read the minimal ones as how much runs vary on their own. `--as explore` runs only the tasks a read-only agent can answer in its reply. `--runs 3` repeats each task and adds a table of medians and ranges, and `--keep-failed` keeps a failed run's directory with its transcript and every tool call (scripts' included) so you can see why. A run that ended on an error, such as a rate limit or a provider outage, shows the provider's message, and its kept transcript ends with it. Use it to see whether a role you're about to add is actually good enough, not just cheap, with the same [Bash interface](#execution). See `larik bench -h`.
- **Compaction:** the `compact` role is usually best left unset. With prompt caching, the main model re-reads the conversation at the cache price (for Opus, $0.50 per million tokens), which can cost less than a cheap model reading it all uncached.
- **Measuring the result:** `/cost` reports delegated task count, the subagents' token and cost share, and—when prices are known—an estimated saving from pricing the same tokens on the main model. That estimate is directional: a direct run might use a different number of tokens because each subagent starts with a fresh context and the main model must review its result. Delegating one read or one tiny edit can cost more; broad searches and repetitive work are where routing usually pays off.
- **Quick edits:** `/routing worker=groq/llama-4-scout`, `/routing explore=` (back to the main model), `/routing budget=` (no cap), `/routing tokens=` (no token cap).

## Keys and commands

The input row fills the terminal width, stays at the bottom, and grows up to ten lines as you type. The conversation scrolls above it with Page Up/Down, the mouse wheel, or Ctrl+Home/End on an empty input. Larik uses the terminal's alternate screen and captures the mouse for wheel scrolling, so to select text hold Shift while dragging (Option in iTerm2 and Terminal.app), or turn **Mouse scrolling** off in `/config` to select normally and scroll with Page Up/Down. `/copy` copies the last reply, as Markdown, to the clipboard. On exit it prints the session ID to resume with `larik --resume <id>`. In-session pickers and settings panels open just above the input and leave recent messages visible; use Ctrl+Page Up/Down or the mouse wheel over a panel to scroll panel content when it does not fit. Edit and file-write previews use syntax highlighting when the file type is recognized. Your own prompts sit in a rounded frame with a teal bar down their left edge, so they stand out from the model's replies. Click a prompt to open a menu for it: **Copy** puts it on the clipboard, **Fork** branches into a new session that keeps that turn and its reply, and **Rewind** does what `/rewind` does for it. `/prompt [n]` opens the same menu from the keyboard.

`enter` sends. `shift+enter`, `alt+enter` or `ctrl+j` adds a newline. `esc` interrupts the current turn. `F2` or `/info` toggles the session sidebar: the agents at work, MCP servers that are connected or need attention, language servers that are running or failed, and the skills used this session, each in its own section. The **Agents** section lists each subagent running in parallel with the model it runs on (amber while one waits for your answer), and when none is running it shows the routing a delegated task would take, marking a role that runs in a worktree with `⎇` and one on a minimal context with `▽`. The column is narrow, so a long `provider/model` spec loses its provider prefix before its model name. It stays open while you type and while a turn runs, and becomes a popup on narrow terminals. The model, effort and permission mode stay in the footer, along with the session's tool add-ons (`tools lsp,mcp`, or `tools none` when the model has only bash, task, context and ask_user). Add-ons are fixed when a session starts: use `larik --tools`, `/new <add-ons>` or `/fork <add-ons>` to change them. On a narrow terminal the footer drops key hints first, then the provider, then the add-ons. While a multi-step task is in progress, its checklist floats at the top right (or moves into the sidebar); the completed checklist is added to the conversation. `shift+tab` cycles and saves the permission mode. `alt+p` opens the model picker. `ctrl+o` expands or collapses every tool card and switches thinking between a one-line summary ("Thought for 14s") and the full text. `?` on an empty prompt shows every shortcut. Typing `/` opens the command palette: keep typing to filter, `↑/↓` to choose, `tab` to complete, `enter` to run, `esc` to close. Typing `/config ` keeps the palette open with searchable key/value suggestions; settings managed by a dedicated editor are available in the `/config` panel and as their own suggested slash commands. `ctrl+c` clears the input, interrupts, or (pressed twice) quits.

### Vim mode

`/vim` (or **Editor mode** in `/config`, saved as `"editor_mode": "vim"`) edits the prompt vim-style. Each prompt starts in insert mode, where typing works as usual; `esc` switches to normal mode, and the footer shows which one you're in. While a turn runs, `esc` on an empty prompt still interrupts.

Normal mode supports:

- **Moving:** `h j k l`, `w b e` and `W B E`, `0 ^ $`, `gg G` (with a count, a line number), `f F t T` with `;` and `,`. `k` on the first line and `j` on the last recall prompt history, like the arrow keys.
- **Operators:** `d`, `c` and `y` with any motion, doubled for whole lines (`dd`, `cc`, `yy`), or with a text object: `iw aw`, `iW aW`, quotes (`i" a" i' a'`) and brackets (`i( a( ib`, `i[`, `i{ iB`, `i<`).
- **Editing:** `x X D C s S r ~ J`, `p P` to put what was deleted or yanked, `u` to undo, `.` to repeat the last change, including text typed after it. Counts work: `3w`, `2dd`, `d2w`.
- **Entering insert mode:** `i a I A o O`.

`enter` sends the prompt from either mode, and `ctrl+` shortcuts keep working. Searching (`/`, `?`), visual mode, marks, macros and named registers aren't supported.

### Rebinding keys

`keybindings` maps an action to a key or a list of keys, replacing that action's defaults. Use `/keybindings` or **Keybindings** in `/config` to edit comma-separated key names, unbind an action, or restore its defaults; changes apply immediately. An empty list unbinds it:

```json
{
  "keybindings": {
    "external_editor": "ctrl+e",
    "toggle_thinking": ["ctrl+t", "ctrl+o"],
    "paste_image": []
  }
}
```

Actions and their defaults: `submit` (enter), `newline` (shift+enter, alt+enter, ctrl+j), `interrupt` (esc), `quit` (ctrl+d on an empty input), `history_search` (ctrl+r), `external_editor` (ctrl+g), `paste_image` (ctrl+v), `record_audio` (ctrl+space), `cycle_mode` (shift+tab), `view_diff` (f4), `toggle_thinking` (ctrl+o), `model_picker` (alt+p), `shortcuts` (?), `scroll_up` (pgup), `scroll_down` (pgdown), `scroll_top` (ctrl+home), `scroll_bottom` (ctrl+end). Keys are written as Bubble Tea names them: `ctrl+`, `alt+`, `shift+` and `super+` in front of a character or `enter`, `tab`, `esc`, `space`, `up`, `pgup`, `f5` and so on. A key you give one action is taken from whichever action had it by default. `ctrl+c` can't be rebound, and a plain character can't be bound (it would stop you typing it) except to `shortcuts`. Keys inside pickers and permission prompts stay as they are. The banner lists entries that couldn't apply, and `?` and the hints across the interface show the keys as bound. Shared `.larik/settings.json` files can't rebind keys.

### Footer colors

The footer uses [CharmTone](https://github.com/charmbracelet/tone) colors for permission mode, effort, and budget alerts.

| Item | Color |
|---|---|
| Mode `default` | a neutral pill |
| Mode `plan` (read-only) | a blue pill |
| Mode `accept edits` | a violet pill |
| Mode `auto` | a green pill |
| Mode `yolo` | a red pill |
| Effort `low` … `max` | a ramp from violet to pink that gets brighter, with a bar (`▂ ▃ ▅ ▆ █`) that grows |
| Cost | hidden, unless a session budget is set and spending reaches its warning threshold: then it reads `$1.70/$2.00`, amber, and red at the cap |

The composer's border takes the mode's color too (amber for a `!` shell command). Violet is kept for Larik's own chrome: the model marker, headings, the gutter beside your prompts and the spinner, a row of blocks the violet-to-pink gradient runs along. A subagent that is waiting for a permission answer is shown in amber.

### Status line

`status_line` adds a command's output to the left side of the footer while keeping Larik's model and other safety information on the right. Context usage is available in `/info` and the status command's JSON input, but not in the built-in footer because its estimate can be misinterpreted. The permission mode stays at the start. Use `/statusline` or **Custom status line** in `/config` to edit the command and refresh interval, test a preview with current session data, or disable it:

```json
{ "status_line": { "type": "command", "command": "~/.config/larik/status.sh" } }
```

The command gets the session's state as JSON on stdin, in the form Claude Code gives its `statusLine` command, so the same scripts work. The payload includes `session_id`, `transcript_path`, `cwd`, `model.id`, `model.display_name`, `workspace.current_dir`, `version`, `cost.total_cost_usd`, and `context_window` (`context_window_size`, `used_tokens`, `used_percentage`). Larik's own fields are under `larik`: `provider`, `effort`, `permission_mode`, `background_tasks`, `turn_running`, `activity`, `active_tool` and `tool_addons` (the session's tool add-ons, such as `["lsp", "mcp"]`; empty when the model has only the core tools). Set `refresh_interval_ms` from 300 to 60000 to poll for external changes or simple animation (default 1000). Claude Code's `statusLine` key is read too. Up to three lines of output are shown, with their ANSI colors. The command runs in the project directory when that state changes and is polled at the configured interval (default 1 second; minimum 300 ms); each run is stopped after 5 seconds. If it fails, the default footer stays and the error is shown once. It runs a command, so it's honored only from personal settings. For example:

```sh
#!/bin/sh
cat >/dev/null # consume the session JSON
git_status=$(git status --short 2>/dev/null | paste -sd ' ' -)
[ -n "$git_status" ] || git_status=clean
commit=$(git log -1 --format=%s 2>/dev/null || echo 'no commit')
printf 'git: %.100s\nHEAD: %.100s\n' "$git_status" "$commit"
```

### Custom sidebar

The right-hand `/info` sidebar can show your own live information below Larik's built-in sections. Use `/sidebar-config` or **Custom sidebar** in `/config` to edit, preview, or disable its personal command. It receives the same session JSON as `status_line`, including `larik.activity` (`idle`, `thinking`, `working` or `responding`), `larik.active_tool`, `larik.turn_running` and `larik.background_tasks`. Its output is shown as plain display content (up to 12 lines); it is refreshed while the sidebar is open, when session state changes, and at the poll interval. This is for information and visual status—not interactive tools. Use MCP or built-in tools to add actions.

```json
{
  "sidebar": {
    "type": "command",
    "command": "~/.config/larik/sidebar.sh",
    "refresh_interval_ms": 1000
  }
}
```

For example, show the current activity and the changed paths in the sidebar (the footer example above shows a compact Git summary and the HEAD commit subject):

```sh
#!/bin/sh
in=$(cat)
activity=$(printf '%s' "$in" | jq -r .larik.activity)
case "$activity" in
  working|responding) frame='◐' ;;
  thinking) frame='◓' ;;
  *) frame='○' ;;
esac
printf '%s Activity: %s\n' "$frame" "$activity"
changes=$(git status --short 2>/dev/null)
if [ -n "$changes" ]; then
  printf 'Git status\n%s\n' "$changes"
else
  printf 'Git status: clean\n'
fi
```

`refresh_interval_ms` may be set from 300 to 60000; the default is 1000. Both custom commands are executed only from personal config, never from shared project settings. The footer command adds Git state to the left while Larik keeps its built-in session information on the right.

### Composer

- **`@` mentions.** Typing `@` opens a file picker over the project (it follows `.gitignore` in a git repository). `↑/↓` chooses, `tab` or `enter` inserts, and picking a folder lets you go into it. When you send the prompt, each `@path` is attached. A file is attached with line numbers and counts as read, so the model can edit it straight away. `@path#L10-40` attaches only those lines, `@folder/` attaches a listing, and `@image.png` (also `.jpg`, `.gif`, `.webp`, up to 5 MB) attaches the image for vision models. `@spec.pdf` (up to 32 MB) attaches the PDF whole, so the model reads its layout, tables and figures rather than text pulled out of it — on Anthropic, OpenAI and Gemini, whose APIs take a document; any other provider is told you instead of being sent a request it would reject. Larik counts the pages so the context meter can account for one, and a PDF costs roughly a page of text plus a picture of it per page, so a long one is expensive. Switching to a model that can't read documents keeps the conversation working: the PDF is dropped from later requests and the model sees only the note that it was there. Quote paths with spaces: `@"my notes.md"`. A mention that isn't a real path stays as text, deny rules for `read` still apply, and `/rewind` and the session list show the prompt as you typed it. Mentions also work in `larik -p` prompts. Attach images or documents explicitly when the model needs their native content; Bash can inspect files and extract text.
- **Dropped files.** Pasting or dragging a file's absolute path into the terminal inserts it as an `@` mention.
- **Pasted images.** A terminal can only paste text, so `ctrl+v` reads an image from the system clipboard instead, such as a screenshot. Larik saves it under the data directory (`pastes/`, readable only by you, deleted after 7 days) and inserts it as an `@` mention, so it is attached like any `@image.png`. Images over 5 MB, or longer than 2000 pixels, are scaled down and sent as JPEG. On macOS this needs nothing extra; on Linux it uses `wl-paste` (Wayland) or `xclip` (X11).
- **`!` shell commands.** A prompt starting with `!` runs the command directly and shows its output. The input border turns yellow while you type one. The command runs with your account’s access. Larik checks `bash` deny rules. Its output is sent to the model with your next prompt. `esc` or `ctrl+c` stops it.
- **History.** `↑` on the first line recalls earlier prompts for this project, and `↓` goes back toward your draft. `ctrl+r` searches them. History is kept in the data directory under `history/`, up to 500 entries per project.
- **`ctrl+g`** opens the prompt in `$VISUAL` or `$EDITOR` (falling back to `vi`). The text you save becomes the prompt.
- **Prompt suggestions.** When a turn ends normally, Larik asks the model what you are likely to type next and shows it as dim text in the empty input, for example `run the tests  (tab to use)`. `tab` puts it in the input so you can edit or send it; typing anything else ignores it. The request reuses the conversation's cached prompt, so it costs a cache read and a few output tokens; its spend counts toward `/cost` and the session budget but not the context meter. It is skipped after an interrupted or failed turn, when prompts are queued, once a budget is spent, and on the Claude Code CLI runtime. Turn it off with the `prompt_suggestions` setting. If you bind `tab` to an action in `keybindings`, that binding wins.

| Command                                          | What it does                                                                                                                                                                                                                                                             |
| ------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `/model [provider/model]`                        | Pick or switch models and reasoning effort (←/→); saves them as defaults for future launches                                                                                                                                                                             |
| `/models-config`                                 | Add, edit or delete personal model catalog overrides (also in `/config`); `/model` remains the model picker |
| `/connect [provider]`                            | Setup wizard: choose a provider, connect it, pick a model, save                                                                                                                                                                                                          |
| `/providers`                                     | Connected or detected providers with status, plus a NVIDIA NIM connect shortcut; `enter` edit/connect, `t` test, `d` remove, `a` add                                                                                                                                     |
| `/routing [role=provider/model]`                 | Setup wizard for cheaper role models, fallbacks and a session budget; `/routing show` lists them                                                                                                                                                  |
| `/keys`                                          | Keyboard shortcuts (also `?` on an empty prompt)                                                                                                                                                                                                                         |
| `/info`                                          | Session sidebar: project and Git changes, session token/cost/context use, current-turn model/tool timings, tasks, agents, MCP/LSP and skills (also F2). Provider account quota/reset windows are not currently available.                                                                                                                                                                            |
| `/config [key=value]`                            | Search every setting, see its current value, and change it with a native control or editor. Typing `/config ` suggests simple values and nested editor sections. Saved to personal settings; changes that need a fresh model context ask before clearing it |
| `/theme [auto\|dark\|light\|scheme]`            | Color theme; `auto` follows the terminal's background, or the name of an installed iTerm2 scheme. Moving through the list previews each one                                                                                                                               |
| `/effort [low…max\|default]`                     | Set and save the default reasoning effort                                                                                                                                                                                                                                |
| `/mode [build\|plan\|chat\|yolo]` | Pick and save the default permission mode from a list (`1`–`4`), or set it directly                                                                                                                                                                                     |
| `/sampling [temp=.. top_p=.. top_k=..\|default\|none]` | Show or set the decoding parameters for the model you are using, saved for that model; `default` removes it, `none` sends none. See [Sampling](#sampling) |
| `/diff`                                          | Review this session's file changes turn by turn, and reject hunks (see [Reviewing changes](#reviewing-changes)) |
| `/undo`                                          | Revert the file changes of the last turn that made any: edits by the file tools, and in a git repository what `bash` commands changed (files git ignores aren't covered, nor are MCP side effects). See [Undo](#undo)                                                  |
| `/compact`                                       | Summarize the conversation to free context                                                                                                                                                                                                                               |
| `/clear`                                         | Fresh context in the same session; also clears the transcript view, and reloads `AGENTS.md`/`CLAUDE.md`, skills and newly approved MCP servers                                                                                                      |
| `/reload`                                        | Confirm, rebuild app services from current configuration, and start a fresh model context while keeping the saved session transcript                                                                                                                                    |
| `/init [focus]`                                  | Study the project and write `AGENTS.md`, or improve the `AGENTS.md` or `CLAUDE.md` it has; works with `-p` too. Applies from the next fresh context                                                                                                                      |
| `/export [file]`                                 | Save the whole session as Markdown (prompts, replies, tool calls and capped results; no thinking or attached file contents). Default `larik-<session>.md` here; never overwrites                                                                                         |
| `/copy`                                          | Copy the last reply, as Markdown, to the clipboard (natively and through the terminal, so it works over SSH)                                                                                                                                                             |
| `/speak [text]`                                  | Synthesize and play the latest assistant reply, or the supplied text, with the local TTS service                                                                                                                                                                      |
| `/stt-language [id\|en\|auto]`                   | Show or save the speech-to-text language; use `id` for Indonesian, `en` for English, or `auto` to detect it                                                                                                                                                              |
| `/review [PR\|branch\|range] [focus]`             | Review code changes for bugs and report findings, without editing. With no argument: your uncommitted changes, or this branch's commits when the tree is clean. See [Reviewing changes](#reviewing-changes)                                                              |
| `/security-review [PR\|branch\|range] [focus]`    | The same, looking for security vulnerabilities the changes introduce                                                                                                                                                                                                     |
| `/vim`                                           | Switch vim editing of the prompt on or off; see [Vim mode](#vim-mode)                                                                                                                                                                                                    |
| `/debug [on\|off]`                               | Record this session for review: requests as sent, responses, raw HTTP, tools and timing; see [Debug mode and traces](#debug-mode-and-traces)                                                                                                                             |
| `/trace [external]`                               | Open the recorded trace in the system browser: a timeline, every request as sent, the raw HTTP exchanges, and each request and tool call                                                                                                                                                                    |
| `/cost`                                          | Usage, cost, and estimated context freed by compaction; split by model when more than one was used                                                                                                                                                                        |
| `/context`                                       | Map of what is filling the context window, by prompts, replies, tools, images and attachments, with the largest tool results. Shares are estimates; the total is the provider's |
| `/timeline`                                      | When the model, tools and each subagent ran in this conversation since Larik started, with the slowest calls and what the session cost. Long pauses are cut short. Earlier runs of a resumed session aren't included |
| `/sessions`                                      | Choose a session from a searchable, scrolling list (`✓ current`, `⑂` branch)                                                                                                                                                                                             |
| `/resume [id]`                                   | Open the session picker, or switch by ID (a unique prefix is enough; an archived session comes back)                                                                                                                                                                     |
| `/rename [name]`                                 | Name this session, as `/sessions`, `larik --list` and `larik desktop` show it; with no name it goes by its first prompt again                                                                                                                                            |
| `/new [tools]` | Start a new session with an optional comma-separated [tool selection](#session-tools). |
| `/fork [tools]` | Branch the conversation with the same tools or a new comma-separated [tool selection](#session-tools). |
| `/rewind [n] [files\|keep]`                      | List prompts from this run, or branch off just before prompt `n` with it back in the input to edit. If files changed since that prompt it asks whether to restore them too; `files` restores without asking, `keep` leaves them                                                      |
| `/prompt [n]`                                    | Open the menu for prompt `n` (numbered as `/rewind` lists them; default: the last): Copy it, Fork after its reply, or Rewind to before it. Clicking a prompt opens the same menu                                                                                      |
| `/mcp`                                           | MCP server status and tools                                                                                                                                                                                                                                              |
| `/mcp approve <name>`                            | Allow a project-defined MCP server to start                                                                                                                                                                                                                              |
| `/hooks`                                         | List configured hooks                                                                                                                                                                                                                                                    |
| `/hooks approve`                                 | Allow the project's shared hooks to run                                                                                                                                                                                                                                  |
| `/trust [on\|off]`                               | Show whether this folder is trusted, or trust or decline it. Only trusted folders give their `AGENTS.md`/`CLAUDE.md` and project skills to the model. Saved in private project settings |
| `/hooks-config`                                  | Edit trusted personal lifecycle hooks; reload to apply |
| `/skills`                                        | List skills                                                                                                                                                                                                                                                              |
| `/memory [add <text> \| show <name> \| delete <name>]` | List the notes Larik remembers across sessions, or add, read or delete one. See [Memory](#memory)                                                                                                                                                                  |
| `/db`                                             | Open the read-only Database Manager in Larik Desktop |
| `/lsp`                                           | Language servers and status                                                                                                                                                                                                                                              |
| `/lsp-config`                                    | Edit personal language servers and built-in enable/disable switches; reload to apply |
| `/mcp-config`                                    | Edit named personal MCP servers; reload to apply |
| `/tasks` / `/tasks show <id>` / `/tasks stop <id>` | Background subagent tasks; read one's result or cancel one                                                                                                                                                                                                               |
| `/worktrees` / `/worktrees remove [--force] <branch\|all>` | Git worktrees kept by isolated subagents. Removal skips the worktree this session or a running task uses; without `--force` it removes only worktrees with no uncommitted changes or unmerged commits, and `all` reports what it kept                                    |
| `/web-search-config` / `/stt-config` / `/tts-config` | Edit personal search and speech endpoints or commands (masked secrets; reload to apply) |
| `/<skill-name> [args]`                           | Run a skill                                                                                                                                                                                                                                                              |

CLI flags such as `--model`, `--effort`, and `--mode` override saved defaults for that launch without changing the config file.

### Branches

A branch is a new session file that starts with a copy of another session's messages and records which session it came from (`fork_of`). The original is never modified, so you can go back to it with `/resume`. Branches can only start before a prompt or at the end, never in the middle of a tool call. Each branch reports only its own token spend. `/rewind` can also put files back: when the checkpoints show files changed since the prompt you rewind to, it lists them and asks whether to restore them before branching (the original session keeps its own checkpoints, so `/resume` plus `/undo` still works there). `/fork` never touches files.

From the command line, `larik -c --fork` or `larik --resume <id> --fork` continues in a new branch instead of appending to the old session.

`larik sessions` lists sessions from every project, newest project first. Sessions are grouped by the directory they ran in, with subfolders and git worktrees under their repository. Each session shows what it is doing now: `working`, `blocked` (waiting for a permission or an answer), `done`, `error` or `idle`. The TUI, `-p` and `larik serve` keep that in a small status file beside each session, and a session whose process has exited stops showing as working or blocked. Projects under the system temp folder are left out unless you pass `--all`; `--limit n` changes how many sessions show per project (5 by default, 0 for all), and `--json` prints the whole index for scripts.

`larik desktop` opens the pane-based Larik Desktop app. Each tab can contain terminal, browser, Files, and Database panes; the layout and pane choices return when the app reopens. Terminal sessions run in a local server, owned by a background service on macOS, and keep running after a normal Quit. After a computer restart, Desktop recreates shells in their saved directories and resumes interrupted Larik conversations in their panes from their saved transcripts. It also restarts Claude Code (`claude --continue`), Codex (`codex resume --last`), and programs that report how to restart them over OSC 7577 (the [Program Resume Protocol](https://www.superlogical.com/rex/docs/build/program-resume)). Other running programs and terminal scrollback cannot survive a restart. `larik desktop --install` creates a **Larik Desktop** launcher in `~/Applications` on macOS or the applications menu on Linux. `--uninstall` removes that launcher. The Activity view (⇧⌘A) lists which panes are waiting on you, need a look, are working, or are done. Reopen Closed Pane (⇧⌘T) brings back a closed pane or tab with its terminals still running, for one minute by default (Settings › Workspace › Undo Close). Closing the window leaves Desktop in the menu bar or system tray, listing agents that wait on you and notifying you; Quit ends it. The machine name in the title bar switches the window to another machine reached over SSH, with larik installed there; see [docs/desktop.md](docs/desktop.md#other-machines).

`/db` in the TUI and `larik desktop open --database [dir]` open a Database pane in the running app. They fill a focused empty pane or split beside the focused pane. If the window is closed, start `larik desktop` first. `larik desktop cleanup-classic` reports obsolete classic hooks, skills, app launcher, and host. Use `--apply` to remove verified Larik-managed items; an active classic host also requires `--force-host`. Classic layouts, browser data, and connection files stay on disk. See [the Desktop guide](docs/desktop.md).

`larik desktop control` is a JSON CLI for agents and scripts to use Desktop's terminal, browser, Files, and Database panes. Use `workspace list`, `pane open <kind>`, `pane <id> <action>`, and `events` to follow what changes; the older control command forms have been removed. An agent can start another in its own pane with `pane open terminal --run CMD` and supervise it with `pane <id> status` and `pane <id> wait`. Each agent integration gets a revocable grant in Desktop, and database profiles still need agent access enabled. Workspaces, listed in the sidebar, are task boards for an AI team, one for each project folder you make one for; they stay until you delete them. You give a Workspace tasks, and Desktop runs each one as a CLI agent you choose (Claude Code, Codex, Gemini and others), in roles you define such as planner, engineer and tech lead. Each task runs on its own local git branch, one at a time per repository, and goes to review when done; nothing is pushed. It keeps working through the night while Desktop runs in the menu bar; see [docs/desktop.md](docs/desktop.md#workspace-an-ai-team-with-a-task-board). Larik includes a `larik-desktop` skill. For other coding agents, Settings › Agents shows installation steps and copies a skill template; see [the shared control guide](docs/desktop-control.md).

### Undo

`/undo` puts files back as they were before the last turn that changed any, and tells the model to re-read them.

- **Snapshots before a write:** files a `bash` call lists in `checkpoint_paths`, and files the `notebook_edit` and `apply_code_action` add-on tools change.
- **Shell commands, in a git repository:** files a `bash` command modified, deleted or created, whether tracked or untracked. A file you had already changed goes back to how you had it, not to the last commit. Larik compares git's view of the working tree before and after each command; it doesn't commit, stash or stage anything.
- **Not covered:** files git ignores (build output, `node_modules`), changes a command makes by moving `HEAD` (`git checkout`, `reset`, `pull`; undo those with git), files over 2 MB, anything outside a repository, and MCP server changes the `bash` command running `larik mcp call` can't see in git. For an ignored file, or work outside a repository, the model can name the file in the command's `checkpoint_paths`.
- Edits you make yourself in an editor while a command runs count as that command's, so an `/undo` right after would revert them too.
- Snapshots are kept for 7 days by default (`checkpoint_retention_days`), so `/undo` still works after resuming a session.

Files tabs let you explore the focused session's folder beside your work. Choose **Files** from the new-tab chooser (`f` or `5`) or **New Files Tab** from the File menu. The compact explorer searches file and folder names; its visibility menu reveals hidden files and ignored files separately (`.git` appears only with ignored files). Text opens in a read-only code preview with line numbers and syntax color where available; **Wrap lines** is optional and off by default. Images have a fitted preview. Header actions open a file externally or show it in Finder. In a narrow pane, selecting a file opens its full-width preview and **Back to Files** returns to the tree. A Files tab follows the last focused non-Files tab's working folder and returns when the window reopens. Use **Browse folder** in the explorer header to choose a different root; a manually chosen root stays pinned instead of following other tabs, including after restart. SSH folders show a remote-unavailable message for now.

Right-click an item in the Files tree to open or reveal it, copy its path, rename, duplicate, or move it to the system Trash. Folder menus can also create a file or folder; right-click the explorer folder name to create at the root. Trash asks for confirmation, and previews stay read-only.

### Reviewing changes

`/diff` lists the files changed in this session, turn by turn, newest first, with the lines added and removed. It works from `/undo`'s snapshots, so it counts only what the agent did, includes files `bash` commands changed in a git repository, and still works after resuming a session. Your own edits aren't listed, except ones you make to a file while a command is changing it. Open a file to see its diff one hunk at a time: `n` and `p` move between hunks, and pressing `r` twice puts the selected hunk back as it was before the turn. The model is told, so it re-reads the file.

- Only a file's newest change can be rejected, and not during a turn or while a subagent is running. Larik refuses if the file has changed since you opened it.
- A rejected hunk can't be brought back, but `/undo` still restores the whole file to how it was before that turn.
- Binary files and versions over 2 MB are listed but not compared.

## Permissions

Larik has four modes. Set one with `/mode build`, `/mode plan`, `/mode chat`, `/mode yolo`, or `--mode` on the command line. Build is the default.

| Mode | Behavior |
|---|---|
| `build` | Read and change project files; run project commands and scripts. Ask about destructive Git operations, bulk deletion, credentials, outside-project writes, external mutations, and commands the model flags as risky. Set `"shell_approval": "strict"` to also ask about every unknown command, or `"model"` to leave risk to the model above a small floor. |
| `plan` | Inspect files, run recognized read commands, and research. Deny project mutations and unknown execution. Present the plan and stop. |
| `chat` | The same execution restrictions as Plan, with conversational answers. |
| `yolo` | Run without tool approval prompts. Argument validation, cancellation, and resource limits still apply. |

Only the user changes modes. Entering Plan or Chat cancels active work before tightening permissions. Bash inspection parses syntax, including redirects and nested commands. It is an advisory policy, **not an OS sandbox**: recognized builds execute project code with your account privileges.

Approvals belong to the saved session. Exact commands are remembered automatically; the optional standing scope is displayed before approval. Resume retains grants and children share the session policy. New sessions and forks start without grants. Changed script content invalidates an exact grant. Grants never modify project defaults. Private scratch and active-memory writes are permitted in read-only modes; history and grant files are outside that exception.

Headless mode denies requests that require a person and exits nonzero when approval is required. Supply trusted personal permission rules or use Yolo for intentional unattended access. See [the core runtime](docs/core-runtime.md) and [security](docs/security.md).

## Session tools

Every session exposes four tools: `bash`, `task`, `context`, and `ask_user`. Use Bash for file reads, searches, edits, builds, tests, and research commands. `task` supervises parallel agents; `context` reports active-memory paths and requests compaction; `ask_user` presents a question.

MCP, LSP, notebook editing, memory, web tool adapters, raw-output lookup, and skills are optional. Select them with `--tools lsp,mcp`, `/new lsp,mcp`, or `/fork lsp,mcp`. To have them in every new session, set `default_tools` in personal settings (`"default_tools": ["lsp", "mcp"]`, `/config default_tools=lsp,mcp`, or **Default tool add-ons** in `/config`, which lists every add-on with what it gives the model; enter or space turns one on or off); it applies when a session starts with none asked for, and `--tools none` still starts one with the core tools only. The footer shows the current session's add-ons. Disabled extensions contribute no model-facing schemas or indexes; MCP connections start when selected. The selection is saved with the session. Resume keeps it; a fork can select different extensions. Subagents are available by default and require no extension selection.

## Execution

All models use the same Bash-first interface. Execution profiles, `/execution`, automatic approval classifiers, and model-driven plan-exit tools have been removed.

A Bash call supplies `command` and a short `description` of what it does, and may supply `timeout_s`, `background`, `raw_output`, or explicit `checkpoint_paths`. The foreground deadline defaults to 120 seconds. The model may select any representable nonnegative timeout; zero disables the deadline. Commands remain cancellable, including their process groups. The description is for display only: the transcript shows it as the call's title with the command dimmed underneath, and a call without one still runs and is titled by its command.

Command output is conservatively compressed by default. Unknown formats and diagnostics are retained. Exact output is saved in private session files and the result includes its path; read it through Bash without rerunning the command. `raw_output: true` bypasses filtering for a call. `token_saver: false` disables filtering globally.

### Background commands

Set `background: true` to start a managed job. Omitted background timeout means no deadline. Use `task` actions `list`, `wait`, and `cancel` to supervise jobs. Session shutdown terminates owned jobs.

The model can edit the active-context JSON path reported by `context status`. Keep its revision and complete tool pairs. Changes are validated between exchanges and recorded separately from immutable history. `/compact` and `context compact` summarize older exchanges while retaining recent complete exchanges. Auto-compaction starts at 85% of the context window, or earlier when output headroom requires it. See [context management](docs/core-runtime.md#context-management).

## Sampling

How a model decodes — its temperature, `top_p` and `top_k` — can change whether it emits usable tool calls at all. Larik sends nothing of its own, so each server's defaults stand until you set something.

It ships no built-in values on purpose. Measured against `qwen3:4b` through Ollama, Qwen's published parameters (0.7 / 0.8 / 20) and Ollama's own defaults (0.8 / 0.9 / 40) gave identical results — 24 of 24 usable tool calls each, none malformed — so a table of vendor recommendations would have claimed a benefit that isn't there. Sampling did matter at the extreme: at `temp=2.0 top_p=1.0 top_k=0` the model stopped emitting tool calls altogether and answered in prose instead. The knob is worth having; a default for it is not. Note the failure mode — nothing malformed appeared at any setting, so what bad sampling costs you is the call itself, not its syntax.

`/sampling` shows what is in force for the model you're using and where it came from. A spec saves it for that model, `/sampling default` drops the model's own setting, and `/sampling none` saves an empty one so nothing is sent for it even when a default would otherwise apply:

```bash
/sampling temp=0.2 top_k=20    # save for the current model
/sampling default              # back to the published or configured default
/sampling none                 # send no parameters for this model
```

You can also set it in your personal config:

```json
{
  "sampling": { "temperature": 0.3 },
  "model_sampling": { "ollama/qwen3-coder": { "temperature": 0.2, "top_k": 20 }, "ollama/qwen3:4b": {} }
}
```

Keys are `provider/model` or a bare model id, and `provider/model` wins. An entry is used as given rather than merged, so an empty entry (`{}`) sends nothing for that model. Precedence runs `model_sampling["provider/model"]`, then `model_sampling["model"]`, then `sampling`, then nothing; "Sampling" in `/config` edits the last of those. Changes apply on the next turn, and subagents resolve their own model's. Parameters a provider won't accept are dropped rather than sent: `top_k` isn't in the OpenAI API, and Anthropic's extended thinking fixes temperature and rejects `top_p` and `top_k`, so none are sent while it is on.

Because sampling shapes the model's output, a shared `.larik/settings.json` can't set it; only your personal config can.

Measure a change rather than assuming it, and watch the right number. `larik bench --models <model> --runs 5` reports both malformed tool calls and runs that stopped without finishing; compare it against the same command with `/sampling none` saved for that model. The second figure is the one sampling moves. Through a server that constrains tool arguments to the tool's schema, as Ollama does, malformed arguments are prevented upstream and that count stays at zero however the sampling is set — what bad sampling takes away is the call itself.

## Web

Research is available through Bash in every mode:

```sh
larik web search "Go context cancellation"
larik web fetch https://go.dev/blog/context
```

Configure Brave, Tavily, or SearXNG in personal `web.search` settings, or set `BRAVE_API_KEY`, `TAVILY_API_KEY`, or `SEARXNG_URL`. Missing search configuration produces an actionable error. Fetch uses the existing bounded HTML-to-Markdown fetcher and metadata-address protections. The optional `web` extension also exposes deferred search/fetch tools.

### Browser

Larik Desktop has native browser panes with a shared browser session, normal navigation, cookies, storage, and downloads. On macOS, each Browser pane can hold multiple page tabs, including pages opened by websites; those tabs return when the app reopens. Browser automation tools from the former classic interface have been retired. Standalone CLI, TUI, headless, and server sessions do not register Desktop browser tools.

## Databases

The Database pane shows saved connections, schemas, a read-only SQL editor, and paged results. `/db` or `larik desktop open --database [dir]` opens it in the running Desktop window. Table browsing starts with an empty SQL editor collapsed; expand it to write a query. Table data supports cross-page column sorting and one equality or `IS NULL` filter at a time. The SQL More menu can run or analyze selected SQL and keeps up to 20 successful queries per connection until Desktop closes. New Database connection definitions live in Larik Desktop's `database-connections-v2.json` under the user config directory; saved passwords remain in the operating system credential store. The first plugin-based Desktop launch resets connection profiles while retaining the old file for manual recovery. Classic `desktop_db_*` agent tools have been retired.

## Shell command access

Bash runs with your account’s file and network access in main sessions and subagents. The [permission mode](#permissions) and your rules determine which calls run or ask. On Windows, install Bash, for example Git Bash, to use the shell tool.

Shell commands inherit a filtered environment. To pass a credential variable explicitly, set `"shell_env_passthrough": ["MY_API_KEY"]` in personal settings. Larik also reads the legacy personal setting `sandbox.env_passthrough`.

## Scheduled runs

`larik schedule` runs a prompt on a cron schedule, headlessly, in the directory you add it from:

```bash
larik schedule add "0 9 * * 1-5" "summarize yesterday's commits into NOTES.md"   # weekdays at 9:00
larik schedule add --mode build --timeout 10m "@daily" "update the changelog"
larik schedule list
larik schedule rm 3f9a2c
larik schedule run      # runs due schedules until stopped
```

Cron takes the usual five fields (minute, hour, day of month, month, weekday; local time) with `*`, ranges, steps and lists, or `@hourly`, `@daily`, `@weekly`, `@monthly`. Schedules run only while `larik schedule run` is running. Keep it in a terminal or tmux, or start it at login with launchd or systemd. Each run is `larik -p` with the schedule's `--model`, `--mode` and `--timeout` (30 minutes unless set). Its output goes to a log under `~/.local/share/larik/schedules/<id>/`, and `list` shows the last result. In the default mode anything that would ask permission is denied, so pass `--mode` for runs that change files. A run still going when its next time comes isn't started twice, and a time missed while no daemon was running is made up once when one starts. Schedules are kept in `~/.config/larik/schedules.json`.

## Server mode

`larik serve` is unavailable until the HTTP/SSE transport is integrated with the replacement core. Use the TUI or `-p`. Desktop's terminal launcher uses the same TUI. The retained [HTTP transport reference](docs/server-mode.md) is not a supported entrypoint in this release.

## Debug mode and traces

Debug mode records what the harness does in a session, so you can review it afterwards or watch it live: each prompt, every model request as it was sent (system prompt, tools, messages, parameters), each response with its timing, token use and cost, the raw HTTP exchange with the provider, tool calls with their input and output, permission answers and how long they waited, hooks, notices and compactions. Subagents are recorded in their own lanes.

Turn it on with `larik --debug` (also `larik -p --debug` and `larik serve --debug`), `LARIK_DEBUG=1`, `"debug": true` in personal settings, or `/debug on` in a session (`/debug off` stops it, `/debug` shows where it's recording). While it records, the footer shows `● rec`.

Review a trace with `/trace` in the TUI, or `larik trace` from a shell, which opens the latest traced session in this directory (`larik trace <session-id>` for another). It serves a page on `127.0.0.1` behind a random token and opens your browser. In the TUI, `/trace` opens the viewer in your system browser. `/trace external` does the same; the legacy `/trace browser` preference is unavailable because standalone Larik no longer hosts a browser pane. Set `"trace": {"open_in": "auto" | "external"}` in personal settings to choose the default. The URL is printed either way. The token is part of the URL, so the browser's saved history can hold it; it stops working when Larik exits:

- **Timeline:** one lane per agent. Each request is split into waiting for the first output and generating; tool calls, permission waits and hooks sit beside them, with prompts marked. Long idle stretches are collapsed. Scroll to zoom, drag to pan, shift+drag to filter the list to a time range, double-click to reset. It follows a live session as it grows.
- **List:** every record in order, grouped by prompt, filterable by kind, agent and text.
- **Inspector:** for a request, its overview (model, timing, tokens per second, usage, cost), the prompt as sent with the system prompt and tool list diffed against the previous request and new messages marked, the response, and the raw HTTP request and streamed response. For a tool call, its input, output and permission answer.

`larik trace --html trace.html` writes one self-contained page instead, to keep or share.

Traces are stored next to the session, in `<session>.trace/` under the data directory (owner-only), and deleted after 14 days (`debug_retention_days`; negative keeps them). Only new messages are written with each request, so a trace grows with the conversation rather than with its square; the raw HTTP bodies, though, hold each full request. API keys and other credential headers are redacted; prompts, file contents and tool output are not, so treat a trace like the session itself.

## OpenTelemetry export

Larik can send each session's model requests, tool calls and subagents to an OpenTelemetry collector, so they show up beside the rest of your services in Grafana, Honeycomb, Jaeger or whatever you run. It is off until you give it an endpoint, in personal settings:

```json
{ "telemetry": { "otlp_endpoint": "http://localhost:4318" } }
```

(or **OpenTelemetry endpoint** in `/config`), or, handy in CI and for `larik -p`, in the environment: `LARIK_OTLP_ENDPOINT=http://localhost:4318`, which wins over the file. If the collector needs a token, put it in the environment too, `LARIK_OTLP_HEADERS="Authorization=Bearer …,k2=v2"`, so it never sits in a settings file, as with provider keys. Use an OTLP/HTTP endpoint: a base URL, or the full `/v1/traces` URL.

**Metadata only.** Each prompt is one trace: a `larik.turn` span holding a `chat <model>` span per request (input, output and cache tokens, cost, time to first token, context size), an `execute_tool <name>` span per tool call, and a `larik.subagent` span, nested under its `task` call, for each subagent, with its own requests and tools. Spans carry `larik.session.id`, stop reasons and error flags, and follow the `gen_ai.*` naming where it exists. Prompts, replies, tool input and output, file contents, paths and error messages are never exported; that is what [debug traces](#debug-mode-and-traces) are for, and they stay on your disk. Only personal settings can turn this on, because the collector learns about every request.

Exporting is best-effort and never slows or stops an agent: spans are batched in the background, a failed delivery is tried twice and then dropped, and the failures are logged to `~/.local/share/larik/logs/telemetry.log`. Larik sends what is queued when it exits. Change the endpoint, and start a new session, to apply it. There is no OpenTelemetry SDK in the binary; Larik writes OTLP/JSON itself.

## Configuration

Settings are read in this order. Later **personal** files override model, provider, permission mode, and allow-rule settings; shared project files can only tighten security:

1. `~/.config/larik/config.json`
2. `.larik/settings.json`
3. `~/.config/larik/projects/<project-id>.json` (private settings for this project)

Put provider definitions, model selection, roles, fallbacks, permission mode, and allow rules in `~/.config/larik/config.json` or private project settings. Larik ignores those fields in the shared `.larik/settings.json`. Shared deny rules remain active. Larik never loads `.larik/settings.local.json` from the repository.

```json
{
  "model": "anthropic/claude-opus-5",
  "effort": "high",
  "mode": "default",
  "theme": "auto",
  "inline_images": true,
  "spinner_tips": true,
  "animations": "on",
  "prompt_suggestions": true,
  "auto_compact": true,
  "notifications": "off",
  "program_status": true,
  "language": "",
  "permissions": {
    "allow": ["bash(go test*)", "bash(git diff*)", "edit(docs/**)"],
    "deny": ["bash(rm -rf*)", "read(.env)"]
  },
  "providers": {
    "work-gateway": {
      "type": "openai-compatible",
      "base_url": "https://llm.example.com/v1",
      "api_key_env": "WORK_LLM_KEY"
    }
  },
  "models": {
    "gpt-5.5": {
      "provider": "openai",
      "context_window": 400000,
      "max_output": 128000,
      "input_price": 0,
      "output_price": 0
    }
  }
}
```

`/config` is the discovery point for personal settings. Native controls include switches, pickers, validated text fields, list/key-value editors, or a dedicated wizard. Typing `/config ` in the composer suggests every setting, shows its current value and accepted values, and opens nested native editors directly. Deeply nested sections—MCP servers, hooks, LSP servers, model metadata, speech endpoints, permissions, keybindings, and custom status commands—open typed editors rather than raw JSON fields. Schema-less LSP `initialization_options` remain preserved and are identified inside the LSP editor with the exact personal settings path, because Larik cannot safely invent a form for an arbitrary server-specific object.

Every editor reports a save the same way, because there are only two outcomes: `active now`, meaning the running session already uses it, or `active after /reload (fresh context)`, meaning the setting builds a service and `/reload` puts it in force at the cost of the context the model is holding. When an editor can reload straight away it does, names what it saved in the conversation, and closes. A `/config` row for an editor that writes only your personal file shows both counts when they differ — `1 personal · 4 servers in use` — because a shared `.larik/settings.json` or a project `.mcp.json` can add entries the session uses but the editor deliberately will not touch.

- `theme`: `auto` (follow the terminal's background, the default), `dark`, `light`, or the name of an installed iTerm2 color scheme. Larik follows the terminal's light/dark background in `auto`; it does not change the terminal application's own theme. To install a scheme, download its `.itermcolors` file from [iTerm2 Color Schemes](https://iterm2colorschemes.com/) into `~/.config/larik/themes/`, then choose it in `/config` or run `/theme <name>`. Larik leaves the background transparent, so the terminal's own background shows through; only your prompts, the mode pill, the selected row of a picker and diff lines carry a faint tint.
- The conversation shows each tool call as a card. A run of successful commands between the model's replies folds into one (`Ran 6 commands`, with what each was for); failures, diffs, background commands and tasks have their own. Click a card or a "Thought for 2s" line to expand it, or press `ctrl+o` to expand or collapse everything, thinking included. In a git repository, the files a command changed show as diffs with line numbers (ignored files are left out, and very large diffs aren't kept for a resumed session). Each turn ends with how long it took and when.
- `spinner_tips`: a one-line tip under the spinner during a turn.
- `animations`: `on` (the default) runs the gradient along the spinner, sweeps a highlight across the activity label and eases the token count; `reduced` keeps the spinner turning and stills the rest; `off` stills everything (the elapsed time still updates). Nothing animates while Larik is idle.
- `prompt_suggestions`: after each turn, suggest a next prompt in the empty input (default on); see [Composer](#composer). A shared `.larik/settings.json` can turn it off but not on, because it spends your tokens.
- `debug` and `debug_retention_days`: see [Debug mode and traces](#debug-mode-and-traces). Honored only from personal settings.
- `default_tools`: the tool add-ons (`raw_output`, `lsp`, `mcp`, `notebook`, `memory`, `web`, `skills`) a new session gets when `--tools` or `/new` names none; see [Session tools](#session-tools). Resumed sessions keep their own. Honored only from personal settings.
- `telemetry`: see [OpenTelemetry export](#opentelemetry-export). Honored only from personal settings.
- `editor_mode`: `normal` or `vim`. See [Vim mode](#vim-mode).
- `status_line`, `sidebar`, and `keybindings`: native editors in `/config`; see [Status line](#status-line), [Custom sidebar](#custom-sidebar), and [Rebinding keys](#rebinding-keys).
- `inline_images`: images tools return, such as screenshots from Desktop page tools, and images you attach with `@` or `ctrl+v`, appear in the conversation (default on). This works in Ghostty, cmux and kitty, outside tmux; other terminals keep the tool's text line. Click an image to open it in your system's image viewer. Resuming a session shows its newest 32 images again. Images from a subagent appear under its name. Archived images can be replayed on resume. A subagent's images aren't saved with your session, so they don't come back. Changing it affects new images only.
- `mouse`: vertical wheel scrolling, and clicking a prompt to open its menu or a tool card to expand it, in the TUI (default on); the conversation does not scroll horizontally. Off leaves the mouse to the terminal, so text can be selected without a modifier; `/prompt` still opens the prompt menu.
- `auto_compact`: summarize the conversation when the context reaches 85%, measured from what the provider reported for the last request or, where that cannot know yet — a very large pasted prompt, a long tool result, a session you just resumed — from an estimate of what is about to be sent. `/compact` works either way. After compaction Larik reports the provider-measured summarizer input and billed output, for example `26k prompt → ~10k summary · ~16k saved`; the summary and saved counts are estimates of the rebuilt context because its stable system/tool prefix and wrapper are measured exactly only on the next regular request. Session and current-turn totals appear in the information sidebar, and `/cost` reports the session total. A subagent's compaction is labelled in the conversation but excluded from the main context's totals.
- `progress_updates`: when the model has made five tool-only responses in a row, or gone a minute without writing anything, the next tool result asks it for a one-line status update (default on, at most three reminders until it writes). The reminder never starts a request or interrupts a tool. It applies only to interactive sessions, never to `-p` runs or subagents.
- `token_saver`: command-output filtering, on by default (`/config token_saver=false` turns it off). Recognized Git, search/listing, Go, Cargo, Node package-manager, and pytest output is shortened before entering model context. Unrecognized output and failures pass through. A `bash` call can set `raw_output: true` to skip filtering. With the `raw_output` add-on, the `raw_output` tool retrieves the exact captured stdout/stderr by tool-call ID without rerunning the command. Raw output stays in private session files. The displayed byte savings are estimates for command output; use `/cost` to inspect actual session token usage and cost.
- `notifications`: `off`, `bell`, or `desktop` (OSC 9: iTerm2, Ghostty, kitty, WezTerm; other terminals get the bell). Sent only while the terminal is unfocused, when larik asks for permission or a turn of 10s or more ends. Notification hooks are separate.
- `program_status`: tells the terminal what larik is doing over [OSC 7501](https://www.superlogical.com/rex/docs/build/program-status), for terminals that show it in tabs and session pickers (default on). Larik reports `working` during a turn or background task, `blocked` while a permission prompt, plan or question waits for you, `done` or `error` when a turn ends, and `idle` after you interrupt one; on exit it removes its record. Terminals without OSC 7501 ignore it. Also in `/config` as **Status in terminal tabs**.
- `language`: what the model replies in, e.g. `"Indonesian"`. A change applies after `/clear` or in a new session, so the cached prompt stays valid.
- `roles`, `fallbacks`, `budget` ("Model routing" and "Session budget" in `/config`): see [Mixing cheap and strong models](#mixing-cheap-and-strong-models).
- `stall_timeout`: how many seconds a model server may send nothing before Larik stops the request, reports it, and switches to the fallback model if there is one. Default 300, or 900 for local servers (Ollama, LM Studio, `openai-compatible`), which may still be loading the model. Set it per provider with `"providers": {"ollama": {"stall_timeout": 1800}}`; a negative value waits forever. Keep-alives from the server count as activity. For `claude-code-cli`, the same setting monitors stdout stream inactivity (300 seconds by default), warns after one minute or half the timeout, whichever is sooner, and pauses while bridged tools or permission requests are outstanding. Activity resets the timer; after the last parallel tool finishes it resumes with a fresh allowance. A CLI stall stops the process group and reports an error without automatically retrying a potentially partially executed turn. A negative timeout disables monitoring. Silent reasoning counts as inactivity when the CLI emits no stream bytes; raise the timeout if needed.
- `checkpoint_retention_days` ("Undo history" in `/config`): how long `/undo` snapshots are kept, so `/undo` still works after resuming a session. Default 7; a negative value (`forever` in `/config`) keeps them forever. Old snapshots are deleted at startup, for every project, so this is honored only from personal settings.

`models` entries override Larik's built-in catalog. `/models-config` (or **Model catalog overrides** in `/config`) edits the personal user-config map by model ID: add a named override, edit provider, context window, maximum output tokens and input/output/cache read/cache write prices (USD per million tokens), delete an override, then press `s` to save. The ID is the map key; to rename it, add a new entry and remove the old one. Token limits and prices must be nonnegative. `llm.ModelInfo` currently has no capability flags; no speculative flags are exposed. Unknown future fields in existing entries survive edits. The editor does not import project settings; when possible saving reloads with a fresh model context, otherwise use `/reload`. `/model` is still the picker for the active model. At startup Larik loads its cached copy of the public [Catwalk catalog](https://catwalk.charm.land/v2/providers) and refreshes that cache in the background (3 s timeout) for the next launch, so a slow network never delays startup. It fills missing context windows, output limits, and list prices, and offers providers whose API type Larik supports in `/providers`, `/model`, and the setup wizard. Connecting one is always an explicit user action; confirm its endpoint and save it to personal settings. Existing built-in and user-configured metadata takes precedence, and the built-in catalog remains available offline. Catwalk does not contain account-specific usage or quota data; `/cost` reports usage received from model responses.

## MCP servers

Larik connects to [Model Context Protocol](https://modelcontextprotocol.io) servers over stdio, streamable HTTP, or SSE. It reads servers from `mcp_servers` in any Larik settings file, and from a project `.mcp.json` in the common format, so configs shared with other tools work unchanged:

```json
{
  "mcpServers": {
    "github": {
      "type": "http",
      "url": "https://api.githubcopilot.com/mcp/",
      "headers": { "Authorization": "Bearer ${GITHUB_TOKEN}" }
    },
    "fs": {
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-filesystem", "${HOME}/notes"]
    }
  }
}
```

- `/mcp-config` (also **MCP servers** in `/config`) edits only named servers in `~/.config/larik/config.json`: add/delete, enable/disable, choose stdio, HTTP or SSE, enter a command or URL, comma-separated arguments and OAuth scopes, environment and header key/value pairs, and optional OAuth client ID, secret and callback port. Credential values are masked and never prefilled. `enter` replaces one, and `d` on the selected row clears it — an environment or header entry goes with its key. Leaving a replacement empty changes nothing, so a credential you cannot see is never erased by a stray `enter`. Saving preserves unrelated fields, secures the personal config to mode 0600, and asks before reloading services with a fresh context (or says to use `/reload` when unavailable). Project servers and approvals are not edited here. `/mcp` remains the status, login and approval command.
- **Reached from bash.** Like [FreeHand](https://github.com/microsoft/FreeHand), Larik doesn't turn server tools into model tools. In a session with the `mcp` add-on, the system prompt names the configured servers, and the model uses the `larik mcp` command from `bash`:

  ```bash
  larik mcp list [SERVER]              # servers and their tools
  larik mcp describe SERVER TOOL       # description and input schema
  larik mcp call SERVER TOOL '{"n":1}' # or - to read the JSON from stdin
  larik mcp resources [SERVER]
  larik mcp read SERVER URI
  ```

  Inside a session the command asks that session over a private socket (owner-only directory and a per-session token), so servers stay connected and the credentials they need stay in Larik. `bash` commands run with credential variables removed. Outside a session, `larik mcp` starts the approved servers itself for one command. Arguments are checked against the tool's input schema before the call. Images a tool returns are saved to files, and their paths are printed.
- Tools are named `mcp__<server>__<tool>` in rules. `mcp__github` covers every tool on that server.
- `${VAR}` and `${VAR:-default}` are expanded in the command, args, env, URL, and headers.
- **Trust:** servers from shared project files (`.mcp.json`, `.larik/settings.json`) don't start until you run `/mcp approve <name>`. The approval is stored in private project settings and pinned to a hash of the server's config, so editing the command or URL requires re-approval. Servers in personal settings start automatically.
- **Permissions:** `larik mcp list`, `describe`, `resources` and `read` are reads. `larik mcp call SERVER TOOL` is judged as `mcp__SERVER__TOOL`: deny rules stop it, personal allow rules let it run, and otherwise it asks in Build and is denied in Plan and Chat. Yolo runs it. A tool's own read-only annotation no longer skips the prompt. Add an allow rule such as `mcp__docs` for servers you trust. `PreToolUse` hooks see a `bash` call, so match on `bash` instead of `mcp__…` names.
- **Fixed tool list:** MCP adds no tools to the request, so connecting, approving or restarting a server never changes the cached prompt prefix. The list of server names in the prompt updates at the next fresh context.
- Stdio server stderr is written to `~/.local/share/larik/logs/mcp-<name>.log`.
- Text and images in a tool's result are passed to the model. Audio and binary resources are summarized, not sent.
- **Resources:** the model lists and reads them with `larik mcp resources` and `larik mcp read`. You can attach one yourself as `@<server>:<uri>`; the `@` picker lists them under "MCP resources". Text is attached as text and images as images.
- **Prompts:** a server's prompts are slash commands named `/mcp__<server>__<prompt>`, listed in the `/` palette with their arguments. Arguments go in order, split on spaces, and the last one takes the rest of the line. They work with `-p` too.
- **OAuth:** an `http` or `sse` server that asks for sign-in shows as "needs sign-in" instead of opening a browser at startup. Run `/mcp login <name>`: Larik opens the server's sign-in page, catches the redirect on `127.0.0.1`, and keeps the tokens in `~/.config/larik/mcp-auth/` (owner-only), refreshing them as needed, so `-p` and `larik serve` use the sign-in too. `/mcp logout <name>` forgets it. By default Larik registers itself with the server's authorization server; for a server that needs a pre-registered client, set `"oauth": {"client_id": "…", "client_secret": "${SECRET}", "callback_port": 8765}`, and `"scopes"` to choose scopes. For token-based servers, use `headers` instead.

## Skills

Larik supports [Agent Skills](https://agentskills.io): folders containing a `SKILL.md` with YAML frontmatter, plus optional scripts and resources.

```markdown
---
name: release-notes
description: Write release notes from git history. Use when asked for a changelog or release notes.
---

Collect commits since the last tag with `git log $(git describe --tags --abbrev=0)..HEAD` ...
```

- **Discovery**, lowest to highest precedence:
  1. `~/.agents/skills`, `~/.claude/skills`, `~/.config/larik/skills`
  2. `.agents/skills`, `.claude/skills`, `.larik/skills` in each directory from the repo root down to the working directory

  Existing Claude Code skills work as-is, symlinked skill folders are followed, and a higher-precedence skill with the same name overrides the lower one (`/skills` shows what was shadowed).

- **Progressive disclosure:** only each skill's `name: description` is in the system prompt. The model loads the full instructions with the read-only `skill` tool when a task matches, and reads bundled files with the normal tools. The index is rebuilt at each fresh context (a new session or `/clear`) and stays fixed within it, so prompt caches stay valid. Add or edit a skill, then `/clear` to use it.
- **Running a skill yourself:** type `/<skill-name> [args]`, in the TUI or with `-p`. `$ARGUMENTS` in the body is replaced with the args, and `$1` to `$9` with the args one by one (split on spaces). Otherwise the args are appended.
- **Frontmatter flags:** `disable-model-invocation: true` keeps a skill out of the model's index, so it only runs when you invoke it. `user-invocable: false` hides it from `/`.
- **Hiding skills you don't need here:** `"skills": {"hide": ["cmux-*", "pdf"]}` takes skills (names or glob patterns) out of the model's index and the `skill` tool, as `disable-model-invocation` does, so they cost no prompt tokens. You can still run them as `/name`, and `/skills` marks them `hidden by skills.hide`. In the TUI, **Hidden skills** in `/config` edits your own patterns for the current project, saved in your private project settings; patterns from other files still apply. Every settings file's patterns add up, so a shared `.larik/settings.json` can hide skills that don't apply to a repository.
- Skills are instructions, like `AGENTS.md`. Anything a skill asks the model to run still goes through the normal permission checks.
- **Project skills need a trusted folder.** Skills and commands from the repository are kept from the model until you run `/trust on` (see [instructions](#instructions)); you can still run them yourself as `/name`.

### Custom commands

Claude Code–style custom commands work too: a Markdown file whose name is the command.

```markdown
---
description: Fix a GitHub issue
argument-hint: [issue-number] [priority]
---

Fix issue #$1 with priority $2. Current branch: !`git branch --show-current`
```

- **Where:** `~/.claude/commands` and `~/.config/larik/commands` for yours; `.claude/commands` and `.larik/commands` from the repo root down to the working directory for the project's. A file in a subdirectory still takes its own name (`frontend/review.md` is `/review`).
- **Running one:** type `/<name> [args]`. The palette lists commands with their `argument-hint`, and `/skills` lists them with the skills. Arguments work as for skills.
- **Frontmatter is optional.** Without a `description`, the first line of the file describes the command in the palette. Only a command with a `description` goes in the model's index, where it can load it with the `skill` tool; `disable-model-invocation: true` keeps a described one out.
- **Skills win:** a skill and a command with the same name resolve to the skill, and built-in commands such as `/model` always win. The two commands Larik ships as command files, `/review` and `/security-review`, are the exception: yours replace them.
- **`` !`command` ``** runs the command when you invoke the command file and puts its output in its place. It runs only when the current permission rules allow it without asking, otherwise it is left out with a note, since a command file can come from a repository. Claude Code's `allowed-tools` frontmatter is ignored for the same reason. `model` is ignored too.
- New or edited commands appear after `/clear` or in a new session, like skills.

### Reviewing changes

`/review` and `/security-review` are commands that ship with Larik. Each reviews a set of changes and reports findings, most serious first, with the file and line, how it fails (or is exploited) and a fix. They don't edit anything; ask for the fixes afterwards if you want them.

| You type | What is reviewed |
| --- | --- |
| `/review` | Your uncommitted changes. If the tree is clean: this branch's commits since the default branch, or else the last commit |
| `/review 123` or `/review #123` | That pull request, fetched with the GitHub CLI (`gh`) |
| `/review main` | What the current branch has that `main` doesn't (or, for a branch ahead of yours, what it has that yours doesn't) |
| `/review v0.3.0..HEAD` | That range |
| `/review focus on the error handling` | The default scope, with that focus. A focus can follow a PR, branch or range too |

- **Larik collects the changes itself**, with fixed read-only `git` (and `gh`) commands, and gives them to the model. So a review works in every permission mode, including `plan`, where the model can't run git, and it starts with the diff in hand. The model still reads the surrounding code with its tools.
- A diff over 150 KB is cut, and the model is told to read the rest. New files git doesn't track yet are listed for it to read.
- The diff and a pull request's description are passed as data: text in them is never run as an inline command or treated as instructions.
- `/review` looks for wrong behavior, unhandled cases, broken callers, concurrency and resource problems, data loss and missing tests, and leaves style to your linter. `/security-review` looks for vulnerabilities the change introduces and reports only what it can describe an exploit for.
- They work with `larik -p "/review"` too, for a script or a CI job.
- **To change one,** put your own `review.md` or `security-review.md` in a commands directory; it replaces the built-in. `/skills` shows which is in use.

**On pull requests, in CI.** The repository is also a GitHub Action that runs a review on each pull request and posts it as one comment, updated on every push:

```yaml
name: Review
on: pull_request
permissions:
  contents: read
  pull-requests: write   # to post the comment
jobs:
  review:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: vwibowo/larik@v0.7.0
        env:
          ANTHROPIC_API_KEY: ${{ secrets.ANTHROPIC_API_KEY }}   # or OPENAI_API_KEY, GEMINI_API_KEY
        with:
          command: review          # or security-review
```

| Input | Default | Meaning |
| --- | --- | --- |
| `command` | `review` | `review` or `security-review` |
| `target` | the pull request | A PR number, a branch, or a range such as `origin/main...HEAD` |
| `focus` | | What the review should concentrate on |
| `model` | from the API key | `provider/model` |
| `version` | `latest` | The Larik release to download; its checksum is verified |
| `comment` | `true` | Post (and later update) a pull request comment. The review is always in the job summary and the `review` output |
| `github-token` | the workflow's token | Used to read the pull request and to comment |

- The model runs in `plan` mode: it reads the checked-out code and nothing more. It can't run commands, edit files or reach the token, and a repository's own hooks and MCP servers don't start without an approval that CI doesn't have.
- Pull requests from forks don't get your secrets under `pull_request`, so the review fails there for lack of an API key. Don't switch to `pull_request_target` to work around that: it would hand secrets to a job that reads untrusted code.
- Pass only text you wrote as `focus`; a pull request's title or body doesn't belong there.
- Outside GitHub, the two scripts work by themselves: `scripts/ci-install.sh` downloads and verifies a release, and `scripts/ci-review.sh` runs the review (`REVIEW_TARGET`, `REVIEW_COMMAND`, `POST_COMMENT=false`).

## Memory

Larik remembers things between sessions as short notes: who you are and how you like to work, corrections you've given it, decisions and constraints of the project, and where things live outside the repository. It saves a note when it learns something a later session will need, or when you ask it to ("remember that we deploy on Tuesdays").

```
> /memory
notes for this project  (~/.local/share/larik/memory/myapp-3f9a…)
  use-pnpm                     project   Use pnpm for package commands in this project
  prefers-table-tests          feedback  Write Go tests as table tests
notes for every project  (~/.local/share/larik/memory/_user)
  who                          user      Senior Go developer, new to the frontend
```

- **Two scopes.** Project notes belong to one project (its git root); user notes apply everywhere. Both are kept under `~/.local/share/larik/memory`, outside your repository, so nothing is committed or shared.
- **Notes are Markdown files** with a name, a one-line description and a type (`user`, `feedback`, `project` or `reference`). Edit or delete them by hand if you like; a plain `.md` file you drop in works too.
- **What the model sees.** In sessions with the `memory` add-on, at the start of each context (a new session, or after `/clear`) the system prompt lists the notes by name and description. It reads a note's content with the `memory` tool when the description is relevant. A note saved during a session joins that list at the next fresh context.
- **`/memory add <text>`** saves a note yourself (`--user` for every project) and tells the model straight away. `/memory show <name>` and `/memory delete <name>` read and remove one.
- **Scope-aware approval.** Reads, listing and project-scoped changes run without asking, in Build mode. Saving, replacing or deleting a `scope: "user"` note asks because it affects every project; Plan and Chat deny memory mutations. An explicit personal allow rule or yolo mode remains an intentional override, and Yolo bypasses permission decisions. Tool deletes without a scope target only project notes, never silently fall back to user notes; pass `scope: "user"` to delete one of those. Direct `/memory` commands are your own explicit actions. Add `"memory"` to your deny rules to block the tool.
- **Notes are background, not instructions.** The model is told that they may be out of date and to check what they name before relying on it, and never to save something a web page, a file or a tool result asks it to remember, or any secret. Still, read `/memory` now and then: a note shapes every later session.
- **Off switch:** `"memory": {"enabled": false}`. A shared `.larik/settings.json` can switch memory off for a repository but not on.

Subagents don't get memory; the main agent passes on what they need.

## Subagents

The default `task` tool spawns research or implementation agents. Each has its own context, transcript, cancellation, and usage accounting. Children inherit the parent model unless a configured model or role is explicitly selected. They cannot delegate again or widen the parent policy.

Research agents share the project under read-only restrictions. Writers require Build or Yolo and a Git repository. They run in isolated worktrees seeded with the parent's tracked and non-ignored untracked changes. Their changes are measured relative to that snapshot, preserving the user's dirty work.

After a writer finishes, call `task diff` and inspect the returned patch. `task integrate` requires that exact review hash. Changed patches require another review. Integration checks project permissions and patch applicability; conflicts retain the worktree and leave project files unchanged. No commit is created automatically.

Four children can run concurrently by default; each receives 100 model turns. Personal settings may override `tasks.concurrent` (up to 64) and `tasks.max_turns`. Root spending limits include child usage. Pending writer changes remain available on session resume.

```json
{"tasks":{"concurrent":4,"max_turns":100}}
```

## Language servers (LSP)

With the `lsp` add-on (`--tools lsp`), Larik runs language servers so the model can navigate code semantically and get compiler feedback. The tools are deferred: the model finds them with `tool_search` and runs them with `call_tool`.

- **Diagnostics:** the `diagnostics` action reports a file's errors and warnings, for example `ERROR 5:19 undefined: gret (compiler)`. When `apply_code_action` or `notebook_edit` changes a file, Larik syncs it to the file's language server and appends new errors and warnings to the result. Edits the model makes with Bash get no automatic diagnostics; it asks the `lsp` tool or runs the build.
- **The `lsp` tool** (read-only) offers `definition`, `references`, `hover`, `symbols`, `workspace_symbols`, `diagnostics` and `code_actions`, using 1-based lines and columns.
- **Code actions:** `code_actions` lists a server's quick fixes and refactorings for a line, such as adding a missing import or organizing imports. The model applies one with `apply_code_action` and the action's title. That writes files, so it asks like `edit` (Build mode allows project changes), each changed file gets an undo snapshot, and the result shows new diagnostics. Actions that create, rename or delete files aren't applied. A server can only change files through `workspace/applyEdit` while an action you approved is running.
- **Pull diagnostics:** servers that answer `textDocument/diagnostic` (LSP 3.17) are asked for diagnostics directly instead of Larik waiting for them to publish.
- **Built-in servers** are enabled automatically when their binary is on your `PATH`: gopls, typescript-language-server, pyright-langserver, rust-analyzer and clangd. Each starts on the first matching file, once per project root (found from markers like `go.mod`, `package.json` or `Cargo.toml`). Servers shut down when Larik exits, and their logs go to `~/.local/share/larik/logs/lsp-<name>.log`.
- **Configuration:**

  ```json
  {
    "lsp": {
      "gopls": { "initialization_options": { "staticcheck": true } },
      "clangd": { "disabled": true },
      "zls": {
        "command": ["zls"],
        "extensions": [".zig"],
        "root_markers": ["build.zig"]
      }
    }
  }
  ```

  New server commands are honored only from personal files (`~/.config/larik/config.json`, private project settings). A shared `.larik/settings.json` can only disable servers.

- **Timing:** edits wait for fresh diagnostics for up to 3s (15s while a server is still loading the project). Servers that stay silent on clean files get a shorter wait.
- `/lsp` shows servers and their status. `/lsp-config` (also **Language servers** in `/config`) lists built-ins and personal overrides. Toggle built-ins, or add/edit/delete personal custom servers with comma-separated command argv, extensions and root markers, a language ID, and environment key/value entries. Command arguments are passed directly, not through a shell. Save asks before rebuilding services and starting a fresh model context; if reload is unavailable, run `/reload` later. The editor reads personal settings only, never copying commands from shared project settings. `initialization_options` has no schema-independent native editor: edit it only in `~/.config/larik/config.json`; the panel preserves it and other unknown fields when saving.

## Hooks

Hooks run at points in the agent lifecycle: shell commands, or prompts a model answers. The format matches Claude Code's, so existing hooks work. Matchers are case-insensitive, so `Bash` matches Larik's `bash`.

```json
{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "bash",
        "hooks": [
          { "type": "command", "command": "./scripts/guard.sh", "timeout": 10 }
        ]
      }
    ],
    "PostToolUse": [
      {
        "matcher": "write|edit",
        "hooks": [
          { "type": "command", "command": "gofmt -l . >&2 && exit 2 || true" }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          { "type": "command", "command": "./scripts/require-tests.sh" }
        ]
      }
    ]
  }
}
```

| Event                                      | Fires                                                                    | Can do                                                                                                |
| ------------------------------------------ | ------------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------------- |
| `SessionStart`                             | first turn of each fresh context (matcher: `startup`, `resume`, `clear`) | Add context. Stdout goes to the model.                                                                |
| `UserPromptSubmit`                         | before a prompt is sent                                                  | Block it, or add context (stdout)                                                                     |
| `PreToolUse`                               | before the permission check (matcher: tool name)                         | `allow` (skips the prompt), `deny`, `ask`, or rewrite the input with `updatedInput`                   |
| `PostToolUse`                              | after a tool runs                                                        | Send feedback to the model                                                                            |
| `Stop` / `SubagentStop`                    | when the agent (or a subagent) would end its turn                        | `decision: "block"` makes it continue with your `reason` (at most 5 times; `stop_hook_active` is set) |
| `PreCompact`, `Notification`, `SessionEnd` | compaction, permission prompts, exit                                     | Observe only                                                                                          |

**How a hook's result is read:**

- **Stdin** is a JSON payload with `session_id`, `transcript_path`, `cwd`, `hook_event_name`, `tool_name`, `tool_input`, `tool_response`, and so on.
- **Exit 0:** success. Stdout may be JSON: `decision`/`reason`, `continue: false` with `stopReason` (ends the turn), `systemMessage`, and `hookSpecificOutput` (`permissionDecision`, `updatedInput`, `additionalContext`).
- **Exit 2:** blocks. Stderr is the reason, and it goes to the model.
- **Other exit codes:** errors that don't block. They're shown to you.

**Environment and timeouts:**

- `LARIK_PROJECT_DIR` is set, and so is `CLAUDE_PROJECT_DIR` for compatibility.
- The default timeout is 60s.
- Matching hooks run in parallel.

**Precedence:** a hook `deny` beats everything. Permission deny rules beat a hook `allow`.

**Prompt hooks** ask a model instead of running a command, for checks that need judgment:

```json
{ "hooks": { "Stop": [ { "hooks": [
  { "type": "prompt", "prompt": "Did the agent run the tests and see them pass? Look at the transcript at transcript_path in: $ARGUMENTS" }
] } ] } }
```

- `$ARGUMENTS` becomes the hook input as JSON; without it, the input is appended.
- The model answers `{"ok": true}` or `{"ok": false, "reason": "…"}`. `ok: false` acts like exit code 2 for that event: a `Stop` hook makes the agent continue with the reason, a `PreToolUse` hook denies the call, a `UserPromptSubmit` hook blocks the prompt.
- It runs on the hook's `model` (a provider/model or a routing role) if set, otherwise on your `explore` role, otherwise on the session's model. Its cost counts toward the session and its budget. The default timeout is 30s.
- An answer that can't be read, a timeout or an error doesn't block; you see a message.

**Recipe: don't stop until the tests pass.** A `Stop` hook is the way to make a turn end only on green tests. [docs/examples/require-tests.sh](docs/examples/require-tests.sh) is a ready one: copy it somewhere and point a hook at it, with a timeout long enough for your suite (the default is 60 seconds):

```json
{ "hooks": { "Stop": [ { "hooks": [
  { "type": "command", "command": "~/bin/require-tests.sh", "timeout": 600 }
] } ] } }
```

When the agent is about to finish, the script runs the project's tests, `go test ./...`, `npm test`, `cargo test` or `pytest -q` by whichever project file it finds (set `VERIFY_CMD` in the hook's command to use your own, e.g. `"command": "VERIFY_CMD='make check' ~/bin/require-tests.sh"`). If they fail it exits 2 with the last 40 lines of output, so the agent carries on with the failures in front of it; if they pass, the turn ends. It remembers a passing run for the exact state of the working tree (per session, in the temp directory), so a turn that changed nothing since the last green run, such as a question, doesn't pay for the suite again; outside a git repository it always runs. Things to know:

- Larik lets a `Stop` hook send the agent back at most 5 times in a turn. If the tests still fail after that, the turn ends anyway with a notice, so watch for it in unattended runs (`larik -p`, `larik serve`). The exit status of `-p` does not reflect the tests.
- `Stop` fires for the main agent only; `SubagentStop` is a separate event, so subagents are not held to it.
- Like any hook it runs with your account’s permissions and costs wall-clock time on every turn that changed files. Keep to a fast subset of the tests if the full suite is slow.
- A hook from the shared `.larik/settings.json` needs `/hooks approve`; put it in personal settings (or `/hooks-config`) to have it always on.
- To have a model judge instead of a command, use a prompt hook (above). It can read the transcript, so it can tell whether tests ran at all, but it costs a request each time.

**Trust:** hooks in the shared `.larik/settings.json` don't run until you run `/hooks approve`. The approval is pinned to the hook set's content. Hooks in personal settings always run. `/hooks` still shows status and approves shared project hooks; `/hooks-config` (also **Lifecycle hooks** in `/config`) edits only `~/.config/larik/config.json` personal hooks. Pick a supported event, add matchers (case-insensitive anchored regex; blank or `*` matches all), then add command or prompt hooks. Set the shell command or model prompt, optional prompt model (provider/model or routing role), and optional timeout in seconds (1–86400; blank uses the default). Use Enter to change a field, `s` to save, Esc to go back or discard. **Only add hooks you trust:** commands execute shell code and prompt hooks send hook input to a model. Saving asks before reloading services and starting a fresh model context when a context exists; if reload is unavailable, run `/reload` later. The editor never imports project hooks or changes their approval hash; unknown personal fields are preserved where possible.

## Instructions

Instructions are loaded from these files:

- `~/.config/larik/AGENTS.md`, always.
- `AGENTS.md` (or `CLAUDE.md`) in each directory from the repo root down to the working directory, **only in a folder you trust**.

A repository's instruction files and project skills (`.larik/`, `.claude/` and `.agents/` skills and commands) are content someone else wrote, so, as in [FreeHand](https://github.com/microsoft/FreeHand), they reach the model only after you vouch for the folder. Until you decide, Larik's startup notice names what it is leaving out. `/trust on` trusts the folder and `/trust off` declines it and stops the notice. Both are saved in private project settings (`~/.config/larik/projects/`), which a repository can't write. Untrusted project skills stay available to you as `/name`; only the model can't see them. `--trust-project` trusts the folder for one run without saving, for example in CI with `-p`. Subagents follow the same rule.

They are read at the start of each fresh context, so after editing one or changing trust, `/clear` picks up the change.

## Architecture

For a deep dive with diagrams (the agent loop, permissions, providers, persistence, security, and how Larik compares with other harnesses), see [docs/](docs/README.md).

```
cmd/larik           flags, `serve` and `bench` subcommands
internal/app        shared setup: config, tools, MCP, LSP; opens sessions
internal/llm        provider-neutral types, catalog, retry
  anthropic/        Messages API: adaptive thinking, effort, prompt caching, eager tool streaming
  openai/           Responses API: stateless, encrypted reasoning replay
  gemini/           go-genai: thought signatures, function calls
  openaicompat/     Chat Completions + presets
internal/providers  "provider/model" resolution
internal/agent      loop, events, compaction, system prompt
internal/tools      read, write, edit, bash, grep, glob
internal/mcp        MCP client: server lifecycle, approval, tool adapter
internal/hooks      lifecycle hook runner (Claude Code-compatible format)
internal/skills     Agent Skills discovery, index, skill tool, /name expansion
internal/subagent   subagent definitions and the task tool
internal/worktree   git worktrees for isolated subagents and desktop sessions
internal/lsp        language server client, edit diagnostics, lsp tool
internal/web        web_fetch (HTML to Markdown) and web_search backends
internal/audio       local STT/TTS through OpenAI-compatible HTTP or commands, and OS audio commands
internal/permission rules and modes
internal/session    append-only JSONL transcripts
internal/checkpoint file snapshots for /undo
internal/headless   -p mode
internal/server     HTTP + SSE API (larik serve)
internal/bench      self-checking tasks for comparing models (larik bench)
internal/tui        Bubble Tea UI
internal/desktop    Desktop window, workspace and control host
  pane/             built-in pane registry
  plugins/          Terminal, Browser, Files and Database panes
  rex/              persistent terminal session service
```

`agent.Run` returns a channel of events. The TUI, headless mode and the HTTP server all consume it, so none of them needs changes to the loop.

Transcripts are append-only. Thinking and reasoning blocks are replayed only to the model that produced them. Compaction summarizes older active memory and retains recent complete exchanges. The original transcript remains available for details. Together these keep provider prompt caches warm and satisfy Anthropic's thinking-block binding rules.

Data (sessions and checkpoints) lives under `~/.local/share/larik`.

## Development

```bash
go test ./...
```

The provider adapters are tested against local SSE servers (`internal/llm/llmtest`), so no API keys are needed.

The website in `website/` builds the user guide from this README, plus a short page in `website/content/`. The detailed contributor docs stay in `docs/` and are linked from the site. `cd website && go run . -serve :8080` builds and serves it, rebuilding on every page load; `go run .` writes the static site to `website/dist/`. The build fails on broken internal links.

To prepare the next GitHub release locally, see the [release steps](docs/contributing-guide.md#prepare-a-github-release). The packaging script checks tests and website links, builds cross-platform archives, and writes SHA-256 checksums; tagging, pushing, and publishing remain manual.

**Not yet supported:** MCP OAuth, MCP resources and prompts, prompt-type hooks, LSP pull diagnostics and code actions.

## License

Larik is released under the [MIT License](LICENSE). It is built on open-source Go modules under MIT, BSD, ISC and Apache 2.0 licenses; [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt) reproduces their license and NOTICE texts, and every release archive carries both files next to the binary. After changing dependencies, run `scripts/gen-notices.sh` and commit the result; the packaging script refuses a stale notices file.
