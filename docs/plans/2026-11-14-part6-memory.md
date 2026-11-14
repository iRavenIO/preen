# Part 6 plan: Memory

Date: 2026-11-14
Design: [../design/2026-11-14-part6-memory.md](../design/2026-11-14-part6-memory.md)
Status: built, steps M1 to M5. M6: the module is ready and the documents are written. A quit of an
app the check started itself, and `purge`, have not yet been run on the reference Mac; both wait for
the owner at the keyboard.

## Outcome

`preen memory` shows the memory figures and the top consumers, `preen memory quit X` quits an app
the person names, and the window has a Memory screen with the same. "Free up" works under `sudo`
on the command line and through the helper once part 5 lands.

## Ground rules

- All of part 1's rules. No test reads the real process list, quits a real process or runs
  `purge`.
- One step, one commit, tests included, pushed. Steps that can quit or run anything get an
  independent review before the commit.

## Steps

### M1. Figures and consumers (`core/memory`, new)

- Snapshot of the figures of design section 2, with the formulas, through seams.
- Process list with footprints, grouped by outermost app bundle, with the count of processes that
  could not be read. Rows marked quittable by the rules of design section 3, never list included.
- Files: `core/memory` only.

### M2. Quit (`core/memory`)

- The row checks, the graceful quit and the force quit through a seam, the outcomes, the
  operations log record.
- Files: `core/memory`, `core/records` for the new record kind. Review.

### M3. Free up (`core/memory`)

- `purge` by absolute path, only as root, fixed environment and timeout, before and after figures.
- Files: `core/memory`. Review.

### M4. Protocol and command line

- Requests and events of design section 5, recorded streams, `preen memory` and its goldens.
- Files: `core/engine`, `core/serve`, `core/cmd/preen`. After part 4 step 9a.

### M5. Window

- The Memory screen, pictures.
- Files: `app/`. After part 4 step 9b.

### M6. Real-machine check

- Figures against Activity Monitor and the research numbers. A quit of an app the check started
  itself. `purge` is not run without the owner at the keyboard.
- README, foundation section 17 rows, this plan's status.

## Order

```
M1 -> M2 -> M3 -> M4 -> M5 -> M6
```
