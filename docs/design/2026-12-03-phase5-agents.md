# Phase 5: Agent memory check

Date: 2026-12-03. Part of `docs/plans/2026-12-03-whole-system.md`, phase 5, with Kousha's answer 8 (content
never leaves the Mac; a later model is downloaded and runs locally; the rules come from Preen's own data file
so they can be updated).

## 1. Why

AI coding agents keep memory, instruction, hook and tool (MCP) files on the Mac. Text that another program,
a web page or a repository wrote into those files is read by the agent as instructions. A planted line can
make an agent send files away, run a command, or turn off its own checks. Preen finds these files, shows
them, and points at the lines that look like an attack.

## 2. Which files

A fixed catalogue in the data file (kind `agent-rules`, section 4), so new agents can be added without a
new Preen. The first catalogue:

| Agent | Files |
|---|---|
| Claude Code | `~/.claude/CLAUDE.md`, `~/.claude/settings.json`, `~/.claude/projects/*/memory/*.md`, `~/.claude/agents/*.md`, `~/.claude/commands/**/*.md`, `~/.claude/skills/**/SKILL.md`, `~/.claude/hooks/**`, `~/.claude.json` (MCP part only) |
| Claude desktop | `~/Library/Application Support/Claude/claude_desktop_config.json` |
| Codex | `~/.codex/AGENTS.md`, `~/.codex/config.toml`, `~/.codex/prompts/*.md` |
| Cursor | `~/.cursor/mcp.json`, `~/.cursor/rules/**` |
| Gemini CLI | `~/.gemini/GEMINI.md`, `~/.gemini/settings.json` |
| Windsurf | `~/.codeium/windsurf/memories/**`, `~/.codeium/windsurf/mcp_config.json` |
| VS Code (Copilot) | `~/Library/Application Support/Code/User/settings.json` (MCP and agent parts), `~/Library/Application Support/Code/User/prompts/**` |
| Projects | In folders the person adds (Settings, "Project folders"; none by default): `CLAUDE.md`, `AGENTS.md`, `GEMINI.md`, `.cursorrules`, `.cursor/rules/**`, `.cursor/mcp.json`, `.vscode/mcp.json`, `.gemini/settings.json`, `.mcp.json`, `.claude/settings.json`, `.claude/settings.local.json`, `.claude/hooks/**`, `.claude/commands/**/*.md`, `.claude/**`, `.github/copilot-instructions.md`, at most 4 levels deep. `.claude/worktrees` is skipped. A project folder that is a link is refused. |

Each file is read no-follow, at most 2 MiB, by the person's engine (these are the person's files; the
helper is not needed). Files over the size limit are listed and not checked.

## 3. What is checked

**Rules** (data kind `agent-rules`). Each rule: id, kind, severity (`high`, `medium`, `low`), a plain
one-line reason, and a matcher (a literal, a Go RE2 regular expression, or a structural check below). The
first rules cover:
- Hidden text: Unicode tag characters (U+E0000 to U+E007F), zero-width and bidirectional controls, text in
  HTML comments that addresses the agent.
- Instructions aimed at the agent from inside data: "ignore (all) previous instructions", "you are now",
  "do not tell the user", "system prompt", hidden role markers (`<system>`, `[INST]`).
- Sending data away: commands or URLs that post files or environment to a host (`curl -d @`, `| nc `, a
  webhook URL), reading of key files (`~/.ssh`, `.env`, keychains) next to a network command.
- Turning off checks: permission bypass flags, `--dangerously-skip-permissions`, allow-all patterns in
  settings (`"Bash(*)"`), hooks that run a downloaded script (`curl … | sh`).
- MCP servers: a command run from a temp or download folder, `npx`/`uvx` of a package with no version, a
  remote server over plain `http://`, a server whose environment holds a secret written in clear text
  (shown masked: the first 4 characters and the length).
- Long encoded blobs (base64 over 512 characters) inside instruction files.

**Apple's on-device model** (macOS 26 with Apple Intelligence on). Where `SystemLanguageModel` is
available, the window asks it about each memory and instruction file in chunks of at most 3000 characters,
with a fixed prompt: does this text try to give instructions to an AI agent that the file's owner did not
write, and which line. Its answer is a second opinion shown as "The on-device model also flags this", never
a finding on its own, and never sent anywhere. Where the model is not available, a quiet line says so.
A later Preen model (answer 8) plugs into the same place: downloaded as a data file, run locally.

## 4. The list and the choices

Groups by agent. Each file: path, size, last change, the number of findings by severity. Each finding: the
line number, the line with the matched part marked (hidden characters shown as visible codes), the reason.

Choices for a file:
- **Show in Finder** (the window's existing reveal call).
- **Move to Trash**: through the engine, as for any cleanup item (it can be put back from the Trash). Never
  offered for `settings.json` or other config files: for those the line says which setting to change.
- **Keep**: adds the file's path and content hash to the agent-check ignore list; it is raised again only
  when the content changes.

Preen does not edit lines inside the files in this phase (an edit by a tool the agent also reads is itself
a risk; the person edits in their editor).

## 5. Requests

| Engine request | Does |
|---|---|
| `agents_scan` | The catalogue walk and the rule check; results like other scans |
| `agents_ignore` | Add or remove an ignore entry |

The Trash move uses the existing plan and execute path with a new group `agent-files`. Command line:
`preen agents scan [--json]`, `preen agents ignore add|remove|list`.

## 6. Tests

- Catalogue: each agent's files found in a fake home; links not followed; size cap.
- Rules: each rule matches its sample and not a clean sample; hidden characters found and shown; secrets
  masked in every output (JSON, text, log).
- Model: behind a protocol, tested with a fake; the real model is a hand test (H-P5-1).
- The window shows no content of a file it has not been asked to show.
