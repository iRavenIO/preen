# app/Tests/PreenKitTests

The tests of `app/Sources/PreenKit/`: the models, the words and the clients of the window. They use Swift
Testing. No test starts the real engine or helper, and no test touches the real home.

Several tests read recorded engine output in `core/serve/testdata/`, so the Go side and the Swift side agree on
the protocol.

## Fakes and helpers

Read these first.

| File | What it does |
|---|---|
| `ScriptedEngine.swift` | `ScriptedEngine`: an engine whose answers the test writes, and which records each request |
| `FakeEngine.swift` | `FakeEngine`: a shell script that stands in for the engine process, for the client tests |
| `Bounded.swift` | `within`, `finish` and `waitUntil`: a test that waits fails after 60 seconds and does not hang |
| `SharedMac.swift` | `quick`: a measured time over its limit fails here, and is only told on a shared build Mac |
| `FakeOwnerCheck.swift` | An owner check that answers what the test says |
| `MonitorFakes.swift` | `Gate`, `FakeMonitorService`, `FakeMonitorClient` and `FakeClock` for real-time protection |

Other fakes sit in the test file that first needs them, for example `FakeHelperClient` in
`HelperModelTests.swift`, `MemoryClock` in `MemoryModelTests.swift` and `FakeAlertPoster` in
`AlertWatcherTests.swift`.

## Files

### Engine, helper and protocol

| File | What it does |
|---|---|
| `AgentFileWatchTests.swift` | The check soon after a changed agent file: the waits, the 5 minutes, off, and what counts, on a hand-moved clock |
| `FolderEventsTests.swift` | The real FSEvents, in a temporary folder of its own |
| `ExtensionsModelTests.swift` | The Extensions page: the lists, the switches, old answers, timeouts, quit, and the module's plan |
| `EngineClientTests.swift` | The client and the line splitter against `FakeEngine` |
| `GoldenDecodeTests.swift` | Every recorded engine event decodes; request field names |
| `AccountModelTests.swift` | Sign-in, sign-out, delete with "sign in again", late answers, with a fake account service |
| `DataUpdateModelTests.swift` | Newer data with a fake engine, server and helper: refusals, sizes, cancel, the timing |
| `MissingDataTests.swift` | Data that is not there: an older engine, waiting lists and rules, their counts, countries without the table |
| `HelperDataTests.swift` | A new data file to the helper: order, sizes, sum, refusals, a lost connection |
| `HelperModelTests.swift` | Install, remove and update of the helper with fakes |
| `HelperStateTests.swift` | The helper's states, signature rule and messages |
| `RootRelayTests.swift` | Carrying the engine's calls to a fake helper |
| `RemoveHelperTests.swift` | Removing the helper |
| `RestartTests.swift` | Restarting after the engine stopped |

### Modules, review and results

| File | What it does |
|---|---|
| `ModuleModelTests.swift` | Scan, selection, clean, ignore and failures |
| `ModuleNamesTests.swift` | Names and sidebar order |
| `InteractionModelTests.swift` | Safe display text, sorting, batching and menu commands |
| `ItemKindModelTests.swift` | Developer, virtual machine and model items, search folders |
| `PermanentDeleteTests.swift` | The choice to delete permanently |
| `PermanentYesTests.swift` | The yes to delete permanently counts all that is lost |
| `PrivacyModelTests.swift` | The Privacy page: its rows, its question, its report, and that no Overview counts it |
| `SelfUpdateTests.swift` | Preen's own update: the button, the daily run, a version that does not start, no helper |
| `AutoUpdatesTests.swift` | The updates that run by themselves: the yes, closed and open apps, waiting for power, the message, a restart |
| `UpdatesModelTests.swift` | The Updates page with a scripted engine and made apps; no server is asked |
| `DeveloperModeTests.swift` | The developer mode and the Dry run switch |
| `RootModelTests.swift` | Cleans with system items |
| `RootRestoreTests.swift` | Restore of moved items |
| `AskFirstAndResultTests.swift` | Items that ask first, and the words of results |
| `ResultWordTests.swift` | Result words and sizes |
| `HelperAndResultTests.swift` | Behaviour that failed once and is kept by a test |
| `SidebarFreeTests.swift` | When the sidebar may switch screens |

### Overview

| File | What it does |
|---|---|
| `OverviewModelTests.swift` | Requests, scan, clean, adoption by a module screen and figures |
| `OverviewPartScanTests.swift` | Scanning one part again |
| `OverviewThreatsTests.swift` | Threats in the Overview |
| `OverviewWaitsTests.swift` | What the summary waits for |
| `OverviewOwnerCheckTests.swift` | The owner check before an Overview run |

### Apps, permissions and open apps

| File | What it does |
|---|---|
| `AppsModelTests.swift` | Decoding, selection, list, plan and outcomes of Applications |
| `AppsSystemTests.swift` | Apps with files in system places |
| `UninstallModelTests.swift` | Quit to uninstall and permissions |
| `UninstallRootTests.swift` | Uninstalls the helper finishes |
| `LeftoverPermissionsTests.swift` | Leftover permissions |
| `OwnerQuitModuleTests.swift` | Items of an open app on module screens |
| `OwnerQuitOverviewTests.swift` | The same in the Overview |
| `OwnerQuitTextTests.swift` | Their words |

### Large Files, Memory and Startup

| File | What it does |
|---|---|
| `FilesModelTests.swift` | The Large Files model against recorded streams |
| `FilesDownloadsTests.swift` | The Downloads list |
| `FilesDuplicatesTests.swift` | Duplicates |
| `FilesSizesTests.swift` | Folder sizes |
| `FilesSimilarTests.swift` | Similar photos: states, the choice, the plan and the words |
| `PictureTests.swift` | Reading a picture safely and its print; every picture is drawn by the test |
| `MaintenanceModelTests.swift` | The Maintenance page with a scripted engine and made snapshots |
| `MaintenanceModelsTests.swift` | The lines of the maintenance tasks |
| `DiskMapLayoutTests.swift` | The squares of the disk map |
| `DiskMapModelTests.swift` | Map or list, tile words, arrow keys, paths |
| `MemoryModelTests.swift` | Memory readings, quit and free, on a clock the test moves |
| `StartupModelTests.swift` | Startup list, controls and changes |
| `StartupBatchTests.swift` | Removing all broken items |
| `StartupRootTests.swift` | Startup items of the whole Mac |
| `LoginLaunchTests.swift` | Preen's login item with a fake |

### Protection and real-time protection

| File | What it does |
|---|---|
| `ProtectionModelTests.swift` | Scan, plan, run and safety of Protection |
| `ProtectionHelperTests.swift` | Findings that need the helper |
| `ProtectionWiringTests.swift` | Protection in the sidebar and busy states |
| `ProtectionCheckTests.swift` | "Check a File": a model of its own, and the last full scan stays |
| `QuarantineModelTests.swift` | The Quarantine list and putting back |
| `QuarantineTextTests.swift` | Its words |
| `MonitorModelTests.swift` | Turning real-time protection on and off |
| `MonitorStateTests.swift` | Its states |
| `MonitorRowTests.swift` | Its row |
| `MonitorFoundTests.swift` | Found and kept files, notices, the choices and the update at the start |

### Network and Firewall

| File | What it does |
|---|---|
| `NetworkModelTests.swift` | Connection lines of the Network screen |
| `NetworkListTests.swift` | Which apps the list shows |
| `NetworkLiveModelTests.swift` | Polling recorded requests |
| `NetworkHistoryDecodeTests.swift` | History answers |
| `NetworkHistoryRunTests.swift` | The history sheet |
| `NetworkMapMathTests.swift` | Map positions |
| `NetworkPlacesTests.swift` | Points and rings |
| `FirewallModelTests.swift` | Loading and changing the firewall state |
| `FirewallDecodeTests.swift` | Firewall answers, old and new keys |
| `FirewallListsTests.swift` | Lists, own lists, export and log |
| `FirewallMathTests.swift` | Addresses and Block choices |
| `FirewallBlockedTests.swift` | Blocked requests on screen and map |
| `FirewallBlockedGroupsTests.swift` | Blocked cards |
| `FirewallBlockNoticesTests.swift` | Notices about new blocks |
| `FirewallTimedAllowTests.swift` | Timed allow |
| `FirewallPlacesTests.swift` | Places, geography lists and the red layer |
| `FirewallPlacesExactTests.swift` | The red layer is exactly what the engine sends |
| `FirewallAskTests.swift` | Ask settings |
| `FirewallAskCardsTests.swift` | Ask cards and the watcher |
| `AskCardsTests.swift` | Ask cards |
| `FirewallAppTests.swift` | The app of a firewall rule |
| `FirewallPFOffTests.swift` | A firewall whose packet filter is off |
| `FirewallPunycodeTests.swift` | Host names in other alphabets |
| `MonitorRequestTests.swift` | The requests of the monitor |
| `ReplyGateTests.swift` | The reply gate |
| `FirewallAskManyListsTests.swift` | A name blocked by several lists |
| `PagedNamesTests.swift` | Paging of list names |
| `NetworkRecordTests.swift` | The setting "Record network history" and clearing it |
| `FilterTests.swift` | The network filter: its states, turning it on and off, without macOS |
| `StrictTests.swift` | Strict mode: when it asks, how long it waits, and the rules |
| `WhenTextTests.swift` | The day and time of a request in words |
| `WifiModelTests.swift` | The Wi-Fi networks of the Privacy page |
| `WifiModelsTests.swift` | Their lines |

### Agents

| File | What it checks |
|---|---|
| `AgentLogTests.swift` | The wire types of the agent log, the Agents section and the model of Activity |
| `AgentAllLogTests.swift` | The model of the Log: the filter against changes, order, the pill, pages, late answers, search, time windows, the limit, Clear, states, Save, the details, Show in Timeline |
| `SessionLanesTests.swift` | The geometry of the lanes: the three views, cut idle time, sub-rows, zoom, ticks, hit test, keyboard, 5,000 marks under 8 ms |
| `AgentProgramsTests.swift` | Programs and Network: decoding and parts (lines in the form of `core/serve/README.md`, no recorded stream has them), the tree, groups, filters, words, 5,000 programs, when the page reads, late answers |
| `AgentControlTests.swift` | Pause, Continue and Stop: decoding with unknown words, all words, buttons per state, one action at a time, a page left meanwhile, a lost engine, the question before Stop. No program is touched |
| `AgentCutTests.swift` | Cutting the network: decoding, words, one action at a time, not offered without the filter, the message. Nothing is cut |
| `AgentHoldTests.swift` | Holding files: decoding, a word for every reason named in the Go sources, ticks, an old plan, no repeat, late answers, a lost engine, Pause First. Nothing on disk is touched |
| `AgentWarningGateTests.swift` | The second before the message's buttons count, its keys, whether it can be drawn, the order of the one panel for every pair, and the age and box words |
| `AgentWarningTests.swift` | The message about a dangerous action: age, once per session and rule, several, pause and stop, the two minutes with a hand clock, settings, what is stored, the notification, a phrase for every high rule of `core/agentlog/look`, hostile texts. No program is touched |
| `AgentSessionPagesTests.swift` | The wire types of one session and of the list of runs, the two models of Sessions and Timeline, late answers, the pill, the retry of the watch; for Tokens and Files the decoding and parts, the tree, the words, when a page reads, and the limit of one refresh in 5 seconds |
| `AgentsModelTests.swift` | The page of the agent files: groups, order, keep, move, and what is never called clean |
| `AgentsWireTests.swift` | Its requests and events, and malformed lines |
| `AgentsTextTests.swift` | Its words, and hidden characters shown as codes |
| `AgentsAccessTests.swift` | What each agent may do: strict decoding, and words that never claim more than was read |
| `AgentsReviewTests.swift` | What the page says after Raise Again, Keep and Move, for links and after a restart |
| `AgentsBackgroundTests.swift` | The check in the background and what it tells the alerts |
| `AgentsOpinionTests.swift` | The second opinion with a scripted model; the real one is never asked |

### Menu bar, alerts, settings and small rules

| File | What it does |
|---|---|
| `MenuBarModelTests.swift` | The panel's model |
| `MenuBarVitalsTests.swift` | CPU, disk and battery readings |
| `MenuBarFigureTests.swift` | The figure beside the icon |
| `MenuBarDiskBarTests.swift` | The disk bar |
| `MenuBarLoopTests.swift` | The closed icon's reading loop |
| `AlertRulesTests.swift` | When an alert posts |
| `AlertWatcherTests.swift` | The watcher with a fake poster |
| `OwnerCheckTests.swift` | Owner check before helper actions, and the background items reset |
| `OwnerLockTests.swift` | The lock: its time, locking and unlocking, and that a longer time asks first |
| `NoOwnerCheckTests.swift` | A model without a check approves nothing |
| `ScanScheduleTests.swift` | Schedule settings |
| `ScanSchedulerTests.swift` | Running due scans |
| `PreferencesTests.swift` | The settings stores |
| `SetupTests.swift` | First-run setup |
| `SystemStateTests.swift` | Awake and locked |
| `AccessGateTests.swift` | The Full Disk Access screen rule |
| `ScrollMathTests.swift` | Scroll fade and window size arithmetic |
| `ColumnMathTests.swift` | Column arithmetic |
| `PreenKitTests.swift` | The engine's place, the version and the log's place |

## Use

One suite, named by its type:

```sh
swift test --package-path app --filter MonitorModelTests
```

All tests of this library:

```sh
swift test --package-path app --filter PreenKitTests
```

A file can hold several suites (`ModuleModelTests.swift` holds `ScanTests` and `CleanTests` among others), and a
file with free functions has none. Filter by a type or function name in that case.

## Dependencies

- `PreenKit`, Swift Testing, the recorded streams in `core/serve/testdata/`, the sources of `core/` and `app/Sources/`.
- Nothing depends on these tests. `make test` and `make app-test` run them with every other Swift test.

## Rules

- No real home, no real removal, no real login item, helper or system extension. Each has a fake.
- A test never waits without a limit. Use `within` or `waitUntil`.
- Time is passed in or moved by hand where the code takes a clock. A few tests still wait a short real time.
- A few tests limit the processor time of a large input; a slower Mac needs a larger limit.

## Not finished

- No test uses a real XPC connection, a real system extension request or Touch ID.
