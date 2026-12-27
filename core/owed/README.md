# core/owed

The record of apps that a clean quit and has not yet opened again. It lets the next start open them when
the engine ended in between.

| File | What it does |
|---|---|
| `owed.go` | `Record`: `Add` before a quit, `Done` after the reopen, `Take` at a start |
| `owed_test.go` | Tests |

The file is `owed.json` in its own folder, mode 0600, written whole, at most 50 entries, changed under a
lock. A damaged file is renamed to `owed.json.damaged` and nothing is opened. `Take` returns an entry only
when it is at most 24 hours old, not Preen, not running, and still a folder at its path; the caller checks
the bundle id before it opens. Entries of a process that still lives are left alone.

Used by `engine`; it uses nothing of Preen.

Test: `go -C core test ./owed`
