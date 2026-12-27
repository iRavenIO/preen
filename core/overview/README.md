# core/overview

The summary of the Overview, the scan of the whole Mac. It takes what the steps found and says what storage can
be freed, what is worth a look, which apps and which memory users could go, and which startup items are broken.
`core/engine` runs the steps and calls this package. The package only counts, sorts and names; what may be removed
is decided by the modules and by `core/plan`.

## Files

| File | What it does |
|---|---|
| `overview.go` | `Input`, `Summary`, `Summarize`, the step ids, the storage modules and the limits sent as `Rules` |
| `figures.go` | The numbers of one step's result line (`StepFigures`) and the list of steps |
| `storage.go` | Ready, worth a look, blocked, unreadable and unremovable items of the storage modules |
| `apps.go` | The unused apps and the leftovers |
| `memory.go` | The apps that hold much memory |
| `startup.go` | The broken startup rows and what can be done about each |
| `*_test.go` | Tests; `helpers_test.go` builds their input |

The storage modules are `cleanup`, `developer`, `virtual-machines` and `ai-models`.

## Use

```go
sum := overview.Summarize(overview.Input{Items: items, Groups: groups, Notes: notes, Steps: steps, Now: time.Now()})
```

From a terminal, which only looks:

```sh
go -C core run ./cmd/preen overview --json
```

## Rules, and why

- The package reads no file, starts no process and does not ask the clock. Everything comes in through `Input`,
  so the same input always gives the same summary.
- An old photo library (blocked as `old-library`) is in no storage figure. It is not Preen's to free.
- Ready holds only items that are preselected and can be ticked (`IsReady`). `CanSelect` is the same rule as the
  window's, so that a figure does not promise what cannot be ticked.
- An app is suggested as unused only when the scan marked it unused and has its last-opened date. A blocked,
  Apple or protected app, an app without a bundle id, an app of risk `never-auto` and an app under 50 MB are left
  out.
- A memory app is listed only when it can be quit and holds at least a tenth of the installed memory; at most 5.
- A broken startup row with a lock is never removable. Only the person's own launch agent that goes with no
  installed app is ticked.

## Test

```sh
go -C core test -count=1 ./overview/...
```

## Dependencies

Uses `core/scanner`, `core/catalogue`, `core/apps`, `core/memory` and `core/startup`. Used by `core/engine`,
`core/serve` and `core/cmd/preen`.

## Not finished


