# Part 4 plan: Applications

Date: 2026-11-14
Design: [../design/2026-11-14-part4-applications.md](../design/2026-11-14-part4-applications.md)
Status: built, steps 1 to 11. Step 10: the module is marked ready. A real uninstall and a real
reset have not yet been run on the reference Mac; they wait for the owner's yes

## Outcome

`preen scan applications` lists installed apps with their parts and the leftovers of apps that are
gone. `preen clean applications --app X` moves an app and its parts to the Trash, `--reset X` its
parts only. The window shows the module with an app list.

Done means:

- Every rule of design sections 3 to 6 has a test.
- A dry run on the reference Mac lists the apps of the survey, offers nothing of Apple's, and the
  leftovers group holds no entry of an installed app and no launch agent.
- Nothing is removed from the reference Mac by this part's work without the owner's yes.

## Ground rules

- All of part 1's rules. Tests use the fake home and the fake system root beside it. No test
  reads the real `/Applications`, asks Launch Services, Spotlight or the real process list, or
  starts a real tool.
- One step, one commit, tests included, pushed. One builder per step; steps that share a package
  run one after another.
- The module stays `ready: false` until step 10. Tests reach it through a test-only engine option
  that accepts a not-ready module. Step 10's dry run uses a local build with `ready: true` that is
  committed only when the run is clean.
- Steps marked "review" get an independent review of code and design before the commit.

## Steps

### 1. Catalogue data (committed)

- Module `applications` (`ready: false`), groups, `app-locations.yaml`, `protected-apps.yaml`,
  loaders and load checks.

### 1b. Catalogue follow-up

- Drop the form `<id>.<more>.plist`. The leftover flag of LaunchAgents becomes false.
- `generic` ids in `protected-apps.yaml` (framework defaults, example ids), with a lookup.
- `HoldsNeverAuto(path below the home)`: the titles of `never-auto` entries, of any module, whose
  patterns can match a path inside the given folder. A test asserts Docker's, UTM's and Draw
  Things' containers.
- Files: `core/catalogue` only.

### 2. App index (`core/apps`)

- Roots, bundles, wrapper form, receipt, owner uid, identity, last opened, completeness.
- After the design review: `Info.plist` read by handle and parsed from bytes; nested ids by a
  bounded walk of the whole bundle in both layouts; launch daemon and privileged helper folders;
  link targets read for their id; running process ids as a seam; folder write access; the system
  roots in a fake folder beside the fake home; a uid seam; the completeness rules of design
  section 4.
- Files: `core/apps` only. Review.

### 3. Paths: the new root-protected folders and the fake system root

- Root-protect the location folders of design section 5 and `~/Applications`.
- The test-only system root beside the fake home, in `core/paths`, with the release guard. `core/apps`
  then takes its fake roots from there.
- Files: `core/paths`, the seam file of `core/apps`. Review.

### 4. Matcher (`core/apps`)

- Pure functions over an index, the catalogue tables and location listings: parts of each app
  with `match`, `shared`, generic ids, and leftovers by the rules of design section 5.
- Container metadata reader, by handle and size-capped.
- Table tests from the survey cases named in design section 10.
- Files: `core/apps`. Review (false matches).

### 5. Owners by path (`core/procs`)

- "A process of the user runs from an executable inside this path", next to the id and exact path
  matches, with the engine's test hook extended for it. The refusal names what runs.
- Files: `core/procs`, the engine test hook. Review.

### 6. Scanner source

- Build the index, list the locations, run the matcher, offer in-home parts and leftovers with
  the fields and risks of design section 3 (`holds`, `never-auto` set here), the Spotlight date
  for bundles, notes for an incomplete index, unreadable containers, files under `/Library` found
  by exact id, and the two-modules-in-one-session rule.
- The test-only engine option for a not-ready module.
- Files: `core/scanner`, `core/engine`.

### 7. Plan and executor: app rules for in-home items

- Owners from the item and by path. `shared`. Parts before bundles. The leftover re-check through
  Launch Services at plan time and before the move. What stays behind is named in the plan result.
- Files: `core/plan`, `core/executor`. Review.

### 8. The bundle

- 8a `paths` and `trash`: the check for the app root; the test Trash accepts the fake home and the
  fake system root only. Review.
- 8b Scanner offers bundle items with their refusals. Plan: bundles last. Executor: second root,
  Trash only, the re-checks of design section 6, `app-incomplete`. Review, the widest of this part.
- Files: `core/paths`, `core/trash`, then `core/scanner`, `core/plan`, `core/executor`.

### 9. Protocol, command line, window

- 9a `item` fields, recorded streams and goldens; selectors `--app` and `--reset` in
  `core/plan/select.go`; `--all` and `--group installed-apps` refused for this module; scan
  output; note texts. Files: `core/serve`, `core/cmd/preen`, `core/plan/select.go`.
- 9b Window: app list review screen, sort, filters, per-app confirmation with what stays behind,
  no group tick for installed apps, note texts, pictures. Files: `app/` only.

### 10. Real-machine check

- Dry runs on the reference Mac, compared with the survey: no Apple app, no launch agent, no data
  of an installed app among the leftovers, Docker's container asks for its own yes. Check the
  protected ids against the apps installed here. Measure how often `owner-unknown` appears.
- `ready: true`, README, foundation section 17 rows, this plan's status.
- A real uninstall waits for the owner's yes.

### 11. Preference files (only with the owner's yes)

- The narrow allowance of design section 9, the Preferences row in `app-locations.yaml`. Review.

## Order

```
1 -> 1b -> 4 -> 6 -> 7 -> 8a -> 8b -> 9a -> 9b -> 10      (11 after 10, if agreed)
2 -> 3 -/        5 -/
```

1b and 2 touch different packages and run side by side. 5 can run beside 4.

## Not in this part

- Root-owned apps and files under `/Library` (part 5).
- Vendor and plugin groups, group containers, alias names, app updates.
- Login items and background items (part 6).
