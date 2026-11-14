# Part 3 plan: Developer, Virtual Machines, AI Models

Date: 2026-11-14
Design: [../design/2026-11-14-part3-developer-vms-models.md](../design/2026-11-14-part3-developer-vms-models.md),
and foundation sections 5 to 9 and 17
Status: built (2026-11-14), steps 1 to 8 committed

Real-machine check (reference Mac, ad hoc build, read-only scans and dry runs only): the command
line scans all three modules (simulator runtimes 30.1 GB by the tool's own size, Go module cache
2.2 GB through its command, Docker disk 8.0 GB, Ollama models 7.6 GB and 274 MB matching `ollama
list`); a Developer dry run passes every plan and executor check, including the real `go env`
locate, and would free 32.8 GB; never-auto items are refused without their own yes. In the window,
Developer was scanned, reviewed and dry-run end to end. Two bugs were found this way and fixed:
Colima's settings folders were offered as machines, and the sidebar rows took clicks only on
their titles. No owner command has run for real yet; that needs the owner's yes, and the open
points of step 8 below stay open until then.

## Outcome

Three more modules in the engine, the command line and the window. `preen scan --module developer`
(and `virtual-machines`, `ai-models`) lists what the design names, with sizes, and `preen clean`
removes what is selected, through the owner's command where the design says so.

Done means:

- Each module's catalogue entries load and pass the load checks, including the new ones for tools
  and `command` entries.
- Owner commands run only as design section 3 allows, and every rule there has a test.
- A dry run of each module on the reference Mac lists the finds of the part 3 research with sizes
  that match `du`, runs no removing command, and is compared in the report.
- The window shows the three modules, the Developer search folders, and the command an item will
  run.
- Nothing is removed from the reference Mac by this part's work without the owner's yes.

## Ground rules

- All of part 1's rules. Tests use the fake home; no test runs a real tool. Fake tools are scripts
  under the fake root that print recorded output and log their arguments.
- One step, one commit, tests included, pushed. Every step that can remove anything gets an
  independent review before its commit.

## Steps

### 1. Catalogue: modules, tools and entries

- `modules.yaml`: `developer`, `virtual-machines`, `ai-models` with their groups.
- Entry field `remove: command` with `tool`, `args` (fixed strings and one `{value}`), `value_from`
  (which listed field gives the value) and `value_pattern`; `needs_running`; `keep_newest` for
  device support.
- `tools.yaml`: the tools of design section 3.1 (go, xcrun simctl, ollama).
- Load checks: `command` entries name a known tool and have a pattern; tool binaries are absolute;
  `delete` still only for `safe`; only `command` entries may list paths outside the home; every
  new path passes the protected-path rules.
- Entries for every row of design sections 4 to 6. Recorded outputs of `simctl` and `ollama` from
  the research go into testdata.

### 2. Owner commands (`core/owner`)

- Binary vetting, environment, argument building with the pattern check, run with timeout and
  capped capture, `locate` with `line` and `json` parsing, `list` parsing.
- The candidate list and the process start are seams; the test build points them at fake tools.
- Tests for every rule in design section 3.6.
- Independent review.

### 3. Scanner: listed items and new detectors

- Items from a tool's `list` (simulator devices and runtimes, Ollama models), with paths the
  scanner can stat. Paths outside the home only for `command` entries, stat only.
- Notes `tool-missing`, `tool-failed`, `shared-blobs`, `stored-twice`.
- Device support: keep the newest per platform unselected.
- Ollama: per-model size from blobs no other model uses.
- Marker checks for VM bundles (`lima.yaml`, `.vbox`).

### 4. Plan and executor: the `command` action

- Plan checks of design section 3.3. Executor steps of section 3.4, the outcome states and
  reasons, no fallback, dry run.
- Operations log entries carry the resolved binary, the argument list and the end of stderr.
- Independent review.

### 5. Project build folders

- Roots kept with the ignore lists; `preen roots list|add|remove`; serve request `roots`.
- The finder of design section 4.1: limits, markers, the 7-day rule, titles.
- Independent review (it walks the person's own folders).

### 6. Protocol and command line

- `item` gains `remove` and `command`. `preen scan` prints the command for `command` items.
- `preen clean` asks for the never-auto confirmation per VM and per model, as for iOS backups.
- Recorded streams and goldens.

### 7. App

- The three modules in the sidebar, each with the screens of part 2.
- Developer start screen: the search folders with Add and Remove (through `roots`), and a note
  when none is set.
- Review rows of `command` items show the command; VM and model rows show size on disk and
  nominal size.
- Pictures of the new screens.

### 8. Real-machine check

- Dry runs of the three modules on the reference Mac. Compare with the research sizes. Check that
  `simctl runtime delete` does not ask for an administrator password, by reading its documentation
  and its help output only; if it would, mark the entry `needs_admin`.
- Open the app, look at each module, screenshots.
- A real removal through an owner command waits for the owner's yes. Open points only a real run
  answers: whether `simctl runtime delete` frees the space at once or only unmounts the runtime
  (then a runtime may be reported deleted before its space comes back), whether `go clean
  -modcache` removes the folder itself, and whether the Ollama server keeps its models somewhere
  other than `~/.ollama/models` (`OLLAMA_MODELS`), which no locate command can tell.

## Order

```
1 -> 2 -> 3 -> 4 -> 6 -> 7 -> 8
          \-> 5 ----/
```

Step 5 needs step 1 and can run beside steps 3 and 4 when the files do not overlap.

## Not in this part

- Docker image and build cache pruning through `docker`.
- VM disks inside other apps' folders (part 7).
- Anything needing an administrator password (part 5).
