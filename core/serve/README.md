# core/serve

The line protocol behind `preen serve`: one JSON object per line in and out. The window in `app/` starts this
program and drives the engine through it. `serve` adds no path checks or selection rules of its own.

## Contents

| Path | What it does |
|---|---|
| `core/serve/serve.go` | The read loop, `hello`, scan, plan and execute |
| `core/serve/protocol.go` | Version, error codes and message shapes |
| `core/serve/overview.go`, `core/serve/uninstall.go` | The Overview; a run that waits for a quit |
| `core/serve/memory.go`, `core/serve/vitals.go` | Memory and the menu bar figures |
| `core/serve/startup.go`, `core/serve/permissions.go` | Startup items and permissions |
| `core/serve/wifi.go` | Remembered Wi-Fi networks |
| `core/serve/extensions*.go` | The extensions of apps and browsers |
| `core/serve/updates*.go` | Newer versions of other apps |
| `core/serve/maintenance*.go` | Maintenance: the state, Launch Services and the relay to the helper |
| `core/serve/protect*.go` | Protection for the person and for root |
| `core/serve/data.go` | Preen's data files: `data_state`, `data_index`, `data_install` and `data_clear` |
| `core/serve/agents.go` | The check of agent files, its keep list and the move to the Trash |
| `core/serve/agentlog.go` | The log of what AI agents did, and its watch |
| `core/serve/agentlog_session.go` | One session of an agent: head, lanes, steps, one step |
| `core/serve/agentlog_control.go` | Pause, Continue, Stop and the paused sessions |
| `core/serve/agentlog_follow.go` | The follow of the agents with the monitor |
| `core/serve/agentlog_hold.go` | The files a session made, and holding them in the quarantine |
| `core/serve/agentlog_programs.go` | The programs the agents really started: the reads in the watch and the answer |
| `core/serve/net*.go`, `core/serve/fw*.go` | Network, history and firewall |
| `core/serve/root*.go` | Work relayed to the root helper |
| `core/serve/findstartup_release.go` | Finds a startup list by id |
| `core/serve/testdata/` | Golden exchanges |
| `*_test.go` | The tests |

## Use

The first request must be `hello` with `protocol` 1. Each request has a `type` and a `request_id`, which its
answers carry back. This is part of `core/serve/testdata/once.in.jsonl` after `hello` and `scan`:

```json
{"type":"plan","request_id":"3","session":"$SESSION","items":["$ITEM[0]"]}
{"type":"execute","request_id":"4","plan":"$PLAN","dry_run":true}
{"type":"execute","request_id":"5","plan":"$PLAN","dry_run":true}
```

And these are its answers, from `core/serve/testdata/once.out.jsonl`:

```json
{"accepted":[{"action":"delete","item":"$ITEM[0]"}],"plan":"$PLAN","rejected":[],"request_id":"3","type":"plan_ready"}
{"bytes":"$SIZE","dry_run":true,"item":"$ITEM[0]","path":"$HOME/Library/Logs/a.log","reason":"","request_id":"4","state":"deleted","trashed_to":"","type":"result"}
{"request_id":"4","summary":{"deleted":1,"dry_run":true,"failed":0,"freed_bytes":"$SIZE","skipped":0,"trashed":0,"trashed_bytes":0},"type":"run_done"}
{"code":"plan-used","message":"plan: this plan was already taken","request_id":"5","type":"error"}
```

Names with `$` stand for values that differ from run to run. To play the exchange, from the root of the
repository:

```sh
go -C core test -count=1 -tags preentest -run Golden ./serve
```

## Request types

| Types | Area |
|---|---|
| `hello`, `status`, `scan`, `cancel`, `plan`, `execute` | Session, scan and clean |
| `ignore`, `roots` | Ignore list and project folders |
| `memory`, `quit`, `free`, `vitals` | Memory and figures |
| `startup`, `startup_change`, `startup_reset` | Startup items |
| `wifi_list`, `wifi_forget` | Remembered Wi-Fi networks |
| `extensions_list`, `extension_set` | Extensions of apps and browsers |
| `updates_check`, `update_install` | Newer versions of other apps, and one update |
| `self_check`, `self_fetch` | A newer version of Preen itself, and its checked package |
| `maintenance_state`, `maintenance_run`, `snapshots_delete` | Maintenance |
| `permissions`, `permissions_reset`, `quit_decision` | Permissions and uninstall |
| `protect_scan`, `protect_file`, `protect_check`, `protect_ignore`, `protect_plan`, `protect_execute` | Protection |
| `agents_scan`, `agents_ignore`, `agents_plan`, `agents_execute`, `agents_text` | Check of agent files |
| `agentlog_state`, `agentlog_set`, `agentlog_clear` | The setting and state of the agent log |
| `agentlog_list`, `agentlog_entries`, `agentlog_usage`, `agentlog_sessions`, `agentlog_activity`, `agentlog_export`, `agentlog_watch` | The agent log, see below |
| `agentlog_pause`, `agentlog_continue`, `agentlog_stop`, `agentlog_held` | Pause and the rest, see [Pause, Continue and Stop](#pause-continue-and-stop) |
| `agentlog_cut`, `agentlog_uncut`, `agentlog_cuts` | The network of a session, see [Cutting the network](#cutting-the-network) |
| `agentlog_session`, `agentlog_lanes`, `agentlog_steps`, `agentlog_step`, `agentlog_files`, `agentlog_context`, `agentlog_programs` | One session of an agent, see [One session](#one-session) |
| `agentlog_hold_list`, `agentlog_hold` | The files a session made, see [Holding the files of a session](#holding-the-files-of-a-session) |
| `protect_quarantine`, `protect_restore` | The person's quarantine |
| `protect_root_plan`, `protect_root_execute`, `protect_root_quarantine`, `protect_root_restore` | Protection as root |
| `helper_state`, `root_event`, `root_reply`, `root_moves`, `root_restore` | Relay to the root helper |
| `net_snapshot`, `net_map`, `net_shapes`, `geo_search` | Connections and map. A cut snapshot has `truncated` and `left_out`, the connections not sent as far as they were seen |
| `net_live`, `net_history`, `net_history_clear` | Network history |
| `net_history_record` | "Record network history". The helper keeps it when it records, else the engine. The engine copies the helper's choice, so it never records after the person turned it off |
| `fw_list`, `fw_change`, `fw_enable`, `fw_lists`, `fw_rule_set`, `fw_strict` | Firewall |
| `fw_asks`, `fw_answer` | Questions of strict mode |
| `fw_list_import`, `fw_list_export`, `fw_list_remove`, `fw_list_search`, `fw_category`, `fw_log` | Firewall lists |

When the data for countries is not installed, the answers say so with a field, not only with an empty list:

| Answer | Field | False means |
|---|---|---|
| `net_snapshot`, `net_map`, `net_live`, `net_history` | `geo_data` | The countries of addresses are not known |
| `net_map` | `available` | There is no world map |
| `net_shapes` | `available` | There are no country shapes |
| `geo_places` | `countries_available` | No country can be found; cities still can |

In `net_live` and `net_history` from the helper, `geo_data` is the helper's word, which fills those countries.

A list in `fw_state` that is on without its data has `available` false and `reason` "Waiting for data. Sign in to get it." A country rule has the same words in its `reason`, with `enforced` false. When the data file is there and cannot be used, the words are "The data file is damaged. Sign in to get it anew.", and `data_state` says so in `ignored`.

`serve` never connects to the helper. It sends a `root_call` event, the window passes the operation to the
helper, and the answers come back as `root_event` and `root_reply`. The helper has its own operation names,
listed in `core/helper`; `fw_list_add` and `fw_list_names` are two that `serve` calls this way.

`helper_state` takes `state`: `ready`, `none` or `questions`. `questions` is a helper that answered a person who is
no administrator: only `fw_asks` and `fw_answer` go to it, every other request and all the window is told are as with
`none`, and other calls that are open end as `no-helper`. `RootRelay` in the app holds the same rule on its side.

`fw_asks` answers `fw_asks` with `strict` and `asks`, as `core/helper` describes them, after the engine checked
each field. Each question has `direction`, `out` or `in`; a helper from before the field sends none, and the
engine then sends none. With no helper, or one that does not know the request, the list is empty and `strict` false: the
window asks twice a second. `fw_answer` takes `question` and `answer`, for example
`{"type":"fw_answer","request_id":"3","question":12,"answer":"block"}`, and answers `fw_answered`. Its errors
are `gone`, `not-at-screen` and `fw-no-helper`. `fw_strict` takes `on` and answers `fw_state`, or
`filter-off`.

`wifi_list` answers with the Wi-Fi `device`, a `note`, and `networks`: `id`, `name` (safe to show),
`selectable`, `reason` and `current` (`yes`, `no` or `unknown`). `wifi_forget` takes up to 100 of those ids in
`items`, for example `{"type":"wifi_forget","request_id":"2","items":["w0123456789abcdef-0"]}`. The ids hold
for 15 minutes and one use. `serve` sends the exact names to the helper and answers `wifi_forget_done` with a
`state` and a `message` for each. The window proves who the person is before it sends the request. No network
name is written to a log or a record. `hello` lists `wifi-networks`. See
`core/serve/testdata/rootrelay/wifi.in.jsonl`.

`extensions_list` answers with `extensions` and a `note`. Each row has `id`, `kind` (`quick-look`, `finder`,
`share` or `browser`), `name`, `version`, `developer`, `app` (the path of the outermost app), `browser`, `profile`,
`state` (`on`, `off`, `default` or `unknown`), `can_switch` and `flag` (`malware`, `adware`, `pup` or empty). Only Quick Look,
Finder and share extensions can be switched; the extensions of browsers are listed only. There are at most 1,000
rows. `default` is an extension the person never chose about: what macOS then does is not known. Safari rows are
always `unknown`, and hold the extensions that the Protection scan finds in apps and `pluginkit` does not name.
A text is cut to its limit in characters and to 480 bytes; an `app` over 1,000 bytes is empty. The `note` says
what could not be read or checked. `extension_set` takes `item`, an id of the newest list, and `on`, for example
`{"type":"extension_set","request_id":"2","item":"e0123456789abcdef-0","on":false}`. It answers
`extension_set_done` with `item` and the `state` read again (`default` too), which may not be the one asked for. No identifier comes
from the window. One change runs at a time, a second one gets `busy`. A change that has started is not stopped by
`cancel`. An id of an older list is `unknown-extension`, and as root both requests are `extensions-as-root`. No name
is written to a log. `hello` lists `extensions-list`. The tests use `core/extensions/extensionstest`:

`updates_check` takes no field, for example `{"type":"updates_check","request_id":"3"}`. It is the only request that
uses the internet, and no other request, scan or start runs it. While it runs it sends `updates_progress` with
`done` and `total`, at most 10 a second. Then it answers `updates` with `apps`, `cut` (more than 500 apps) and
`checked_at`. Each app has `id`, `name`, `path`, `bundle_id`, `version`, `source` (`sparkle`, `store`, `none`) and
`state` (`newer`, `newer-in-app`, `needs-newer-macos`, `not-for-this-mac`, `failed`, `not-secure`, `current`,
`store`, `cannot-check`), in that order, then by name. A row in state `newer` also has `developer`, who signed the
installed app, when it has a valid Developer ID, and `major` when the update is a major upgrade. With a newer version it also has `new_version` and, when the feed names it, `size`. Two versions
that read the same carry the build, as in `2.0 (451)`. The addresses, the signature and the key of the app are
never sent. The ids stay until a new list is ready; a later install takes one. `cancel` ends a check. A second
one is `updates-busy`, as root it is `updates-as-root`, on a Mac with a proxy it is `updates-proxy` and nothing more
is asked, and a check that cannot run is `updates-failed`. No name,
address or path is written to a log. `hello` lists `updates-check`. See `core/updates`.
A check begins by settling what an earlier update left, and sends `leftover` with `path` and `name` for each
work folder that stays.

`self_check` takes no field. It answers `self_update` with `state` (`newer`, `current`, or `unversioned` for a build without
a version), `version`, and for `newer` also `new_version` and `size`. `self_fetch` takes that `new_version`, sends
`self_progress` and ends with `self_ready`: `state` `ready` with the `path` of the checked package, or `refused` with a
`reason` of `core/selfupdate`. Another version than the source offers now is `self-update-changed`. Neither installs
anything; no answer holds an address.

`update_install` takes `id`, a row of the newest list in state `newer`, and `new_version` as the window showed it,
for example `{"type":"update_install","request_id":"4","id":"u0123456789abcdef-0","new_version":"2.0"}`. Anything
else is `update-changed`; as root it is `updates-as-root`. It sends `leftover` as a check does, `update_progress`
with `id`, `step` (`waiting` while a clean holds the lock, `download`, `check`, `quit`, `replace`), `done` and `total` (bytes for the download, else 0), at
most 10 a second, and one `update_done` with `id`, `state` (`installed`, `unchanged`, `unknown`), `reason`,
`version`, `in_trash`, `ran`, `reopened` and `no_key`. The reason is a code: `protected`, `still-running`,
`background`, `other-copy`, `app-management`, `trash`, or one of `core/updates`. A protected app that runs, a
program of the app that cannot be asked to quit and another open copy are refused before the download. `ran` and
`reopened` count the app itself and, when it was closed, the apps inside it. With `only_closed` true, for an update
that runs by itself, nothing is asked to quit: the update of an app that runs is downloaded, checked and kept, and the
reason is `open`. At most five updates are kept, 2 GB of downloads together, each for a week at most and never longer
than the engine runs. A kept one is checked again right before it is used.
`cancel` counts until the app has quit. After `installed` the id is used up. One update runs at a time, a second
one is `updates-busy`. It never runs together with a clean, an uninstall, a maintenance task or a check: whichever
comes second is `busy` (`updates-busy` for a check). The log gets one line with the app, both versions and the
result. `hello` lists `update-install`. There is no command line for it. A checked update of an app that did not
quit is kept until the engine ends and used for the next try.

`reopen_owed` opens the apps an earlier clean quit and never opened again, beside other requests, and is answered
with `reopened` and their `names`. Only the first one of an engine opens anything.

```sh
go -C core test -count=1 -tags preentest -run Extension ./serve
```

A plug-in of `/Library` is listed by the person's scan and by the root part. `rootplugins.go` shows and counts it
once. A plug-in that is never removed is a blocked row whose `blocked_by` says why, with or without the helper, and
is in no count. `rootplugins_e2e_test.go` checks this.

`maintenance_state` answers with `spotlight` (`on`, `off` or `unknown`), `snapshots` (`id` and `date`) and a
`note`. `maintenance_run` takes `task`, for example
`{"type":"maintenance_run","request_id":"2","task":"dns"}`, and answers `maintenance_done` with `task`, `state`
(`done`, `failed`, `refused` or `unknown`) and `message`. `snapshots_delete` takes up to 50 ids of the last state
in `items`, for example `{"type":"snapshots_delete","request_id":"3","items":["s0123456789abcdef-0"]}`, and
answers `snapshots_delete_done` with `results`: `id`, `date`, `state` (`gone`, `still_there`, `not_listed` or
`unknown`) and `message`. The ids hold for 15 minutes and one use.

`serve` runs `launch-services` itself. Its `state` can also be `partial`: rebuilt, but macOS could not read some
apps. It sends `dns`, `spotlight` and the deletion to the helper, and the window proves who the person is before it
sends those requests. Without a helper the answer is the error `no-helper`, and a busy helper gives `busy`; in both
cases nothing ran and the ids stay usable. A helper that refuses, or does not know the operation, gives
`maintenance-failed`. What the helper says of itself is not passed on. When the helper's answer is lost the state is
`unknown`. `serve` waits 2 minutes for a task, and 2 minutes for each snapshot and 2 more for a deletion.

For `wifi_forget` a busy helper is `busy` and a refusing one `wifi-refused`. Nothing was forgotten, the ids stay
usable, and what the helper says of itself is not passed on.

A `cancel` of `snapshots_delete` or `wifi_forget` goes to the helper. The deletion or removal that runs is left to
end, no further one starts, and the answer still comes, with `still_there` for what was not reached. `serve` waits
up to 4 minutes for it after a cancel of a deletion, and 2 minutes for networks.

All three maintenance requests are refused as root (`maintenance-as-root`) and with a field they do not take. One
task runs at a time; a second is `busy`. A cancel, or the end of the client, stops `lsregister`, and the state is
`unknown`; a tool of the helper that has started is left to end. A run of `launch-services` is one line in the
operations log. The helper writes the lines of the other tasks in root's log. `hello` lists `maintenance`. See
`core/serve/testdata/rootrelay/maintenance.in.jsonl`.

`protect_root_plan` takes `picks`, the finding ids of a scan, or `finding`, the helper's id of one file
real-time protection found, never both. With `finding` the helper checks that one file (`monitor_session`)
instead of scanning the Mac, and the keep list does not stop it. The `finding_id` in the answer is the one the
check made. `hello` lists `protect-root-file` when the field is understood. This is part of
`core/serve/testdata/rootrelay/protect-file.in.jsonl`:

```json
{"type":"protect_root_plan","request_id":"rp","finding":"0123456789abcdef"}
```

## Data files

`data_state` answers with `incoming`, the folder for new files, and `kinds`: every kind the engine knows, each with `kind` and `source`: `built-in`, `update` or `none`. A kind with `none` has no usable data and no `version` or `date`; the others have both. `ignored` says why an update file was not used.

`data_index` takes `index`, the text of the server's `index.json` (at most 64 KiB), and answers with `newer`: the kinds whose version is higher than the data in use, each with `kind`, `version`, `file` and `size`, in the engine's order of kinds. A kind with no data in use counts as version 0, and a kind the engine does not know is left out. A damaged or too large index is the error `bad-index`. The files are not checked here.

```json
{"type":"data_index","request_id":"2","index":"{\"format\":1,\"kinds\":[]}"}
```

```json
{"type":"data_install","request_id":"1","kind":"malware","file":"malware-202612240000.pdat"}
```

`file` is a plain name in `incoming`. The answer has `kind` and `version`, or an error whose `code` is one of `bad-name`, `unknown-kind`, `no-file`, `not-plain-file`, `unsafe-place`, `bad-format`, `bad-signature`, `wrong-kind`, `too-new`, `too-large`, `bad-entry`, `not-newer` or `install-failed`. See [Data packages](../../docs/how-preen-is-built.md#6-data-packages).

`data_clear` takes no field and empties `incoming`: files and links go, folders and the targets of links stay. The app sends it because it changes no file itself. The answer is `data_clear`, or the error `unsafe-place`, or `install-failed` when a file could not be removed.

## Similar photos

`hello` lists `similar-photos`. A scan of the files module takes `images`, which lists the pictures of the folder.
It is refused together with `duplicates`.

```json
{"type":"scan","request_id":"2","modules":["files"],"images":true}
```

A listed picture carries `file_id` (`device`, `inode`, `size`, `ctime_ns`), and `shot` and `live` when they
apply. That holds in the group `similar-photos` and for a picture that stays in Downloads.

The window removes pictures with a plan that names groups by item id, from a finished images scan of this session:

```json
{"type":"plan","request_id":"3","session":"<session>","similar":[{"keep":["<id>"],"remove":["<id>","<id>"]}],"confirmed":{"<id>":true}}
```

- `similar` stands alone: no `items`, `scope`, `startup`, `dup_group`, `keep`, `quit_apps`, `settings_apps` or
  `quit_owners`. `confirmed` names each picture to remove, since a picture is `never-auto`.
- The whole request is refused with `bad-request` when a group has no `keep` or no `remove`, an id is unknown, not
  a picture or named twice, two pictures of a group have the same `shot`, or there are more than 1000 groups or
  20000 ids. More than 500 pictures to remove is refused as for other files.
- This plan accepts an images scan that ended at most 2 hours ago; every other plan keeps 15 minutes. An older scan
  is `scan-expired`. The plan itself still has to run within 15 minutes.
- `plan_ready`, `execute` and the results are those of other file items. The action is `trash`, also with
  `delete-permanently`.
- A result `skipped` with `no-kept-picture` means no kept picture of the group was still there unchanged.
- A picture named in `items` is refused. The command line has no such plan.

## Browser data

An item of the module `extensions` (a plug-in, shown on the Extensions page of the window) has its name in `label` and these fields, which
other items do not use for this: `kind` (`spotlight-importer`, `preference-pane`, `quick-look`, `internet-plug-in`,
`audio-component`, `vst`, `vst3` or `audio-driver`), `version`, `identifier` and `developer`. The last three are new
and are left out when empty. A plan takes it with a `confirmed` entry, always to the Trash.

While the helper is ready, a scan of `extensions` asks it for the plug-ins of `/Library` too. They are shown once, with
`by: administrator`; the person's rows for them are sent only when the helper did not list them (`rootplugins.go`).
In a plan they carry the same `notes`.

A plan takes the items of the module `privacy` with a `confirmed` entry for each. An accepted item then has `notes`,
the sentences the confirmation states. The action is `trash`, also with `delete-permanently`. `quit_owners` names a
running browser as for other items. One result stands for the whole set of files; its `detail` says how many moved.

The lists of recent items work the same way, without an owner. `summary.note` of `run_done` is a line about the whole
run that the window shows, such as "Log out and in again to see the change."

## Check of agent files

`hello` lists `agents` and `agents-access`. Both are listed even when the rules are missing; the scan says so.

```json
{"type":"agents_scan","request_id":"a","projects":["/Users/me/code/app"]}
{"type":"agents_ignore","request_id":"b","action":"add","path":"/Users/me/.claude/CLAUDE.md","sha256":"<from agents_file>"}
{"type":"agents_ignore","request_id":"c","action":"list"}
{"type":"agents_ignore","request_id":"d","action":"add","key":"<key of a cron line from agents_job>"}
```

- `projects` is optional. More than 50, a path that is not full and clean, `/`, the home folder or one above it,
  a place for keys (also through a link), a link, or a folder that cannot be read refuses the whole request.
- One `agents_file` per file comes first, then `agents_scan_done` with `files`, `kept`, `high`, `medium`, `low`
  (findings), `not_checked`, `truncated`, `cancelled`, `rules_version`, `jobs` and `jobs_not_checked`. `notes` says when the keep list could
  not be read; then nothing is hidden. Show `display_path`; use `path` only to act on the file.
- A file read behind a link has `display_real_path`; one listed only because an `@` line names it has `imported_by`. Both are only shown. Such a file is refused for text (`linked`), and an imported one for a move (`imported`).
- A plugin file whose marketplace copies have the same content has `display_also_at`, the places of the copies. They are not listed again. Only shown. Off now: the data names no place of the marketplace copies.
- After the files comes one `agents_job` per job that runs by itself: `kind` (`hook`, `task`, `launchd`, `cron`),
  `agent`, `path`, `display_path`, `sha256`, `key` (cron only, which has no path), `when`, `command` (masked),
  `starts_agent`, `starts_script`, `kept`, `unreadable`, `error_kind` and `findings`. A finding with `in_file` is
  already in its file's findings, so the counts leave it out. A job that could not be read, or whose command could
  not be split, makes the check not complete. `truncated` means that there were too many files, folders or jobs, a
  folder was too deep, or the check took too long. One scan sends at most 20000 files and 5000 jobs.
- With `"access": true` in the request, one `agents_access` per agent comes before `agents_scan_done`, also for a stopped scan: `agent`, `servers`
  (`name`, `program` or `host`, `file`, `scope`, `off`), `hooks` (`file`, `scope`, `count`, `events`, `unknown`),
  `permissions` (`permission`: `commands`, `edits`, `network`, `sandbox`; `answer`: `yes`, `no`, `unknown`;
  `default`, `file`, `scope`, `profile`), `settings` (`file`, `scope`, `allow`, `ask`, `deny`, `trusted_projects`,
  `skips_warning`), `not_read` (files) and `cut`. A server, hook or permission of a file with a finding has `finding`
  with `id` and `level`. `file` is a display path. What is read and what `unknown` means: `core/agentcheck/README.md`.
- Every shown string but an excerpt is cut at 300 characters, a job's `command` at 1000. `path`, `sha256` and `key` are never cut.
- Without usable rules the answer is an error with the code `agents_rules_missing` and no `agents_scan_done`.
- `agents_scan_done` also has what a client watches to check again soon after a change: `watch` (folders, none
  inside another, at most 256), `watch_files` (places directly in the home, which is never watched as a folder), `watch_cut` (there were more folders) and `watch_match` with `home` (full patterns of the places),
  `projects`, `inside` (patterns that hold at any depth of a project) and `skip` (folder names a project walk
  leaves out). A client counts a changed path only when a pattern fits it, so session history starts no check.
- A second scan while one runs is `busy`. `cancel` stops it; the done event then has `cancelled`.
- `add` takes only a file that the last finished scan listed with that hash and a finding, and that was fully
  checked. A launchd job is added the same way, by its `path` and `sha256`; a cron line by `key` alone. A hook or a
  task is kept through its file, also when only the job has a finding. A request with both a key and a path or hash is refused. `remove` takes any entry.
  The answer is `agents_ignore_done` with `entries`, each with `path`, `display_path` and `sha256`, or with `key`.

Moving a flagged file to the Trash takes a plan and a run (`core/agentcheck/act` does both):

```json
{"type":"agents_plan","request_id":"e","path":"/Users/me/code/app/AGENTS.md","sha256":"<from agents_file>"}
{"type":"agents_execute","request_id":"f","plan_id":"<from agents_plan_ready>","dry_run":true}
```

- `agents_plan` takes only a file of the last finished scan with that hash. It answers `agents_plan_ready`
  (`plan_id`, `display_path`, `agent`, `size`, `modified`) or `agents_plan_refused` (`reason`, `detail`). While the
  keep list cannot be read every plan is refused (`keep-list`). Files ending in `.json`, `.jsonc` or `.toml` are
  never moved.
- `agents_execute` answers `agents_execute_done` with `state` (`trashed`, `would_move`, `refused`, `failed`),
  `reason` and `detail`. `dry_run` must be given. A dry run moves nothing and leaves the plan.
- There is one plan. A new scan, a new `agents_plan` or a Keep of that file drops it. Both requests are `busy`
  during a scan. A file that was moved can no longer be planned or kept.

The text of one file, masked, for the window's second opinion from the on-device model:

```json
{"type":"agents_text","request_id":"g","path":"/Users/me/code/app/AGENTS.md","sha256":"<from agents_file>"}
```

- It takes only a file of the last finished scan with that hash: a memory, instruction, prompt or task file, not kept,
  read as a whole, at most 256 KiB. It is `busy` during a scan.
- It answers `agents_text_ready` (`display_path`, `text`, `lines`) or `agents_text_refused` (`reason`, `detail`) with
  `not-scanned`, `changed`, `too-large`, `kind`, `kept`, `unreadable` or `partly-checked`.
- The text goes into no log. The longest answer is about 2 MiB, below the 8 MiB the app takes.
- The command line has no such action.

## Agent log

The log of what AI agents did (`core/agentlog/store`), in the person's support folder. The engine answers as the
person. Nothing of it goes to the root helper, whose operations are a separate list in `core/helper`, and an
engine that runs as root refuses with `agentlog-as-root`. An unknown field is `bad-request`. `hello` lists the
capability `agentlog`; an engine without it has no such request.

```json
{"type":"agentlog_set","request_id":"1","on":true,"keep":"everything"}
{"type":"agentlog_list","request_id":"2","limit":50,"kind":"command","result":"failed"}
{"type":"agentlog_entries","request_id":"3","action":"claude-code:s1:c2","limit":200}
{"type":"agentlog_watch","request_id":"4"}
{"type":"cancel","request_id":"5","target":"4"}
```

| Request | Fields | Answer |
|---|---|---|
| `agentlog_state` | none | `agentlog_state`: `on`, `keep`, `since`, `damaged`, `size`, `limit`, `no_room`, `full`, `last_run`, `agents` (`name`, `last`, `unreadable`, `error`), `gaps` (`from`, `to`), `readable` |
| `agentlog_set` | `on` and `keep` (`everything` or `actions`), both needed | the new `agentlog_state` |
| `agentlog_clear` | none | the new `agentlog_state` |
| `agentlog_list` | filter, `limit` 1 to 200, `page` | `actions` newest first, `more`; on the last part `next`, `cut` (the text search ran out of time), `unreadable` |
| `agentlog_entries` | `session` or `action`, `agent`, `limit`, `page` | `entries` oldest first, `more`; on the last part `next` |
| `agentlog_usage` | `session`, `limit` 1 to 200, `agent`, `page` | `usages` oldest first (`id`, `model`, `start`, `end`, `input`, `cache_read`, `cache_write`, `output`, `window`, `cost` when the model has a price), `more`; on the last part `next`, `prices_read_on` |
| `agentlog_sessions` | filter; `runs`, and with it `limit` 1 to 200, `page` | `sessions`: `agent`, `session`, `parent_session`, `project`, `first`, `last`, `kinds`, `results`, `tokens`, `models`; `more`; on the last part `tokens_since`, `prices_read_on`. With `runs` see below |
| `agentlog_activity` | none | `agents`: `agent`, `last`, `today` (in the Mac's time zone), `marked` and `high` (the actions of today that need a look, and those with a high mark), `open`, `tokens` and `models` of today; and `tokens_since`, `prices_read_on`. `last` is absent for an agent with tokens and no action |
| `agentlog_export` | filter, `format` (`json` or `text`), `path` | `agentlog_exported` with `count` |

The filter is `agent` (a name from `readable`), `project`, `session`, `kind`, `result`, `from`, `to` (RFC 3339),
`text`, `in_entries` and `needs_look`. `from` is included, `to` is not. An action that needs a look carries `look`, a
list of `rule`, `high` and `why` ([rules](../agentlog/look/README.md)), in lists, changes and activity.

`tokens` is `input`, `cache_read`, `cache_write`, `output`, `calls`, `cost` (dollars at API prices, of the calls with a
price), `unpriced` and `recorded`; `recorded` false means not recorded, not zero. `models` is the same for each
`model`.

**The list with runs.** `agentlog_sessions` with `"runs":true` gives each run once, by page, the one with the latest
line first. A helper is counted in the session that started it
([rules](../agentlog/store/README.md#the-list-of-sessions)). Each row has also `title`, `state` (`working` or
`ended`), `helpers`, `failed`, `marked`, `high` and `shape` (`model`, `commands`, `files`, `look`: 40 digits each);
the last part has `next` when there are older ones. `text` searches title and project, at most 200 characters, and
`in_entries` is not taken. Without `runs` the answer is whole and `limit` and `page` are refused.

```json
{"type":"agentlog_sessions","request_id":"5","runs":true,"limit":50,"needs_look":true}
```

`agentlog_clear` asks nothing. The check of the owner (Touch ID or password) is the window's, before it sends it.

**Parts.** The window reads lines of at most 8 MiB, and a page of 200 full entries is larger. `agentlog_list`,
`agentlog_entries` and `agentlog_sessions` therefore answer with one or more events of about 1 MiB at most.
`more` is true on all but the last.

**Export** writes as `fw_list_export` does: to a new file beside `path`, renamed over it only when `path` is
absent or a regular file. The file is 0600. A path inside the log's folder is refused.

**Watch.** One per engine; a second is `busy`. It collects at once and every 2 seconds, and after a minute with no
change every 10 seconds until the next change. `agentlog_set` and `agentlog_clear` of this engine wake it. It
ends with the error `cancelled` on `cancel` and when the engine ends. Its events carry its `request_id`:

| Event | Content |
|---|---|
| `agentlog_progress` | Only for the collection that starts a run of `on`, at most 4 a second: `agent`, `files_done`, `files_total`, `bytes_done`, `bytes_total` |
| `agentlog_watch` | `state`: `on`, `off` or `busy` (another collector runs), and `error`. Sent when either changes. On `on` or `busy` the window lists |
| `agentlog_changes` | `actions`, new or ended (the `id` says which); `sessions` (`agent`, `session`, `parent_session`): those something was written for, also words and calls of a model; and `reset`: the log was cleared, drop what is shown; and `programs` (only when true): programs of an agent started, ended or reached a new host. It names no session: matching them costs too much for every 2 seconds, so a page that shows programs asks again |
| `agentlog_activity` | As the request, when it changed |

`{"type":"agent_watch_looking","request_id":"5","looking":true}` says that the window shows the live page; it is
answered with the same type. A yes holds for 30 seconds, so the window says it again while the page is shown, and
`false` when it leaves. Without it the watch reads at the same pace, so warnings and paused agents are found as
before, and `agentlog_activity` and the telling of changed files come at most every 15 seconds, the figures every
60 seconds once nothing has changed for a minute.

**Programs.** While the log is on, the watch also reads the list of processes every 2 seconds, also while its
passes are 10 seconds apart, and stores what belongs to an agent
([rules](../agentlog/store/README.md#programs)). Each read runs apart, so a `cancel` does not wait for it. While the
log is off or `busy` nothing is read. Turning off and Clear drop what was seen; after Clear the programs that run are
recorded anew. A read that fails is told once, as `agentlog_watch` with `error`. Host names are those the root helper
named in `net_snapshot` and `net_live` replies of this engine; no name server is asked.

While the log is off no agent's file is read. An error of a pass is told once, and taken back by an
`agentlog_watch` event with no `error`.
While the log is off, what is stored still leaves by age: at the first request of an engine and once an hour of
a watch.

### One session

```json
{"type":"agentlog_programs","request_id":"9","agent":"Claude Code","session":"s1"}
```

`agentlog_programs` takes `agent`, `session`, `from` and `to` (RFC 3339, by the start of a program; the parents of a
chosen one come too). Every part has `programs`, `hosts`, `source` and `more`; the programs come first, then the
hosts, in parts of about 1 MiB. `source` says how the programs were found: `monitor` (the monitor was heard for the
whole session), `both` (for a part of it) or `list` (by reading the list of processes, which misses a program that
ends between two reads).

| Field | Content |
|---|---|
| `programs` | parents first, then by start: `id`, `parent`, `name`, `path`, `args`, `folder`, `pid`, `start`, `end`, `running`, `end_unknown`, `early` (ran before the watch), `agent`, `action` (the id of the action that explains it), `unlogged`, `shared` (session ids), `masked`, `cut`, `hosts` (`host`, `address`, `port`, `proto`, `first`, `last`), `more_hosts`. Absent when empty or false |
| `hosts` | each host of the session once: `host`, `address`, `port`, `proto`, `first`, `last`, `programs` (how many) |
| `since` | on the last part: when watching began, only when after the start of the session |
| `monitor_since` | on the last part, only with `both`: from when the monitor was heard without a loss to the end of the session. Absent when there was a loss before the end |
| `left_out` | on the last part: programs that were not recorded |
| `cut` | on the last part: more than 5,000 programs, the oldest are left out |

All six take `agent` and `session`, both needed. `from` and `to` are RFC 3339 times with years 1971 to 2200.
The rules of helpers, groups, state and joined marks are in [the store](../agentlog/store/README.md#one-session).

| Request | Fields |
|---|---|
| `agentlog_session` | `from`, `to` |
| `agentlog_lanes` | `from`, `to` |
| `agentlog_steps` | `limit` 1 to 200 (needed), `page`, `from`, `to`, `kinds` (`request`, `answer`, `thought`, `command`, `file_read`, `file_change`, `web`, `tool_server`, `helper_agent`, `question`, `other`), `failed`, `look`, `text` (at most 200 characters), `in_output`, `helpers`, `path` |
| `agentlog_step` | `id` (needed) |
| `agentlog_files` | `from`, `to` |
| `agentlog_context` | `from`, `to` |

Refused with `bad-request`: a missing or unknown agent or session (`the session is not in the log`), an unknown
step (`the step is not in the log`), an unknown kind, a `text` over 200 characters, a wrong `page`, `from` not
before `to`.

A `?` marks a field that is absent when empty. Times are RFC 3339 in UTC. `tokens` is `{input, cache_read,
cache_write, output, calls, cost, unpriced, recorded}`; `look` is a list of `{rule, high?, why}`.

```text
agentlog_session
{type, request_id, agent, session, parent_session?, title, version?, project?, first?, last?,
 state: "working"|"ended",
 figures: {actions, kinds: {<kind>: n}, results: {<result>: n}, marked, high, tokens,
           models?: [{model, ...tokens}], helpers, duration_ms},
 own: (as figures, the session without its helpers),
 tokens_since?, helpers_cut?,
 requests: [{id, start?, end?, text, actions, failed, marked, tokens}],
 helper_list?: [{session, title, state: "working"|"ended", start?, end?, actions, failed, marked, model?, tokens}],
 prices_read_on, more}

agentlog_files
{type, request_id,
 files: [{path, outside?, reads, changes, failed?, added, removed, at_least?, first?, last?, high?, marked?}],
 cut?, helpers_cut?, more}

agentlog_context
{type, request_id, calls,
 points: [{id, time?, used, window?, model?, compacted?}],
 recorded, more}

agentlog_lanes
{type, request_id,
 lanes: [{lane, marks: [{start?, end?, kind, result?, id, high?, n?}]}],
 helpers_cut?, more}

agentlog_steps
{type, request_id,
 steps: [{id, request_id, session?, kind, by?, tool?, time?, end?, result?, line, look?, cut?}],
 next?, cut?, more}

agentlog_step
{type, request_id,
 step: {id, request_id, session?, kind, by?, tool?, time?, end?, result?, refused_by?, folder?, version?,
        text, detail?, length, cut?, masked?,
        command?: {text, length, cut?, masked?},
        output?: {text, length, cut?, masked?},
        changes?: [{path, removed, added, length, cut?, masked?}], changes_left?,
        look?, tokens?: {model, input, cache_read, cache_write, output, cost?},
        previous?, next?}}
```

- `requests` in `agentlog_session` starts with the group of the empty `id` when it holds anything.
- `lanes` are `requests`, `model`, `commands`, `files`, `web`, `servers`, `helpers`, `look`, in this order. A mark
  without `end` is open. A mark without `start` has no time: it stands where it is in the list. The `id` of a mark
  is a request, a call of a model, an action, or in `helpers` the helper's session.
- `steps` are newest first. `session` is set for a helper's step. A `page` stays right while steps are added.
- `path` of `agentlog_files` is relative to the project of the session when it lies inside it, else whole with
  `outside`. `agentlog_steps` with `path` set to the project, `/` and `path` (or the outside path) gives that file's
  steps; add `helpers`, since the counts include them.
- `used` of a point is input, cache read and cache write together. `window` and `model` are on the first point and
  where they change: a point without them has those of the point before, so a change to an empty model or an
  unknown window cannot be seen. `calls` counts before thinning.
- `helper_list` has its own part, just before the last, with an empty `requests`. It is absent without helpers.
- `previous` and `next` are the older and the newer step of the same session or helper, without filters.
- The texts of one step are at most 1 MiB together and at most 100 changes; `cut` and `length` say what is left out.
- **Parts.** As above, `more` is true on all parts but the last. Of `agentlog_session` the earlier parts hold only
  `requests` or the `helper_list`; `agentlog_files` puts `cut` and `helpers_cut` on the last part, and every part
  of `agentlog_context` has `calls` and `recorded`. Of `agentlog_lanes` a lane can go on in the next part under the same name. `next`, `cut` and
  `helpers_cut` are on the last part.

## Following agents with the monitor

`agentlog_follow.go`. While the log is on and watched, the engine names the living agents (and those that ended in
the last 30 s) to the helper with `root_call` `agent_follow`, and keeps one `agent_events` poll open. Both go also in
the helper state `questions`; the app has to allow them.

- `agentlog_watch` state has `monitor`: `on`, `off` or `lost`.
- After a loss, or when the monitor or the helper leaves, the list of processes counts alone. The engine asks again
  after 5 s, doubling up to 5 minutes. A helper that comes back is asked at once.
- A batch of events that could not be stored is a loss too: the heard time begins again with the next answer.
- Off and Clear send an empty set and drop what an open poll brings. An engine that ends sends nothing: the set ends
  by itself in the helper.
- Files that programs changed are told as `programs: true` in `agentlog_changes`, at most every 2 seconds.

## Dependencies

- Uses `core/engine`, `core/agentcheck`, `core/datafile`, `core/dataindex` and the packages whose types it sends. See `go -C core list -deps ./serve`.
- Used by `core/cmd/preen`. The window is its client.

## Rules

- The check of agent files only reads. It never writes, moves or changes an agent file or a job. To read the cron
  table it runs `/usr/bin/crontab -l`; the tests give a table and folders of their own, and a test that would reach
  the real ones panics.
- No request names a path to remove. Removal is by session, item and plan ids.
- A plan expires and runs once.
- A wrong protocol number ends the conversation: every later request is refused.
- A request line has a size limit. A longer line is dropped.

## Test

```sh
go -C core test ./serve
go -C core test -count=1 -tags preentest ./serve
```

`./engine`, `./serve` and `./cmd/preen` write no test log (`testlog_test.go`), so Go keeps no result of them
and each tagged run is a real one. Go would otherwise read back millions of looked-up paths to key its cache.

## Not finished

- `serve` has no request that lists the monitor's findings or keeps one.


## Pause, Continue and Stop

`agentlog_pause`, `agentlog_continue` and `agentlog_stop` take `agent` and `session` and nothing else. They answer
while a collection runs. Rules: [core/agentlog/control](../agentlog/control/README.md).

```
{"type":"agentlog_pause","request_id":"1","agent":"Claude Code","session":"<id>"}
```

The answer is one `agentlog_control` event:

| Field | Meaning |
|---|---|
| `action` | `pause`, `continue` or `stop` |
| `state` | `paused`, `continued`, `stopped`, `partly` or `refused` |
| `reason` | With `refused`: `off`, `not_running`, `shared`, `unknown`, `busy` or `changed` |
| `sessions` | With `shared`: the sessions that fit |
| `counts` | `paused`, `continued`, `ended`, `forced`, `still_there`, `gone`, `spared`, `failed` |
| `names` | At most 50 programs: `name`, `pid`, `outcome`, `reason` (why spared: `preen`, `app`, `terminal`, `other_user`, `changed`) |
| `needs_fg` | The person has to type `fg` in the terminal of the agent |
| `incomplete` | New programs still came when the time ran out |
| `damaged` | The note of paused programs was damaged |

`agentlog_held` answers with `sessions`: `agent`, `session`, `title`, `project`, `since`, `programs` (noted) and
`alive` (still frozen), and `damaged`.

- `agentlog_session` has `control`: `{"pause": bool, "reason": "..."}`. The session is judged only when a process
  of the agent runs; else the reason is `off` or `not_running`. Its `state`, and that of a row of
  `agentlog_sessions` with `runs`, is `paused` while the session is held. An agent in `agentlog_activity` has
  `state` `paused` while one of its sessions is.
- While a watch runs, a change of the paused sessions is told as `agentlog_changes` with `held: true` and no
  actions, under the request id of the watch. Ask `agentlog_held` then.
- When the engine ends, what is paused stays paused, and the note keeps it.

## Cutting the network

`{"type":"agentlog_cut","request_id":"1","agent":"Claude Code","session":"s1"}` and `agentlog_uncut` answer with one
`agentlog_control`: `action` `cut` or `uncut`; `state` `cut`, `uncut`, `partly` or `refused`; `reason` `off`,
`not_running`, `shared`, `unknown`, `busy`, `no_helper` or `no_filter`; `counts.planned`, `counts.cut`,
`counts.spared`, `counts.failed` (refused by the helper).

`agentlog_cuts` answers with `available`, `reason` (`no_helper` or `no_filter`) and `cuts`: `agent`, `session`,
`title`, `project`, `since`, `programs`. The `control` of `agentlog_session` has `cut` (can be offered now) and
`is_cut`.

The helper is asked through the app (`root_call` with `net_cut`, `net_uncut`, `net_cuts`), also in the helper state
`questions`. While a session is cut a watch looks at most every 2 seconds. It sends `agentlog_changes` with
`"cut":true` when the cuts changed, and sends the programs again when it sees one that it did not give the helper.
One lock holds cut, uncut and resend, and a resend asks again whether the session is still cut.

## Holding the files of a session

No request carries a path. Rules: [core/agentlog/hold](../agentlog/hold/README.md).

```
{"type":"agentlog_hold_list","request_id":"1","agent":"Claude Code","session":"<id>"}
{"type":"agentlog_hold","request_id":"2","plan":"<plan>","ids":["<id>"],"apply":false}
```

`agentlog_hold_list` takes `agent` and `session`. It reads what is new in the agent files when no watch runs. It
answers in parts of about 1 MiB:

```text
{type: "agentlog_hold_list", request_id, more,
 files: [{id, path, name, size, state, kind, can, ticked, reason?, made?}],
 plan?, expires?, running?, cut?}          // on the last part
```

`state` is `made`, `perhaps`, `before`, `changed` or `gone`; `kind` is `program`, `script`, `startup` or `other`.
`running` says that a process of the session lives, so the agent can write again.

`agentlog_hold` takes `plan`, `ids` (1 to 500) and `apply`, all needed. With `apply` false it answers what would
happen.

```text
{type: "agentlog_hold", request_id, dry_run,
 moved: [{id, path, quarantine_id?, line?}],
 failed: [{id, reason, line?}],
 loaded_maybe}                             // a startup item was held
```

Refused with `bad-request`: an unknown or old plan, an id that is not of the list (nothing moves), a plan that
already ran, the log off or cleared since the list. `busy` while a Protection scan or run goes on. Eight lists are
kept.

`protect_quarantine` gives such an entry an `origin`: `{kind: "agent", agent, session}`. `protect_restore` puts it
back.
