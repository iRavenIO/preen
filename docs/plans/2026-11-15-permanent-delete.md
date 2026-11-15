# Plan: delete permanently, as a choice for one run

Date: 2026-11-15
Design: [../design/2026-11-15-permanent-delete.md](../design/2026-11-15-permanent-delete.md)
Status: steps P0 to P8 built and committed; P9 (documents) done. The two hand tests under "Not run
until the owner says yes" are built, not run. `.claude/rules/project.md` already carries the rule
(design section 15)

## Outcome

`preen clean ... --delete-permanently` and the window's "Delete permanently" choice delete the kinds
of design section 4, apps and their data included, through the existing handle-based delete, after
a yes the engine checks. Every other item of the run goes to the Trash as today. A run without the
choice is exactly today's run, plus asked lines before its direct deletes.

Done means:

- Every test of design section 12 exists and passes.
- A plan and a run without `removal` give the same events as before (goldens unchanged); the log
  differs only by the asked lines of step P0.
- A dry run on the reference Mac with `--delete-permanently` shows "would delete permanently" only on
  the allowed kinds.
- No real removal on the real home without the owner's yes.

## Ground rules

- All of part 1's rules. No test touches the real home; deletes happen only in temporary folders.
- One step, one commit on `main`, tests included, pushed before the next step on the same files.
- One owner per package at a time. Steps that share a package run one after another.
- Sonnet builds. Opus reviews every step marked "review"; findings are fixed before the commit.
- The lead reads the full diff of `plan`, `executor`, `fsx`, `records`, `serve`, `engine` and the
  engine client, and runs: `gofmt -l .`, `make vet`, `make test`, `make test` with the test tag,
  `go test -race ./...`, `swift build`, `swift test`.
- `fsx.RemoveItem` is not changed. `fsx` gains one read-only function in P2.
- The Files module is being built at the same time. Its steps and these share `core/catalogue`,
  `core/plan`, `core/executor`, `core/serve` and the window. Run each step here only when no Files
  step owns that package, and pull first. At the time of writing `app/Sources/PreenUI/Components.swift`
  and `Theme.swift` have changes from other work; P8 waits until they are committed.

## Steps

### P0. Asked lines for today's direct deletes (`core/records`, `core/executor`)

- Records: item state `asked`, item field `action`, run field `removal` (for later steps). The reader
  accepts them; old lines still read. `preen log` shows an asked line with no outcome as "started,
  no outcome: may be partly deleted".
- Executor: before each `RemoveItem` of a real run of `ActionDelete` (the Trash group included),
  after every check passed, write the asked line. A failed write skips the item as `log-failed` and
  stops the run, as for any log failure. No asked line in a dry run.
- Tests: round trip; an old log reads; an asked line precedes each real delete and none in a dry
  run; a failing asked write deletes nothing.
- Files: `core/records/records.go`, `core/records/records_test.go`, `core/executor/executor.go`, new
  `core/executor/asked_test.go`, `core/cmd/preen/log.go` and its test.
- Proven by: `make vet`, `make test` (both tags, `-race`).
- Review: yes.

### P1. Catalogue flag (`core/catalogue`)

- Entry field `can_delete_permanently`. Load checks: only with `risk: review` and `remove: trash`;
  never in module `files` or `applications`.
- Set it on the seven entries of design section 4. No other entry.
- Tests: each refused combination with a bad catalogue under `testdata`; the built-in catalogue has
  the flag on exactly those seven ids.
- Files: `core/catalogue/catalogue.go`, `core/catalogue/entries/developer.yaml`,
  `core/catalogue/entries/installers.yaml`, `core/catalogue/catalogue_test.go`, new `testdata` folders.
- Proven by: `make vet`, `make test` (both tags).
- Review: no. It removes nothing by itself; P3's review covers its use.

### P2. Removability walk (`core/fsx`)

- One new read-only function beside `RemoveItem`: walks an item by handles, no-follow, same device,
  and reports whether the person can remove every entry (design section 6.2). Owner uid and flags
  come through a seam so tests can stand in for root-owned and immutable entries.
- `RemoveItem` and every existing function unchanged (a diff check in review).
- Tests: every case of design section 12 "Removability walk".
- Files: new `core/fsx/removable.go`, new `core/fsx/removable_test.go`.
- Proven by: `make vet`, `make test` (both tags, `-race`).
- Review: yes.

### P3. Plan (`core/plan`)

- `Removal` type, `Request.Removal`, `Plan.Removal`, kept by `clonePlan`.
- `ActionDeletePermanently`. `PermanentAllowed` as design section 4, application cases included.
  `AppPolicy` allows the new action for an application item only when `PermanentAllowed` holds.
- In `check`: the switch from `ActionTrash` to `ActionDeletePermanently` after every existing check;
  for a bundle only with the plain Trash verdict and a passing removability walk. No existing line
  changes. `ActionRecycle` stays.
- `Make`: unknown removal refused; a permanent request refused when `IsRoot`.
- Plan totals per action and per app.
- Tests: the `PermanentAllowed` table; a golden that a `trash` plan is unchanged; a permanent plan
  accepts the same items; Finder bundle and non-removable bundle cases; root refusal; totals.
- Files: `core/plan/plan.go`, `core/plan/apps.go`, `core/plan/bundle.go` (the walk call only), new
  `core/plan/permanent.go` and `core/plan/permanent_test.go`.
- Proven by: `make vet`, `make test` (both tags, `-race`).
- Review: yes.
- After P1 and P2.

### P4. Executor (`core/executor`)

- The `ActionDeletePermanently` branch of design section 5.5: policy again, the bundle's walk again,
  dry run detail, asked line, `RemoveItem` through the held parent handle, the `incomplete` detail
  with entries left (and "the app is damaged" for a bundle).
- `noteApp` counts `deleted` with no reason as done. The bundle check before an app's first item.
  `Result.Action`. Summary counts of permanent deletes.
- Tests: every executor test of design section 12, with the existing hooks (`beforeRemove`,
  `parentDevice`, the `fsx` test hook through its seam).
- Files: `core/executor/executor.go`, new `core/executor/permanent_test.go`.
- Proven by: `make vet`, `make test` (both tags, `-race`); a test that lists every file left in the
  temporary home and the stand-in app folder after each case.
- Review: yes (Opus, full diff).
- After P0 and P3.

### P5. Engine and protocol (`core/engine`, `core/serve`)

- `Execute` takes the removal and the confirmed count; after `Take`, `removal-mismatch` and
  `confirm-mismatch` refuse and leave the plan spent.
- Capability `delete-permanently` in `hello`. Request and event fields of design section 7, per-app
  totals included, all additive. `can_delete_permanently` on items.
- Tests: mismatch cases, dry run without count, protocol goldens for old and new requests.
- Files: `core/engine/engine.go`, `core/serve/protocol.go`, `core/serve/serve.go`, their tests and
  `core/serve/testdata`.
- Proven by: `make vet`, `make test` (both tags, `-race`).
- Review: yes.
- After P4.

### P6. Command line (`core/cmd/preen`)

- `--delete-permanently` on `clean`; terminal check before the scan; refused under root; apps listed
  by name; the typed count; exit 3 on a decline; output words of design section 8; help text.
- Tests with the fake terminal of `helpers_test.go`: no terminal, wrong number, right number, `--yes`
  and `--confirm-count` ignored for this, apps named, dry run words, `--json` clean.
- Files: `core/cmd/preen/clean.go`, `core/cmd/preen/format.go` if needed, new
  `core/cmd/preen/permanent_test.go`.
- Proven by: `make vet`, `make test` (both tags); `preen clean developer --delete-permanently` and
  `preen clean applications --app <a small app> --delete-permanently` as dry runs on the reference
  Mac (dry runs are always allowed).
- Review: yes.
- After P5.

### P7. App model and engine client (`app/Sources/PreenKit`)

- Models for the new fields; the capability; the removal choice in `ModuleModel` with the reset rules
  of design section 10; plan and execute carry the same removal; the confirmation state for every
  real permanent run with the per-app totals; arming after `armAfter`; the engine's count sent.
- Tests against recorded event streams, including a test that no defaults key is written.
- Files: `app/Sources/PreenKit/Models.swift`, `EngineClient.swift`, `EngineService.swift`,
  `ModuleModel.swift`, `ModuleModel+Apps.swift`, `AppPlan.swift`, `Report.swift`, `ResultText.swift`,
  their tests.
- Proven by: `swift build`, `swift test`, `make vet` (the app source check).
- Review: yes (talks to the engine).
- After P5.

### P8. Window (`app/Sources/PreenUI`)

- The choice beside `DryRunSwitch`, the line under it, the button words and colour, the confirmation
  sheet with apps by name, the `never-auto` card line, the applications confirmation wording, the
  Done screen rows.
- Files: `app/Sources/PreenUI/Components.swift`, `ResultsView.swift`, `ModuleView.swift`,
  `AppsReviewView.swift`, `AppPlanView.swift`, `DoneView.swift`.
- Proven by: `swift build`, `swift test`; screenshots of the choice, the sheet and the Done screen
  in a dry run.
- Review: no for layout; the lead checks every sentence against design section 10.
- After P7.

### P9. Documents

- Foundation sections 7, 9 and 17 (rows of design section 11); part 4 sections 6 and 9 (a bundle and
  parts may be deleted in a permanent run, as design section 4); the Files design's section 10 line on
  the flag; this design's status.
- The open hand tests written down with their commands, marked "built, not run".
- Files: `docs/design/*.md`.
- Review: no.
- After P8.

## Not run until the owner says yes

- `preen clean developer --rule developer.editors.playwright --delete-permanently --apply`, then
  `preen log`.
- `preen clean applications --app <a small app the owner names and owns> --delete-permanently --apply`,
  then `preen log`.
