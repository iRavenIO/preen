# Phase 7: Menu bar and health

Date: 2026-12-03. Part of `docs/plans/2026-12-03-whole-system.md`, phase 7. The menu bar design of
2026-11-15 already has the memory, disk, CPU, battery and Trash rows and the low disk and memory pressure
alerts. This phase adds what is left.

## 1. Network row

A new row under Battery: bytes in and out per second over the last interval, summed over the active
interfaces (from `getifaddrs` link counters, `if_data` `ifi_ibytes` and `ifi_obytes`; loopback left out),
and the number of apps with a connection now (from phase 3's snapshot, only while the panel is open). The
row opens the Network screen. `vitals` gets a `network` field: `in_bps`, `out_bps`, `null` on the first
reading. The menu bar figure setting gets a third choice: network speed.

## 2. New alerts

| Alert | When | Words | Click |
|---|---|---|---|
| Threat found | A scheduled or on-demand Protection scan finds a malware or adware item that is not on the keep list | "Preen found <n> harmful item(s). Open Preen to choose what to do." | Opens Protection |
| Agent file flagged | A scheduled agent check finds a new high-severity finding | "An AI agent file has text that may be an attack. Open Preen to see it." | Opens the agent check |
| Firewall stopped | The helper reports that the firewall failed to load its rules | "The firewall is off: its rules could not be loaded." | Opens Firewall |

Each alert has its own switch in Settings, on by default. The rules of the 2026-11-15 design hold: no
button in a notification removes anything; each fires once per new finding.

## 3. Scheduled scans

Settings, "Scans": three schedules, each off, daily or weekly, with a time.
- Protection quick scan (phase 2), default daily.
- Agent check (phase 5), default daily.
- Cleanup size check: a scan that only measures (no plan), default weekly; the menu bar shows "Preen can
  free <n> GB" after it.

A scheduled scan never cleans and never makes a plan. It runs only while Preen runs (in the menu bar); the
app checks once a minute whether a scan is due, and runs a missed one at the next start if it is more than
a day late. The time of the last run of each shows in Settings. Results stay in memory, except the count
and time of the last run (in the app's settings).

## 4. Tests

The alert state machine with a fake clock: each new alert fires once per new finding, never again for a
kept item. The schedule with a fake clock: due, missed, off, the Mac asleep (no catch-up storm: at most one
run per schedule). The network counters: the first reading `null`, a counter that wraps.

Hand test H-P7-1 (built, not run): a scheduled Protection scan with the test sample file in Downloads gives
the alert.
