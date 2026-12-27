# agentcheck/act

The one action of the check of agent files: move a flagged file to the Trash. It is apart from
`core/agentcheck` so that the check stays read only. It sits in the Go module `core`. The design is
[how Preen is built](../../../docs/how-preen-is-built.md#ai-agents).

## Files

| File | What it is |
|---|---|
| `act.go` | `Plan` and `Execute` |
| `act_test.go` | Every refusal, changes between plan and run, one use, expiry, records |
| `real_tag_test.go` | The real protected lists over a fake home (`preentest`) |
| `release_test.go` | The source check: no write, remove or rename, no mover of its own |

## Use

`Plan(file, home, checker, now)` takes one file as the last check listed it and returns a `*Ticket` or a
`*Refusal` with a reason code and one sentence. `Execute(ctx, ticket, deps, dryRun)` runs it. The caller
gives the mover, the clock, the log and the checker of protected paths. `core/serve` is the only caller.
There is no command line action.

## Rules

- A file that is listed only because an `@` line names it (`ImportedBy`) is never moved. A linked file is refused as a link.
- Refused: `~/.claude` and all below it (by path, by where the path leads, in any letter case),
  `~/.claude.json`, settings and tool server files, a file with no finding, kept, unreadable, too large or
  partly checked, protected paths (which includes everything outside the home), anything that is not a plain
  file, a link anywhere in the path, a second name (hard link), another owner, another volume than its folder.
- A plan lives 5 minutes and runs once. A dry run does every check and leaves the plan.
- Right before the move the device, inode, size, times, link count and SHA-256 are checked again.
- After the move the file in the Trash must have the same device, inode, birth time, size and change time of
  content. Any difference is reported as a failed move; the file stays in the Trash.
- A failed move leaves the file. Nothing is ever deleted.
- The operations log gets an `asked` line before the move and the outcome after, with the action
  `trash-agent-file`. It never holds content of the file. Without the first line nothing moves.

## Depends on

`core/fsx`, `core/paths`, `core/records`, `core/trash` and the types of `core/agentcheck`.

## Test

```
cd core && go test ./agentcheck/act/
```

The tests use temporary folders and a fake mover. They never touch the real Trash or home.

## Not finished

The window has a button for the move. There is no command line action.
