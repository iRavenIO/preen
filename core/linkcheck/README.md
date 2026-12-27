# core/linkcheck

A test and nothing else. It checks that the packages of the root engine link no AppKit and no other part of the
window system. A root process must stay small and must not carry the calls of a person's session.

## Files

| File | What it does |
|---|---|
| `linkcheck_test.go` | The checks |

## How to use it

```sh
go -C core test ./linkcheck
```

The test asks `go list -deps` for the root packages and looks at their linker flags.

## Rules

| Rule | Test |
|---|---|
| No root package links AppKit, SwiftUI, Cocoa, Carbon or UIKit | `TestRootPackagesLinkNoAppKit` |
| `trash/recycle` and `memory/appkit` stay out of them | `TestRootPackageHasNeitherBridge` |
| The root mover never uses the Trash call of macOS | `TestRootMoverIsNeverTheTrashAPI` |
| The helper program links nothing of the person's program | `TestHelperProgramLinksNothingOfThePersonsProgram` |

A new package of the root engine goes into the list `rootPackages`.

## Depends on

The test imports `root` and `trash`, and needs the `go` command.

## Test

The command above. `-tags preentest` also works.

## Not finished

Run it after every change to `core/cmd` or `core/helper`.
