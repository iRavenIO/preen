# app/Tests/PreenUITests

The tests of the screens in `app/Sources/PreenUI/`. They draw views off screen and click them in off-screen
windows. The engine is a script in every test: nothing is read, moved or removed on the Mac that runs them.

## Fakes and helpers

Read these first.

| File | What it does |
|---|---|
| `ScreenEngine.swift` | `ScreenEngine`, a scripted engine that records requests; `uiDevPrefs` turns developer mode on |
| `ScreenTests.swift` | Also holds `TestClock`, `waitUntil`, `drawOnce`, `render` and `snapshot`, which make pictures |
| `TestApp.swift` | `TestApp.start`, the app object of every test that opens a window. It keeps the main run loop going: without it, an event in the app's queue ends the test process with code 0 |
| `Mouse.swift` | `Mouse.click`, the one way to click; `recordingStill`, `settle` and `arm` |
| `LongWords.swift` | `longWords()`, a scene with words about 1.5 times as long |
| `Scenes.swift` | `Recorded`: made-up data for the screens, under a made-up home |
| `FrameTests.swift` | The sidebar rail and its names, the main buttons whole in the least window, pictures of the frame at four widths |
| `ThemeTokenTests.swift` | The palette against the design tokens, the contrast of text and marks in light and dark, and no raw colour, corner or duration outside `Theme.swift` |
| `UIOwnerCheck.swift` | An owner check that approves at once, so no test waits for Touch ID |

`FrameRecorder` is in `app/Sources/PreenUI/Components.swift`. A view reports its frame and marks to it.

## Tests that draw nothing

`no-drawing.txt` names the tests here that only look at words, states and colours. They give the same answer on every
Mac, so the required job "swift tests and notices" runs them with `app/Tools/ci-words-test.sh`. All tests of this
directory, those included, run in the job "window tests (a report)". A new test that opens no window, makes no picture
and waits for no time belongs in the list. The script fails when a name of the list is no test.

## Every click goes through Mouse.swift

No test sends its own mouse events. The suites run side by side with a window each, and a click was lost in two
ways when the mouse button stayed down for a moment: SwiftUI dropped a mouse down in one window while a button
was held in another, and on a busy Mac a short pause lasted so long that a row saw no tap. `Mouse.click` sends
down and up together, through the window's hit testing, then waits until the frames stop changing.
A control that waits for the up inside its mouse down, as a text field of macOS 26 does, gets it there.
`MouseTests.swift` checks this.

## How the screenshots are made

`render` draws a view with `ImageRenderer`, 1100 wide and 720 high (taller on request). It draws until three
pictures in a row are equal. Pictures are kept by `ScreenPictures.swift`, only when `PREEN_SCREENS_DIR` is set:
each scene is then written as `NAME-light.png` and `NAME-dark.png`, also a scene a test draws in one look only.
`PREEN_SCREENS_WIDTH` draws the scenes of whole windows at another width, and the pages drawn in an `NSWindow` as that window would hold them; scenes made for the smallest window keep
their size. `make screens` sets the folder to `build/screens`, which git ignores.

A few pictures look the same in both looks, because the view has a fixed ground of its own (the brand marks).
A control that AppKit draws shows as a yellow sign. The menus of lists and of Settings are drawn as their button alone.

The agent suites write their pictures to the same folder. `PREEN_AGENT_SHOTS` names another folder for them alone.

One test has its own variable: `PREEN_MAP_LAND`
for the land outlines in `NetworkMapScreenTests.swift`.

## Files

`ScreenPictures.swift` writes the pictures and tests that both looks differ.

### Click tests

| File | What it does |
|---|---|
| `ClickTests.swift` | Clicks on the main screens |
| `TestAppTests.swift` | An event posted by a test does not end the process |
| `MouseTests.swift` | Two windows clicked at once; covered and disabled buttons; a control that waits for the mouse up |
| `InteractionClickTests.swift` | Keyboard, focus, rows and double clicks |
| `DiskMapScreenTests.swift` | The disk map: pictures, clicks, colour contrast |
| `FilesClickTests.swift` | Large Files |
| `MenuBarClickTests.swift` | Every button of the menu bar panel |
| `OverviewClickTests.swift` | The Overview |
| `SwitchAndRestartClickTests.swift` | Switches, Restart and the buttons of the Done screen |
| `SidebarClickTests.swift` | The sidebar |
| `UninstallClickTests.swift` | Quit to uninstall and permissions |

### Pictures: modules, results and confirmations

| File | What it does |
|---|---|
| `ScreenTests.swift` | The main screens, and the drawing helpers |
| `ExtensionsScreenTests.swift` | The Extensions page full, empty, with long and hostile names and 500 rows, and its VoiceOver names |
| `UpdatesScreenTests.swift` | The Updates page at the least window size |
| `MaintenanceScreenTests.swift` | The Maintenance page at the least window size |
| `ModulePagesScreenTests.swift` | Results, review and the report of the groups, narrow and wide |
| `AppsScreenTests.swift` | Applications |
| `PageStartScreenTests.swift` | How every page of the sidebar opens |
| `PageLoadTests.swift` | The loading state and its shortest time |
| `PermanentScreenTests.swift` | Delete permanently |
| `PrivacyScreenTests.swift` | The Privacy page and its question at the least window size |
| `WifiScreenTests.swift` | The Wi-Fi networks of the Privacy page |
| `ToolPagesScreenTests.swift` | Memory, Startup, Maintenance and Permissions words: widths, names of controls, broken items first, what a quit says |
| `RootScreenTests.swift` | System items |
| `DoneAndQuestionScreenTests.swift` | Done screen and questions with switches |
| `ResultWordsTests.swift` | Words above the results and the list of apps on the result and Apps pages |
| `RefusalScreenTests.swift` | Refusals and results, in both looks |
| `SetupScreenTests.swift` | First-run setup |
| `HelperScreenTests.swift` | The helper section of Settings |
| `TypeTests.swift` | The brand font and its stand-in, letters outside Latin, no text below 12, no name in capitals |
| `BrandScreenTests.swift` | The mark, the menu bar glyph and the made app icon |

### Pictures: Overview, files, memory, startup and uninstall

| File | What it does |
|---|---|
| `OverviewScreenTests.swift` | The Overview |
| `OverviewPageScreenTests.swift` | The Overview as a page: the number and the button, the dry run, the columns, the widths, the names |
| `OverviewNetworkScreenTests.swift` | Scanning with Malware, and the Network card |
| `OverviewPartScanScreenTests.swift` | The summary while a part is scanned again |
| `FilesScreenTests.swift` | Large Files |
| `FilesSimilarScreenTests.swift` | Similar photos |
| `FilesPagesTests.swift` | Large Files with longer words: nothing wider than the window, the main button whole |
| `MemoryScreenTests.swift` | Memory |
| `MenuBarScreenTests.swift` | The menu bar panel |
| `StartupScreenTests.swift` | Startup |
| `StartupRootScreenTests.swift` | Startup items of the whole Mac |
| `UninstallScreenTests.swift` | Permissions and quit to uninstall |
| `UninstallRootScreenTests.swift` | Uninstalls the helper finishes |
| `LeftoverPermissionsScreenTests.swift` | Leftover permissions |

### Pictures: Protection, Network and Firewall

| File | What it does |
|---|---|
| `ProtectionScreenTests.swift` | Protection pictures and one click path |
| `QuarantineScreenTests.swift` | Quarantine |
| `MonitorScreenTests.swift` | The real-time protection row and Turn On card |
| `MonitorFoundScreenTests.swift` | The card of found files and its dialogs |
| `NetworkScreenTests.swift` | Network, and a click on its sidebar row |
| `NetworkLiveScreenTests.swift` | The history part |
| `NetworkListScreenTests.swift` | Log headings, short list and card links |
| `NetworkMapScreenTests.swift` | The map at three moments |
| `FirewallScreenTests.swift` | Firewall and Block sheet |
| `FirewallListsScreenTests.swift` | Lists, Add List and the log |
| `FirewallBlockedScreenTests.swift` | Blocked requests |
| `FirewallBlockedCardsScreenTests.swift` | Blocked cards |
| `FirewallAllowScreenTests.swift` | Allow for a limited time |
| `FirewallAskScreenTests.swift` | Names sheet and Ask confirmation |
| `FirewallAskPanelScreenTests.swift` | The ask panel's content |
| `NetworkPagesTests.swift` | Network and Firewall at 760 and 1600 with long words, the Network search and sort, the words of the map dots |
| `NetworkRecordScreenTests.swift` | The switch "Record network history" in each state |
| `FilterScreenTests.swift` | The part of the network filter in each state |
| `StrictScreenTests.swift` | The question panel and the switch of strict mode |
| `FirewallPlacesScreenTests.swift` | Places and the red layer |

### Other checks

| File | What it does |
|---|---|
| `CalmScrollTests.swift` | Scrolling and the calm look |
| `FormatTests.swift` | Sizes, dates, counts and row words |
| `MasonryLayoutTests.swift` | The Overview's card layout gives finite sizes |
| `SymbolAndTierTests.swift` | The symbol table, size figure and tiers |
| `FilesSizesScreenTests.swift` | The sizes view of Large Files and its question |
| `NetworkHistoryTimeTests.swift` | The time words of the network history |
| `ListRowsTests.swift` | Rows that open as one control for the screen reader, the press of `SortChoice`, sort left and search right, no search over the permissions |
| `PartsTests.swift` | The shared parts: measures, states, and one sheet that shows them all |
| `ListPagesTests.swift` | Apps, Extensions and Updates at the least and at a wide window |
| `LongWordsTests.swift` | The longer words that other tests draw with |
| `WindowEdgeTests.swift` | What stands at the edges of the window, under the hidden title bar, and the buttons of a dialog |
| `KeptFilesAndRowsScreenTests.swift` | Kept files, firewall rules that cannot be read, the day of a blocked request, the menu of a row of Files |
| `AccountScreenTests.swift` | Pictures of every state of the sign-in, the server section, the offer and the quiet line |
| `DataPagesTests.swift` | The states of "Preen's data", the look at the start and after a sign-in, and pictures of Updates, Network and Firewall without data |
| `SettingsScreenTests.swift` | Settings with all its groups, the Help sheet and the page that asks for Full Disk Access: pictures, clicks, names of controls |
| `SettingsAgentsScreenTests.swift` | Pictures of the group Agents in Settings and of the menu bar panel with a paused agent |
| `SymbolTests.swift` | Every symbol the app asks for by name exists on this Mac |
| `OwnerLockScreenTests.swift` | The lock in the sidebar, its panel and its row in Settings |
| `SettingsHostNamesTests.swift` | The names on the Settings window |

`AgentsScreenTests.swift` covers the page Files and Access, and `AgentLogScreenTests.swift` the page Activity and its questions.
The engine is a script: no file or log is read, nothing is moved.

`AgentWarningPanelTests.swift` draws the message about a dangerous action off screen with invented agents: the buttons of each phase, the first second, Return on the question of Stop, one Pause for two presses, the panel's keys, the size with long and hostile texts. Its test `pictures` writes `prompt-ask`, `prompt-several`, `prompt-paused`, `prompt-stop` and `prompt-refused`, light and dark, when `PREEN_SCREENS_DIR` or `PREEN_AGENT_SHOTS` names a folder.

`AgentWarningScreenTests.swift` covers the part Agents of Settings and the states of the row Agents in the menu bar panel. Its test `pictures` writes `agent-settings` and `menubar-agents`, light and dark, when `PREEN_SCREENS_DIR` or `PREEN_AGENT_SHOTS` names a folder.

`AgentCutScreenTests.swift` draws cutting the network off screen with invented sessions: "More" in the header and in the message,
the chip, the strip of Activity and the history line. Nothing is cut. Pictures with `PREEN_SCREENS_DIR` or `PREEN_AGENT_SHOTS`.

`AgentHoldScreenTests.swift` draws the sheet that holds the files of a session and the quarantine entry of a held file: each state, what can be ticked, Return and Cancel, the ids that are sent, 5,000 files, the smallest window. Its test `pictures` writes `hold-list`, `hold-confirm`, `hold-done` and `quarantine-agent`, light and dark, when `PREEN_SCREENS_DIR` or `PREEN_AGENT_SHOTS` names a folder. The menu More of the message is tested in `AgentWarningPanelTests.swift`, which also writes `prompt-more`.

### Sessions and the pages of a session

`AgentSessionScreenTests.swift` drives Sessions and Timeline, Tokens, Files, and Programs and Network with the scripted engine: each state, filters, keys, drag,
click on a mark, VoiceOver words, hostile text, the smallest window, Reduce Motion, the timer a session of
20,000 steps, one with 5,000 programs, and one with 5,000 files and 2,000 calls (under 120 lines built, redraw under 16 ms). Its test `pictures` writes PNG files only when `PREEN_SCREENS_DIR` or `PREEN_AGENT_SHOTS` names a folder:

The same file drives Pause, Continue and Stop: buttons by state, the question before Stop (Cancel and Return send nothing), the result and Details, the strip with one and five sessions, a paused row, the smallest window. The pictures include paused, the question, a partial result and the strip.

    PREEN_AGENT_SHOTS=/tmp/agent-shots swift test --package-path app --filter AgentSessionScreenTests/pictures

The same file drives the page Log: states, filters, day headings, the sheet with Previous and Next, Show in Timeline
for a step near and far, keys, Save in each format, the smallest window, and a new action among 5,000 (under 120 rows
built, redraw under 16 ms). The items of the menu Save are not clicked: a test calls what they call.

### Scenes (made-up data)

| File | What it does |
|---|---|
| `AppsScenes.swift` | Apps |
| `FilesScenes.swift` | Files |
| `LeftoverPermissionsScenes.swift` | Leftover permissions |
| `MenuBarScenes.swift` | The panel's models and a recorder of its actions |
| `OverviewScenes.swift` | The Overview |
| `DeveloperScenes.swift` | Developer, virtual machines and AI models |
| `PermanentScenes.swift` | Items for Delete permanently |
| `RootScenes.swift` | System items |
| `UninstallScenes.swift` | Quit to uninstall |
| `UninstallRootScenes.swift` | Uninstalls with the helper |

## Use

One suite:

```sh
swift test --package-path app --filter MonitorScreenTests
```

All tests of the screens:

```sh
swift test --package-path app --filter PreenUITests
```

The `Makefile` uses the macOS 26.5 SDK when it is installed. Set `SDKROOT` to it for the same result.

## Dependencies

- `PreenUI`, `PreenKit`, Swift Testing and AppKit. They need a Mac with a window session.
- Nothing depends on these tests. `make screens` and `make test` run them.

## Rules

- Every click goes through `Mouse.swift`.
- A test that opens a window calls `TestApp.start()` first, never `NSApplication.shared` alone.
- Aim a click at a recorded frame, not at a guessed point.
- Data is made up. Never read the real Mac's apps, files or defaults.

## Not finished

- Nothing here draws the real menu bar item, posts a notification or opens System Settings.
- The pictures are checked for size and stability, not compared with stored pictures.
