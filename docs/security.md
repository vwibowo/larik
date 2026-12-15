# Security model

> The [core runtime contract](core-runtime.md) is the short summary of the Bash-first runtime this page describes. `larik serve` is unavailable until HTTP/SSE integration is completed, so the [Server mode](#server-mode) section records the previous transport's protections.

A coding agent runs commands chosen by a model that reads untrusted text (repository files, web pages, tool output, MCP results). Larik's defences are layered so that no single one has to be perfect.

## Threats and the layer that handles each

| Threat | Main defence | Backup |
|---|---|---|
| Model requests a sensitive shell command | Bash inspection, permission rules and approval | Review the command before granting access |
| Credential exposure | Shell environment filtering; Bash commands naming Larik’s credential paths ask | Only personal settings can allow credential variables through |
| Prompt injection in files or web pages | System prompt marks tool output as data; web content marked untrusted | Model-requested tool calls pass through the permission checker |
| A cloned repo ships malicious config or instructions | Shared config can only tighten; hooks and MCP servers need approval pinned to a hash; project instructions and skills reach the model only in a trusted folder | File-writing add-ons reject protected configuration paths |
| Model changes files you didn't mean it to | Mode: Plan and Chat deny project mutations; Build asks for writes outside the project | `/undo` checkpoints from git status tracking and `checkpoint_paths` |
| `web_fetch` used for SSRF (cloud metadata, redirects) | Resolved-IP blocklist; cross-host redirects reported, not followed | Per-domain permission |
| A web page or other local process drives `larik serve` (currently unavailable) | Bearer token, loopback-only listener, Host header check | `--allow-remote` must be explicit |
| Parallel subagents clobber each other or your work | Worktree isolation on separate branches | Nothing merges without review |

## Trust boundaries

```mermaid
flowchart TB
    subgraph TRUSTED["Trusted: written only by you"]
        UC["~/.config/larik/config.json"]
        LS["~/.config/larik/projects/<project-id>.json"]
        USER["You, at the prompt"]
    end
    subgraph SHARED["Shared: anyone with repo commit access"]
        PS[".larik/settings.json"]
        MJ[".mcp.json"]
        AG["AGENTS.md / CLAUDE.md, skills, agent defs"]
    end
    subgraph UNTRUSTED["Untrusted data"]
        FILES["File contents, command output"]
        WEBC["Web pages, search results"]
        MCPR["MCP tool results"]
    end
    subgraph LARIK["Larik process"]
        PERM["Permissions"]
        HOOKS["Hooks"]
        MCPS["MCP servers"]
        MODEL["Model"]
    end
    BASH["Bash commands with account access"]
    UC & LS -->|"may grant access: LSP commands, search backend, approvals and shell credentials"| LARIK
    PS & MJ -->|"may only tighten; hooks and servers wait for hash-pinned approval"| LARIK
    AG -->|"instructions, only in a trusted folder: same weight as the user's words, still permission-checked"| MODEL
    FILES & WEBC & MCPR -->|"marked as data"| MODEL
    MODEL -->|"tool calls"| PERM --> BASH
    USER -->|"approves"| PERM
```

Instruction files, skills and agent definitions can steer the model. Project `AGENTS.md`/`CLAUDE.md` files and project skills reach it only when the folder is trusted (`/trust on` or `--trust-project`, never from shared configuration). Model-requested tool calls pass through Larik’s permission checks. Approved shell commands operate with the user account’s file and network access.

## Shell command access

Larik inspects every model-requested command before starting it ([Bash inspection](tools-and-permissions.md#bash-inspection)). It parses the command with a Bash parser and judges each command in it, including pipelines, compound statements, redirects and substitutions. Recognized reads such as `ls`, `cat` and `git status` run; recognized builds and project file operations run in Build mode; unknown programs are denied in Plan and Chat. In Build, the `shell_approval` setting decides: `strict` asks about dynamic execution and unknown programs, `relaxed` (the default) runs them unless they are on Larik's danger list, and `model` leaves the call to the model above a small floor. At every level the model can ask with `approval_reason`, and privilege escalation, pipe-to-shell, credentials and writes outside the project ask. Only personal settings can loosen the level ([Shell approval levels](tools-and-permissions.md#shell-approval-levels)). A command whose arguments name one of Larik's credential paths (ChatGPT sign-in, MCP sign-ins, the private runtime directory, the Desktop database), symlink targets included, asks, as do reads of names such as `.env`, `.ssh/` or `credentials`.

Inspection is **advisory, not an OS sandbox**. A recognized build executes repository code with the user account's privileges, and an approved shell command can access files readable by that account, including credentials stored on disk.

Larik strips configured provider credential variables and variable names ending in `_API_KEY`, `_AUTH_TOKEN` or `_ACCESS_TOKEN` from shell command environments. Personal settings can pass specific variables through with `shell_env_passthrough`. Existing personal `sandbox.env_passthrough` settings still supply that list.

### Larik's own helpers: larik mcp and larik web

MCP servers are reached from Bash with `larik mcp`, not as model tools. Inside a session the command talks to the session's MCP manager over a Unix socket in a private `0700` directory, authenticated by a random per-session token (`LARIK_MCP_SOCKET`, `LARIK_MCP_TOKEN`). Server credentials stay in the session process and never enter the scrubbed Bash environment. `larik mcp call SERVER TOOL` is judged by the rules for `mcp__SERVER__TOOL`: deny rules stop it, a personal allow rule permits it, otherwise it asks in Build and is denied in Plan and Chat. Server annotations such as `readOnlyHint` never grant authority. Arguments are validated against the server's schema before the call ([MCP through Bash](core-runtime.md#mcp-through-bash)).

`larik web search` and `larik web fetch` use the personally configured search backend and the same fetcher as `web_fetch` below, so the address protections apply from Bash too. They are recognized reads, so they run without a prompt in every mode: per-domain `web_fetch(domain:…)` rules don't cover them, but a deny rule such as `bash(larik web fetch*)` stops them.

### Running Larik in a container

A container or VM can provide an OS boundary for shell commands. Use a non-root user and mount only the workspace and files the task needs.

## Web tools

- `web_fetch` resolves DNS itself and refuses to connect if any resolved address is link-local (including `169.254.169.254`), multicast, unspecified, or a known cloud metadata address. Checking the resolved IP defeats DNS tricks. Loopback and private ranges stay reachable for local dev servers; the call still asks.
- Redirects to a different host are **reported to the model, not followed**, so a redirect can't sidestep a `web_fetch(domain:…)` rule.
- Responses are capped at 5 MB and 30 s.
- The search backend receives every query, so it is honored only from personal files. A shared file can only disable web tools.
- Plan and Chat modes ask for the `web_fetch` and `web_search` add-on tools instead of denying them, and allow `larik web search|fetch` from Bash.

## Server mode

`larik serve` currently returns an unavailable error. The protections below are those of the previous HTTP/SSE transport in [internal/server/server.go](../internal/server/server.go), which a reconnected server is expected to keep:

- Listens on loopback only, unless `--allow-remote`.
- Every request except `GET /v1/health` needs `Authorization: Bearer <token>`, compared in constant time. The event stream also accepts `?token=` because browser `EventSource` can't set headers.
- `checkHost` rejects requests whose `Host` isn't `localhost` or a loopback IP. This blocks DNS rebinding, where a web page resolves its own domain to `127.0.0.1` to reach local services.
- Permission requests still need an answer. A client can't make a run skip them.

## Credentials

- API keys come from the environment or `api_key_env`; `api_key` in a config file is supported but not required.
- ChatGPT (Codex) sign-in is stored in `~/.config/larik/chatgpt-auth.json` with owner-only permissions, refreshed before expiry, and separate from the Codex CLI's login.
- MCP server sign-ins (`/mcp login`) are stored per server and URL in `~/.config/larik/mcp-auth/`, owner-only. A server never opens a browser on its own: sign-in runs only when you ask, and a server from a shared project file must be approved first.
- Session files and checkpoints are created `0600` in `0700` directories.
- OpenTelemetry export (`telemetry.otlp_endpoint`, `LARIK_OTLP_ENDPOINT`) is off by default and settable only from personal files or the environment. It sends model names, token counts, cost, timings, tool names and error flags to the collector you name, with request headers read from `LARIK_OTLP_HEADERS` (never stored in a settings file); it never reads prompts, replies, tool input or output, file contents or paths. Delivery failures are logged without the endpoint's credentials.
- Debug traces (`--debug`, `/debug on`) are written the same way. They redact credential headers and URL keys but keep prompts, file contents and tool output, and the raw HTTP request bodies. Only personal settings can turn recording on. `larik trace` serves a trace on `127.0.0.1` only, behind a random token in the URL, and refuses requests whose `Host` isn't the loopback address.
