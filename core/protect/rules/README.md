# core/protect/rules

Answers one question: which rules match this file. It reads only the bytes and facts it is given and the rule
files it is told to load. It scans no folders, starts no programs and checks no signatures.

## Contents

| Path | What it does |
|---|---|
| `core/protect/rules/rules.go` | Rule sets, facts about a file, matches |
| `core/protect/rules/preen.go` | Preen's own rules: hash, team, code hash, name, path, bytes and patterns |
| `core/protect/rules/load.go` | Loads Apple's XProtect files with checks on owner and mode |
| `core/protect/rules/owner.go` | Which owner and folder a release build accepts |
| `core/protect/rules/plist.go`, `core/protect/rules/xprotect.go` | Reads Apple's property list rules |
| `core/protect/rules/needles.go` | The two quick ways of the search |
| `core/protect/rules/yara_*.go` | A fixed part of the YARA language: read and evaluate |
| `core/protect/rules/testdata/` | Data of the tests |
| `*_test.go` | The tests |

## Use

`FromPreen` compiles Preen's entries, `LoadXProtect` reads Apple's, `Merge` joins sets and `Set.MatchFile`
returns the matches. From the root of the repository:

```sh
go -C core test ./protect/rules
```

## Dependencies

- Uses the standard library and `golang.org/x/sys/unix` only.
- Used by `core/protect/scan`.

## Rules

- A rule that needs a fact it was not given does not match. Nothing is guessed.
- A rule outside the supported YARA part is skipped and counted, not half read.
- A release build reads Apple's rules only from Apple's folder, and only files owned by root that group and
  others cannot write.
- An expression whose word is shorter than four bytes, with a bounded width and no look at the edges of a line or
  word, is run around the places of that word only (`around.go`): a match starts at most its width before the word.
- One pass over a file says which of the rules' words it can hold, by runs of four bytes (up to three of each
  word). A word with an absent run is not searched for. A hex string or expression whose matches all have one
  length is checked at the places of a byte it must hold, without the regular expression. Neither may take a match
  away: `speed_test.go` compares both with the plain search on made-up files of parts of the rules.
- YARA work has a time budget per file. A result cut short is marked incomplete.
- A broken Preen entry is an error, because the data file was checked before.
- Byte and pattern rules read only a Mach-O or a script, at most its first 4 MiB. `data/README.md` has the form.
- A `suspicious` match is shown and never picked for the person.
- The shipped rules must match no file of Preen (tests aside, which hold the words of attacks) and no program of
  macOS. `shipped_test.go` keeps its samples cut apart and harmless.

## Test

```sh
go -C core test ./protect/rules
go -C core test -tags preentest ./protect/rules
```

## Not finished

- Only part of YARA is read. Rules outside it do not match anything.
