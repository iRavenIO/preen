# How every page opens (owner's decision, 2026-12-05)

One standard for all pages of the window, so the product feels like one piece. The Virtual Machines start
page and the Apps scanning page are the models.

## 1. Three states, two shared views

| State | View | What it shows |
|---|---|---|
| Start | `StartView` | The module's glowing tile with its two small tiles, the title, one or two lines of what the page does, an optional card of choices, the round main button |
| Loading or scanning | `ScanningView` | The module's tile inside two rings, a title, one status line, a figure when there is one, "Stop" only when the work can be stopped |
| Content | the page | Title and subtitle at the top left, actions at the top right, then the content |

- Both shared views sit in the middle of the page, up and down and side to side, as one block. A card of
  choices (Code and Builds: "Folders to search") is part of the block, so the block stays in the middle.
- No page builds its own start or loading look. A page that has its own today (Startup's line with a small
  spinner, the Overview's start without a tile) moves to the shared views.

## 2. Loading comes first, always

A page that reads something before it can show its content opens on the loading state: the title "Loading"
and a status line that says what is read ("Reading the startup items…", "Reading the firewall's rules…",
"Reading the connections…", "Reading the memory…", "Checking for an earlier scan…"). This holds for pages
without a scan (Firewall, Network, Startup, Memory) and for a page that only checks whether an earlier
scan exists before it shows its start state.

- The loading state shows for at least 0.4 seconds, so a fast answer does not flash. With Reduce Motion the
  rings stand still.
- It shows on the first open of a page in a run of the app. Coming back to a page that holds content shows
  the content at once. "Refresh" keeps the content and shows the small spinner next to the button.
- A read that fails ends in the page's quiet line, as today, never in an endless loading state.
- A page that needs the helper and has none shows its content state with the quiet line, after the loading.

## 3. The Overview

- Its start page uses `StartView`: the Overview's tile, the title, the line, the round "Scan" button, and
  under the block "What it looks at" with one chip per step.
- It names every scan the window has. New chips: "Malware" (the Overview already runs this scan, design
  phase 2, step 2e) and "Large Files".
- **Large Files in the Overview.** The window runs the Large Files scan as one more step, as it does for
  Memory and Startup. The result is a card: "<n> large files, <size>" with "Review", which opens the Large
  Files screen with that scan. Nothing of it is ticked and nothing of it enters the Overview's plan: these
  are a person's documents, and they are chosen one by one on their own screen. A scan that needs a
  permission says so on the card in a quiet line.
- Its scanning page uses `ScanningView` with the list of steps under it, as today.

## 4. Not changed

Sheets, Settings, the menu bar panel, confirmations, and every safety rule.
