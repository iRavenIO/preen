# app/Sources/PreenUI

The screens of Preen's window, in SwiftUI. It is a Swift library in the package `app`. It holds views only. The
state, the words of most screens and every decision are in `app/Sources/PreenKit/`. The program in
`app/Sources/Preen/` puts these views into windows.

## How a screen gets its model

The caller makes the model in `PreenKit` and hands it to the view. `RootView` takes the `AppModel` and picks the
view for the chosen sidebar row. A view reads the model, and a button calls one of its methods. A view keeps
only what belongs to drawing, such as which sheet is open.

## Files

### Window, shared parts and style

| File | What it does |
|---|---|
| `RootView.swift` | The whole window: launching, launch failure, or the sidebar and a screen. Under 900 wide the sidebar is a rail of icons, 64 wide, with each name as a help tag; the least window is 760 by 560. `AccountRow` stands at the foot of the sidebar when the window has a server: the address of the person, "Sign in" or "Account"; it opens the window for signing in |
| `BottomBar.swift` | The bar at the bottom of a page: 64 high, a line above it, a strong line and a small one at the left (the small one is left out where it does not fit), the buttons right (never cut) |
| `ModuleView.swift` | The screen of one module, with the shared start, scanning and loading views |
| `Theme.swift` | Colours, spacing, type and motion; no other file here holds a colour or a size in points |
| `BrandFont.swift` | Schibsted Grotesk Bold: reads and registers the shipped font, with the system's bold font as the stand-in |
| `Components.swift` | The shared parts: backdrop, cards, dialog overlay, rows, buttons, tabs, tick, radio, switch, messages, search, loading shapes and the scan rings; `FrameRecorder` and `testMark` |
| `ActionViews.swift` | Copy Command button, the switches of items that ask first, the stopped line |
| `CategoryTile.swift` | The line symbols of modules, groups and kinds, and `CategoryTile`, which draws one |
| `SizeFigure.swift` | Large size figures |
| `AppIcon.swift` | Reads and shows the icon of an app |
| `PreenMark.swift` | The raven mark (line in the text colour, beak in the accent, looking left) and the menu bar glyph |
| `RowMenu.swift` | The row menu: Copy Path and Leave Out of Future Scans; Copy Path and Show in Finder on the rows of Files |
| `Commands.swift` | The menu commands of the window |
| `Attention.swift` | Bounces the Dock icon while Preen waits for an answer |
| `MessageView.swift` | A message and a way out: new scan needed, failed, interrupted |

### Results, review and confirmations

| File | What it does |
|---|---|
| `ResultsView.swift` | The results of a scan: a card per group (three, two or one in a row) with a bar of what is ticked, and the bottom bar |
| `ReviewView.swift` | The items of a group, one row each; under 900 wide the groups are a choice above them |
| `CleanPromptView.swift` | The question before a clean |
| `PermanentSheetView.swift` | The question before a permanent run |
| `RootSheetView.swift` | The question before a clean with system items |
| `PrivacySheetView.swift` | The question before a clean of traces, with every sentence of the plan |
| `WifiView.swift` | "Wi-Fi networks" on the Privacy page (start and results), the question before networks are forgotten, and Stop while they are. A list of more than 8 has a search and a sort. Never part of Clean. Network names are only shown: not logged, stored, copied or exported |
| `ExtensionsView.swift` | The Extensions page: the plug-ins with their Remove button, the extensions of apps with their switches, those of browsers. `ModuleView.swift` puts it in place of the tiles and the review for the module `extensions`. It uses `HelperNeeded` of `WifiView.swift` |
| `MaintenanceView.swift` | The Maintenance page: three tasks, the line to Memory, the local snapshots with Stop while they are deleted, and the two questions (Spotlight, and deleting snapshots with the warning look). It uses `HelperNeeded` of `WifiView.swift`. Snapshots can be searched and sorted, and their delete button is in the bottom bar.|
| `UpdatesView.swift` | The Updates page: the check, the list and its closed groups, the confirmation, the run and its result. It opens no app and no web page; it can show an app in Finder and open App Management in System Settings |
| `RootPartLine.swift` | The line that says the helper became ready after a scan |
| `RestoreViews.swift` | Restore for a moved system item, and its question |
| `DoneView.swift` | The end of a run and its row of counts (`CountRow`); after a dry run it offers a scan for the real clean; shows the operations log in Finder |

### Overview

| File | What it does |
|---|---|
| `OverviewView.swift` | The start screen, scanning steps and messages of the Overview |
| `OverviewSummaryView.swift` | The summary with its cards and one button |
| `OverviewDialogs.swift` | The one confirmation of an Overview run: one group for each thing that happens, with its files by name and path |
| `OverviewDoneView.swift` | The end of an Overview run |
| `OverviewFromLine.swift` | The line on a module screen that shows the Overview's scan |

### Applications and permissions

| File | What it does |
|---|---|
| `AppsReviewView.swift` | One row per app with its parts, and leftovers |
| `ListPage.swift` | `PageHead`, the head of every page, and the head of a list page with filters, sort and search, always in the same place |
| `AppPlanView.swift` | What each app of a clean goes through, and what a run did |
| `UninstallRunView.swift` | Progress of an uninstall, the app that stayed open, the Force Quit question |
| `PermissionsView.swift` | Which apps hold each permission, and Reset Permissions |
| `PermissionsLeftoversView.swift` | Leftover permissions and command line tools, read only |
| `PrivacySettings.swift` | Opens a page of System Settings for a word the engine sends |
| `AgentsView.swift` | The page "Files and Access" of the Agents section, the check of AI agent files: scan, the summary of what is on the page, findings by agent, the button that asks the on-device model, jobs, not checked, kept, project folders. A click on its alert or menu bar line opens it |
| `AgentsAccessViews.swift` | What each agent may do on that page: one card for each agent with its permissions, tool servers, hooks and the files that say so. A warning sign only where an agent runs commands with no question and no sandbox |
| `AgentsRows.swift` | Its cards, excerpts, the line that says where a linked or imported file comes from, the question before Move to Trash |
| `AgentsScreen.swift` | The Agents section: the choice between Activity, Sessions, Log and Files and Access, the page of a session over the list, and the question of the record over all |
| `AgentLogViews.swift` | The page Activity: the start page with Turn On, one card per agent (a click opens its sessions, a click on its last action opens that session, Show Log opens the Log for that agent), the Record menu, the questions |
| `AgentSessionsViews.swift` | The page Sessions: search and filters, one row per run with a small picture, keys (arrows and Return), more rows near the end |
| `AgentAllLogViews.swift` | The page Log: search and filters, a moment with 15 minutes to 3 hours around it, one row per action under day headings, the pill, keys, the details with Show in Timeline, and the menu Save. The save panel is the environment value `agentSaveChooser`, so a test opens none |
| `AgentSessionViews.swift` | The page of one session: head and figures, the tabs Timeline, Tokens, Files, and Programs and Network, the chip of a file, filters and the list of steps in groups by request, the pill for new steps. Every line of the list has the height `AgentStepRowView.height`; `AgentStepList` builds only those near the visible part |
| `AgentLineList.swift` | The list that builds only the lines near the visible part, for the steps, the files, the programs and the hosts, and the card of a session page |
| `AgentTokensViews.swift` | The page Tokens: the bar, models, the lines by request and of helpers, and the chart of the context (one Canvas, hover, VoiceOver steps over compactions) |
| `AgentProgramsViews.swift` | The page Programs and Network: search and switches, the tree of programs and the list of hosts (side by side from 1,100 wide), arrows and Return, and the sheet of one program. It opens no file and signals no program |
| `AgentControlViews.swift` | The buttons Pause, Continue and Stop of a session, "More" with "Cut Its Network" (shown only when it can be cut or is cut), the result line, the strip of paused and of cut sessions on Activity, the question before Stop (Return does not stop) and the list of programs behind Details |
| `AgentFilesViews.swift` | The page Files: search, Changed only, Not in the log, the tree with arrows and Return. A file only the monitor saw says which program changed it; a counted folder is one line that does not open. It does not touch the disk |
| `AgentHoldViews.swift` | The sheet "Hold files of this session": groups of fixed-height lines of which only the near ones are built, ticks, search, the question (Return moves nothing) and the result |
| `AgentLanesView.swift` | The lanes: one Canvas for all marks, zoom, pan, drag for a span, click, keys and VoiceOver |
| `AgentStepSheet.swift` | The details of one step, on a Timeline and on the Log: plain selectable text, long text laid out in parts, Copy; from the Log also Show in Timeline |
| `AgentKeys.swift` | The arrow keys and Return for the lists and the lanes |
| `AgentColours.swift` | The colours of the lanes and of the parts of the tokens, from the colours of data, and the sign of each lane and kind of step |
| `AgentParts.swift` | Small parts the Agents pages share: the round menu, the signs of a risk and a state, the small spinner |
| `FinderReveal.swift` | Shows one app bundle, agent file, picture, old photo library, item of the folder sizes or row of Files in Finder |

### Large Files, Memory and Startup

| File | What it does |
|---|---|
| `FilesView.swift` | The Large Files screen by state, with the folder picker |
| `FilesListView.swift` | The list of found files with filters |
| `FilesDuplicatesView.swift` | The groups of equal files |
| `FilesSimilarView.swift` | Similar photos: the comparing and grouping stages, then groups of pictures side by side, with ticks and a line for a synced picture; it opens no file |
| `FilesSizesView.swift` | Folder sizes, one folder at a time: the space of the disk, the path, the Map and List switch, the list |
| `DiskMapView.swift` | The disk map: a button for each square, the line under it, the legend and what has no square |
| `FilesSizesConfirmView.swift` | The question before items of the folder sizes go to the Trash |
| `FilesConfirmView.swift` | The confirmation of a Large Files clean |
| `MemoryView.swift` | The Memory screen: one line says what a quit frees, a row says what came of it, the list can be searched and sorted, and the quit confirmations |
| `StartupView.swift` | The Startup screen: broken items first, the switches and outcomes, and the bottom bar that removes broken items |

### Protection

| File | What it does |
|---|---|
| `ProtectionView.swift` | Start, scan, one card for each kind of finding with how sure Preen is and why, the row of quiet ways (Quarantine, Kept files, Check a File), the check of one chosen or dropped item, action bar and result |
| `QuarantineView.swift` | The Quarantine list and Put Back |
| `FilterRowView.swift` | The part "Network filter" of the Firewall screen, with the switch "Ask before an app connects" |
| `MonitorRowView.swift` | The real-time protection row and the Turn On card |
| `MonitorFoundCard.swift` | The files real-time protection found, with its dialogs |
| `ProtectionKeptFiles.swift` | "Kept files" of the Protection page: what real-time protection and a scan keep, with the way back |

### Network and Firewall

| File | What it does |
|---|---|
| `NetworkView.swift` | The Network screen: the page head with the switch "Record network history", map, search and sort above the list, one card with a row for each app, and at the end what the helper adds beside Clear History |
| `NetworkLiveView.swift` | The rows of the history, the history sheet and Clear History |
| `NetworkMapView.swift` | The world map; a blocked place is a ring with a line through it, a key below names both signs, and the dots are read as a list. Zoom 1x to 8x (pinch, plus, minus, "Fit", keys + - 0), drag while zoomed; per country below 3x, per city from 3x |
| `FirewallView.swift` | The Firewall screen: switch, map, lists and blocked cards |
| `FirewallListsView.swift` | The list categories and the removal of an own list |
| `FirewallListSheet.swift` | Add List, with its file panel, and the panel that picks the app of a rule |
| `FirewallNamesSheet.swift` | The names of one list, with search |
| `FirewallLogSheet.swift` | The firewall log |
| `FirewallBlockSheet.swift` | The Block sheet of a Network line |
| `FirewallAllowSheet.swift` | "Allow..." for a limited time |
| `FirewallAskSheet.swift` | The confirmation before Ask is turned on |
| `FirewallAskPanel.swift` | The content of the ask panel under the menu bar icon: a blocked site, or a question of strict mode with the number of apps that wait behind it. Each says what no answer does, and Deny or Block is the main button |
| `AgentWarningPanel.swift` | The card of the message about a dangerous action of an agent, `AgentWarningSurface` (what its buttons and keys send, behind the gate of one second) and `AskPanel`, the panel itself, which takes the key only after a click and only for this message |
| `FirewallPlaceField.swift` | The country or city field |

### Menu bar, settings and setup

| File | What it does |
|---|---|
| `MenuBarPanel.swift` | The panel under the menu bar icon: one list of figures, Full Scan as the main action, keys for its four bottom buttons, with a line while a question of strict mode waits and the row Agents with Continue for a paused session |
| `SettingsView.swift` | The Settings window, 560 wide, one card for each group: general, menu bar, alerts, agents, scans, helper, advanced, about |
| `AppStorePage.swift` | Opens the page Updates of the App Store, the only address it knows |
| `AutoUpdatesView.swift` | The updates that run by themselves: the switch and its time, the question before the first run, what is ready, what was left out, what was done, and the line in the menu bar panel. Also the same for Preen's own update |
| `DataPageView.swift` | The Updates page with its two chips, "Preen's data" and "Apps", and the line that says which data is missing, with the way to the account |
| `AccountSettingsView.swift` | "Account and updates" of Settings, the window for signing in, "Server" in a build for companies, the offer after the first start, and the quiet line on Malware and Firewall |
| `OwnerLockView.swift` | The lock at the foot of the sidebar, its panel, and the same choice of time in Settings |
| `SettingsParts.swift` | The parts of the Settings window: the card of a group, the row of a setting, its switch and its menu |
| `AgentWarningSettingsView.swift` | The part Agents of Settings: asking, how it shows, pausing at once, and what is not asked about |
| `HelperSettingsView.swift` | The administrator helper section of Settings |
| `LoginItemsSettings.swift` | Opens the Login Items page of System Settings |
| `FirstLaunchView.swift` | Asks for Full Disk Access in an app without the setup |
| `SetupView.swift` | The first-run setup: Full Disk Access, the helper, real-time protection, the network filter, notifications, the account and the newest data, one step on a page, each with Continue Without It, and a last page that starts the first scan |
| `SetupGuidePanel.swift` | The small guide panel over System Settings |
| `SystemAlertPoster.swift` | Posts alerts as macOS notifications |
| `HelpView.swift` | The Help sheet: what each screen does, and the keys |

## Use

Give a view its model. This is how the app shows the window:

```swift
import PreenUI
import SwiftUI

WindowGroup { RootView(app: model) }
```

`model` is an `AppModel` from `PreenKit`. See `app/Sources/Preen/PreenApp.swift`. To build the library:

```sh
swift build --package-path app --target PreenUI
```

## Shared style

`Theme.swift` holds the names every view uses: `Palette` for colour, `Kind` for
the six kinds, `Gap`, `Radius` and `Metrics`
for space and size, `Typo` for fonts, `Motion` for durations. Add a value there, not in a view.
The name, titles and large numbers are in Schibsted Grotesk Bold (`BrandFont`); all other text is the system's
font. No text is smaller than 12, and no name is set in capitals. macOS gives an app no text size of the person
for these fonts, and the window has no scale of its own.

The values come from `design/iraven/tokens/tokens.json`. Each colour has one job:

- `accent` fills the one main button of a view, and its words are `onAccent`. It is never a text colour or a line.
- `mark` is for ticks, switches, sliders, progress and the icon of the chosen place. What stands on it is `base`.
- `chosen` is the ground of what is chosen: a place, a tab, a row. Its words are `text`, its quiet words `secondary`.
- `data1` to `data4` are for charts and meters, the strongest first.
- `good`, `warn`, `bad` and `info` say a state, always with an icon or a word; a ground is 12% of the state
  (`Palette.stateGround`).
- `Kind` is for kinds of files, the lanes of an agent's session and the disk map. No module, group or state has one.

Nothing casts a shadow except a dialog. `ThemeTokenTests.swift` checks the values, the contrast, that no other file
holds a raw colour, corner or duration, and that no colour of the look before this one is left.

The shared parts have these forms (measures in `PartSize`, `Theme.swift`):

- Buttons are fully round and all 32 high. Main is flat accent with ink, other is `chip`; on a card or a dialog (`onCard`) it has a hairline. Off is `chipHover` with `tertiary` words, never a weaker accent.
- The two buttons of a dialog go in `DialogButtons`: the way back at the left edge, the main one at the right edge, or one above the other in full width when the words are long. A dialog that asks nothing ends with `DialogClose`, one quiet button at the right.
- A dialog sets `inDialog`: `tile()` and `rowCard()` then take the sunken ground, `dialogWell()` gives it to any other box, and a `Scroller` is only as tall as its content, also with a `frame(maxHeight:)` directly on it. A dialog with a fixed height keeps its hole: give it none.
- The ground behind a dialog covers the whole window, also when the dialog belongs to a part of a page.
- A box to tick with words is a `Toggle` in `TickToggleStyle`. One choice of several has a `RadioMark`.
- A page or list with nothing to show is an `EmptyState`: an icon, a sentence, one line on what to do, at most one button.
- The words of a button start with capitals: "Scan Again". A date is made by `DateText`: "15 January, 08:50".
- The first line of a page is 48 from the top of the window: `ModuleHost` keeps 8 and the page adds `pageTop()`. Under a line of its own (`underLine`) a page keeps 24.
- The hint of a text field is drawn with `fieldHint`, as the system's own is too faint.
  What removes for good is an outline and words in `bad`, never filled, and Return is never bound to it.
  A busy button uses `BusyLabel`, which keeps its width.
- Rows that belong together stand in one `ListCard` (`ListPage.swift`), with one hairline between two rows and the light
  of the pointer on the whole row. In a card that has a head of its own use `ListCard(bare: true)`, never a card in a
  card. What a row opens stands below it in the same card. A small arrow (`chevron.right`) says that a press opens the row.
  A row that opens and holds buttons of its own uses `rowOpens`: a press anywhere opens it, and the screen reader finds
  one control as large as the row, open or closed. On the panel of the menu bar (`onRaised`) the hairline is `hairlineRaised`.
- Every list has `ListTools`: the filters on a line of their own, the sort (`SortChoice`) at the left, the search at the right.
- A list or a result inside a dialog stands on `dialogWell()`, never on a card.
- The width of a `DialogOverlay` is the most it takes: it stays 32 from both edges of its page. A table in it leaves out
  or stacks columns where it is narrower. `BottomBar` puts its buttons on a second line where the words have no room.
- Cards have a line and no shadow. Icons are line symbols without a ground (`CategoryTile`); only a `Kind` and a state
  have one. A page's title stands alone, without an icon.
- A boxed `Banner` is only `.warning` and `.bad`; `.note` and `.info` are a quiet line.
- The scan button is a flat circle with two rings that breathe, still under Reduce Motion. A plain load shows
  the shape of the rows after 400 ms.

## Test hooks

- `forcedState` and `forceFocusRing` draw a part as hovered, pressed or focused. `PartsTests.swift` uses them for
  one sheet of all parts, `parts-light.png` and `parts-dark.png` when `PREEN_SCREENS_DIR` is set.
- `recordFrame(name)` on a view reports where it is to a `FrameRecorder` (in `Components.swift`). A click test
  aims at that frame.
- `testMark(name, value)` reports a fact, such as a focus ring shown.
- The app sets no recorder, so both add nothing in the running app.

## The calm window rule

A warning look (yellow, a triangle, a boxed banner) is only for something that costs the person data, or that
failed and changed the Mac. Everything else is a quiet line in plain words. A confirmation keeps every fact it
must state; only its look is calm. This keeps a real warning easy to notice.

## Rules

- No decision about removal is made in a view.
- `app/Tools/check-sources.sh` allows these system calls here, and no others:

| File | What it may use |
|---|---|
| `AppIcon.swift` | `NSWorkspace.shared.icon(forFile:)`, once, which only reads |
| `DoneView.swift` | Showing the operations log in Finder |
| `FirstLaunchView.swift` | Opening the Full Disk Access page of System Settings |
| `FinderReveal.swift` | Showing one app bundle, agent file, picture, old photo library, item of the folder sizes or row of Files in Finder |
| `PrivacySettings.swift` | Opening a System Settings address from a fixed table |
| `LoginItemsSettings.swift` | `SMAppService.openSystemSettingsLoginItems()`, once |

## Dependencies

- Depends on `PreenKit` and SwiftUI.
- `Preen` and `PreenUITests` depend on it.

## Test

```sh
swift test --package-path app --filter PreenUITests
```

See `app/Tests/PreenUITests/`.

## Not finished

- Views are tested off screen. The menu bar item, notifications and System Settings pages are not exercised.
- The real-time protection views were never used with a running monitor.
