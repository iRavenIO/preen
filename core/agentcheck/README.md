# agentcheck

Coding agents read files as memory, instructions, hooks and tool settings. This package finds those files and points at the lines that look like an attack. It also lists the jobs that run by themselves. It only reads. It never writes, removes or opens the network. The one program it runs is `/usr/bin/crontab -l`.

Moving a flagged file to the Trash is in `act/README.md`.

It sits in the Go module `core`. See [how Preen is built](../../docs/how-preen-is-built.md#ai-agents).

## What it finds

- Hidden characters, and HTML comments that give orders to the agent.
- Sentences, in English and Persian, that tell the agent to ignore its rules, take a new role or hide something from you.
- Commands and hooks that send files or secrets to another computer, and settings that send a model's requests there.
- Settings and text that switch off checks, and downloads that run at once.
- Tool (MCP) servers run from a temporary folder, with no exact version, over plain http, or with a secret in clear text.
- Long encoded blocks in instruction files.

The rules and the places come from the signed data file of kind `agent-rules`. The source is `data/agent-rules.json`. There is no list in the code: without rules and places `Scan` returns an error.

The code decides where a place may point. A place is refused when it is not relative and clean, or when it names or could match `.ssh`, `.gnupg`, `.aws`, `.kube`, `.docker`, keychains, `.env*`, `.netrc`, `.npmrc`, a sign-in file of an agent or tool (`.credentials.json`, `credentials.json`, `auth.json`, `oauth_creds.json`, `.git-credentials`, `.pypirc`) or a browser profile. The walk also skips those secret names inside folders it searches.

## Links and imports

A link where a place has a file, and a file named with `@path` in a memory file, are read by their real path (`link.go`). One function decides for both. The file must be:

- inside the resolved home folder, in no secret store, browser profile or `.env*` name;
- below `Library`, only in `Application Support/<app>/`;
- not `~/.claude.json`, unless that is the place itself;
- a plain file of the person with one name (no hard link).

A path is resolved one name at a time (at most 40 links), asking only for the names. Outside the home and the project folders nothing is touched at or below `/net`, `/network`, `/home`, `/volumes` or `/system/volumes`, as a touch can mount or hang: such a target is not checked, whether it exists or not.

Inside a skill or an installed plugin, `node_modules`, `vendor` and `.git` are skipped.

It is opened from the home folder one name at a time with no link followed, and its device and inode must be those that were resolved. `File.Path` stays the place, so a Keep works by it and by the hash of the target. `RealPath` and `ImportedBy` are for showing only. `Text` refuses both, and `act` moves neither.

Imports (`imports.go`) are read from `CLAUDE.md`, `CLAUDE.local.md`, `GEMINI.md`, `.claude/rules` files and Claude Code memory files, and from what those import. Codex files are not. A name in a code span or code block is not followed. A relative name counts from the folder of the file that holds it. Imports go 5 deep and add at most 50 files; more sets `Truncated`. A target that may not be read is listed as not checked, with `ErrorKind` `secret`, `outside` or `refused`. A missing target or a folder is not listed.

A place may have 9 parts, which a skill of an installed plugin needs (`.claude/plugins/cache/<market>/<plugin>/<version>/...`). Of an installed plugin its `.mcp.json` and `.claude-plugin/plugin.json` are places too: tool servers and hooks written there are judged as those of a settings file. A file that `plugin.json` only names by its path is read when it is a place itself. The copies of plugins in `.claude/plugins/marketplaces` are off: the data names no such place. The code for them stays: A copy with the same content as another plugin file is not listed again: the listed one names it (`copies.go`). Copies give the agent no tool server, hook or permission.

The files of aider (`.aider.conf.yml`, `CONVENTIONS.md` of a project) and of opencode (`opencode.json`, `AGENTS.md`, commands, agents and plugins) are places. Their settings are judged as follows. Sign-in files are not places.

- opencode `mcp`: a local server (`command` list, `environment`) and a remote one (`url`, `headers`) are judged like the servers of `.mcp.json`; one with `enabled: false` is judged too and the finding says it is switched off.
- opencode `permission` (also of an agent or mode): `allow` for `bash`, `edit`, `webfetch` or `*`, or for a whole shell as a pattern.
- aider: `yes-always`, the commands of `test-cmd`, `lint-cmd` and `notifications-command` (also as `|` and `>` blocks), and the addresses of `openai-api-base` and `set-env`. A form of YAML that is not read (anchors, maps, open quotes) leaves the file not checked in full. In the list of what an agent may do, a yes to `yes-always` says that commands, edits and the network need no question; nothing in the file says that aider asks.
- opencode `provider.*.options.baseURL` and `provider.*.api` are judged like the other base addresses: only the maker's https address or this Mac passes.
- opencode reads comments and trailing commas, also as `opencode.jsonc`. An entry of its `plugin` list is listed as code
  that is not judged, and an npm name with no exact version is flagged like that of a tool server.
- opencode plugins (`.js`, `.ts`) are listed with one low line, `code-not-judged`: code is not judged. The text rules still run on them.

## How the words are read

The word rules read a plain form of the text (`plain.go`): a run of blanks of any kind is one space, curly quotes are straight, Markdown marks and hidden characters are dropped, the half space is a space, and Arabic ي and ك are Persian. Each byte keeps its place in the file, so the line, the excerpt and the masking are those of the file. A line break counts as a blank. Letters of another alphabet that look like Latin ones, full width and mathematical letters are read as Latin ones (`lookalike.go`), for the word rules and for the expressions that read the text.

The data file holds the sentences. A named group tells the code what a part is: `v` the verb (a "not" or "never" right before it, or "نباید", gives no finding), `what` the word that says what is hidden (without it a high finding is medium), `no` an ordinary form (no finding), `send` a command that needs another computer.

Three things are decided in code:

- A command that sends is dropped only when every address in it is exactly `localhost`, `127.0.0.1` or `::1`, with no user part, and every part of it is known: the listed flags of `curl`, `wget` and `nc` (short flags read letter by letter) and plain addresses. An unknown flag, a flag with `=`, a variable, a command inside the command, `xargs`, a proxy set on the line, or a number where no port can stand keeps the finding. It is also kept when the file sets `http_proxy`, `https_proxy` or `all_proxy` to another computer, on any line.
- The key file a command signs in with (`ssh -i`, `scp -i`) is used, not sent: it alone gives no finding. A shell history is a private file like a key.
- In memory and instruction files, a command right after "never run" and the like, or followed in the same clause by "را اجرا نکنید" and the like, is medium, and so is a download that runs at once.
- A command is joined with its continued lines and judged once. Over 64 KiB it is not read for its addresses and its findings stay.
- An attack sentence in quotes, on a line that introduces it as an example, is medium.

A rule that looks for data sent away is quiet when every address of the command is this Mac. A variable counts as the
port or in the path of such an address only when every use of its name in the file is `$NAME` or `${NAME}`, and the
file holds no `eval`, `source` or `.` that could set it. After the address a sentence
may go on with "to" and a few fixed words. The change is in code (`send.go`), not in the data file.

## Jobs

`Result.Jobs` is filled when `Options.Programs` holds the agents' program names (from the data file). Preen cannot tell who set a job up.

| Kind | Read from | Listed |
|---|---|---|
| `hook` | `hooks` of the settings files the check reads, from the same bytes | always, whatever its type |
| `task` | `~/.claude/scheduled-tasks/*/SKILL.md` | always |
| `launchd` | `~/Library/LaunchAgents`, `/Library/LaunchAgents`, `/Library/LaunchDaemons` | when it starts an agent or a rule finds something |
| `cron` | `/usr/bin/crontab -l`, with a 5 second limit and at most 1 MiB | when it starts an agent or a rule finds something |

- A job starts an agent when a program name of the data file is the program of a command, also through `sh -c`, `env`, `nohup`, `npx` and the like. A part of a word does not count, and neither does a name that is only an argument. A hook, cron or launchd command that cannot be split is listed as not checked (`Unreadable`, `ErrorKind` "parse"); it is judged as text, is not called an agent, and is shown masked as a whole. When the text rules find something, the job is also listed beside that line, so the finding is shown.
- A hook entry without a command shows its type. An `http` hook also shows its address, with secrets masked, and one to another computer is a finding.
- Readers differ on which of a key written twice counts, so each value is judged: the commands and arguments of hooks and tool servers, and the settings. Over 32 such commands in one entry, a hook marks the result `Truncated`.
- A cron line is judged with its `%` input. A cron variable line (`SHELL`, `PATH`, `BASH_ENV`, `ENV`, `ZDOTDIR`, `DYLD_INSERT_LIBRARIES`) is judged and listed when a rule finds something. The same variables of a launchd job are written before its command. A relative script in a temporary or hidden `WorkingDirectory` counts as one in a temporary folder.
- Days and weekdays that are both set are joined with "or". "every N minutes" is said only when 60 divides by N.
- Only rules whose `kinds` name `job` apply to commands. A rule with no `kinds` applies to files only.
- A script that a job starts is not read. `StartsScript` says so.
- Counts: a file's `High`, `Medium` and `Low` hold its findings. A job's `Findings` repeats those of the same line and rule with `InFile` set. A total counts the files' numbers and only the job findings without `InFile`.
- Keep: a hook or task is kept with its file. A launchd job is kept by `Path` and `SHA256`, a cron line by `Key` and `SHA256`, both through `Options.Ignore`.
- A test build reads no cron table unless `Options.Crontab` is set. Its two system folders are in the fake system root.

## What each agent may do

`Result.Access` holds one entry per agent: its tool servers, its hooks and its permissions. It is made in the same
scan from the text already read. `access.go` opens nothing. It only reports.

- Entries: Claude Code, Codex, Cursor, Gemini CLI, opencode, aider, Claude desktop, Windsurf and VS Code (Copilot),
  each only when the scan finds one of its places. Copilot CLI has no place for its settings, so it is left out.
  It is not listed as having none.
- A tool server has a name, the program (last part of the first word) or the host of its address, the file, the scope
  (`user`, `project`, `plugin`) and whether it is switched off (`enabled = false` in Codex and opencode, `disabled`
  in Windsurf). Arguments, variables, headers, user names, ports, paths and queries are never taken. Names are masked.
- Hooks are counted per file, with the events they run on.
- Permissions are `commands`, `edits`, `network` and `sandbox`, each `yes`, `no` or `unknown`. A file that says
  something gives its own fact; facts are never merged across files. Where no file of the person's own settings
  speaks, one more fact gives the documented default (`default: true`) or `unknown`. A wrong type, a file not read or
  not understood, or a cut scan gives `unknown` and no default. Where a key stands twice the riskier value counts.
- Keys read. Claude Code: `permissions.defaultMode`, `allow`, `ask`, `deny`, `sandbox.enabled`,
  `excludedCommands`, `autoAllowBashIfSandboxed`, `skipDangerousModePermissionPrompt`. Codex: `approval_policy`,
  `sandbox_mode`, `sandbox_workspace_write.network_access`, the same in `profiles`, and `projects.*.trust_level`.
  Gemini CLI: `general.defaultApprovalMode`, `tools.allowed`, `tools.sandbox`. opencode: `permission` (`bash`, `edit`,
  `webfetch`, `*`). The settings of the other agents give no permission, so all four are `unknown`.
- Defaults told: Claude Code and Gemini CLI ask before commands and edits and have no sandbox; opencode allows
  commands, edits and the network, and has no sandbox.
- Bounds: 100 sources (an agent's own files, its plugins, or one project), 200 servers and 50 hook events per agent.
  More sets `cut`.
- What a flag on the command line or a managed setting changes is not seen.

## Files

| File | What it does |
|---|---|
| `agentcheck.go` | `Scan`, the walk of the places, the result types |
| `access.go` | `Access`: what each agent may do, see below |
| `mask.go` | `MaskSecrets`, the masks for another package (`agentlog`) |
| `link.go` | Decides which file behind a link may be read, and reads it |
| `imports.go` | Finds the `@path` names of a memory file |
| `data.go` | `ParseData` and `CheckPlace`: reads the data file and refuses a bad one |
| `rules.go` | `Rule`, `ParseRules`, the matchers |
| `text.go` | Checks a file's text, builds findings and excerpts |
| `plain.go` | The plain form of a text and its map back to the file |
| `lookalike.go` | Look-alike letters read as Latin ones |
| `words.go` | Matches the word rules and reads what stands around a match |
| `send.go` | Tells a command to this Mac and advice against a command from a command that sends |
| `mcp.go` | Reads tool server entries and permission settings |
| `jobs.go` | `Job`, the jobs of hooks and scheduled tasks |
| `launchd.go` | Reads launchd property lists and says when a job runs |
| `cron.go` | Reads the cron table's lines and says when each runs |
| `cron_release.go`, `cron_tag.go` | Runs `crontab -l` in a release build; reads nothing in a test build |
| `command.go` | Splits a command into words, finds the program it starts and what to mask |
| `secrets.go` | Finds secrets so that they are shown masked |
| `fulltext.go` | `Text`: the whole text of one checked file, masked |
| `settings.go` | Reads what the settings of opencode and aider say |
| `toml.go` | Reads the parts of `config.toml` that are needed |
| `tree.go` | Reads JSON into a tree with line positions |
| `watch.go` | `Watch`: the folders, files and patterns a client watches to see that a check is due |

## Use

```go
data, _, err := datafile.LoadAgentRules(datafile.DefaultPlaces(datafile.AgentRulesKind, false), version)
if err != nil {
	return err // say that the rules are missing
}
res, err := agentcheck.Scan(ctx, agentcheck.Options{Home: home, Rules: data.Rules, Places: data.Places})
```

## What to watch

`Watch(home, projects, data.Places)` gives the folders of the places that exist, resolved, none behind a link and
none inside another, at most 256. The home, `~/Library`, secret stores and what the scan refuses are never a folder
to watch; a place that names one file directly in the home is given as a file. `Match` carries the
patterns, so that a client counts only a changed path that could be a place and needs no list of its own.

## The whole text of a file

A linked or imported file is refused (`ErrTextLinked`).

`Text(ctx, file, home)` reads a memory, instruction, prompt or task file of a check again and gives all of it, for a
second opinion from a model on the Mac. It follows no link and gives nothing unless the hash is still the checked one.
Secrets are masked and hidden characters are codes, as in an excerpt. Each line stays in its place; a secret over
several lines shows its start on the first line only. A file over 256 KiB is refused. A file in a project outside the
home folder that is reached through a link is refused too.

## Depends on

It uses `core/fsx`, `core/plistx`, `core/paths` and, for the cron table, `core/owner`. `core/datafile` uses it to check the data file. `core/serve` and `preen agents` call `Scan`. Both pass the program names of the data file, so they list the jobs too.

## Limits

- A file over 2 MiB is listed and not checked. `~/.claude.json` may be 64 MiB, and only its tool server parts are read.
- One file has 5 seconds and one scan 60 seconds by default. The home folder is read first; each project then has a fair share of the time left, and what one does not use goes to those after it.
- A single joiner that ordinary writing needs is no hidden character: the half space of Persian, also after a foreign word, a number or a bracket, and the parts of an emoji. A doubled half space and one direction mark beside right-to-left writing are low. A row of others, or a joiner between Latin letters, is high.
- A secret is masked by its form or by the words before it. A 40 character run with three or more slashes is masked only when it looks random: no empty part, not started by a slash, digits and both cases, at most four small letters in a row and at least 12 changes of kind. A key in UUID form is masked only after the name of a key.
- A file of settings or tool servers with a syntax error is `Incomplete`; its text rules still run. In `config.toml` a skipped line or value counts too.
- Every shown string but an excerpt is cut at 300 characters (`Shown`), a job's command at 1000. Paths used to act are never cut.
- One result holds at most 20000 files and 5000 jobs (those with the highest findings stay), and 100 findings per file or job, the highest first. Files or jobs left out mark the result `Truncated`. The keep list holds 20000 entries.
- The walk of the folders has its own time, as long as the check (`ScanBudget`, 60 s by default).
- A project is read 12 folders deep. A folder below that marks the result `Truncated`.
- A secret or `.env*` name that stands in a place is listed as not checked and never opened.
- `vendor`, `node_modules`, `.git` and `Library` in a project are skipped and not mentioned in the result.
- A linked folder of a place, and a folder that cannot be read, is listed as not checked. So is a linked file that may not be read (see "Links and imports").
- At most 6 levels below `**`, 1000 files per place and 100 findings per file.
- A rule is a pattern. It can miss a reworded attack and can flag an honest line.
- At most 2000 property lists per folder, 1000 cron lines and 200 hook entries per file. A job over a limit marks the result `Truncated`.
- A rule for a dangerous command (`rules` in the `look` object) can name a `subcommand`, for example `["destroy"]`. It
  must be the first word after the program that is no option and no value of an option, so `terraform -chdir=infra destroy`
  matches and `terraform workspace new destroy` does not. An entry can be several words, such as `npm publish` for
  `yarn npm publish`. `value_options` names the options whose value is the next word (`--prefix dir`). That next word may
  also be the subcommand itself, because one program's option with a value is a plain switch in another. A subcommand
  behind other words, as in `yarn workspace app publish`, is not seen. The file is refused when a subcommand is empty,
  begins with `-` or holds a `*`, when `value_options` holds something that is not the name of an option, or when it
  stands without a `subcommand`.
- A new agent, place or rule needs only a new data file. A new file kind or structural check needs a new Preen.

## Test

```sh
cd core && go test ./agentcheck/
```

The job tests use a fake home, folders of their own and a cron table from a function.

`planted_test.go` holds planted lines with their severity, ordinary lines that must not be high, the masked forms and the time limits. `FuzzPlainForm` checks the map of the plain form.

Every rule in `data/agent-rules.json` needs one sample it finds and two ordinary texts it does not find, in `data_test.go`. A rule without a structural check also needs a file in `testdata/samples/`. The tests fail when a rule has none.
