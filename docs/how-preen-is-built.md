# How Preen is built

Preen is a cleaner and security app for macOS. This page explains its parts, how they keep your data safe, and what is not proved yet.

Words used on this page:

| Word | Meaning |
|---|---|
| Engine | The Go program that scans, plans and removes |
| Helper | A second Go program that runs as root (the administrator account of the system) |
| Plan | The list of what the engine is willing to remove, and what it refuses, with a reason for each |
| XPC | Apple's way for programs to send messages to each other |
| Quarantine | A closed folder where Preen puts a harmful file so that it cannot run |

## 1. The parts and how they talk

| Part | What it is | Code |
|---|---|---|
| Window | The Swift app: screens and menu bar. It never deletes files itself | `app/` |
| Engine | `preen serve`, started by the window. It does the work on files | `core/serve`, `core/engine` |
| Command line | `preen`, the same engine used from a terminal | `core/cmd/preen` |
| Helper | `preen-helper`, started by launchd (the macOS service manager) as root | `core/helper`, `core/root` |
| Preen Monitor | A system extension that uses Endpoint Security, Apple's interface for program starts and file events | `app/Sources/PreenMonitor` |
| Preen Network Filter | A system extension that macOS asks about each new network connection | `app/Sources/PreenFilter` |

```mermaid
flowchart LR
  Window["Window (Swift)"] -->|"one JSON object per line"| Engine["Engine: preen serve"]
  Terminal["Terminal"] --> CLI["Command line: preen"]
  CLI --> Code["Engine packages"]
  Engine --> Code
  Window -->|XPC| Helper["Helper (root)"]
  Monitor["Preen Monitor"] -->|XPC| Helper
  Filter["Preen Network Filter"] -->|XPC| Helper
  Helper --> Code
```

### Window and engine

- The window starts one program, the engine, from one file inside the app.
- They exchange one JSON object per line. The first request is `hello` with a protocol version. Each request has a type and an id, and its answers carry the id back.
- A request names things by ids that the engine made, such as the items of a scan.
- A source check (`app/Tools/check-sources.sh`) refuses window code that could change files or start other programs. So all removal goes through one set of checks.

### Command line

The command line uses the engine packages directly and does not talk to the helper. A clean, an uninstall, a reset or a firewall change is a dry run (it only shows what would happen) unless you add `--apply`. Administrator work from a terminal is `sudo preen root`. Its single commands act at once unless you add `--dry-run`.

### Helper, monitor and filter

The helper offers three separate XPC services:

| Service | Who may connect |
|---|---|
| App service | The Preen app, used by a person who is an administrator. A few operations are open to any person |
| Monitor service | Preen Monitor, running as root |
| Network service | Preen Network Filter, running as root |

The helper checks the code signature of every caller. The caller must be signed with an Apple Developer ID by the same team as the helper. Its build must not be older than the newest build the helper has run, so an old copy cannot be used against it. Each service has its own message decoder, so an operation of one service does not exist on another.

## 2. How a clean works

### Scan

A scan only reads. A catalogue of rules says which places each part of Preen may touch (`core/catalogue/entries`). A rule that could reach a protected place stops the catalogue from loading.

Each rule names how its items are removed:

| Method | Used for |
|---|---|
| Move to the Trash | Things that a person should be able to get back |
| Delete | Items rated safe, such as many caches and logs, and emptying the Trash. These cannot be put back |
| A tool's command | Data that belongs to a tool, which the tool removes itself |

### Plan

The window sends the ids of the chosen items, never paths. The planner checks each one and accepts or refuses it. Every doubt refuses the item.

A plan:

- comes from a scan that ended at most 15 minutes ago (2 hours for a plan of similar photos);
- must run within 15 minutes;
- runs once.

The time the Mac sleeps counts. This stops an old decision from being applied to a Mac that has changed.

### Confirmation

The window shows what will be deleted, what will go to the Trash, what a tool will remove and how much space each takes. When an app that owns a chosen item is open, the confirmation names it and says that Preen will quit it and open it again. An app that does not quit keeps its items. The window never forces it to quit.

Some actions also ask you to prove that you own the Mac, with Touch ID or the password. Administrator work and firewall changes are examples.

Preen remembers such a proof for a time you choose: not at all, or 1, 5, 15, 30 or 60 minutes. It is 5 minutes at first. The padlock at the foot of the sidebar shows whether Preen is unlocked and until when. There you can lock it at once, unlock it before you start, or change the time. Settings has the same choice.

- The time counts from the proof. Using it does not make it longer.
- Preen always locks when the screen locks or turns off, when the Mac sleeps and when Preen quits. The proof is only in memory.
- A longer time asks for the password first. A shorter one holds at once.
- The chosen time is an ordinary setting of your account. Another program that runs as you can change it, up to 60 minutes, but it cannot unlock Preen.

### Run

The executor looks at each item again, just before it removes it.

| Check | What it protects from |
|---|---|
| Protected paths: keychains, mail, messages, photo libraries, cloud folders, keys and sign-in files, browser data and more (`core/paths`) | A wrong rule or a mistake that would reach personal data. A few narrow exceptions exist, each with its own check, such as browser history that you ask to clear |
| Your ignore list, read again | A choice you made after the plan |
| Owner apps, asked again | Removing files of an app that was opened since the plan |
| Identity of the item: device, file number, type and creation time | Another object that took the same name since the scan |
| No link is followed. A delete works through an open handle of the parent folder | A link that leads the removal somewhere else |
| Nothing on another device is removed | Data on a disk mounted inside a folder |

A move to the Trash is made by path, because macOS offers no other way. Preen checks the parent folder and the item right before the move, and the moved object after it.

**A failed move to the Trash is never turned into a delete.** The item stays where it was and the result says so.

### Record and restore

Preen writes an operations log, one line per action. Actions of the helper write a line before they act, and do nothing if the line cannot be written.

| What was removed | How to get it back |
|---|---|
| Moved to the Trash by you | "Put Back" in the Finder |
| Moved to your Trash by the helper | Restore in Preen |
| Put in quarantine | Restore in Preen |
| Deleted, or emptied from the Trash | Not possible |

## 3. Permanent delete

You can choose to delete items for good instead of moving them to the Trash. The choice holds for one run only. Preen does not remember it and never uses it as a fallback.

It has its own confirmation because it removes the one safety net of a clean: the Trash keeps no copy.

- The window shows a further step that lists what is deleted for good and what still goes to the Trash.
- On the command line you use `--delete-permanently`. With `--apply` you type the number of items at a terminal. No option can answer for you.

Only some things can be deleted this way: certain caches that tools fetch again, old installers, and an app with the data that clearly belongs to it and its leftovers. Everything else in the same run still goes to the Trash. This includes all items of the Files screen, shared app parts and startup files. It is never done as root.

A folder that grew or got newer files since the scan is not deleted. It goes to the Trash. This check cannot see every change.

## 4. What the helper may and may not do

The helper does a fixed list of typed actions:

- scan, plan and clean system places such as system caches, logs, apps owned by root and leftovers;
- move items into your Trash, and restore them;
- list and change startup items;
- scan for harmful files and quarantine them;
- show connections and keep the network history;
- manage the firewall and its lists, and cut the network of an AI agent;
- tell which programs your AI agents start;
- install newer data files;
- install a newer version of Preen: only a package signed by Preen's own developer, notarised by Apple and with a higher version. It keeps the old version and puts it back when the new one does not start;
- free the file cache, forget Wi-Fi networks, flush the DNS cache, rebuild the Spotlight index, delete local snapshots, reset the list of background items.

It does not:

- run a command that a client sends. It runs only fixed system tools, such as `pfctl`, for its own typed actions. A test keeps the code that reads requests free of running programs;
- take a path from the app. The app names things by ids that the helper made. The monitor does send paths of files to check, and the helper only reads them;
- send the content of a file in any reply;
- run two scans or cleans at the same time;
- accept a request with unknown or repeated fields, or one over its size limits.

With nothing to do, the helper exits. It stays while the monitor or the filter is connected, or while it records network history. The window itself never runs as root.

## 5. Protection, firewall and agents

### Malware scan

- The scan reads files, running programs, startup items, login items and browser extensions. It removes nothing.
- Rules come from Preen's signed data file and from the XProtect rules that macOS carries.
- A scan says "clean" only when everything was checked.
- You choose what happens to each finding, by its id. Quarantine is the first choice. A failed quarantine is never followed by a delete.
- A finding you keep is remembered by its SHA-256 (a fingerprint of the content) and its path. A changed copy is raised again.

On the command line this is `preen protect`.

### Real-time protection

Preen Monitor stops known harmful programs from starting. It holds no rules and reads no files. It answers from a table in memory and asks the helper about the rest. The helper checks changed files and remembers what it found. Opens of files found to be malware are refused until you choose to keep them.

The monitor fails open: a program it cannot judge in time is allowed. It waits at most 2 seconds. A fault in Preen must not stop the Mac from working.

### Firewall

The firewall uses `pf`, the packet filter of macOS. The helper keeps the rules and loads them.

- You can block or allow addresses and domains, and use built-in or your own lists.
- On first start it is on, with the security lists.
- An allow rule of yours wins over a list.
- Host names of Apple's updates are never blocked by a list or a wide rule.
- If the rule file is damaged, the helper uses the last good copy, or the default.

### Network filter

Preen Network Filter adds rules per app. It can also run in strict mode, where an unknown app has to be allowed before it connects. Apple's own programs and the local network pass.

It reads no content of a connection. Its logs hold counts and states, never a host, an address or an app. It also fails open, so that a fault does not cut the Mac off.

### AI agents

An AI agent here is a coding assistant that runs on your Mac, such as Claude Code, Codex, Copilot CLI, Gemini CLI or opencode.

| Feature | What it does |
|---|---|
| Check of agent files | Reads the files that agents take as instructions, and marks suspect lines, such as hidden text or commands that send secrets away. You can move a flagged file to the Trash |
| Log | Reads the agents' own session files and shows what they did. It only reads them |
| Pause, Continue, Stop | Acts on one session and the programs it started. If Preen cannot tell which session is meant, it does nothing |
| Cut network | Blocks the network of one session. It needs the helper and the network filter |
| Hold files | Moves the files a session made to the quarantine, after you confirm. You can restore them |

Preen itself, terminal multiplexers, programs of other users and programs it cannot identify are left alone.

## 6. Data packages

Data that protects the Mac changes faster than the app. It lives in data files, not in the code.

| Kind | Content |
|---|---|
| `malware` | Malware rules |
| `agent-rules` | Rules of the check of agent files |
| `blocklist-...` | One firewall list each |
| `geoip`, `geocity`, `geomap`, `geoshapes` | Country and city tables and the world map |

### Signed and versioned

Each file is signed with a key that is not in the repository. The app holds only the public key. A file also has a kind, a version and the oldest Preen that can read it. `core/cmd/preen-data` builds and verifies the files, and `make data` runs it. The sources and their licences are listed in [`data/README.md`](../data/README.md).

### Updates

1. The app reads an index of newer files from the server. The index is not signed; each file it names is.
2. It downloads a newer file into its own folder.
3. The engine checks it and installs it. The helper receives it in parts and checks it again itself.

While somebody is signed in, this happens about once a day. You can switch that off.

### A bad file

A file is refused when the signature, kind, version or content is wrong, when it needs a newer Preen, or when it is too large. It must also be newer than what is in use. The data in use stays. If an installed update is later found damaged, Preen uses the file that came with the app.

### What goes over the network

| When | What happens |
|---|---|
| At start and on the account screen | The app reads a small settings file from the account server. The request names the app as `Preen` and the language as `en` |
| Sign-in or new account | The mail address, password and, for a new account, the name you typed go to the server |
| While signed in | The app reads the index and downloads data files |
| When you check for updates of other apps, and once a day after you turned automatic updates on | The engine asks the update addresses that those apps name, and downloads an update if you install it. The daily run downloads the updates it installs and those of open apps |
| When you check for a newer Preen, and in the same daily run | The engine asks GitHub for the newest release of Preen and downloads its package if it is newer |

The connection to the account server is set up to send facts only: no trace of what you did and no content. File names, scan results, findings and network history are not part of these requests. Requests for app updates use HTTPS only and are not sent when the Mac uses a proxy.

## 7. The account

An account is only needed for newer data.

- You sign in with a mail address and password.
- When the server offers it, you can also sign in with Apple or another provider, in a browser sheet.
- When the server allows it, you can make an account in the app.
- The session is kept in the macOS Keychain. Preen does not keep your password.

The code that talks to the account server is in one library, `app/Sources/PreenAccount`.

## 8. How it is tested

| Method | What it does |
|---|---|
| Made-up homes | Removal tests use a temporary home and Trash. A build tag, `preentest`, adds these test seams. A release build does not have them |
| `app/Tools/safe-test.sh` | Runs a test command in a sandbox that cannot write into your real home folder |
| Stand-ins | Tests use fake system parts, and local servers in place of real ones |
| Source checks | Tests and scripts refuse code that breaks a rule, such as a write in a package that only reads |

Run from the root of the repository:

```sh
make test
app/Tools/check-sources.sh
```

### Workflows

`.github/workflows/ci.yml` runs on a pull request, after a merge into `main` and before a release. After a merge its Mac
jobs are left out when the pull request has tested exactly the same files; before a release, when these files have
passed (`app/Tools/ci-tested.sh`). It uses no secret. It runs:

- the engine tests three ways: plain, with test seams, and with the race detector;
- the Swift tests;
- a build of both system extensions;
- the tests of the scripts and the source checks;
- `go vet` and `gofmt`.

### A release

1. Add the version to `CHANGELOG.md` and commit.
2. Tag the commit `N.N.N` and push the tag.

`release.yml` then checks the tag, runs all tests, builds, signs and notarises the app (Apple checks it), records where the files were built, and publishes the `.pkg`, the `.dmg` and their checksums. Before that it runs the checks of Preen's own update on the package. From then on every installed Preen finds the release. It never overwrites a release.

## 9. Known limits

Preen is a preview. These parts passed their own tests and run on very few Macs so far.

| Part | What is not proved |
|---|---|
| Real-time protection | It runs in the released app, but has never met real malware |
| Network filter | macOS accepts it and switches it on. Its rules have hardly been tried with real traffic. It is not known whether cutting or blocking ends a connection that is already open |
| Agents | Pausing, cutting the network and holding files were tried with stand-ins, not in daily use |
| Administrator maintenance tasks | Not run as root on a real Mac |
| Cloud-only files and second disks | Not tried with real ones |
| Move to the Trash | The real system move has no automated test |

Other limits:

- The system leaves small gaps in a delete. For example, a file renamed into place right after its identity check is removed under that name.
- The network filter and the monitor are in the app only in a signed build that has Apple's permission (a provisioning profile) for them.

## 10. Where to look

| Topic | Folder |
|---|---|
| Window: state and logic | `app/Sources/PreenKit` |
| Window: screens | `app/Sources/PreenUI` |
| Line protocol | `core/serve` |
| Command line and programs | `core/cmd` |
| Cleanup rules | `core/catalogue` |
| Scan | `core/scanner` |
| Plan and run | `core/plan`, `core/executor` |
| Protected paths | `core/paths` |
| File handling without links | `core/fsx` |
| Trash | `core/trash` |
| Log and ignore lists | `core/records` |
| Helper | `core/helper`, `core/root` |
| Malware scan and quarantine | `core/protect` |
| Real-time protection | `app/Sources/PreenMonitor`, `app/Sources/PreenMonitorCore` |
| Firewall | `core/firewall` |
| Network filter | `app/Sources/PreenFilter`, `app/Sources/PreenFilterCore` |
| Agents | `core/agentcheck`, `core/agentlog` |
| Data files | `data`, `core/datafile`, `core/dataindex` |
| Account | `app/Sources/PreenAccount` |
| Updates of other apps, and why some are only shown | `core/updates` |
| Updates of Preen itself | `core/selfupdate` |
| Tools and release | `app/Tools`, `.github/workflows` |
