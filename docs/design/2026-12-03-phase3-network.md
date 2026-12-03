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
converted from Aviary's `geomap.bin`. Each country also has a point for its dots (the centre of its
largest shape).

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
- The BPF filter is fixed in the helper (UDP and TCP to and from port 53, and TCP SYN-following packets to 443);
  no client sets it. Packets are read into a fixed buffer, parsed with bounds checks, and dropped; no
  payload is kept, logged or sent.
- The name map holds at most 8192 entries for at most one hour, in memory only; turning "Show host names"
  off clears it.
- DNS over HTTPS or TLS, and QUIC, hide names; those rows show "no name". Preen does not do reverse
  lookups (they would send the address to a DNS server).
- The person's engine asks the helper `net_names` with a list of IPs it has seen; the helper answers only
  names it holds for those IPs.
- Settings has "Show host names" (on). Off stops the BPF reader.

## 4. Engine and helper requests

| Request | Does |
|---|---|
| `net_snapshot` | The connections now: process, app, protocol, addresses, ports, state; with the helper, every process, else the person's own |
| `net_names` | Names for given IPs (helper only) |

Helper ops: `net_snapshot` (fixed, no arguments) and `net_names` (a list of at most 512 IPs, each parsed as
an address; anything else refused). Neither changes the Mac.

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
