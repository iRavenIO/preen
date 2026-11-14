# Part 6 design: Memory

Date: 2026-11-14
Status: built. A quit of an app started by the check, and `purge`, have not yet been run on the
reference Mac
Builds on: [foundation](2026-11-11-foundation.md) sections 4, 7 and 9
Research: [../research/part6-memory-behaviour.md](../research/part6-memory-behaviour.md)

This document covers the Memory module. The rest of part 6 (login items, the menu bar app,
alerts) gets its own design.

## 1. Goal

A module that shows how the Mac's memory is used and lets the person free it:

- the figures Activity Monitor shows, and the memory pressure;
- the apps that use the most memory, each with a Quit button;
- "Free up", which empties the system's file cache.

What frees memory on a Mac, in fact: quitting or restarting apps that hold a lot of it. Emptying
the file cache gives back memory the system would have given back by itself when asked, so its
effect is small and short. Preen offers both and says which is which. It never claims a number it
did not measure: every action reports free memory before and after.

## 2. What is shown

One snapshot, taken by the engine without special rights:

| Figure | Source |
|---|---|
| Installed memory | `hw.memsize` |
| App memory, wired, compressed, cached files, free | one `host_statistics64` call, page counts times page size |
| Used | app memory + wired + compressed |
| Swap used and total | `vm.swapusage` |
| Pressure | `kern.memorystatus_vm_pressure_level`: normal, warning, critical |

The formulas for app memory and cached files are the ones the research file gives. They are not
Apple's published definitions, so the module's own numbers are named plainly ("used", "cached
files") and the help text says how they are computed.

Consumers. Every process of the user with its memory footprint (`proc_pid_rusage`, the figure
closest to Activity Monitor's Memory column). Processes are grouped under the app they belong to:
a process whose executable lies inside an app bundle counts for the outermost bundle, so a
browser's helpers are one row with the browser. A process outside any bundle is a row of its own.
Processes of root and other users cannot be read without the helper; the snapshot says how many
were not read and never guesses their size. With the helper (part 5) they are listed too, without
a Quit button.

A row has: name, bundle id when there is one, the pids, total footprint, the share of installed
memory, and whether it can be quit.

## 3. Quit

Until now Preen never quit an app, and the Cleanup rule stays: Preen never quits anything by
itself, to clean or for any other reason. In this module the person presses Quit on one named
app. That is the person quitting it.

- Quit asks the app to quit the normal way (the same request the Dock's Quit sends). The app may
  ask to save documents, and may refuse. Preen waits a short time and reports what happened: quit,
  still running, or gone before the request.
- Force Quit is a second, separate action with its own confirmation, offered only after a Quit
  that left the app running, or for an app the system reports as not responding. Unsaved work is
  lost; the confirmation says so.
- Only apps: a row that is an app bundle with a normal presence in the Dock. A process outside a
  bundle, a background agent or a menu bar helper gets no Quit button in this version.
- Never: Preen and its engine, the process that started the engine, and the fixed list of system
  apps whose quitting disturbs the session (Finder, Dock, loginwindow, WindowServer, SystemUIServer,
  Control Centre, Notification Centre, Spotlight, the window manager). The list is engine data
  with a test.
- No request names a bare pid. A quit names a row of a snapshot the engine made. Before acting the
  engine checks that each pid still is the same process (same start time, same executable, same
  user). A row that changed is refused and the person sees a fresh list.
- Every quit and its outcome is written to the operations log.

As built:

- Force Quit is offered only after a Quit that left the app running, and that permission ends
  two minutes after the result. An app the system reports as not responding is not detected yet,
  so it goes the same way: Quit first.
- On the command line `--yes` stands for the yes of a plain quit, so a script can quit a named
  app. It never stands for the yes of Force Quit, which is always typed at a terminal.
- The engine keeps the last eight snapshots for two minutes. A quit that names an older one is
  answered with `unknown-snapshot` and the window shows a fresh list.
- A row whose app itself does not run, while a helper or widget inside its bundle does, has no Quit
  and says so (`helper-only`); the other causes that stop the engine from checking a row stay
  `unknown`.
- `preen memory free` run without root exits with the usage code (2) and runs nothing.
- Under `sudo` the engine's home is the administrator's, so the lines of `sudo preen memory free`
  go to the administrator's operations log and the command prints that log's path. Nothing is
  written into the person's home as root. The helper of part 5 is what puts these lines into the
  person's own log.

## 4. Free up

`purge` empties the file cache and needs root. It is run only by the helper of part 5, as one of
its fixed actions, and never by the app or by the engine as the user. Until the helper exists the
button is shown and says it needs the helper. On the command line, `sudo preen memory free` runs
it: the engine runs `/usr/sbin/purge` only when it is root, by absolute path, with a fixed
environment and a timeout, like an owner command.

The result shows free memory and cached files before and after, and one line saying the effect is
temporary.

## 5. Protocol, command line, window

- Requests: `memory` (one snapshot), `quit` (`snapshot`, `row`, `force`), `free`. Events:
  `memory`, `quit_done`, `free_done`.
- Command line: `preen memory` prints the figures and the top consumers; `--json`; `preen memory
  quit <name or bundle id>` and `--force`, with a yes on the terminal; `preen memory free`.
- Window: a Memory module in the sidebar with its own screen: the bar of app, wired, compressed
  and cached memory, the pressure, swap, and the list of consumers with Quit. The list refreshes
  every two seconds and pauses under the pointer, so a row does not move while it is being
  clicked. Rows above a fifth of installed memory are marked.

## 6. Decisions taken from CleanMyMac's behaviour

| Question | CleanMyMac | Preen |
|---|---|---|
| Figures | Available memory, a split, pressure, swap | Used, app, wired, compressed, cached, free, pressure, swap |
| Top consumers | A list refreshed every second, paused on hover, heavy ones marked above 20%, Quit per row | The same, every two seconds, helpers grouped under their app |
| Quit | Per row; graceful or forced not documented | Graceful first; Force Quit separate and confirmed |
| Free up | A button in the older version; a maintenance task on Intel only in version 5; what it does is not documented | Empties the file cache through the helper, with measured before and after and a note that it is temporary |
| Automatic freeing | Not documented | None. Nothing is quit or purged without a click |

## 7. Safety summary

- Reading is without special rights and changes nothing.
- Preen quits an app only on the person's click for that app, never on its own, never by a list.
- A quit acts on a checked row of a snapshot, never on a bare pid.
- System apps on the fixed list and Preen itself cannot be quit from Preen.
- Force Quit needs its own confirmation each time.
- `purge` runs only as root through the helper or under `sudo`, by absolute path.

## 8. Tests

- The kernel calls, the process list and the quit call are seams. Tests feed recorded figures and
  fake process lists; no test quits a real process or reads the real process list.
- Grouping, the never list, the row checks (pid reuse, changed executable, another user), the
  outcomes of a quit, and the formulas each have tests.
- On the reference Mac: the figures are compared with Activity Monitor's by eye and with the
  research numbers; a quit is tried only on an app the check itself started.
