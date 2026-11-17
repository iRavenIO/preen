# The root relay in `preen serve` (step R9, as built)

Status: built and tested in `core/serve` with a scripted helper and with the real helper handler over the
real root engine on a fake system root. Not run against the installed helper (hand test T16).

This note says what serve now sends and accepts. It follows `2026-11-15-root-helper.md`, sections 5, 10.1
and 11. Protocol 1 stays; every change is additive.

## 1. How it works in one paragraph

The person's engine never talks to the helper. When it needs the helper it sends the event `root_call`.
The app turns that into a helper request: it drops `type`, `request_id` and `call`, sets the helper's `id`
to `call`, and sends the rest as it is. Each event of the helper goes back to serve as the request
`root_event`, and the helper's reply as `root_reply`. The window sees one session, one plan and one
confirmation. Serve makes the call ids (`c1`, `c2`, ...). An answer for a call that is not open is an
error and changes nothing.

## 2. New messages

### 2.1 `hello`

`capabilities` now holds `"root-helper"` (always; it says serve can relay, not that a helper is there).

### 2.2 `helper_state` (app to serve)

```json
{"type":"helper_state","request_id":"hs","state":"ready","build":"00000100"}
```

`state` is `ready` or `none`. `build` is at most 64 plain characters. Serve answers:

```json
{"build":"00000100","request_id":"hs","state":"ready","type":"helper_state"}
```

The state starts as `none`. Another value, or a build with a line break, is `bad-request`.

### 2.3 `root_call` (serve to app)

`request_id` is the window's request that caused the call. The other fields are the op's fields, exactly as
the helper's decoder wants them (checked in the end to end test with `helper.Decode`). No call carries a
path, a command, a user id, a home or an environment. Only module ids, the helper's own ids, yeses,
`dry_run` and the digest go.

| Op | Example |
|---|---|
| scan | `{"call":"c1","modules":["cleanup"],"op":"scan","request_id":"s1","type":"root_call"}` |
| plan | `{"call":"c2","confirmed":{"h1":true},"items":["h1","h2"],"op":"plan","request_id":"p1","session":"R1","type":"root_call"}` |
| execute, real | `{"call":"c3","confirm":"<digest>","dry_run":false,"op":"execute","plan":"Q1","request_id":"x1","type":"root_call"}` |
| execute, dry | `{"call":"c3","dry_run":true,"op":"execute","plan":"Q1","request_id":"x1","type":"root_call"}` |
| cancel | `{"call":"c2","op":"cancel","request":"c1","request_id":"s1","type":"root_call"}` |
| free | `{"call":"c1","op":"free","request_id":"f1","type":"root_call"}` |
| moves | `{"call":"c1","op":"moves","request_id":"m1","type":"root_call"}` |
| restore, dry | `{"call":"c2","dry_run":true,"op":"restore","record":"m-1","request_id":"t1","type":"root_call"}` |
| restore, real | `{"call":"c3","confirm":"m-1","dry_run":false,"op":"restore","record":"m-1","request_id":"t2","type":"root_call"}` |

A cancel names the call to stop in `request`. That is the helper's `id` of the request in flight, which the
app set to the call id.

### 2.4 `root_event` and `root_reply` (app to serve)

```json
{"type":"root_event","request_id":"e1","call":"c1","event":{"id":"c1","type":"item", ...}}
{"type":"root_reply","request_id":"r1","call":"c1","reply":{"id":"c1","type":"scan_done", ...}}
{"type":"root_reply","request_id":"r1","call":"c1","error":"no-helper"}
```

The helper's own `id` in every event and reply must be the call id (the app sets it). Another id, or none, is `bad-event` for an event and `bad-reply` for a reply (the call then ends as `bad-reply`).

`error` is `no-helper`, `no-answer` or a helper code. It may carry `message`. A reply and an error together
are `bad-request`. A helper `error` message inside `reply` ends the call the same way as `error`.

Serve decodes everything the helper sends into fixed shapes. It refuses an unknown field, a wrong type, a
duplicate type of message for the op, a string over 4,096 bytes (ids over 64), a NUL byte, a negative
size, a list over 5,000 entries and a message over 512 KiB. Nothing of a helper message reaches the window
as raw JSON.

| Op | Events it takes | Replies it ends with |
|---|---|---|
| scan | `item`, `group` | `scan_done` |
| plan | none | `plan_ready` |
| execute | `result` | `run_done` |
| free | none | `free_done` |
| moves | none | `moves` |
| restore | none | `restore_done` (not `finish_done`: that is `bad-reply`) |
| cancel | none | `ok` |

Errors serve sends for a bad answer, with the `request_id` of the `root_event` or `root_reply`:

| Code | When |
|---|---|
| `unknown-call` | The call is not open (never made, or already over). Nothing changes. |
| `bad-event` | The event is refused (shape, or not an event of this op, or against the scan). The call goes on. |
| `bad-reply` | The reply is refused. The call ends as `bad-reply`. |
| `bad-request` | The request itself is wrong (no event, a reply and an error together, a bad `error` code). |

### 2.5 Time limits

A scan ends as `no-answer` after 2 minutes of silence. A run (execute and restore) after 10 minutes of
silence. A plan call after 5 minutes (its dry run can cover 300 items). Every other call after 30 seconds. An event of the helper starts the silence again. When the
person cancels, serve relays the cancel and gives the call 30 seconds to end. When the app's input closes,
every open call ends as `no-answer` at once.

## 3. What the window sees

### 3.1 Scan

The root items are normal `item` events with an id serve made (`r1`, `r2`, ...) and `"by":"administrator"`.
They are never preselected.

```json
{"item":{"blocked":"","blocked_by":"","by":"administrator","group":"system-caches","id":"r1","label":"","last_used":null,"module":"cleanup","nominal_size":100,"partial":false,"path":"/Library/Caches/com.example.a","preselected":false,"remove":"trash","risk":"review","rule":"cleanup.system-caches","size_from_tool":false,"size_on_disk":8192,"title":"System caches","tool_refuses":false},"request_id":"s1","type":"item"}
```

`scan_done` waits for the helper. Group totals add up, and the helper's notes are added to the notes. When
the helper fails, the person's part stays usable and one note is added (the `reason` is the code):

```json
{"detail":"The system places could not be scanned: the helper is busy with another job","path":"","reason":"busy","rule":""}
```

Without a ready helper the groups that only system entries fill are listed with state `needs-helper`, but only after the app has sent `helper_state` at least once. An app that does not know the relay sees no new group:

```json
{"id":"system-caches","items":0,"rules":["cleanup.system-caches"],"selected":0,"selected_size":0,"size":0,"state":"needs-helper","title":"System caches"}
```

A group that both engines fill keeps the person's state and gets no `needs-helper` (see the leftovers).
When the helper fails after items were listed, the root groups are in `scan_done` with the counts of what was listed and the state `incomplete` (a group both engines fill keeps the person's state and gets the counts added). The note says why. Those items cannot be planned: a plan refuses them as `scan-incomplete`. A cancel that comes while the helper's part is awaited makes the scan `cancelled` and adds no note, whenever it comes.

### 3.2 Plan

The window sends one `plan` with ids of its session. Serve sends the ids it made to the helper, as the
helper's own ids, and the rest to the person's engine. The person's ignore lists are applied first: an
ignored root item is refused as `ignored` and its id never goes to the helper. The yeses in `confirmed`
follow their items.

One `plan_ready` comes back. The root items are in `accepted` and `rejected` with `by` and, for accepted
ones, the `restore` facts. `administrator` holds the root totals and the root dry run's lines under the
window's ids. `person` holds the person's own totals. `expires_in_seconds` is the earlier of the two
expiries.

```json
{"accepted":[{"action":"delete","item":"i1"},{"action":"trash","by":"administrator","item":"r1","restore":{"attributes":false,"available":true,"bytes":8192,"entries":3}}],"administrator":{"bytes":8192,"dry":[{"bytes":8192,"dry_run":true,"item":"r1","path":"/Library/Caches/com.example.a","restore":{"attributes":false,"available":true,"bytes":8192,"entries":3},"state":"trashed","trashed_to":"/Users/person/.Trash/com.example.a"}],"items":1},"expires_in_seconds":600,"person":{"bytes":4096,"items":1},"plan":"P1","rejected":[],"request_id":"p1","type":"plan_ready"}
```

The helper's digest and plan id stay inside serve. With only root items, serve names the plan itself
(`rp` and 16 hex characters).

If the helper answers `too-large`, serve refuses the whole plan with the error code `too-large`. If it
answers any other error, the root items are refused with that code as the reason and the person's part is
still planned. A helper plan is refused whole (`bad-reply`) when it names an item that was not asked for, or one twice, or when its dry run does not have exactly one line for each accepted item and none for another item.

### 3.3 Run

`execute` runs the person's part first (its engine puts app bundles last), then the root plan. The root
results come back as normal `result` events with `by`, `restore` and, when the helper gives one, `record`
(its id in root's log):

```json
{"by":"administrator","bytes":8192,"dry_run":false,"item":"r1","path":"/Library/Caches/com.example.a","reason":"","request_id":"x1","restore":{"attributes":false,"available":true,"bytes":8192,"entries":3},"state":"trashed","trashed_to":"/Users/person/.Trash/com.example.a","type":"result"}
```

One `run_done` follows. `summary` holds the totals of both parts. `administrator` holds the root part on
its own. `free_before` is measured before the first item and `free_after` after the last (real runs).

```json
{"administrator":{"failed":0,"skipped":0,"trashed":2,"trashed_bytes":12288},"free_after":{"raw":1000},"free_before":{"raw":1000},"request_id":"x1","summary":{"deleted":0,"dry_run":false,"failed":0,"freed_bytes":0,"skipped":0,"trashed":3,"trashed_bytes":16384},"type":"run_done"}
```

- A dry run of the plan is a dry run of the root plan. It sends no `confirm`.
- The plan runs once across both parts. Serve keeps every plan id that had a root part as spent for good. A second `execute` of it is `plan-used`, also after any refusal below, so the person's part can never run alone later.
- The plan is refused whole as `plan-expired` when the earlier of the two expiries has passed, and as `busy` or another error when the person's engine refuses it. It is spent in each case.
- Before the run the root items are checked against the ignore lists again. If one is hit, the whole root part is skipped (reason `ignored`) and the helper is not asked.
- If the helper refuses the root plan before it runs (`unknown-plan`, `plan-used`, `plan-expired`, `confirm-mismatch`, `busy`, `not-admin`, `no-person`, `unsigned`, `older-than-before`), or `no-helper` comes for a call that never left serve, every root item ends as `skipped` with that code as the reason, and `administrator.error` and `error` carry the code. The person's part still reports.
- Any other end of a call that was sent (`no-answer`, `bad-reply`, `no-helper` in the middle, any other code) leaves the items without a result as `failed`, never as `trashed` or `skipped`. The item may have been moved, so the detail says to look in the log.
- An item the helper gave no result for, in a reply that ended well, is `failed` with reason `no-result`.
  A result for an item that is not in the plan, a second result for one item, or a result that disagrees
  about `dry_run` is refused as `bad-event` and changes nothing.
- If the run was cancelled before the root part, or the person's part failed, the root items end as
  `skipped` with reason `cancelled` or `not-run`, and the helper is not asked.
- If the person's log cannot be written, the root plan is not run (`skipped`, reason `log-failed`).

### 3.4 The person's log

For a real run only. In this order:

1. A root line (`kind: root`, action `administrator-run`, state `asked`, detail `plan Q1, 2 items`).
2. One item line per root item, with `by: "administrator"` and `root_line` when the helper gave one.
3. A root line with the outcome (`done`, or `failed` with the code as reason).

`records.Record` gained the two fields `by` and `root_line`. Both are left out when empty, so old lines
read as before (`core/records/administrator_test.go`).

### 3.5 `free`

With a ready helper, `free` is relayed (op `free`). The helper's `free_done` comes back as serve's own
`free_done`, with the same field names:

```json
{"after":{"app":1,"cached":1,"compressed":1,"free":4,"installed":16,"page_size":16384,"pressure":"normal","swap_total":0,"swap_used":0,"used":9,"wired":1},"before":{...},"exit":0,"request_id":"f1","state":"done","type":"free_done"}
```

An error of the helper is the error `free-failed`. When the helper is not ready, is gone (`no-helper`) or
answers `unsupported`, `free` runs as before.

### 3.6 `root_moves` and `root_restore`

```json
{"type":"root_moves","request_id":"m1"}
{"moves":[{"can_finish":false,"can_restore":true,"entries":3,"path":"/Library/Caches/a","record":"m-1","status":"done","time":"2026-11-17T08:00:00Z","trashed_to":"/Users/person/.Trash/a"}],"request_id":"m1","type":"root_moves"}

{"type":"root_restore","request_id":"t1","record":"m-1","dry_run":true}
{"dry_run":true,"entries":3,"left":0,"record":"m-1","request_id":"t1","restorable":true,"state":"would-restore","steps":["a"],"type":"root_restore_done"}
```

`dry_run` is required. A real restore sends the record again as `confirm`, as the helper wants. A reply for
another record or another `dry_run` is `bad-reply`. A failed call is the error `root-failed`, with the code
in brackets in the message. A restore waits up to 10 minutes, as a run does.

## 4. What is not done

- `finish` of a stopped hand-over has no request.
- Hand test T16 (the real XPC path) is the owner's.

Nothing reaches the window after the end of its request: a result or item is sent under the lock that the end takes.

## 4a. The Overview

The Overview uses the same code and the same rules as the plain scan, plan and run. Only what differs is
listed here.

- **Scan.** The Overview's modules that have system entries (not the ones named in `skip`) get one
  `root_call` scan, sent when the Overview starts. Items, groups, notes, `needs-helper` (only after the
  first `helper_state`), `incomplete` and the cancel behave as in 3.1. System items are counted in the
  `progress` totals (`items`, `bytes`). The step events and the step figures are the engine's own and do
  not count them. A step skipped while the Overview runs (`cancel` with `step`) does not stop the helper's
  scan of that module.
- **Summary.** System items are worth a look and are never ticked, so the engine's `ready` and `look`
  figures do not hold them. `scan_done.overview` gets one more field when the helper took part and
  finished:

```json
{"overview":{"steps":[...],"summary":{...},"system":{"items":2,"size":12288}}}
```

- **Plan.** `plan` with `"scope":"overview"` splits the ids as in 3.2. The person's part is the Overview's
  own plan (storage items and startup rows). `plan_ready` is the Overview's, with `startup` as before, plus
  `person` and `administrator` as in 3.2. A system item of a module that is not one of the four storage
  modules is refused as `not-in-scope`. `expires_in_seconds` is the earlier of the Overview plan's life and
  the helper plan's. With only system items the plan id is serve's own (`rp...`) and `startup` is empty.
- **Run.** Order: the startup rows, then the person's storage items (the engine's own order), then the
  root plan. Results, the spent plan, expiry, the ignore re-check and the `failed` or `skipped` rules are as
  in 3.3. `run_done` has `summary` with both parts, `administrator`, and `startup` as before.
  A refusal of the Overview part (unknown, used or expired plan, busy, a wrong count) refuses the whole run.

```json
{"administrator":{"failed":0,"skipped":0,"trashed":2,"trashed_bytes":12288},"request_id":"x1","startup":{"failed":0,"not_run":0,"refused":0,"removed":0,"would_remove":0},"summary":{"deleted":0,"dry_run":false,"failed":0,"freed_bytes":0,"skipped":0,"trashed":3,"trashed_bytes":16384},"type":"run_done"}
```

## 4b. Startup (capability `startup-root`)

`hello` lists `startup-root`. With a ready helper, a `startup` request also sends `root_call` op `startup` (no
field besides the call). The reply `startup_rows` is decoded strictly (at most 1,000 rows, 4 MiB, strings at most
4,096 bytes, no NUL, no unknown field; a root_reply line may be up to 5 MiB, every other request line 1 MiB).

- **Rows.** One `startup` event, `snapshot` is the person's own snapshot id. A person's row of
  `/Library/LaunchDaemons` or `/Library/LaunchAgents` is replaced only by a root row with the same plist (and
  label). Every other row of the person's stays, with one line in `notes.lines` that says the administrator's rows
  are not complete (the helper could not open a folder, its list was cut at 1,000 rows, or the plist is new). A
  root row whose label differs from the person's row of the same plist is not shown, and a line says so (unless the
  person's row could not read the plist: then the root row wins). The helper's rows get ids `rt1`, `rt2`, ... and
  `"by":"administrator"` (the person's own rows are already named `r1`, `r2`, ..., so the root ids use `rt`). A
  row has `signature`, `signed_by`, `actions` (what it offers: disable, enable, remove) and `no_action`.
- **Agents (ruling 19).** An agent of `/Library/LaunchAgents` is one row: the facts and Remove of the root
  row, the state and the switch of the person's row (matched by plist path and label). `change` and `locks` are
  the person's (the switch is theirs). `locks` is the union of both rows' locks and `why_not` the person's, else
  the root's (every lock of the root row binds the person's switch). `actions` holds the switch (`disable` if on,
  `enable` if off) only when neither row is locked, neither says `no_action`, both plists were read and the
  person may change it, and `remove` only when the root row offers it and the merged row has no lock. A change
  that the row did not offer is refused by serve (`startup_done` `refused`, reason the lock word or
  `not-offered`) before it reaches either engine, whatever the window sends.
- **Failure.** When the helper fails, the person's own rows stay and `notes.root_reason` holds the code
  (`busy`, `no-answer`, `bad-reply`, ...) with a sentence in `notes.lines`.
- **Words.** The decoder allows only: kind `agent` or `daemon`, the plist directly in the folder of its kind by a
  clean path, the scope, state, match, program state, signature, change, lock and action words of the root engine,
  and for `startup_done` the states `done`, `refused`, `failed`, `would`. Two rows with one plist refuse the whole
  reply.
- **Grants (design 5.4).** Each row of the person's and of the helper's (not the Overview's startup rows, which get
  none in this version) may have `grants` `[{"from":"program|app","name":"Full
  Disk Access","state":"allowed"}]` and `grants_state`: `ok`, or `unknown` with `grants_reason` when a privacy
  source could not be read or is missing from the snapshot (`not-read`). Exact equality only. For an interpreter
  job (`/bin/bash`, `/usr/bin/python3`, ...) the `program` grants are those of its script, never of the
  interpreter; a row with an interpreter and no known script gets no program grants. Root rows carry no script
  yet (the helper's row has none), so a root interpreter job shows only its app's grants. Shown, never changed.
- **Change.** `startup_change` of an `rt` row: a `disable` or `enable` of a joined agent goes to the person's
  engine as today; everything else goes to the helper as `root_call` op `startup_change` with `snapshot`, `row`,
  `action`, `dry_run` and, for a real change, `confirm` `<snapshot>/<row>` of the helper's own ids. Time limit 2
  minutes (the read too). `startup_done` gets `by`, `running`, `steps` (a dry run's go in `would`), `moved`,
  `records` (ids for `root_restore`), `restore`, `stopped` and `refresh`. A reply for another snapshot, row,
  `dry_run` or action is the same as a reply that cannot be read: `startup_done` `failed`, reason `bad-reply`,
  `refresh: true` for a real change that was sent (the helper may have acted), and the error `bad-reply` for a dry
  run.
- **Used rows.** A real change that was sent uses the row up, refused or not: the next change of it is answered
  at once as `startup_done` `refused`, reason `changed`, with `refresh: true`. So is every real reply
  (`refresh: true`): take a new list. One real change of a row at a time: a second one while the first goes on is
  `refused`, reason `busy`. A refusal of the helper before it looked (busy, unknown-snapshot, ...) is
  an error and does not use the row. A real change that was sent and did not end well is `startup_done` `failed`
  with the code as the reason and `refresh: true`.
- **Launch Services (ruling 18).** A Remove, dry or real, of a root row with `gone_app` asks the person's own
  Launch Services first. If it knows the id the answer is `startup_done` `refused`, reason `app-known`; if it
  cannot tell (or the engine cannot ask), reason `app-unsure`. Nothing goes to the helper.
- **Cancel.** A `startup` that the person cancels while serve waits for the helper answers the error `cancelled`
  at once; the helper's late reply meets a finished call and is dropped (`unknown-call`).

## 4c. The root uninstall (capability `uninstall-root`)

Part 8 design 6.2, 6.3, 6.10 and 6.11. The root scan of the applications module goes through the same call as
every other root scan (a plain scan and the Overview both ask for it when the helper is ready).

**What serve needs from the helper's `item` event.** On items of the applications module: `app` (the bundle id,
for a leftover the id its name carries), `app_name`, `app_path` (the logical path of the bundle), `part` (`bundle`,
`system`, ...), `match`, on a bundle `stops` (labels of system jobs), `signature` and `signed_by`, and the
identity of the item as the scan saw it: `dev`, `ino` and `birth` (RFC 3339 with nanoseconds). The helper sends them.
The decoder takes them as optional fields and checks them: `part` and `match` are words, each stop passes the
label rule (at most 50, none twice), `app_path` is absolute and clean, and an item of another module may not carry
them. The helper's `plan_ready` carries `apps`, one entry per accepted bundle (`app`, `item`, `path`, `dev`, `ino`,
`birth`, `stops`); serve decodes it strictly and compares it with its link at plan time.

**The person's groups.** The root engine reads the person's full group list (`root.Person.Groups`) for the
applications scan, because an administrator is in the admin group only as a supplementary group. When the list
cannot be read the engine leaves the applications module out of that scan: no app is offered to the root route.
The helper then sends no group of that module; serve sees it, shows every row as the person's engine made it, and adds
one note `app-groups`.

**Linking (6.2).** Root items of the module are not shown as they come. While the root scan covers the applications
module, every bundle row of the person's own list waits until the end of the scan, so that it is sent once with its
final facts. Serve joins each root bundle to the row of the same app by the bundle's path and identity (device,
inode, creation time):
- Same path and identity, bundle offered: the root bundle takes the id of the person's bundle row (the window never
  sees a second row for it), and the row says what happens. It loses `needs-admin`, `via_finder` and
  `can_delete_permanently` and gains `administrator`: `{"files":2,"bytes":12288,"bundle_bytes":1100000,
  "stops":["us.zoom.ZoomDaemon"],"signature":"developer-id","signed_by":"...","text":"The app and 2 files are removed
  as administrator."}`. The window chooses the app by its own row id, as for any app.
- Same path and identity, bundle blocked by the root scan (`macos`, `system-extension`, `startup-locked`,
  `unreadable`, `owner-unexpected`, `not-allowed`): the row gets that `blocked` and its `blocked_by` sentence, also when
  the person's engine did not block it. Choosing it is refused in the plan with the root reason (`by: "administrator"`);
  the person's route does not take it.
- Other identity, or no row at that path: nothing of the root part of that app is shown, and one note says why
  (`app-identity` with the path, `no-app-row`, `no-app-link` for files left without their app).
- A row that is not linked goes out as the person's engine made it, at the end of the scan. An app goes to root only
  when the root scan offered its bundle; a person-owned app with no root part stays entirely the person's.
- If the root scan fails or times out, every held row goes out unchanged.
- The root parts (`part` other than `bundle`) of a linked app are shown as items `by: "administrator"` with the
  person's `app_key` and the fields above. Root leftovers (`rule` `apps.leftover`) are shown as they are.
- Ruling 15: a root leftover whose id the person's own Launch Services knows (or cannot tell: the engine has no
  answer) is dropped; one note, reason `app-known` or `app-unsure`.

**Plan.** The parts come with the app: when the person chooses an app that goes to root, the root plan Q holds its
bundle and every root item tied to it by id (not the ones only its name finds), whether or not the window listed their
ids. Q is made first. An app goes to root only when Q accepted its bundle and every one of those parts. If Q refused
a part (blocked, ignored, protected), the app is refused for this plan with that part's reason and sentence
(partial removal is refused): it is not named to root, Q is made again without it, and each other file of it is
refused `bundle-refused`. The person's plan is made with `RootApps` (path, identity and stops taken from the root scan
session, never from the window) for the apps that go. If the person's plan refuses an app that Q holds, Q is made again
without it. The helper's `apps` entry of each accepted bundle (id, path, identity, stops) is compared with serve's link;
a difference refuses the plan with `root-plan-mismatch` and nothing is stored. The person's ignore lists are applied
before anything goes to the helper.

```json
{"accepted":[{"action":"trash","item":"p1"},{"action":"trash","by":"administrator","item":"b1","restore":{...}},{"action":"trash","by":"administrator","item":"r2","restore":{...}}],"administrator":{"apps":[{"app_key":"k1","bundle":"by administrator","bundle_id":"us.zoom.xos","item":"b1","name":"zoom.us","parts":["r2","r3"]}],"bytes":1112288,"dry":[...],"items":3,"stops":[{"app_key":"k1","labels":["us.zoom.ZoomDaemon"],"name":"zoom.us"}]},"expires_in_seconds":600,"person":{"bytes":4096,"items":1},"plan":"P1","rejected":[],"type":"plan_ready"}
```

The bundle is in `accepted` under the id of its row with `by: "administrator"` and its `restore` facts (the person's
plan holds no entry for it). `quits[]` of the person's plan gains `root_stops` (labels) and `root_stopped` (the names
of the running programs that are such jobs): they do not refuse the app (6.5). The engine reads each job's pid and
program from launchd (`startup.SystemJobs`); a program launchd does not print stays empty, which the memory package
treats as unknown. The dry run of Q is in `administrator.dry` and in the one confirmation, as before. A permanent run
keeps every root item in the Trash. A combined plan that leaves the store (more than 64 are kept) is spent for good,
like a used one: its person's part can never run alone (`plan-used`).

**Run.** Order: the person's part (quit phase, home parts, settings step), then the root plan. Before anything runs,
serve checks as a second look that the person's plan and Q still agree with the link made at plan time: every app of
the person's plan has its bundle in Q (same path and identity), every bundle in Q belongs to such an app, and the
stops are the same. A difference refuses the whole run, spent, with the error `root-plan-mismatch` and the sentence of
the first difference. The root plan runs only when every app that goes to root had its own side done (ruling 29):
otherwise every root item is `skipped` with reason `app-incomplete` and the detail `executor.RootSkipDetail` makes.
Results of root items come as `result` events `by: "administrator"` under the window's ids (the bundle under its
row's id), with the reasons of the helper (`app-management`, `macos`, `stop-failed`, `still-loaded`,
`bundle-not-moved`, `owner-running` with its detail, ...) passed through. After the results, one `app_done` per app:
`uninstalled`, `would-uninstall` for a dry run, `not-uninstalled` with a `note` made by `executor.RootNote` (what this
run did to the app all the same), or `unknown` when the helper call of a real run ended without an answer: the note
is "Preen got no answer from the administrator helper. Part of <App> may have been moved: look in your Trash, then
scan again." A part that fails after the bundle moved leaves the app `uninstalled`; the result lines name what stayed.
`run_done` has `rescan: true` after a real run of a plan with apps: the window scans again.

```json
{"app_key":"k1","bundle_id":"us.zoom.xos","dry_run":false,"item":"b1","name":"zoom.us","request_id":"x1","state":"uninstalled","type":"app_done"}
```

**Overview (5.7).** The Overview's scan asks for the applications module's root items too. Its plan takes root
leftovers (not apps, which the Overview has no scope for). A broken startup row of an app that is gone is also a root
leftover: when the person chose the leftover and Q accepted it, the startup row is left out of the Overview's startup
part (`startup.rejected` reason `in-root-plan`), so one file is never named twice. A leftover that Q refuses leaves the
startup row as it was.

## 5. Tests

- Goldens in `core/serve/testdata/rootrelay` (`*.in.jsonl`, `*.out.jsonl`): the script is the app. Rewrite
  with `go test ./serve/ -update-relay`.
- `core/serve/rootrelay_test.go`: timers, cancel, records, expiry, fallback of `free`, strict decoding.
- `core/serve/rootoverview_test.go`: goldens of the Overview with a scripted helper (`ov-*` in `testdata/rootrelay`), on a fake Overview engine.
- `core/serve/rootrelay_e2e_test.go` (tag `preentest`, external package, with one Overview pass): the test is the app and hands
  each call to the real `helper.Handler` over the real root engine on a fake system root. Free is the one
  op where the engine is replaced (no real `purge`).
