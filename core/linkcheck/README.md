# core/linkcheck

It holds the tests of what the programs link, and nothing else. The packages of the root engine and the helper link no
AppKit and no other part of the window system. A root process must stay small and must not carry the calls of a person's session.

## Files

| File | What it does |
|---|---|
| `linkcheck_test.go` | The checks |

## How to use it

```sh
go -C core test ./linkcheck
```

The test asks `go list -deps` for the root packages and looks at their linker flags,
their compiler flags and the headers that their Go, `.c`, `.m` and `.h` files include.

## Rules

| Rule | Test |
|---|---|
| No root package links AppKit, SwiftUI, Cocoa, Carbon or UIKit | `TestRootPackagesLinkNoAppKit` |
| `trash/recycle` and `memory/appkit` stay out of them | `TestRootPackageHasNeitherBridge` |
| The root mover never uses the Trash call of macOS | `TestRootMoverIsNeverTheTrashAPI` |
| The helper program links nothing of the person's program, and none of its packages includes a header of the window | `TestHelperProgramLinksNothingOfThePersonsProgram` |
| The person's program links no XPC listener | `TestPersonsProgramLinksNoXPCListener` |
| Only `memory/appkit` sets the AppKit calls, and only `cmd/preen/main.go` installs them | `TestAppKitIsSetOnlyWhereItIsAllowed` |
| A release build signals agents through the real call, a test build through the seam | `TestAgentSignalSeamFollowsTheBuildTag` |
| The checks see what they look for, also when it is planted in a C file | `TestTheCheckSeesTheBridges` |

A new package of the root engine goes into the list `rootPackages`.

## Depends on

The test imports `root` and `trash`, and needs the `go` command.

## Test

The command above. `-tags preentest` also works.

## Not finished

Run it after every change to `core/cmd` or `core/helper`.
