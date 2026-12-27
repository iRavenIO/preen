# core/owner

Runs the programs that own data, such as `go`, `xcrun` and `ollama`. Preen asks the tool what it holds and, for
some items, asks the tool to remove it. The catalogue names the tools, their candidate paths and their argument
lists. This package removes no file itself.

## Files

| File | What it does |
|---|---|
| `resolve.go` | `Resolve`: finds and vets the binary |
| `run.go` | `Run`: starts it with a time limit and bounded output |
| `env.go` | `Env`: the whole environment of the process |
| `args.go` | `CommandArgs`: puts one checked value into the arguments |
| `list.go` | `Locate` and `List`: the folders and records a tool reports |
| `tmpdir_darwin.go`, `tmpdir_other.go` | The person's temporary folder, asked from the system |
| `seams_release.go`, `seams_test_tag.go` | Where a candidate is looked up and whose ownership counts |
| `*_test.go` | Tests |

## How to use it

With `t`, a `catalogue.Tool`:

```go
records, err := owner.List(ctx, t, "devices")
b, err := owner.Resolve(t)
env, err := owner.Env(t)
out, err := owner.Run(ctx, b, args, env, time.Minute, owner.LogLimit)
```

`"devices"` is a list name of the tool in the catalogue.

## Rules

| Rule | Why | Test |
|---|---|---|
| `PATH` is never searched; only the catalogue's candidates, the first that passes | A planted program must not run | `TestNoPathLookupAndNoEnvironment`, `TestResolveFirstPassingCandidateWins` |
| The file after all links: regular, executable, owned by root or the person, not writable by group or others | Nobody else may change it | `TestResolveEachCheckFailsOnItsOwn` |
| Each folder above: owned by root or the person, not writable by others, group writable only for wheel or admin | The same | `TestResolveFolderChecks`, `TestDirAndFileReasons` |
| The binary is vetted again before each start | It may have changed | `TestRunVetsAgainBeforeStart`, `TestRunRefusesAHandMadeBinary` |
| No shell, folder `/`, no input, its own process group | No argument is read as a command | `TestRunArgvAndEnvironment` |
| The environment is built anew; `DYLD_`, `LD_` and reserved keys are refused | Loading must not be changed | `TestEnvIsExactlyTheListedKeys`, `TestEnvRefusesReservedAndLoaderKeys` |
| A value must match the entry's pattern, not start with `-`, and hold no `.` or `..` part | It must not become an option or a path out | `TestCommandArgs`, `TestCommandArgsSlashValues` |
| A located folder that is `/`, the home, above it or protected is refused | A tool must not widen the reach | `TestLocateRefusesUnsafeFolders` |
| More than 10,000 records is an error | Nothing is cut in silence | `TestParseJSONTooMany` |
| On timeout or cancel the group gets SIGTERM, then SIGKILL after 5 seconds | No process stays behind | `TestRunTimeoutKillsTheGroup`, `TestRunTimeoutEscalatesToKill` |

Output is cut at `LogLimit` (64 KiB) or `ListLimit` (8 MiB). A failed exit is in `Output`, not an error.
`ErrNotStarted` says that nothing ran.

## Depends on

`catalogue` and `paths`. Used by `engine`, `executor`, `extensions`, `maintain`, `plan`, `scanner`, `serve`,
`updates` and `wifi`.

## Test

```sh
go -C core test ./owner
go -C core test -tags preentest ./owner
```

The plain run holds the parser and process tests. The vetting tests need the tag; a test build finds no binary
without a fake root, so it never runs a real tool.

## Not finished

No open point.
