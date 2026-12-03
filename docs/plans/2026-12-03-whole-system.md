# Preen: the whole system in phases (proposal)

Status: approved (answers in section 4). Date: 2026-12-03.

## 1. Where Preen stands

Built and released (0.2.2): the Overview scan, cleanup of caches, logs, Trash and developer, VM and
model files, Applications (uninstall, reset, leftovers, permissions), Memory, Startup and background
items, Files (large and old files), the root helper with Restore, the menu bar panel, permanent delete.

Built since 0.2.2, on `main`, not released: Aviary's look, light and dark mode, the larger menu bar
raven (commits `f6f4d45`, `d98f3e6`).

Waiting outside Preen: Apple's answer on the Endpoint Security entitlement (asked 2026-11-17).

Apple account (2026-12-03): Network Extensions and System Extension are on for the App IDs, a filter App ID
`dev.koushamad.preen.network` exists, and the Developer ID profiles are made.

## 2. What CleanMyMac has that Preen lacks

| Area | CleanMyMac | Preen today |
|---|---|---|
| Cleanup | Mail attachments, Photos junk, language files, broken preferences | Not built |
| My Clutter | Duplicates, similar photos, Downloads review | Large and old files only |
| Space Lens | Disk map | List only |
| Protection | Malware scan and removal, real-time monitor | Not built |
| Privacy | Browser history, cookies, recent items, Wi-Fi networks, app permissions | App permissions only |
| Performance | Maintenance tasks (flush DNS, reindex Spotlight, Launch Services, Time Machine snapshots) | Partly in the helper, no screen |
| Applications | Updater, extensions (browser, Safari, Spotlight, preference panes) | Not built |
| Menu bar | CPU, memory, disk, battery, network tiles, alerts | Memory and cleanup only |
| Cloud | iCloud, Google Drive, OneDrive, Dropbox cleanup | Not built |

Beyond CleanMyMac (Kousha's own asks): network monitor with a world map, firewall with lists,
strict mode, agent memory check.

## 3. Phases

Each phase: design document first, then code and tests, one commit per step, pushed. Opus reviews
anything that removes, blocks or talks to the helper. Hand tests are written down, marked "built,
not run", and the work goes on.

| Phase | Content | Needs from outside |
|---|---|---|
| 1. Trust | Touch ID (or the password) before every root action. Startup: the broken items. Helper backlog from `todo.md` (prune sessions, Restore marker, `post` reuse, per-user caps) | Answer to question 2 |
| 2. Protection | Signed local store of malware hashes and rules. Root scan of the Mac; list with sizes; move found files out with the usual checks. Running processes: signature, path, deleted binary, parent, connections, what starts it. Persistence check (launch items, login items, profiles, browser extensions). The Overview includes it | Data downloads (question 5) |
| 3. Network monitor | Live list per app: icon, name, host, IP, country, port, kind. World map with fading points. GeoIP built in, as in Aviary | Question 4, data downloads |
| 4. Firewall and strict mode | Rules by app, domain, subdomain, IP, range, port, country. Built-in lists. Block sheet from a request row. Strict mode: each new connection waits for Allow or Block in the menu bar panel, with "always". Keep an app offline | Question 3 (Apple account) |
| 5. Agent memory check | Find the memory, instruction and MCP files of AI agents; show them; check for prompt injection with rules, then Apple's on-device model where present | None |
| 6. Cleanup parity | Mail attachments, Photos junk, language files, broken preferences. Duplicates, similar photos, Downloads review, Space Lens. Privacy module. Maintenance tasks screen. Extensions manager. App updater | Question 6 |
| 7. Menu bar and health | Tiles for CPU, disk, battery, network; alerts for low disk, high pressure, a new threat; scheduled scans | None |
| 8. Updates and server | In-app update, signed data feeds from the iRaven server with a version and a "update from server" slot (built empty from phase 2 on), Homebrew cask | Question 7 |

Real-time protection (watching files and processes as they change) starts when Apple grants
Endpoint Security. Until then phase 2 scans on demand and every few seconds.

## 4. Kousha's answers (2026-12-03)

1. The order stands. Do not stop between phases.
2. Startup: offer the reset of the background-items list, with Touch ID and a plain warning that it
   resets the list for every app.
3. Turn on Network Extensions and System Extension for the App IDs and make the Developer ID
   profiles. Where Apple must approve, wait for it.
4. The helper may read DNS names and the TLS server name (BPF). Names only, never content.
5. Data ships inside the app in Preen's own versioned, signed format. Later the iRaven server
   sends newer files of the same format.
6. A found threat offers three choices, the person's pick: quarantine (restorable), delete
   permanently, or keep. Keep puts it on an ignore list, and Preen does not raise it again.
7. There is no server yet. Build the slot, not the server.
8. Content never leaves the Mac. A later fine-tuned model is downloaded and runs locally. The
   rules come from Preen's own data file, so they can be updated.
9. Until the Network Extension is approved, block with `pf` on this Mac. Open the profile now.
10. Privacy: Preen offers the items; it removes them only if the person picks them.
11. App updater: yes.
12. No tag per phase. Finish the work, then one tag on Kousha's word.
13. Subagents and the split between models are the lead's choice: quality and token use are the
    lead's job.
