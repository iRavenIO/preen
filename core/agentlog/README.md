# core/agentlog

Reads what AI agents did on this Mac from their own session files, for the Agents section
([how Preen is built](../../docs/how-preen-is-built.md#ai-agents)). It only reads: it writes no file, starts no program and opens no
path that a session file names.

## Files

| File | What it does |
|---|---|
| `action.go` | `Action`, the kinds, the results and who refused. `Created` holds the paths the log says were made new |
| `usage.go` | `Usage`: the tokens and model of one call of a model |
| `price/` | What a call costs at API prices; see [its README](price/README.md) |
| `entry.go` | `Entry`: the words, outputs, changes and full commands, and how they are built |
| `reader.go` | `Reader`, `Readers`, `Cursor`, `Batch`, the limits and the errors. At the first start the last 7 days are read |
| `files.go` | Finds and opens session files without links; reads a file that only grows |
| `shared.go` | What several agents write alike: commands, patches, JSON in a string |
| `claude.go`, `parse.go` | Claude Code: which files, and one line |
| `codex.go` | Codex: which files, and one line |
| `copilot.go` | Copilot CLI: which files, and one line |
| `gemini.go` | Gemini CLI: which files, and one message |
| `opencode.go` | opencode: which sessions, and one message or part |
| `sqlite.go` | The read only SQLite binding: fixed statements, and a value read in pieces |
| `stream.go` | Gives the messages of a large JSON file, or the parts of a large message, one at a time |
| `join.go` | Puts calls and results together, over lines and over reads; keeps the entries in order |
| `lines.go` | Reads lines of any length in bounded memory |
| `heredoc.go` | Leaves the text of here-documents out of the one-line target of a command |
| `judge.go` | Hands the whole command or path of an action to the rules, before it is cut or masked |
| `look/` | The rules that say an action needs a look; see [its README](look/README.md) |
| `mask.go` | Masks and removes characters before a string leaves the package; `Mask` does it for `seen/` |
| `hold/` | The files a session made, and holding them in the quarantine; see [its README](hold/README.md) |
| `control/` | Pause, Continue and Stop of one session; see [its README](control/README.md) |
| `seen/` | The programs the agents really started, from the list of processes; see [its README](seen/README.md) |

A reader says which files are its agent's and what one line or message of them means. The rest is shared.

## How to use it

`agentlog.Readers()` gives a reader for every agent. An agent that is not installed has no files and gives no
error.

```go
r := agentlog.NewClaude() // or one of agentlog.Readers()
found, err := r.Discover(ctx, home, time.Now().Add(-agentlog.FirstRead))
for _, f := range found.Files {
	cur := agentlog.Cursor{} // or the one stored for f.Path
	for {
		b, err := r.Read(ctx, home, f.Path, cur, agentlog.Everything)
		if err != nil {
			break
		}
		// store b.New, b.Updates, b.Entries and b.Usages by ID, then b.Cursor
		cur = b.Cursor
		if !b.More {
			break
		}
	}
}
```

The cursor can be stored as JSON. It holds the open actions, the project, already masked, and a
compaction that no call has followed.

## Tokens

`Batch.Usages` holds one `Usage` for each call of a model: agent, session, parent session, project, model, start (when
known), end, `Input` (new), `CacheRead`, `CacheWrite`, `Output`, and the context window when the file names it. It
holds no words, so `ActionsOnly` gives it too. The ID is agent, session and message. A later Usage of one ID
replaces the earlier one. The cursor remembers the last 16, so a line written again gives nothing, and the times of
the first stay.

`Compacted` says that the context was compacted between the call before and this one, as the file says: a `system`
line `compact_boundary` of Claude Code; a `compacted` line or a `context_compacted` event of Codex. The other readers
do not set it. It goes on the next call of the same session, through the cursor when that call comes in a later
read. A boundary or a call of a sidechain in the file of the session itself does not count.

| Agent | Tokens | Read from | Counted as |
|---|---|---|---|
| Claude Code | yes | `message.usage` of `assistant` lines | once per `message.id`, the last values; `<synthetic>` is no call |
| Codex | yes | `event_msg` `token_count` | the growth of `total_token_usage`; a smaller total, and the first one, count as `last_token_usage`. New input is input less cached; output holds the reasoning |
| Gemini CLI | yes | `tokens` of a `gemini` message | new input is `input` less `cached`; output is `output` and `thoughts`; `tool` is left out |
| opencode | yes | `tokens` of an assistant message | output is `output` and `reasoning`; `cache.read` and `cache.write` apart; zeros wait; its own `cost` is not used |
| Copilot CLI | not recorded | | |

**Codex's `token_count` was not seen in a real file: it is read after the published format.** The model is the one
`turn_context` named last. A Claude Code line says when it was written, not when the call began, so its start is
empty.

A number that is negative, not whole or over 100 million drops the call, and it is counted as unreadable (Codex: the
running sum may be larger, one call may not). A model name is masked, without control characters, at most 128 bytes.

## The full record

The caller chooses what one `Read` gives:

- `agentlog.ActionsOnly`: the actions. No entry.
- `agentlog.Everything`: the same actions, and `Batch.Entries` in the order of the file.

| Entry | From | Text |
|---|---|---|
| `request` | a `user` line: a string content, or a `text`, `image` or `document` block | what was asked |
| `answer` | a `text` block of the model | the words |
| `thought` | a `thinking` block that is not empty | the words |
| `output` | a `tool_result` block | its text parts; another part is one line, such as `Picture, 12 KB` |
| `change` | the input of `Write`, `Edit` or `NotebookEdit` | `Path`, `Removed`, `Added`; one entry for each edit of a call |
| `command` | the input of `Bash` | the whole command, only when the target leaves something out or is cut |

`By` of a request is one of:

- `program`: the line has `isMeta`, `isCompactSummary`, `isVisibleInTranscriptOnly` or `sourceToolUseID`, or the
  words start as the program writes them (a slash command, a reminder, a task notice, an interrupted request).
- `agent`: it is in the file of a helper, or the line is a side chain.
- `person`: any other.

Texts keep line ends and tabs. Terminal colour codes, other control characters and bidi characters are taken out.
Each text is masked, then cut at 16 KiB. `Length` is the size of the whole text in the file, before any cut. The
data of a picture or a document is never kept. When the line reader cut a string, the last 1 KiB of what it kept
is dropped too, so that no half of a secret is shown.

## Files made new

`Action.Created` holds the paths a call created, only where the agent's own log says so and the call ended well.
Empty means unknown, never "not created". Old records without the field still load.

| Agent | What says it |
|---|---|
| Claude Code | The result of `Write` with `toolUseResult.type` `create` |
| Codex, and patches of Copilot CLI and opencode | `*** Add File:` in `apply_patch` |
| Gemini CLI | The result of `write_file` starts with "Successfully created and wrote to new file" |
| opencode | `metadata.exists` of `write` is `false` |
| Copilot CLI | The `create` call |

## Claude Code

Files: `.claude/projects/<folder>/<session>.jsonl`, and the `.jsonl` files below
`.claude/projects/<folder>/<session>/subagents/`, at most 4 folders deep. A helper agent has the file name as its
session and the session that started it as `ParentSession`.

| Tool | Kind | Target | Detail |
|---|---|---|---|
| `Bash` | command | the command | its description |
| `Read` | file_read | the path | |
| `Write`, `Edit`, `NotebookEdit` | file_change | the path | |
| `Grep`, `Glob` | file_read | the pattern, then `in <path>` when given | |
| `WebFetch`, `WebSearch` | web | the address or the query | |
| `Agent`, `Task` | helper_agent | the kind of helper | its description |
| `AskUserQuestion` | question | none: the question is the model's words | |
| `Skill` | other | the skill | |
| `mcp__<server>__<tool>` | tool_server | `<server>/<tool>` | |
| any other | other | none | |

A result is `refused` when the line has `toolDenialKind`, or when an error result starts with one of the two
sentences below. `RefusedBy` says who: `user-rejected` and the two sentences are the `person`;
`permission-rule` and `automode-blocked` are a `rule`; any other kind leaves it empty.

- `The user doesn't want to proceed with this tool use.`
- `The user doesn't want to take this action right now.`

Other words do not count. The output of a failed command starts with `Exit code`, so it cannot pass for a refusal.
A tool server's error that starts with one of these sentences would be read as refused.

## Codex

Files: `.codex/sessions/<year>/<month>/<day>/rollout-*.jsonl` and `.codex/archived_sessions/rollout-*.jsonl`. A
file moves from the first place to the second, so every ID comes from the session named in `session_meta`, not
from the path. A file without that line is named after itself.

The words (messages and reasoning summaries) and the lines `session_meta` and `turn_context` were checked on
real files. **Tool
calls and their results were not seen in a real file: they are read after the published format of the
open-source Codex CLI.** Of `event_msg` lines only `token_count` is read. `encrypted_content` and raw reasoning are never kept.

| Tool | Kind | Target | Detail |
|---|---|---|---|
| `shell`, `shell_command`, `exec_command`, `local_shell`, `container.exec` | command | the command; the script of `bash -lc` | `in <workdir>` when it is not the project |
| `apply_patch`, also as a command | file_change | the files of the patch | |
| `web_search_call` | web | the query | |
| `mcp__<server>__<tool>`, or with `namespace` | tool_server | `<server>/<tool>` | |
| `view_image` | file_read | the path | |
| any other | other | none | |

A call failed only when a field says so: `success` of the output object is false, or `metadata.exit_code` of the
JSON around the output is not 0. Words are never read. Codex's file has no field for a refusal, so no call of
Codex is `refused`.

A request is by the `program` when its role is `developer` or it starts with `<environment_context>`,
`<user_instructions>` or `# AGENTS.md`.

## Copilot CLI

Files: `.copilot/session-state/<id>.jsonl` and, in later versions, `.copilot/session-state/<id>/events.jsonl`.
The format was checked on real files of 2025 (2026-12-24): no line was unreadable. The project is what
`session.start` names, else empty. A call comes from `tool.execution_start`, or from `toolRequests` of the model when that is
first.

| Tool | Kind | Target | Detail |
|---|---|---|---|
| `bash`, `powershell` | command | the command | its description |
| `view` | file_read | the path | |
| `create`, `edit`, `str_replace_editor`, `apply_patch` | file_change | the path, or the files of the patch | |
| `grep`, `rg`, `glob` | file_read | the pattern, then `in <path>` when given | |
| `web_fetch`, `web_search` | web | the address or the query | |
| `task` | helper_agent | the kind of helper | its description |
| `ask_user` | question | none | |
| with `mcpServerName` and `mcpToolName` | tool_server | `<server>/<tool>` | |
| any other | other | the skill for `skill`, else none | |

A result is `failed` when `success` is false. With the error code `rejected` it is refused by the `person`, with
`denied` by a `rule`.

## Gemini CLI

Files: `.gemini/tmp/<project>/chats/session-*.json`, one JSON value that is written again on each change, and
`session-*.jsonl`, one message a line with `$set` lines that repeat all messages. The format was checked on
real files (2026-12-24): no line was unreadable. The project is the first line of
`.gemini/tmp/<project>/.project_root`, else empty.

| Tool | Kind | Target | Detail |
|---|---|---|---|
| `run_shell_command` | command | the command | its description |
| `read_file`, `read_many_files`, `list_directory` | file_read | the path or paths | |
| `search_file_content`, `grep_search`, `glob` | file_read | the pattern, then `in <path>` when given | |
| `write_file`, `replace` | file_change | the path | |
| `google_web_search`, `web_fetch` | web | the query; the addresses in the prompt | |
| `<server>__<tool>`, `mcp_<server>_<tool>` | tool_server | `<server>/<tool>` | |
| any other | other | none | |

The status `success` is done, `error` failed, `cancelled` refused by the `person`; any other is open.

A file that repeats itself has no offset that says what is new. The cursor keeps the file's size and change
time, and a short hash of every call, text, thought and usage that was given, at most 8192. What is as old as the
oldest forgotten one counts as given: nothing comes twice. A file that was cut in the middle of a write gives
`ErrHalfWritten` and nothing; the next read takes it.

## opencode

One database: `.local/share/opencode/opencode.db`. The path of a session is that, `#` and the session ID, and only
that form is accepted. `Discover` gives the sessions whose row changed, or (new tables) that got a message, since
the time; `Size` is 0. The field names of the new tables were seen in a real database. The old tables are read
after the published format.

| Tables | Read |
|---|---|
| new | `session_v2`, `session_message` |
| old | `session`, `message`, `part` |

A session is read from the new tables when it has messages there, else from the old ones. Both give the same ID to
a call. They give different IDs to words, so a session that moves is read in the new tables from the start, and
what is as old as the last part given from the old ones counts as given.

| Tool | Kind | Target | Detail |
|---|---|---|---|
| `bash` | command | the command | its description, else `in <workdir>` |
| `read` | file_read | the path | |
| `write`, `edit`, `patch`, `apply_patch` | file_change | the path, or the files of the patch | |
| `grep`, `glob`, `list` | file_read | the pattern, then `in <path>` when given | |
| `webfetch`, `websearch` | web | the address or the query | |
| `task` | helper_agent | the kind of helper | its description |
| `question` | question | none | |
| any other, also a tool server's `server_tool` | other | the skill for `skill`, else none | |

A tool server's tool has no mark that tells it from a plain tool, so it is `other` under its name. The path is
`filePath` or `path`. A call is `done` with status `completed`, `failed` with `error` or an exit code that is not 0,
and open else. A call is given once its input is whole. A call is `refused` when its error starts with one of
opencode's two sentences (rejected: the `person`; a rule: `rule`). Those sentences were not seen in a real file.

`By` of a request is `program` for a `synthetic` message or part, `agent` in a session that has a parent, else
`person`. `system`, `compaction` and the switch messages give nothing. Attached files give no entry.

The database is live, so:

- The path is looked at before and after the open. No link is followed below home. The database and its `-wal`,
  `-shm` and `-journal` must be plain files of the person. None of them is opened a second time, because closing
  that would drop SQLite's locks.
- It is opened read only, never as immutable, with no checkpoint. One `Read` is one read transaction, ended when
  the batch is full or after about 150 ms (one large message is read to its end). A statement waits 200 ms for a
  lock, then `Read` gives `ErrBusy`: try again later.
- A database in the log mode with no `-wal` beside it gives `ErrBusy` too: SQLite would have to write a log to read
  it. Apple's SQLite keeps the log when a program closes.
- A table or column that is missing gives `ErrSchema` and nothing.
- A message that is not complete is read again until it is, or until the model wrote a later one. Its words wait
  until then. The cursor's `Offset` is the time of the first such message, in milliseconds, and `Seen` holds what
  was given from there on. A deleted or reverted message changes nothing that was given.
- Every query uses an index. Only the session tables are read in full.

The files in `.local/share/opencode/storage/`, of much older versions, are not read.

## Rules

| Rule | Test |
|---|---|
| No words of the person, answers, thinking, file contents or command output in an Action, and under `ActionsOnly` nowhere | `TestNothingOfTheContentIsTaken`, `TestActionsOnlyGivesNoEntry` |
| Every text of an entry is masked | `TestEveryKindOfEntryIsMasked`, `TestPrivateKeyWithoutItsEnd`, `TestEndOfACutStringIsDropped` |
| Project, Target and Detail are masked with the masks of `agentcheck`, plus those in `mask.go` | `TestSecretsAreMasked` |
| No control or bidi character leaves the package | `TestControlCharacters`, `TestEntriesHaveNoControlCharacters` |
| No link is followed below home, only plain files of the person are read | `TestLinksAndSpecialFiles`, `TestWrongOwner` |
| Only the session file paths above are read | `TestPathsOutsideAreRefused`, `TestReadersWithNothingInstalled` |
| The other agents hold to the same: content, masks, links | `TestCodexSecretsAndLinks`, `TestCopilotSecretsLinksAndBrokenLines`, `TestGeminiSecretsLinksAndBroken`, and each `EveryKind` test |
| A file that moves or is written again keeps its IDs and gives nothing twice | `TestCodexEveryKind`, `TestGeminiWholeFile`, `TestGeminiLines`, `TestGeminiBatchesAndTheBoundOfSeen` |
| The same file read twice, or a line written twice, gives one action; entries keep their IDs | `TestDuplicateLines`, `TestJoinOverTwoReads`, `TestEntryIDsStay` |
| A replaced or shorter file is read from the start, with the same IDs | `TestReplacedAndShortened` |
| A last line with no newline waits for the next read | `TestCutLastLine` |
| opencode's database is never written, and a writer is not held up | `TestOpencodeReadsTheLogAndWritesNothing`, `TestOpencodeWriterIsNotHeldUp`, `TestOpencodeLockedDatabase` |
| No link is followed to the database or beside it | `TestOpencodeLinks` |
| Every query of opencode uses an index | `TestOpencodeQueryPlans` |
| A call that ends later is an update; nothing is given twice | `TestOpencodeCallOverTwoReads`, `TestOpencodeOldFormat`, `TestOpencodeBothFormats`, `TestOpencodeBatches` |

## Limits

| Limit | Value |
|---|---|
| Kept of one JSON string | 64 KiB; the rest is read and dropped |
| One line after that cut | 1 MiB; a longer one is skipped and counted |
| Depth of JSON | 64 |
| Content blocks in a line | 256 |
| Model name | 128 bytes |
| One count of one call | 100 million |
| Calls of a model remembered in a cursor | 16 |
| Open calls per file | 256, the oldest goes first |
| Ended calls remembered per file | 1024 |
| Actions and updates, or usages, per `Read` | about 500, then `More` |
| Parts remembered of a Gemini file, or of an opencode session | 8192 |
| One value of the opencode database | read in pieces of 64 KiB; past 256 MiB it is skipped and counted |
| Messages listed at a time | 64 |
| Lock wait, read transaction | 200 ms, about 150 ms |
| `.project_root` | 4 KiB |
| Files per `Discover` | 4096, newest first |
| Folder entries per `Discover` | 100,000 |
| Target, Detail | 4 KiB, 512 bytes, cut with `…` |
| `Text`, `Removed`, `Added` of an entry | 16 KiB each, cut with `…` |
| Entries per `Read` | about 500 or 4 MiB, then `More`; the line that passes it is read to its end |

A result of many MB still closes its call: only its long strings are cut, so the line stays small.

## Depends on

`agentcheck` (the masks), `fsx`, `golang.org/x/sys/unix` and the SQLite of macOS (cgo). The binding is not shared
with `perms`: a common package would have to take statement texts from its callers. Only `store/` depends on it yet.

## Test

```sh
go -C core test -count=1 ./agentlog
go -C core test -count=1 -run '^$' -fuzz '^FuzzLine$' -fuzztime 30s ./agentlog
go -C core test -count=1 -run '^$' -fuzz FuzzCodexLine -fuzztime 30s ./agentlog
go -C core test -count=1 -run '^$' -fuzz FuzzCopilotLine -fuzztime 30s ./agentlog
go -C core test -count=1 -run '^$' -fuzz FuzzGemini -fuzztime 30s ./agentlog
```

Every session file and database in the tests is written by the test; the databases with `/usr/bin/sqlite3`.

## Not finished

- A reader for Cursor, the rules, `serve` and the command line. What the readers give is kept by `store/`.
- A mask can miss a secret in an unusual form. A command is recorded as it was given, with any text written inside it.
- A helper written into the file of its session is not told apart from that session. Helpers of Codex and Gemini
  CLI are not linked to the session that started them, and Gemini's helper files are not listed.
- The one-line target and detail keep the letters of a terminal colour code, so a secret between such codes is
  not masked there. The texts of entries are.
- A Codex output longer than 64 KiB loses the exit code that stands after it, and reads as done.
- The masks do not know: a secret with no name and no known form (a password alone in a file), a password in XML,
  in a table or after a name that says nothing, a Mailgun `key-` key, a database address with `/` in its password,
  and the body of a private key whose `BEGIN` line is not in the text.
- The rest of a cut text is not read on demand yet.
- opencode: in a session that moved to the new tables, words of a message that was not complete at the move may
  not be given. A change to a session of the old tables is seen only when its row changes.
