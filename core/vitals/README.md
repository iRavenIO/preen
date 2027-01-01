# core/vitals

The figures of the menu bar panel: memory, disk, CPU, battery, size of the Trash and network speed.

## Files

| File | What it does |
|---|---|
| `vitals.go` | `Reader`, `Reading` and the seam `Sys` |
| `real.go` | The real system calls |
| `ifs.h` | The parser of the interface list |
| `sample_test_tag.go`, `sample_test.go` | A hand-built interface list and its test, in test builds only |
| `vitals_test.go`, `real_test.go` | Tests |

## How to use it

```go
r := vitals.NewReader()
reading, err := r.Read(ctx, vitals.Options{Home: home})
```

`home` is an absolute path; without one every reading fails. CPU and network speed need two readings, so the first one leaves them empty.

## Rules

| Rule | Why | Test |
|---|---|---|
| It only reads and needs no special rights | It runs all the time | no single test |
| A failed memory or disk read fails the reading; CPU, battery or network only leave that part empty | The main figures must be right | `TestOneFailedPartLeavesTheOthers` |
| A counter that wraps counts as zero | A false speed would show | `TestCounterWrapIsZero` |
| Tunnels (`utun`, `ipsec`, `ppp`, `gif`, `stf`) and bridges are not counted | Their bytes are counted on the real interface too | `TestTunnelsAndBridgesAreNotCountedTwice` |
| The Trash is read at most once a minute, purgeable space at most every 30 seconds | They cost more | `TestTrashOncePerMinute`, `TestPurgeableCachedHalfMinute` |

The Trash has the states `ok`, `no-access` and `partial`. Several callers may use one `Reader`; one reading
runs at a time.

## Depends on

`disk`, `fsx` and `memory`. Used by `serve`.

## Test

```sh
go -C core test ./vitals
go -C core test -tags preentest ./vitals
```

`real_test.go` runs only in the plain run and reads this Mac.

## Not finished

The Trash `no-access` case is tested with fakes only.