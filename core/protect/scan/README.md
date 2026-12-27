# core/protect/scan

The read-only Protection scan. It looks at files, running programs, launch items, login items and browser
extensions, asks `core/protect/rules` which rules match, and names what looks wrong. It also checks one file
for the root helper, and the file, folder or app the person points at.

## Contents

| Path | What it does |
|---|---|
| `core/protect/scan/scan.go` | Options, result, groups, verdicts and bounds |
| `core/protect/scan/engine.go` | Reads files, hashes them and collects candidates |
| `core/protect/scan/walk.go` | The places that are walked, and the two quarantine folders |
| `core/protect/scan/rest.go` | The limit of a scan's time, and the waits of the walk while the Mac is loaded |
| `core/protect/scan/persist.go` | Launch agents and daemons |
| `core/protect/scan/loginitems.go` | Login items and app helpers |
| `core/protect/scan/process.go` | Running programs |
| `core/protect/scan/extensions.go` | Browser extensions |
| `core/protect/scan/list.go` | `ListExtensions`: every browser extension the scan reads, with the rule verdict |
| `core/protect/scan/findings.go` | Turns candidates into findings |
| `core/protect/scan/seen.go` | `Seen`: which object a finding is about, for the plan. In no message |
| `core/protect/scan/sources.go` | The seams for processes and signatures |
| `core/protect/scan/rulesload.go` | Loads Preen's data and Apple's XProtect rules |
| `core/protect/scan/onefile.go` | `ScanFile`: a scan of one file |
| `core/protect/scan/checkpath.go` | `CheckPath`: a check of one file, folder or app, up to 20,000 entries and 30 minutes |
| `core/protect/scan/check.go` | `Checker`: rules loaded once, one verdict per file. `IdentityOf`, `InPlace` |
| `core/protect/scan/folder.go` | `FolderFiles`: the plain files of a folder that moved into a place, up to 1,000 entries; of an app bundle up to 20,000 entries each, after the first 1,000 only the files with an execute bit |
| `*_test.go` | The tests |

## Use

`Scan(ctx, Options{})` runs the full scan, `ScanFile` judges one file, `CheckPath` judges every plain
file of a folder as `ScanFile` would, and `NewChecker` with `Check` serves
the monitor's requests. `ListExtensions` gives the list of `core/serve`'s `extensions_list`; it reads the same files
as the scan and no history, cookie or password. For the list only, a `__MSG_` name of a Chrome extension is read
from `_locales/<default_locale>/messages.json`, at most 256 KB. `Unchecked` says that rules did not load or a check
was not finished. From the root of the repository:

```sh
go -C core test ./protect/scan
```

## Results

| Group | Meaning |
|---|---|
| Malware | A rule says malware |
| Adware and unwanted | A rule says adware or unwanted |
| Suspicious | A rule says suspicious, or no rule matched but a running program or a startup item looks wrong |

The verdict is `clean`, `found` or `incomplete`. A scan with something it could not check is never `clean`.

Only the first 64 MB of a program meets the rules. A larger one with no match is never `clean`: a scan and a check of
one file name it as not fully checked, and `Checker.Check` answers `unknown` with `PartOnly`. A program over 512 MiB
is compared by its hash alone and is treated the same way. A match in the part that was read is a finding.

## Dependencies

- Uses `core/protect/rules`, `core/datafile`, `core/apps`, `core/fsx`, `core/procs`, `core/startup`,
  `core/codesig` and `core/plistx`.
- Used by `core/protect/act`, `core/engine`, `core/helper`, `core/serve`, `core/cmd/preen` and
  `core/cmd/preen-helper`.

## Rules

- The release code writes and removes nothing and starts no program. A test with `core/relguard` checks this.
- No link is followed. `CheckPath` counts the links it left; a path that is a link itself is not checked.
- `CheckPath` names what it could not read, on another disk or too deep included, and is then never `clean`. An archive
  or disk image is checked as one file, not what is inside, and a note says so.
- The quarantine folders (`QuarantineDir`, `RootQuarantineDir`) are no places: what is there was found already.
  `core/protect/act` takes the paths from here.
- A finding in Malware or Adware and unwanted needs a rule. So does a finding for an extension or one file.
- One weak sign, such as no signature, is never enough for Suspicious.
- Every part has a bound, so a hostile folder cannot make the scan run without end.
- A name from disk is quoted before it is shown when it holds control characters.

## Test

```sh
go -C core test ./protect/scan
go -C core test -tags preentest ./protect/scan
```

## Not finished



A scan has 30 minutes of work. On a loaded Mac the walk rests now and then; a rest does not count, and all rests of
a scan are at most 5 minutes together. A scan that meets its limit is not a stopped one: its findings stand, a note
says it did not get through everything, and it is never said to be clean.
