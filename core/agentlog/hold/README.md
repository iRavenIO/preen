# core/agentlog/hold

Says which files a session of an AI agent made, and holds the picked ones in Preen's quarantine. It sits between the
agent log and Protection: `core/agentlog/store` gives what the session did, `core/protect/act` checks each place and
does the move. There is no second mover here. The feature is described in
[how Preen is built](../../../docs/how-preen-is-built.md#ai-agents).

## Files

| File | What it does |
|---|---|
| `hold.go` | `List`: the files of a session with their state. `Hold`: moves the picked ones |
| `hold_test.go` | The tests, all over a temporary home (build tag `preentest`) |

## Use

```sh
preen agents hold <session>                  # lists; nothing changes
preen agents hold <session> --apply          # asks for the number of files, then holds the ticked ones
```

```go
p, err := hold.List(ctx, st, store.SessionKey{Agent: "Claude Code", Session: id}, home, running)
res, err := hold.Hold(ctx, p, []string{p.Files[0].ID}, hold.Options{Apply: false, Log: records})
```

`running` says that a process of the session lives. Only then does an action without a result count as still going on.

## The list

It holds every file that the session or its helpers wrote: by a tool that writes files, or by a command that writes
with a redirection, `tee`, `cp`, `mv`, `install`, `curl` or `wget`.

| State | Meaning | Can be held |
|---|---|---|
| `made` | The agent's own log says it created the file, and the file was born no earlier than 2 s before that call | yes |
| `perhaps` | A command wrote it, it was born from 1 s before to 2 s after the command, and no session named it earlier. Also a file seen created that a session had read, or seen deleted | yes |
| `before` | It was there before, or nothing shows that the session made it | no |
| `changed` | Changed or born more than 2 s after the session's last write, or another session wrote it too | no |
| `gone` | It is not there. A place that only a command named and that is not there is left out | no |

Only `made` files that can start are ticked: a program (Mach-O bytes), a script (`#!` or an execute bit) and a plist
in a `LaunchAgents` folder. Source files are not, because taking them breaks the project.

`reason` says why a file cannot be held: `before`, `changed`, `other_session`, `masked` (the path is masked or cut
in the log), `no_folder` (a relative path whose folder is not known), or one of the reasons of `core/protect/act`:
`gone`, `folder`, `link`, `hard_link`, `not_a_file`, `protected`, `system`, `outside_home`, `other_volume`,
`other_owner`, `bad_path`, `changed`.

Limits: 5,000 files are listed, 500 are held at once, a list expires after 10 minutes and runs once.

A file that the log already names is also *made* when a followed program of the session was seen to create it at
the time it was born. Its `origin` is `seen`. This adds no file to the list, and a later change is still *changed
since* by its time.

A `made` file must be born in one of the session's writes. One born between them was put there by someone else
and counts as `changed`.

## Rules and why

- Only files below the home folder. Restore of the person's quarantine writes nowhere else, so what is held can
  always come back.
- "Created" is never guessed. A log that says nothing leaves the file `before`.
- The last write counts, not the last read: a read after the person's edit must not hide the edit.
- A hold is refused when the log is off or was cleared since the list.
- Nothing is stopped and no launch agent is unloaded. The answer says `loaded_maybe` when a startup item was held.
- A failed move leaves the file where it is. It is never followed by a delete.

## Depends on

`core/agentlog`, `core/agentlog/look`, `core/agentlog/store`, `core/protect/act`. Used by `core/serve` and
`core/cmd/preen`.

## Test

```sh
go -C core test -count=1 -tags preentest ./agentlog/hold
```

## Not finished

- The window has no screen for this yet.
- A file that a program wrote by itself, without a redirection that the command shows, is not listed.
