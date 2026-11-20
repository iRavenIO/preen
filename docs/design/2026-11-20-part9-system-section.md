# Part 9: the System section (version 0.3.0)

Owner's request, 2026-11-20: Startup moves into a section named System. The section checks everything that
macOS's Settings can give to an app (privacy permissions, startup, and the rest), lists it by app, and lets
the person take one thing away with one click, or all of it. The clean also removes what is still defined in
the system for an app that is gone.

This paper builds on part 8 (`2026-11-17-part8-permissions-startup-uninstall-all.md`, sections 4 and 5) and
on the fixes of 0.2.1 (`2026-11-20-fixes-0.2.1.md`). It is a draft until hand test H-F1 of the fixes has run:
that test says whether macOS 27 lets Preen read the privacy databases. Section 5 states both outcomes.

## 1. What exists today

- The engine reads privacy permissions (when macOS allows), Location Services, notifications, system
  extensions, VPN settings and profiles (`core/perms`), and knows for each row how it can be removed:
  `reset`, `pane` (only in System Settings), `needs-admin`, or `none` with a reason.
- `perms.ResetApp` resets chosen services of one app with `tccutil`, the one tool macOS gives for it. Today
  only an uninstall uses it.
- The leftovers group (part 8, 4.6) lists permissions of apps that are gone. Its reset request
  (`permissions_reset_leftovers`, part 8, 4.7) is designed and not built.
- The window shows permissions only as a tab inside Apps. Startup is its own screen under Speed.

## 2. The sidebar

```
Overview
Space            Junk Files, Apps
Speed            Memory
System           Permissions, Startup
For Developers   Code and Builds, Virtual Machines, AI Models
```

Startup keeps its screen as it is and moves. Permissions is a new screen. The tab inside Apps goes away; an
app's row in Apps gets a link "Permissions" that opens the app in the new screen.

## 3. The Permissions screen

What a similar product does: it lists permissions by kind (Camera, then the apps that hold it), and the
person selects an app and presses Revoke. Preen offers the same view and, as the owner asked, opens on the
view by app.

- **By app (the default).** One row per app, with its icon, name and a short summary ("Camera, Microphone,
  2 startup items"). Opening a row shows everything that app was given, in groups:
  1. Privacy: each permission it holds or was denied, with the state.
  2. Location Services, notifications.
  3. Startup: its login items, background agents and daemons, each with the same state and switch as on the
     Startup screen (the same rows, joined by the app's id).
  4. System extensions, VPN settings, profiles.
- **By permission.** The same data, grouped by kind, for the question "who can use my camera".
- **Apps that are gone.** A group at the end: every entry whose app is no longer on this Mac (section 6).
- **Command line tools** and entries **not tied to an app** keep their groups from part 8.
- Search by app name or id; a filter "Only apps that hold something".

Each entry has one control on the right, by its kind:

| Kind of entry | Control | What it does |
|---|---|---|
| Privacy permission with a supported reset | Take Away | `tccutil reset <service> <id>`, at once, no confirmation |
| Startup item | the switch of the Startup screen | as on Startup, with its confirmation where Startup has one |
| Entry macOS lets only the person change | Open in System Settings | opens the right pane |
| Entry with no supported way | none, with the reason in a quiet line | nothing |

Each app has **Take Away All**: every entry of that app that has a supported way, after one confirmation
that names the app and counts the entries by kind. Entries of security tools, password managers and VPNs
(the existing protected list) are never part of "all"; they are taken away one by one.

Words. "Take away" is a reset: macOS forgets the answer, and the app asks again when it next needs it. The
line after a click says so: "Camera taken away from Zoom. It will ask again when it needs it." Preen never
gives a permission; macOS lets only the person do that.

Calm rule. Taking a permission away costs no data, so nothing here has a warning look. A click that macOS
refused is a quiet line with the reason.

## 4. The engine

- Request `permissions_reset`: `snapshot`, `app` (the row's key from that snapshot), `services` (keys from
  the snapshot; empty means all that can be reset), `dry_run`. It runs `perms.ResetApp`. One snapshot, one
  use per row, as for Startup. Events: `permission_done` per service (`state`: done, unverified, refused,
  failed; `reason`), then `permissions_reset_done` with counts. Capability `permissions-reset`.
- Request `permissions_reset_leftovers` as designed in part 8, 4.7 (ids from the snapshot's leftover rows).
  Capability `permissions-leftovers-reset`.
- The `permissions` event gains per app the row ids of its startup items (`startup_rows`), so the window can
  join the two lists without matching names itself.
- Records: the existing `permission` kind, action `reset`, with `source: system` for a click on this screen.
- Never: a reset of a service for all apps, `pkgutil --forget`, a write to a privacy database or to any
  private file of macOS, a grant. Preen's own id and Apple's ids are never reset.
- The command line: `preen permissions reset APP [--service NAME]...` and
  `preen permissions reset-leftovers`, each a dry run without `--apply`.

## 5. If macOS 27 does not let Preen read the privacy databases

Then Preen cannot say which app holds what. The screen stays honest and still useful:

- The app's Privacy group says "macOS keeps this list to itself on this version." It offers **Reset All
  Privacy Permissions** for that app (`tccutil reset All <id>`) and a menu of the kinds for a reset of one
  kind. The line after a click is "macOS took the reset; Preen could not check it."
- The view by permission shows only the kinds whose lists Preen can read (Location Services, notifications,
  extensions, startup).
- The leftovers group is built from what can be read: Location Services, notifications, system extensions,
  startup items, and the ids of apps that Preen itself uninstalled (from its records).

## 6. What is left of apps that are gone

One group, in the Permissions screen and in the Overview:

| Entry of a gone app | Removed by |
|---|---|
| Privacy permissions | `tccutil reset All <id>` (the request of part 8, 4.7) |
| Launch agents and daemons whose program is gone | the Startup remove (exists; root's through the helper) |
| Files under `/Library` and the home | the Apps leftovers (exist) |
| Location Services, notifications | to be settled by research step R1 below |
| System extensions | none: macOS removes one only through its app; the row opens System Settings |
| Login items of a gone app | none: no supported way to remove one item; the row opens Login Items Settings |

The Overview's plan gets the group "Left by apps that are gone", ticked like the other safe groups, with a
count. Its confirmation names the apps and counts the entries by kind. Only entries with a supported removal
are in the plan; the others are listed below it with their reason, never hidden.

**R1 (research before the build).** For Location Services and notifications of a gone app: find whether a
supported command removes one app's entry (`tccutil reset Location <id>` is the candidate) and test it in the
tagged suite against a fake runner and, with the owner's yes, once by hand with the id of an app that is
gone. Without a supported way the entry stays listed with its reason.

**Open point for the owner.** With the helper, root could remove a gone app's entry from the files where
macOS keeps Location Services and login items. That is a write to a private file of macOS, which Preen's
rules forbid today. It stays forbidden unless the owner decides otherwise.

## 7. Steps

1. R1, and the outcome of H-F1 folded into this paper.
2. Engine: `permissions_reset`, `permissions_reset_leftovers`, `startup_rows` in the event, the command line.
   Careful review (it changes the Mac's settings).
3. Engine: the leftovers group in the Overview's plan and run. Careful review.
4. Window: the System section, the Permissions screen (both views, both modes of section 5), the link from
   Apps, the Overview group. Pictures at 900 by 600 and the default size.
5. All suites, one test build, the hand tests below.

## 8. Hand tests (the owner; each change needs his yes)

- H-S1: open Permissions; the apps and their entries match System Settings for three apps he picks.
- H-S2: take Camera away from one app; open the app; macOS asks again.
- H-S3: Take Away All for one app he no longer uses.
- H-S4: the group "Apps that are gone": remove what is offered; System Settings no longer lists them.
- H-S5: an Overview clean with the new group ticked.
