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

Command line: `preen firewall status|list|add|remove|on|off`.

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
