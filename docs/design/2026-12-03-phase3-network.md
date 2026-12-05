# Phase 3: Network monitor and map

Date: 2026-12-03. Part of `docs/plans/2026-12-03-whole-system.md`, phase 3, with Kousha's answer 4 (the
helper may read DNS names and the TLS server name, names only, never content) and answer 5 (data in Preen's
own signed format).

## 1. What the person sees

A new screen, Network, in the sidebar after Startup.

- **Map** at the top: the world, drawn from Natural Earth country shapes. Each remote address that an app
  talks to is a point at its country. A new connection lights a point that fades over 30 seconds unless
  traffic to that country continues. No point for local network or loopback addresses.
- **List** below, grouped by app (icon and name, as in the other screens). Each row: host name (or "no
  name"), IP address, country (flag and name), remote port with its service name where known (443 "HTTPS"),
  kind (TCP or UDP, outgoing or listening), and since when. A group header shows the app's number of
  connections. Rows are sorted by most recent.
- A quiet line under the map: "IP geolocation by DB-IP (db-ip.com), CC BY 4.0." (the licence asks for it).
- Without the helper: only the person's own apps are listed, and a quiet line says "Install the helper to see
  every app and the names of the hosts." Host names come only from the helper (section 3).

The screen updates every 2 seconds while it is open and stops when it closes. Nothing is stored on disk:
the list lives in memory and is gone when Preen quits.

## 2. Where the facts come from

**Connections.** For each process, the open sockets through `proc_pidinfo(PROC_PIDLISTFDS)` and
`proc_pidfdinfo(PROC_PIDFDSOCKETINFO)`: protocol, local and remote address and port, TCP state. The person's
engine reads its own user's processes; the helper reads every process. Only sockets with a remote address,
or TCP sockets in LISTEN, are shown. The app of a process is found as in the Memory screen (its bundle, or
the program's name).

**Country.** A table of IPv4 and IPv6 ranges to country codes, data kind `geoip`, a binary body in Preen's
data format (phase 2, section 1). It is made from DB-IP Lite country data (CC BY 4.0). The first file is
converted from the table Kousha's own Aviary already holds (`geoip.bin`, made from DB-IP Lite
`2026-12`), so no download is needed; the build tool `preen-data` gets a `geoip` kind that reads that
layout. Lookup is a binary search over sorted starts, as in Aviary.

**Map shapes.** Natural Earth 110m land and countries (public domain), data kind `geomap`, binary body,
converted from Aviary's `geomap.bin`. Each country also has a point for its dots (see section 7: the label point stored in the file).

## 3. Host names (helper only, answer 4)

The helper learns names in two ways, and keeps nothing else:
- **DNS answers.** A BPF reader on each active interface takes UDP and TCP packets from port 53. It reads
  only the question name and the A and AAAA answers, and records "this IP was given for this name".
  An answer counts only if it matches a query the Mac sent: the reader also sees the outgoing queries (to
  port 53) and keeps each for 5 seconds (at most 4096). A response is accepted once, only inbound, from the
  resolver and to the port the query used, with the same transaction ID, question name and type. Loopback
  packets count only when the resolver is on the Mac. Any user may serve port 53, so without this one
  packet could make another server look like `apple.com`.
- **TLS server name.** For outgoing TCP to port 443, the first packet's ClientHello is read only for its
  `server_name` extension. A ClientHello longer than the first packet is read as far as it goes; the name
  counts only if its whole extension is in that packet.

Rules:
- The BPF filter is fixed in the helper (UDP and TCP to and from port 53, and TCP to port 443); no client
  sets it. Packets are read into a fixed buffer, parsed with bounds checks, and dropped; no
  payload is kept, logged or sent.
- The name map holds at most 8192 entries for at most one hour, in memory only.
- DNS over HTTPS or TLS, and QUIC, hide names; those rows show "no name". Preen does not do reverse
  lookups (they would send the address to a DNS server).
- There is no separate request for names. The engine's `net_snapshot` to the helper carries `names: true`
  when the person wants names. The helper then starts its reader if it is not running, and puts `host` on
  each row it holds a name for. This keeps one round trip per refresh, and no list of addresses crosses
  the boundary.
- The reader runs until a `net_snapshot` comes without `names`, or until the helper exits (10 seconds
  after its last connection). Either way the reader stops and the name map is dropped.
- Settings has "Show host names" (on). Off means: the window stops asking for names, and on the next
  refresh the helper stops reading and drops the names.

## 4. Engine and helper requests

| Request | Does |
|---|---|
| `net_snapshot` | The connections now: process, app, protocol, addresses, ports, state; with the helper, every process, else the person's own |

`net_snapshot` takes one optional field, `names` (true or false). With `names: true` the engine passes it to
the helper, which adds host names (section 3).

Helper op: `net_snapshot`, whose only field is `names` (a boolean; any other field is refused, and no other
op takes `names`). It does not change the Mac.

Command line: `preen net [--json] [--watch]` prints the list once, or every 2 seconds with `--watch`.

## 5. Tests

- Socket listing: a test process opens a TCP listener and an outgoing connection to it; the snapshot shows
  both with the right ports.
- GeoIP: lookups at range starts, ends and gaps, IPv4 and IPv6, a damaged table refused.
- DNS parser: answers with compression pointers, loops refused, truncated packets, A and AAAA; ClientHello
  parser: SNI found, absent, truncated, oversize length fields. Fuzz targets for both.
- Name map: cap and expiry.
- Window: the list groups and sorts, the map points fade, the screen stops polling when closed.
- Hand test H-P3-1 (built, not run): with the helper, open a few sites in a browser; their names, countries
  and points show.

## 6. Not in this phase

Bytes per connection (needs the Network Extension), blocking (phase 4), history over time.

## 7. Built in step 3b-1: layouts and decisions

Package `core/geo` reads two bodies, both from Aviary's tables, all numbers big endian. Data kinds `geoip` and
`geomap` carry them as `encoding: binary`; `preen-data build --kind geoip|geomap --source FILE` checks the source
with `core/geo` before it signs.

- `geoip`: `AVGI`, version 1, 8 ASCII bytes with the month (space padded), u16 country count N (1 to 256), N
  two-letter codes (code 0 is `ZZ`, unknown), u32 IPv4 count, u32 IPv6 count (each 1 to 2,000,000), the IPv4
  starts (u32), their country indexes (1 byte each), the IPv6 starts (top 64 bits, u64) and their indexes. Starts
  rise strictly and the first is 0; an index must be below N; the body has exactly the size the header gives.
  Index 0 is "no country".
- `geomap`: `AVGM`, version 1, u16 country count (1 to 512), per country the code, a name length byte, the name
  and the label point (two i16, hundredths of a degree); then u32 ring count (at most 4096) and per ring a u16
  point count (at least 3) and the points. At most 400,000 points. Codes rise strictly; nothing may follow.
- Lookup: loopback, private, link-local, multicast, unspecified, carrier-grade NAT, benchmarking, reserved, unique
  local, NAT64 and documentation ranges never get a country, whatever the table says.

Decisions:
- The map file does not tie a ring to a country (the rings are the land outline). The dot of a country is
  therefore the label point stored in the file (Natural Earth's own label point for the country's main shape),
  not a point worked out here.
- `preen data status` lists `geoip` and `geomap` when present. When absent they are left out and do not change the
  exit code, because the network data is optional; the malware kind keeps its "Reinstall Preen" line.
- `preen net` prints the DB-IP licence line only when a geoip table is loaded. Without one it says so.
- Direction. A listening TCP socket is "listening" and shows its local address and port, never a country. An
  established TCP row is "incoming" when the same process listens on its local port (on the same local address
  or a wildcard one); it shows the visitor's address and country and the local port with its service name.
  Every other row is "outgoing". UDP rows are "outgoing".
- Only the processes of the user the command runs as are shown. Under `sudo` that user is root, so root's own
  processes are shown, not the person's; the whole-Mac view comes from the root helper. Processes of other users are neither listed nor
  counted as unread; `unread` counts only own processes whose sockets could not be read.
- A process with more open files than netmon reads (4096) sets "partial": its sockets beyond that may be
  missing, and `preen net` says so. This, not the 20,000-socket cap, is why a short list can be flagged as cut.
- Teredo (2001::/32) and 6to4 (2002::/16) addresses get the table's country for the tunnel prefix, not the
  country of the IPv4 address inside. Accepted for now.
- `preen data status` shows "N bytes" for the binary kinds. A geo kind is left out only when neither its
  built-in file nor an update file exists; a file that is there but unusable is shown.
- A connection has no time yet, so rows sort by app, address, port and protocol; "most recent first" waits for
  the helper's data. A listening row shows its local address and port.

## 8. Built in step 3b-2a: the protocol

`preen serve` offers the list and the map. The row logic moved from `preen net` to the package `core/netview`,
which both use; `preen net` prints the same as before.

- Capability `network` in the hello answer, after the others.
- `net_snapshot` (`{"type":"net_snapshot","request_id":"…"}`) answers an event of type `net_snapshot` with the
  fields of `preen net --json`: `rows`, `geo_data`, `helper`, `unread`, `truncated`, `partial` and `notes`.
  Each row has `app`, `bundle_id`, `pid`, `host`, `ip`, `country`, `country_name`, `port`, `service`, `proto`,
  `direction` and `state`; empty optional fields are left out. `rows` and `notes` are always arrays. The request
  can be cancelled (`cancelled`).
- If the connections cannot be read, the answer is the error `net-failed`, "the connections could not be
  read". The raw error goes only to the engine's diagnostics, because it can hold a path.
- `net_map` (`{"type":"net_map","request_id":"…"}`) answers `available` (false when no map data is
  installed), `countries` (each with `code`, `name`, and its label point `lon` and `lat`) and `land` (rings of
  `[lon, lat]`). All are in degrees. Both arrays are empty, never null, without map data.
- The engine loads the country table and the map once, on the first of these requests, and both share it.
- The window asks for the map once and for a snapshot every 2 seconds while the Network screen is open.
- `helper` is always false and rows have no `host` until the helper step.

## 9. Built in step 3b-3: every process through the helper

- Helper op `net_snapshot` takes no field but `id` (and, since step 3b-4b, `names`); any other field is `bad-request`. It passes the gate of every
  op (floor, person, administrator) and takes no job slot, so it answers during a scan or a run. It reads every
  process with `netview.TakeAll` and changes nothing.
- The reply has `rows`, `unread`, `partial` and `truncated`. Each row has `app`, `bundle_id`, `pid`, `ip`,
  `port`, `service`, `proto`, `direction` and `state`. The helper never sends a country; it sends a host only when asked (section 10).
- Caps: at most 4000 rows; a reply over 512 KiB keeps half its rows until it fits. Either sets `truncated`;
  size is never an error. The helper clips `app` and `bundle_id` to 256 bytes and `service` and `state` to
  32, turns control characters into spaces, names an app with no name "process N", and leaves out a row
  whose address does not parse.
- A failed read is `failed` with "the connections could not be read"; the raw error goes to the helper's log.
- When the helper is ready the engine relays `net_snapshot` with a 5-second limit, one call at a time; a
  second request meanwhile reads the person's own. The engine checks the reply: at most 4000 rows, `ip`
  parses, `proto` is TCP or UDP, `direction` is outgoing, incoming or listening, `state` is at most 32
  lower-case letters, `_` or `-`, `app` is 1 to 256 bytes, `bundle_id` at most 256 and `service` at most 32,
  none with a control character, `pid` above 0, `unread` and `partial` not negative. An unknown field, such
  as `country`, refuses the reply too. One bad row refuses the whole reply.
- The engine looks up each country itself, sets `helper` true and gives the licence or no-geo note, not the
  "Install the helper" note.
- Any failure (not ready, timeout, error, refused reply) falls back to the person's own connections with
  `helper` false and one diagnostics line; the window never gets an error for it. A cancel of the window's
  request relays a cancel and answers `cancelled`.
- The window passes the op on without knowing its name. It carries at most 512 KiB per helper message, which
  is why the helper cuts its reply at that size. A state may hold digits (`fin-wait-1`). After a cancel the
  engine answers at once and does not wait for the helper.

## 10. Built in step 3b-4b: host names from the helper

The learner (`netmon.Learner`) reads each packet once, in this order, and keeps no payload:
1. To port 53 from an address of the Mac: a DNS query (for TCP, the whole message after its 2-byte length).
   It is held for 5 seconds by resolver, client port, ID, name and type.
2. From port 53 to an address of the Mac: a DNS answer. It counts only if it matches a held query (same
   resolver, port, ID, name and type), and only once. Each address in it gets the question's name, never a
   CNAME target.
3. TCP to port 443 from an address of the Mac, with data: the server name of the TLS hello names the
   destination address.
4. Anything else is dropped.
"An address of the Mac" is an address of a listed interface; a loopback address counts only on a loopback
interface.

The direction of a frame comes from the link, never from the addresses alone, so a neighbour cannot pose as the
Mac. A query and a hello count only on a frame the Mac sent, an answer only on one sent to it. On Ethernet the
interface's own MAC decides (source: sent, destination: received, anything else dropped), and an Ethernet
interface without a MAC is not read. A loopback interface is the Mac to itself. On any other link (a VPN's
utun) exactly one side must be the Mac's address. A loopback address on a link that is not loopback is dropped.

The filter (`netmon.Filter`) is a fixed classic BPF program for Ethernet and loopback (null) links; any
other link is not read. It keeps at most 2048 bytes of a packet and accepts only: IPv4 that is not a later
fragment, or IPv6 whose next header is TCP or UDP; whose captured packet holds the whole IP length; with
UDP or TCP from or to port 53, or TCP to port 443. A test runs it in a small interpreter, including every cut
length of a good frame.

The reader (`netmon.Reader`):
- Reads at most 8 interfaces that are up and have an address. Interfaces with an address beyond their link
  (loopback included) come first, so the ones that carry traffic are read.
- Lists the interfaces again every 30 seconds: new ones are opened, and the Mac's addresses are updated.
- Opens `/dev/bpf0` to `/dev/bpf255` read-only, takes the first that is free, asks for a 1 MiB buffer and
  keeps what the kernel gives. It sets the interface, immediate mode, the filter and a 1-second read
  timeout, so a loop can stop. It never sets promiscuous mode and never writes.
- An interface that does not open is skipped, with one line in the helper's log. A device whose read fails
  is closed and opened again at the next listing.
- `Stop` closes every device, waits for the loops and drops all names. The helper stops the reader when it
  exits.
- The package's release test lets only `bpf_darwin.go` import `unsafe` and make a system call, and only as
  an ioctl with one of the BPF options listed above.

The host check. The helper sends a host only if it passes the engine's check, and the engine checks it
again: at most 253 bytes, lower case, labels of 1 to 63 letters, digits, `-` or `_`, at least one dot, and
not an address. A listening row never has a host. A bad host, or any host when the request did not ask for
names, makes the engine refuse the whole reply and show the person's own connections.

Hand test H-P3-1 (built, not run): with the helper installed, open the Network screen with "Show host names"
on, then open three sites in a browser. Their names appear within a few seconds.

## 11. Built: the page in the app's style, 2026-12-04

**Why there was a hole after the first row.** A row's id was pid, protocol, direction, address and port.
Equal connections had the same id, so the lazy list could not place them and left a gap.

**One line per app, host, port and direction.** Equal connections are merged into one line (`NetLine`).
A merged line shows "×5". The address line shows the one address, or "N addresses". Each line has its own
id, so the gap cannot come back. The app's header still counts every connection.

**"local".** The window decides it from the address: "local" only for a private, loopback or link-local
address (and only when every address of the line is one). A public address without a country shows nothing.

**Header.** The title, one sentence, then one quiet line that joins the notes: the map and country data
line (said as one when both are missing), the engine's notes (the DB-IP credit stays), "Some connections are
not shown." and the refresh line. No warning look.

**Cards.** One card per app with its letter icon (the engine sends no app path yet). The place, port and kind columns have fixed widths, so they line
up in every card. The page scrolls up and down only.

## 12. The live map and the history (owner's decision, 2026-12-05)

The owner's words, in short: the Network screen is a live world map. A request from this Mac drops a point
at the place of its address. A place that is called again grows. A place that is not called fades slowly.
Each request sends a soft ripple from its point. The list shows one line per app with its icon and its last
request; the app that just made a request moves to the top. Opened, an app shows its last five requests
(the domain, or the address when there is none, and the size). "Open…" shows every request recorded since
the first day. Only metadata is kept, never content. Closed, an app shows one total size since recording
began. This replaces sections 1 ("Nothing is stored on disk") and 6 ("history over time", "bytes").

### 12.1 What a request is

One connection of one process to one remote address and port, from the moment it is first seen until it is
gone. Listening sockets, loopback and the local network are not requests and are not recorded.

Its record: when it began and ended, the app (key, name, bundle id, bundle path), the host name when the
helper learned one, the address, the port and protocol, the direction, the country, the place (12.3), and
the bytes received and sent. Nothing else: no path, no header, no payload.

### 12.2 Who records, and where

- With the helper: the helper records every app, all the time, also while the window is closed. It stays
  running while recording is on. Store: `nethist/` in the helper's own root-owned data folder. The window
  reads it only through the engine and the helper.
- Without the helper: the engine records the person's own apps while Preen is open. Store: `nethist/` in
  Preen's folder in the person's Application Support. A quiet line says "Install the helper to record every
  app, also while Preen is closed."
- Never both: when the helper answers, the engine does not record.
- Setting "Record network history", on by default, with "Clear History…" (a real removal of Preen's own
  history files, after a confirmation that gives the first date and the size).
- "Since the first day" means since recording began on this Mac. The screen says the date.

Files: one append-only file per day of JSON lines, one line per ended request, and `totals.json` (per app
and overall: requests, bytes in and out, first and last time), written with a temporary file and a rename.
An open request is counted into the totals every 60 seconds, so a crash loses at most a minute. A reader
refuses a line over 4 KiB, an unknown field, a bad address or a time out of order, and skips that line with
a count; the count is shown ("N records could not be read."). When the details pass 512 MiB the oldest day
is dropped; the totals stay, and the list says "Details before <date> were dropped to save space."

### 12.3 Bytes and places

- Bytes per connection come from the system's socket table (`net.inet.tcp.pcblist_n` and the UDP one, the
  source `netstat -b` uses), matched to a connection by its two addresses and ports. When the table cannot
  be read, sizes are left out and one quiet line says so. The Network Extension (step 4g) later gives exact
  flows; the recorder takes its facts from an interface so that step can feed it.
- The recorder looks every 2 seconds. A request shorter than that can be missed until step 4g. This is in
  the todo and is said nowhere in the window as a fact it does not have.
- Place: with city data (a new data kind `geocity`: address ranges to a place with a name, a country and a
  point) the point is the city. Without it, the point is the country's label point, as today. The file is
  signed and checked like the other kinds.

### 12.4 The wire (capability `network-history`)

- `net_live` with `after` (a sequence number, 0 at first): answers `net_live` with `epoch` (new each time the recorder starts; a new one means the window starts
  again from 0), `seq`, `since` (the
  first day), `total_in`, `total_out`, `recording`, `sizes` (false when 12.3 has no bytes), `unreadable`,
  `apps[]` in the order of the last request, newest first (`key, name, bundle_id?, path?, last_at,
  requests, bytes_in, bytes_out, open`, and `recent[]`, at most five) and `events[]`: the requests that
  began after `after`, at most 500, each with `seq`. A request is `{seq, at, ended?, host?, ip, port,
  proto, direction, country?, country_name?, place?, lon?, lat?, bytes_in, bytes_out}`.
- `net_history` with `app` (a key from `net_live`), `before` (a cursor, empty at first) and `limit` (1 to
  200): answers `net_history` with `requests[]`, newest first, `next` (empty at the end) and
  `dropped_before?`. The engine refuses a key it did not send.
- `net_history_clear`: after the window's confirmation; answers the empty `net_live`.
- The helper's replies are checked by the engine as strictly as its other replies: counts, lengths, valid
  addresses, coordinates in range, sizes not negative.

### 12.5 The window

- **Map.** A point per place. Its size grows with the requests to the place in the last hour (3 points
  plus 2 per doubling, at most 14). Its strength is 1 at a request and falls to 0.15 over 10 minutes; a
  place called at least once since the window opened never goes below 0.15, so the map keeps what was seen.
  Each new request starts one ring at its point: it begins after a random wait of 0 to 400 ms, grows to
  about three times the point over 1.4 to 2.2 seconds (random) and fades as it grows, so the rings are soft
  and never in step. With Reduce Motion the point only brightens. The five places called last carry their
  name next to the point; pointing at any point shows its name, its requests and its apps.
- **List.** One card per app, in the engine's order; a card moves up with an animation when its app makes a
  request. Closed: the app's real icon (from `path`; the letter icon when there is none), its name, its
  last request (host, else address; the place; how long ago) and its total size since recording began.
  Opened: the last five requests, each with host or address, size and time, and the "Block…" button of step
  4e. "Open…" shows a sheet with every recorded request of the app, newest first, loaded 200 at a time:
  time, host, address, port, country, received, sent.
- **Header.** One quiet line: "Recording since <date>. <size> in total." and the notes as before.
- **Cut an app off.** Each app's card with a bundle id has a switch "Internet" (on by default), shown when
  the engine has the firewall. Off adds the firewall rule "block, app, both ways" for the app after the
  owner check; on removes that rule. The rule's reason from the engine is shown under the switch as it comes.
  Today that reason is "Needs the network filter. Turn it on in Settings.": pf cannot tell apps apart, so the
  rule is kept and applies only once the network filter (step 4g) is there. The window never says "blocked"
  for a rule the engine reports as not enforced.
- Nothing here has a warning look. The page scrolls up and down only.

### 12.6 Tests and what is not run

Store: write, read, rename safety, the refusals, the size limit, totals after a crash. Recorder: begin,
end, bytes, never local, never twice with the helper. Wire: the strict check, a foreign key refused, paging.
Window: order by last request, the move, sizes, the five, paging, the ring times within their ranges,
Reduce Motion. Not run by a test: the real socket table of this Mac (a read-only hand check), the helper
recording over days.

### 12.7 Built in step N1

- `netview.Flows` gives each connection with its pid, uid, program path and both addresses; `ToFlows` turns
  them into recorder flows. The app key is the bundle id, else `path:` and the program path, else `name:`
  and the name. A key over 255 bytes falls to the name. `sizes` is false when the socket table was not read,
  matched nothing, or matched none of another user's flows.
- The helper records when it runs at its own build (not as an older floor), in its own folder
  `/Library/Application Support/Preen/nethist`. It ticks every 2 seconds and holds the idle timer while it
  records. Ops `net_live` (`after`), `net_history` (`app`, `before`, `limit`) and `net_history_clear`
  need an administrator. A bad cursor, limit or app is `bad-request`; a `net_live` reply over 512 KiB drops
  recent requests, then older events, then apps, and says `truncated`.
- The wire adds two fields to 12.4: `missed` (connections not recorded) and `truncated`.
- The engine checks every helper reply strictly: unknown fields, counts over the bounds, a local, private,
  multicast or unspecified address, a bad host, a `seq` above the reply's, control characters. A refused
  reply is `bad-reply`, never replaced by the engine's own. The helper's own words of a failure stay out of
  the window.
- Without the helper the engine records the person's own connections in
  `~/Library/Application Support/Preen/nethist`. Once the helper answered a `net_live`, the engine closes
  its own recorder for good; `net_history` and `net_history_clear` then go to the helper. `net_history`
  takes only an app key the last `net_live` listed.
