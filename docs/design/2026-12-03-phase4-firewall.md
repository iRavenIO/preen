# Phase 4: Firewall and strict mode

Date: 2026-12-03. Part of `docs/plans/2026-12-03-whole-system.md`, phase 4, with Kousha's answers 3 (Network
Extensions and System Extension are on for the App IDs, the Developer ID profiles are made) and 9 (until the
Network Extension is approved on this Mac, block with `pf`).

## 1. Two engines, one rule list

| | `pf` (now) | Network Extension filter (when approved) |
|---|---|---|
| Runs in | the root helper, through `pfctl` | a system extension inside Preen.app |
| Can block by | IP, range, port, protocol, direction, country (its ranges), domain (through names it learned) | all of those, plus the app, and the exact host name of each flow |
| Strict mode | no | yes |
| Approval | the helper's administrator approval | the person turns the extension on in System Settings |

The person keeps one rule list. When the extension runs, it enforces every rule and `pf` holds nothing.
Until then, `pf` enforces the rules it can, and each rule it cannot enforce (an app rule) shows a quiet line:
"Needs the network filter. Turn it on in Settings." The window says which engine is active.

## 2. Rules

A rule: action (`block` or `allow`), target, direction (`out`, `in`, `both`), and optional app.

| Target | Example |
|---|---|
| `domain` | `example.com` (the name and all subdomains) |
| `host` | `api.example.com` (only this name) |
| `ip` | `203.0.113.7`, `2001:db8::1` |
| `range` | `203.0.113.0/24` |
| `port` | `tcp 25`, `udp 1900-1910` |
| `country` | `RU` (all its ranges in the GeoIP table) |
| `app` | an app (by bundle id and Team ID) with no other target: keep it offline |

Order: an `allow` rule wins over a `block` rule of the same or wider target; otherwise a `block` matches.
Loopback and the local network are never blocked by a country or list rule. The helper's own traffic and
macOS's software update service are never blocked, so a rule can never cut Preen off from fixing itself.

**Built-in lists** (data kind `blocklist`, Preen's signed format): "Trackers and ads" and "Known malware
hosts", each off by default, each a domain list. The first files are built from public lists whose licence
allows it (to be picked with their licences in the data step; the build tool records the source and licence
in the file header). The list's name, size and source show in the window.

**Storage.** The rules live in the helper, in `/Library/Application Support/Preen/firewall.json` (root,
0600), with a copy for display returned by `fw_list`. A change goes through the helper with the phase 1
Touch ID check.

## 3. The `pf` engine

- Preen's rules sit in one anchor, `com.apple/250.Preen`, which the stock `/etc/pf.conf` already includes
  (`anchor "com.apple/*"`). Preen never edits `/etc/pf.conf` or any file under `/etc`.
- IPs, ranges and country ranges go into pf tables (`<preen_block>`, `<preen_allow>`, one per direction);
  ports are rules. Domain and host rules add the IPs the helper's name map learned for them (phase 3), and
  update the table as new answers arrive; the window says "Blocks the addresses seen so far".
- The anchor is loaded with `pfctl -a com.apple/250.Preen -f -` from a ruleset the helper writes itself
  from the rule list (never from client text), and tables with `pfctl -a ... -t ... -T replace -f -`.
- `pf` is enabled with `pfctl -E`, which returns a reference token the helper keeps; turning the firewall
  off flushes the anchor and releases the token with `pfctl -X <token>`, so other users of `pf` are left as
  they were.
- `pfctl` is run as `owner.Run` runs other tools: absolute path `/sbin/pfctl`, vetted as a sealed system
  binary (as `sfltool` in phase 1), fixed argument lists, empty environment, 10 second limit.
- On each start the helper reloads the anchor from the rule list. A failure is shown in the window in the
  warning look (the firewall failed and the Mac is not protected as the person set).

## 4. The Network Extension engine

- A system extension target `dev.koushamad.preen.network` (the filter App ID) with a
  `NEFilterDataProvider`. It is built with the SDK and signed with the Developer ID profile; the app asks
  macOS to activate it (`OSSystemExtensionRequest`) and to turn the filter on (`NEFilterManager`) only when
  the person presses "Turn on network filter" in Settings.
- The extension gets the rule list from the helper over its own fixed connection and decides each new flow:
  allow, block, or (strict mode) pause and ask.
- **Strict mode.** Each new flow of an app that has no rule waits; the menu bar panel shows "<app> wants to
  connect to <host> (<country>)" with Allow, Block and "Always" (which makes a rule). A flow waits at most
  60 seconds, then is blocked once and asked again next time. Apple's own processes and Preen are not asked.
- Built and signed in this phase; turning it on is a hand test (H-P4-2), because macOS asks the person.

## 5. Window

- **Firewall** screen: the switch (on or off), the active engine, the rule list grouped by target kind,
  "Add rule", the built-in lists with switches.
- From the Network screen (phase 3), each row has "Block…" which opens a sheet with the choices filled
  in: this host, the domain, this IP, the range (/24 or /48), the country, the app (offline). The sheet says
  which engine enforces it.
- **Strict mode** switch in the Firewall screen, shown only when the extension is active.

## 6. Requests

| Engine request | Helper op | Does |
|---|---|---|
| `fw_list` | `fw_list` | The rules, the lists, the engine state |
| `fw_change` | `fw_change` | Add, remove or change one rule (validated in the helper; Touch ID first) |
| `fw_enable` | `fw_enable` | Turn the firewall on or off |
| `fw_lists` | `fw_lists` | Turn a built-in list on or off |

Command line: `preen firewall status|list|add|remove|on|off`. The rule file belongs to root, so every command
needs `sudo`. `add`, `remove`, `on` and `off` are a dry run without `--apply`; `add`, `on` and `off` then need no
root. With `--apply` the command saves the rule file and nothing else: the helper takes the saved change at
its next refresh, within 15 seconds. The command line never runs `pfctl`.

## 7. Tests

- Rule validation: every target kind, bad names, bad ranges, ports out of range.
- Rule set generation: a fixed rule list gives a fixed pf ruleset text and table contents (golden files);
  loopback and local network never blocked; the update service and the helper allowed.
- `pfctl` runner: through the test seam only; the arguments of each call are exact; the token kept and
  released; a failing call leaves the previous anchor and says so.
- No test runs the real `pfctl`.
- Hand tests (built, not run): H-P4-1 block a test domain with pf and see the browser fail, then remove the
  rule; H-P4-2 turn on the network filter, keep an app offline, strict mode prompt.

## 8. Not in this phase

Per-app bandwidth, blocking inside a VPN tunnel that bypasses the filter, an Apple-approved Endpoint
Security path.

## 9. Built in step 4a: rules, store and rule set

Package `core/firewall`, pure Go. It runs no program, opens no socket and needs no root.

- **Rules.** `Rule.Normalized` checks every field and gives the canonical form: names in lower case, addresses
  and ranges in their short form, ports as `tcp 25` or `udp 1900-1910`. A loopback or unspecified address,
  and a range that holds one, is refused for both block and allow.
- **Store.** `Load` and `Save` read and write the rule file. `Load` refuses a link, a file that is not
  regular, a file over 4 MiB, and, as root, a file not owned by root or writable by others. It also refuses
  unknown fields, a bad rule, a repeated id and an unknown list. A refused file is an error, never an empty
  rule list. `Save` writes a new 0600 file next to the old one and renames it into place.
- **Rule set.** `Generate` makes the anchor text and two tables, `preen_block_out` and `preen_block_in`.
  pf has no allow table here: an allow rule puts its addresses in the block table as negated entries
  (`!203.0.113.7`). pf matches the most specific entry, so a narrower allow wins over a wider block, and an
  entry both blocked and allowed is kept only as the negated one. An allow port rule only cancels the same
  block port rule.
- The anchor never holds a `pass` line, and no note, app name or other free text reaches it.
- Country ranges and list entries never hold a local or loopback address. Rules that name an app wait for the
  network filter and add nothing to pf.
- **Caps.** 2,000 rules, 4 MiB rule file, 200,000 entries per table; past that the table is cut (allows kept
  first) and the output says so.

A block made from a DNS answer (a `domain` or `host` block rule, a built-in list) never takes an address of
the local network, nor an address the helper names as kept: the Mac's DNS servers and its gateway. Whoever
runs a blocked name chooses its answers, so an answer may not point the block at the router or the resolver.
An allow rule may name a local address, because it only opens.

## 10. Built in step 4b: the pf engine

`PF` in `core/firewall` loads the rule set; `Pfctl` in `core/root` runs `/sbin/pfctl` for it as root.

- **Files, not standard input.** `owner.Run` gives a program no standard input, so `pfctl ... -f -` (section 3)
  cannot be used. The helper writes `preen_block_out.table`, `preen_block_in.table` and `anchor.conf` itself
  in `/Library/Application Support/Preen/firewall`, a folder only root can write, and hands `pfctl` their names.
  The folder must be a real folder, not a link, owned by root and closed to writes by the group and others; it
  is made (0700) only when its parent passes the same check. Each file is a new 0600 temporary file, opened so
  that it never follows a link, flushed to disk and renamed into place, so a link at a file name is replaced,
  never followed.
- **Checked again before writing.** Every table entry must be an address or range, with an optional `!`. The
  anchor may hold only printable ASCII and newlines, no line starting with `pass`, and at most 4,096 lines. A
  bad entry or line refuses the whole apply, and nothing is run.
- **The five commands.** These are the only argument lists. Both packages build them from constants and from a
  file name `PF` made, and `core/root` refuses any other list before `pfctl` starts:
  1. `-a com.apple/250.Preen -t preen_block_out -T replace -f <folder>/preen_block_out.table` (and `_in`)
  2. `-a com.apple/250.Preen -f <folder>/anchor.conf`
  3. `-E`
  4. `-a com.apple/250.Preen -F all`
  5. `-X <token>`, where the token is 1 to 20 decimal digits
- **Apply** loads both tables, then the anchor. If Preen holds no token, it then turns `pf` on with `-E`.
  **Clear** (also an apply with the firewall off) flushes the anchor, releases the token, and removes the
  three files.
- **The token file.** `pfctl -E` prints `Token : <digits>`, on standard error. The helper saves the digits to
  `<folder>/token` in the same way as the other files, and does not turn `pf` on again while a token is held.
  The file is removed only when `-X` exits 0. A token file that is not 1 to 20 digits, or is a link, is
  refused and reported, and is never passed to `pfctl`.
- **What a failure leaves.** The first failure stops the step and is returned in plain words, with the first
  line of `pfctl`'s error text (at most 200 bytes, control characters removed). A failed table load stops
  before the anchor; a table already replaced keeps its new entries. A failed anchor load leaves the anchor `pf` had, because `pf` loads a rule set whole or not
  at all; the error says "the earlier rules still apply". If `pf` was turned on but gave no token, the anchor
  stays loaded and the error says so. A failed release keeps the token file, so the next clear tries again.
- **The runner.** `Pfctl.Run` checks the list, then in a release build checks the list again, checks
  `/sbin/pfctl` as a sealed system file (as `sfltool` in phase 1), and runs it through `owner.Run` with an
  empty environment, a 10 second limit and output capped at 64 KiB. A timeout, a stop or a signal is an error.
  A test build never runs `pfctl`: a test sets a stand-in, and without one the run is refused.
- **The token and a restart.** `pf` forgets every enable reference when the Mac restarts. The token file
  therefore holds the token and the second the Mac started (`kern.boottime`). A token from an earlier start
  counts as not held: Preen turns `pf` on again at the next apply and never gives the old token to `-X`.
- **No lost reference.** The token is read from `-E` even when that run ended in an error. If the token
  cannot be written to its file, Preen gives it back with `-X` at once and reports the error.
- **The runner's folder.** The runner in `core/root` takes a rule file only from
  `/Library/Application Support/Preen/firewall`. A table entry with a `%` zone, a space or a tab is refused.

## 11. Built in step 4c-1: the service and the helper ops

`Service` in `core/firewall` owns the rule file and `pf`. The helper answers four ops with it.

- **One lock.** Every method of the service takes one lock, so two changes, or a change and the start, never
  run `pfctl` at the same time. After `Close` every call is refused with "the helper is leaving".
- **Save, then apply.** A change loads the rule file, makes the new state with the store's own checks, saves
  it, and only then sets `pf`: `Apply` when the firewall is on, `Clear` when it is off. A file that cannot be
  read is an error, never an empty rule list, and nothing is saved or run. A refused rule or list saves and
  runs nothing.
- **An apply failure.** A failed `Apply` or `Clear` is not an error of the change. The saved rules stay, and
  the reply carries the failure in `error`, which the window shows in the warning look (section 3). The
  service keeps that failure, also one of the start, and every later `fw_list` carries it until an `Apply` or
  `Clear` works: the window never shows rules as enforced that `pf` did not take.
- **The folder.** The first change makes `/Library/Application Support/Preen` when it is missing. The folder,
  or the parent it is made in, must be a real folder owned by root and closed to others; a link is refused.
- **Once started, to its end.** `Apply` and `Clear` do not follow the cancel of the request or the end of
  the connection.
- **The start of the helper.** When it starts, the helper loads the rules and, if the firewall is on, applies
  them again, as `pf` forgets them at a restart of the Mac. If it is off, nothing runs. A failure is written to
  the helper's log and the helper goes on, so the window can show the state. A helper older than the floor
  does not start the firewall. The service is closed after the listener stopped.
- **The ops.** `fw_list` reads and runs nothing; it takes no job slot. `fw_change` (add, replace or remove
  one rule), `fw_enable` and `fw_lists` share the one slot of a scan or a run: while one goes on they answer
  busy. All four pass the gate of every op: the signed app, the floor and an administrator. The Touch ID check
  is the window's (phase 1); the helper does not see it.
- **One reply.** All four answer `fw_state`: on or off, the engine, whether `pf` holds Preen's reference, the
  rules in the order of the file with whether each is enforced, every built-in list, whether a table was cut,
  and the error of the apply. A reply over 512 KiB drops rules and says `truncated`.
- **Errors.** A refused rule or list and an unknown rule id are bad requests. A file that cannot be read or
  saved gets a fixed text; the real error, which can hold a path, goes to the helper's log only.
- Host names, kept addresses and the built-in lists are not yet given to the rule set (steps 4c-2 and 4f).
  Country ranges come from the GeoIP table in root's places.

## 12. Built in step 4c-2: learned addresses and the refresh

Under pf a `domain` or `host` rule blocks the addresses the helper saw for that name. The name map lives in
memory for an hour and goes with the helper, so the helper now keeps those addresses in a file.

- **What is kept.** Only the addresses of names a rule or a list that is on asks for, each with the second it
  was last seen. An address not seen for 30 days is dropped. A name keeps at most 256 addresses (the oldest go
  first) and the file at most 50,000 (the names asked last are cut first). A rule that is removed forgets its
  addresses at the next apply. A sighting within the hour does not move the time, so the file is not written
  at every refresh. Turning the firewall off leaves the file as it is, so turning it on again blocks the same
  addresses.
- **The file.** `/Library/Application Support/Preen/firewall/learned.json`, read with the checks of the rule
  file: no link, a regular file, at most 8 MiB, owned by root and closed to writes by others, no unknown
  field, names in canonical form, addresses without a zone. A file that fails a check is never trusted: the
  helper goes on with an empty set and writes a new file. It is written as the rule file is (a new 0600 file,
  flushed, renamed), and only when its content changed. Viewing the rules never writes it.
- **Kept addresses.** The name servers of `/etc/resolv.conf` (at most 16, from the first 64 KiB) and the
  gateways of the default routes, read from the routing table with no program run. A block made from a DNS
  answer never takes one of them (section 9).
- **The refresh.** Every 15 seconds, while the firewall is on and a name rule or a list needs names, the
  helper makes the rule set again and loads it into pf only when the anchor or a table differs from what it
  last loaded. An error is logged once per text. The refresh ends when the listener stops; the firewall is
  closed after it.
- **The reader.** At the start and after each change the firewall says whether it needs names; if so the
  reader of DNS answers starts. While the firewall needs names the reader stays on even when "Show host names"
  is off. No name leaves the helper then: a snapshot without names carries no host. Each refresh asks for the
  reader again, so a snapshot that stopped it at the moment of a change does not leave it off.

## 13. Built in step 4d: the window's requests and the command line

The window reaches the four ops through the engine's relay. The engine checks each request before it relays it.

- **The requests.** `fw_list`, `fw_change`, `fw_enable` and `fw_lists`, with the fields of the ops: `change`,
  `rule`, `rule_id`, `list`, `on`. A field that does not belong to the request, a change that is not add,
  replace or remove, a missing rule, rule id, list or `on`, a new rule with an id, and a rule that
  `Normalized` refuses are bad requests, and nothing is relayed. The engine sends the normalized rule.
- **No helper.** Without a ready helper, and when the helper says `no-helper` or `unsupported`, the answer is
  `fw-no-helper`: "The firewall needs Preen's helper. Switch it on in Settings." Busy is `busy`: "Preen's
  helper is busy. Try again in a moment." A rule the helper refuses is `bad-request` with the helper's words.
  Every other failure is `fw-failed`: "The firewall did not answer: " and the reason.
- **Limits and cancel.** `fw_list` waits the short limit and follows a cancel. A change waits the change limit
  and is never cancelled at the helper: a cancel of the window's request is not relayed, and the engine still
  sends the reply.
- **The reply.** The helper's `fw_state` (at most 512 KiB) is checked strictly: the engine `pf`, rules and lists
  present, at most 2,000 rules and 64 lists, each rule of a known action, kind and direction and already in
  its normalized form, no id twice, only built-in lists, no control character in any text. A reply that fails
  is `fw-failed`. The window gets `fw_state` with `rules` and `lists` always lists.
- **Capability.** The hello names `firewall`.
- **The lock.** The helper and the command line change the rule file through `Edit`: it makes the folder,
  takes an exclusive lock on `firewall.json.lock`, loads, changes, checks and saves. The lock file is opened
  without following a link, must be a regular file and, as root, owned by root. It is never removed.
- **A change saved beside the helper.** The service keeps the SHA-256 of the rule file as it last loaded or
  saved it. When a refresh loads a different file, it sets `pf` as a change does: `Apply` when the file says
  on, `Clear` when it says off. When the file is the same, the refresh does what section 12 says.

## 14. Built in step 4e: the Firewall screen and Block on the Network screen

- **Sidebar.** A "Firewall" row comes right after Network, in the Speed section, only when the hello names
  `firewall`. Reading the state is not a scan: the sidebar stays free.
- **Model.** `FirewallModel` reads `fw_list` when the screen appears. Its state is loading, ready, no helper or
  failed. `fw-no-helper` gives the no-helper line with a button that opens Settings. Any other error on a later
  read keeps the rules shown and puts the engine's sentence in a quiet line.
- **Changes.** The switch, Add, Remove and each list switch ask the owner check first, with the reason lines
  "turn the firewall on", "turn the firewall off", "add a firewall rule", "remove a firewall rule" and "change a
  firewall list". Nothing goes out when the check does not approve. One change runs at a time; the controls are
  off while it runs. The helper's reply is the whole state, so the window shows the reply and does not read the
  state again.
- **Page.** The header holds the title and the switch "Block connections by rule", with a quiet status line.
  Rules are grouped by kind in a fixed order: Domains, Hosts, Addresses, Ranges, Ports, Countries, Apps; an
  unknown kind comes last and is never hidden. Each row shows the action, the target, the direction, the app it
  is limited to, the note and Remove. A rule pf does not carry out has its reason under it, quiet. The `error`
  of the state is the page's only warning look: the Mac is then not protected as set. `cut` and `truncated` are
  quiet lines. The page scrolls up and down only.
- **Add Rule.** A dialog with the action, the kind (domain, host, address, range, port, country), the value
  with a placeholder that follows the kind, and the direction. Add is off while the value is empty. A
  `bad-request` answer or a check that did not approve stays in the dialog with its sentence; any other failure
  closes it and the page line says why.
- **Block on Network.** Each outgoing or incoming line has "Block…" when the firewall is offered. The sheet
  offers, in order and only those that apply: the host, its domain (the last two labels), the address, its range
  (/24 or /48), the country and the app. The first is picked. Under the choices: "Applied by pf.", and when the
  firewall is off, that the rule is saved and applies when it is turned on. On success the sheet closes and the
  Network page says "Blocked. See Firewall for the rule."; on any failure the sheet stays with the sentence.

## 15. Built in step 4f: the data of the built-in lists

- **The files.** Two new kinds, `blocklist-trackers` and `blocklist-malware`, signed like every data file. The
  body is one JSON object: `name`, `source`, `licence` (each one line of at most 200 characters) and `domains`,
  a sorted list of distinct names in canonical form, at most 300,000 of them, in a body of at most 8 MiB. The
  signature is checked before the body is read. A bad entry is refused with its index.
- **Building.** `preen-data build --kind blocklist-trackers|blocklist-malware --name N --source-name S
  --licence L --source FILE` reads a local hosts file or a file of bare names (at most 32 MiB, never a URL),
  keeps each valid name once, sorts them and says how many were kept and skipped. `make data` builds both when
  `BLOCK_SRC` holds `trackers.txt` and `malware.txt`. `preen-data verify` prints the name, source, licence and
  count.
- **Loading.** The helper loads each list from its places through `LoadBlocklist`. A kind that does not load
  (no file, a bad signature, a damaged body) is absent: the list blocks nothing and nothing fails. The service
  asks for the lists once per load, refresh or change, and builds its look-up set only when a version changes.
- **Matching.** The rule set looks up only the names the Mac has seen (live and learned) in the list's set,
  not every name of the list. The tables are the same as when each name of the list is asked; a test proves it
  for a list of 300,000 names. The guards stay in the path: a list never blocks loopback, the local network or
  a kept address, and an allow rule still wins.
- **What the window sees.** Each entry of `lists` in `fw_state` carries `id`, `on`, `available`, `name`,
  `source`, `licence`, `domains` and `version`. The engine refuses an entry whose count is outside 0 to
  300,000, whose version is below 0, whose texts are over 200 characters or hold a control character, or that
  is not available and still names a source or a count.
- **The command line.** `preen firewall status` and `list` print one line per list: "trackers: on, 12,345 names
  (name, licence)", or "trackers: on, no data yet".

## 16. On by default, blocked requests on the map, Firewall inside Protection (owner's decisions, 2026-12-05)

- **Version.** This release is 0.3.0. The data files ask for it; a 0.2.x build refuses them all.
- **On by default.** A helper that finds no rule file writes the default state: the firewall on, the list
  `malware` on, the list `trackers` off, no rules. This happens once, on the helper's first start after an
  administrator approved it. A rule file that exists is never changed by this, so a person who turned the
  firewall off keeps it off. Without the helper nothing is on, and the window says so in a quiet line.
- **List data.** `malware` is built from URLhaus of abuse.ch (CC0) in the hosts form that the malware-filter
  project publishes (abuse.ch ended its own hosts file; the filtered form also leaves out well-known sites
  that only host one bad file), `trackers` from the unified hosts file of Steven Black (MIT). Both are downloaded by hand, built with `preen-data`, signed, and shipped in the
  app's `Resources/data`. The window shows the source and the licence of each, as section 15 says.
- **What counts as blocked.** pf drops a blocked packet and gives no notice, and it does not know the app.
  The recorder of the Network history already sees every connection with its app. A connection whose remote
  address is in a block table at that tick is a blocked request. The firewall service answers for an address:
  blocked or not, and by what (the rule's domain or host name, else the list's domain with the list's id, else the rule's value).
  An attempt that pf dropped stays in the socket table for many seconds, so the 2 second tick sees it.
- **The record.** A request gains `blocked` (true only when blocked) and `blocked_by` (text, at most 255
  bytes). Each app of `net_live` gains `blocked`, the count of its blocked requests since `since`. `net_live`
  gains `blocked`, the last blocked requests since the recorder started, newest first, at most 200. Old
  records without the fields read as not blocked. Sizes of a blocked request are shown as they are counted.
- **The map.** A place that holds a blocked request of the last hour is drawn red, and its ring is red. Every
  point is live: full strength at a request, fading in a straight line to 0.15 at 10 minutes, then to nothing
  at 60 minutes. The popover of a red place lists what was blocked: the domain when it is known, else the
  address, with the app.
- **The Firewall screen.** It sits inside Protection: the sidebar shows it as an item under Protection. It
  shows the same world map with only the blocked places, and under it the list "Blocked", newest first:
  time, domain or address, country, app, and what blocked it. Its rules and lists stay as section 14 says.
- **Icons.** A process outside an app bundle shows the icon macOS gives its program file; a process below
  `/System`, `/usr` or `/sbin` shows the macOS tile. An app bundle shows its own icon, as before.
- **Not in this step.** Real blocking by app (4g) and strict mode (4h).
- **Hand tests (built, not run).** H-F-1: on a Mac with an approved helper and no rule file, the firewall is
  on after the first start and `malware` is on. H-F-2: block a test domain, open it in a browser: a red
  point appears at its country, the Firewall screen lists it with the domain and the browser's name.
  H-F-3: turn the firewall off, restart the helper: it stays off.

## 17. Lists by category, your own lists, the log, and the look of the map (owner's decisions, 2026-12-05)

### 17.1 Names in the sidebar

The section "Protection" holds two rows of the same rank: "Malware" (the scan for harmful files, module id
`protection` as before) and "Firewall". No row is drawn inside another. Later rows of this section (agent
memory, prompt injection) get a name that says what they do. The Malware page no longer holds a Firewall row.

### 17.2 The catalogue of built-in lists

A built-in list has an id, a category and a default. Its data is the signed file of kind `blocklist-<id>`.

| Id | Category | Default | Source (licence) |
|---|---|---|---|
| `malware` | `security` | on | URLhaus by way of malware-filter (CC0-1.0) |
| `phishing` | `security` | on | Phishing.Database, active domains (MIT) |
| `cryptomining` | `security` | on | NoCoin (MIT) |
| `trackers` | `ads` | off | Steven Black, unified hosts (MIT) |
| `social` | `content` | off | Steven Black, social only (MIT) |
| `gambling` | `content` | off | Steven Black, gambling only (MIT) |
| `adult` | `content` | off | Steven Black, adult only (MIT) |
| `fakenews` | `content` | off | Steven Black, fake news only (MIT) |

Categories, in this order, with the words the window shows: `security` "Security", `ads` "Ads and trackers",
`content` "Content", `custom` "Your lists". A list whose data file is absent is shown as "no data yet" and
blocks nothing. A source is used only when its licence allows shipping it; the licence is checked at the
source before the file is built, and a list whose licence does not allow it is left out of the table.

**Shared hosting is left out of `phishing`.** pf blocks an address, not a name. A phishing page on a host
that many sites share (for example `github.io`, `pages.dev`, `vercel.app`, `appspot.com`, `blogspot.*`)
has the address of every other site there, so blocking it would block them all. The build drops every name
below such a host; the hosts are listed in `data/shared-hosts.txt`. About 249,000 of 392,000 names stay.
The same limit holds for any name behind a shared front such as a CDN: a block of that name blocks the
address for every site behind it, until the Network Extension (4g) can block by name.

**On and off.** The rule file's `lists` map holds what the person chose. A built-in id the file does not name
takes its default. So a new security list is on for a person who never touched it, and a list a person turned
off stays off. The first-start default (section 16) is the firewall on with every default.

### 17.3 Your own lists

A person adds a list from a file. Formats read: a hosts file (`0.0.0.0 name`, `127.0.0.1 name`), bare names
one per line, and the simple Adblock form `||name^`. Comments (`#`, `!`) and every other line are skipped
and counted. The engine reads the file as the person: a regular file, not followed through a link, at most
32 MiB. It keeps at most 100,000 distinct names in canonical form.

- A list has a name (1 to 60 characters, one line), an action (`block` or `allow`), its names and the time it
  was added. Its id is `u-` and 12 hex characters. Its category is `custom`. At most 50 lists.
- The helper stores each in `/Library/Application Support/Preen/lists/<id>.json` (root, 0600), written the
  way the rule file is. The helper never opens a path a client names: the engine sends the names.
- A new list is on. An `allow` list acts like allow rules for its names: it wins over every block of the same
  or a wider target. Every guard of section 2 stays: no list blocks loopback, the local network or a kept
  address.
- Removing is for your own lists only. It asks once ("Remove the list <name>?") and removes that file only.
- **Export.** Any list, built-in or your own, is written as a hosts file: a header of comment lines (name,
  source, licence, count, date), then `0.0.0.0 name` per line. The engine writes it as the person to the
  path of the save panel: a new file through a temporary file in the same folder, never through a link.
  A file written this way can be added again as a list.

### 17.4 Requests

Capability `firewall-lists` in hello. All need the helper and pass the checks `fw_list` passes today.

| Request | Body | Answer |
|---|---|---|
| `fw_list_import` | `path`, `name`, `action` | `fw_state`, with `kept` and `skipped` |
| `fw_list_remove` | `id` (a `u-` id) | `fw_state` |
| `fw_list_export` | `id`, `path` | `fw_exported` with `count` |
| `fw_category` | `category`, `on` | `fw_state` (every list of the category set in one change) |
| `fw_log` | `before` (cursor, at most 64 bytes), `limit` 1 to 200, `filter` | `fw_log` |

Each entry of `lists` in `fw_state` gains `category`, `action` (`block` or `allow`), `builtin` and `default`.
Lists come in the order of the catalogue, then your own by time added. At most 58 entries.

`filter` is "", `rules` (blocked by one of the person's rules), `cat:<category>` or `list:<id>`.
`fw_log` answers `requests` (the fields of a history request, newest first), and `next` ("" at the end).
It reads the Network history's store, so the log holds what the store holds and is cleared with it.
A blocked request gains `blocked_list` (the list's id, "" for a rule) and `blocked_rule` (the rule's id, ""
for a list). The engine checks an `fw_log` answer as it checks a history page, and refuses a `blocked_list`
that has not the form of a list id. A list that was removed since keeps its requests in the log; the window
names it "A removed list".

### 17.5 The Firewall screen

From the top: the title with the on and off switch; the map with the blocked places; "Blocked", the five
newest rows and the button "Open Log…"; "Lists"; "Rules" as section 14 says.

- **Lists.** One group per category that has a list. The group's line holds the category's name, "<n> of <m>
  on" and a switch: on when every list of the group is on; turning it sets all of them. Under it one row per
  list: name, "<count> names", source and licence (your own: "Added <date>", and "Allows" when its action
  is allow), a switch, and a menu with "Export…" and, for your own, "Remove…".
- **"Add List…"** opens the file panel, then a small sheet: the name (the file's name without its ending by
  default) and "Block these names" or "Allow these names". After it a quiet line: "Added <kept> names.
  <skipped> lines were skipped."
- **The log.** A sheet, 720 by 520. A menu filters: "All", "Your rules", each category, each list. Rows:
  time, the domain else the address, the country, the app with its icon, and "by <what blocked it>". "Show
  more" loads the next page. An empty log says "Nothing was blocked yet."
- **Without the helper.** The quiet line stays. Its button turns the helper on from this screen with the
  same action as Settings, when that action can be called from here; else it opens Settings. Settings itself
  stays in the app menu, as CleanMyMac has it.

### 17.6 The map

- **No Antarctica.** The map shows latitudes 84 to -58. A land ring that lies wholly south of -58 is not
  drawn. The map is 360 to 142 wide to high, at most 320 high, so it is about a quarter wider than before.
- **How long a point lives.** One window `W` for the whole map, from its requests per minute `m` over the
  last five minutes: `W = 1800 / max(1, m / 4)` seconds, kept between 90 and 1800. A quiet map keeps a point
  for 30 minutes, a busy one for 90 seconds. A place's strength is `1 - age / W` of its newest request; at 0
  it is gone. The Firewall map counts only blocked requests.
- **Size.** A place's share is its requests within `W` over all requests within `W`. Radius
  `2.5 + 7.5 * sqrt(share)` points.
- **Look.** A point is brightest at its centre and fades to nothing at its edge, with a soft glow of 2.2
  times its radius around it. It breathes like a lamp, never in step with another: its drawn radius moves
  between 0.45 and 1 of its radius, by two slow waves (2.3 to 3.7 and 5.1 to 7.9 seconds) whose lengths and
  starts come from the place's key. The centre (the inner 35 percent) stays lit. With Reduce Motion the
  points stand still at full size.
- **Rings.** One ring per place at most every 4 seconds. Rings born in the same tick start 0.35 seconds
  apart, in a fixed order, at most 6 per tick, so they do not move as one.
- The map redraws at most 30 times a second, and only while a point lives and the page is on screen.

### 17.7 Not in this step

Lists from a server (phase 8). Adblock rules that are more than a name. A list of addresses or ranges.

## 18. Cities, geography rules, and the screen in three parts (owner's decisions, 2026-12-05)

### 18.1 City data

- New data kind `geocity`: address ranges to a city. Its body is Preen's own table `PCTY`, version 1, big
  endian: magic, version byte, 8 ASCII bytes with the month, `u32` city count, `u32` pool size, `u32` IPv4
  count, `u32` IPv6 count; the cities, 12 bytes each (country, 2 letters; `u32` offset of the name in the
  pool; longitude and latitude as `i16` in hundredths of a degree, `-32768` for none), sorted by country and
  then name; the pool (a length byte and UTF-8 bytes per name, the empty name at offset 0); the IPv4 starts
  (`u32`, strictly rising, the first 0) and their city numbers (3 bytes each); the IPv6 starts (the top 64
  bits, `u64`) and their city numbers (3 bytes each). City 0 is "unknown". The body has exactly the size the
  header gives; every offset, number and point is checked.
- `preen-data build --kind geocity --source <geocity.bin>` makes it from the city table of the owner's other
  app (format `AVGC`, made from DB-IP City Lite, CC BY 4.0). It joins places of one country and one city
  name (the region is dropped; the point is that of the place with the most addresses) and joins
  neighbouring ranges of one city. About 180 thousand cities, 60 MB.
- The file is not in git (`.gitignore`); `make data GEO_CITY_SRC=<file>` builds it and the app bundles it
  when it is there. Without it everything works by country, as before.
- A file this large is read through a read-only memory map, after its signature is checked, so the helper
  and the engine do not each hold 60 MB.
- A request gets its city's point (`lon`, `lat`) and the city's name in `place`; a request whose city is
  unknown keeps the country's point. The map draws points only and writes no place names.
- Credit line, unchanged: "IP geolocation by DB-IP (db-ip.com), CC BY 4.0."

### 18.2 Country shapes

- New data kind `geoshapes`: the outline of each country, from Natural Earth 110m `admin_0_countries`
  (public domain), simplified as the land outline is. Body `PGSH`, version 1: `u16` country count; per
  country the code (2 letters, sorted, each once), `u16` ring count, per ring a `u16` point count and the
  points as two `i16` (hundredths of a degree). At most 300 countries, 4,096 rings, 400,000 points.
  It is in git (small). A country Natural Earth does not draw has no shape and is shown by its point.
- Request `net_shapes {codes}` (at most 300 codes) answers `{type:"net_shapes", shapes:[{code, rings}]}`,
  each ring a flat list `lon, lat, …` in degrees. Capability `geo-places`.

### 18.3 Rules by place

- New rule kind `city`. Its value is `CC/Name`: the country code and the city's name exactly as the city
  table has it (at most 64 bytes of name, no control characters). The ruleset turns it into the city's
  ranges, as a country rule does. Without the city table, or for a city it does not have, the rule's
  reason is "No ranges known for this city."
- A rule can be off: field `off` (left out when false). An off rule stays in the list and enforces
  nothing. Request `fw_rule_set {id, on}` (helper op of the same name) answers `fw_state`.
- Request `geo_search {query, limit}` (query 1 to 64 bytes, limit at most 20) answers
  `{type:"geo_places", places:[{kind, value, name, country, country_name, lon, lat}]}`: countries first
  (`kind` "country", `value` the code), then cities (`kind` "city", `value` `CC/Name`). A name that starts
  with the query comes before one that only holds it; no case, no accents. Read only, by the engine.
- The catalogue gains the category `geography` ("Geography"), after Content. Its lists are countries: id
  `geo-` and the code in lower case, `country` set, no data file. The first one is `geo-kp`, "North Korea",
  off by default. A geography list that is on blocks its country both ways; it is available when the
  country table is loaded. A request it blocks carries `blocked_list`.
- The category `custom` covers the person's lists and the person's rules: `fw_category {category:"custom"}`
  turns every own list and every rule on or off.
- `fw_state` gains `geo_blocked`: the places that are blocked now by a block rule that is on or by a
  geography list that is on, each once: `{kind:"country", code, name}` or
  `{kind:"city", value, name, country, lon, lat}`. Empty when the firewall is off.

### 18.4 The screen, top to bottom

1. The map. A blocked country is filled in calm red and stays so while it is blocked; a blocked city is a
   red disc at its point; a blocked country without a shape is a red disc at its point. Both maps (Network
   and Firewall) show this layer, under the living points.
2. "Lists": one row per category (Security, Ads and trackers, Content, Geography, Custom), closed at first.
   A row shows the name, "n of m on", an arrow and the category's switch. A click opens it and shows its
   lists, each with its switch. Custom holds the person's lists and then the person's rules, each with a
   switch, and the two buttons "Add List…" and "Add Rule…". Which rows are open is kept while the window
   lives.
3. "Blocked": the ten newest blocked requests, kept current as requests come in, and "Open Log…" for all.
- "Add a Rule": the kind "Country" becomes "Place". Its value is a search field: typing lists matching
  countries and cities under it (the name, and for a city its country); the person picks one with the
  mouse or the arrow keys and Return. Nothing is added without a pick.

### 18.5 Limits

- A city's ranges are those the table gives; an address the table puts elsewhere is not blocked.
- pf blocks addresses. A site that moves to another city or country is no longer blocked there.

## 19. The log's headings, the short Network list, and Blocked as cards (owner's decisions, 2026-12-05)

### 19.1 The maps

- The maps (Network and Firewall) draw no place names. The box shown on pointing at a place stays.

### 19.2 The Firewall Log sheet

- One quiet row of headings above the rows, in place while the rows scroll: Time, Address, Country, App,
  Blocked by.
- Opened from a Blocked card, the sheet lists only that group: the title line gains "<app> to
  <destination>", and "Show All" takes the place of the filter menu and goes back to the whole log. The
  sheet asks the engine with the narrowest filter it has (`list:<id>`, `rules`, else all) and keeps only
  the group's rows. A page with no row of the group loads the next one, at most five pages per click.

### 19.3 "Blocked" on the Firewall screen

- A list of cards in the look of a Network card, one per group. A group is the same app and the same
  destination: the blocked name when the request carries one, else the host name, else the address.
  Requests with no app form the group "Unknown app". Newest group first, at most ten cards.
- A closed card shows the app's icon and name, the destination, the countries (at most three, then "and
  n more"), when the newest was, "n blocked", and always what blocked it: "<Category>: <list>",
  "Custom: <own list>", "Custom: rule <value>", or "Blocked by the firewall." when unknown. More than
  one blocker: the newest, then ", and n more".
- An open card lists the five newest requests (time, full address, port and protocol, direction,
  country) and "Open Log…" for the group. No size is shown: a blocked request moved no data.

### 19.4 The Network list

- With the firewall's state known, the list shows the apps that have the Internet switch and every app
  with blocked requests. "Show All", left of "Clear History…", shows every app and then reads "Show
  Fewer". A quiet line under the list says how many are left out. The choice lasts while the window lives.
- The Internet switch needs a bundle id, because the rule it writes names the app. pf itself cannot
  filter by app; such a rule takes effect with the network filter of step 4g.
- An open card: "Open…" reads "Open Log…". Beside it, at most one of:
  - "Uninstall…" for an app with a bundle id that is not Apple's or Preen's, at a path that ends in
    `.app` and is not the system's. It shows the Applications screen with the app's name in the search.
  - "Remove…" for another program when the Startup list has exactly one item with that program that the
    Startup screen may remove. It shows the Startup screen and opens that screen's own confirmation.
- Neither button removes anything itself, and neither shows for a path under `/System`, `/usr` (but
  `/usr/local` is allowed), `/bin`, `/sbin` or `/Library/Apple`.

### 19.5 The malware scan: a login item that is a bundle

- When the program of a candidate is a bundle folder, the scan reads the bundle's signature and judges
  it as it judges a file's. An Apple-signed login item with a `com.apple.` label is no imitation.
- No list of trusted names or paths is added, and a place under `/System` gives no pass.

## 20. Geography on by default, and Iran (owner's decision, 2026-12-05)

- The built-in geography lists are on by default, as the security lists are. The catalogue holds two:
  North Korea (`geo-kp`) and Iran (`geo-ir`).
- "On by default" means what it means for the security lists: a helper that finds no rule file turns the
  firewall on with them, and a rule file that holds no choice for a list gets the default. A person who
  turned a list, the category or the firewall off keeps it off.
- After an update from a version without this rule, both countries are blocked for a person who never
  chose. The Firewall screen shows them under Geography, on, and on the map in red.

## 21. Allow a blocked destination for a while (owner's decision, 2026-12-05)

The owner asked for a page in the browser. `pf` cuts a connection and cannot show a page for HTTPS without
a root certificate that opens all traffic, which Preen will not install. So Preen itself tells the person
and offers the allow.

- A rule may carry `until`, a time in whole seconds since 1970 (UTC). Only an allow rule of the kind
  domain or address may carry it, with no app. It is at least one minute and at most 24 hours ahead when
  the rule is added. It cannot be edited later; the rule can be removed at any time.
- The helper enforces such a rule until that time. At that time it removes the rule from the rule file
  and loads the rule set again, by itself. A rule file read after the time (a restart) drops the rule
  before anything is enforced. The helper trusts its own clock only.
- The timed allow wins over what blocked the destination: a list, a rule of the person, a country or a
  city. Nothing else is opened: not the list, not the country.
- The window offers "Allow…" on a card of "Blocked". The sheet names the destination and what blocked
  it, has a slider with the stops 30 minutes (the start), 1, 2, 4, 8 and 24 hours, says until when, and
  has "Allow" and "Close". "Allow" asks the owner check (Touch ID, else the login password) and then
  adds the rule. The rule shows in the rule list as "Allowed until <time>".
- Preen posts a notification when a destination is blocked for the first time, except for the category
  Ads and trackers: "<destination> was blocked" and what blocked it. At most one per destination in an
  hour and one in a minute in all. A click opens the window with that card's sheet. Settings has
  "Tell me when a site is blocked", on at the start.
- For plain `http` a page of Preen's could be shown; it is not built.

## 22. Ask before a site stays blocked, and the names of a list (owner's decisions, 2026-12-05)

What the person gets:

- When a request to a site is blocked and "Ask" is on for what blocked it, a small panel opens under
  Preen's item in the menu bar: the site, what blocked it, a choice of time (the six stops of section 21,
  30 minutes first) and the buttons "Deny" and "Allow". "Allow" asks the owner check (Touch ID or the
  password), then adds the timed allow of section 21. "Deny" turns Ask off for that site: it stays
  blocked and Preen does not ask again, until the person turns Ask on for it in the Firewall screen.
- The panel leaves by itself after 10 seconds in which the person was at the Mac (a key or pointer event
  in the last 5 seconds). While nobody is there it waits. The pointer over the panel holds it. A panel
  that left with no answer counts as "not now": the site stays blocked and Preen does not ask about it
  for 24 hours.
- Ask is a second switch beside on and off, at four levels: a category, a list, one rule, one name. The
  narrowest level that the person set decides; with none set, Ask is on for the Content category and off
  for every other. Turning Ask on for anything outside Content first shows a confirmation that says
  what it means (for Security: such a site can harm the Mac or steal passwords; for Ads and trackers:
  Preen may ask often) and that an allow still needs Touch ID or the password.
- The Content lists stay off until the person turns them on (section 17); Ask matters only for a list
  that is on.
- Every list opens in a sheet that shows its names, with a search field. Each name has two switches:
  "Block" and "Ask". "Block" off adds a lasting allow rule for that name (the same rule as "Add Rule…",
  with the owner check); on again removes that rule. The sheet shows 200 names at a time and says how
  many match.

How it works:

- pf has already refused the request when Preen learns of it, so the browser shows its own error; after
  "Allow" the person loads the page again. The panel says so in one quiet line.
- Ask is a matter of the window alone: the helper blocks as before and knows nothing of Ask. The choices
  are kept in the app's settings: `ask` (keys `cat:<id>`, `list:<id>`, `rule:<id>`, `name:<host>`) and
  `quiet` (a name and the time until which Preen does not ask). No setting of the window can allow
  anything: only the owner check and the helper's own checks of section 21 do.
- A panel is shown only for a card that section 21 can allow, whose app is a web browser (a list of
  known bundle ids, and their helper processes), one at a time, at most one per site in an hour. Safari
  loads pages through the system's WebKit process, which other apps that show web pages use too, so
  those apps count as a browser here.
- A choice for a name also holds for the names under it. The Lists section shows the names the person
  denied, each with "Ask Again", which forgets the choice for that name. A card
  that gets a panel gets no notification.
- While Ask is on for anything that is on, the window reads the blocked requests every 3 seconds instead
  of every 30.
- New request `fw_list_search` (`id`, `query` of at most 100 characters, lower case, matched anywhere in
  the name): the event `fw_list_found` with `list`, `count` (names in the list), `matched`, and at most
  200 `names` in the list's order. The engine reads the names from the helper as the export does and
  keeps the names of the last list it read while its version is the same.

Not built: a page in the browser; Ask for a request that no browser made.

## 23. Long lists load in pages

Owner's decision, 2026-12-05: a long list never shows an empty space while it reads, and never loads all its
rows at once. This holds for the names of a list (section 22), the firewall log (17.5) and the recorded
requests of one app on the Network screen.

- **The first read.** Until the first answer comes, the place of the rows shows the window's own loading
  state: the turning arc and one quiet line ("Reading the names…", "Reading the log…", "Reading the
  requests…"). A failure is an answer: its words replace the loading state.
- **Pages.** A page holds 200 rows. The next page is asked for when the last row comes into view; there is
  no button for it. While it is read, one small turning arc with "Loading more…" stands under the last
  row. Only one page is read at a time.
- **A failed page.** The rows stay, the failure is one quiet line under them, and a "Show more" button
  asks again. Nothing is asked again by itself after a failure.
- **Names of a list.** `fw_list_search` takes an optional `offset` (0 or more, default 0) and answers
  with the same `offset` and the names from that place on, at most 200. A new search starts at 0 and
  replaces the rows when its first page comes; an answer for an older search is dropped. The sheet holds
  at most 2,000 names; past that it says "Showing the first 2,000. Search to find a name." The line under
  the search field gives the count of matches and no longer names a limit of 200.
- **The log and the recorded requests** keep their cursor (`next`) as it is.
