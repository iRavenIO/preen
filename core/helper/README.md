# core/helper

The request handler of `preen-helper`, the program that launchd runs as root for Preen. It decodes each
message, checks who sent it and calls the root engine. The program itself is `core/cmd/preen-helper`.

The handler is Go. The transport hands it bytes and a peer: who sent them, as macOS says. A release build uses
XPC. A build with the tag `preentest` uses a pipe inside the process.

## Contents

| Path | What it does |
|---|---|
| `core/helper/proto.go` | The app's operations, their fields, bounds and error codes |
| `core/helper/handler.go` | Gates, the one scan or run at a time, and who owns which id |
| `core/helper/engine.go` | What the handler needs of the root engine |
| `core/helper/wire.go` | The shapes of the replies and events. An item of a plug-in also has `label`, `kind`, `version`, `identifier` and `developer` |
| `core/helper/protect.go` | Protection scans, plans, runs and the helper's quarantine |
| `core/helper/monitor.go` | The monitor's service: its operations and decoder |
| `core/helper/monitorcheck.go` | The queue that checks files for the monitor |
| `core/helper/monitorheld.go` | Held and kept files, and the table sent to the monitor |
| `core/helper/monitorstops.go` | Refusals and early starts the monitor tells of, and the look for gone files |
| `core/helper/monitorstore.go` | The listed findings, kept across a restart |
| `core/helper/monitormoved.go` | Held files that moved. A moved file is hashed again when its path, device, number, size, change time or listed hash changed, after one minute, and always on a volume that is not APFS or HFS+. One file is read at a time, only while the client is there, and none above 256 MiB |
| `core/helper/follow.go`, `core/helper/followwire.go` | What the monitor tells of the agents of a person, and the check of its events |
| `core/helper/netcut.go`, `core/helper/netcutstore.go`, `core/helper/netcutfilter.go` | Whose network is cut, its file, and the messages to the filter |
| `core/helper/netfilterask.go` | The questions of strict mode |
| `core/helper/netfilter.go` | The network filter's service: the hub, its connection and the pushes |
| `core/helper/netfeed.go` | The filter's records into the network history |
| `core/helper/netfilterwire.go` | The messages of the filter: its decoder, and the rule table it gets |
| `core/helper/fw.go` | The firewall operations, and what the filter makes of a rule with an app |
| `core/helper/datainstall.go` | New data files: the parts, the temporary file, the install |
| `core/helper/net.go`, `core/helper/nethist.go` | Connections now, and the network history |
| `core/helper/access.go` | Whether the helper has Full Disk Access |
| `core/helper/floor.go` | The handler's view of the floor package |
| `core/helper/idle.go` | When the helper may exit |
| `core/helper/listener.go`, `core/helper/xpc_darwin.go`, `core/helper/xpc_darwin.c` | The transport and the XPC listener |
| `core/helper/requirement.go` | Service names and the code signature a client must have |
| `core/helper/floor/` | The highest build the helper has run, kept in a file only root can write |
| `core/helper/fwlists/` | Loads the built-in firewall lists |
| `core/helper/testdata/` | Data of the tests |
| `*_test.go` | The tests; `pipe_test_tag.go` is the pipe transport |

## Three services

| Service | Who may connect |
|---|---|
| `dev.koushamad.preen.helper` | The app `dev.koushamad.preen`, for a person who is an administrator |
| `dev.koushamad.preen.helper.monitor` | The monitor `dev.koushamad.preen.monitor`, running as root |
| `dev.koushamad.preen.helper.network` | The network filter `dev.koushamad.preen.network`, running as root |

Every client must be signed with Developer ID by the helper's own team, at a build not below the floor. Each
service has its own decoder. The operations of one service do not exist on another.

- A connection is not checked before its first message. At most 64 that sent nothing are kept for one user; one more
  ends the oldest.
- At most 8 MiB is on its way to one client. A further push waits until there is room or the connection ends.
- When macOS ends a listener, the helper's listener returns an error.

## Operations of the app

A request is one JSON object with `op`, for example `{"op":"hello","id":"1"}`. A field that the operation does
not take is an error, and so is a key given twice at any depth. Every operation but `hello` needs a build not older
than the floor. Every operation needs an administrator, except `hello` and the ones marked below.

`exit` answers `busy` while a scan, run or firewall change goes on, while a timed rule waits for its end and while
something is cut. After an `ok` no scan, run, firewall change or cut starts.

A `cancel` that arrived before its request, or a closed connection, also stops the operations that cannot be stopped
once they run: the firewall changes, `btm_reset` and `data_end`. The answer is `cancelled`.

| Operations | What they do |
|---|---|
| `hello`, `exit` | Greet; ask an idle helper to exit |
| `scan`, `plan`, `execute`, `cancel` | Scan as root, plan, run, stop |
| `moves`, `restore`, `finish` | What root moved to the Trash; put it back; finish a move that stopped |
| `free`, `btm_reset` | Empty the file cache; reset macOS's list of background items |
| `wifi_forget` | Forget remembered Wi-Fi networks |
| `maintenance_run`, `snapshots_delete` | Flush the DNS cache or reindex Spotlight; delete local snapshots |
| `startup`, `startup_change` | List and change startup items |
| `read` | Decoded and checked, then answered with `unsupported` |
| `protect_scan`, `protect_plan`, `protect_execute` | Look for harmful files as root and act on them |
| `protect_quarantine`, `protect_restore` | The helper's quarantine. A list holds at most 10,000 entries and says in `more` how many it left out |
| `net_snapshot`, `net_live`, `net_history`, `net_history_clear` | Connections and their history |
| `net_cut`, `net_uncut`, `net_cuts` | The network of an agent session, see [Cut networks](#cut-networks). No administrator is needed |
| `agent_follow`, `agent_events` | What the agents of the person start, see [Following agents](#following-agents). No administrator is needed |
| `net_history_record` | "Record network history" on or off, for every account. An administrator only. `net_live` says `record`: `on`, `off` or `unknown` |
| `fw_list`, `fw_change`, `fw_enable`, `fw_lists` | Firewall rules and built-in lists |
| `fw_list_add`, `fw_list_remove`, `fw_list_names` | A person's own lists |
| `fw_category`, `fw_log`, `fw_rule_set` | Categories, blocked requests, the rule set |
| `fw_strict` | Strict mode `on` or off. An administrator only |
| `fw_asks`, `fw_answer` | The open questions of strict mode and their answer. The person at the screen. No administrator is needed |
| `data_begin`, `data_part`, `data_end`, `data_abort` | A new data file, see [New data files](#new-data-files). An administrator only |
| `monitor_status`, `monitor_found` | The monitor's state and what its checks found |
| `monitor_keep`, `monitor_unkeep`, `monitor_session` | Keep a finding, take that back, or plan it |
| `monitor_forget` | Take a moved file off the list |

`wifi_forget` takes a `device` and up to 100 `networks`, each the exact name in base64, for example
`{"op":"wifi_forget","id":"1","device":"en1","networks":["Q2FmZQ=="]}`. The engine checks the device and the
names again, reads the list itself and takes only names in it (see `core/wifi`). The answer `wifi_forget_done`
holds one state for each name, in the order asked: `gone`, `still_there`, `not_listed`, `in_use` or `unknown`.
The log of operations gets the count asked and the count gone. It never gets a network name, on purpose: a name
tells where a person was. No answer and no error holds one either. A `cancel` or a client that goes: the removal that runs is left to end, and no further network is
removed.

`maintenance_run` takes a `task`, `dns` or `spotlight`, for example
`{"op":"maintenance_run","id":"2","task":"dns"}`. `launch-services` is refused: as root it would rebuild the list
of root. The answer `maintenance_done` holds a `state` (`done`, `failed`, `refused` or `unknown`) and, when
Spotlight is off, the `reason` `spotlight-off`. `snapshots_delete` takes 1 to 50 `dates`, each `YYYY-MM-DD-HHMMSS`,
a real date and named once, for example `{"op":"snapshots_delete","id":"3","dates":["2026-01-01-000001"]}`. The
engine reads the list itself and deletes only dates in it. The answer `snapshots_delete_done` holds one state for
each date: `gone`, `still_there`, `not_listed` or `unknown`. Neither operation takes a command, a path or an
option. Both take the slot of a scan or run, so one task runs at a time. After a `cancel`, or when the client goes,
a tool that has started is left to end within its time limit, and no further one starts. A date that was not
reached is `still_there`. A
`cancel` that arrives before the request it names is kept, and that request starts nothing. A task takes at most 90 seconds. A
deletion of 50 snapshots takes at most 101 minutes: 2 minutes each, and 30 seconds for each of the two lists.
The log gets the task or the dates.

## New data files

The app brings a newer file of a firewall list (`blocklist-<id>`), of a geo table (`geocity`, `geoip`,
`geomap`, `geoshapes`) or of `malware`. The bytes come in
parts, because a message holds 64 KiB. `hello` lists the capability `data` when the helper takes them.

| Request | Reply |
|---|---|
| `{"op":"data_begin","kind":"malware","size":40000,"sha256":"<64 hex digits>"}` | `{"type":"data_begun","token":"<32 hex digits>"}` |
| `{"op":"data_part","token":"...","index":0,"bytes":"<base64>"}` | `{"type":"data_part","index":0}` |
| `{"op":"data_end","token":"..."}` | `{"type":"data_installed","kind":"malware","version":7,"loaded":true}` |
| `{"op":"data_abort","token":"..."}` | `{"type":"ok"}` |

- A part has 1 to 32,768 bytes. The parts come in order from 0. A wrong index, more or fewer bytes than announced, or
  a wrong sum ends the transfer.
- A list has at most 8 MiB and 128 KiB, the other kinds 257 MiB. More is `too-large`.
- One transfer at a time (`busy`). It belongs to its connection, and ends with it or after 60 seconds without a part.
  A token that is not of this connection is `unknown-transfer`.
- The bytes wait in a new file of mode 0600 in `Library/Application Support/Preen/incoming` of root's home. It is
  removed at every end and at the helper's start.
- `datafile.Install` checks signature, kind, content and version. The codes of a refusal are its words:
  `bad-signature`, `not-newer`, `wrong-kind`, `too-new`, `too-large`, `bad-format`, `bad-entry`.
- The kind `preen` is the package of a newer Preen (`hello` lists `self-update`; at most 512 MiB). `data_end` checks it
  and answers `{"type":"preen_updating","version":"0.19.0"}`, or an error with the word of `core/selfupdate`. The
  install runs after the answer and holds the slot of a scan or run. Each step is in the record as `self-update`.
- For every other kind `data_end` takes the slot of a firewall change. After `busy` the transfer is still there.
- A new `geoip`, `geomap` or `geoshapes` is read again at once. When a country rule or a geography list is on, a new
  `geoip` is set in pf at once, with no restart.
- `net_live` and `net_history` say `geo_data`: whether the helper has the country table.
- The helper judges a file's oldest Preen by the X.Y.Z linked into it, not by its build number.
- A country rule without the country table has `enforced` false and the reason "Waiting for data. Sign in to get
  it." A list that is on without its data has `available` false and the same words in `reason`.
- `loaded` is false when the running parts still use the earlier data; `problem` says so in words.
- Root's log gets a line `data-install` before and after. Without the first nothing is installed.

## Operations of the monitor

| Operation | What it does |
|---|---|
| `monitor_hello` | First request. The answer names Preen's own team and identifiers |
| `monitor_state` | What the monitor says of itself |
| `monitor_check` | Judge a program that waits to start |
| `monitor_changed` | A file was written, or a folder moved in. `program` true: check it wherever it lies |
| `monitor_stopped` | A start or open was denied. `by` "team" or "cdhash" with `value` names the rule; "file" or absent means the file |
| `monitor_started` | A program ran before its check ended |

## The checks of changed files

- A change is checked in the places of the full scan, not in the two quarantine folders. With
  `{"op":"monitor_changed","path":"/Users/someone/bin/tool","program":true}` the place is not asked. The app's
  service does not take this field.
- Four programs are checked at once, so that one large file does not hold the others.
- A file that changed during its check is checked again with its new identity, three times in all.
- A folder that moved in has its plain files checked, found without following a link, up to 1,000 entries. An
  app bundle has its own limit of 20,000; after the first 1,000 only its files with an execute bit are checked.
- A remembered harmful verdict for a changed file lists it at its path.
- A program whose check ends unknown, or finds the waiting list full, is not counted then: the monitor sends it
  again as a changed file, and the end of that check counts.
- Counted as not checked: a file that cannot be opened or read, a file that kept changing, a folder that was not
  looked at whole, and what did not fit in the queue. A file or folder that is gone, a link, a socket, a pipe or
  a device is not counted.

## The list of findings

- A refusal for a file that is not listed puts it on the list: the file is checked again at the path. For a
  refusal by signer the rule must be in the rules in force.
- An entry goes with its file (device and inode). When the file is found at another path and nothing of it is
  left at the old one, the entry keeps its id, choice and counts, and a kept file stays kept under the new path.
- A held file that left its path and is still there under another name, outside Preen's quarantines
  (`/.vol` says so; a quarantine is the helper's, or the one in the home of the account that owns that home), stays listed with that path and is marked moved. `monitor_found` gives it only with
  `"moved":true`, as `"moved":true` on the item. `path` stays the path it was found at; `moved_to`
  is its present path, read when the list is asked for and left out when it is not known, when the file is above
  256 MiB, or when the file there no longer has the size and hash of the finding. `monitor_keep` releases it and is written to the keep list when the
  file is found again; `monitor_forget` takes it off the list and releases nothing. `monitor_unkeep` and
  `monitor_session` answer `changed`.
- Any other entry whose file is not at its path is remembered for 10 minutes, at most 500, and saved. It is not shown
  and not counted. It ends when the file is found again or is clean. Another file at the old path gets nothing
  of it.
- A listed file that a check calls clean is released.
- `monitor_started` marks an entry `started`, and the mark stays with the file whatever changes in it. It never
  makes an entry without a harmful answer of a check.
- `monitor_keep` names what was shown, for example
  `{"op":"monitor_keep","finding":"<id>","sha256":"<hex or empty>","group":"malware"}`. Anything else is
  answered with `changed`.
- The last 64 versions of a listed file are remembered for release.
- The list has 500 entries. What does not fit is still held, up to 10,000 versions, and counted in `more`.
  `monitor_found` also counts there what does not fit in one message, giving the newest, and the saved
  findings not judged yet.
- On `monitor_status`, at most every 10 seconds, listed files that are gone leave the list, and changed ones are
  checked again. The monitor gets no release for a gone file: a moved file keeps its identity and must stay
  held. `monitor_found` does the same, and looks at up to 500 of the files beyond the list, going round.
- Entries that wait for a choice are saved in `Library/Application Support/Preen/monitor-held.json` of root's
  home (mode 0600, atomic, no link followed), up to 1,000: the list, what waits and what was dropped lately. A
  write that failed is tried again every minute. After a restart each is checked again before it is held. A file
  that moved meanwhile is held only when it still has the size and hash of the finding. One that
  cannot be judged is tried again on the look, 30 times in all, then at new rules. A saved id goes only to the
  same device and inode. A file that cannot be used is logged, taken as empty and written new at the next change.

## The network filter

The other side is `app/Sources/PreenFilterCore`, which fixes every name and bound.

### Transport

- One XPC connection to `dev.koushamad.preen.helper.network`. Each message is a dictionary with one data value,
  `json`: one JSON object of at most 64 KiB.
- The filter sends without asking for an XPC reply. Its messages have no `id`.
- Every answer and push arrives as an event on the connection. The filter gives each to
  `FilterEngine.receive`, in the order of arrival.
- On each new connection the filter sends `filter_hello` first and waits for the `filter_hello` answer before
  it sends anything else. It makes one `filter_hello` for each connection.
- The helper then sends the rules. `FilterEngine` answers the greeting with `filter_state`, and sends another
  one when it has taken a table. The first `filter_state` of a connection counts for the state only, never for
  which rules the filter holds. So the filter must send that greeting state on every connection.
- The helper takes the messages of one filter connection one after another, in the order they came
  (`FilterConn.InOrder`). The messages of the app and of the monitor are handled side by side.
- When the connection is lost the filter connects again and starts with `filter_hello`.

### Messages

| From the filter | Fields | Answer |
|---|---|---|
| `filter_hello` | `protocol` 1, `build` | `filter_hello` with `team` and `identifiers`, then `filter_rules` |
| `filter_state` | `state` `on` or `fault`, `rules` (generation in use) | None; maybe the rules again |
| `filter_ask` | A question | None, or `error` when it is not kept |
| `filter_ask_end` | `question` | None |
| `filter_records` | `batch`, `records` (at most 200), `dropped` | `filter_records_ok` with `batch`, or `error` |

`address` may be empty: a flow can name a host whose address is not known yet. A message that is not fully
right is refused whole with `error`. The filter drops a batch refused with `bad-request` and counts it. `testdata/filter_from_helper.jsonl` and
`testdata/filter_from_filter.jsonl` hold one of each; the tests of both sides read them.

The helper also sends `filter_present` with `present`, and `filter_answer` with `question` and `answer`
(`allow` or `block`).

### Rules of the table

- It holds the firewall rules that name an app, are on and are of kind `app`, `port`, `ip` or `range`. It is
  empty while the firewall is off. `strict` is true only while the firewall is on and strict mode is on. `ask`
  is true when, besides, somebody is there to be asked.
- The generation starts at a random number below 2^48 in each helper and grows when the table's content changes,
  so that what a filter says of an earlier helper's table is not taken for this one. A table goes in parts, `last` on the final one.
- A table of more than 10,000 rules or 4 MiB is not sent. The log says so, and the state is `no-rules`.
- A filter that reports `on` with another generation gets the table again: at most once in 5 seconds and 3
  times for one generation. A request that comes too soon is put off until the 5 seconds are over.
- A filter in `fault` gets nothing until the rules change or it connects again.
- A new connection takes the place of the one before it.

### Strict mode and its questions

- `fw_strict` `{"on":true}` is refused with `filter-off` while the filter is not `on` with the current rules.
  Off always works. The setting is kept in the firewall's rule file. `fw_state` says `strict`: true or false.
  A helper built before strict mode refuses a rule file that says `strict`; the release floor keeps such a
  helper from acting.
- "Somebody is there" means: the person who owns `/dev/console` (not root) sent `fw_asks` in the last 3
  seconds. A change of that person ends it. The filter hears each change once, in the next table or in
  `filter_present`. While it holds, the hub repeats `filter_present` true every 5 seconds: the filter ends it by
  itself 15 seconds after the last word.
- A question has a `direction`, `out` or `in`. `port` is that of the far end for `out`, of this Mac for `in`.
- An allow rule of an app without a team counts in the filter only for code by Apple. For a bundle id that is not
  Apple's (`com.apple.`), `fw_list` says it is not enforced and why.
- The hub keeps at most 256 questions, in memory. Each gets an id of its own, never used again while the helper
  lives. A question ends with `filter_ask_end`, its answer, 60 seconds, a filter that leaves or is replaced,
  nobody there, or strict mode off.
- A `filter_ask` that is not kept gets `error`: `unsupported` (strict mode off), `busy` (nobody there, or 256
  open) or `failed` (that number is open). Every error that answers a `filter_ask` has the field `question`, the
  filter's own number; no other error has it. The filter lets the flows of that question pass, keeps its records,
  and does not ask about that app and direction for 60 seconds.
- `fw_asks` `{}` answers `{"type":"fw_asks","strict":bool,"asks":[...]}`, oldest first. Each has `id`, `name`,
  `bundle_id`, `team`, `host`, `address`, `port`, `direction`, `country`, `country_name`, `can_always`, `seconds_left`.
  Anyone else than the person at the screen gets an empty list.
- `fw_answer` `{"question":id,"answer":"allow"}` or `"block"` answers `ok`. Errors: `gone` (ended or unknown),
  `not-at-screen`, `busy` (the filter reads nothing). It holds until the app quits, which the filter does.
  A rule for good is `fw_change`, which needs an administrator.
- `fw_asks` and `fw_answer` need a person and pass the release floor, but need no administrator.
- The log of the helper never holds a name, host or address of a question.

### Records into the history

`History` is the hub's `FilterRecordSink`. The hub calls `Feed(true)` while the filter is connected, was greeted
and says `on`. `Take` gives each record the app key, country and place a look would give it
(`netview.Filed`) and hands the batch to the recorder; `core/nethist/README.md` says what is stored. A blocked
record holds the rule's id in `blocked_rule`, or in `blocked_by` "your answer",
"strict mode, no answer" or "strict mode, too many questions". When the store fails the filter gets `error` and sends the batch
again. A batch equal to the last one taken, first on a new connection, is confirmed and not stored again.
Without a history the records are confirmed and dropped.

### What the window gets

`fw_state` has `filter`: `connected`, `state` (`off`, `on`, `fault`, `no-rules`) and `rules` (true when the
filter holds the table now in force). A rule with an app is enforced only when the filter is `on`, `rules` is
true and the table holds that rule as it now is.

## Cut networks

`netcut.go` keeps whose network is cut; `netcutstore.go` keeps it on disk; `netcutfilter.go` tells the filter.
Nothing here signals a process.

Who may ask: a signed Preen client and a person (as for `fw_asks`). No administrator, because a person may cut their
own programs. The user is that of the connection. A person sees and takes back only their own cuts.

| Request | Reply |
|---|---|
| `{"op":"net_cut","procs":[{"pid":100,"start":1700000000000000000}],"label":{"agent":"Claude Code","session":"s1"}}` | `{"type":"net_cut_done","processes":3,"refused":0}` |
| `{"op":"net_uncut","label":{"agent":"Claude Code","session":"s1"}}` | `{"type":"ok"}` |
| `{"op":"net_cuts"}` | `{"type":"net_cuts","filter":true,"cuts":[{"agent":"...","session":"...","since":1700000000,"processes":3}]}` |

`start` is in nanoseconds since 1970. One `net_cut` takes 1,000 processes; more requests add to the same label. There
are at most 64 labels and 16,384 processes a user, 4,096 processes a label and 65,536 in all. A request that does not
fit whole cuts nothing. Errors: `no-filter`, `too-large`.

Never taken: another person's process, another start, process 1, the helper, the client and what runs it, Preen's
bundle. A program in `/System/`, `/usr/libexec/`, `/usr/sbin/` or `/sbin/` is taken only when a program that is not of
the system is above it; alone it is a daemon of Apple's.

While something is cut the processes are read every 500 ms. Children join, also those of another user (`sudo` does not
get out), and also when their parent ended: each process carries the unique number of its parent. A label with no
living process ends. The helper does not idle out.

A record of a flow that a cut blocked keeps the agent's name in `blocked_agent` (at most 64 characters), so it can be
named after the cut ended. The name is kept only when every cut in force at that time was of the same agent, and not for
a time before the helper started or older than the 32 ended cuts it remembers.

A block up to 2 seconds after the end of a cut gets no other agent's name. An older helper does not show records that
hold `blocked_agent`; it does not delete them.

A process whose parent started and ended between two looks has no parent that is known. It is cut when:

- it is of the same user, started after the cut, and is in the process group or session of a member, also of an ended
  one. A group or session counts only while it holds nothing from outside the cut. An emptied one counts only for what
  started at most 1 s after it was seen empty, because the numbers are used again; or
- the monitor's tree has it under a root that is a member.

What can still get out: a program that at once leaves for a session of its own while no monitor follows. An orphan in
a group of its own is not cut by guess, because it can be the person's own work. A group that also holds a program from
outside the cut, such as the shell that started the agent, does not count. The groups are not saved, so after a restart
of the helper such an orphan is found only by what it was at the restart.

No program that Preen started is cut, nor what it starts.
The cuts are in `network-cuts.json` beside the monitor's findings (root, 0600, new file and rename, 16 MiB at most,
taken whole or not at all). After a write that failed the next try waits 30 seconds, and only the first failure
is logged. No `cut_check` waits for a write. Another start of the Mac (`kern.bootsessionuuid`) drops them.

The filter's messages. A filter that knows cuts sends `cuts_ready` after `filter_hello`; an older one never does, gets
nothing of this, and `net_cut` is then refused with `no-filter`. So is it while the filter is not `on`.

| Way | Message |
|---|---|
| filter | `{"op":"cuts_ready"}` |
| helper | `{"type":"cuts","revision":7,"part":0,"last":true,"procs":[{"pid":100,"version":5}]}`: the whole list, 1,000 a part, after `cuts_ready` and on every change, also empty |
| filter | `{"op":"cut_check","id":1,"pid":100,"version":5}` |
| helper | `{"type":"cut_answer","id":1,"pid":100,"version":5,"cut":true}` |
| helper | `{"type":"error","code":"busy","message":"too many checks","check":1}`: over 1,000 checks in a second |

`version` is the pid version of the audit token. `cut_check` looks at the process and up to 64 parents at once; unknown
or gone is `false`. For another version of the same number the process there now decides, so that an exec does not
take an open connection out of the cut. It writes no file: the next look saves. It does not wait behind `filter_records`, whose writing has
no fixed bound. A record of a blocked flow may say `"by":"cut"`.

## Following agents

`follow.go` routes what the Endpoint Security monitor tells to the person whose agent did it; `followwire.go` checks
the monitor's events. Root keeps it in memory only: nothing is written to disk or to the log.

### From the client

| Request | Reply |
|---|---|
| `{"op":"agent_follow","procs":[{"pid":100,"start":1700000000000000000}]}` | `{"type":"agent_follow_done","processes":1,"refused":0,"monitor":true}` |
| `{"op":"agent_events","after":0,"wait":20}` | `{"type":"agent_events","events":[...],"next":2,"dropped":0,"monitor":true,"since":1700000000000000000}` |

- `agent_follow` replaces the whole set of the caller's user. At most 256 processes, and an empty list ends the set.
  The same checks as `net_cut` apply. A root that is in the set already stays also after it ended. When the set
  changes, every living process below a root is followed too.
- A set names the agents that run. 30 s after an agent ended the engine does not name it any more, and what it left
  running is seen by the list of processes only.
- `agent_events` waits up to `wait` seconds (0 to 20). `after` is the `next` of the last reply and frees what was read.
  `since` is 0 when there is no set or no monitor. At most 4 polls of a person wait.
- A set that nobody polls for 60 s ends. The helper does not leave for idleness while a set exists.
- An event is as the monitor sent it, without `version`, `pversion`, `unique`, `parent_unique`. Every event has the
  `start` of its process, and an exec has `parent_start` when the parent is known.

### With the monitor

A monitor that can follow says `follow_ready` after `monitor_hello`. An older one is sent nothing.

    {"id":"f1","op":"follow_ready"}
    {"id":"f2","op":"agent_events","seq":1,"dropped":0,"events":[ ... ]}

`follow_ready` takes an optional `on`, which is `true` when absent. With `false` the monitor follows no more:
`monitor` is false, each followed person is told a loss, and the connection stays. `true` starts anew.

The helper answers each with `{"id":...,"type":"ok"}` and sends, on `follow_ready` and on each change of a set, also
empty, every living process of the trees:

    {"type":"follow","revision":1,"part":0,"last":true,"procs":[{"pid":100,"version":1}]}

A part holds at most 1,000 processes. The events:

| `kind` | Fields |
|---|---|
| `exec` | `pid`, `version`, `ppid`, `pversion`, `start`, `time`, `path`, `args`, `args_cut`; optional `folder`, `unique`, `parent_unique`, `uid` |
| `exit` | `pid`, `version`, `time`, `code` |
| `file` | `pid`, `version`, `time`, `op` (`create`, `modify`, `rename`, `delete`), `path`, `count`; `to` with `rename` only |

- Times are nanoseconds since 1970. `version` is the pid version of the audit token.
- `seq` starts at 1 on each connection and rises by 1. The monitor sends one message and waits for its `ok`, because
  the messages of this connection are not handled in order.
- `dropped` is what the monitor lost since its last message.
- At most 1,000 events a message, 64 arguments and 4 KB a program, 1,024 bytes a path, paths absolute and clean.
- One wrong `agent_events` is answered `bad-request` and ends following for that connection. The connection stays,
  so programs that start are still checked.
- `testdata/follow_from_monitor.jsonl` and `testdata/follow_from_helper.jsonl` hold the lines of both sides.
  `TestFollowSharedMessages` checks them; the tests of the monitor are to read them.

### Rules

- An event goes to a person only when the process is in that person's own tree: by the unique ids of a living
  process, else by the parent named by an earlier event. A process of another user is never told: `uid`, the effective
  user of an exec, says it also for one that ended. A process of root below the agent is told. What fits nobody is
  counted in `dropped` when one person is followed, and dropped without a word when more are.
- For each person: 2,000 events a second, and 10,000 events or 16 MiB waiting. More is dropped and counted in
  `dropped`. So is one loss when the processes cannot be read as a set begins.
- Of each process the last 8 versions are known.
- A gap in `seq` counts as a loss. When more than one person is followed, each is told a loss of at least 1 and not
  the monitor's count, which would tell one of another.

## Dependencies

- Uses `core/engine`, `core/root`, `core/firewall`, `core/datafile`, `core/records`, the `core/protect/` packages and the network packages.
  `go -C core list -deps ./helper` gives the whole list.
- Only `core/cmd/preen-helper` imports the handler. The command line imports `floor` and `fwlists` alone.

## Rules

- The helper never runs a command that a client hands it. A test refuses `os/exec` in these sources.
- The app never gives a path, also not for a new data file. It names things by ids that the helper made. The monitor gives paths of files to
  check, and the check reads them.
- No reply holds the content of a file.
- At most one scan or run goes on across all connections. The firewall has a slot of its own.
- A request over its bounds is refused and nothing runs.
- With nothing to do the helper exits. It stays while a monitor or a filter is connected or the history records.

## Test

Run from the root of the repository.

```sh
go -C core test -tags preentest ./helper/...
```

## Not finished

- `read` has no answer yet.
- No new data file has come over XPC from an installed app yet.
- No real monitor has connected yet.
- No network filter has connected: the extension is built and goes into a signed app when the profiles are
  given, but it has never run on a Mac.
- The three XPC services can only be proved with a helper installed by launchd.
