# Root helper design

Date: 2026-11-15 (revised the same day for full root reach)
Status: design, nothing built
Builds on: [foundation](2026-11-11-foundation.md) sections 4 to 7, 9 and 12,
[part 4](2026-11-14-part4-applications.md) section 6, [part 5](2026-11-14-part5-root.md) sections 4
to 7, [part 6 memory](2026-11-14-part6-memory.md), [part 6 startup](2026-11-15-part6-startup.md),
[overview](2026-11-15-overview.md), [permanent delete](2026-11-15-permanent-delete.md),
[uninstall and permissions](2026-11-15-uninstall-and-permissions.md) section 5.1
Research: `docs/research/part5-root-helper.md` (local, not in git), and the sources in section 21
Replaces: part 5 section 6 steps 2 and 3. Step 2 (one password dialog per action) is dropped.
Changes: part 5's rule "a bundle is never moved by root" (section 6.5)

## 1. Goal

The owner's rule (project rules, 2026-11-15): Preen has full root reach. Once an administrator
approved the helper, Preen can scan and clean everything on the Mac that macOS lets root touch,
without a password each time. The helper is a root copy of the engine with the same checks, plans,
confirmations and records, never a channel that runs a command or a path a client hands it. The
window itself does not run as root. Later parts build on this helper to watch files and hold back
harmful ones (section 18).

So the helper is not a list of five actions. It is the engine, run by launchd as root, for the places
the person's engine cannot read or change:

- system caches and logs;
- apps owned by root, and what apps left under `/Library`;
- launch daemons and agents for all users: stop, switch off, switch on, remove when the app is gone;
- privileged helper tools of removed apps;
- the system's privacy database, read only.

The window stays a normal app. A graphical app as root is unsafe (every library, dialog and plug-in
would run with full rights) and Apple advises against it. Root does not get past macOS privacy
protection: the helper needs Full Disk Access too (section 8).

## 2. What exists

- `preen root <action>` under `sudo` (`core/root`, `core/cmd/preen/root.go`): five typed actions with
  dry runs, the gate, evidence rules, asked and outcome lines in root's log, and the hand-over of a
  moved item to the person by its handle.
- The person's engine, `preen serve`, child of the app: catalogue, scanner, plan, executor, records,
  sessions, the Overview's one plan with one button and one confirmation.
- Items under `/Library` are listed `needs-admin` and refused; the window shows the `sudo` line.
- `make app` signs ad hoc; the installed copy was signed by hand with the Developer ID identity,
  hardened runtime, not notarized.
- `check-sources.sh` allows one service management call, in one file.
- `core/root` links AppKit through `core/trash` (Finder recycle) and `core/memory` (quit).

## 3. Decisions

| Question | Decision | Why |
|---|---|---|
| How root is reached | `SMAppService.daemon`, plist in the bundle, approved once in Login Items | Apple's supported way since macOS 13; the blessed helper is deprecated |
| What runs as root | `preen-helper`: the engine's catalogue, scanner, plan, executor and records, built as a separate Go program without the protocol server, the command line or AppKit | One copy of every rule; launchd starts the exact signed program |
| Transport | XPC Mach service in the privileged bootstrap, C API on both sides | The system checks the peer's signature on every message |
| Who talks to the helper | The app's main executable only | The engine and command line can be run by anyone with any arguments |
| Who leads a session | The person's engine. It owns the session the window sees and the one plan; root's part is a linked session of the root engine (section 5) | One plan, one confirmation, one report for the person |
| Who decides what root may touch | The catalogue (entries marked `scope: root`) and, separately, a root allow-list in code. Both must allow a path | A bug in one list alone cannot reach a new place |
| Removal as root | Always a move into the person's Trash, given to the person. Never a delete. Preen's own Restore puts it back | Owner's rule: permanent delete never as root |
| Who it serves | User id 501 or more, in the `admin` group | The same people `sudo` serves |
| Other users' data | Not cleaned, not listed by name. A note gives the total per account (section 9.3) | Section 9.3 |
| When it runs | On demand; exits 10 seconds after the last connection | Nothing runs as root while nobody needs it |
| Where the app must live | `/Applications/Preen.app` | Apple's advice for daemons; a fixed place makes "moved" easy to tell |
| How long a press waits for the helper | Install Helper, Reinstall Helper and the update ask `hello` for up to 20 seconds; a plain read gives up after two silences | launchd starts a new job a moment after the registration; one press must be enough (W2) |

## 4. The program that runs as root

| Option | Verdict |
|---|---|
| A. Go `preen-helper`: the engine packages without `serve`, `cmd/preen` and AppKit, plus a small C file for the XPC listener (chosen) | One copy of the rules; launchd starts the signed binary it recorded; own identifier; the build can prove what it links |
| B. A Swift daemon that starts `preen` as root per request | Root would start a file in a folder the person can write; a signature check before the start leaves a gap |
| C. Go on a Unix socket with a hand-made check of the peer | Apple's engineer warns hand-made checks are open to time-of-check problems |
| D. `preen` itself in a daemon mode | Carries the command line and AppKit into root; same identifier as a tool anyone can run |

The helper links `catalogue`, `scanner`, `plan`, `executor`, `records`, `paths`, `fsx`, `apps`,
`startup`, `launchd`, `memory` (figures and `purge` only), `procs`, `root` and a new `helper`
package. It does not link `serve`, `cmd/preen`, the Finder recycle bridge or the quit call. The C
file only receives a message, copies its bytes, calls one Go function and sends what Go returns.

## 5. Two engines, one session for the person

### 5.1 Who owns what

- Every catalogue entry has a scope: `person` (today's entries, paths under `~`) or `root` (new,
  paths under the root allow-list, section 6.2). The load checks refuse an entry that mixes them.
- The person's engine scans only `person` entries; the root engine only `root` entries. A path
  belongs to exactly one rule (foundation section 5), and since `person` paths are inside the home
  and `root` paths are outside every home (section 6.2), a path also belongs to exactly one engine.
- Startup rows: the person's engine keeps the person's agents and app services; the root engine owns
  the rows of `/Library/LaunchDaemons` and `/Library/LaunchAgents`.

### 5.2 Scan

1. The window sends `scan` to the person's engine, as today. The session id `S` is the person's.
2. If the helper is `ready` and a scanned module has `root` entries, the person's engine sends
   event `root_call` with op `scan` and the module ids only. The app relays it.
3. The root engine starts its own session `R`, scans, and streams its items. The app passes each
   message back to the person's engine (`root_event`).
4. The person's engine adds root items to `S` under ids it makes (`r1`, `r2`, ...), keeps the map
   from its id to `R`'s item id, and sends them to the window as normal `item` events with
   `by: "administrator"`. Groups and totals add up across both.
5. `scan_done` of `S` waits for `R`'s end, or for its failure, which becomes a note ("the system
   places could not be scanned: <reason>") and leaves the person's part usable.
6. Without a ready helper, `root` groups show the state `needs-helper` with the way to set it up,
   the way `no-access` shows the way to grant access. Nothing is hidden.
7. A cancel of `S` is relayed as a cancel of `R`.

### 5.3 Plan and confirmation

1. The window sends one `plan` with ids of `S` and the yeses, as today.
2. The person's engine splits them. Its own items make its plan `P`. For the root ids it sends
   `root_call` op `plan` with `R`, the mapped item ids and their yeses.
3. The root engine makes its plan `Q` from `R` with every check of the plan, then runs a dry run of
   `Q` at once: every check of the executor, nothing changed. It returns `Q`'s id, its accepted and
   refused items, the dry run's lines, its totals, and its expiry.
4. The person's engine returns one `plan_ready` for `P` that holds `Q`: one plan id for the window,
   accepted and refused items of both, totals of both, and the root dry run's lines.
5. The window's one confirmation names the administrator items apart ("As administrator: <n> items,
   <size>. They go to your Trash; Preen can restore them"), with the dry run's lines under a
   disclosure, and every count and question the modules already ask (`never-auto` yeses, Trash
   emptying, uninstalls). One button.

### 5.4 Run

- `execute P` runs in this order: the person's items that are not app bundles; the person's app
  bundles; then `Q`. Within `Q`: root-owned bundles, then launch daemons stopped, then system files,
  caches and logs. This keeps part 4's "parts before the bundle" and part 5's "files under `/Library`
  only once the app is gone" true across both engines: the root engine looks up the app fresh when
  `Q` runs, after the bundle moved.
- The person's engine writes the asked line for `P`, and an asked line for `Q` before it sends
  `root_call` op `execute` with `Q` and `dry_run`.
- The root engine streams one `result` per item, then `run_done`. The person's engine maps the ids
  back and sends them to the window as normal `result` events with `by: "administrator"`.
- One `run_done` for the window, with totals of both, the free space before (measured before the
  first item) and after (after the last), and an `error` when either part failed.

### 5.5 Expiry, run once and re-checks across the two

- `Q` follows every rule a plan has: made only from a finished `R`, within 15 minutes of `R`'s end,
  runs once, one run at a time in the root engine. The root engine enforces this itself; it trusts
  no clock or flag of the person's engine.
- `P` expires at the earlier of its own expiry and `Q`'s. A `P` that has expired is refused whole.
- `P` runs once. If `Q` is refused at `execute` (expired, used, unknown, helper gone), its items end
  as `skipped` with that reason, and the person's part still reports what it did.
- Every item is re-checked right before it is acted on by the engine that scanned it: identity
  (device, inode, type, creation time), the ignore lists, owners running, protected paths. Root's
  items are also checked against the dry run of `Q`: an item whose checks now say something other
  than the dry run said is `skipped`, `changed`.

### 5.6 Records

- The root engine writes its own asked and outcome lines in root's log, one pair per item, as the
  person's executor does. It never writes in the person's home.
- The person's engine writes, in the person's log, the asked line of `Q`, then one line per root item
  with `by: "administrator"` and the root log's line id, then the outcome of `Q`.
- `preen log` shows both kinds; the window's Done screen shows one list. The administrator's log
  keeps the full detail.

## 6. The root engine

### 6.1 The person, the log, the program

- The person is the peer's effective user id from the XPC connection (`xpc_connection_get_euid`),
  taken by the C file, never from a message. `SUDO_UID` is read only under `sudo`. The existing rules
  stay: user id 501 or more, home directly under `/Users`, owned by that user. New: the person is in
  the `admin` group.
- The home the root engine uses for the person's Trash comes from the user database, never from a
  request or `HOME`.
- Root's log is the one `sudo preen root` uses, in root's home as the user database names it.
- The program refuses to run unless launchd started it as root (parent pid 1, effective user 0). It
  sets umask 077 and starts with a fixed, empty environment.

### 6.2 The root allow-list

A list in Go code, apart from the catalogue. A root entry's path, and every item path the root
engine acts on, must sit inside one of these places. Each has its own depth and its own kinds.

| Place | What may be acted on | Read only |
|---|---|---|
| `/Library/Caches` | one entry directly inside | |
| `/Library/Logs`, `/Library/Logs/DiagnosticReports` | one entry directly inside | |
| `/private/var/log` | one file directly inside, not the folders of the system's logging (`asl`, `DiagnosticMessages`) | |
| `/Applications` | one app bundle directly inside, or one level down in a folder | |
| `/Library/LaunchDaemons`, `/Library/LaunchAgents` | one plist, by part 5's and startup's rules | |
| `/Library/PrivilegedHelperTools` | one entry, by part 5's rules | |
| `/Library/Application Support` | one entry named by an app's id, by part 5's rules | |
| `/Library/Application Support/com.apple.TCC/TCC.db` | | yes, through the privacy reader only |
| `/private/var/db/receipts` | | yes, to tie installed files to packages |

Nothing else, and no place inside any home. A path that is not inside the list is refused as
`not-allowed` by the plan and again by the executor, whatever the catalogue says.

### 6.3 Root protected list

Never touched, never offered, also if a catalogue entry or a bug names them:

- anything with the system's `restricted` flag (protected by System Integrity Protection), checked on
  the entry and on every folder above it; on the reference Mac `/System` and `/usr/bin` carry it;
- the sealed system volume and its firmlinked folders: `/System`, `/usr` (except `/usr/local`),
  `/bin`, `/sbin`, `/private/var/db` (except the read-only receipts), `/Library/Apple`;
- `/Library/Keychains`, `/Library/Security`, `/Library/Preferences`, `/Library/Managed Preferences`,
  `/private/etc`, `/private/var/vm`, `/private/var/protected`, `/private/var/folders`;
- `/Library/Extensions`, `/Library/SystemExtensions`, `/Library/Filesystems`, `/Library/StagedExtensions`;
- `/Users` and every home, `/Users/Shared`;
- every other volume, and the backing store of Time Machine.
- `/private` as a whole, except `/private/var/log` (the allow-list's log place) and
  `/private/var/db/receipts` (read only): this covers root's home `/private/var/root`, where root's log
  and the helper's floor file live, and everything else under `/private/var`.
- `/private/var/root` and `/var/root`: root's home, named on its own so a change to the row above cannot
  open it.
- `/etc`, `/var` and `/tmp`: the links macOS keeps to `/private`, whole, with no exception (so
  `/var/log/x` is refused; the allow-list names `/private/var/log` only).
- `/cores`, `/Network`, `/net`, `/home`: mount points and crash-dump folder that are not Preen's to touch.
- `/Applications/Preen.app`: Preen's own app.
- Every entry of `/Library/Application Support` whose name begins with `dev.koushamad.preen`: Preen's own
  folders (the app's bundle id). The helper's floor file and root's log are under `/var/root`, already
  protected above.

The list is engine data with a test, as the person's protected lists are; the test holds the whole list,
so a row added or removed in code fails until the design and the test say so.

A place of the allow-list is never made protected by a row inside it (`/Applications` holds
`/Applications/Preen.app`); the row protects its own entry.

On disk, the root checker also refuses, for an item it would act on: a file with a link count above 1
(a link made by another user in a shared folder such as `/Library/Caches` would otherwise get a system
file handed over), and an item or a folder between its place and it on another device than the place.

### 6.4 What the catalogue must say

- `scope: root` on every root entry; load checks refuse a root entry whose path is not inside the
  allow-list or touches the protected list, or that uses `~`.
- A root entry names the owners it expects (`root`, a system user, or `any`), and the scanner marks an
  entry with another owner `blocked: owner-unexpected`. `any` means root, the system accounts (user ids
  below 500) and the person the engine acts for, never another person's account (501 or more). The load
  takes every named owner from the user database and refuses one that is not there or is not a system
  account; the scan checks each item's owner against the same meaning.
- The person's engine never sees a root entry: the catalogue's `Entries`, `Module`, `Entry` and `Claim`
  return person entries only, `RootEntries` and `RootEntry` return the root ones, and the person's
  scanner refuses an absolute pattern.
- A root entry may not use `remove: delete`. Every root removal is `trash` (6.5).
- Risk: system caches are `safe` and system logs `safe`, as CleanMyMac lists them, but no root item
  is preselected in this version (open point 2). Root-owned app bundles, launch items, helper tools
  and support folders keep their part 4 and part 5 risks.

### 6.5 The Trash for root-owned items

The root engine never calls the Trash API (as root it would fill root's own Trash) and never deletes an
item. It renames the item into the person's `~/.Trash` on the same volume, gives it to the person so they
can look at it and empty the Trash without a password, and keeps a record from which Preen can make the
item again in its old place. Built in R3, package `core/root`; fixed after the review of R3
(`docs/research/review-r3.md`). Nothing of it has run as root yet: hand test T5.

**The checks before the move.** Every step goes through handles. The folders of the path are opened one
by one from the system root with no link followed, and the restricted flag, device, link count, owner and
kind are read from the open descriptors. The root lists are checked by path first (`CheckAct`); the link,
device and link-count rules are then checked again from the descriptors, and those answers count. The
owner of the item must be one the catalogue entry names. The person's Trash is opened from the home in the
user database with no link; it must be a folder of the person, on the item's device. Not the same volume:
the item fails (`other-volume`).

**What the survey refuses.** Before the move the engine walks the item and everything in it, by handles.
It refuses the whole item when anything in it:

- has a second name (a hard link), or lies on another device than the item;
- carries the restricted flag, or a flag that would stop a change of owner or mode halfway or make a read
  fetch the file from elsewhere: immutable or append-only (the person's or the system's), no-unlink,
  dataless (`flags`);
- belongs to another person's account, a user id of 500 or more that is not the person's (`other-person`);
- is setuid or setgid and is not the person's (`setid`): root's, and also a system account's, which would
  otherwise stay in a folder the person owns with its bits kept and could be restored with them;
- is nested deeper than 64 folders, or makes more than 1,000,000 entries.

**What the survey records.** For each entry: its path below the item, kind, size, owner, group, mode,
change, modification and access times, and which object it is (device, inode, creation time); for a link,
its target; for a file, the SHA-256 of its bytes, read from the file's own descriptor. The survey also asks
each file and folder, by descriptor, whether it has any extended attribute (only the size of the list of
names, never a name or a value), and keeps one yes or no for the item (`attributes` in the `pre` record).
Links have no descriptor and are not asked. The identities of
every entry are kept in memory for the hand-over, up to the survey's bound of 1,000,000 entries; the
record holds the first 100,000 entries.

**Restore available.** Restore is available for an item of at most 100,000 entries and 256 MB of file
data that holds only files, folders and links. A larger item, or one with a fifo, a socket or a device,
is moved and handed over all the same, and its record says it is not restorable and why. The person
learns this before the yes: the mover's dry run, made when the plan is made, answers whether Restore will
be available, with the entry count and the bytes (`MoveResult.Restorable`, `Entries`, `Bytes`, `Why`;
the executor's result carries them as `plan.RestoreFacts`, with `Attributes`). R4 keeps that answer with
the plan (`plan.Accepted.Restore`) and shows "Restore available: yes" or "no" with the reason in the
confirmation, and, when `Attributes` is set, that extended attributes are not put back.
The dry run does not hash; the real move does. When the plan said Restore would be available and the
survey of the real move says it is not, nothing moves (`changed`).

**The move, in order.**

1. The asked line in root's log, with the move's `id`.
2. Every check above, and the survey with the hashes.
3. The `pre` record.
4. The item's folder opened again from the system root, which must be the one held; the item opened
   again by its folder's handle, which must be the object checked.
5. The rename into the Trash: exclusive, no link followed (`renameatx_np` with `RENAME_EXCL` and
   `RENAME_NOFOLLOW_ANY`). A name that is taken in the Trash gets " 2", " 3" and so on.
6. Right after the rename, what the name in the Trash leads to (`fstatat` with no link followed) must be
   the object held open (`fstat`): device, inode and creation time. The rename goes by name, so a name
   swapped at that moment would put another object in the Trash. On a difference nothing is given, the
   move fails as `changed`. The log then gets a `moved` line (with the name the rename gave in the Trash
   and the reason `changed`) and the `failed` line, so that the name is not lost. The message says what is
   known and no more: something was put into the Trash under that name and it is not the checked item;
   nothing was given and the checked item was not handed over; where it is now is not known (it may be in
   its old place or wherever the swap put it, or, if the person swapped the name in their Trash after the
   rename, somewhere in their home), and it may still belong to someone other than the person. It never
   says the item is still in its place. Restore is not offered for it.
7. The `moved` line, with where the item now is (`trashed_to`). A run that dies after this still leaves
   where the item went.
8. The hand-over (below), with the `post` record.
9. The outcome line, `done` or `failed`. A failure after the rename leaves the item in the Trash and says
   so; nothing is removed to clean up.

**The hand-over.** The item is given to the person through the handle opened before the rename, never by
its name in the Trash. Children are opened from their folder's handle with no link followed and given
before their folder. An entry is given only when its descriptor shows an object the survey met (device,
inode and creation time in the survey's set), owned by root or the person, with one name, on the item's
device and without one of the flags above. Anything else stays as it was and is counted: a link, a fifo,
a socket, an entry put there after the survey, a hard link dropped in. Giving clears the setuid and setgid
bits and the access list (ACL, by descriptor), then changes the owner. When the system refuses one of
these on one entry (`EPERM`, for example a flag set after the survey), that entry is counted as left and
the hand-over goes on. The walk takes at most 1,000,000 entries and 64 folders; when it stops at that
bound the result says so, and the item is not restorable. Emptying the Trash of entries that stayed root's
may need an administrator; the result says how many.

**The records.** Two files in root's own log folder (the folder `restore/` must be 0700 and the engine's
own: a folder that others can reach is refused, since the `pre` file names the entries and hashes of
root's files), written once and never replaced:
`restore/<id>.pre.json` before the move (the survey's record and whether Restore is available) and
`restore/<id>.post.json` after the hand-over (each entry as it stood right after it was given, with mode,
change and modification times, and the name in the Trash). The log lines of a move are `asked`, `moved`
and the outcome, all with the same `id`; `preen log` shows the `moved` line with where the item is. A move
with a `moved` line and no outcome stopped during the hand-over: Restore refuses it (`unfinished`) and
says where the item is. Finishing such a hand-over is R4's (the `pre` record and the `moved` line hold what
it needs). A move that failed after the rename has no `post` record: Restore refuses it.

**Put back.** The Finder's Put Back does not know these items. Preen's Done screen and `preen log` offer
Restore for each: root action `restore` names the root log line's id, never a path. Restore is offered
until the person empties the Trash.

**Restore, in order.** Root never gives root's ownership back to an object the person owned: the person
can keep a descriptor open on a file of the item while it is theirs and write through it after any check,
and no call takes such a descriptor back. So Restore makes the item anew and the person's copy stays in
the Trash.

1. The engine is root and knows the person; the lock; the asked line.
2. The record: a `done` move of this person, restorable, not restored before.
3. The old place: it passes `CheckAct`; its folder, opened by handles from the system root, is the
   recorded one (device and inode); the name is free.
   The record is also checked for its name: `name` must be the last name of `place` and a plain name (not
   empty, not `.` or `..`, no `/`, no NUL), since it goes straight to `mkdirat`, `openat` and the rename. A
   record that fails this is `no-record`.
4. The item in the Trash, opened from the Trash's handle with no link, must be the object that was moved
   (device, inode, kind, creation time). From here everything in the Trash is read through descriptors
   opened from this one.
5. An early check against the `post` record: kind, size, mode, change and modification times, no second
   name, no entry added or removed. A difference refuses with a clear message. This only saves work; it is
   not what Restore's safety rests on. A Finder `.DS_Store` written inside the item, or an attribute set
   when a file is previewed, makes it refuse.
6. The free space: the copy needs the item's bytes, 4 KB per entry and 32 MB more on the old place's
   volume (`no-space`).
7. The staging folder (below), and a new folder in it for this attempt.
8. The copy, entry by entry, against the `pre` record: each folder is made new (`mkdirat`, 0700) and its
   listing in the Trash must be exactly the recorded names; each file is a new object root creates
   (`openat` with `O_CREAT|O_EXCL|O_NOFOLLOW|O_WRONLY`, 0600), filled with the bytes read from the file's
   descriptor in the Trash, which are hashed as they are copied and must match the recorded SHA-256 and end
   at the recorded size; each link is made new from the recorded target, which the link in the Trash must
   still have. Any difference (an entry missing or added, another kind, other bytes, another target)
   refuses the whole item. Each new file and folder is then given its recorded owner, mode and times by its
   descriptor (folders after their entries); each new link its recorded owner.
9. The old place once more, as in step 3, and its folder must be the one held.
10. The rename of the copy from the staging folder into the old place (`renameatx_np` with `RENAME_EXCL`
    and `RENAME_NOFOLLOW_ANY`, from the staging folder's handle to the old folder's handle). A name taken
    at that moment ends as `place-taken` and nothing is put there.
11. The name in the old place must lead to the copy made. The attempt's empty folder is cleared; the
    outcome line. The result says the item was made again from its record, that the contents of every file
    were checked byte for byte, that extended attributes are not put back (and whether the item had any),
    and that what is in the Trash is the person's to remove. The dry run's step says the same.

There is no "move back" step: nothing of the Trash ever leaves it, and nothing the person can reach is
ever put in a root place.

**The staging folder.** `/Library/Application Support/dev.koushamad.preen/restoring`, on the Data volume
like the places of the allow-list, and kept from any clean by the root protected list (Preen's own
folders). It is opened, and made when missing, by handles from the system root with no link followed;
each folder on the way must be owned by root and closed to others (`/Library/Application Support` not
writable by group or others; `dev.koushamad.preen` and `restoring` 0700), on the old place's volume. A
mode of 0700 does not keep out an account that an access list names, so each level is also read for its
extended access list, by descriptor (`acl_get_fd_np`, in the one small file that calls into C), and one
with any entry is refused; so is one with a file flag. A link, another owner, an open mode, an access list
or a flag on the way refuses (`staging`). Each attempt makes its own folder in
it, `<id>.<random>`, 0700.

When an attempt fails before its rename, it clears what it made: `clearStaging`, the one function of the
package that unlinks, walks the attempt's own folder by handles with no link followed and unlinks a name
only when the object behind it is one this attempt created (device and inode, against the set it kept).
Anything else is left and named in the result. Clearing was chosen over leaving the copy: a person can
make a Restore fail on purpose (by changing a file of the item at the right moment), and each failure
would otherwise leave up to 256 MB in a root-only folder that the person cannot remove. A crash leaves the
attempt's folder as it stands; it does not stop a later Restore, and an administrator can remove it.

**What Restore cannot protect against.**

- Restore puts back the bytes, owners, modes and times the survey recorded before the move, and only those:
  not access lists, extended attributes, file flags or creation times. Lost extended attributes include
  resource forks and signatures kept in attributes. The survey says whether the item had any, the
  confirmation says so before the yes, and the Restore result says it again. Times are set to the microsecond.
  For an app bundle (later steps) this means its code signature must be checked again before it counts.
- What it puts back is what the item held at the survey. If someone could write a file of the item before
  the move (an entry of the person's, allowed by `any`, or a folder in the item that others can write),
  Restore puts back what was written then. The item is as trusted as it was in its place, never more.
- A file changed between the survey and the rename makes the item unrestorable (the hash no longer
  matches); Restore refuses rather than put back other bytes.
- A restored folder whose recorded mode lets others write is as open as it was.
- Anyone who may create names in the old folder (a world-writable place such as `/Library/Caches`) can
  take the name first; Restore then refuses with `place-taken`. A person can also make a Restore fail by
  changing the item in the Trash. Both only deny the Restore.
- Restore needs room for a full copy.

**One root run at a time.** A lock file in root's log folder, taken with the system's file lock, given up
when the process ends however it ends. A dead run leaves no lock; a live one cannot be broken, because
nothing removes the file, steals the lock or trusts the process id the file names. Inside one process
(the daemon will be one) the lock is per request: a run's moves carry the run's context from `Begin`;
any other request, a Restore included, is busy while a run or another request holds the lock, and two
requests never act at once.

**No delete as root.** A root executor has no `delete`: the planner built for the root engine accepts only
a move to the Trash, and the executor built with the root mover refuses every other action, whatever the
plan says. The one unlink of the package is `clearStaging`, on the attempt's own staging folder; a
source check holds it there. And the person's executor never runs as root: `executor.New` refuses the
person's Trash mover and the Finder recycler when the effective user is root, and `preen clean` as root
refuses at once and points to `sudo preen root`.

- App bundles owned by root move this way when the helper is `ready`. This changes part 5's rule "a
  bundle is never moved by root". What stays: every check of part 4 section 6; an app with a system
  extension is still refused (the Finder's prompt for extensions is not shown on this path); never
  deleted. Without the helper, the Finder route of part 5 section 3 stays. Whether the helper also
  needs App Management for this is hand test T9.

### 6.6 What root never does

- Delete permanently. A permanent run (`--delete-permanently`) never reaches the root engine; root
  items in it go to the Trash, as the permanent delete design's list says for system files.
- Start any program except `launchctl` (fixed forms), `purge`, and `tccutil reset <service> <id>`
  (only as a step of an uninstall, with a service from the fixed list of the uninstall design and an
  id that passes `CheckID`; open point 6). Each by absolute path, fixed environment, no shell, a
  timeout.
- Touch a path from a request. Requests carry session, plan, snapshot and item ids only.

## 7. Lifecycle

### 7.1 States the app shows

| State | How the app knows | What the person sees |
|---|---|---|
| `unsigned` | The app's own signature has no team (ad hoc build) | Helper cannot be used; the `sudo` line stays |
| `wrong-place` | The app does not run from `/Applications/Preen.app`, or runs translocated | "Move Preen to Applications" |
| `not-installed` | `status` is `notRegistered` or `notFound` | Install button |
| `needs-approval` | `status` is `requiresApproval` | Steps and a button to Login Items |
| `starting` | `status` is `enabled`, no answer yet | A spinner, at most 10 seconds |
| `ready` | `enabled`, and `hello` answered with the same build | Root groups are scanned; root items can be cleaned |
| `updating` | `enabled`, `hello` answered with another build or another bundle path | Re-registered by itself (7.3) |
| `older-than-before` | The helper refuses: this build is older than one that ran before | "Install the newer Preen" |
| `no-answer` | `enabled`, but no answer in 10 seconds, twice | Remove and install again |

Every state but `ready` keeps root groups listed as `needs-helper` and the `sudo` line where one
exists.

### 7.2 Install

1. The person presses Install Helper in Settings, or Set Up on a `needs-helper` group, which opens
   Settings. Never at first launch, never by itself.
2. The app checks `wrong-place` and `unsigned` first.
3. `SMAppService.daemon(plistName: "dev.koushamad.preen.helper.plist").register()`. The first call
   fails with "needs approval" and macOS shows its Background Items notification. The app shows the
   `needs-approval` steps and opens Login Items when the person presses the button.
4. The person switches Preen on and gives an administrator password to macOS. Preen never sees it.
5. When the app comes to the front it reads `status` again, then sends `hello`.

### 7.3 Update and version match

- Each build has a build number: the commit count, padded to 8 digits. It is `CFBundleVersion` of the
  app and of the helper's embedded Info.plist.
- At every connect the app sends `hello`; the helper answers with its build, protocol version and the
  path of the bundle it runs from. Same build and path: `ready`. Otherwise the app calls `unregister`
  with its completion handler, waits, then `register` on the main queue (Apple's header: re-register
  after the executable changes, unregister first). Approval is kept. Still different: `no-answer`.

### 7.4 Downgrade floor

- The helper keeps the highest build it has run in a root-only file,
  `/var/root/Library/Application Support/preen/helper-floor` (0600, opened by handle, no link), and
  only raises it.
- A helper below the floor refuses everything but `hello` (`older-than-before`). The floor is also a
  clause of the requirement on the app (section 13).
- Going back on purpose is an administrator's act: `sudo preen root forget-helper-floor`, which the
  helper itself refuses.

### 7.5 Remove

- Settings, Remove Helper, with a confirmation: "Remove Preen's helper? System caches, system logs
  and the files apps left in the system Library will no longer be scanned or cleaned until you
  install it again." It calls `unregister`; a running helper is killed.
- Root's log and the floor file stay: an administrator's record of a few kilobytes.

### 7.6 The app is moved or deleted

- Moved out of `/Applications`: `wrong-place`; the app does not connect, says "Move Preen back to
  Applications" and offers Remove Helper. `BundleProgram` follows a moved bundle (Apple's header), so
  the helper itself could still start; Preen does not rely on a place it did not check.
- Two copies: only the one in `/Applications` registers.
- Deleted: the program is gone, so launchd cannot start the helper; the Login Items record stays
  until the person switches it off (known gap 3).

## 8. Privacy protection (TCC)

| Who | Needs | For |
|---|---|---|
| Preen.app | Full Disk Access | as today; covers its engine child |
| preen-helper | Full Disk Access, unless the app's grant covers it | moving into the person's `~/.Trash`; reading the privacy database; the `/Library/Caches` entries that answer "Operation not permitted" |
| preen-helper | App Management, perhaps | moving a root-owned app bundle (T9 decides) |
| Neither | anything for `purge`, `launchctl`, `/Library/LaunchDaemons`, `/Library/PrivilegedHelperTools`, `/Library/Logs`, `/private/var/log` | |

Apple's engineer says a daemon installed by `SMAppService` has the app as its responsible code, and
in a later thread that this tracing is "rather limited". So Preen measures:

- `hello` carries `access`: whether the helper could open the person's `~/.Trash` and
  `/Library/Application Support/com.apple.TCC` as folders. It reads nothing inside them.
- Settings shows "Preen: Full Disk Access on/off" and "Helper: Full Disk Access on/off/unknown".
- When the app has it and the helper does not: "macOS did not pass Preen's access on to its helper.
  Open Full Disk Access, press +, press Command-Shift-G, paste the path below, and choose
  preen-helper." The path `/Applications/Preen.app/Contents/MacOS/preen-helper` has Copy; Open uses the
  app's one Full Disk Access link. After a grant the app sends `exit` so the helper restarts with it.
- Without access the root engine refuses moves into the Trash before anything moves (`no-access`),
  and its scan reports the entries it could not open.

## 9. What the root reach covers

### 9.1 Modules and places

| Module | Root's part | Removal |
|---|---|---|
| Cleanup | groups "System caches" (`/Library/Caches`), "System logs" (`/Library/Logs`, `/private/var/log`), "System crash reports" (`/Library/Logs/DiagnosticReports`) | to the person's Trash, Restore offered |
| Applications | root-owned bundles in `/Applications`; files under the four folders of part 5; full sizes for them | bundles and files to the person's Trash |
| Startup | rows of `/Library/LaunchDaemons` and `/Library/LaunchAgents` with their running state | stop, switch off, switch on; remove when the app is gone (part 5 and startup 5.5 rules) |
| Memory | processes of root and system users, without Quit; Free up (`purge`) | none |
| Uninstall and permissions | reading the system privacy database; resetting an app's system permissions with `tccutil` if the uninstall design's H3 shows it needs root | none removed |

Each module's own design keeps its risks, owners and refusals; root changes who can reach the place,
not the rule.

### 9.2 Reading the privacy database

Read only, as the uninstall design section 5.1 says: opened through its folder's handle with no link,
size capped, read with SQLite in read-only, immutable mode, the schema version checked against a
tested list, never written. Only rows for the apps the person's scan asked about leave the helper.

### 9.3 Other users' data: the default

Proposed default: not cleaned, and not listed item by item. The scan adds one note per other account:
"<account> has <size> in its Trash and caches. It can be cleaned when that person runs Preen."

Why:

- Emptying another account's Trash is a permanent delete, which root never does.
- Moving another person's caches into the administrator's Trash would put their files in someone
  else's hands, and their names can say private things.
- Each account holder can run Preen and clean their own caches without root.
- CleanMyMac's documentation does not say it cleans other accounts' files; its "deleted users" item
  is for accounts already removed, which is out of scope here.

If the owner wants more later: an opt-in in Settings, per account, that offers that account's caches
as `review` items moved into that account's own Trash and given to that account, never preselected.
Not in this version (open point 3).

## 10. Protocol between the app and the helper

One XPC dictionary per message, key `json` with UTF-8 bytes. Requests expect one reply; a long
request also sends events on the connection before its reply. JSON is strict: unknown fields,
missing fields, wrong types, a string over 1,024 bytes, a NUL byte, more than 2,000 ids, or a
message over 64 KiB is `bad-request`, and nothing runs.

| `op` | Fields | Reply and events |
|---|---|---|
| `hello` | none | `protocol`, `build`, `bundle`, `floor`, `person` (`uid`, `admin`), `access` |
| `scan` | `modules` (ids from the catalogue) | events `item`, `group`, `progress`; reply `scan_done` with session `R` |
| `cancel` | `session` or `run` | `ok` |
| `plan` | `session`, `items`, `confirmed` (per id) | `plan_ready` with `Q`, accepted, refused, the dry run's lines, totals, `expires` |
| `execute` | `plan`, `dry_run` (required) | events `result`; reply `run_done` |
| `startup` | none | the root snapshot's rows |
| `startup_change` | `snapshot`, `row`, `action`, `dry_run` | the result |
| `restore` | `record` (a root log line id) | the result |
| `free` | none | before and after, as `free_done` |
| `read` | `read`: `processes`, `daemon-states`, `privacy-system` (with `apps`: bundle ids that pass `CheckID`) | the rows |
| `exit` | none | `ok`; the helper exits after it |

Error codes: `bad-request`, `busy`, `not-admin`, `no-person`, `older-than-before`, `no-access`,
`unsigned`, `unknown-session`, `unknown-plan`, `plan-expired`, `plan-used`, `too-large`.

- No request carries a path, a command, an argument list, a user id, a pid, a home, a log place or an
  environment. Ids are opaque, made by the root engine, valid only in the session or snapshot that
  made them, and only for the person whose connection made it.
- One scan or run at a time across all connections; a second gets `busy`. Reads wait.
- A run is not stopped when the connection drops: the current item finishes, and the rest stop as for
  a closed stdin today (foundation section 6). A scan is cancelled.
- The app waits up to 10 minutes for a run's reply and 2 minutes for a scan's silence.
- The `sudo preen root` actions stay for the command line under `sudo`; the helper does not accept
  them. The command line also gets `sudo preen root scan` and `sudo preen root clean`, the same engine
  as the helper with the same selectors as `preen clean`, dry run unless `--apply`.

### 10.1 Engine protocol (additive, `preen serve`)

| Message | Direction | Fields |
|---|---|---|
| request `helper_state` | app to engine | `state` (`ready` or `none`), `build` |
| event `root_call` | engine to app | `call`, `op` and the op's fields as in section 10 |
| request `root_event` | app to engine | `call`, one event from the helper |
| request `root_reply` | app to engine | `call`, the helper's reply or `error` (`no-helper`, `no-answer`, a helper code) |

`hello` lists the capability `root-helper`. Free up, startup changes on root rows, restores and the
privacy reads go the same way.

## 11. Confirmations and the size of a root plan

- Root items are confirmed in the same confirmation as the rest of the plan (5.3), with the root
  dry run's lines. No second dialog: the person sees one plan.
- Every rule of the modules stays: `never-auto` yeses per item, uninstall's names, the Trash count.
- A root plan holds at most 300 items and at most 64 GB. Beyond either, the root engine refuses the
  plan (`too-large`) and the window says "Select fewer system items: one clean can move at most 300
  items or 64 GB as administrator." This bounds what one wrong rule can move in one click.
- The window confirms with the dry run in hand; it never sends `execute` for a `Q` whose dry run it
  did not show.
- Without developer mode a window clean is real after its confirmation, as the project rules say;
  the dry run inside the plan is not the Dry run switch.

Window texts:

| Place | Text |
|---|---|
| Settings, `not-installed` | "Some of the Mac's files belong to the system: its caches and logs, apps installed for all users, and what removed apps left behind. Preen can scan and clean them with a helper that runs as administrator. macOS asks you to allow it once, with an administrator password. After that Preen does not ask again. Every clean still shows you what it will do first, and everything it moves goes to your Trash." Button: Install Helper |
| Settings, `needs-approval` | "macOS is waiting for you to allow Preen's helper. In Login Items, under Allow in the Background, switch Preen on. macOS will ask for an administrator password." Button: Open Login Items Settings |
| Settings, `ready` | "The helper is on. It runs only while Preen needs it." Button: Remove Helper |
| Settings, `updating` | "Preen updated its helper to match this version." |
| Settings, `unsigned` | "This copy of Preen is not signed by its developer, so macOS will not run its helper." |
| Settings, `wrong-place` | "macOS starts the helper only for Preen in the Applications folder. Move Preen there and open it again." |
| Settings, `older-than-before` | "A newer Preen ran on this Mac before. The helper does not work with an older one. Install the newer version." |
| A `needs-helper` group | "These are system files. Preen needs its helper to scan them." Button: Set Up |
| Confirmation, root part | "As administrator: <n> items, <size>. They go to your Trash. Preen can restore them; the Finder's Put Back cannot." Disclosure: "What will happen" with the dry run's lines |
| Too large | "Select fewer system items: one clean can move at most 300 items or 64 GB as administrator." |
| Restore | "Put <name> back in <folder>?" Button: Restore |

## 12. Build and signing

### 12.1 Layout

```
Preen.app/Contents/
  MacOS/Preen                                   the app (SwiftPM)
  MacOS/preen-helper                            the root engine (Go)
  Helpers/preen                                 the person's engine and command line (Go)
  Library/LaunchDaemons/dev.koushamad.preen.helper.plist
  Info.plist
```

The plist (repo: `app/Bundle/dev.koushamad.preen.helper.plist`): `Label` and `MachServices`
`dev.koushamad.preen.helper`; `BundleProgram` `Contents/MacOS/preen-helper`;
`AssociatedBundleIdentifiers` `dev.koushamad.preen`; no `RunAtLoad`, no `KeepAlive`; `ProcessType`
`Interactive`.

### 12.2 Build

- SwiftPM builds only the app; `Package.swift` is unchanged.
- The Makefile builds `core/cmd/preen-helper` for arm64 and amd64, joins them with `lipo`, and embeds
  an Info.plist (`-sectcreate __TEXT __info_plist`) with `CFBundleIdentifier`
  `dev.koushamad.preen.helper` and `CFBundleVersion` the build number. The app's `CFBundleVersion` is
  the same number.

### 12.3 Signing

- `SIGN_ID`, default `-` (ad hoc). `make app SIGN_ID="$PREEN_SIGN_ID"` uses the Developer ID identity.
  The identity name and team id are never written in the repo or documents.
- Inner code first, each with its own identifier, hardened runtime and a timestamp:
  `dev.koushamad.preen.engine`, `dev.koushamad.preen.helper`, then the app `dev.koushamad.preen`. No
  `--deep` for signing. No entitlements.
- Notarization is part 8; Gatekeeper's bundle protection is weaker before it (threat 5).

### 12.4 Build checks (`check-bundle.sh`)

- Helper present, both architectures, its identifier and build number equal to the app's.
- Plist valid with exactly the keys of 12.1.
- `otool -L` of the helper: no AppKit, no SwiftUI. `go list -deps ./cmd/preen-helper`: no `serve`, no
  `cmd/preen`, no recycle bridge.
- Signed builds: hardened runtime on all three, same team, `codesign --verify --deep --strict`, and
  the requirement checks of 13.3.

### 12.5 Source check (`check-sources.sh`)

| File | Allowed | Nothing else of |
|---|---|---|
| `PreenKit/HelperService.swift` | `import ServiceManagement`; `SMAppService.daemon(plistName:)` with the one constant; `.register()`; `.unregister(completionHandler:)`; `.status` | `SMAppService` |
| `PreenKit/HelperClient.swift` | `import XPC`; `xpc_connection_create_mach_service` with the one constant name and `XPC_CONNECTION_MACH_SERVICE_PRIVILEGED`; `xpc_connection_set_peer_code_signing_requirement`; event handler, resume, cancel, send with reply; `xpc_dictionary_*`, `xpc_data_*`; `import Security` for `SecCodeCopySelf` and `SecCodeCopySigningInformation` | `xpc_`, `SecCode` |
| `PreenUI/LoginItemsSettings.swift` | the one call it has today | |
| `PreenKit/LoginLaunch.swift` | `SMAppService.mainApp` (menu bar design) | |

Banned everywhere: `NSXPCConnection`, `NSXPCListener`, `XPC_CONNECTION_MACH_SERVICE_LISTENER`,
`xpc_connection_create(`, `xpc_connection_create_from_endpoint`, `SMAppService.agent`,
`SMAppService.loginItem`, `AuthorizationCreate`, `AuthorizationExecuteWithPrivileges`, `kSMRight`.
Each rule gets a passing and a failing case in `check-sources-test.sh`.

## 13. Who may talk to whom

### 13.1 The helper checks the app

On every new peer connection, before it is resumed, the C file sets
`xpc_connection_set_peer_code_signing_requirement` to:

```
identifier "dev.koushamad.preen" and anchor apple generic
and certificate 1[field.1.2.840.113635.100.6.2.6]
and certificate leaf[field.1.2.840.113635.100.6.1.13]
and certificate leaf[subject.OU] = "<team>"
and info[CFBundleVersion] >= "<floor>"
```

`<team>` is read from the helper's own signature at start; a helper with no team exits. The two
certificate fields are those of Developer ID, so a development build of the same team is refused (the
shorter team identity call of macOS 14.4 accepts development certificates, per its header). Apple's
header: on a listener, messages from a peer that does not satisfy the requirement are dropped.

### 13.2 The app checks the helper

The app connects with `XPC_CONNECTION_MACH_SERVICE_PRIVILEGED` (only root can register in that
bootstrap) and sets the same kind of requirement with `identifier "dev.koushamad.preen.helper"`.
`hello` then checks the build.

### 13.3 Proven without installing

`codesign --verify -R="<requirement>"` against: the signed app (accepted), the signed engine
(refused), an ad hoc app (refused), a copy with a lower build number (refused). It changes nothing.

## 14. Risk and threats

### 14.1 What the wider reach costs

Before this revision, root could do five narrow things. Now root runs the scanner, the plan and the
executor over system places. The cost, plainly: a bug in a catalogue entry, in the scanner's
matching, or in the plan's checks no longer moves a file of the person's; it moves a file of the
system, as root, with nothing in macOS's file permissions to stop it. A wrong glob in a root entry
could offer the whole of `/Library/Caches/com.apple.*`, and a person who trusts the button would move
it.

### 14.2 The guards that answer it

| Guard | What it stops |
|---|---|
| Two lists must agree: the catalogue's `scope: root` and the root allow-list in code (6.2) | a wrong catalogue entry reaching a new place |
| The root protected list and the `restricted` flag, checked on the item and every folder above it (6.3) | anything of SIP, the sealed volume, keychains, homes |
| Owner expected per root entry (6.4) | a file of another kind in a known place |
| Depth fixed per place; links never followed; one volume | a wrong walk going deeper or elsewhere |
| A dry run of every root plan, shown in the one confirmation, and checked against at execute (5.3, 5.5) | a plan that does something other than what the person saw |
| At most 300 items and 64 GB per root plan (11) | one wrong rule moving a lot in one click |
| No root item preselected in this version (6.4) | a wrong rule acting without a tick |
| Never a delete as root; the person's Trash; Restore as a new copy, checked byte for byte against hashes taken before the move (6.5, 6.6) | a mistake that cannot be undone, and a Restore that puts back what the person changed |
| No request carries a path; ids only; everything re-derived by the root engine | a client choosing what root touches |
| A catalogue test per root entry with a tree that should match and one that should not, on the fake system root | the most likely bug |
| An independent review of every change to root entries, the allow-list or the protected list | the same, by a second reader |

### 14.3 Threats

| # | Threat | What stops it | What is left |
|---|---|---|---|
| 1 | A hostile process connects to the helper | The system drops messages from a peer that fails 13.1 | none known |
| 2 | A hostile process pretends to be the helper | Only root registers in the privileged bootstrap; 13.2 | none known |
| 3 | A hostile process runs the engine or command line with its own arguments | Their identifiers are not accepted | none |
| 4 | A hostile process, as the person, swaps the engine in the bundle, then the person opens Preen | The engine can only ask for ids of root's own sessions; root re-derives everything; nothing changes without the window's confirmation, which shows the root dry run, made by the root engine | An engine that lies to the window could show a false summary next to a true dry run; the root plan's caps bound it. Open point 4 |
| 5 | A hostile process, as the person, swaps `preen-helper` in the bundle | launchd and Background Task Management check the code they start; bundle protection | Not documented in detail; T6 must show it. Until it passes, the threat is open |
| 6 | The bundle is swapped for another team's app | Refused both ways | none |
| 7 | The bundle is swapped for an older signed Preen | The root-only floor; the floor clause in 13.1 | The first install has no floor yet |
| 8 | A standard user uses an admin's approval | `admin` group check | none |
| 9 | A stale helper after Preen is deleted | No program, so it cannot start | The Login Items record stays |
| 10 | A stale helper after Preen is moved | The app refuses the wrong place | `BundleProgram` follows the move |
| 11 | A session or plan id of one person used by another person | Ids are bound to the person of the connection that made them | none |
| 12 | Flooding | Size limits, one scan or run at a time, only the signed app | none |
| 13 | Accessibility clicks on the confirmation | Outside Preen's reach | The person granted that process Accessibility |
| 14 | The helper loads something unexpected | Hardened runtime, library validation, no AppKit, fixed environment | none known |
| 15 | `sudo preen root` and the helper at once | Each re-checks identity; root's executor takes a lock file in root's home | none |

## 15. Tests

Without root and without touching the real Mac:

- Catalogue: load checks for `scope`, the allow-list, the protected list, `remove: delete` refused on
  root entries, expected owners; a fixture tree that should match and one that should not for every
  root entry, on the fake system root.
- Allow-list and protected list: tables; the `restricted` flag behind a seam; links, other devices,
  deeper entries.
- Root executor: the rename mover, the hand-over, the owner and mode record, Restore (identity changed,
  place taken, folder changed), the lock, the caps, no delete reachable (a test walks every action
  code path with the engine marked root and asserts no unlink of an item).
- Two engines: a fake root engine in the person's engine tests; session mapping, `scan_done` waiting,
  root failure as a note, cancel relay, one `plan_ready`, expiry as the earlier of two, run once,
  `Q` refused at execute, run order (person parts, person bundles, `Q`), merged `run_done`, both logs.
- Helper handler: strict decoding (table and fuzz), every op, `busy`, `not-admin`, person binding of
  ids, the floor file, `exit`, idle exit with a fake clock.
- Requirement builder goldens; `otool -L` and `go list -deps` checks; `check-bundle.sh` on an ad hoc
  build; 13.3 on a signed build.
- App: `HelperState` from every combination; re-register order; the relay; the confirmation with a
  root part; `check-sources-test.sh`.
- The C listener and the real XPC path are built in every `make build` and replaced in tests by an
  in-process pipe.

## 16. Hand tests that need the owner

Run so far, on the reference Mac, build `f77b98a` (bundle version `00000166`), 2026-11-16:

- T1 passed: Install Helper in Settings, allowed in Login Items; `launchctl print system/dev.koushamad.preen.helper`
  shows the job running, submitted by `smd`, with the app as its parent bundle. Settings: "The helper is on."
- T2, the helper's side only: Settings shows "Helper: Full Disk Access on", Trash folder yes, privacy database folder
  yes. The app's grant covers the helper on this Mac; no separate grant was needed.
- T3 passed for the Junk Files scan: System caches 325 MB (5 items, 3 of them blocked live stores), System crash
  reports 48.9 MB (65 items), System logs 160 KB (7 items); nothing ticked. The same figures as `sudo preen root
  scan` gave. The Overview scan was not looked at yet.
- A newer build over the approved one: 0.1.0 (bundle version `00000170`) was installed over `f77b98a`
  (`00000166`) with the helper approved. Settings still says "The helper is on."; no new approval was asked for.
  This is the first half of T10; installing an older build after it was not tried.
- The installer package of 0.1.1 was run by the owner on the same Mac (over 0.1.0, helper approved): the app is
  0.1.1 (`00000173`), owned by root, running; the engine answers 0.1.1; the helper runs for it; the setup was
  shown once and closed (`setupDone`). This is the upgrade path. The path of a Mac that never had Preen (no
  Full Disk Access, no approved helper) has not been walked yet.
- Not run yet: T4 to T9, the second half of T10, T11 to T16. The first install of this build had no engine in the bundle (the build wrote the window's
  binary over it); found before the owner used it, fixed in `f77b98a`.

Each changes something on the reference Mac and needs Kousha's yes, every time. Until run, a feature
is "built, not run".

| # | Test | Pass |
|---|---|---|
| T1 | Install the signed build in `/Applications`, Install Helper, allow in Login Items | `ready`; `sudo launchctl print system/dev.koushamad.preen.helper` shows it; the notification's words noted |
| T2 | Settings' access lines against System Settings | they agree |
| T6 | Swap `preen-helper` in an installed copy for an ad hoc program that only creates `/tmp/preen-swap-ran` | launchd refuses or `no-answer`; the file never appears. Run before T3 to T5, T7 to T9 |
| T7 | A rogue ad hoc client sends `hello` | no reply; nothing in root's log |
| T3 | Overview scan with the helper | system groups listed with sizes; nothing changed |
| T4 | Free up through the helper | before and after; both logs |
| T5 | A real clean of one system cache entry the owner picks, then Restore | in his Trash, owned by him; Restore puts it back with root as owner; all log lines |
| T8 | A planted leftover agent plist in `/Library/LaunchAgents` (owner plants it with `sudo`; it names a missing program; not loaded), removed through the window | in his Trash; four log lines |
| T9 | Uninstall a throwaway root-owned app the owner installs for the test | moved to his Trash, or refused with App Management named; Restore works |
| T10 | Update to N+1, then install N-1 | `updating` then `ready`; then `older-than-before` |
| T11 | Move Preen to the Desktop and open | `wrong-place` |
| T12 | Remove Helper | `not-installed`; gone from `launchctl print system` |
| T13 | A standard test account opens Preen | `not-admin` |
| T14 | Close the window, wait 20 seconds | no `preen-helper` process |
| T15 | Select more than 300 system items | `too-large`; nothing moved |
| R4-1 | `sudo preen root scan` (run by the owner on 2026-11-16: the first run was refused because `Application Support` in root's home is 0755 on a real Mac; fixed in `6441759`; the second run listed 5 cache items, 64 crash reports and 7 logs, with the live stores of system accounts blocked; the mode of the log folder was not looked at) | the log folder is made at `/private/var/root/Library/Application Support/preen`, mode 0700; `stat -f '%Sp %Su %Sg' /var/root` shows `drwxr-x--- root wheel` |
| R4-2 | `sudo SUDO_UID=<other admin uid> preen root moves` (built, not run) | refused with "SUDO_UID is not the user this session was started for", whether or not sudo lets the variable through |
| R4-3 | The admin check for an account that is an administrator only through a nested group, and for a standard account that a sudoers rule lets use sudo (built, not run) | yes for the first; `not-admin` for the second |
| R4-4 | `sudo -s`, then `su -`, then `preen root scan` (built, not run) | refused: no person |
| R4-5 | The real answer of the membership call against `dsmemberutil checkmembership -U <name> -G admin` for several accounts (built, not run) | the same answers |

## 17. Decisions taken from CleanMyMac's behaviour

| Question | CleanMyMac | Preen | Source |
|---|---|---|---|
| How root is obtained | A privileged helper installed after an administrator password prompt | A helper installed once with macOS's approval and a password | https://macpaw.com/support/cleanmymac/knowledgebase/cleanmymac-agent |
| What root does | System files (caches, logs), maintenance, App Store and system-process apps, malware | System caches, logs and crash reports, root-owned apps and their leftovers, launch items, privacy database reading; later, watching (section 18) | same |
| When it runs | Idle unless needed; ends when the app quits | On demand; ends 10 seconds after the last connection | same |
| Removing it | An action in the app's menu | Remove Helper in Settings | same |
| System caches and logs | Listed in System Junk, selected | Listed, not preselected in this version (open point 2) | https://macpaw.com/support/cleanmymac/knowledgebase/system-junk-cleanup-list |
| Other accounts | Not documented, beyond deleted users | A note with totals; not cleaned | same |

## 18. Later: watching and protecting

Not to build now. What an antivirus-like structure needs on macOS today, and how this helper is its
base.

### 18.1 What macOS requires

- Watching as it happens is done with the Endpoint Security framework, in a system extension that the
  app installs with the System Extensions framework (Apple: "Develop your system extension with
  Endpoint Security and package it in an app that uses the SystemExtensions framework to install and
  upgrade the extension").
- The entitlement `com.apple.developer.endpoint-security.client`. Apple: "You must request this
  entitlement from Apple." Without it `es_new_client` fails with `ES_NEW_CLIENT_RESULT_ERR_NOT_ENTITLED`.
  The request is made on Apple's System Extensions page ("Request an Entitlement", a contact form)
  by the developer account, for the team; it describes the product and why it needs the events. The
  owner has to file it himself, with his account; nobody else can. While it is in review Apple says
  the extension can be tried on a Mac with System Integrity Protection turned off: a test Mac, never
  the reference Mac.
- Full Disk Access for the client. Apple's header: the application calling `es_new_client` "must also
  be approved by users via ... Full Disk Access", and the supported way to check is to call
  `es_new_client` and handle `ES_NEW_CLIENT_RESULT_ERR_NOT_PERMITTED`.
- The person approves the system extension once in System Settings, as for the helper.

### 18.2 How the pieces would fit

| Piece | Job | Base in this design |
|---|---|---|
| Endpoint Security extension | Receives events (a program about to run, a file written, a disk mounted) and answers "allow" or "deny" for the few it is asked to decide | New; signed like the helper; talks only to the helper |
| Root engine (this helper) | Scans files on demand and on the extension's request; holds the rules; quarantines; writes records | This design |
| Rules | Known-bad file hashes, signing identities Apple revoked, and later patterns | New catalogue kind, data files inside the signed app, updated with the app |
| Quarantine | A root-only folder on the same volume where a held file is renamed, with its place, owner, mode and hash recorded; restore or remove later by the person's choice | 6.5's mover and Restore, with a root-only target instead of the Trash |
| App | Shows what was found and held, asks before removal, offers restore | The window, the menu bar's alerts |

Where rules come from: Apple's own XProtect is on every Mac and is not Preen's to copy. Preen's rules
would come from public lists of known-bad hashes with clear terms of use, signed and shipped inside
Preen's own signed bundle, never fetched and run at a whim. Which lists, and how often, is a later
design.

### 18.3 What can ship without Apple's grant

- On-demand scans by the root engine: hashing files in chosen places (Downloads, Applications, launch
  items, browser extensions) and matching them against shipped rules; checking each app's signature
  and notarization; listing launch items whose program is unsigned. Found files are quarantined
  (moved, recorded, restorable), never deleted.
- These need only this helper and Full Disk Access.

What cannot ship without the grant: anything in real time. Blocking a program before it runs,
watching writes as they happen, holding a file at the moment it lands.

### 18.4 What must never be done

- Kernel extensions: deprecated by Apple and not needed.
- Denying events of system processes or of Apple's own programs; Endpoint Security already mutes
  many by default, and Apple's header warns that a client can still "interfere with critical system
  components". Rules never target Apple's signed code.
- Answering slowly or failing closed on the paths Apple mutes by default; unmuting them.
- Deleting a found file as the first step; quarantine comes first, and removal is the person's choice.
- Uploading the person's files anywhere.

## 19. Known gaps

1. No root item is preselected (open point 2).
2. Time Machine snapshots, DNS, Spotlight and Launch Services are not actions yet.
3. A deleted Preen leaves its record in Login Items.
4. The app does not check its engine's signature before starting it.
5. Before notarization, bundle protection may not cover Preen.
6. Root-owned items in the Trash have Preen's Restore, not the Finder's Put Back.
7. The approval text on macOS 27 is known only from macOS 15 sources until T1.

## 20. Open points

1. T6 decides threat 5. If launchd starts a swapped helper, the helper must check its own executable
   on disk against its requirement at start before any real use. Run T6 first.
2. Preselect system caches and logs, as CleanMyMac does? Recommendation: not in this version; turn it
   on once the root entries have run on the reference Mac (T3, T5) without surprise.
3. Other users' data: the default of 9.3 (note only). Recommendation: keep; an opt-in per account
   later if the owner wants it.
4. Should the app check `Contents/Helpers/preen` against its requirement before starting it? It
   narrows threat 4. Recommendation: yes.
5. The caps of 300 items and 64 GB: enough for the reference Mac (system caches 14 MB, logs 78 MB),
   but a root-owned Xcode is about 12 GB. Recommendation: keep; one Xcode fits.
6. `tccutil` as root: only if the uninstall design's H3 shows the person's run cannot reset system
   permissions. Recommendation: decide after H3.
7. Moving root-owned app bundles by root changes part 5's rule; the Finder route kept Put Back and the
   system extension prompt. Recommendation: root when the helper is ready, refusing any app with a
   system extension; the Finder route otherwise.
8. Whether `>=` on `CFBundleVersion` works in the requirement language (13.3). If not, the floor is
   checked in `hello` only.

## 21. Sources

Checked on 2026-11-15. Apple's headers were read from the SDK of Xcode on the reference Mac (macOS
27.2.1).

- `SMAppService.h`: daemon plists in `Contents/Library/LaunchDaemons`; `BundleProgram` "allows apps to
  support a user relocating the app bundle"; "recommended that the application bundle live in
  /Applications"; re-register after the plist or executable changes, unregister first; unregister
  kills a running service.
- https://developer.apple.com/documentation/servicemanagement/smappservice, `register()`, `Status`.
- `xpc/connection.h`: `xpc_connection_set_peer_code_signing_requirement` (macOS 12), dropped messages
  on a listener; `xpc_connection_set_peer_team_identity_requirement` (macOS 14.4) accepts development
  certificates; `xpc_connection_get_euid`; `xpc_connection_get_pid` can go stale;
  `XPC_CONNECTION_MACH_SERVICE_PRIVILEGED`.
- https://developer.apple.com/forums/thread/802443, /773573, /756510, /853725, /708765 (Apple DTS).
- https://developer.apple.com/documentation/bundleresources/entitlements/com.apple.developer.endpoint-security.client:
  "You must request this entitlement from Apple."
- https://developer.apple.com/documentation/endpointsecurity: Endpoint Security in a system extension,
  installed with the System Extensions framework.
- https://developer.apple.com/system-extensions/: request an entitlement for Endpoint Security; test
  with System Integrity Protection off while the request is in review.
- `EndpointSecurity/ESClient.h`: callers need the entitlement and Full Disk Access; the supported check
  is `es_new_client` with `ES_NEW_CLIENT_RESULT_ERR_NOT_PERMITTED`; default muted paths; the warning
  about critical system components.
- On the reference Mac: `/System` and `/usr/bin` carry the `restricted` flag (`stat -f %Xf` shows
  `80000`); `/Library/Caches`, `/private/var/log` and the home are on one volume.

## What R5 to R9 must not forget

What the reviews of R3 and R4 (`docs/research/review-r3-second.md`, `docs/research/review-r4.md`) say the later
steps must keep, in plain words:

- Who the person is. In the helper, take the person from the peer's audit token, never from `SUDO_UID`, the
  environment or a field of the request, and run the same checks of the user database, the home folder and the
  administrator group. On the command line the person is `SUDO_UID` only when it equals the audit user id of
  the session and `SUDO_USER` is that account's name. Rebuild the cached mover when the person's record
  changes (a user id can be reused).
- What the per-run value is. It is a confirmation that the caller saw the plan, not an authorization. The
  engine hands out a digest (SHA-256 over the accepted item ids with their recorded identities, in plan
  order) and a real run must send it back. Who may run anything is decided elsewhere: on the command line by
  `sudo` and the typed yes; in the helper by who the client is (13.1) and by the person being an
  administrator. **Open point for the owner:** the helper's only gate is the client's signature and the
  person being an administrator, with no password per run.
- Dry runs. A dry run as root shows root-only sizes and entries, so it needs the same person and the same
  administrator check. A dry Restore hashes up to 256 MB as root: it runs under the lock.
- Other people. An item owned by another person account (user id 500 or more, not the person) is never listed
  and never measured. The scan adds one note per account with the count and the numeric user id only. Fixed in
  R4.
- Concurrency. One `Begin` and one `end()` per run, tied to the client's connection; `end()` deferred and
  also called when the client goes away. Never call `end()` from inside a request (it waits for the request
  and so deadlocks). Never turn a run id that a client sends into a token. A forgotten `end()` keeps the
  daemon busy until it restarts.
- Limits in the helper (R6). A time bound and an entry bound on a scan, one scan at a time per client, and
  cancel it when the client goes away. Bound `Confirmed`, `Scope` and the item ids in the decoder. Prune
  sessions, plans and the per-person maps. Set umask 077 and an empty environment. Clean leftover staging
  folders at start.
- The log folder. Root's log folder is opened by `OpenRootLog` (a fixed path, root's and 0700 all the way
  down), also by part 5's command line; never through `user.Current()`.
- Plan and confirmation. Carry "Restore available: yes or no", the entry count and "extended attributes are
  not put back" into the plan and the confirmation. `Accepted.Restore` comes from the dry run. The window
  shows the dry-run lines it confirms.
- R5 (the catalogue). Do not preselect system items until hand tests T3 and T5 have run clean. Decide whether
  `/private/var/folders` is in scope at all. Bundles need the signature check again and the set-id bits only
  after the last rename; keep the check of the name in the Trash after every rename in `/Applications`.
- R7 (the build). Written stop, review finding 6: the helper would link much more than the root engine needs,
  because `RootEngine` sits in package `engine` and `executor` and `plan` pull in `trash` (cgo, Foundation),
  `memory`, `owner` (the command runner), `startup`, `launchd` and `perms`. Before R7, either split the person's
  parts out of `executor` and `plan`, or add a reachability test on `go list -deps ./cmd/preen-helper`. Also
  check for cgo `LDFLAGS` and frameworks (the release guard refuses a `#cgo` line). The root package needs cgo
  (access list, audit user id, membership calls), so the helper's build must allow cgo, and the guard's fixed
  C text in `core/root/acl.go` is the only C code of the package.
- R8 and R9. The person's engine filters its ignore list before ids reach root, and root still refuses
  anything not from a scan of its own. A Finish for a move that failed as not-given leaves a root-owned item in
  the person's Trash that nothing can finish: find a way.
- Crashes. Offer "finish the hand-over" for a `moved` line with no outcome (done in R4). Handle the attempt
  folders a crash left in the staging folder.
- Staging. `dev.koushamad.preen` must stay root, 0700, with no access list and no flag. Nothing else may
  create it looser, or Restore refuses for good.
- Text. Every Restore text that says "byte for byte" also says what is not put back.

## Rulings on the wider helper

The lead settled the open points of the wider design on 2026-11-15:

1. Hand test T6 runs before anything that cleans. If launchd does not refuse changed code, the
   helper checks its own file at start.
2. System caches and logs are not preselected until hand tests T3 and T5 have run clean. After
   that they are ticked like the person's caches, since the owner wants one button to clean.
3. Other users' data is not cleaned and not listed file by file. Each other account gets one note
   with its total.
4. The app checks its engine's signature before starting it.
5. The caps of 300 items and 64 GB for one root plan stand.
6. Whether `tccutil` runs as root waits for hand test H3 of the uninstall design.
7. A root-owned bundle is moved by root when the helper is ready, and through the Finder otherwise.
   An app with a system extension is refused by root.
8. Section 18 (watching and protecting) starts only after the owner has filed Apple's entitlement
   request and it was granted.

## R4: the root engine, as built

Built in R4 (package `core/engine`, `RootEngine`; `core/root`; `core/scanner`, `RootScanner`; `core/plan`, the root
planner; `sudo preen root scan`, `clean`, `moves`, `restore`, `finish`). Not run as root yet: hand tests T3 to T5.

- **The person.** A `root.Person` is made by a constructor only: `FromSudo` for the command line, which reads
  `SUDO_UID`, requires it to equal the audit user id of the process (set at login; neither `sudo` nor the environment can
  change it; an unset id is a refusal) and `SUDO_USER` to be the account's name, asks the user database (the user id must
  be known and 501 or more) and looks at the home folder (directly under `/Users`, a folder and not a link, owned by that
  user). The fields of `Person` are not exported, so a copy cannot become another person. The helper (R6) gets its own constructor from the peer's
  audit token. A person built by hand is not `Valid` and every call refuses it. Nothing below the command line reads the
  environment.
- **The administrator.** Every call of the root engine, a scan and a dry run included, asks whether the person is in the
  `admin` group: the primary group, then the system's membership call (`mbr_check_membership`, which follows nested
  groups; hand test R4-3). A database that cannot be read counts as no.
- **Root's log place.** Root's home comes from the user database, never from `HOME` or `user.Current()`. The folders from
  `/` to the log folder are opened by handles with no link. Each must belong to root and must not be written by the group
  or others. From root's home down no folder may be open to others, and the log folder itself is 0700. Root's home is
  0750 on the reference Mac, not 0700, so the rule for it is "closed to others", not "0700". A missing folder is made
  (0700) by the records package, below a parent that was checked, and the whole way is checked again. Root's home is
  never made.
- **Confirmation.** A real run of a plan needs the digest of the accepted items (`RootConfirm`, see "What R5 to R9 must not
  forget": a confirmation, not an authorization) and a real Restore or Finish needs the id of the move; the command line
  collects them with a typed yes at a terminal. The ids of sessions, plans
  and moves are bound to the person: another person gets `ErrNotYours`, and the plan is not spent by the try.
- **The plan and its dry run.** A root plan holds at most 300 items and 64 GB on disk (both allowed at the cap), or it is
  refused whole (`too-large`). The dry run is made at once with the root executor and kept with the plan; an item that the dry
  run refuses moves to the rejected items; `Accepted.Restore` holds what the dry run said (available, entries, bytes, why not,
  extended attributes). At run time every item is checked again quietly and compared with the kept dry run: another outcome or
  another answer about Restore skips the item as `changed`, and the rest goes on.
- **The lock.** The executor takes the lock once per run (`Begin`, a deferred end). The engine also refuses a second run, Restore
  or Finish while one goes on (`busy`), and a dry Restore and a dry Finish take the lock, since they read and hash as root.
- **Restore and crashes.** A Restore writes a `moved` line right after its rename. A Restore that died after it is never
  repeated by the same id (`interrupted`); one that died before it may be tried again. At start the engine settles the log
  (`Reconcile`, under the lock): an asked line with no outcome gets `failed: interrupted`, except a move with a `moved` line,
  which is the unfinished hand-over that `Finish` completes from the `pre` record, by matched identity, and then gives the move its
  outcome line so that Restore works. Finishing needs no more than the record and the item in the person's Trash.
- **Not in R4.** The person's ignore lists are not read by root (they live in the person's home); the person's engine filters
  them before the ids reach root (R9). The helper's floor file and `forget-helper-floor` are R6's (the floor file does not exist
  until the helper does). Leftover attempt folders in Restore's staging folder are not cleaned: `clearStaging` unlinks only
  what an attempt made, and a crashed attempt has no such record (R6, with the daemon's start). Bundles, with their signature
  check and the set-id bits after the last rename, come with the application entries (R5). No root entry exists in the built-in
  catalogue, so `sudo preen root scan` says "No system entries yet".


## R6 and R7: the helper, as built

Built in `core/helper` (the handler, pure Go, and the transport), `core/helper/xpc_darwin.c` and `xpc_darwin.go`
(the XPC listener) and `core/cmd/preen-helper` (the program). Not run under launchd: hand test T16 below.
The listener is compiled in every normal build; a build with the `preentest` tag has an in-process pipe in its place.

**Who may do what.** A request runs only when two things hold, and both come from the system, not from the
message: the transport checked the client's signature against the requirement of 13.1 before it read a message
(`Peer.Trusted`), and the person made from the peer's user id is an administrator. There is no password per run
(the owner's rule). The digest of `execute` and the move id of `restore` that the client echoes are not an
authorization: they tie one run to one plan as the person saw it, and anyone who passes the two checks could echo
them. `hello` is answered to any trusted peer, so the app can say `not-admin`; every other op needs the
administrator, and a helper below the floor answers `hello` only.

**Changes to the table of section 10.**

| Change | Why |
|---|---|
| Every request may carry `id` (at most 64 plain characters). Events and the reply carry it back | The app matches events to requests |
| `cancel` takes exactly one of `session`, `run` (a plan id) or `request` (the `id` of the request in flight), from the connection that made it | A scan has no session id until it ends; the item events carry it |
| `execute` takes `confirm`: the digest from `plan_ready` (required when `dry_run` is false) | Section 11, and the digest of R4 |
| `restore` and `finish` (new, same fields: `record`, `dry_run`, `confirm` = the record when real); `moves` (new, no fields) lists what root moved. A real one with an id that is unknown or another person's writes no line | The Done screen needs the ids; a stopped hand-over is finished by the engine's Finish |
| `startup`, `startup_change`, `read` are decoded and checked, then answered `unsupported` | The root engine has no such calls yet (todo list) |
| `free` (no fields) runs `RootEngine.Free` and is answered `free_done`: `state`, `reason`, `detail`, `exit`, `before`, `after`, the fields of the engine protocol's `free_done`, with the request's `id` where that has `request_id` | It takes the one slot of a scan or run (`busy`), and a refusal or a failed command is still `free_done` |
| Error codes added: `confirm-mismatch`, `unknown-move`, `scan-not-finished`, `unsupported`, `cancelled`, `failed` | Cases the engine already distinguishes |

**Bounds.** A message at most 64 KiB, one JSON object, no duplicate key, no NUL byte, valid UTF-8; every string at
most 1,024 bytes, ids at most 64 plain characters (no space, quote or backslash); at most 2,000 item ids and 2,000
`confirmed` entries; at most 16 modules (lower-case letters, digits, hyphen); at most 200 bundle ids. A scan stops
after 10 minutes or 100,000 items (`too-large`, `cancelled`). The handler remembers at most 256 sessions and plans.
There is no field for a path, command, argument, user id, pid, home, log place or environment.

**One at a time.** One scan, plan, run, restore or finish at a time across all connections (`busy`); `hello`,
`moves` and `cancel` never wait. A client that goes away cancels its scan, and a run stops after the item it is on.
The handler takes the one slot for the whole call and gives it back once, deferred; the engine's own run lock is
taken and given up inside its call, so a run has one `Begin` and one end, tied to the request of the connection.

**The floor.** `helper-floor` in root's log folder (0600, opened by handle with no link, owner, one name, no access
for others), holding the highest build that ran, only raised, written over the old text and then cut to length, never emptied
first. The code is the pure Go package `core/helper/floor`
(`core/helper` uses it), so the command line does not link the XPC listener. `sudo preen root forget-helper-floor` removes
the file in root's log folder as `root.OpenRootLog` finds it; it needs root unless `--dry-run`, and says what it
removed or that there was no floor. The requirement's build clause is the floor.

**The requirement string.** `AppRequirement(team, floor)`, a pure function with goldens: the app's identifier,
Apple's chain for Developer ID (the two certificate fields), the helper's own team, and the floor as the least
`CFBundleVersion` (left out when the floor is 0). The team id is read from the helper's own signature at start
(`OwnTeam`); a helper with no team exits. Whether `>=` works on `CFBundleVersion` is hand test T16 (open point 8).

**The program.** It exits unless its parent is launchd (pid 1) and its effective user is root; sets umask 077 and an
empty environment; opens root's log through `engine.NewRoot` (which also settles a log a dead helper left); applies
the floor; listens; exits 10 seconds after the last connection and the last job, or after the `exit` op (300 ms
later, so the reply leaves). It refuses to start with a build that is 0 or not 8 digits, and with a requirement
string that `SecRequirementCreateWithString` does not parse (exit 1, with the reason on stderr). The `exit` op is
`busy` while a job goes on. The idle exit first stops new jobs, then looks once more at what holds the helper; on
SIGTERM the job is cancelled and waited for (at most 15 seconds). A peer is counted as holding the helper only from
its first message that the system delivers: the system checks each message against the requirement, drops that of
a peer that fails and sends the listener an error event, which cancels the peer. It identifies the peer by `xpc_connection_get_euid`. The person comes from
`root.FromPeer(uid)`: the same checks as `FromSudo` from the user id on (one shared function), needs root,
and never reads `SUDO_UID`, `SUDO_USER` or the audit user id (a source guard test pins that). Its source is `helper`.

### Hand test T16: the real XPC path (OWNER, built, not run)

After T1 (install) and T6 (swap), with the helper `ready`:

1. `sudo launchctl print system/dev.koushamad.preen.helper` shows the service, `last exit code` 0 after the idle
   exit, and `pid` only while the app is open.
2. Settings shows the access lines; `hello` answers the build equal to the app's.
3. `>=` on `CFBundleVersion`: install a build with a lower number over the app (`ditto`, app not running) and open
   it. Pass: no reply from the helper (`no-answer`), nothing in root's log. If the lower build is answered, the
   clause does not work and the floor is checked in `hello` only (open point 8).
4. `app/Tools/rogue-client` (T7) gets no reply and nothing is logged.
5. Close the window, wait 20 seconds: `pgrep -x preen-helper` is empty.
6. `sudo /Applications/Preen.app/Contents/MacOS/preen-helper` from a shell prints "runs only when launchd starts it"
   and exits with status 2.

## R8, as built

Files: `Makefile`, `app/Bundle/dev.koushamad.preen.helper.plist`, `app/Bundle/helper-Info.plist.in`,
`app/Tools/check-bundle.sh`, `app/Tools/check-requirements.sh`, `docs/research/tools/install.sh`.

- **Build number.** `BUILD_NUMBER` is the commit count padded to 8 digits; `VERSION` is as before. Both can be
  given on the command line, so `make app` works in a `git archive` export with no `.git`. It is the app's
  `CFBundleVersion` and the helper's embedded `CFBundleVersion` and `-X main.build`.
- **Helper.** `make helper` builds `core/cmd/preen-helper` for arm64 and amd64 with cgo external linking and
  `-sectcreate __TEXT __info_plist`, then joins them with `lipo`. The embedded plist is made from
  `helper-Info.plist.in`. `launchctl plist __TEXT,__info_plist <binary>` reads it back (in the old text form,
  which `plutil` cannot parse, so the check reads it with `sed`).
- **App.** `make swift-app` builds each architecture on its own and joins them. `make app` lays out the bundle
  of 12.1 and signs inner code first: `Helpers/preen` as `dev.koushamad.preen.engine`, `MacOS/preen-helper` as
  `dev.koushamad.preen.helper`, then the app as `dev.koushamad.preen`. `SIGN_ID` defaults to `-`; a real
  identity adds `--options runtime --timestamp`. No `--deep` when signing, no entitlements.
- **Engine identifier.** Nothing in `app/Sources` or `core/` checks the engine's signing identifier. The only
  signature reads are the helper's own team read in `core/helper/xpc_darwin.c`. The app finds the engine by
  path (`Contents/Helpers/preen`).
- **Checks.** `check-bundle.sh [app] [build]` covers 12.4. `check-requirements.sh [app] [build]` covers 13.3:
  the signed app accepted; the engine, an ad hoc copy, and the app with the floor one above its build refused;
  the helper accepted under its own requirement and the app refused under it. Both compare the team and never
  print it. With an ad hoc build the requirement check says "not signed with a team: skipped". `make app-check`
  runs both.
- **Install.** `docs/research/tools/install.sh` exports HEAD, runs `make app` with the identity found at run
  time, runs both checks, then replaces `/Applications/Preen.app` as before.
- **Not run:** `install.sh`, any registration with launchd, notarization.

## Built: one press installs, 2026-12-04

- **Cause.** Reinstall Helper unregistered, registered, then asked `hello` twice. A new job is not started
  yet, so both tries failed in milliseconds and the state was `noAnswer` again. A `register()` right after the
  `unregister()` could also throw while launchd still dropped the old job. Both were proven by failing tests.
- **Settle time.** After a press of Install Helper or Reinstall Helper, and after the update of 7.3,
  `HelperModel` asks `hello` until it answers or refuses, or 20 seconds passed, with a pause of 0.5 s after a
  try that failed in under 0.5 s. The state is `starting` the whole time. A plain `refresh()` keeps the rule
  of two silent tries. The settle time and the pause are injected, so tests do not wait.
- **Register again.** A `register()` that throws after an unregister in the same press is tried up to three
  times, 1 s apart. Only the last failure is shown. A throw that leaves the helper waiting for approval is not
  tried again.
- **Nothing to remove.** Reinstall skips the unregister when nothing is registered. An unregister that throws
  but leaves nothing registered is not a failure.
- **One press.** The state turns `starting` as the press begins and `busy` stays true until it ends, so the
  button is disabled and the setup row shows a spinner and "Starting the helper." for the whole press.
  Install Helper on a registered but silent helper takes the reinstall path.
- **Words.** A failed register: "macOS did not install the helper. Open Login Items in System Settings,
  switch Preen on under Allow in the Background, then press the button again. macOS said: <reason>". Still
  silent after the settle time: "The helper did not start. Press Reinstall Helper. If it still does not
  start, restart the Mac." A message is cleared when a new press starts and when the helper is ready.
- **Look.** The message is a quiet line in the primary text colour, in Settings and in the setup: no red,
  no icon. In `noAnswer` Settings offers Reinstall Helper, then Remove Helper.
- **Hand test H-W2-1 (built, not run).** On the real Mac with a registered helper that does not answer, open
  the setup or Settings and press Reinstall Helper once. The row shows the spinner and turns green within 20
  seconds, with no red line and no second press.
