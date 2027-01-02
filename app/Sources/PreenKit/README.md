# app/Sources/PreenKit

The logic of Preen's window, without views. It is a Swift library in the package `app`. It holds one model for
each screen, the words the person reads, the client of the engine and the client of the root helper.

The work on files is not here. The Go engine in `core/` scans, plans and removes. The models in this directory
send requests, keep what the engine answers, and ask the person. `app/Sources/PreenUI/` draws what they hold.

## How it works

1. `EngineClient` starts the engine as `preen serve` and talks to it in lines of JSON.
2. A screen model sends a request through the `EngineService` protocol and reads the events.
3. For a clean, the model asks for a plan, shows it, and sends the run only after the person's yes.
4. Before the root helper moves or deletes files, the model asks `OwnerCheck` (Touch ID or password).
5. When the engine needs the helper, `RootRelay` carries the engine's call to `HelperClient` and the answer back.

## Files

### Engine, helper and the wire

| File | What it does |
|---|---|
| `EngineClient.swift` | The client of the engine: starts the one process, splits lines, matches events to requests, reports exits. `stop` closes stdin, then sends SIGTERM, then SIGKILL. While a request that may change the Mac is open there is no SIGKILL, and it looks again every 3 seconds |
| `EngineService.swift` | The `EngineService` protocol that the models use; `EngineClient` is the real one |
| `Models.swift` | The events and requests of the engine's protocol, and their decoding |
| `OverviewEvents.swift` | The events of the Overview scan and run |
| `FilesModels.swift` | The fields and the plan block of the Large Files module, and the fields and groups of Similar photos |
| `NetworkModels.swift` | The answers about connections and the map table |
| `NetworkHistoryModels.swift` | The answers about recorded requests and the state of "Record network history" |
| `FirewallModels.swift` | Rules, lists, log pages and the state of the firewall |
| `AgentsModels.swift` | The events of the check of agent files, decoded strictly, with their limits |
| `ExtensionsModels.swift` | The extensions of apps and browsers on the wire, with their limits |
| `ExtensionsModel.swift` | The two lists of the Extensions page and its words. One change at a time; the switch takes the state the engine read, never the click. A newer list drops older answers. The app waits 2 minutes for a list and 1 for a change. The plug-ins of the page are the `ModuleModel` of the module `extensions` |
| `MaintenanceModels.swift` | The maintenance tasks and local snapshots on the wire, with their limits |
| `MaintenanceModel.swift` | The Maintenance page and its words. The state is read when the person opens the page. DNS, Spotlight and the snapshot deletion ask for the proof of the person first. One thing runs at a time; the last run of a task is kept in `Preferences` only for `done` and `partial`. A running deletion can be stopped, by its button and by "Stop and Quit"; a task cannot |
| `UpdatesModels.swift` | Newer versions of other apps on the wire: decoded strictly, with bounds and safe names |
| `UpdatesModel.swift` | The Updates page. The check starts from its button, or once a day when the person turned that on; one update at a time, after a yes or in the daily run; the result lives for this session. On a Mac with a proxy it says that nothing was asked |
| `UpdatesText.swift` | The words of the Updates page, one for each reason the engine sends |
| `WifiModels.swift` | The remembered Wi-Fi networks on the wire, with their limits |
| `WifiModel.swift` | The "Wi-Fi networks" part of the Privacy page and its words. The list is read only when the person asks. The proof of the person comes before `wifi_forget`, and a running removal can be stopped. No name of a network is logged, stored, copied, exported or put into a notification; names live only in this model and the window |
| `ProtectModels.swift` | Findings, progress and plans of a Protection scan |
| `RootModels.swift` | The administrator parts of a plan and a run, and restore answers |
| `UninstallModels.swift` | The events and plan blocks of quitting and uninstalling apps |
| `UninstallRootModels.swift` | The administrator blocks of an uninstall |
| `StartupReset.swift` | The answer to the reset of the background items list, and its words |
| `HelperClient.swift` | The `HelperClient` protocol, the signature rule, and `XPCHelperClient`, the XPC connection |
| `HelperWire.swift` | The JSON messages of the root helper |
| `HelperData.swift` | A new data file to the helper with `data_begin`, `data_part`, `data_end` and `data_abort`: the bytes go, never a path. Only when `hello` lists `data` |
| `HelperService.swift` | Registers and removes the helper with macOS |
| `RootRelay.swift` | Carries the engine's calls to the helper and the answers back, without reading them. For a person who is no administrator it carries only `fw_asks`, `fw_answer`, `net_cut`, `net_uncut`, `net_cuts`, `agent_follow` and `agent_events` (which gets 45 seconds, as the helper holds it for up to 20) |
| `HelperChangeChain.swift` | Passes each change of the helper's state to the engine, then to the screens, in order |

### The account and newer data

| File | What it does |
|---|---|
| `ServerSetting.swift` | The server: Preen's own. Only in a build for companies: the managed setting when macOS forces it, else the person's choice, else the default, written only here. The check of an address |
| `ServerFacts.swift` | The parser of `app.json` of a server and the last good answer kept for each address |
| `ServerModel.swift` | Owns the account and update models of the server in use. A new address signs out, empties the folder for new files and forgets the last look. A session of an earlier address or client is signed out where it was made |
| `Account.swift` | The `AccountService` protocol, the ways a server offers (only password, Apple and OpenID Connect survive), the problems and their words, the rough check of a mail address |
| `AccountModel.swift` | Sign in with a password or a provider, second factor, registration until the address is proved by a new sign-in (at most every 5 s, for 15 minutes), sign out, delete after a yes. No password is kept. A late answer after Cancel or a sign-out changes nothing. After "sign in again" it never deletes an account with another id |
| `DataPage.swift` | What "Preen's data" shows, worked out from the server model and a clock, with its words |
| `DataUpdate.swift` | The answers of `data_state`, `data_index` and `data_install`, the `DataSource` and `HelperDataInstalling` protocols, the words for each failure |
| `AutoUpdates.swift` | The updates that run by themselves: off until one yes, then once a day. It uses the list and the requests of `UpdatesModel`. A closed app is updated; the checked update of an open one waits for the button, the end of the app or a restart. Major upgrades and apps that were left out are not touched. Keeps the last 50 results |
| `AppStoreUpdates.swift` | Whether the App Store updates its apps by itself, read from the setting of macOS, and the words for it |
| `SelfUpdate.swift` | A newer version of Preen itself: looks, downloads, and hands the package to the helper. By itself only with no window open and nothing running that a quit would break. Without the helper it shows the package in the Finder. A version that did not start is not tried again by itself |
| `SystemUpdateConditions.swift` | What the daily run waits for: a connection without a data limit, and mains or at least 30% of battery without Low Power Mode |
| `DataUpdateModel.swift` | Gets newer data one file at a time, only while signed in, at most one run at once. By itself at the start when the last look is older than 20 hours, then about once a day. What the helper is owed goes when it is ready and after sign-in, fetched only when the helper can take it |

### The app model and shared rules

| File | What it does |
|---|---|
| `PreenKit.swift` | The version string, the engine's place in the app bundle, the place of the operations log |
| `AppModel.swift` | The one model of the window: engine client, modules, sidebar choice, quitting |
| `AppModel+Commands.swift` | Screen order, menu commands and why switching screens is blocked |
| `ModuleNames.swift` | The name and sidebar place of each module, the section Agents among them |
| `ModuleModel.swift` | The model of one module: scan, selection, plan, run |
| `ModuleModel+Apps.swift` | Choosing apps in the Applications module |
| `ModuleModel+Overview.swift` | A module screen that shows the Overview's scan, and the shared selection |
| `DerivedLists.swift` | Lists made from a module's items, kept until the items change |
| `ReviewList.swift` | Filters and sorts the items of one group |
| `Report.swift` | The Done report: outcomes, rejections, result tiles and confirmations |
| `ResultText.swift` | The sentence for each reason the engine sends with a result |
| `ItemDisplay.swift` | How an item is named and described; words for scan notes |
| `DisplayText.swift` | Makes a name or path from disk safe to show |
| `RiskText.swift` | The three risk levels in plain words |
| `RemovalText.swift` | The words around the choice to delete permanently |
| `CleanPrompt.swift` | The question before a real clean |
| `Privacy.swift` | The Privacy page: names of traces, their words, and the confirmation made from the engine's plan |
| `PermanentPreview.swift` | The question before a permanent run |
| `RootPreview.swift` | The question before a clean with system items |
| `SystemText.swift` | Words for system items |
| `EngineText.swift` | What the person reads when the engine stops |
| `EngineCommand.swift` | The Terminal commands the window shows, with the full path of the engine |
| `ColumnMath.swift` | Arithmetic of the column layout |
| `ScrollMath.swift` | Arithmetic of the scroll edge fade and the smallest window size |
| `PageLoad.swift` | How a page opens: the loading state and its shortest time |
| `AppIconSource.swift` | Which icon to show for a path |
| `AccessGate.swift` | Whether to show the Full Disk Access screen, and its words |
| `SetupRules.swift` | The first-run setup: seven steps, their rows from the states, and the words. `AppModel` keeps what was left out and the version of the finished setup; the window opens on the Overview |
| `Punycode.swift` | The readable form of internet names with letters outside ASCII, for display only |
| `Preferences.swift` | The window's settings, kept in the app's own defaults or in memory |
| `ScanSchedule.swift` | The settings of scheduled scans |
| `AgentFileWatch.swift` | While Preen runs, a changed agent file is checked soon after: 10 seconds after the last change, at the latest a minute after the first, at most once in 5 minutes, never beside a running check, off with the daily agent check. A minute after the start, and after the daily check is turned on again, one quiet check runs when nothing is watched yet. When only watched files such as `~/.claude.json` changed, at most once in 30 minutes. Counts only a changed path that fits the engine's patterns (`AgentsWatch`), so session history starts no check |
| `FolderEvents.swift` | The real report of changed files (FSEvents, no root); hands over paths and flags only |
| `ScanScheduler.swift` | Looks once a minute which scans are due and runs them; a scheduled scan only measures. The daily updates of apps run on it too |
| `SystemState.swift` | The protocol that says whether the Mac is awake and unlocked, and a fixed one for tests |

### Similar photos

The engine lists the pictures. These files read and compare them on this Mac, for the Similar photos list of the
Files screen.

| File | What it does |
|---|---|
| `PictureReader.swift` | Opens a listed picture only when it is still the listed file, never following a link or fetching from iCloud, and brings it to one form: sRGB, no transparency, long side 299 points |
| `PicturePrint.swift` | The Vision feature print, at a fixed revision with the whole picture fitted in, behind the `PicturePrinting` protocol |
| `PictureCompare.swift` | Compares one file at a time with a time limit and cancel, then groups the pictures, closest pairs first, and suggests one to keep |
| `FilesSimilar.swift` | The model of the Similar photos list: the run and its cancel, the ticks, the plan by item id, the words, and the small pictures of the rows |

Rules:

- A file is at most 200 MB and 200 megapixels, with no side over 30000. Nothing is written.
- Every file is brought to the same form before it is measured, so that the same pixels give the same numbers.
  Only a RAW file uses the picture embedded in it.
- A group holds only pictures that are each within the threshold of all others. Two pictures of one shot are
  never in one group. At most 2,000,000 near pairs are joined, the closest; over that a group may be missed, and
  the page says so. The page shows "Grouping" while they are joined, and Cancel works there.
- A file that hangs is left out after 10 seconds. With more than four such threads left, the run ends with an
  error. The small pictures have the same limit and bound: a hung one shows the placeholder.
- The open file must be at the listed path. The one exception: a home that is itself a link may appear in the
  real path as what it leads to.
- The threshold is one constant, 0.35, set with drawn pictures, not with real photos. Pictures of pure noise or
  even texture can be grouped although they differ.
- Nothing is ticked at the start, one picture of each group always stays, and there is no action over all groups.
- A new scan, another folder, Back or a stopped engine drops the groups and pictures; a late answer is ignored.
  A clean stops a running comparison. Another screen does not: it can take many minutes and goes on.
- A scan for pictures holds for 2 hours for a plan of similar photos. Every other plan keeps 15 minutes.
- The confirmation and the tile say when a picture is also removed from iCloud and other devices, or may be.
- A picture in no group cannot be ticked in the other lists. Each list says so and offers "Scan Again".
- The small pictures are read through `PictureReader`, two at a time, and kept in memory only, at most 64 MB.
- Only `PictureReader.swift` and `PicturePrint.swift` may use ImageIO and Vision (`app/Tools/check-sources.sh`).

```sh
swift test --package-path app --filter 'Picture|Similar'
```

### AI agent files

The model and the words of the check of agent files. The screen is `app/Sources/PreenUI/AgentsView.swift`, the page "Files and Access" of the Agents section.

| File | What it does |
|---|---|
| `AgentsModel.swift` | Scan, the scheduled background scan, the keys for the alert, list by agent, jobs, what was not checked, the count of lines on the page, Keep and Raise Again, move to the Trash after a question. A quiet check keeps the second opinion of files with the same content, and waits for a running one and for an open move |
| `AgentsText.swift` | All words of the screen, and hidden characters written as codes |
| `AgentsAccessText.swift` | The words of what each agent may do. What could not be read is said on the card, and an empty list never reads as "none" then |
| `AgentsOpinion.swift` | The second opinion: what a model is asked (parts, numbered lines, marks) and what counts as its answer |
| `AppleOpinion.swift` | Apple's on-device model (macOS 26 and later). The only file that imports FoundationModels |

Rules that hold here:

- A malformed or unexpected event fails the whole request. Half a list is never shown.
- "All clean" needs a finished scan with everything checked and no finding on the page. The summary counts the high and medium lines on the page, so Keep and Move change it.
- After Raise Again a file or job is "not checked" until the next scan, because the engine sends a kept file without its findings. Its alert key comes with that scan.
- A hook or task flagged only as a job is kept through its file.
- A file behind a link or loaded by an `@` line shows both paths. It gets no Move and is not given to the model.
- Move to Trash is not offered for settings and tool server files, below `~/.claude`, or for a file without a finding of its own.
- A move runs only after the question, once. No Touch ID: these are the person's own files and nothing runs as root.
- `path` names what a request acts on. It is never put into a text.
- What each agent may do is asked only of an engine that lists `agents-access`. An agent this app does not know is shown by its name; a permission without an answer is a fault.
- The scheduled check never shows a scanning page. A failure leaves the screen as it was. A question, a move or a Keep keeps the list; the new result then only feeds the alert. It does not start while the model is asked; the scheduler tries again.
- The person's Scan, Keep or Move cancels a background check first, because the engine takes one check at a time.
- The alert gets one hashed key per high finding that is not kept. An incomplete check only adds keys. `AlertWatcher.follow` joins the model and the rules. The keys are stored with the alert state, so the menu bar line is there after a restart; a stored key posts nothing.
- The on-device model is asked only by the person. A file is at most one line number, in memory only. It changes no finding, count, choice or alert.
- A refusal, an error, a wrong line or a timeout (60 seconds for a part, 20 minutes for all) is "no answer", never "clean". At most 200 files are asked, high findings first.
- A part is at most 2500 characters and 80 lines, so that Persian text also fits the model's 4096 tokens. Parts share 2 lines. A part that is still too long is halved once.
- Not finished: a file flagged only by the model offers no Keep, because the engine keeps only a file it has a finding for.

Test: `swift test --package-path app --filter Agents`

### Agent log

The models, the geometry and the words of the pages Activity, Sessions, Log, and Timeline, Tokens, Files, and Programs and Network of one session, in the Agents section. Only for an engine that lists
`agentlog`. The views are in `app/Sources/PreenUI` (`AgentsScreen.swift` and the files that start with `Agent`).

| File | What it does |
|---|---|
| `AgentLogModels.swift` | The events of the `agentlog_*` requests (with the files, the programs, the context and the helpers of a session), the filters and queries, and the reading of answers in parts |
| `AgentLogModel.swift` | The state, the one watch and its retry, turning on and off, Clear after a question and the owner check, one card per agent |
| `AgentSessionsModel.swift` | Sessions: the runs with filters, by page, refreshed from the watch |
| `AgentSessionModel.swift` | One session: head, lanes, steps in groups, filters, chosen span, chosen step, the pill, the page shown, the path asked for a file, the step "Show in Timeline" asked for |
| `AgentAllLogModel.swift` | Log: every action by page of 100, its filters and time windows, the changes of the watch, the pill, at most 5,000 actions held, the chosen action, Save |
| `AgentStepDetails.swift` | What the sheet with the details of a step reads; the models of a session and of the Log give it |
| `AgentPageLoader.swift` | What the pages beside the Timeline read: when first seen, for a new span, after growth at most once in 5 seconds (Programs and Network: every read counts, 10 seconds); late answers dropped |
| `AgentTokensModel.swift` | Tokens: the parts of the bar, the lines of models, requests and helpers, the chart of the context |
| `AgentFilesModel.swift` | Files: the tree (chains of folders, outside the project), search, Changed only, Not in the log (files only the monitor saw), counted folders, open folders, keys |
| `AgentProgramsModel.swift` | Programs and Network: the filters, the hosts, the chosen line and program, keys, and the read every 10 seconds while the session works |
| `AgentProgramTree.swift` | The tree of programs, the filters, and equal finished children as one line |
| `AgentProgramsText.swift` | The words of Programs and Network, also how the programs were found (every program, the list every 2 seconds, or a lost monitor) |
| `AgentControlModel.swift` | Pause, Continue, Stop and cutting the network, one model for the window: the paused and the cut sessions, one action at a time per session, the question before Stop, the answers. Nothing is sent twice by itself |
| `AgentControlText.swift` | The words of Pause, Continue, Stop and the cut, which buttons a session has, and what an answer says and whether it is a warning |
| `AgentHoldModel.swift` | The sheet "Hold files of this session", one model for the window: the list, the ticks, the question, one move at a time, the result. An old plan is read again and never sent by itself |
| `AgentLooking.swift` | Tells the engine every 20 seconds that the page Activity is in front of the person, and once when it is not |
| `AgentHoldText.swift` | Its words, one for every reason the engine gives for not holding a file |
| `AgentWarningModel.swift` | The message about a dangerous action of an agent: which actions make one, its items, phases, timer, buttons, the seen marks, the settings and the question before quitting. It draws nothing |
| `AgentWarningGate.swift` | What Return and Escape do in the message, the second before its buttons count, and whether it can be drawn |
| `AgentWarningText.swift` | The words of that message, a phrase for every high rule of the engine, and the cleaning of an agent's text |
| `SessionLanes.swift` | The geometry of the lanes, without views: placing, zoom, ticks, hit test, keyboard |
| `AgentSessionSupport.swift` | The throttle of refreshes and the requests a page has open |
| `AgentLogText.swift` | The words of Activity, sizes, and an agent's text made into one safe line |
| `AgentSessionText.swift` | The words of Sessions and Timeline: durations, tokens, cost, counts, kinds, VoiceOver |
| `AgentPagesText.swift` | The words of Tokens and Files: shares, cost line, reads and changes, changed lines, times, context |
| `AgentAllLogText.swift` | The words of Log: states, day headings, the name of the saved file |

How a view uses them: `log.sessions`, `log.session` and `log.allActions` of `AgentLogModel`. A page calls `appeared()` (for a session
`open(_:)`) and `disappeared()`; Activity calls `screenAppeared()` and `screenDisappeared()`.

Rules that hold here:

- One `agentlog_watch` for the app. It starts when the record is on or the page is open, and stays until the engine ends. A restarted engine gets a new model. A watch that failed starts again after 5, 15, 60 and then each 60 seconds, while a page that needs it is open.
- Activity keeps only its own data. The other pages ask for theirs and hear of changes as `AgentLogListener`.
- Sessions is read again at most once in 2 seconds, a session at most once a second and only for itself and its helpers.
- Tokens, Files, and Programs and Network keep the old content while they read again. A page that is not seen reads nothing.
- `agentlog_changes` with `programs` names no session, so the open page asks again for its own.
- A program that is not in the agent's own log is said in the calm colour: it is no fault.
- The engine gives no number with a point of the context. When the points are thinned, the call number is worked out and said as "About call".
- A list that is scrolled does not move: new steps and actions wait behind the pill.
- The Log decides in the window whether a new action fits its filter, as `Filter.match` of `core/agentlog/store` does: names byte for byte, `from` included, `to` not, whole seconds. Only the engine can search, so with a search text the first page is read again, at most once in 5 seconds.
- The Log keeps the engine's order: by time, ties by the first eight bytes of the SHA-256 of the id. At 5,000 actions no older page is read; the page says to narrow the filter.
- Save sends exactly the filter shown, to the file the person chose.
- The texts of at most 1,000 steps are held; the others are asked again.
- An answer for another session, filter or span is dropped. Leaving a page cancels what is open.
- Kinds, results, agents and rules are texts, so a newer engine's words never fail the decoding.
- Clear Log runs only after the question and Touch ID or the password. Changing to Actions only is asked first, because older days are removed.
- What an agent wrote is data: cut, made safe, and drawn verbatim.
- "Working now" is an open action, or a last action under 2 minutes old.

Not finished:

- The page Programs and Network cannot pause or stop a program.
- Nothing calls `agentlog_entries`.
- `agentlog_usage` is decoded but not asked for. The chart of the context uses `agentlog_context`.
- The engine names no source of a step (session file or macOS) and cannot give the rest of a cut text.

Test: `swift test --package-path app --filter 'AgentLog|AgentAllLog|AgentSession|AgentPages|SessionLanes'`

The message comes for a high mark on an action that started at most 10 minutes ago, once per session and rule. `AgentWarningModel` listens to the one watch of `AgentLogModel`, and its buttons go through `AgentControlModel`. `AgentWarningPanel` of PreenUI draws `current` and the app's `AskPanelController` sets `canDraw`; while it is false a notification tells of each message. For a second after the message appears or changes, only Skip and Cancel take a click and no key counts (`AgentWarningGate`), so that typing meant for another window decides nothing. The settings and the marks are in the preference store; a mark is hashes and a time, and only a project's folder name is kept readable, for a rule the person does not want to be asked about.

Holding files: `agentlog_hold_list` gives each file an id and `agentlog_hold` takes the plan and the ticked ids, never a path. Only a `can` file of the state made or perhaps made can be ticked. A move goes on when the sheet is closed, and its result shows when the sheet of that session opens again. The sheet opens from the page Files and from the menu More of the message. A quarantine entry with an agent `origin` says "From <agent>" and the session's title, which `QuarantineModel` asks for, for at most 20 sessions a reading. Test: `swift test --package-path app --filter 'AgentHold'`

### Overview

| File | What it does |
|---|---|
| `OverviewModel.swift` | The model of the Overview: one scan of all steps, the summary, one plan and one run |
| `DateText.swift` | The one form of a date and a time on the screen |
| `OverviewText.swift` | All words of the Overview |
| `OverviewLargeFiles.swift` | The Large Files result the Overview shows |
| `OverviewNetwork.swift` | The rows of the Network card |
| `OverviewThreats.swift` | The threat part of an Overview run |

### Applications, permissions and uninstall

| File | What it does |
|---|---|
| `AppRows.swift` | One row for each installed app and its parts; the list, filters and sorts |
| `AppPlan.swift` | What a clean does to each app: the preview and the outcome |
| `AppText.swift` | Words of the Applications module |
| `UninstallRun.swift` | What the person sees while a run quits apps |
| `UninstallText.swift` | Words of the quit to uninstall |
| `UninstallRoot.swift` | The part of an uninstall that the helper does |
| `PermissionsModel.swift` | The model of the permissions view and of a permission reset |
| `PermissionsLeftovers.swift` | Permissions left by apps that are gone |
| `PermissionsText.swift` | Words of the permissions view |
| `OwnerQuitText.swift` | Words and rules for an open app that the engine quits, cleans and opens again |

### Large Files, Memory and Startup

| File | What it does |
|---|---|
| `FilesModel.swift` | The model of the Large Files screen; it only asks for the Trash |
| `FilesDownloads.swift` | The Downloads list, by source |
| `FilesDuplicates.swift` | The Duplicates list |
| `FilesSizes.swift` | The Folder sizes list |
| `FilesSizesRemove.swift` | The ticks of Folder sizes, the question and the move to the Trash |
| `DiskMapModel.swift` | Map or list, the words of each tile, the arrow keys, the path for "Show in Finder" and the kept layout |
| `DiskMapLayout.swift` | Where the squares of the disk map of a folder go |
| `FilesText.swift` | Words and choices of the Large Files screens |
| `MemoryModel.swift` | The model of the Memory screen: read, quit, Force Quit and Free up |
| `MemoryText.swift` | Words and figures of the Memory screen |
| `StartupModel.swift` | The model of the Startup screen, with the batch removal of broken items |
| `StartupText.swift` | Words of the Startup screen |
| `LoginLaunch.swift` | Preen's own login item, through `SMAppService.mainApp` |
| `LoginLaunchModel.swift` | Turns login opening on once, then follows the person's choice |

### Protection and real-time protection

| File | What it does |
|---|---|
| `ProtectionModel.swift` | The model of the Protection screen: scan, the check of one file, folder or app (a model of its own, so the last scan stays), pick, plan, confirm, run |
| `ProtectText.swift` | Words of the Protection screen |
| `QuarantineModel.swift` | The Quarantine list and putting one item back |
| `QuarantineText.swift` | Words of the Quarantine list |
| `RootRestoreModel.swift` | Puts back what the helper moved to the Trash, after a dry run and a yes |
| `FilterService.swift` | The requests to macOS about the network filter's extension and configuration. The only file that uses NetworkExtension |
| `FilterModel.swift` | Turns the network filter on and off, the extension first and the filter first in turn. At launch it replaces an older filter that is on, and it turns the filter off before the helper is removed |
| `FilterState.swift` | The states of the network filter, made of what macOS and the helper say |
| `FilterText.swift` | Words of the network filter |
| `StrictModel.swift` | Strict mode: asks the engine for open questions from launch, often while one can come and else every 5 seconds, and sends the answers. Under strict mode a failed poll is tried again after half a second, up to the sixth in a row. It needs no state of the firewall, so a person who is no administrator is asked too; "Always" needs that state. `AskOrder` says what the one panel shows next: a question, then the message about an agent, then a blocked site |
| `AskCards.swift` | The cards of blocked sites that wait for the panel, and where the panel stands |
| `ReadLimit.swift` | The limit of one read of an extension's or the filter's state from macOS |
| `StrictText.swift` | Words of strict mode |
| `MonitorService.swift` | The requests to macOS about the monitor's system extension |
| `MonitorModel.swift` | Turns real-time protection on and off and keeps its state |
| `MonitorState.swift` | The states of real-time protection |
| `MonitorRow.swift` | What the row on the Protection page shows for each state |
| `MonitorText.swift` | Words of real-time protection |
| `MonitorWire.swift` | What the helper says about the monitor and its found files |
| `MonitorFoundModel.swift` | The files real-time protection found, the choice for each, the kept files, a listed file that is not at its path any more, and a held file that moved (Keep or take off the list) |
| `MonitorFoundNotices.swift` | Which held files to announce |

Rules of real-time protection:

- `AppModel.start` replaces an older monitor once the helper is ready; `MonitorFoundModel` tries again when the
  helper gets ready later, or when the person switches a disabled extension on.
- macOS is asked about the extension at the start, when the Protection page opens or comes to the front, after
  an action, and otherwise at most every 30 seconds (every 5 while the page waits for the person's approval).
  An app without the monitor never asks.
- Keep sends the hash and group of the file as it was shown.
- A program that started before its check ended is never called stopped.

### Network and Firewall

| File | What it does |
|---|---|
| `NetworkModel.swift` | The model of the Network screen. A change of "Record network history" and "Clear History…" ask for the owner check when the helper records |
| `NetworkModel+Links.swift` | Which apps the list shows, and the links from a card to Applications or Startup |
| `NetworkText.swift` | Words of the Network screen |
| `NetworkMapMath.swift` | Where a place is drawn on the world map |
| `NetworkPlaces.swift` | The points and rings of the live map |
| `FirewallModel.swift` | The models of the Firewall screen and of its log |
| `FirewallLists.swift` | The list groups and the log filters |
| `FirewallText.swift` | Words of the Firewall screen and the Block sheet |
| `FirewallApp.swift` | A rule for one app: when it can be made, its choices and kinds, the app read from a bundle |
| `FirewallMath.swift` | Address arithmetic and the choices of the Block sheet |
| `FirewallPublicSuffix.swift` | Two-label public suffixes that the Block sheet never offers |
| `FirewallBlockedGroups.swift` | Blocked requests as one card per app and destination |
| `FirewallBlockNotices.swift` | Which new blocked destinations to notify about |
| `FirewallTimedAllow.swift` | "Allow..." for a limited time |
| `FirewallAsk.swift` | When Preen asks about a blocked site, and the words |
| `FirewallAskCards.swift` | Which cards get an ask panel, and how long the panel stays |
| `GeoSearchModel.swift` | The Place field of the Add Rule sheet |
| `PagedNames.swift` | The names of one list, read in pages |

### Menu bar, alerts and the owner check

| File | What it does |
|---|---|
| `MenuBarModel.swift` | The model of the menu bar panel |
| `MenuBarText.swift` | Words and figures of the panel |
| `MenuBarFigure.swift` | The one figure beside the menu bar icon |
| `AlertRules.swift` | When to raise an alert, as a value with time passed in |
| `AlertWatcher.swift` | Reads the Mac every 30 seconds while an alert is on, and posts through `AlertPoster` |
| `OwnerCheck.swift` | The `OwnerCheck` protocol, `LocalOwnerCheck` (Touch ID, then password) and `NoOwnerCheck`, the default of every model, which approves nothing |
| `OwnerLock.swift` | Keeps a successful check valid for the time the person chose (every time, or 1 to 60 minutes; 5 at first), and the model of the lock in the sidebar |
| `HelperState.swift` | The states of the root helper that the app shows |
| `HelperModel.swift` | The helper's state and the actions Install, Remove and update |
| `HelperText.swift` | Words of the helper section of Settings |

## Use

Another target imports the library. This starts the engine inside an app bundle and builds the app model:

```swift
import PreenKit

let client = EngineClient(executable: PreenKit.engineURL(in: .main))
let model = AppModel(client: client, preferences: Preferences.standard, ownerCheck: LocalOwnerCheck())
```

The app does this in `app/Sources/Preen/PreenApp.swift`. To build the library from the repository root:

```sh
swift build --package-path app --target PreenKit
```

The `Makefile` builds against the macOS 26.5 SDK when it is installed. Set `SDKROOT` to it for the same result.

## Files that may use certain system interfaces

`app/Tools/check-sources.sh` reads every Swift file and refuses calls that change files, start programs or reach
system services. `app/Tools/check-sources.pl` holds the rules. In this directory the exceptions are:

| File | What it may use | Why |
|---|---|---|
| `EngineClient.swift` | One `Process()`, `p.terminate()` and a SIGKILL of that process | The engine is the only program the app starts and stops |
| `HelperClient.swift` | XPC and code-signing calls, one service name | One door to the root helper, checked before use |
| `HelperService.swift` | `SMAppService.daemon` with one property list name | Registering the helper is the only daemon change |
| `LoginLaunch.swift` | `SMAppService.mainApp` | Opening Preen at login needs no other call |
| `FilterService.swift` | The system extension framework and NetworkExtension, one identifier, a filter of sockets only | One place asks macOS about the filter |
| `MonitorService.swift` | The system extension framework, one identifier | One place asks macOS about the monitor |

Only `HelperModel.swift` may make `SystemHelperService`, once. The check also limits where
`SystemMonitorService` may be named. A comment that holds a banned word fails too: reword the comment.

## Dependencies

- Depends on Foundation and macOS frameworks. It uses no outside Swift package.
- Needs at run time the engine (`core/cmd/preen`) and, for system places, the helper (`core/cmd/preen-helper`).
- `PreenUI`, `Preen` and both test targets `PreenKitTests` and `PreenUITests` depend on it.

## Rules

- The Privacy module (`privacy`) is never a step of the Overview. Its plan may only move to the Trash: any other
  plan is not run. A set of files that moved in part is never shown as done. Its Wi-Fi networks are a part of the page with a
  question of their own.
- No file is removed, moved or written here. One engine holds all safety checks.
- No path or command goes to the helper from a view: a request names what the engine scanned or planned.
- A model decides nothing about what may be removed. The engine decides; the model words it.
- A name or path from disk goes through `DisplayText` before it is shown, so a crafted name cannot mislead.
- A real run needs the person's yes. A permanent run is chosen for one run and never remembered.
- Anything that acts on the Mac sits behind a protocol, so tests use a fake.

## Test

```sh
swift test --package-path app --filter PreenKitTests
```

See `app/Tests/PreenKitTests/`.

## Not finished

- `XPCHelperClient` and `SystemMonitorService` are tested with fakes only, not against real macOS services.
- No build with the monitor was ever signed, so real-time protection has never run.
- Touch ID in `LocalOwnerCheck` has no automatic test: it waits for a person.
