# core/maintain

The maintenance tasks of the Mac: the state of Spotlight and the local Time Machine snapshots, and the tasks that
rebuild or remove something. It holds the tools, their fixed arguments and the reading of their text.
`core/serve` uses it, as the person, for the state and for Launch Services. `core/root/maintain.go` uses it, as
root, for the DNS cache, Spotlight and the deletion of snapshots.

## Contents

| Path | What it does |
|---|---|
| `maintain.go` | The tool paths, the task and state names, and the functions that run the tools |
| `parse.go` | The reading of `mdutil` and `tmutil` text, and the check of a snapshot date |
| `maintaintest/` | Stand-ins for the five tools, for test builds only |
| `*_test.go` | The tests |

## Use

```go
on, err := maintain.SpotlightState(ctx)
dates, err := maintain.Snapshots(ctx)
state, err := maintain.RebuildLaunchServices(ctx)
```

There is no command on the command line.

## The tools

| Function | Commands |
|---|---|
| `SpotlightState` | `mdutil -s /` |
| `Snapshots` | `tmutil listlocalsnapshotdates /` |
| `RebuildLaunchServices` | `lsregister -gc`, then `lsregister -r -f -all system,local,user` |
| `FlushDNS` | `dscacheutil -flushcache`, then `killall -u _mdnsresponder -HUP mDNSResponder` |
| `ReindexSpotlight` | `mdutil -s /`, then `mdutil -E /` |
| `DeleteSnapshots` | `tmutil deletelocalsnapshots <date>`, one for each date, between two lists |

## Depends on

`core/owner`, which vets each program and runs it, and `core/catalogue`. It must not import `core/root`, which
calls it. `core/serve` and `core/helper` use its names and bounds.

## Rules

- Fixed arguments, no shell, only `LANG=C` and `LC_ALL=C` in the environment, a time limit and an output limit.
  The caller checks that each program is one of the sealed system volume before it calls.
- A text that is not the expected one is an error or `unknown`, never a guess. An empty list of snapshots is not
  an error, but it does not prove that there are none. Both headings of the list are read. A list holds at most
  1,000 dates.
- A status of 0 proves nothing by itself. `done` also needs what the tool wrote: `mdutil -E /` must give the text
  of an index that is on (a line that starts with "Error:" is `failed`, any other text `unknown`), and
  `lsregister -gc` must not say "failed to garbage collect" (`failed`, and the second command does not run).
- `partial` is Launch Services only: the second command ended with status 2, so some apps could not be read.
- A run that was cut, timed out, cancelled or wrote too much is `unknown`. When the first command of a task does
  not end well, the second does not run.
- A cancel does not stop a tool of `FlushDNS`, `ReindexSpotlight` or `DeleteSnapshots` that has started; only
  its time limit does. No further tool starts after it. The limits are 30 seconds for each DNS command, 30
  seconds for a reading, 1 minute for the reindex and 2 minutes for each deletion. A cancel does stop
  `lsregister`.
- Launch Services is refused as root. Both of its commands share 5 minutes.
- Spotlight is erased only when `mdutil` says "Indexing enabled.". When it is off or unknown the task is refused,
  because erasing then would leave the Mac without an index.
- `DeleteSnapshots` refuses no date, more than 50, a doubled or a malformed one before any tool runs. A date the
  list does not hold is `not_listed` and is not given to the tool. The list read after the run decides: a date it
  holds is `still_there`. One it lacks is `gone` when its deletion ended with status 0, or when a cancel kept it from
  being reached and macOS deleted it itself; after any other end it is `unknown`. Without that list all are `unknown`.
- The tool deletes a date on every mounted disk; `gone` is checked on the startup disk only.

## Test

Run from the root of the repository. No test runs the real tools.

```sh
go -C core test -tags preentest ./maintain/...
```

## Not finished

- `lsregister`, the flush of DNS, `mdutil -E /` and the deletion of a snapshot have never run for real. The text
  of the two reading tools was compared with a Mac on macOS 27 that has no local snapshot; a list with dates was
  not seen.
