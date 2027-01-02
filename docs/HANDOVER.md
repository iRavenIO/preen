# Handover, 2027-01-01

For whoever goes on with Preen. It says what changed since 0.16.8, what must happen before the next release, and what
is still open.

## Before the next release

Nothing was released. No tag was set.

1. **Release before 2027-02-01.** The `.pkg` of 0.16.8 is signed with a certificate that ends that day, and macOS does
   not open it afterwards. `app/Bundle/profiles/README.md` says more.
2. **Sign the data package again.** `data/agent-rules.json` has two new fields, `subcommand` and `value_options`. Build
   the package with `--min-preen` and the first version after 0.16.8. Older versions refuse it and keep the rules they
   have.
3. Move the lines under "Unreleased" in `CHANGELOG.md` to the new version.

The release workflow now uses the certificate that ends on 2028-01-31. No release has run with it yet. A trial build
was signed with it on a Mac; it was not notarized and not started.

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
| An own password in place of one that somebody else set | #29 | the one after #41 |

## Still open

- **#21, the tests that depend on the Mac.** Every time limit now grows with the slowness of the Mac. When "engine
  speed (a report)" and "window tests (a report)" are green five times in a row, the tests that measure a time become
  required again. The speed job was green in the rounds of #37, #38 and #39, and was cut off at its time limit in that of
  #40. The window job has not been green yet. Two causes are repaired: the space bar on a tick box (#37), and Reduce
  Motion, which is on on GitHub's Macs, for `openMarksGrowOnlyWhileThePageIsSeen` (#40). Since #37 the job also hangs in
  a test until its limit of three hours. Which test is not known: the log came in large pieces. `app/Tools/ci-watch.sh`
  now prints each line at once, and ends a job that is quiet for 15 minutes after it has said what the test was doing.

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
