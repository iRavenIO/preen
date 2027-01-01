# app/Sources/PreenFilter

The network filter. It is meant to run as a macOS system extension. It is a content filter: macOS gives it
each new network connection, and it answers allow, drop or wait.

It takes the decisions from `app/Sources/PreenFilterCore/` and the rules from the root helper in `core/`. It
looks at no content and reads no rules from disk.

**State: it is built. The `Makefile` puts it into a signed app when the provisioning profiles are given, and
the person turns it on in the Firewall screen. macOS loads and runs the filter of the released 0.16.7 (seen on one
Mac on 2027-01-01). Its decisions on real traffic were not checked.**

## Contents

| Path | What it does |
|---|---|
| `app/Sources/PreenFilter/main.swift` | Hands the program to macOS as a system extension |
| `app/Sources/PreenFilter/FilterProvider.swift` | The provider macOS calls, the table of flows, the engine's queue and timer |
| `app/Sources/PreenFilter/CodeReader.swift` | From an audit token to the signature, team and outermost app of the running code |
| `app/Sources/PreenFilter/HelperLink.swift` | The XPC connection to the helper's network service |

## How a flow is handled

- `startFilter` applies settings with no rules and the default action "filter data", so every flow comes to
  the provider (`NEFilterSettings.h`, `initWithRules:defaultAction:`). The same header says that loopback
  traffic is allowed by default and does not come.
- `handleNewFlow` reads the signatures first, then asks the engine on one serial queue.
- An allowed flow gets a verdict with `shouldReport`, so that macOS reports its end with the bytes
  (`NEFilterProvider.h`, `shouldReport` and `NEFilterReport`).
- A waiting flow gets the pause verdict and is resumed later (`NEFilterDataProvider.h`, `pauseVerdict` and
  `resumeFlow:withVerdict:`). Just before it is resumed it is decided again: a block that came meanwhile wins.
- A waiting flow that ends leaves its question. The engine learns which processes still run from the provider:
  a look every 10 seconds, and a check when an answer is given or used.
- The same header says that a paused UDP flow is dropped after 10 seconds. A question waits 60 seconds, so a
  UDP flow in strict mode can be dropped before the person answers. It is then not resumed.
- At most 8,192 flows are remembered. The oldest one that is not waiting goes first. It is counted as a
  dropped record, and no later rule or cut reaches it.

## Cut processes

- From each audit token the provider reads the number and the version of the process (`audit_token_to_pid`,
  `audit_token_to_pidversion`, library `bsm`) and hands them to the engine as plain numbers. It takes both the
  app's token and that of the program that opened the connection: a cut of either counts.
- A cut ends open flows the same way as a new rule does, so whether an open connection really ends is not known.
- When the extension starts again it knows no cut until the helper sends the list. As before the first rule table,
  flows are allowed until then.
- When the helper is lost, listed processes stay cut and unknown ones are allowed. A helper that does not answer
  is left alone for a while (`app/Sources/PreenFilterCore/README.md`, "Cut processes").

## Signatures

- Code is found by audit token only. A process number can be given to another program.
- A team counts only when Apple's certificate chain vouches for it. A program signed by its own maker can
  name any team, and its signature is still whole.
- "Apple's own" means `anchor apple`. An App Store or developer certificate does not count.
- `handleNewFlow` waits at most 200 milliseconds for both signatures. After that the flow is paused until they
  are read, at most 2 seconds, so that the first connection of a blocked app does not get out. A flow that is
  still without an app then fits no app rule, and is allowed unless strict mode asks. The same calls for 83
  running apps took under 4 ms for half of them and 11 ms for the slowest. This was not measured inside the
  filter or with a cold disk.
- A process that runs but whose signature cannot be read, as after it deleted its own program file, is judged by
  the identifier the kernel holds (`SecTaskCopySigningIdentifier`). Nothing of it is proven. It has no path, so
  the app's `Info.plist` claim is not read, and a rule for the app's bundle identifier fits only when the two
  identifiers are the same.
- When macOS names another app than the process that opened the connection, and the app cannot be read, the
  process does not stand in for it. The flow has no app.
- When all 8 reads have run for more than 10 seconds, the filter reports a fault until one ends.
- The name and identifier of the outermost app come from its `Info.plist`. The program's signature does not
  cover that file, so they are a claim. A team rule still needs the program's own team.

## Open flows and a new rule

The header offers `updateFlow:usingVerdict:forDirection:` with a drop verdict, and the filter calls it for
every open flow that a new rule blocks. The header does not say that this acts on a flow that was already
allowed for good. No other call ends such a flow without reading its content. **Whether an open connection
really ends is not known.** The history records the flow as blocked when macOS reports its end.

## What it needs to run

- A Developer ID provisioning profile with the content filter entitlement, for the extension and the app.
- The approval of the person for the system extension and then for the filter.
- A release signature. Without one it does not connect to the helper.
- The root helper of the same developer team.

## Use

```sh
swift build --package-path app
make filter
```

`make filter` puts the program into `build/dev.koushamad.preen.network.systemextension`, unsigned. `make app`
with `SIGN_ID`, `APP_PROFILE` and `FILTER_PROFILE` puts it into the app.

## Dependencies

- `app/Sources/PreenFilterCore/` for every decision.
- Apple's `NetworkExtension`, `Network`, `XPC` and `Security` frameworks.
- The service `dev.koushamad.preen.helper.network` of the root helper.
- The `Makefile` builds the extension from this program. No other code depends on this directory.

## Rules

- It fails open: without rules, without the helper, or with a signature it cannot read in time, it blocks
  nothing that a rule it holds does not block. A fault in Preen must not cut the Mac off.
- Nothing slow runs on the engine's queue.
- The requirement for the helper is set before the connection starts.
- Logs hold counts and states, never a host, an address or an app.
- Each file may import only what its job needs. No file writes a file, starts a program or opens a
  connection. `app/Tools/check-sources.sh` enforces this.

## Test

This target has no tests. Its logic on plain values is in `app/Sources/PreenFilterCore/`, which is tested:

```sh
swift test --package-path app --filter PreenFilterCoreTests
```

## Not finished

- No full test by hand with a signed build has run: blocking a real connection, and the history of it.
