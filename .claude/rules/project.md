# Preen

A Mac cleaner with the structure of CleanMyMac. Repo `~/Sites/Gitlab/koushamad/Preen`, GitLab `koushamad/preen`,
command `preen`. Goal: compete with CleanMyMac in nearly all features. First: freeing memory, uninstalling an
app, and resetting an app (remove its data, keep the app).

## Product rules
- Cleanup follows the CleanMyMac flow: scan, list with sizes, select, clean, report. Finding clearly less than
  CleanMyMac is a gap to close.
- Wider reach never means a weaker check: protected paths, no-follow removal, identity re-check, partial
  removal refused, plans expire and run once, dry run by default on the command line. A failed move to Trash never becomes a delete.
- The Trash is the default. Delete permanently is the person's choice for one run (the choice next to Dry run,
  `--delete-permanently` with `--apply`): never remembered, never a fallback, never as root. Its yes names the
  apps, gives count and size, and says it cannot be undone and the Trash keeps no copy; on the command line the
  count is typed at a terminal and no flag stands for it. Only the kinds the permanent-delete design allows are
  deleted; every other item of that run still goes to the Trash. Trash only: `never-auto` items, items that hold
  documents, shared and name-matched app parts, bundles that need the Finder or an administrator, system files,
  startup plists, the Files module, Xcode archives, Mail downloads.
- Never hide a finding. Every `~/Library/Caches` folder is selectable. A running owner shows "quit <app> to
  clean" and is refused in the plan. For an uninstall the window offers to quit the app itself, then removes it.
- The Trash is part of a clean: it is ticked like the other safe groups, and the confirmation says it will be
  emptied, with count and size (owner's decision, 2026-11-15).
- In the window a clean is real: the button cleans after its confirmation. The Dry run switch shows only in
  developer mode, a setting that is off by default. The command line stays a dry run without `--apply`.
- The window opens on the Overview, the full scan of the Mac. It scans every group, Startup included, and ends
  in one plan with one button: the selected storage items and the broken startup items the person can remove,
  all named in one confirmation. The Startup screen has the same button for its broken items.
- An uninstall also removes what the app left in the system's settings where macOS offers a supported way: its
  privacy permissions, its login and background items. The window shows which permissions each app holds.
- The app may ask for what it needs, including an administrator password and a root helper. Do not cut a
  feature because it needs root.
- Preen has full root reach (owner's decision, 2026-11-15): once an administrator approved the helper, Preen can
  scan and clean everything on the Mac that macOS lets root touch, without a password each time: system caches
  and logs, root-owned apps and leftovers, launch daemons, other system places. The helper is a root copy of the
  engine with the same checks, plans, confirmations and records, never a channel that runs a command or a path
  a client hands it. The window itself does not run as root. Later parts build on this helper: watching files as
  they change and holding back harmful ones, as security tools do.
- The firewall is part of Protection and is on by default (owner's decision, 2026-12-05): a helper that finds
  no rule file turns it on with the security lists (malware, phishing, cryptomining) and the built-in
  geography lists (North Korea, Iran). Every other list is off until the person turns it on. A person who turned it off keeps it off. Every blocked
  request is shown on the world map in red, with its domain when known, else its address.
- The window stays calm (owner's decision, 2026-11-18). A warning look (yellow, a triangle, a boxed banner) is
  only for something that costs the person data or that failed and changed the Mac. Everything else is a quiet
  line in plain words. A confirmation keeps every fact it must state; only its look is calm.
- The window never gets smaller than the size at which every screen works. A page whose content does not fit
  scrolls up and down, never sideways, and no scroll bar is shown; a soft fade at the edge says there is more.
- On a design question, find what CleanMyMac does and do the same. Copy behaviour only, never name, logo,
  icons, wording or code. Record the decision in the design document (section 17). A Preen safety rule wins.

## Needs Kousha's explicit yes
Keep working on other steps while you wait for the answer:
- any real removal on the real home (`preen clean --apply`, `--apply --delete-permanently`, emptying the real
  Trash, the Trash bridge hand test);
- `sudo`;
- moving the repo folder.

Dry runs are always allowed. No test touches the real home.

Do not stop and wait for a test that needs Kousha at the keyboard. Write the test down with its exact command,
mark the feature "built, not run", and go on with the next step. Kousha runs the open tests when he is back.

## Working model
- Standing go-ahead: go step after step through parts 2 to 7 without stopping, except at the stops above.
- Order: design document, then catalogue, code and tests as one step with one commit on `main`, pushed. Commit
  and push a step before the next one on the same files.
- The lead manages. Opus subagents at medium effort build. One other subagent reviews quickly, once; it is
  Opus for anything that removes or changes things on the Mac or talks to the engine.
- The brief carries the detail, so that the builder does not have to decide: the exact files, types and
  function names, the rule for each case, the words of each message, and the tests to write by name. A step
  that needs a second round means the brief was too loose: fix the brief, not only the code.
- Fix the important findings (data loss, a wrong removal, a broken rule, a wrong line shown to the person)
  before the commit. Write every other finding to `docs/plans/todo.md` and go on to the next step.
- Spend as few tokens as give an acceptable result: short briefs to read, short replies, no second review.
- Waiting costs no tokens: a builder runs its builds and tests in the foreground and replies once, when it is
  done. The lead writes nothing to Kousha while it waits for a builder or a gate.
- Phase 8 (Updates) is not built until the update server exists (owner's decision, 2026-12-05).
- One owner per file. Work on the same package runs one after another.
- A brief names the step, the design lines, the files it may and may not touch, the commands that prove it is
  done, and what it must not do (real home, removal, sudo, commit, push).
- A reply must list: files changed, commands run with their output tail, what was not run, doubts, and changes
  outside the brief. Send back a reply without these.
- Never trust the report. Read the diff in full for paths, plan, executor, fsx, trash, serve and the engine
  client.
- Gates (owner's decision, 2026-12-04). Each step gets the light gate: `gofmt`, `go vet` with and without
  the tag, and the tests with `-race`, with and without the tag, of the Go packages the step changed and of
  every package that imports them; `swift build`, the source check and `swift test` only when the step
  changed `app/`. Two or three small steps on separate files may share one gate and are still committed one
  by one. The full gate (every Go package plain, tagged and with `-race`, `swift build` and `swift test`)
  runs once at the end of each phase, and before a tag.
- Start a new session at the start of each phase, from a handover file in `docs/research/`.
- Send wrong work back once, with the findings. If it is still wrong, fix it yourself.
- Keep a ledger in the scratchpad: one line per subagent. Leave no test runs or builds running.
- Report after each step: what was built, by which model, what was run and the result, what was not tested,
  what was sent back. After each part, add screenshots.
- Reports to Kousha are in Persian (owner's decision, 2026-12-04). Give one report when each phase ends.
  Code, comments, commits and documents stay in English.
- When context runs low, write a handover file in the scratchpad and give its full path.
