# core/runlock

One lock between an update of an app (held alone) and a clean, an uninstall, a startup change or a move to
quarantine (shared). `Take` never waits and returns `ErrHeld`. The file is `run.lock` in the records folder;
the system frees the lock of a process that ends.

Used by `engine`, `serve` and `cmd/preen`.

Test: `go -C core test ./runlock`
