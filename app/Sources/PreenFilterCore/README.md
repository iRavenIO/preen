# app/Sources/PreenFilterCore

The decisions of the network filter, apart from macOS networking. It says whether a new connection (a
"flow") passes, holds the flows that wait for the person, keeps the records for the history, and reads and
writes the messages to and from the root helper. The extension in `app/Sources/PreenFilter/` uses it. It has
never run on real traffic.

It calls no NetworkExtension, opens no file or socket and reads no clock. The caller passes the time in, so
tests run all of it with fakes.

## Contents

| Path | What it does |
|---|---|
| `app/Sources/PreenFilterCore/FlowFacts.swift` | What is known of a flow and its code; the outermost app of a path; loopback and local addresses |
| `app/Sources/PreenFilterCore/Addresses.swift` | Reads addresses and ranges the way the helper does |
| `app/Sources/PreenFilterCore/FilterRules.swift` | The rules that name an app, checked and found by bundle identifier |
| `app/Sources/PreenFilterCore/FlowDecision.swift` | The rule for one new flow: allow, block or ask |
| `app/Sources/PreenFilterCore/AskQueue.swift` | The flows that wait in strict mode, and the answers kept until an app quits, with the processes that keep them |
| `app/Sources/PreenFilterCore/FlowRecords.swift` | Ended flows that wait for the helper, in batches |
| `app/Sources/PreenFilterCore/CutList.swift` | Which processes are cut from the network: the list of the helper, the answers about other processes, and the parts of a list |
| `app/Sources/PreenFilterCore/StrictJSON.swift` | A JSON reader that refuses a key written twice |
| `app/Sources/PreenFilterCore/FilterMessages.swift` | The messages to and from the helper, and the parts of a rule table |
| `app/Sources/PreenFilterCore/FilterEngine.swift` | Puts the parts together |
| `app/Sources/PreenFilterCore/ExtensionParts.swift` | What the extension does with plain values: facts of a flow, the table of flow ids, a bounded cache, pauses, and what counts of a signature |

## How a new flow is decided

The first line that fits wins. The subject is the app of the flow, else its program.

| Case | Answer |
|---|---|
| Preen itself: valid signature, own team and identifier | Allow |
| The far end is loopback | Allow |
| The app's process, or the one that opened the connection, is cut | Block, recorded by "cut" |
| A block rule fits | Block |
| An allow rule fits | Allow |
| Strict mode is off | Allow |
| The far end is in the local network | Allow |
| The subject is Apple's, with a valid signature | Allow |
| Anything else | Ask |

Before the first complete rule table, every flow is allowed, except one of a process that is cut.

## Cut processes

The helper keeps which processes are cut (`core/helper/README.md`, "Cut networks"). The filter says `cuts_ready`
and gets the list, in parts. A new list replaces the whole. A broken one is dropped, the last good one stays, and the filter reports a
fault until a whole list comes.

- A process is its number and the version of that number, both from the audit token. A program that starts another
  one in its place gets a new version and is unknown again.
- With an empty list nothing is asked.
- A flow of a process that is not known waits while `cut_check` asks the helper. Flows of one process share one
  question. The flow passes on to the rules after 1 second without an answer, after an error for that question,
  or when the helper is lost.
- At most 256 processes are asked about at once. Flows of a process already asked about wait with it. A process
  over the limit waits too and is asked about when a check ends; it passes when its 1 second is over. At most
  2,000 flows wait in all; one more passes, unless a process of it is known to be cut. So a cut program that
  starts enough processes at once can still get some out.
- After 3 checks in a row without an answer nothing is held for 30 seconds, then one check is tried, so that a
  helper that hangs does not slow every connection of the Mac. Listed processes stay cut.
- A "cut" answer from before the last list counts only when the list holds the process. Else the process is asked
  about again, because the cut may have been taken back.
- The first error without a number after `cuts_ready` is its answer (an older helper). It gives up no records.
- At most 4,096 answers are kept. Every "clear" answer is forgotten when a process is newly cut, because its parent
  can be that process.
- A cut ends the open flows of the process and blocks its waiting strict questions.
- When the helper is lost, what is in the list stays cut and what is unknown is allowed.
- After the extension starts again nothing is known until the first list, so flows are allowed.

## Use

```swift
let rules = FilterRules([
    FilterRule(id: "0000000000000001", action: .block, bundleID: "com.example.app")
])!
let code = CodeFacts(identifier: "com.example.app", valid: false, codeID: "/tmp/app")
let flow = FlowFacts(app: code, program: nil, address: [93, 184, 216, 34], port: 443)
let answer = decide(flow, rules: rules, strict: false, own: .nobody)  // .block
```

The system extension makes one `FilterEngine`, gives it a `FilterHelperLine` and a `FlowControl`, and makes
one call at a time. It calls `tick` at `nextDeadline` and now and then, so that questions end and records go.

## Dependencies

Foundation only. `app/Sources/PreenFilter/` and `app/Tests/PreenFilterCoreTests/` depend on it.

## Rules

- A rule table counts only when it is complete and every rule in it is right. Else the last table stays.
- An allow rule without a team fits only valid Apple code. Anybody can write an identifier into a program.
- A block rule with a team also fits code with a broken or missing signature.
- Code without a proven identifier shares no question and no kept answer with other code.
- A flow that waits for the cut question and ends first is not recorded: it never left and nothing was decided.
- Every waiting flow gets one verdict. One that ends first leaves the queue, and the last one ends its
  question.
- At most 256 questions are open, which is what the helper takes. A flow that would open one more is blocked.
- A flow for which macOS gives only a name fits no address rule.
- The batch of records on its way is sent again after 30 seconds without a confirmation, and once more after a
  "bad-request". A second "bad-request" gives it up and counts it.
- Without the helper, or with nobody to ask, waiting flows pass. "Somebody is there" ends 15 seconds after the
  helper last said so.
- A question and a kept answer are about one app and one direction. With a proven team and an app around the
  program, all programs of that app are one.
- An answer is kept only while a process of the app runs that the queue knows by its audit token: one whose flow
  waited or was decided by the answer. At most 1,024 processes are watched. One more gets no kept answer.
- A question whose last waiting flow ended stays open while a process of the app runs, until its 60 seconds are
  over: the person may be reading it, and a new flow of the app joins it.
- A question that the helper refuses lets its flows pass, and that app and direction are not asked about for 60
  seconds.
- A flow that was allowed after a wait is decided again when it is resumed (`FilterEngine.resume`).

## Test

```sh
swift test --package-path app --filter PreenFilterCoreTests
```

## Not finished

- The extension is built and goes into a signed app when the profiles are given. It never ran on a Mac, so
  nothing was ever blocked by this code.
- The extension never connected to the helper.
- It was never run on real traffic.
