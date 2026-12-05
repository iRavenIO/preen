# What waits for later versions

Owner's decision, 2026-12-05: the release with the Firewall screen, the built-in lists, the live Network map
with its history and the "Internet" switch is a stable point. Everything below is not built in it. The
phases are those of `2026-12-03-whole-system.md`; the small items are in `todo.md`.

## Network and firewall

| Item | What it gives | What it needs |
|---|---|---|
| 4g, the Network Extension | Real blocking by app. Today pf cannot tell apps apart: an `app` rule and the "Internet" switch are saved and say "Needs the network filter. Turn it on in Settings.", and nothing is blocked for them. Also exact flows: no request shorter than 2 seconds is missed, and sizes are exact | Apple's entitlement, the Apple account, a system extension the person approves |
| 4h, strict mode | Each new connection waits for Allow or Block in the menu bar panel, with "always" | 4g |
| City data | A point per city instead of per country, and the city's name on the map. New signed data kind `geocity` (address ranges to a place with a name, a country and a point), built by `preen-data` from DB-IP City Lite (CC BY 4.0, credit line as today) | The owner's yes to download the source; the data feed |
| "Record network history" setting | A switch to stop and start the recorder. Today recording is always on and "Clear History…" removes it | An engine request for the setting |
| List data feed | The tracker and malware lists ship with data built on 2026-12-05 (phase 4 design, section 16). They get newer only with a new release | The data feed of phase 8 |
| Recording after a restart | See `todo.md` "## N1": whether the helper starts at boot decides when recording begins | A check as root |
| Sizes as root | Whether root reads the byte counts of every socket is not checked yet | A hand test with the helper |

## Phases not started or not finished

| Phase | Left to build |
|---|---|
| 5. Agent memory check | Step 5b and what follows it in the phase 5 design |
| 6. Cleanup parity | Similar photos, Photos junk (only the Photos caches are built), Space Lens as a map (folder sizes are a tree today), the Privacy module, the Maintenance screen, the Extensions manager, the app updater, Cloud cleanup |
| 7. Menu bar and health | Steps 7a to 7f are built (CPU, battery, network and Trash in the panel). Check the phase 7 plan for any tile or alert left |
| 8. Updates and server | Not built until the update server exists (owner's decision, 2026-12-05) |
| Real-time protection | Starts when Apple grants Endpoint Security |

## Before the next phase

- Run the open hand tests listed in the newest handover file in `docs/research/`.
- Work through `todo.md`: the review's minor findings of 4e, 4f, N1 and N2 are there.
