# core/cmd/preen

The `preen` command: the engine for a terminal, and the program the window starts with `preen serve`. A command
reads its flags, calls the engine and prints. The safety rules are in the engine.

## Files

| File | Commands |
|---|---|
| `main.go` | The root command and exit codes |
| `scan.go`, `clean.go`, `clean_uninstall.go`, `overview.go` | Scan, clean, uninstall |
| `apps.go`, `files.go`, `files_dupes.go`, `sizes.go` | Apps, large files, duplicates, folder sizes |
| `memory.go`, `startup.go`, `startup_texts.go`, `permissions.go` | Memory, startup items, permissions |
| `protect.go`, `protect_act.go`, `agents.go` | Protection; the check of agent files |
| `agentlog.go` | `preen agents log` and `preen agents activity` |
| `agentsaccess.go` | `preen agents access` |
| `agentsession.go` | `preen agents session` |
| `agentcontrol.go` | `preen agents pause`, `continue`, `stop` and `held` |
| `agentcut.go` | `preen agents cut`, `uncut` and `cuts` |
| `agentcut.go` | `preen agents cut`, `uncut` and `cuts` |
| `agenthold.go` | `preen agents hold`: the files a session made, listed and held |
| `net.go`, `firewall.go`, `data.go` | Network, firewall, data files |
| `wifi.go` | `preen wifi` |
| `updates*.go` | `preen updates` |
| `root.go`, `rootscan.go` | `sudo preen root` |
| `ignore.go`, `roots.go`, `rules.go`, `log.go`, `doctor.go`, `version.go` | Lists, log and checks |
| `serve.go` | The line protocol, see `core/serve` |
| `format.go` | Shared output |
| `terminal.go` | Makes names and messages safe for the terminal |

## Use

```sh
preen agents scan --project ~/code/app
preen agents scan --json
preen agents access                 # --project DIR, --json
preen agents ignore add ~/.claude/CLAUDE.md
preen agents ignore add ~/Library/LaunchAgents/com.example.job.plist
preen agents ignore add --cron cron:<hash, as scan prints it>
preen agents ignore list
preen agents ignore remove ~/.claude/CLAUDE.md
```

```sh
preen agents log on                 # or: on --actions-only
preen agents log --agent claude-code --since 2h --result failed
preen agents log --session ID --full
preen agents log --follow --search make
preen agents log --look              # only actions that need a look
preen agents activity --json
preen agents log status
preen agents log off
preen agents log clear
preen agents session <id>          # --agent <name>, --steps 50 (0 to 1000), --files, --programs, --json
```

`agents log` shows what AI agents did, the newest last, 50 unless `--limit` says otherwise: time, agent, kind,
target, result, duration. It reads what is new first, and says so on stderr when that takes over a second. The
filters are `--agent` (short id or name), `--session`, `--project`, `--kind`, `--result`, `--since` (a span like
`2h` or a day like `2026-12-24`) and `--search` (in the entries too). `--look` shows only the actions that need a
look. Such a line starts with `!`, with `!!` when a mark is high, and its reasons stand below it; JSON has them in
`look` (`rule`, `high`, `why`). The rules are in [agentlog/look](../../agentlog/look/README.md). `--full` adds the
entries of each action, and
with `--session` the requests and answers of that session. `--json` gives one object per line. `--follow` goes on
until Ctrl-C. While the log is off both commands say so and exit 1. `log clear` asks for the word yes at a
terminal; without a terminal it refuses, and no flag stands for the yes.

`agents session <id>` shows one session: its head, the figures (with the helpers, and the session alone), the
requests and the last steps (20, `--steps` 0 to 1000), the newest last. `--json` gives one object for the head and
requests, then one per step. `--files` shows in their place one line for each file it read or changed, with the
counts and lines; with `--json` one object per file and a last one, `{"cut":...,"helpers_cut":...}`, that says whether the list was cut. When two agents have a session of that id it names them and asks for `--agent`.

`--programs` shows the programs the session really started, as a tree: start, name, process number, masked
arguments, the hosts under each program, and "not in the agent's own log" at the end of a line that no action
explains. The command watches nothing: no command reads the list of processes, `log --follow` neither. It shows what
the watch of the window stored, so a program with no end says "end not recorded", also while it runs. With `--json`
one object per program, then one with `hosts`, `since`, `left_out`, `cut` and `source`.

`agents activity` shows for each agent today's counts, its tokens and the last action: "836.5K tokens today", and
when the model has a list price "$1.97 at API prices" (what a plan holder does not pay), with the calls that have no
price named. "no tokens recorded today" is not zero: Copilot CLI writes none. JSON has `tokens`, `models`,
`tokens_since` and `prices_read_on`.

```sh
preen scan files --images --in ~/Pictures
```

This lists the pictures, the largest first. The window compares them; the command line cannot say which are alike,
and `preen clean` refuses them: similar photos are chosen in the window.

`preen scan cleanup` also shows a library Photos left behind (`*.migratedphotolibrary`, `*.migratedaplibrary`)
with its size and words, marked `[-]`. No selector of `preen clean` removes it.

`protect scan PATH` checks one file, a folder or an app and removes nothing. It follows no link, looks at no more than
20,000 files and folders, and names what it could not read. Ctrl-C stops it: it prints what it found and exits with 1.
With `--json` it prints the result as JSON.

```sh
preen protect scan ~/Downloads/Example.app
```

`agents access` changes nothing. It prints one block per agent: what it may do without asking and which file says
so ("Runs commands without asking: yes (~/.claude/settings.json)"), its tool servers, its hooks, and the files that
were not read in full. It runs the same check as `scan`. See `core/agentcheck/README.md`.

`agents scan` changes nothing. It prints each finding with its line, severity, reason and a masked excerpt, then
the jobs that run by themselves (hooks, scheduled tasks, launch jobs, cron lines), then what was not checked,
then the counts. `Nothing found.` is printed only when every file and job was checked; with something kept it says `Nothing new was found.`, since kept findings are not sent again. A hook or a task is kept
through its file, a launch job by its property list, a cron line by its key. A file of a
project is kept with `agents ignore add PATH --project DIR`.

The rules come from the signed file `agent-rules.pdat` beside the program in the app. A plain `go run` has none,
and the scan then says that nothing was checked.

Exit codes: 0 done, 1 failed or stopped, 2 wrong usage or a command that was refused before anything ran, 3 a run
with failed items, an app that did not quit, or a question answered with no.

`preen scan --module extensions` lists the plug-ins in the folders of your `Library`, with kind, version, identifier
and developer. Those of `/Library` are listed as blocked; `sudo preen root scan extensions` and
`sudo preen root clean extensions` handle them, and the root commands leave them out unless the module is named.
`--module all` includes them; a scan or clean with no module does not. Each needs its own yes and goes
to the Trash:

```sh
preen clean --module extensions --item "$HOME/Library/QuickLook/Example.qlgenerator"
preen clean --module extensions --item "$HOME/Library/QuickLook/Example.qlgenerator" --apply
```

`preen scan --module privacy` lists the history and cookies of browsers, with the profile and what a removal would
also do, and the lists of recent items. `--module all` includes it; a scan or clean with no module does not, so `clean --all` does not reach it.

```sh
preen clean --module privacy --item "$HOME/Library/Application Support/Google/Chrome/Default/History"
preen clean --module privacy --item "$HOME/Library/Application Support/Google/Chrome/Default/History" --apply
```

Without `--apply` it is a dry run. Each item needs its own yes, asked at a terminal with `--apply`, and goes to the
Trash. A running browser is refused with "quit <app> to clean". A dry run asks no yes, so it answers that the item
needs one.

A list of recent items is chosen by the path of its first file. After a real run that moved one, Preen ends the
service of macOS that keeps the lists. When it cannot, the report says "Log out and in again to see the change."
The Privacy page of the window offers the same items. No Overview scans or counts them.

```sh
preen clean --module privacy --item "$HOME/Library/Application Support/com.apple.sharedfilelist/com.apple.LSSharedFileList.RecentDocuments.sfl3" --apply
```

`preen wifi` lists the Wi-Fi networks this Mac remembers and marks the one in use when macOS says it. It
forgets nothing: the Privacy page of the window does that. `preen scan --module privacy` has no Wi-Fi rows.

`preen updates` lists newer versions of the apps in `/Applications` and `~/Applications`. It first says that the
server of each app is asked and sees your internet address. Newer versions come first, then a count for each other
state; `--all` names those apps and `--json` prints one object. A newer version that Preen cannot install, or that
is not for this Mac, has a line of its own. On a Mac with a proxy it asks nothing and says so. It installs nothing,
is refused as root, and
Ctrl-C ends it. It is the only command that asks the servers of other apps.

`agents pause <session>` and `agents stop <session>` list the programs and ask at a terminal: `yes` to pause,
the number of programs to stop. No flag stands for the answer. `agents continue <session>` asks nothing and
`agents held` lists the paused sessions. Each takes `--json`; pause, continue and stop also take `--agent`. The
command line watched nothing before, so programs that cut themselves loose earlier are not known to it.

`agents cut <session>`, `agents uncut <session>` and `agents cuts` (`agentcut.go`) are for the cut of a session's
network. They do not work yet: the helper takes requests from the app only, and each command says so. `cut` asks yes
at a terminal; no flag stands for it.

### Files a session made

```sh
preen agents hold <session> [--agent NAME] [--json] [--apply] [--all-made]
preen protect restore <quarantine id> --apply
```

Without `--apply` it only lists. `--apply` asks at a terminal for the number of files; no flag stands for the
answer. It takes the ticked files; `--all-made` takes every file the agent's log says it created. See
[core/agentlog/hold](../../agentlog/hold/README.md).

## Depends on

`core/engine`, `core/serve`, `core/agentcheck`, `core/protect` and others. Nothing imports this package.

## Rules

- Cleaning is a dry run without `--apply`.
- Control characters in text from the disk print as `?` and are escaped in JSON, so a name cannot move the
  cursor or fake a line.
- `protect clean` runs nothing when the list of kept findings cannot be read, and Ctrl-C stops it.
- `startup disable`, `enable` and `remove` with `--apply` are refused as root.
- The record of the agent log can be changed by an agent: every string of it goes through `plain`, and in JSON
  every character that is not printable is escaped. No test opens the log of the real home.
- The check of agent files never writes, moves or changes an agent file or a job. No test reads the real cron
  table or launchd folders.

## Test

```sh
go -C core test -count=1 -tags preentest ./cmd/preen/
```

Most tests need the `preentest` tag. They use a temporary home.

## Not finished

- `agents` cannot move a file to the Trash.

## Firewall lists

`preen firewall list show` prints every list, your own too. `list import FILE [--name N] [--action block|allow]`,
`list remove ID` and `list on|off ID` change them. All need `sudo`; without `--apply` nothing changes. They save
the files the helper reads, with the window's limits, and never run `pfctl`: the helper applies them at its next
tick. The window's Touch ID question has `sudo` as its counterpart here.
