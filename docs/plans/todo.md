# Open points

Findings from reviews that were not fixed in their step. Each line names the step and the place.

## 2c: threat actions (engine and command line)
- In Quarantine mode a startup plist that could not be moved makes the run say "failed" for an item that is in
  quarantine, and the warning about the exec bit is dropped. Fix with 2c-2. `core/protect/act`.
- The engine does not keep the plans it issued; a plan is checked by its content only. Do with 2c-2 (serve).

## 12a: duplicates on the protocol and the command line
- No test looks at the `progress` events of stage `duplicates` (`read_bytes`, `read_left`). `core/serve`.
- No test plans with a group id of another session, or with `items` next to `dup_group`. `core/serve`.
- Command line tests missing: `--dup-group` as an item id; as the path of an item that is not a copy;
  `--keep K --item K` (every copy `last-copy`); copies that share their space; two groups in order.
- `dupscan.in.jsonl` has no scan without the option, and no copy in `~/Downloads` (`also_in`).
- `preen clean cleanup --dup-group` gives a message that does not name `--dup-group`. `files.go`.
- `dupSelection` maps every unmatched kind to "keep is not a copy in that group". `serve.go`.
- `no-copy-left` prints as a bare code on the command line. `clean.go`.
- Duplicate progress has its own throttle next to the scan's. `serve.go`.
- `dupGroupsOf` works out "share their space" itself; the scanner has its own rule. `files_dupes.go`.
- Downloads notes (`files.downloads`) still print through the fallback text.

## 13a: folder sizes, the tree
- A folder's own entry counts 0 bytes; the blocks of the folder itself are not in the totals. `core/sizes`.
- A dataless folder is not opened (listing it would download it); it is a partial leaf. Say so in design 8.1.
- The node cap cuts a whole level at once, so it can leave room unused.
- Not exercised: a real second device, a real dataless file.

## 7a: vitals for the menu bar
- Network counters are 32-bit and wrap at 4 GB; a wrap counts as 0 for that interval. `NET_RT_IFLIST2` gives
  64-bit counters. `core/vitals`.
- The Trash `no-access` case is tested with fakes only.
- Not wired: request `vitals` (optional `trash` flag), capability `vitals` in `hello`, one reader per session.

## 12b: duplicates in the Files window
- The Duplicates list has no Reveal in Finder (the other Files lists have none either).
- `ProgressEvent.stage` is a plain string, not an enum.
- Notes of rule `files.duplicates` show one generic line, not a text per reason.
- A single copy that carries a `dup_group` (its group has fewer than 2 copies in the list) cannot be ticked.
- The click test checks the footer line, not the button's own label.
- Flaky, not from this step: `WaitingStateTests.stopTwiceSendsOneCancelAndSaysStopping` failed once in a full
  run (`m.isStopping`, InteractionModelTests.swift:289) and passed 3 of 3 reruns. A timing wait to make firm.

## 13b: folder sizes on the protocol and the command line
- Not exercised through serve or the command: cloud-only sizes, the node cap, a cancel during the walk.
- `preen sizes` runs while the Files module is not marked ready.
- Hand test: `preen sizes` on the real home (macOS may ask for access to protected folders).
- The window's volume bar (used, free, purgeable) of design 8.1 is not built; it can read the vitals request.

## 14: folder sizes in the Files window
- The header shows the root's size on disk; the design names no figure there.
- `SizeNode` needs name, kind, both sizes and entries; a node without one fails the decode.
- The search field is hidden on this list.
- A sizes scan is a new session, so the duplicates results go, and the other way round.
- No Reveal in Finder on a row, and no removal from this list (step 15 waits for the owner).
- In the rendered tree screen the content sits low, with a white strip under the footer. Check in the real window.

## 7c and 7d: the vitals request and its rows in the menu bar panel
- A cancel cannot stop a vitals request that waits for the reader; the answer comes when the reading before it ends.
- The serve tests use a fake reader; the real reader runs only in the tests of `core/vitals`.
- A refresh that does not ask for the Trash keeps the last Trash figure.
- The Trash row's Review opens Cleanup, not the Trash group.
- The Network row does not open a Network screen yet (phase 4 builds it).
- The menu bar title has no network speed choice yet (design phase 7, section 1).
- Hand test: open the panel on the real Mac and compare CPU, battery and network with Activity Monitor.

## 16: Files marked ready (dry run on the real home)
- One folder that cannot be read marks the whole group "cannot be read (needs Full Disk Access)", also when
  the group lists items. `Session.Groups` in `core/scanner/session.go`. Say "some folders could not be read".
- `preen sizes --depth 1` on the whole home took 3 min 50 s; a files scan took 23 s. No progress line on the
  command line for the sizes walk.
- A setuid system tool that the system refuses as a whole (login) is counted, not shown; the count has no line
  in the command line output.
- `preen scan all` and the Overview leave Files out; the design of the overview still says "every ready module".
- Hand test: a real clean of one file from the Files window and from `preen clean files --apply`.

## 7e: alerts
- Only Low disk and Memory pressure are wired. Threat, agent and firewall alerts wait for their phases.
- The 30 second loop keeps running while the panel is open (the panel also feeds its readings).
- The Appearance picker draws as a placeholder in the rendered Settings screen.
- Not run: the real notification path (permission, posting, a click on an alert). Hand test.

## 7f: scheduled scans
- An open Settings window probably counts as an open window and puts the size check off. `PreenApp.swift`.
- Only the Cleanup size check has a runner; Protection and the agent check get theirs with their windows.
- Not run: a schedule that comes due in the live app. Hand test.

## 2c-2a: the Protection scan and the keep list on the protocol
- A remove whose read of the list fails says "could not be written". `core/serve/protect.go`.
- Decide what `protect_scan` does in the root helper (whose home, which keep list) with 2d.
- The serve tests use a fake scan; the real scan runs only in the tests of `core/protect/scan`.

## 2c-2b: the Protection plan and run on the protocol
- `protect_plan` answers while an applied run goes on; that plan is dropped when the run ends. Refuse it as busy.
- An applied run that ends with an error keeps the scan, so a new plan can be made from it. Clear it then too.
- A wrong count leaves the plan usable; a root refusal applies to dry runs; a scan is `busy` during a run. Say so
  in the design.
- An item's `note` can name a launch agent file in the home.
- Not run: the real home, a cancel during a run. Seven acting tests run only with `-tags preentest`.

## 2c-2c: Protection in the window
- The keep list cannot be seen or edited in the window (`loadKeepList`, `removeKeep` have no screen yet).
- A scan that finds items but could not read every place does not say so (the engine's verdict is "found").
- The permanent-delete button has no arming delay; the other confirmations have one. `ProtectionView.swift`.
- `ProtectionModel.deletePermanently` is a public var; give it a guarded setter. Cancelling the confirmation
  keeps the choice on until the next scan or run.
- An unknown `choice` value fails the decode of the plan. A stream that ends with no answer says "Preen's
  helper stopped".
- `ProtectionModel` holds `AppModel` strongly. While a plan is made, a blocked sidebar shows the "question is
  waiting" line.
- Not run: the screen in the live window, a real scan of the real home. Hand test.

## 2d-1: the helper acts on root findings
- The root mover's limits stay: `MoveBundle` takes only apps one or two folders below `/Applications`;
  `CheckAct` refuses places outside its list; the Startup module only switches off daemons that are on, so a
  starter in `/Library/LaunchAgents` ends `turn-off-failed`. `core/root`.
- A finding inside a bundle is planned by the bundle's fresh identity; the finding file's hash is not read
  again at plan time. `core/protect/act/root.go` (`rootTarget`).
- The stop skips only pid 1 and the helper; the person's own Preen engine is not named. `root.go`.
- After a failed move, programs that were stopped are not named in the line. `root.go` (`runRootOne`).
- Root findings land in the person's Trash, not the quarantine, so execute bits stay.
- The helper's scan sends no version string and applies no keep list; the window must filter kept findings.
- `stops` lists program paths and `turn_off` the plist path; a dry run counts as done in `protect_execute_done`.
- `rootProtectOps.TurnOff` makes the Startup confirm itself from snapshot and row ids. `core/engine/rootprotect.go`.
- Hand test H-P2-2: built, not run.

## 2d-2: the window removes root findings with the helper
- The Protection screen has no developer Dry run switch; `confirm()` and `confirmWithHelper()` always run for real.
- The helper button shows only after a plan or run named a finding `needs-helper`, not straight after a scan.
- The kept findings are not filtered out of the helper's scan; only picked ids are planned, so nothing kept is moved.
- The person's `protect_scan` and `protect_execute` do not refuse while a root Protection call runs. `core/serve/protect.go`.
- Root's scan cannot be stopped from the window; `stop()` works only for the person's scan. `ProtectionModel.swift`.
- An expired root plan shows the engine's own error line, not `ProtectText.stale`; `expires_in` is not used.
- A helper run started from the results ends on the done screen; the other findings show again after a new scan.
- Not run: the button in the live window with a real helper (hand test H-P2-2).

## 2e: the Overview's Protection group
- The Overview's scan list has no step row for Protection; the Threats card says "Checking…" instead.
- The Threats card has no tick for the whole group and uses the fallback symbol. `CategoryTile.swift`.
- In the confirmation, "Each file goes to the Trash" (about startup items) stands after the threats block; move it up.
- While Protection already scans, the Overview checks it every 50 ms until that scan ends. `OverviewThreats.swift`.
- Stop after some threats were handled keeps the "could not be handled" line, not the "stopped" line.
- Not run: the Overview's quarantine in the live window (hand test H-P2-3).

## 3b-2a: the network requests
- `net_map` loads the geo data on the request loop the first time; a slow disk delays other requests once.

## Gate
- The gate script goes on after a failed Go stage and ends with exit 0. Read its output for "FAIL".

## 3b-2b: the Network screen

- A group shows the app's letter, not its icon: the engine sends no app path in a `net_snapshot` row, and the
  window may not look an app up by bundle id (the source check allows `NSWorkspace` only for known calls).
  Add `app_path` to the row and pass it to `AppIcon`.
- A fading point on the map keeps the count of its last list.
- Without map data the title sits lower than on the other pictures (`network-02-no-helper-no-map`).
- The menu bar panel's Network row does not open the Network screen yet.

## 3b-4: host names
- Names seen before the Network screen first asked are missing: the reader starts with the first request.
- The capture filter skips VLAN-tagged frames, so a Mac on a tagged link learns no names there.
- Names are probably not learned over a VPN (utun): check the link type and family byte order by hand.
- No test reaches `core/netmon/bpf_darwin.go` (the real `/dev/bpf` device); hand test H-P3-1 covers it.
- A neighbour that forges the Mac's own MAC as the source of a frame can still plant a name; the BPF direction flag (extended header) would close it.

## 4a: firewall rules
- Under pf the software update service and the helper are not exempted by name; only the network filter can do that.
- The pf text (`on ! lo0`, negated table entries) is not checked by the real `pfctl` until hand test H-P4-1.
- An allow port rule cancels only the same block port rule; a narrower allow port inside a blocked range does nothing under pf.
- When a table is cut at 200,000 entries, the window is not yet told which rules lost addresses.
- The helper must fill `Inputs.Keep` (DNS servers, gateway) when it calls `Generate` (step 4c).

## 4b: pf engine
- The pf commands and the `Token :` line are from the manual, not run; hand test H-P4-1 proves them.
- After a restart of the Mac the anchor is empty until the helper next runs.
- `PF` has no lock: the helper must run `Apply` and `Clear` one at a time (step 4c).
- The helper must apply the rules again at each start, so that pf is on after a restart (step 4c).

## 4c-1: firewall ops
- A firewall change answers busy while a scan or a run goes on.
- A reply over 512 KiB drops rules from the view (`truncated`); the window must say so.
- Host names, kept addresses and lists are not yet given to `Generate` (4c-2, 4f).
- A failed `Clear` is forgotten when the helper restarts: the firewall is off in the file, so the start runs
  nothing, and only `active` in the reply shows that pf still holds Preen's reference.
- The `error` of `fw_state` can name the fixed firewall folder; the window should show its own words.

## 4c-2
- Under pf a name is learned only while the helper runs (the window is open); the network filter closes this.
- `/etc/resolv.conf` holds only the main resolver; a VPN's own DNS server is not kept.
- A failure to read or write the learned addresses during a change is not reported anywhere; only the start
  and the refresh log it.
- A failed apply is tried again at each refresh (every 15 seconds) while the rules need names.
- When `/etc/resolv.conf` cannot be read for a moment, the kept list is empty for that refresh; keep the last
  good list instead.

## 4d
- Hand test H-P4-3 (built, not run): `sudo preen firewall status`, then
  `sudo preen firewall add --action block --kind domain --value example.org --apply`; the window's list shows
  the rule within 15 seconds; then `sudo preen firewall remove ID --apply` with the id it printed.
- A rule saved by the command line while the helper is off is enforced only when the helper starts.
- The rule file's lock (`firewall.json.lock`) stays next to the rule file for good.

## W1
- The engine still marks rows "local" by its own rule; the window now decides it from the address. Make the
  engine use the same rule (private, loopback, link-local) or drop the field.
- The engine does not send how many rows it keeps when it cuts the list, so the window says "Some
  connections are not shown." without a number.
- A scan the person starts still locks the sidebar (`AppModel.anyBusy`). Decide if Protection should let the
  person move to another page while it scans.
- `ModuleSymbol` and `ModuleArt` have no Protection case; the start page draws its own shield tile.
- Hand test H-W1-1 (built, not run): open Protection, Scan, watch the count rise and the folder change with no
  pause of the window, then Stop. Open Network and check that no gap follows the first row.
- The Network cards show the app's letter, not its icon: the engine sends no app path, and the source check
  allows no NSWorkspace lookup by app ID. Send the app's path in the net snapshot.

## W2
- The model cannot know developer mode, so the system's reason is always shown as "macOS said: <reason>".
- `SetupRules.layout` reads only the helper's state, not `busy`: the press shows as `starting` because the
  model sets that state. Passing `busy` needs a change to `AppModel`.
- Hand test H-W2-1 (built, not run): see the root helper design, "Built: one press installs".

## W3a
- A module's own Scan Again on a screen that shows the Overview's scan leaves the Overview's figures as they were
  (step W3b replaces that module's part of the summary).
- `ModuleModel.personChangedTick` and `OverviewSelection.changedByPerson` decide nothing any more; remove them.
- Startup's "Show in Applications" sets the screen directly and does not take the Overview's result.

## W3b
- A scan of some parts scans the root part of every module again (root ids belong to one root session), so it
  takes as long on the helper's side as a full scan.
- A step in `only` that does not end done has already sent the items it found before it ended. The window must
  drop the items of that step from this stream and keep its own part, which the session also keeps. If dedupe
  left out one of the base's items of that step, the window still shows it; the plan refuses it as unknown.
- A run on a carried module is not held back during the scan; the plan's identity check refuses an item the
  run removed.
- The coordinator's example for finding 3 (`~/Library/Caches/com.baz` as a leftover) cannot happen:
  `~/Library/Caches` is not a leftover location. The test uses a new part of an installed app in `~/Library/Logs`.
- A step skipped by a time limit inside `only` is treated like a failed one: the base's part is kept.
- A carried item keeps the base's "quit <app> to clean" flag. The plan checks the running owner again, but the
  line shown can be out of date until that part is scanned again.
- A note whose rule no module claims is carried when the base had it, so a finding is never hidden. It can then
  show twice if a scanned step finds it again.
- The figures of a step that fell back to the base's part are counted from the items it found before it ended,
  not from the base's part.
- Pruning of old Overview sessions now uses the session's end time, which is its oldest part.
- Not run: the window half (W3b-app); a scan of some parts with the root helper installed (hand test).
- W3b-app: "taken out" items and rows are kept after a swap only where the new result still holds them;
  otherwise the figures would subtract twice. The Done page is not affected (it reads its report).
- W3b-app: the "after cleaning" line stays after a swap only while something taken out is still in the new
  result (a clean that ended during the part scan).
- W3b-app: the scan time of the Overview stays the old one unless every step was scanned again, so the
  "from the Overview scan at" line shows the oldest part. The engine's end time is not sent to the window.
- W3b-app: the person's changed groups are cleared only by a full scan, not by a part scan.
- W3b-app: a part scan waits while a module asks or runs on the Overview's session, and a run that starts
  stops it and asks again afterwards.
- W3b-app: the window accepts the carried and scanned steps in any order; the engine and window briefs
  differ on the order (rule 9 of section 22 against the window brief).
- Not run (W3b-app): a part scan against the real engine (only scripted streams), and a hand test of the
  spinner and the quiet line.

## 4f
- The helper reads and checks each list file (signature and body) at every refresh while names are needed,
  every 15 seconds. The body is parsed twice, once by the kind's check and once by `DecodeBlocklist`. Cache by
  file size and time, or parse once.
- The pf guards are loopback, the local network, the kept addresses and `on ! lo0`. There is no separate guard
  for the helper's own or the update service's addresses; a list that names the update host blocks it.
- `make data` needs `TRACKERS_SOURCE` and `MALWARE_SOURCE` as well as the names and licences, because
  `--source-name` is required.
- `preen firewall status` keeps its "Lists on:" line and adds one line per list below it.
- Not run: `make data` with `BLOCK_SRC` (it signs with the key in Vault); the helper with real list files.

## 4e
- `FirewallMath.domain` takes the last two labels of a host. It does not know public suffixes, so for
  `www.example.co.uk` the Block sheet offers `co.uk`. Use a public suffix list, or leave out the domain choice
  when the last label is a two-letter country code and the label before it is short.
- After a change the window shows the helper's reply and does not send `fw_list` again. If the reply and a
  fresh read could differ (a refresh between them), read again after each change.
- The Block sheet's app choice is always offered when the group has a bundle id. pf cannot carry it out; the
  note says so. Hide it, or keep it, once the network filter exists.
- The Add Rule dialog has no app field: an app rule is made only from the Network screen.
- Not run: the Firewall screen against a real helper and pf.

## 4f review

- `core/firewall/service.go` `loadLists`: each refresh and each `fw_state` reads, checks and parses both
  list files again. Skip the load when the file's size, time and inode did not change.
- `core/serve/fwroot.go`: the check takes `available` true with empty texts and 0 domains; refuse it.
- `unicode.IsControl` lets U+2028 and the bidi override characters through in `netText` and
  `datafile.oneLine`; refuse them too.
- `preen firewall status` reads the list files itself, not what the helper holds.
- No list data is shipped yet: the sources and licences are the owner's choice.

## N1
- `core/netmon/release_test.go` must learn `bytes_darwin.go`: skip it in the generic loop of
  `TestReleaseGuard`, as `sockets.go` is skipped. `TestPCBFileGuard` in `bytes_test.go` holds its own check
  (only `sysctlbyname`, read only, only the two list names, Go imports only `unsafe`).
- Run as a person, `net.inet.tcp.pcblist_n` lists only that person's own sockets (netstat has the private
  entitlement `com.apple.private.network.statistics`). Without the helper the engine gets sizes only for its
  own sockets, which means none. Not checked: whether root sees every socket.
- `AddOpen` keeps the counted-ahead bytes per app, not per request: while a request whose bytes were counted
  ahead is still open, another request of the same app that ends can take them back, so the app's totals lag
  until the first one ends. Exact per request needs the request's Seq in `AddOpen`.
- `History` holds the store's lock while it reads, at most 32 MiB per call (`HistoryReadBudget`); a rare app
  then needs several calls, some of them empty pages. A page that ends exactly on the app's oldest request
  still gives a `Next`, which leads to an empty page.
- A socket shared by two pids after a fork is two flows to the recorder, so its bytes are counted twice.
- A failed `Append` loses the request from the totals, so the totals shown go down when it ends.
- After a crash, `LastSeq` from `totals.json` can be lower than the sequence numbers already given out, so
  numbers can repeat (in another epoch).
- `History("other")` gives nothing: the requests of a folded app keep their own key.
- A request the recorder sees but `Valid` refuses (a name too long, a bad country) is counted in `Missed`.
- `Recorder.Clear` forgets open requests; a connection still open is recorded again as new, with its full
  byte counts.
- A request shorter than one tick (2 seconds) can be missed until step 4g.
- Step N1b: the helper starts recording only when something first talks to it after a restart; its launchd
  plist has no `RunAtLoad` or `KeepAlive`.
- Step N1b: the idle hold means the helper never exits by itself while it records.
- Step N1b: an app's `requests` counts only ended requests; an open one shows only in `open`.
- Step N1b: `sizes` can change from tick to tick when the socket table matches no other user's flow.
- Step N1b: the port of an incoming request is the remote end's port, mostly an ephemeral one.
- Step N1b: `net_history` goes to the helper only after a helper `net_live` answer; before that it reads the
  engine's own store.
- Step N1b: `netmon.SocketBytes` builds on darwin only; the engine and helper are darwin only, so no stub.
- Step N1b: the engine's check of a remote address repeats `nethist.Request.Valid`; a test cannot show the
  engine's copy alone refusing one.

## N2
- The "Record network history" setting is not built: the engine has no request to turn the recorder on or off
  yet. Add the setting when it has one.
- The wire has no app on a request, so a map place names its apps only from the apps' five recent requests. Add
  the app's key to each `net_live` event to name every app.
- The window reads the names of design 12.4 (`total_in`, `total_out`, `last_at`, `dropped_before`); the recorder
  today says `bytes_in` and `last`. Align the serve layer with 12.4 when it is built.
- Times on the wire are read as Unix seconds or as RFC 3339 text; settle on one when the serve layer is built.
- `net_history` always sends `before`, empty for the first page.
- Clear History has no hand test yet: run it on a test Mac once the engine answers `net_history_clear`.

## Gates
- `TestPerformanceScalesLinearly` (core/protect/scan) fails when other test runs load the Mac (seen in the 4f gate, passed alone). Make it compare with a wider margin or run it alone.
- `TestANewerHelperRaisesTheFloor` (core/cmd/preen-helper) failed once in 8 under load ("the connection was dropped, no reply"), and passed 16 of 16 on the last commit and on the new code when the Mac was idle. Find out whether a dial can come before the listener is ready.
- The light gate did not run `core/linkcheck`, so the 4f commit linked package helper into `cmd/preen`. Fixed with `core/helper/fwlists`. Add `./linkcheck/` to every light gate that changes `core/cmd` or `core/helper`.

## N1b review
- `core/serve/nethist.go` `ownRecorder` opens the store while it holds `histMu`; open it outside the lock.
- A `net_history` that runs while the engine's own recorder is closed for the helper gets "could not be read" once.
- A helper whose store did not open answers `recording` false, and the engine then stops its own recorder for
  good: nothing records. Decide against design 12.2 whether the engine should record its own apps then.
- The helper's `net_history` reply is not cut to 512 KiB as `net_live` is.
- `requests` of an app counts only ended requests.

## F1
- `Service.Blocked` answers for the address tables only. A connection that only a port rule drops reads as not
  blocked. Port lines (`block drop ... proto tcp port N`) could be matched from the applied anchor; not done.
- The flow source does return a TCP connection still connecting: `netmon` keeps every socket with a remote
  address, and `SYN-SENT` is one, so a dropped attempt is seen while it retries. Not exercised against real pf
  (hand test H-F-2).
- `blocked` of an app counts ended requests only, as `requests` does: an attempt still retrying is in the list
  `blocked` but not yet in the app's count.
- Only outgoing flows are marked: TCP still connecting (`SYN-SENT`) and UDP. An incoming flow and a TCP flow
  first seen past connecting are never marked, as pf let them through. An outgoing UDP flow that began before
  its address was blocked still reads as blocked, since UDP has no state to tell them apart.
- The marks are taken when a flow is first seen. A rule added while a connection is open does not mark it, and a
  rule removed does not unmark it.
- A Mac's own interface address in a block table would read as blocked though pf passes it on `lo0`; only
  loopback addresses are left out.
- An engine with a helper of an earlier build gets no `blocked` list and sends the window an empty one.
- `EnsureDefault`, H-F-1 and H-F-3: built, not run on a real helper.

## F2
- The Firewall row on the Protection page shows only on the start page and the results page, not while a scan runs.
- A blocked row's app icon is found by the app's name in `net_live`'s apps; a blocked request has no path of its
  own, so an app no longer in that list shows the letter tile.
- A blocked row shows the time only (as the cards do); requests from an earlier day show no date.
- The Firewall screen also asks `net_snapshot` every two seconds while it is open, since it shares the Network
  screen's loop; it uses only `net_live`.
- `AppIcon` now gives a process outside a bundle the icon of its file, so Memory's process rows show that icon (or
  the macOS tile) instead of the process tile once it loads.
- H-F-2 (a red point and a Firewall row for a blocked test domain): built, not run.

## F2, after the review
- The "by ..." text of a Blocked row is cut in the middle when it is long; give it its own line.
- Zoom and a point per city on the map, as Aviary has: waits for the owner's answer.

## G1
- The window must relay the new helper ops `fw_list_add`, `fw_list_remove`, `fw_list_names`, `fw_category` and `fw_log` (app side, other builder).
- A list sent in parts is staged one at a time, owned by the helper connection; a part 0 from another connection drops the old staging. Decide whether that is enough.
- `preen firewall` on the command line does not show own lists, because it cannot read the root lists folder.
- `ParseListFile` counts a comment line as skipped; the import answer's `skipped` then counts comments too. Decide whether it should.
- A helper reply that the engine refuses (for example unsorted names in `fw_list_names`) ends as an error to the window, and the engine's request waits for its timeout.

### G1, after the review
- `firewall-lists` is announced whatever the helper's version; an older helper answers the new requests
  with "unknown op" and the window shows that text.
- A list in parts is not dropped when its connection closes; it stays up to 60 seconds.
- A hosts line that starts with any address is taken; design 17.3 names only `0.0.0.0` and `127.0.0.1`.
- Names with letters outside ASCII are skipped on import, counted, and not named to the person.
- `TestAllowListKeepsGuards`: the allow list's name resolves to nothing, so only the block half is tested
  (`TestAllowListWinsOverBlockList` covers the allow rule).
- An `fw_log` request that names a removed list passes with its id; the window says "A removed list".

## G3 and G4
- The log names a rule by its id ("by rule 0123…"); show the rule's value (the domain or address) instead.
- An own list shows no date: `fw_state` carries none.
- A Memory read whose stream ends with no event leaves the page on its loading state.
- The Overview and Malware scanning pages keep their own header layout.
- `AppModel.filesBusy` ignores the Overview's own Large Files scan.

## H1, H2, I1, I2 (cities, geography rules, Blocked cards, the Network list)
- `geo_blocked` is cut at 400 places with no flag while 2000 rules are allowed; say so in the reply.
- A city's ranges are found by a scan of the whole table per city, and the helper keeps them all in
  memory; index the table by city and cap the cache.
- A new city table is used only after the helper restarts.
- Many big cities may pass pf's limit of table entries; check the count and give the rule a reason.
- `geo_search` runs in the request loop and folds every city name per call; build the folded names once.
- The rule file's version stays 1, so an older Preen refuses a file that holds `off` or a city rule.
- A replace through `fw_change` takes `off` from the client; the window only adds and removes today.
- The engine parses the city table twice at start (the content check, then the load).
- The relay does not check a geography list's name against the catalogue, nor that `geo_blocked` is
  empty while the firewall is off.
- An allow rule for a country does not take a blocked city of that country off the red layer.
- The log's filter menu has no entry for the Geography category or its list.
- The Add Rule sheet asks `geo_search` once more when it appears.
- A category whose only list is unavailable reads "0 of 0 on".
- A Blocked card names a rule by its value only; requests with no app share one "Unknown app" card.
- "Remove…" on a Network card counts a person's own launch agent as removable by its scope alone.
- The window steps H2, I1 and I2 had no separate review.
- A timed allow from a host card is sent as a domain, so its subdomains open too; pf matches by address, so
  every name at that address opens. Let `until` take the kind host and say in the sheet that the address opens.
- A timed allow lasts past its end while the helper does not run (a crash, the `exit` request) or the Mac
  sleeps over the end; the next start or Refresh takes it out.
- The timer of the timed rules: a timer that fires while a change holds the lock can leave a second timer,
  which costs one extra save.
- A rule row can show "Allowed until" after that time, until the next state arrives.
- A blocked notice: the first read after a start with no data yet can announce old history; `seen` grows
  without limit.
- The alert watcher asks the firewall state every 30 seconds while there is no helper.
- A port block rule wins over a timed allow. No page in the browser for a blocked plain http site.
- The window steps K1 and K4 had the engine client reviewed, not their layout.

## Ask before allow (design 22), from the review of 2026-12-05
- A name in two lists asks by the newest blocker only; decide by every blocker.
- Hand-prove that the owner check shows in front when "Allow" is pressed in the panel while Preen is not active.
- The countdown runs if the pointer already rests over the panel when the next card shows; test the pointer place in the tick.
- A queued card is shown even if Ask was turned off for it meanwhile; check again before showing.
- The panel's view is rebuilt four times a second; rebuild only when the progress changed.
- The engine keeps the names of the last searched list for its whole life, and two searches at once both read the list.
- `AskPanelController` has no tests; no watcher test with "Tell me when a site is blocked" off.
- Apps that show web pages through WebKit count as a browser; tell Safari apart when the engine can name the responsible app.
- While Ask is on, the blocked requests are read every 3 seconds; measure the cost on battery.

## Long lists in pages (design 23), from the review of 2026-12-05

- The match count under the names search belongs to the old words until the first page of the new words comes.
- The names search always sends `offset`, even 0; an older engine refuses the field.
- Network history: a page with no rows but a cursor stalls; give it the "Show more" of the log.
- Network history: reopening the same app while a page is read can mix the rows of the two reads.
- Two UI tests failed once each in a full run and passed alone (`InteractionClickTests` plan scroll, `WaitingStateTests` stop twice).
