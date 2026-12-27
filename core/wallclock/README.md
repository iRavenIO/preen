# wallclock

Ages by the wall clock, for every age that guards a removal or a forced quit.

- `wallclock.go`: `Age`, `Stale` and `Expired`.

The monotonic reading of a Go time stops while the Mac sleeps, so these strip it.
A time in the future counts as stale.

    if wallclock.Stale(now, made, ttl) { // refuse }

It depends on the standard library only. `engine`, `serve`, `memory`, `helper` and `protect/act` use it.

Test: `go test ./wallclock` through `app/Tools/safe-test.sh`.
