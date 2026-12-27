# core/protect

The Protection part of Preen: find harmful and unwanted software, and act on what the person picks. The
window shows it on its Protection page, and the command line as `preen protect`.

## Contents

| Path | What it does |
|---|---|
| `core/protect/scan/` | Read-only scan of files, programs that run, launch items, login items and browser extensions |
| `core/protect/rules/` | Answers which rules match a file |
| `core/protect/act/` | Plans a choice per finding, stops programs, then quarantines or deletes |
| `core/protect/ignore/` | The keep list: findings the person chose to keep |

A scan asks the rules. `act` takes the result of a scan and the person's choices. It takes findings by their
ids, never by a path.

## Use

Run this from the root of the repository.

```sh
go -C core run ./cmd/preen protect --help
```

`preen protect scan` removes nothing. With a path it checks only that file, folder or app. `preen protect clean` and `preen protect restore` are dry runs unless
`--apply` is given.

## Dependencies

- Used by `core/engine`, `core/helper`, `core/serve` and `core/cmd/preen`; `core/cmd/preen-helper` uses
  `scan` and `ignore`.
- The malware rules come from Preen's signed data file, built from `data/malware-rules.json`, and from
  Apple's XProtect rules on the Mac.

## Rules

- Quarantine is the first choice. A failed quarantine is never followed by a delete.
- A kept file is named by its SHA-256 and its path. Both must match, so a changed copy is raised again.
- The keep list of a person is `~/Library/Application Support/Preen/protect-ignore.json`.
- A scan says "clean" only when everything was checked.

## Test

```sh
go -C core test ./protect/...
go -C core test -tags preentest ./protect/...
```

## Not finished

- The monitor that would check files as they arrive is not in the app yet. See
  [how Preen is built](../../docs/how-preen-is-built.md#real-time-protection).
