# core/protect/act

Acts on the findings of the Protection scan (`core/protect/scan`). Per finding it plans the person's choice:
quarantine, delete permanently or keep. It then stops the programs, switches off what starts them and moves or
deletes the file. The person's engine uses it for their own files, the root helper for system places.

## Files

| File | What it does |
|---|---|
| `act.go` | Choices, reasons, limits, `Plan`, `Item`, `Ident` |
| `plan.go` | `BuildPlan`: the plan from a scan result |
| `run.go` | `Execute`: runs a plan once |
| `hold.go` | `Inspector`, `BuildHoldPlan`, `ExecuteHold`: the files a session of an AI agent made |
| `root.go` | `BuildRootPlan` and `ExecuteRoot`, for the helper |
| `move.go` | The move into the quarantine |
| `quarantine.go` | The quarantine folder, its records, `List` and `Restore` |
| `fs.go` | Handle-based file calls: identity, hash, execute bits, quarantine mark |
| `stop.go` | Stops the programs of an item |
| `proc.go`, `agent.go` | Read one process; switch off a launch agent |
| `seams_release.go`, `seams_test_tag.go` | The real system calls, and stand-ins for a test build |
| `*_test.go` | Tests |

## How to use it

```go
p, err := act.BuildPlan(result, act.Options{Home: home})
res, err := act.Execute(ctx, p, act.RunOptions{Apply: false, Log: store})
```

Without `Apply` nothing changes. `result` is a `scan.Result`, `store` a `records.Store`. No path comes from the
caller: a finding is named by its id. `act.List(home)` and `act.Restore(home, id, apply)` work on the
quarantine.

## Rules

| Rule | Why | Test |
|---|---|---|
| An agent of `/Library/LaunchAgents` is stopped, not switched off; its plist stays and is not moved. An agent that cannot be stopped moves nothing | Only the person switches an agent off | `TestRootRunStopsAnAgentAndLeavesItsPlist`, `TestRootRunAnAgentThatCannotBeStoppedMovesNothing` |
| A plan runs once, within 10 minutes, and its digest must match | A stale plan describes another Mac | `TestPlanExpiresAndRunsOnce`, `TestRootRunOnce`, `TestRootRunExpired` |
| Identity is checked again by handle right before the move, and the hash when there is one | The file may have been swapped | `TestIdentityChangedAfterThePlanIsRefused`, `TestRootFindingWithChangedHashIsRefused` |
| The plan takes only what the scan found: the same content where the scan has a hash, else the same object. What lies inside the target is looked at again at the run and right before the move | Another file may stand at the path | `TestAnotherFileAtThePathOfAFindingStays`, `TestAFindingWithNoHashIsHeldToTheObjectTheScanSaw`, `TestAFileThatChangedDuringTheScanStays`, `TestTheFlaggedPartIsLookedAtRightBeforeTheMove` |
| An object swapped in just before the rename is put back | The wrong file must not move | `TestAFileSwappedBeforeTheRenameIsPutBack`, `TestAStrandedObjectKeepsItsEntryAndRecord` |
| No link is followed, at the target or in the quarantine | A link could lead anywhere | `TestLinkAtTheTargetIsRefusedAndNotFollowed`, `TestLinkInTheQuarantineRootIsRefused` |
| A failed move to the quarantine is never followed by a delete | The person chose a move | `TestAFailedQuarantineIsNeverFollowedByADelete`, `TestFailedQuarantineNeverDeletesOrTrashes` |
| Nothing moves to another volume | A move there would be a copy and a delete | `TestAnotherVolumeMovesNothing` |
| A permanent delete needs the typed count, is never done as root, and takes all of an item or none | It cannot be undone | `TestDeletePermanentlyNeedsTheTypedCount`, `TestRootPlanRefusesDelete`, `TestDeleteRefusesATargetWithAPartThatCannotBeRemoved` |
| A launch plist in a startup folder is never deleted | The person may want it back | `TestAStartupPlistIsNeverDeletedWhateverTheCase` |
| Apple's programs are never stopped; pid, start time and path are read before each signal | A pid can be reused | `TestStopRefusesAnAppleSignedProgram`, `TestStopRefusesAChangedStartTime` |
| Protected places are refused. A browser extension folder is the one exception, with the browser closed | See `core/paths` | `TestRefusalsOfTheTarget`, `TestExtensionPathCaseDoesNotSkipTheBrowserCheck` |
| Restore never overwrites and does not trust the record | A record can be changed | `TestRestoreRefusesATakenNameAndAReplacedParent`, `TestRestoreDoesNotTrustTheRecord`, `TestACraftedRecordCannotSetTheSetuidBit` |
| A quarantined file loses its execute bits and gets `com.apple.quarantine` | It must not start again | `TestRootFindingGoesToQuarantineWithoutExecuteBits` |
| The first record holds the planned modes and mark | A stop half way still puts them back | `TestStopHalfWayStillGivesTheModesBack` |

Limits: `StopGrace` 5 seconds after SIGTERM, then SIGKILL; `MaxModeWalk` 100,000 entries, past which the item
is marked partial.

## Files of an agent's session

`core/agentlog/hold` says which files a session made; this package checks and moves them.

```go
in, err := act.NewInspector(home)
f, reason, line := in.Inspect(path)      // no link followed; empty reason when it can be held
f.ID = "1"
p, dropped, err := act.BuildHoldPlan(ctx, home, act.Origin{Agent: agent, Session: session}, []act.HoldFile{f})
res, err := act.ExecuteHold(ctx, p, []string{"1"}, act.RunOptions{Apply: false, Log: store})
```

| Rule | Why | Test |
|---|---|---|
| Identity, change time, mode and the content hash (files up to 256 MiB) must be those of the list | The file may have been replaced | `TestReplacedFileIsRefusedAtTheMove`, `TestHoldHashIsCheckedAtTheMove` (the first in `agentlog/hold`) |
| No link anywhere in the path, one name only, a plain file of the person below the home, no protected or system place | What is held is that file and can come back | `TestLinkAndLinkedParentAreRefused`, `TestHardLinkIsRefused`, `TestProtectedAndSystemPlacesAreRefused` |
| The record names the origin (kind `agent`, agent, session) and one part; any other shape is damaged | A record can be changed | `TestCraftedRecordOfAnAgent` |
| Nothing is stopped or switched off | The person decides about the session | |

## Depends on

`apps`, `codesig`, `fsx`, `paths`, `plistx`, `procs`, `protect/ignore`, `protect/scan`, `records` and
`startup`. Used by `cmd/preen`, `engine`, `helper` and `serve`.

## Test

```sh
go -C core test -tags preentest ./protect/act
go -C core test ./protect/act
```

The acting tests need the tag. The plain run holds `TestReleaseHasNoSeams` and
`TestEveryReasonOfSection9IsNamed`.

## Not finished

Open points:

- The helper has no pid of the client, so it protects Preen by bundle id and paths.
