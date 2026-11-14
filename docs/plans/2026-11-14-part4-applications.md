# Part 4 plan: Applications

Date: 2026-11-14
Design: [../design/2026-11-14-part4-applications.md](../design/2026-11-14-part4-applications.md)
Status: plan, nothing built

## Outcome

`preen scan applications` lists installed apps with their parts and the leftovers of apps that are
gone. `preen clean applications --app X` moves an app and its parts to the Trash, `--reset X` its
parts only. The window shows the module with an app list.

Done means:

- Every rule of design sections 3 to 6 has a test.
- A dry run on the reference Mac lists the apps of the survey, offers nothing of Apple's, and the
  leftovers group holds no entry of an installed app.
- Nothing is removed from the reference Mac by this part's work without the owner's yes.

## Ground rules

- All of part 1's rules. Tests use the fake home and the fake app root. No test reads the real
  `/Applications`, asks Launch Services or Spotlight, or starts a real tool.
- One step, one commit, tests included, pushed. One builder per step; steps that share a package
  run one after another.
- The module stays `ready: false` until step 9, so no build offers a half-made module.
- Steps marked "review" get an independent review of code and design before the commit.

## Steps

### 1. Catalogue data

- `modules.yaml`: `applications`, `ready: false`, groups `installed-apps` and `leftovers`.
- `app-locations.yaml`: the table of design section 5 (location, part, forms). Preferences is not
  in it.
- `protected-apps.yaml`: bundle ids of password managers, VPN clients, security tools, and the
  list of ids that are never leftovers.
- Loader and load checks: locations are `~/Library/...` literals that pass the protected-path
  rules, forms are from a fixed set, ids have id shape, no duplicates.
- Files: `core/catalogue` only.

### 2. App index (`core/apps`)

- Reads the roots of design section 4 through directory handles, no links followed.
- Per app the fields of section 4. Bundle id and names through the existing CFBundle bridge, with
  the wrapper form for iPhone and iPad apps.
- Seams: the app roots, the Launch Services lookup, the Spotlight last-opened lookup. Test builds
  point the roots below the fake root and stub the two lookups.
- `Index.Complete()` and the reasons it is not.
- Files: `core/apps` (new), nothing else. Review (it reads outside the home).

### 3. Matcher (`core/apps`)

- Pure functions over an index and a location listing: parts of each app with their `match`, the
  shared-id case, and leftovers by the rules of section 5.
- Table tests from the survey cases named in design section 10.
- Files: `core/apps/match*.go`. Review (false matches).

### 4. Scanner source

- A new source for the module: build the index, list the locations, run the matcher, offer items
  with `App`, `AppName`, `Part`, `Match` and the app's owners. Notes for an incomplete index, for
  files under `/Library` found by exact id, and for bundles without an id.
- In-home parts and leftovers only. No bundle items yet.
- Files: `core/scanner`, `core/engine` wiring.

### 5. Plan and executor: app rules for in-home items

- Owners taken from the item. The `shared` refusal. Risk `never-auto` for protected kinds.
- Files: `core/plan`, `core/executor`. Review.

### 6. The bundle

- `paths`: the check for the app root of design section 6. The home check is not changed.
- Scanner offers bundle items with their refusals (`needs-admin`, `system-extension`).
- Plan: bundle last. Executor: second root, Trash only, bundle id read again, `app-incomplete`.
- Test Trash accepts the fake app root.
- Files: `core/paths`, `core/scanner`, `core/plan`, `core/executor`, `core/trash`.
  Review, the widest of this part. Split into 6a (paths and trash seam) and 6b (the rest).

### 7. Protocol and command line

- `item` fields, recorded streams and goldens.
- `preen scan applications` output, `--app`, `--reset`, the note texts.
- Files: `core/serve`, `core/cmd/preen`.

### 8. Window

- App list review screen, sort, filters, per-app confirmation, note texts.
- Pictures of the new screens.
- Files: `app/` only.

### 9. Real-machine check

- Dry runs on the reference Mac, compared with the survey. Fix what they show.
- `ready: true`, README, foundation section 17 rows, this plan's status.
- A real uninstall waits for the owner's yes.

### 10. Preference files (only with the owner's yes)

- The narrow allowance of design section 9, the Preferences row in `app-locations.yaml`. Review.

## Order

```
1 -> 2 -> 3 -> 4 -> 5 -> 6a -> 6b -> 7 -> 8 -> 9
                                  (10 after 9, if agreed)
```

Steps 1 and 2 touch different packages and can run side by side.

## Not in this part

- Root-owned apps and files under `/Library` (part 5).
- Vendor and plugin groups, app updates.
- Login items and background items (part 6).
