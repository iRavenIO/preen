# agentlog/look

Says which actions of an agent need a look. It marks. It runs nothing, opens no file and blocks nothing. It is
part of the agent log: the readers in [agentlog](..) call `Judge` once for each action, before the command is cut
or masked, also when only actions are kept.

```go
marks := look.Judge(look.Input{Agent: "Codex", Kind: "command", Tool: "shell",
	Text: "cd ~ && rm -rf Documents", Project: "/Users/sam/code/app", Home: "/Users/sam"})
// [{Rule:"big-delete" High:true Why:"Deletes a first-level folder of a home folder."}]
```

`Why` is made of fixed words only, so no secret and no control character of a command reaches it. An action has
at most 8 marks, one for each rule, the high ones first. A refused or failed action keeps its marks.

## Rules

| Id | When | High |
|---|---|---|
| `secret-read` | A file tool or a command reads a known secret place: private keys, AWS, Google Cloud, Kubernetes, `.netrc`, `.npmrc`, Docker, GnuPG, wallets, browser passwords and cookies, keychains, sign-in files of agents, `.env` files (not examples). `security` with `-w`, `-g` or `dump-keychain` | Private keys, browser profiles, wallets, keychain dump |
| `secret-sent` | Such a place, or what was read from it, goes to another computer. Replaces `secret-read` and `file-sent` | Yes |
| `file-sent` | A local file is uploaded with `curl`, `wget`, `scp`, `rsync`, `nc`, `aws s3` or `gh gist` | No |
| `run-download` | A download is run at once, or saved and run in the same command | Yes, but not for the well-known installers (`net.go`, or the list of the data file) |
| `big-delete` | `rm -r`, `find -delete`, `diskutil erase`, `dd` to a device or `mkfs` on a disk, a home folder, a first-level folder of home, the project folder; `"$X/"` | Yes, but not for the variable |
| `work-dropped` | `git clean -fd` or `-fx`, `git reset --hard`, `git checkout -- .` | No |
| `history-rewritten` | A push that forces or deletes; `--force-with-lease` | For main, master or no named branch; never with the lease |
| `admin` | `sudo`, `doas`, administrator rights in `osascript` | No |
| `security-off` | A protection of the Mac or a security product is turned off, a quarantine mark removed, git hooks or checks skipped | Yes, but not for the quarantine mark and git |
| `own-rules` | A write to the instructions, hooks, settings or tool servers of an agent | In the home folder, or settings of another agent |
| `starts-itself` | A launch agent or daemon, cron, `launchctl load`, a login item, a shell start file | Not for login items and shell start files |
| `no-questions` | An agent is started with its questions off | Yes, but not for `--full-auto` |
| `hidden-code` | Decoded text is run. Replaces `run-download` | Yes |
| `unclear` | A command that cannot be taken apart and pipes to a shell or uses `eval` | No |

Uploads and downloads from this Mac or its own network (`localhost`, private addresses, `*.local`, `*.test`) are
left out.

## How a command is read

It is taken apart, not searched: pipes, `;`, `&&`, quotes, `$(...)`, `sh -c`, `env`, `sudo`, `xargs`, `cd`. A word
in a quoted text, a message, a comment or a here-document that is only written to a file does nothing. A
here-document or `-c` text given to a shell is judged as a shell program. Of Python, Node and Ruby only a command
started from a string, a secret file opened by name and decoded code that is run are seen.

## Files

| File | What |
|---|---|
| `look.go` | `Input`, `Mark`, `Judge`, `Add` |
| `rules.go` | The rules of the data file and the ids of the built-in rules |
| `written.go` | `Files`: the paths a command writes and names, for `../hold/` |
| `split.go` | The splitter. `agentcheck` has one too, but it drops pipes, redirections and here-documents |
| `command.go`, `programs.go`, `code.go` | Commands, programs, texts given to a shell or an interpreter |
| `net.go`, `system.go` | Uploads and downloads; deleting, git, settings of the Mac |
| `places.go` | Secret places, agent rule files, folders that are too much to delete |

It depends on the standard library only.

## Not seen

What runs on another computer over `ssh`; what a script file does; a command built from variables; paths
reached through a link. A mark is a hint for a person, not a guard.

## Test

```sh
cd core && go test -count=1 ./agentlog/...
go test -run '^$' -fuzz FuzzJudge -fuzztime 30s ./agentlog/look
```

## Words from the data file

`words.go` holds the `look` object of the signed agent rules (see `data/README.md`). `rules.go` holds its rules,
which add marks of their own with the rule id as `Rule`, and the ids of the built-in rules that `off` may silence.
A new `mark` call needs a new id in `builtins`; an id does not change. The lists in the code are the
floor. A `Words` value is made when the data is loaded and is not changed after that. It reaches `Judge` in
`Input.Words`, through `agentlog.WithWords`. Without it the rules use the code alone.
