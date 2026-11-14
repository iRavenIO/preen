# Part 3 design: Developer, Virtual Machines, AI Models

Date: 2026-11-14
Foundation: [2026-11-11-foundation.md](2026-11-11-foundation.md). Everything there still holds; this
document adds three modules and the one new removal kind they need, owner commands.
Status: design

## 1. Goal

The three modules where a developer's Mac keeps the most space: build output, package downloads,
simulators, virtual machine disks and model files. On the reference Mac they hold about 90 GB, of
which about 61 GB are simulator runtimes.

Reach is measured as in part 2: everything CleanMyMac offers for these kinds of data is offered
here too (section 7). Wider reach never weakens a check.

## 2. Three ways to remove

| `remove` | Who removes | Used for |
|---|---|---|
| `delete` | the engine, as in part 1 | `safe` items only |
| `trash` | the engine, as in part 1 | `review` and `never-auto` items |
| `command` | the tool that owns the data, through its own command | data the tool keeps an index of, or that the user cannot delete by hand |

`command` is new. It is allowed at every risk level, and the risk level still decides preselection
and confirmation exactly as before: `safe` command items are preselected, `review` ones are not,
`never-auto` ones need a per-item yes.

An entry uses `command` only when a plain delete would be wrong:

- the tool keeps an index that a delete would break (Ollama models, simulator devices);
- the files are not the user's to delete (simulator runtimes are owned by root);
- the files are write-protected by the tool (the Go module cache).

Everything else in these modules is `delete` or `trash`, like part 1.

## 3. Owner commands

### 3.1 Tools

A tool is a catalogue record, separate from entries:

```yaml
tools:
  - id: go
    binaries: ["/opt/homebrew/bin/go", "/usr/local/go/bin/go", "/usr/local/bin/go"]
    env: {GOFLAGS: "", GOTOOLCHAIN: "local"}
    locate:
      args: ["env", "GOMODCACHE"]
      parse: line
    remove:
      args: ["clean", "-modcache"]
    timeout: 10m
```

- `binaries`: absolute paths, tried in order. PATH is never used. A candidate is accepted only if,
  after resolving symbolic links, it is a regular executable file owned by root or by the user, not
  writable by group or others, and every folder above it is owned by root or the user, not
  writable by others, and writable by its group only when that group is `wheel` or `admin`
  (whose members can already act as root; `/opt/homebrew/bin`, `/usr/local/bin` and
  `/Applications` are group-writable by `admin` on a normal Mac). The resolved path is what runs
  and what the log records.
- `env`: the process gets only `HOME`, `USER`, `LOGNAME`, `TMPDIR`, `PATH=/usr/bin:/bin`,
  `LANG=C`, plus the tool's own fixed keys. Nothing from the engine's environment passes through.
  `TMPDIR` is the per-user temporary folder the system reports (`confstr`), checked to be the
  user's own with mode 0700, so the engine needs cgo on macOS. A tool may not set the reserved
  keys or any `DYLD_` or `LD_` key. Go runs with `GOENV=off`, so the user's go settings file cannot
  move its module cache, and xcrun runs with `--no-cache`.
- `locate`: a read-only command that tells where the tool keeps its data. `parse` is `line` (one
  path per line), or `json` with a field path. A located folder is refused when it is `/`, the
  home, a folder that holds the home, or outside the protected-path rules (so a Go module cache
  outside the home is not offered).
- `list`: optional, a read-only command that lists the things the tool can remove, parsed as JSON
  (simulator runtimes and devices) or by a strict text format (Ollama models). Used by the scanner.
- `remove`: the removing command. Arguments are fixed strings plus at most one value taken from the
  item (a model name, a runtime id, a device id). That value must match a pattern given in the
  entry (for example `^[0-9A-F-]{36}$` for a device id) and is passed as one argument. No shell is
  ever involved; the engine starts the binary with an argument list.
- `timeout`: the command is stopped after it, and the item is reported as failed.
- stdout and stderr are captured, capped at 64 KiB each, and the end of them goes into the
  operations log.

### 3.2 Scan

The scanner walks paths as before. For entries with a `list`, it also runs the tool's list command
(read-only) and turns each listed thing into an item. Every item still has a path the scanner can
stat: the model's manifest file, the runtime's folder, the device's folder. The item's id, size on
disk, last used and identity come from that path, as for any other item.

A record whose path is not a clean absolute path makes its whole list fail rather than be
trusted. A tool whose binary is not found, whose list command fails or times out, or whose output
does not parse gives a note (`tool-missing`, `tool-failed`) and no items from that list. Items found by walking
paths are not affected.

Sizes for listed items: an item whose path is inside the home is measured by walking it, as any
item. A simulator runtime lives on its own mounted volume outside the home, which the scanner never
crosses into, so its size is the `sizeBytes` the tool reports, shown as reported by the tool.
Identity (device, inode, type, creation time) always comes from stat of the item's path.

### 3.3 Plan

For a `command` item the plan checks, in addition to everything in foundation section 7:

- the tool's binary is found and passes the checks above;
- the tool's `locate` answer, run again now, still contains the folder the item was found under;
- the value taken from the item matches the entry's pattern.

A `command` item that is partial is not refused for that alone: partial there means its size
could not be read in full (a missing Ollama blob, a runtime the tool gave no size for), while the
tool removes it by its own index. Its size is shown as found. A `never-auto` item may use
`command` as well as `trash`; it still needs its own confirmation.

The running-owner rule applies with one change: for a `command` item the owner is the tool's
helper process when it must run for the command to work (the Ollama server). Then a running
owner is expected, not a block, and an owner that is not running refuses the item with "start
<app> to remove it". The entry says which it is (`needs_running: true`).

### 3.4 Execute

Immediately before the command: the identity check of the item's path as for any item, the
`locate` check again, the binary check again. Then the command runs once.

- Exit status 0 and the item's path is gone: `deleted`, with the item's scanned size as the space
  freed (for a runtime, the size the tool reported).
- Exit status 0 but the path is still there: `failed`, reason `command-no-effect`.
- A timeout: `failed`, reason `command-timeout`. Any other exit or a signal: `failed`, reason
  `command-failed`, with the end of
  stderr in the log.
- A command that ran and failed is never followed by a delete or a move to the Trash.

A dry run runs the `locate` check and the binary check and reports what would run. It never runs a
`remove` command.

### 3.5 Paths outside the home

A `command` item may have a path outside the home folder (simulator runtimes live in
`/Library/Developer/CoreSimulator`). That is allowed only for `command` items, only for paths the
tool's own list reports, and the engine itself never opens such a path for writing, never deletes
or moves anything there. It only stats it for size and identity. Every `delete` and `trash` item
stays inside the home, as before.

If a tool's command asks for an administrator password, the command is not run by the engine: the
tool's entry is marked `needs_admin` and its items are listed with the way to remove them by hand
(part 5 brings the helper that can do it).

### 3.6 Tests

No test runs a real tool. The test build replaces the binary candidate list with fake tools in
the fake home (small scripts that print recorded output and log their arguments). The tests cover:
binary checks (symlink, group-writable, wrong owner, missing), environment, argument pattern,
locate mismatch, timeout, failure without fallback, no effect, dry run never running `remove`, and
the outside-home rule.

## 4. Developer module

Groups and entries. "CMM" marks a decision taken from CleanMyMac (foundation section 17).

| Group | Entry | Path | Risk | Remove | Preselected |
|---|---|---|---|---|---|
| Xcode | Derived data per project | `~/Library/Developer/Xcode/DerivedData/*` except the module cache | safe | delete | yes (CMM) |
| Xcode | Module cache | `~/Library/Developer/Xcode/DerivedData/ModuleCache.noindex` | review | trash | no (CMM) |
| Xcode | Archives | `~/Library/Developer/Xcode/Archives/*` | review | trash | no (CMM) |
| Xcode | Device support | `~/Library/Developer/Xcode/{iOS,watchOS,tvOS,visionOS} DeviceSupport/*` | safe | delete | all but the newest per platform |
| Xcode | Documentation cache | `~/Library/Developer/Xcode/DocumentationCache` | review | trash | no (CMM, X version) |
| Xcode | Device logs | `~/Library/Developer/Xcode/iOS Device Logs`, `DeviceLogs` | safe | delete | yes (CMM) |
| Xcode | Previews | `~/Library/Developer/Xcode/UserData/Previews/*` | safe | delete | yes |
| Simulators | Unavailable simulators | from `xcrun simctl list -j devices`, `isAvailable: false` | safe | command `simctl delete <udid>` | yes (CMM) |
| Simulators | Simulators | the same list, available ones | review | command `simctl delete <udid>` | no |
| Simulators | Simulator runtimes | from `xcrun simctl runtime list -j` | review | command `simctl runtime delete <id>` | no |
| Simulators | Simulator caches | `~/Library/Developer/CoreSimulator/Caches/*` | safe | delete | yes |
| Package caches | Go module cache | `go env GOMODCACHE` | safe | command `go clean -modcache` | yes |
| Package caches | npm cache | `~/.npm/_cacache` | safe | delete | yes |
| Package caches | Cargo registry | `~/.cargo/registry/cache`, `~/.cargo/registry/src` | safe | delete | yes |
| Package caches | Gradle caches | `~/.gradle/caches` | safe | delete | no (CMM: Gradle excluded) |
| Package caches | Maven repository | `~/.m2/repository` | review | trash | no |
| Package caches | Bun cache | `~/.bun/install/cache` | safe | delete | yes |
| Package caches | uv cache | `~/.cache/uv` | safe | delete | yes |
| Package caches | pnpm store | `~/Library/pnpm/store` | review | trash | no |
| Package caches | CocoaPods specs | `~/.cocoapods/repos` | review | trash | no |
| Editor caches | VS Code caches | `~/Library/Application Support/Code/{Cache,CachedData,CachedExtensionVSIXs,Code Cache}` | safe | delete | yes; owner VS Code |
| Editor caches | Playwright browsers | `~/Library/Caches/ms-playwright/*` | review | trash | no |
| Project build folders | per project | see 4.1 | safe | delete | only when not used for 7 days (CMM CLI) |

Caches under `~/Library/Caches` (Homebrew, pip, go-build, Yarn, JetBrains, CocoaPods) stay in
Cleanup's user caches, where part 1 already offers them. They are not moved, so a plan never sees
one path under two modules.

### 4.1 Project build folders

- The person names the folders to search (`preen roots add ~/Sites`, or the Developer start screen
  in the app). There is no default: nothing is searched until a folder is named. Roots are kept
  with the ignore lists.
- The search goes at most 8 levels down, never follows links, never crosses volumes, and does not
  enter hidden folders other than the ones it looks for, nor a build folder it found.
- A folder is a build folder only with its marker next to it:

  | Folder | Marker next to it |
  |---|---|
  | `node_modules` | `package.json` |
  | `target` | `Cargo.toml` |
  | `.venv`, `venv` | `pyvenv.cfg` inside the folder |
  | `.build` | `Package.swift` |
  | `build`, `.gradle` | `build.gradle` or `build.gradle.kts` |
  | `.next`, `.nuxt`, `.turbo`, `.parcel-cache` | `package.json` |
  | `DerivedData` | an `.xcodeproj` or `.xcworkspace` next to it |

- Last used is the newest modification time among the marker, the project's lockfile, and the
  folder itself. A build folder used in the last 7 days is listed but not preselected.
- Each item's title names the project (the parent folder's name).

### 4.2 Device support

Of the folders under each `* DeviceSupport`, the one with the highest version is kept unselected,
the rest are preselected. Our own rule: CleanMyMac selects them all in version 5 and none in X.

## 5. Virtual Machines module

Every VM disk is `never-auto`: listed with size on disk and nominal size, never preselected,
removed only after a yes for that one VM, then moved to the Trash. Each has its app as owner, so a
running app blocks it.

| Group | Entry | Path | Owner |
|---|---|---|---|
| Docker | Docker Desktop disk (all images, containers and volumes) | `~/Library/Containers/com.docker.docker/Data/vms/0/data/Docker.raw` | Docker Desktop |
| Docker | OrbStack data | `~/Library/Group Containers/HUC928SN6S.dev.orbstack/data` | OrbStack |
| Linux VMs | Colima and Lima instances | `~/.lima/*` with `lima.yaml` inside, and `~/.colima/*` | `limactl`, `colima` processes |
| Linux VMs | Podman machines | `~/.local/share/containers/podman/machine/*` | `podman` machine process |
| Mac and other VMs | UTM | `~/Library/Containers/com.utmapp.UTM/Data/Documents/*.utm` | UTM |
| Mac and other VMs | Parallels | `~/Parallels/*.pvm`, `~/Parallels/*.macvm` | Parallels Desktop |
| Mac and other VMs | VMware Fusion | `~/Virtual Machines.localized/*.vmwarevm` | VMware Fusion |
| Mac and other VMs | VirtualBox | `~/VirtualBox VMs/*` with a `.vbox` inside | VirtualBox |
| Mac and other VMs | Tart | `~/.tart/vms/*` | `tart` process |
| Android | Emulator images | `~/.android/avd/*.avd` | the emulator process |

A VM is trashed as one bundle. Deleting a VM through its app's own command is not offered in this
part: the bundles are self-contained, and the Trash keeps them restorable. VM disks found inside
other apps' folders are reported by the Files module (part 7), not here.

## 6. AI Models module

Every model is `never-auto`.

| Group | Entry | How it is found | Remove |
|---|---|---|---|
| Ollama | one item per model | `ollama list`, each with its manifest under `~/.ollama/models/manifests` | command `ollama rm <name>`, needs the Ollama server running |
| LM Studio | one item per publisher folder | `~/.lmstudio/models/*`, `~/.cache/lm-studio/models/*` | trash; owner LM Studio |
| Hugging Face | one item per repository | `~/.cache/huggingface/hub/models--*`, `datasets--*` | trash |
| Other apps | GPT4All, Jan, Draw Things, DiffusionBee models, Whisper models | their model folders, one item per file or folder | trash; owner the app |

- Ollama's size per model counts only the blobs no other listed model uses. Shared blobs are
  reported once, in a note, so the total is not counted twice. To know which blobs a model uses
  the scanner reads the model's manifest, the small JSON index Ollama keeps under
  `~/.ollama/models/manifests` (at most 1 MiB, opened without following links). It reads no
  other file contents.
- A model stored twice is flagged with a note when two items in this module have a file with the
  same content-hash name (Ollama blobs, Hugging Face blobs), or the same file name and the same
  size above 100 MB (GGUF files in LM Studio, GPT4All, Jan).
- CleanMyMac's "AI junk files" (caches and logs of AI apps) are already offered by Cleanup's user
  caches and logs. The tools' own dot-folders hold settings and history, which are data and are
  never offered.

Two paths are narrower than first drawn, because the protected-path rules refuse a pattern with
a wildcard in more than one place that could also match a Photos library: LM Studio is offered per
publisher folder rather than per model, and the Docker disk uses the folder number `0` seen on the
reference Mac. A safety rule wins over reach; the scanner may list the models inside a publisher
folder for display in a later step.

## 7. Reach compared with CleanMyMac

Covered: Xcode junk (derived data, module caches, device support, device logs, archives,
simulators), the developer tools of its 2026 command line (Homebrew, npm, Yarn, pnpm, pip, Cargo,
Go, CocoaPods, VS Code, JetBrains, Maven, Gradle, uv, Bun), project build folders older than 7
days, local models of Ollama and LM Studio. Wider here: simulator runtimes, Hugging Face, other
model apps, VM disks by name rather than only as large files.

Not covered in this part: Docker image and build cache pruning through `docker` (needs the daemon
running and a list format we can check; the Docker disk is offered instead), Poetry, Deno and mise
caches (to add as entries once their paths are verified on a Mac that has them).

## 8. Protocol and app

- Three more modules in `hello`. Their groups as in sections 4 to 6.
- `item` gains `remove` (`delete`, `trash`, `command`) and, for `command` items, `command`: the
  argument list that will run, so the window can show it.
- New requests `roots` (`list`, `add`, `remove`), like `ignore`.
- The app shows the three modules in the sidebar. The Developer start screen lists the search
  folders with Add and Remove.

## 9. Safety summary

Nothing in foundation section 7 changes. Added:

- An owner command runs only a vetted binary at an absolute path, with a fixed environment, an
  argument list and no shell, after a fresh `locate` check, once, with a timeout.
- A failed command is never followed by another way of removing.
- Paths outside the home are only ever touched by the owner's command, never by the engine.
- A dry run never runs a removing command.
