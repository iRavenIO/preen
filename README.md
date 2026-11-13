# Preen

Preen is a Mac cleaner with the familiar flow: scan, review what was found, clean. It is
built for a developer's machine, so it knows about the caches, logs, reports and leftovers
that pile up there, and it shows every finding with its size instead of hiding anything.

Today it is a command line. A window app is coming and will use the same engine.

## Status

Part 1 is done: the engine and the command line, with the Cleanup module. The window app,
the root helper for system folders and the menu bar app come in later parts. The design
is in `docs/design/2026-11-11-foundation.md`.

## Requirements

- macOS
- Go 1.27
- Xcode command line tools (`xcode-select --install`), because the engine uses cgo

## Build

```
make build    # universal binary (arm64 and amd64) in build/preen
make test     # unit tests, run with and without the test tag
make vet      # go vet, with and without the test tag, and a gofmt check
```

## Commands

Everything is a dry run unless you say `--apply`.

```
preen scan                       # list every group and finding, with sizes
preen scan --json                # the same for scripts

preen clean                      # dry run of what a scan marks [x]
preen clean --apply              # remove those items
preen clean --json               # one JSON object instead of text
```

`preen clean` starts from the items a scan marks `[x]` (the safe ones) and then adds or
removes. Group and rule ids are the ones `preen scan` prints. Item ids and exact paths
both work for `--item`. All of these except `--all` and `--none` can be repeated.

```
preen clean --all                          # every item listed
preen clean --none --group user-logs       # start from nothing, take one group
preen clean --rule cleanup.user-caches     # also take every item of one rule
preen clean --item ~/Downloads/old.dmg     # also take one item
preen clean --except-group trash           # leave a group out
preen clean --except-rule browser.chrome-cache
preen clean --except-item ~/Library/Caches/plaincache
```

Other commands:

```
preen rules                      # list the catalogue entries
preen ignore add ~/Library/Caches/keep-me   # never offer this path again
preen ignore list                # also: preen ignore remove PATH
preen log -n 20                  # the last 20 lines of the operations log
preen doctor                     # versions, Full Disk Access, readable folders
preen serve                      # JSON lines on stdin and stdout, for the app
```

A selector that names no group, rule or item stops the command before anything runs.
`preen log` shows one line per item, and after a real run one more line with the counts,
the space freed and the free space before and after.

## What Cleanup covers

| Group | Risk | Preselected |
|---|---|---|
| User caches | safe | yes |
| User logs | safe | yes |
| Crash and diagnostic reports | safe | yes |
| Browser caches | safe | yes |
| Trash | review | no |
| Old installers and disk images in Downloads (older than 30 days) | review | no |
| Mail downloads | review | no |
| iOS device backups | never-auto | no |

Every group is listed, also when it is empty or cannot be read. Nothing found is hidden.
Only safe items that were read completely and whose app is not running are preselected.

The Trash group empties the Trash for real, so it is only touched when you select it
(by name or with `--all`). Trash folders on other volumes are not covered yet.

## Full Disk Access

Some folders, the Trash among them, cannot be read without Full Disk Access. Without it
the group shows as `no-access` instead of looking empty, and `preen doctor` says which
folders it could not read.

To grant it: System Settings, Privacy & Security, Full Disk Access, switch on the app
that runs Preen (the terminal, for the command line), then start that app again.

Reading `~/Downloads` also makes macOS ask for its own consent when Full Disk Access is
missing. Preen only looks there when you start a scan.

## Safety

- A dry run is the default. Nothing is removed without `--apply`.
- Only safe items are preselected. Review items are removed only when you select them,
  and they go to the Trash so you can put them back.
- The Trash itself is emptied only when you select it.
- A never-auto item needs a yes for that single item, at a terminal. No flag, `--all`
  included, answers for you.
- An item whose app is running is refused ("quit the app to clean"). Preen never quits
  an app for you.
- Protected paths (keychains, Mail, Messages, Photos, Calendars, Contacts, `~/.ssh`,
  `~/.gnupg` and similar) can never be removed, whatever the catalogue, an ignore list
  or a request says.
- Symbolic links are never followed, and nothing on another volume is touched.
- Right before removal each item is checked against what the scan saw (device, inode,
  type, creation time). If it changed, it is refused.
- Partial items, where something inside could not be read, are refused.
- A plan expires 15 minutes after its scan and runs once.
- If moving an item to the Trash fails, the item is reported as failed. It is never
  deleted instead.
- Every action is appended to the operations log at
  `~/Library/Application Support/preen/operations.jsonl`.

## Licence

Preen is source-available. The source code is under the Functional Source License, Version 1.1, ALv2
Future License (SPDX id `FSL-1.1-Apache-2.0`). See `LICENSE`.
