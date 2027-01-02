# Handover, 2027-01-01

For whoever goes on with Preen. It says what changed since 0.16.8 and what is still open.

## The release 0.17.0

0.17.0 is the first release with the certificate that ends on 2028-01-31. The `.pkg` of 0.16.8 does not open after
2027-02-01, because its certificate ends that day. `app/Bundle/profiles/README.md` says more.

`data/built/agent-rules.pdat` was signed again for it, with `--min-preen 0.17.0`: its rules use the new fields
`subcommand` and `value_options`. Older versions refuse the file and keep the rules they have.

## What changed

| Topic | Issues | Pull request |
|---|---|---|
| The source check test reads only what each case is about | part of #23 | #32 |
| After a merge, tests that the same files have passed do not run again | part of #23 | #33 |
| New signing profiles, and docs about certificates and extensions | | #34 |
| Tests and build; a release does not repeat green tests | #26, parts of #21 and #23 | #35 |
| Refusals and checks: launchd labels, program paths, property lists, links | #10, #11, #12, #13 | #36 |
| Engine: folder sizes, menu bar, extensions, snapshots, duplicates, tick boxes | #5, #7, #8, #9, #18, #20 | #37 |
| Agents: the live page, harmless commands | #16, #17 | #38 |
| Words in the window | #6, #14, #19, part of #29 | #39 |
| The test that waited for ticks | #23, part of #21 | #40 |
| The report jobs say which test hangs | part of #21 | #41 |
| An own password in place of one that somebody else set; icons off the main thread | #29, part of #21 | #42 |
| Two tests that failed or hung only on GitHub's Macs | part of #21 | the one after #42 |

## Still open

- **#21, the tests that depend on the Mac.** Every time limit now grows with the slowness of the Mac. When "engine
  speed (a report)" and "window tests (a report)" are green five times in a row, the tests that measure a time become
  required again. The speed job was cut off at its time limit in the round of #40 and was green in those of #41 and #42.
  The window job has not been green yet. Four causes are repaired: the space bar on a tick box (#37), Reduce Motion,
  which is on on GitHub's Macs (#40), icons of apps, which macOS does not deliver there (#42), and a click on a text
  field, which waits for the mouse up on macOS 26 (the pull request after #42). The tests after
  `escapeInTheSearchFieldClearsTheTextAndOnlyAnEmptyFieldGoesBack` have never run on GitHub, so more can come up.
- **A test process can end early with code 0.** An event posted into the app's queue stops the run loop of the test
  process, and Swift then ends it as if all were well. `safe-test.sh` does not notice that the line "Test run with" is
  missing. No test does this today.

## Not tested

- Nothing of this was tried by hand in the running app: the space bar on a tick box, the live page of Agents, the new
  lines in the Overview and after an update.
- The own password at sign-in against a real server. The tests use a stand-in.
- A real VPN, a Mac that charges, and a real local snapshot.
- Folder sizes on a cold disk. With the folders in memory, eight readers are about 1.4 times as fast as one.
- The monitor at work. On the one Mac that was looked at, macOS refused it with "not permitted". It needs Full Disk
  Access, which the person gives in System Settings.

## How the work goes

- One pull request at a time, related issues together, one commit for each issue.
- Merge only when the 13 required jobs are green. A round takes up to an hour. GitHub's auto-merge does it for a pull
  request that was reviewed: `gh pr merge --auto --rebase NUMBER`. It is switched on for each one by hand, never for one
  of somebody else before a review. No workflow may merge.
- A Mac of GitHub sometimes loses its network. Then run only that job again.
