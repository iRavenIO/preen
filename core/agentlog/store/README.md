# core/agentlog/store

Keeps what `core/agentlog` reads, and the collector that fills it. It sits between the readers and the later
parts: `serve`, the command line and the window.

## Files

| File | What it does |
|---|---|
| `store.go` | `Store`, the folder, the setting, `Clear`, the locks |
| `collect.go` | `Collect`, and the limits of age, size and free disk |
| `segment.go` | The day files and their lines |
| `state.go` | The cursors, the faults of each agent and the gaps |
| `seen.go` | The memory of duplicates |
| `query.go` | `Actions`, `Entries`, `Sessions`, `Activity`, `Tail` |
| `activity.go` | The sums of today kept between two ticks of the live page |
| `usage.go` | The sums of tokens and cost, and `Usages` |
| `session.go` | One session with its helpers: `Overview`, `Lanes`, `Steps`, `Step`, `AgentsWith` |
| `files.go` | `Files`, `Context` and the list of helpers of one session |
| `compact.go` | The compact form of a session and `SessionCache` |
| `runs.go` | The list of sessions, each run once: `Runs`, and its compact form |
| `export.go` | `Export` as JSON lines or plain text |
| `writes.go` | `Done` and `EachFileAction`: what `../hold/` reads to say which files a session made |
| `programs.go` | `PutPrograms`: the programs `core/agentlog/seen` found, as lines |
| `programtree.go` | `Programs`: the programs of one session |
| `status.go` | `Status` |
| `store_test.go`, `usage_test.go`, `session_test.go`, `files_test.go`, `runs_test.go`, `programs_test.go`, `activity_test.go`, `tick_test.go` | Tests |

The log's folder is `~/Library/Application Support/preen/agentlog` (`DefaultDir`):

| Name | Content |
|---|---|
| `YYYY-MM-DD.jsonl` | The actions, entries, usages and programs of one day in UTC, by their time |
| `setting.json` | On or off, `everything` or `actions`, and since when it is on |
| `state.json` | Where each file was read to, and what failed |
| `cleared.json` | When the log was last cleared |
| `seen` | Which session each call was stored under |
| `collect.lock`, `write.lock` | One collector at a time; one writer at a time |

## How to use it

```go
s, err := store.Open("/private/tmp/demo/agentlog", store.Options{Home: "/private/tmp/demo/home"})
err = s.SetSetting(true, store.KeepEverything)
_, err = s.Collect(ctx)
page, err := s.Actions(ctx, store.Filter{Text: "make"}, store.Page{})
```

## Rules

- **Off until it is turned on.** Off means that no agent's file is read and nothing is collected. Turning off
  keeps the log. What agents did while it was off is read from their files when it is turned on again.
- **Private.** The folder is 0700 and every file 0600, both owned by the person. No link is followed, neither for
  the folder, the support folder above it, nor a file. Root keeps no log.
- **Nothing raw.** The readers mask. A record with a control character other than a line end or a tab is refused.
- **Order of safety.** Lines first, cursors after. A crash can write a line twice and loses none; the same ID
  twice is one.
- **A call that ended** is written again with the same ID, in the day of its start. The last line counts.
- **A broken line** is skipped and counted when read, and the next append starts on a new line.
- **Copied calls.** A resumed or forked session copies old lines. A call already stored under another session is
  not stored again, nor are its entries. Words that belong to no call are not compared. The newest 200,000 calls
  are remembered: a copy of an older one is stored a second time, under its new session.
- **Limits.** 30 days, 1 GB with `everything` and 200 MB with `actions`, the oldest day first. Changing to
  `actions` keeps the older entries, but the smaller limit then holds and can remove the oldest days. Today is
  never removed: when it alone reaches the limit, nothing more is written until tomorrow (`ErrFull`).
- **Off.** Nothing is read from an agent. What is stored still leaves by age at each `Collect`.
- **A search that was cut** (too many session files) is told in the agent's error, and the next one starts at
  the same place. New files are read oldest first; words that another session brought are not stored again.
- **`state.json`** is not written when nothing changed, except the time of the last run once a minute. It holds the
  newest action of each agent, so that `Activity` opens no older day. With many sessions it has megabytes, so a store
  with a `Cache` writes the place of the reading at most every two minutes (`stateEvery`) and keeps the newer one in
  memory. A clearing, a removed day, a gap and a fault are written at once. After a sudden end the lines since the last
  write are read again, and the same ID twice is one. When another process wrote the file, the one in memory is dropped.
- **The disk.** With less than 2 GB free, or 2% of a disk under 100 GB, nothing is written (`ErrNoRoom`).
- **Clear** removes the log and the memory of duplicates, keeps the cursors and the setting, and stores nothing
  older than the clearing afterwards. Folders and paths leave the cursors and are learned again.

## Tokens

A usage is a line of its own kind (`u`), kept with either choice. The last line of an ID counts, also when it stands
in another day, so a second read, a crash before the cursors were written and an update never add up twice. A copied
message of a resumed session is not stored again. Usages are under the same age, size and clear rules.

`Sessions` gives `Tokens` (the four parts, `Calls`, `Cost` of the calls with a price, `Unpriced`, `Recorded`) and
`Models`. `Activity` gives the same for today. `Recorded` false means not recorded, which is not zero. A session
with calls of a model and no action is listed when the filter names no kind, result, text or mark; such an agent
has no `Last` in `Activity`. `Usages(agent, session, page)` gives the calls of a session, oldest first.

With a `SessionCache`, `Activity` keeps the sums of today by segment and by how far each was read, and reads only
what was appended. It begins anew when the day or the time zone changes, when the log was cleared, and when a
segment was removed, cut short or written anew (another file, or other bytes before the place read). A damaged line
that takes the place of a good one sends the day back to the full reading. The answer is the same either way;
`activity_test.go` compares both. Dollars are summed in millionths of a millionth, so the last digits of a cost
can differ. The cache also keeps the memory of duplicates between two collections, while `seen` is the same file;
`Collect` reads it only when a batch has something to store.

`tick_test.go` writes about 300 MB of made-up sessions and wants a tick (collect, tail, activity, status) under
20 ms of processor time. Skip it with `-short`.

`Status().UsageSince` is from when usage is recorded. A record from before has none for what was already read: old
files are not read again. A new record holds them from seven days before its first run.

Lines of this kind are skipped by a version of Preen that does not know them.

## One session

A session is named by agent and session id (`SessionKey`). Its **helpers** are all sessions whose chain of parents
leads to it. A loop in the chain ends, and at most 1,000 helpers are read (`HelpersCut` says so). A helper asked
by itself is a session of its own and names its parent. Should lines name two parents, the smaller name holds.

- **Steps** are the words (request, answer, thought) and the actions. Outputs, changes and whole commands belong to
  their action. A thought is a step only where the store holds it.
- **Requests** are those asked by a person in the session itself. A step belongs to the latest request at or before
  its start, a helper's step too. Steps before the first one, and all steps when no words are kept, are in the group
  with an empty request id. At one time, a request stands before the other steps.
- **A step without a time** stands with its neighbours in stored order (in a batch of the collector the actions are
  written before the words). It is ordered by the neighbour's time, which is never shown.
- **State** is `working` when the newest time of a line of the session or of a helper is within 2 minutes of now, or
  within an hour while an action has no result. Else it is `ended`. It does not say that a program runs: an agent
  that was ended in the middle never closes its last call.
- **Lanes** hold at most 5,000 marks. Above that, neighbours of one lane are joined: the mark says how many (`n`),
  is `failed` or `high` when one of them is, and names that one. The requests are joined only when they alone are
  too many. A mark holds no text.
- **Figures** count the helpers; `Own` counts the session alone. A span limits figures and lanes, not the requests.
- **The tokens of a step** are given only when exactly one call of that session ended at the step's time or ran
  across it.
- **Files** (`Files`) come from the `file_read` and `file_change` actions of the session and its helpers. One file is
  one path after lexical cleaning, a relative one joined to the project of its action, case exact; the disk is never
  asked. When the changes of an action name paths, those count, not its target. `Added` and `Removed` count the lines
  of changes that did not fail and were not refused or open, without the equal lines at both ends. `AtLeast` says
  that a text was cut or is not kept. At most 5,000 files, those with the most changes, then reads. `Steps` with
  `Path` finds the same actions.
- **Context** (`Context`) has a point for each call of the session itself. Above 2,000 the first, the last, the calls
  after a compaction (the newest first) and the fullest of equal parts stay.
- **The helper list** of `Overview` has the helpers inside the span, newest start first, at most 200. Actions and
  tokens are those of the span. The title is the first thing the helper was asked, empty when no words are kept.
- **The compact form** holds times, kinds, results, places in the day files, hashes, the session ids, model
  names, paths of files and counts of lines: no other word of a person or an agent. `Options.Cache` keeps that of the 2 sessions asked last, at most 64 MB.
  It reads only what the days gained. It is read anew when a day went or was replaced, or a session got a parent,
  and it is dropped when the log was cleared.

## Programs

A program that ran under an agent is a line of its own kind (`p`) in the day of its start, written again in full
when it ends or reaches a new host. The last line of an ID counts. Keeping time, size limit, Clear and file rights
hold for it as for every line. A program that ran before the watch and started before the kept days, or before the
last Clear, is kept in the day it was seen. Programs are not actions: `Actions`, `Activity`, `Sessions`, `Runs`,
the figures and `Export` do not see them. `Tail` only sets `Programs`. A version of Preen that does not know the
kind skips these lines and counts no damage; its `Tail` counts them towards a page. No version with a store was
released.

```go
err := s.PutPrograms(ctx, changes, names)          // after each tick of a seen.Watcher
s.ForgetPrograms()                                 // before the first tick of a new watcher
got, err := s.Programs(ctx, key, store.Span{}, watcher.Alive) // nil when nothing watches
```

- `PutPrograms` writes new and ended programs at once, and a new connection at most once in 10 seconds per
  program. A connection held back is written by a later call, or with the end. It is lost when the watch stops
  before that. A host name is kept when `names` knows one. With `actions` no arguments are kept.
- At most 100,000 programs a day are kept. The others, and those the watcher left out, are counted (`LeftOut`).
- A call that was read before a Clear stores nothing. It returns `ErrOff`, `ErrFull` or `ErrNoRoom` as `Collect`
  does, but it removes no day: the next collection does.
- Other lines of the kind: `watch:` says when programs were watched (one a day for each watcher), `left:` how many
  were not kept.

`Programs` reads all days once. Its rules:

- The **roots** are programs that are the session's agent. An agent inside the tree of another starts a match of
  its own for itself and what is under it.
- A root whose arguments name a session by its id (a whole word, or `SessionIDs`) gives all under it to that
  session. Else each program goes to the sessions of that agent whose project is the root's folder and that have a
  line within 2 minutes around the program's start (for the root: around its run). A session between its first and
  last line counts as at work. Helpers count as their parent session. When several fit, the program is listed for
  each with `shared`; none is chosen. The parents of a listed program are listed with it.
- **Explained**: a direct child of the agent is explained by a `command`, `tool_server` or `helper_agent` action
  that began at most 5 s after it and had not ended 5 s before it, the nearest start first. An action with no end
  explains 5 minutes back, or without limit while it is open and its session works. What the child starts takes the
  same `action`. All others are `unlogged`. The agent's own process has neither.
- `running` needs `live` to say so. A program with no end that is not alive is `end_unknown`.
- Parents come first, then by start. At most 5,000: the newest trees win, and never a child without its parent
  (`Cut`). `Since` is when watching began, set only when after the start of the session.

### With the monitor

`filelines.go` keeps what programs did to files.

- The events of one program, path and minute are one line: the operations, a count, the first and last time.
- Under `node_modules`, `.git`, `.cache`, `Caches`, `__pycache__`, `build`, `dist`, `target`, `.build` and
  `DerivedData` only the folder is counted.
- The cap is 5,000 file lines for one agent's tree and day, and 20,000 for one day. What is over is in `left_out`.
  The cap is by tree, not by session, because a session is found only when the log is read.
- File lines and the `mon:` lines (when the monitor was heard) are kept, cleared, limited and protected as programs.
- `Programs.Source` is `monitor`, `list` or `both`; a program has `exit` and `short` (under 2 s). With `both`,
  `MonitorSince` is the start of the earliest heard time that reaches the end of the session, and zero when none does.
- `Files` adds `by_program`; a file that no action of the log names has `state` `seen_by_mac`: changed by a program,
  not in the agent's log. `Changes.Files` says that such lines were written.

## The list of sessions

`Runs(filter, page)` gives each run once, the one with the latest line first, ties by agent and id. `Sessions` stays
as it was, one row per session.

- **A run** is a session with no parent, or whose parent is not in the log. Its helpers at any depth are counted in
  it, all of them (the page of a session reads at most 1,000). Helpers that form a loop make one run, named by the
  smallest id of the loop.
- **A row** has the sums with helpers, `Failed`, `Marked`, `High`, `Helpers`, first and last time, the project and
  `Title`. The title is the first request of the person in the session itself, cut as `Overview` cuts it, and empty
  when none is kept. A request without a time counts only when no request has one. `State` follows the rule under
  [One session](#one-session).
- **Shape** is four lanes (`model` calls, `commands`, `files`, `look` for marked actions). The time from first to
  last is cut into 40 equal parts, one digit each: how many marks begin there, 1 to 9 on a scale up to the greatest
  part of all four lanes of the run, rounded up, so something never shows as 0. A run with no length has all in the
  first part.
- **Filters** choose a run when it or a helper matches: agent, project, session, needs a look, and kind with result
  (of one and the same action). A span is met when the run's first to last overlaps it. Text is looked for in the
  title and the project. The sums are always those of the whole run.
- **Pages.** The token is the place of the last row given. While new lines come, the pages asked one after another
  give no row twice and leave out no run that did not change. A run that went on moves up and can be missing from
  the later pages. A helper given as its own row, whose parent comes into the log afterwards, is counted in the
  parent from then on.
- **The form** holds the actions and calls of all days as compact items, and of each session its name, times, title,
  and the place and hashes of its projects. The titles are its only words; the project is read from the day file.
  `Options.Cache` keeps one, dropped by the same rules as that of a session, and not kept when it is over 64 MB.
  Days are read at the same time, one per processor.

## Collect

The first run reads the files changed in the last seven days, later runs those changed since. It takes one batch
of each agent in turn. A cancelled run keeps what it stored and the next goes on. A second collector, also in
another process, gets `ErrBusy`. A fault of one agent is kept in `Status` in plain words and stops no other.
A pause of more than five minutes between runs is kept as a `Gap`.

## Queries

An action keeps the marks of [agentlog/look](../look/README.md) in `look` (`rule`, `high`, `why`); the filter
`NeedsLook` keeps the marked ones, and `Activity` counts them. Lines written before the marks have none.

`Filter.Matches` applies a filter to what `Tail` gave. Pages hold at most 200. `Actions` is newest first; its token stays right while new lines come. `Entries` is
oldest first. A text search stops after two seconds with `Cut` and a token to go on. Queries hold no lock. With
a 100 MB log each takes under 20 MB. A query places every line of one day in memory, about 80 bytes each, so a
single day of near 1 GB could pass 64 MB.

## Depends on

`agentlog`, `agentlog/price`, `paths` and `golang.org/x/sys/unix`. `core/serve` and `core/cmd/preen` use it.

## Test

```sh
go -C core test -count=1 ./agentlog/store
go -C core test -count=1 -race ./agentlog/store
go -C core test -count=1 -run SpeedAndMemory -v ./agentlog/store
go -C core test -count=1 -run RunsSpeed -v ./agentlog/store
```

Every test uses temporary folders. The speed test writes 100 MB of session files; `-short` leaves it out.

## Not finished

- No window uses the store.
- `Export` writes actions, not entries.
- `Sessions` and a filtered `Export` read the whole log.

`facts.go` reads what the programs of a session are judged by. With a `SessionCache` it keeps one part for each
day file and agent, and reads only the new bytes. A day that is gone, shorter or replaced loses its part, and Clear
drops all. The parts take at most 96 MiB by estimate; an agent above that is read anew each time.

`living.go` says which living agent processes fit a session now (`Living`), for Pause and Stop (`../control/`): a session that ended before is no rival, two at work are. A process started for one session may work on a newer one: then it is `shared`.
