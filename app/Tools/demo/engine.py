#!/usr/bin/python3 -IB
"""A stand-in for the engine of Preen that answers with made-up data.

The app starts it as `preen serve` and speaks JSON lines with it. It reads no file of the Mac
except `state` beside it and its own `world.json`, writes only below its HOME (`demo.log` and the drawn pictures
of Similar photos), starts no process and opens no network connection. Every name, path and number here is invented.
"""
import datetime
import json
import os
import struct
import sys
import threading
import zlib

HOME = "/Users/someone"
NOW = datetime.datetime.utcnow().replace(microsecond=0)
KB, MB, GB = 1000, 1000**2, 1000**3
STATES = ("full", "empty", "slow", "failed", "long", "no-account")

# The kinds that come with the app, and those only a sign-in brings.
BUILT_IN = ["malware", "agent-rules", "blocklist-malware", "blocklist-cryptomining", "blocklist-phishing", "geocity",
            "geoip", "geomap", "geoshapes"]
FROM_SERVER = ["blocklist-" + n for n in ("adult", "fakenews", "gambling", "social", "trackers")]
WAITING = "Waiting for data. Sign in to get it."

# The apps that were not opened for long, used by the Apps page and the Overview alike.
UNUSED = (4, 9, 14)
# The app an administrator must remove, and the app that is open.
ADMIN_APP, OPEN_APP = 11, 12

# Left out on purpose: root-helper, startup-root, uninstall-root, protect-root and protect-root-file.
# Without them the app does not go to a root helper through the engine.
CAPABILITIES = [
    "memory", "startup", "delete-permanently", "vitals", "protect", "protect-file", "protect-check", "agents", "agents-access",
    "agentlog", "wifi-networks", "maintenance", "extensions-list", "updates-check", "update-install", "self-update", "overview",
    "overview-only", "similar-photos", "quit-to-uninstall", "permissions", "permissions-leftovers", "firewall",
    "firewall-lists", "network", "network-history", "geo-places",
]

# The groups that the catalogue deletes at once (`remove: delete`). The rest goes to the Trash.
DELETED = {"trash", "user-caches", "user-logs", "browser-caches", "package-caches", "xcode"}

MODULES = [
    ("cleanup", "Cleanup", "Caches, logs and other files that come back on their own.",
     [("user-caches", "User caches"), ("user-logs", "User logs"), ("browser-caches", "Browser caches"),
      ("trash", "Trash"), ("installers", "Old installers and disk images")]),
    ("developer", "Developer", "Build output, package downloads and editor caches.",
     [("xcode", "Xcode"), ("package-caches", "Package caches")]),
    ("virtual-machines", "Virtual Machines", "Disks of virtual machines and containers.", [("linux-vms", "Linux VMs")]),
    ("ai-models", "AI Models", "Models downloaded to this Mac.", [("ollama", "Ollama")]),
    ("applications", "Applications", "Installed apps and what removed apps left behind.",
     [("installed-apps", "Installed apps"), ("leftovers", "Leftovers of removed apps")]),
    ("files", "Large Files", "Large and old files, duplicates and folder sizes.",
     [("large-old", "Large and old files"), ("downloads", "Downloads"), ("duplicates", "Duplicates"),
      ("similar-photos", "Similar photos"), ("folder-sizes", "Folder sizes")]),
]

APPS = [
    "Lumen Draft", "Tidepool Notes", "Marrow Studio", "Quillfern", "Northwind Ledger", "Copperline Mail",
    "Orbit Sketch", "Paper Harbor", "Saltbox Player", "Greyfinch", "Mosaic Cut", "Fieldstone CAD", "Juniper Chat",
    "Kettle Timer", "Halcyon Photos", "Bramble VPN", "Cinder Terminal", "Vellum Reader", "Pinwheel", "Driftwood Sync",
]

# group, module, risk, preselected, [(folder under the home, size)]
JUNK = [
    ("user-caches", "cleanup", "safe", True,
     [("Library/Caches/example.lumen.draft", 2300 * MB), ("Library/Caches/example.tidepool", 640 * MB),
      ("Library/Caches/example.greyfinch", 180 * MB)]),
    ("user-logs", "cleanup", "safe", True,
     [("Library/Logs/Marrow Studio", 92 * MB), ("Library/Logs/Driftwood Sync", 31 * MB)]),
    ("browser-caches", "cleanup", "safe", True, [("Library/Caches/example.harbor.browser", 1480 * MB)]),
    ("trash", "cleanup", "safe", True, [(".Trash/old render.mov", 3900 * MB)]),
    ("installers", "cleanup", "review", False,
     [("Downloads/Fieldstone-4.2.dmg", 1200 * MB), ("Downloads/Orbit Sketch 3.pkg", 410 * MB)]),
    ("xcode", "developer", "safe", True, [("Library/Developer/Xcode/DerivedData/Kettle-abc", 6300 * MB)]),
    ("package-caches", "developer", "safe", True, [(".cache/pkg/registry", 2100 * MB)]),
    ("ollama", "ai-models", "review", False, [(".ollama/models/example-7b", 4700 * MB)]),
    ("linux-vms", "virtual-machines", "review", False, [("VMs/build-box.img", 21 * GB)]),
    ("ollama", "ai-models", "safe", True, [(".ollama/tmp/downloads", 600 * MB)]),
    ("linux-vms", "virtual-machines", "safe", True, [("Library/Caches/example.vmtool/images", 900 * MB)]),
]


def iso(days=0, minutes=0):
    return (NOW - datetime.timedelta(days=days, minutes=minutes)).strftime("%Y-%m-%dT%H:%M:%SZ")


def slug(name):
    return name.lower().replace(" ", "-")


def bundle(name):
    return "example." + slug(name)


def app_path(name):
    return "/Applications/%s.app" % name


def count(rows, key="size_on_disk"):
    return {"items": len(rows), "size": sum(r[key] for r in rows)}


def free_body():
    return {"raw": 182 * GB, "with_purgeable": 214 * GB}


# ---------------------------------------------------------------- storage items

def item(ident, path, group, module, size, risk="safe", preselected=True, **more):
    body = {
        "id": ident, "path": path, "rule": module + "." + group, "module": module, "group": group,
        "title": path.rsplit("/", 1)[-1], "risk": risk, "remove": "trash", "preselected": preselected,
        "size_on_disk": size, "nominal_size": size, "last_used": iso(40), "partial": False, "blocked": "",
        "blocked_by": "", "tool": "", "label": "", "size_from_tool": False, "tool_refuses": False,
        "app_key": "", "app_keys": [], "app": "", "app_name": "", "part": "", "match": "", "holds": "",
        "app_default": False, "via_finder": False, "note": "", "members": [],
        "can_delete_permanently": risk == "safe", "unused": False, "stops": [],
    }
    body.update(more)
    return body


def junk_items(modules):
    out = []
    for group, module, risk, pre, rows in JUNK:
        if module not in modules:
            continue
        for n, (path, size) in enumerate(rows):
            # What lies in the Trash is deleted from it, as the engine does: it cannot go to the Trash again.
            out.append(item("%s-%s-%d" % (group, risk, n), "%s/%s" % (HOME, path), group, module, size, risk, pre,
                            remove="delete" if group in DELETED else "trash"))
    return out


def app_items():
    out = []
    for n, name in enumerate(APPS):
        common = {"app_key": "app-%d" % n, "app": bundle(name), "app_name": name, "kind": "app",
                  "version": "%d.%d" % (1 + n % 6, n % 10), "identifier": bundle(name),
                  "developer": "Example Works %d" % (1 + n % 4), "app_path": app_path(name),
                  "signature": "developer-id", "signed_by": "Example Works", "unused": n in UNUSED,
                  "last_used": iso(260 + n if n in UNUSED else (0, 1, 3, 8, 15, 26, 47, 90)[n % 8], 7 * n + 5)}
        if n == OPEN_APP:
            common.update(blocked="owner-running", blocked_by=name, owner_id=bundle(name), owner_kind="app",
                          owner_quittable=True, last_used=iso(minutes=4))
        out.append(item("app-%d-bundle" % n, app_path(name), "installed-apps", "applications",
                        (90 + n * 137 % 1900) * MB, "review", False, part="bundle", match="bundle",
                        app_default=n != ADMIN_APP, needs_helper=n == ADMIN_APP, **common))
        out.append(item("app-%d-data" % n, "%s/Library/Application Support/%s" % (HOME, name), "installed-apps",
                        "applications", (4 + n * 53 % 700) * MB, "review", False, part="support", match="identifier",
                        app_default=True, **common))
    for n, name in enumerate(["Old Lantern", "Sparrow Desk"]):
        out.append(item("left-%d" % n, "%s/Library/Application Support/%s" % (HOME, name), "leftovers",
                        "applications", (220 + n * 90) * MB, "review", False, app_name=name,
                        app_key="left-%d" % n, app=bundle(name)))
    return out


def group_bodies(items, modules):
    out = []
    for module, _, _, groups in MODULES:
        if module not in modules or module == "files":
            continue
        for gid, title in groups:
            rows = [i for i in items if i["group"] == gid]
            picked = [i for i in rows if i["preselected"]]
            out.append({"id": gid, "title": title, "rules": [module + "." + gid], "items": len(rows),
                        "size": count(rows)["size"], "selected": len(picked),
                        "selected_size": count(picked)["size"], "state": "ok" if rows else "empty"})
    return out


# ---------------------------------------------------------------- startup, memory

def startup_rows(empty):
    if empty:
        return []
    out = []
    names = ["Driftwood Sync", "Juniper Chat", "Bramble VPN", "Saltbox Player", "Copperline Mail", "Greyfinch",
             "Old Lantern", "Sparrow Desk"]
    for n, name in enumerate(names):
        broken = n >= 6
        off = n in (3, 5)
        running = not broken and not off and n % 2 == 0
        out.append({
            "id": "start-%d" % n, "kind": "agent", "scope": "user", "label": bundle(name) + ".agent",
            "plist": "%s/Library/LaunchAgents/%s.agent.plist" % (HOME, bundle(name)), "state": "ok", "detail": "",
            "app": bundle(name), "app_name": name, "apps": [name], "match": "identifier",
            "gone_app": name if broken else "",
            "program": "%s/Contents/MacOS/agent" % app_path(name), "script": "", "program_hidden": False,
            "program_state": "missing" if broken else "present", "starts": ["at login"],
            "enabled": "off" if off else "on", "loaded": "no" if broken or off else "yes",
            "loaded_from": "", "running": "yes" if running else "no", "pid": 800 + n if running else 0,
            "broken": broken, "broken_why": "The program it starts is gone." if broken else "", "change": "you",
            "why_not": "",
            "locks": [], "by": "", "signature": "developer-id", "signed_by": "Example Works",
            "actions": ["enable" if off else "disable", "remove"], "no_action": "",
            "grants": [], "grants_state": "read", "grants_reason": "", "one_way": False,
        })
    return out


def startup_notes():
    return {"apple_jobs": 412, "apple_jobs_known": True, "stale_overrides": 0, "stale_overrides_known": True,
            "open_at_login": "read", "index_incomplete": [], "login_records_unread": 0, "lines": [],
            "root_reason": ""}


def memory_stats():
    return {"installed": 16 * GB, "app": 7400 * MB, "wired": 2100 * MB, "compressed": 1300 * MB,
            "cached": 3600 * MB, "free": 1600 * MB, "used": 10800 * MB, "swap_used": 512 * MB,
            "swap_total": 2 * GB, "pressure": "normal"}


def memory_rows(empty):
    if empty:
        return []
    return [{"id": app_path(name), "name": name, "bundle_id": bundle(name), "footprint": (1900 - n * 170) * MB,
             "share": round((1900 - n * 170) / 16000, 3), "quittable": True, "why_not": ""}
            for n, name in enumerate(APPS[:9])]


# ---------------------------------------------------------------- overview

STORAGE_MODULES = ["cleanup", "developer", "virtual-machines", "ai-models", "applications"]
ALL_STEPS = STORAGE_MODULES + ["memory", "startup"]


def app_size(items, n):
    return sum(i["size_on_disk"] for i in items if i["app_key"] == "app-%d" % n)


def storage_figures(items):
    zero = {"items": 0, "size": 0}
    return {"ready": count([i for i in items if i["preselected"]]),
            "look": count([i for i in items if not i["preselected"]]), "blocked": zero, "unreadable": zero,
            "unremovable": zero, "no_access_groups": 0}


def apps_figures(items, empty):
    return {"installed": 0 if empty else len(APPS),
            "unused": {"items": 0, "size": 0} if empty else
            {"items": len(UNUSED), "size": sum(app_size(items, n) for n in UNUSED)},
            "no_date": 0, "leftovers": count([i for i in items if i["group"] == "leftovers"]),
            "index_incomplete": ""}


def overview_figures(step, items, empty):
    """The figures of one step: only what that step found."""
    if step == "applications":
        return {"apps": apps_figures(items, empty)}
    if step == "memory":
        return {"memory": {"pressure": "normal", "estimate": 3 * GB, "apps": len(memory_rows(empty)), "unread": 0}}
    if step == "startup":
        rows = startup_rows(empty)
        broken = len([r for r in rows if r["broken"]])
        return {"startup": {"rows": len(rows), "on": len([r for r in rows if r["enabled"] == "on"]),
                            "broken": broken, "actionable": broken, "removable": broken}}
    return {"storage": storage_figures([i for i in items if i["module"] == step])}


FAILED_STEP = "A made-up failure: this step did not finish."


def by_group(rows):
    groups = {}
    for r in rows:
        groups.setdefault(r["group"], []).append(r)
    return list(groups.items())


def step_body(step, index, total, state, items=(), empty=False):
    titles = {"cleanup": "Junk Files", "developer": "Code and Builds", "virtual-machines": "Virtual Machines",
              "ai-models": "AI Models", "applications": "Apps", "memory": "Memory", "startup": "Startup"}
    body = {"step": step, "title": titles.get(step, step), "index": index + 1, "count": total, "state": state,
            "started": iso(minutes=1)}
    if state == "failed":
        body["ended"] = iso()
        body["error"] = {"code": "internal", "message": FAILED_STEP}
    elif state == "done":
        body["ended"] = iso()
        body["figures"] = overview_figures(step, items, empty)
    return body


def overview_body(items, empty, names, failed=()):
    def state_of(name):
        return "failed" if name in failed else "done"

    steps = [step_body(s, n, len(names), state_of(s), items, empty) for n, s in enumerate(names)]
    junk = [i for i in items if i["module"] != "applications"]
    ready = [i for i in junk if i["preselected"]]
    look = [i for i in junk if not i["preselected"]]
    rows = startup_rows(empty)
    broken = [r for r in rows if r["broken"]]
    memory = memory_rows(empty)
    zero = {"items": 0, "size": 0}
    apps = apps_figures(items, empty)
    summary = {
        "at": iso(),
        "rules": {"unused_months": 6, "unused_min_size": 100 * MB, "apps_shown": 5, "memory_min_share": 0.03,
                  "memory_heavy_share": 0.1, "memory_shown": 5, "startup_shown": 5},
        "steps": [{"id": s["step"], "state": s["state"], "error": s.get("error", {}).get("message", ""),
                   "figures": s.get("figures", {})} for s in steps],
        "storage": {
            "ready": {**count(ready), "about": False,
                      "modules": [{"module": m, **count([i for i in ready if i["module"] == m])}
                                  for m in STORAGE_MODULES]},
            "look": {**count(look), "about": False,
                     "groups": [{"group": g, "module": rows_[0]["module"], "risk": rows_[0]["risk"], "remove": rows_[0]["remove"],
                                 "to_trash": True, **count(rows_)} for g, rows_ in by_group(look)]},
            "blocked": {**zero, "by": [], "background": zero, "empty_owners": 0, "unknown_items": 0,
                        "unknown_size": 0, "other_items": 0, "other_size": 0},
            "unreadable": zero, "unremovable": zero, "no_access": [],
            "modules": [{"module": m, "state": state_of(m), "error": FAILED_STEP if m in failed else ""}
                        for m in STORAGE_MODULES],
        },
        "apps": {"state": "done", "installed": apps["installed"],
                 "unused": [] if empty else [
                     {"app_key": "app-%d" % n, "name": APPS[n], "bundle_id": bundle(APPS[n]),
                      "size": app_size(items, n), "last_opened": iso(260 + n), "via_finder": False,
                      "needs_helper": False} for n in UNUSED],
                 "unused_count": apps["unused"]["items"], "unused_size": apps["unused"]["size"], "no_date_count": 0,
                 "leftovers": apps["leftovers"], "index_incomplete": ""},
        "memory": {"state": state_of("memory"), "snapshot": "mem-1", "pressure": "normal", "installed": 16 * GB,
                   "used": 10800 * MB, "cached": 3600 * MB, "swap_used": 512 * MB, "fine": True,
                   "apps": [{"row": r["id"], "name": r["name"], "bundle_id": r["bundle_id"],
                             "footprint": r["footprint"], "share": r["share"], "heavy": r["share"] > 0.1}
                            for r in memory[:5]],
                   "over": max(len(memory) - 5, 0), "estimate": 3 * GB, "unread": 0,
                   "error": FAILED_STEP if "memory" in failed else ""},
        "startup": {"state": "done", "snapshot": "start-snap", "rows": len(rows), "on": overview_figures("startup", items, empty)["startup"]["on"],
                    "broken": [{"row": r["id"], "label": r["label"], "kind": r["kind"], "scope": r["scope"],
                                "app_name": r["app_name"], "gone_app": r["gone_app"], "program": r["program"],
                                "broken_why": r["broken_why"], "change": "you", "why_not": "",
                                "outcome": "removable", "snapshot": "start-snap", "ticked": True, "command": "",
                                "cannot_why": ""} for r in broken],
                    "broken_count": len(broken), "broken_actionable": len(broken), "removable_count": len(broken),
                    "needs_admin_count": 0, "cannot_count": 0, "error": ""},
    }
    return {"steps": steps, "summary": summary,
            "startup": {"snapshot": "start-snap", "taken": iso(), "rows": rows, "notes": startup_notes()},
            "system": zero}


# ---------------------------------------------------------------- files

# group, path under the scanned folder, size, days since it was last opened
FILES = [
    ("large-old", "Movies/Harbor timelapse.mov", 8600 * MB, 410), ("large-old", "Movies/Interview cut.mp4", 2900 * MB, 12),
    ("large-old", "Documents/Survey 2024.zip", 3100 * MB, 640), ("large-old", "Documents/Site plans.pdf", 210 * MB, 75),
    ("large-old", "Documents/Ledger archive.sqlite", 760 * MB, 230), ("large-old", "Music/Sessions/take 12.wav", 940 * MB, 190),
    ("large-old", "Music/Mixes/summer set.flac", 420 * MB, 33), ("large-old", "Pictures/Trips/panorama.tiff", 380 * MB, 520),
    ("large-old", "Desktop/screen recording.mov", 1300 * MB, 3), ("large-old", "VMs/old-installer.iso", 5400 * MB, 800),
    ("large-old", "Downloads/Atlas sample pack.zip", 2400 * MB, 150), ("large-old", "Projects/render/frames.tar", 1850 * MB, 47),
    ("large-old", "Documents/Lecture notes.pages", 64 * MB, 9), ("large-old", "Movies/drone test.mov", 690 * MB, 300),
    ("downloads", "Downloads/Guide to Fieldstone.pdf", 180 * MB, 20),
    ("downloads", "Downloads/Orbit brushes.zip", 96 * MB, 260), ("downloads", "Downloads/meeting.ics", 1 * MB, 2),
]

# the copies of each duplicate group, the first one suggested to keep; size, days
DUPLICATES = [
    (("Pictures/Trips/IMG_0412.heic", "Desktop/IMG_0412 copy.heic"), 62 * MB, 200),
    (("Documents/Budget draft.numbers", "Downloads/Budget draft.numbers"), 140 * MB, 60),
    (("Movies/Talk.mp4", "Downloads/Talk (1).mp4", "Desktop/Talk.mp4"), 880 * MB, 120),
    (("Music/demo.wav", "Music/Sessions/demo.wav"), 75 * MB, 400),
]

# group, the pictures of one scene
SCENES = [("harbor", 3), ("orchard", 3), ("rooftop", 2)]


def file_item(ident, folder, rel, size, days, group, source="", **more):
    fields = {"kind": "file", "package": False, "added": iso(days + 30), "modified": iso(days + 5), "synced": "",
              "locked": "", "recent": days < 30, "elsewhere": "", "frees": size, "source": source, "folder": False,
              "last_opened_source": "", "shares_blocks": "", "hard_links": 1, "recent_days": 30, "open_by": "",
              "open_unknown": False, "elsewhere_inside": False, "frees_unknown": False, "last_used": iso(days)}
    fields.update(more)
    return item(ident, "%s/%s" % (folder, rel), group, "files", size, "review", False, **fields)


def under(folder, rel):
    """The path of a made-up file below the scanned folder, or None when it lies outside it."""
    name = os.path.basename(folder)
    if name in ("Desktop", "Documents", "Downloads", "Movies", "Music", "Pictures"):
        return rel[len(name) + 1:] if rel.startswith(name + "/") else None
    return rel


def file_items(folder, duplicates=False):
    out = []
    for n, (group, rel, size, days) in enumerate(FILES):
        if under(folder, rel):
            out.append(file_item("file-%d" % n, folder, under(folder, rel), size, days, group,
                                 ("Harbor Browser", "Copperline Mail", "")[n % 3] if group == "downloads" else ""))
    for g, (copies, size, days) in enumerate(DUPLICATES if duplicates else []):
        kept = [rel for rel in copies if under(folder, rel)]
        for n, rel in enumerate(kept if len(kept) > 1 else []):
            out.append(file_item("dup-%d-%d" % (g, n), folder, under(folder, rel), size, days + n, "duplicates",
                                 dup_group="group-%d" % g, dup_keep=n == 0, also_in=[]))
    return out


def png(scene, variant, width=480, height=360):
    """A small drawn picture. Pictures of one scene differ only a little."""
    seed = sum(map(ord, scene))
    sky, ground, sun = ((seed * 7 % 200, seed * 3 % 200, 220), (40, seed * 5 % 180, seed % 120),
                        (250, 200 + seed % 50, 60))
    horizon, x, y = height * (2 + seed % 3) // 6, (seed * 37) % (width - 120) + 60 + variant * 4, 70 + seed % 40
    rows = bytearray()
    for row in range(height):
        base = sky if row < horizon else ground
        line = bytearray(bytes(min(255, c + variant * 3 + row // 12) for c in base) * width)
        half = 45 * 45 - (row - y) ** 2
        if half > 0:
            reach = int(half ** 0.5)
            line[(x - reach) * 3:(x + reach) * 3] = bytes(sun) * (2 * reach)
        if row > horizon:
            for k in range(seed % 5 + 2):
                left = (k * 97 + seed) % (width - 30)
                line[left * 3:(left + 24) * 3] = bytes((230, 230 - k * 30, 210)) * 24
        rows += b"\0" + line

    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data))

    head = struct.pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0)
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", head) + chunk(b"IDAT", zlib.compress(bytes(rows), 6)) + chunk(b"IEND", b"")


def picture_items(folder, home):
    """The pictures of Similar photos. The app reads them itself, so they are real files, drawn here, and only
    ever inside a home that run-demo.sh made. Without one the list is empty."""
    if not os.path.basename(home).startswith("preen-look-home."):
        return []
    album = os.path.join(os.path.realpath(home), "Pictures", "Trips")
    os.makedirs(album, exist_ok=True)
    out = []
    for scene, shots in SCENES:
        for n in range(shots):
            path = os.path.join(album, "%s-%d.png" % (scene, n + 1))
            if not os.path.exists(path):
                with open(path, "wb") as f:
                    f.write(png(scene, n))
            st = os.stat(path)
            identity = {"device": st.st_dev & 0xFFFFFFFF, "inode": st.st_ino, "size": st.st_size,
                        "ctime_ns": st.st_ctime_ns}
            entry = file_item("pic-%s-%d" % (scene, n), album, os.path.basename(path), st.st_size, 40 + n,
                              "similar-photos", file_id=identity, shot="", live=False)
            if under(folder, "Pictures/Trips/" + os.path.basename(path)):
                out.append(entry)
    return out


def size_nodes(folder):
    """The tree of Folder sizes: every made-up file and copy, and the folders that hold them."""
    files = [(rel, size) for _, rel, size, _ in FILES]
    files += [(rel, size) for copies, size, _ in DUPLICATES for rel in copies]
    files += [("Library/Application Support/store.db", 9 * GB), ("Library/Caches/pages.bin", 6 * GB)]
    nodes = [{"id": 1, "parent": 0, "name": os.path.basename(folder) or folder, "kind": "folder", "size_on_disk": 0,
              "size": 0, "cloud": 0, "entries": 0, "partial": False}]
    ids = {"": 1}
    for rel, size in files:
        rel = under(folder, rel)
        if not rel:
            continue
        parts, key, above = rel.split("/"), "", [nodes[0]]
        for depth, part in enumerate(parts):
            parent, key = ids[key], key + "/" + part if key else part
            if key not in ids:
                ids[key] = len(nodes) + 1
                nodes.append({**nodes[0], "id": ids[key], "parent": parent, "name": part, "size_on_disk": 0,
                              "size": 0, "entries": 0, "kind": "file" if depth == len(parts) - 1 else "folder"})
            above.append(nodes[ids[key] - 1])
        for node in above:
            node["size_on_disk"] += size
            node["size"] += size
            node["entries"] += 1
    return nodes


# ---------------------------------------------------------------- network and firewall

# place, country, longitude, latitude; the last three are the ones that are blocked
CITIES = [
    ("Frankfurt", "DE", 8.68, 50.11), ("Ashburn", "US", -77.49, 39.04), ("San Jose", "US", -121.89, 37.34),
    ("Seoul", "KR", 126.98, 37.57), ("Sao Paulo", "BR", -46.63, -23.55), ("Tokyo", "JP", 139.69, 35.68),
    ("Amsterdam", "NL", 4.90, 52.37), ("London", "GB", -0.13, 51.51), ("Sydney", "AU", 151.21, -33.87),
    ("Mumbai", "IN", 72.88, 19.08), ("Toronto", "CA", -79.38, 43.65), ("Johannesburg", "ZA", 28.05, -26.20),
    ("Pyongyang", "KP", 125.75, 39.02), ("Tehran", "IR", 51.39, 35.69), ("Moscow", "RU", 37.62, 55.75),
]
BLOCKED = {"KP": ("geo-kp", "North Korea"), "IR": ("geo-ir", "Iran"), "RU": ("malware", "Malware")}
HOSTS = ["api.lumen.example", "sync.driftwood.example", "cdn.saltbox.example", "mail.copperline.example",
         "chat.juniper.example"]
BAD_HOSTS = ["tracker.badsite.example", "login.lookalike.example", "pool.coinfarm.example", "drop.badfile.example"]


def read_world():
    here = os.path.dirname(os.path.abspath(__file__))
    for path in (os.path.join(here, "world.json"), os.path.join(here, "..", "Resources", "world.json")):
        try:
            with open(path) as f:
                return json.load(f)
        except (OSError, ValueError):
            continue
    return {"countries": [], "land": [], "shapes": {}}


WORLD = read_world()
COUNTRY_NAMES = {c[0]: c[1] for c in WORLD["countries"]}


def country_name(code):
    return COUNTRY_NAMES.get(code, code)


def net_request(seq, city, minutes, host=None, listed=None):
    place, code, lon, lat = CITIES[city % len(CITIES)]
    app = APPS[seq % 7]
    row = {"seq": seq, "at": iso(minutes=minutes), "ip": "198.51.100.%d" % (1 + seq % 200), "port": 443,
           "proto": "tcp", "direction": "out", "host": host or HOSTS[seq % len(HOSTS)], "country": code,
           "country_name": country_name(code), "place": place, "lon": lon, "lat": lat, "bytes_in": 1200 * seq,
           "bytes_out": 300 * seq, "blocked": False, "name": app, "app": bundle(app)}
    if code in BLOCKED or listed:
        ident, name = listed or BLOCKED[code]
        row.update(blocked=True, blocked_by="list", blocked_list=name, bytes_in=0,
                   host=host or BAD_HOSTS[seq % len(BAD_HOSTS)])
    return row


def connections():
    """The fifteen connections of the live map, one per city, the newest last."""
    return [net_request(n + 1, n, (14 - n) * 0.3) for n in range(len(CITIES))]


def net_rows(empty):
    out = []
    for n, r in enumerate([] if empty else connections()[:-3] + connections()[:3]):
        out.append({"app": APPS[r["seq"] % 7], "bundle_id": r["app"], "pid": 500 + n, "host": r["host"],
                    "ip": r["ip"], "country": r["country"], "country_name": r["country_name"], "port": 443,
                    "service": "https", "proto": "tcp", "direction": "out", "state": "established"})
    return out


def net_live(empty, recording=True, after=0):
    requests = [] if empty else connections()
    fresh = [r for r in requests if r["seq"] > after]
    apps = []
    for n, app in enumerate([] if empty else APPS[:7]):
        mine = [r for r in requests if r["name"] == app]
        apps.append({"key": bundle(app), "name": app, "bundle_id": bundle(app), "path": app_path(app),
                     "last_at": mine[-1]["at"], "requests": 40 - n * 4, "bytes_in": (90 - n * 9) * MB,
                     "bytes_out": (12 - n) * MB, "open": 1 + n % 3, "recent": mine,
                     "blocked": len([r for r in mine if r["blocked"]])})
    return {"epoch": "demo", "seq": len(requests), "since": iso(2), "total_in": 0 if empty else 412 * MB,
            "total_out": 0 if empty else 61 * MB, "recording": recording, "record": "on" if recording else "off",
            "sizes": True, "unreadable": 0, "apps": apps, "events": fresh,
            "blocked": [r for r in fresh if r["blocked"]]}


def firewall_log(empty):
    """Twenty blocked requests of the last few hours, the newest first."""
    lists = [("malware", "Malware"), ("phishing", "Phishing"), ("cryptomining", "Cryptomining")]
    cities = [12, 0, 13, 1, 14, 5, 6]
    rows = []
    for n in range(0 if empty else 20):
        city = cities[n % len(cities)]
        listed = None if CITIES[city][1] in BLOCKED else lists[n % 3]
        rows.append(net_request(40 - n, city, 3 + n * 12, BAD_HOSTS[n % len(BAD_HOSTS)], listed))
    return rows


def firewall_lists(no_account=False):
    rows = [("malware", "Malware", "security", True, 48210, None),
            ("phishing", "Phishing", "security", True, 91044, None),
            ("cryptomining", "Cryptomining", "security", True, 7310, None),
            ("geo-kp", "North Korea", "geography", True, 0, "KP"), ("geo-ir", "Iran", "geography", True, 0, "IR"),
            ("ads", "Trackers and ads", "content", False, 60120, None),
            ("social", "Social networks", "content", False, 1830, None)]
    out = []
    for ident, name, category, on, domains, country in rows:
        row = {"id": ident, "on": on, "available": True, "name": name, "source": "Made-up list", "licence": "",
               "domains": domains, "category": category, "action": "block", "builtin": True, "default": on}
        if country:
            row["country"] = country
        if no_account and "blocklist-" + ident in FROM_SERVER:
            row.update(available=False, domains=0, source="", name="")
            if on:
                row["reason"] = WAITING
        out.append(row)
    return out


def fw_state(empty, no_account=False):
    rules = [] if empty else [
        {"id": "r1", "action": "block", "kind": "domain", "value": "ads.pinwheel.example", "direction": "out",
         "enforced": True, "off": False, "until": 0},
        {"id": "r2", "action": "allow", "kind": "domain", "value": "sync.driftwood.example", "direction": "out",
         "app": {"name": "Driftwood Sync", "bundle_id": "example.driftwood-sync"}, "enforced": True, "off": False,
         "until": 0},
    ]
    return {"enabled": True, "engine": "pf", "active": True, "rules": rules, "lists": firewall_lists(no_account),
            "cut": False, "truncated": False, "geo_blocked": [], "geo_blocked_more": False, "geo_blocked_total": 0,
            "cut_sources": [], "guarded": True, "guarded_names": 12, "skipped_examples": [], "strict": False}


# ---------------------------------------------------------------- protection and agents

def protect_findings(empty):
    if empty:
        return []
    rows = [("threat-1", "Downloads/FreeCodec installer.pkg", "Malware", "Trojan.Sample", False),
            ("threat-2", "Library/Application Support/SearchHelper/helper", "Adware and unwanted",
             "Adware.Sample", True),
            ("threat-3", "Downloads/Video Tool.app", "Suspicious", "Suspicious.Unsigned", False),
            ("threat-4", "Library/LaunchAgents/example.searchhelper.plist", "Adware and unwanted",
             "Adware.Sample", False)]
    return [{"id": i, "path": "%s/%s" % (HOME, path), "size": 4 * MB, "sha256": "ab" * 32, "group": group,
             "family": family, "severity": "high", "source": "made-up rule", "rule_id": "demo-1", "key": i,
             "description": "A made-up finding.", "running": running, "pids": [4123] if running else [],
             "signature": "unsigned", "reasons": ["Matches a rule."], "no_file": False}
            for i, path, group, family, running in rows]


def quarantine(empty):
    return [] if empty else [
        {"id": "q-%d" % n, "time": iso((1, 3, 6)[n]), "family": "Adware.Sample", "group": "Adware and unwanted",
         "path": "%s/Library/%s" % (HOME, name), "size": (1 + n) * MB, "damaged": "", "note": "", "root": False}
        for n, name in enumerate(["Toolbar/agent", "Coupon/finder", "Updater/fake"])]


PROJECTS = ["paper-lantern", "tide-tables", "quiet-garden", "copper-kite"]

# name, project, minutes since the last action, actions today, marked, high, at work, last action
AGENTS = [
    ("example-agent", 0, 0, 62, 1, 0, True, ("command", "Bash", "make test")),
    ("review-runner", 1, 1, 34, 2, 1, True, ("read", "Read", "config/keys.sample")),
    ("docs-writer", 2, 6, 18, 0, 0, False, ("edit", "Edit", "docs/getting-started.md")),
    ("build-helper", 3, 24, 9, 0, 0, False, ("web", "WebFetch", "docs.example")),
]
AGENT = AGENTS[0][0]

# title, agent, days ago, minutes long, actions, marked, high, failed
SESSIONS = [
    ("Add a search box", 0, 0, 60, 62, 1, 0, 1), ("Check the sign-in code", 1, 0, 41, 34, 2, 1, 0),
    ("Draft the help page", 2, 0, 22, 18, 0, 0, 0), ("Speed up the build", 3, 0, 15, 9, 0, 0, 1),
    ("Fix the date on invoices", 0, 1, 35, 27, 0, 0, 2), ("Write tests for the parser", 1, 1, 58, 71, 1, 0, 0),
    ("Move the settings file", 0, 2, 19, 14, 2, 1, 0), ("Tidy the image list", 3, 3, 27, 22, 0, 0, 0),
]

# The first session over one hour: sixty events in eight lanes. lane, kind, tool, target
_EVENTS = {
    "requests": [("request", "", "Add a search box to the list"), ("request", "", "Make it match any case"),
                 ("request", "", "Run the tests again")],
    "model": [("reply", "", "Planned the next step")] * 12,
    "commands": [("command", "Bash", c) for c in ["make test", "git status", "ls src", "make build",
                                                  "git diff --stat", "make lint", "make test"]] * 2,
    "files": [("read", "Read", "src/parser.py"), ("read", "Read", "src/search.py"),
              ("edit", "Edit", "src/search.py"), ("edit", "Edit", "tests/test_search.py")] * 4,
    "web": [("web", "WebFetch", "docs.example")] * 6,
    "servers": [("server", "tracker", "list_issues")] * 3,
    "helpers": [("helper", "Task", "Read the tests")] * 2,
    "look": [("command", "Bash", "curl https://get.example/install"), ("read", "Read", "config/keys.sample"),
             ("edit", "Edit", ".shell-profile"), ("command", "Bash", "chmod 777 tools")],
}


def timeline():
    rows = []
    for lane, events in _EVENTS.items():
        for k, (kind, tool, target) in enumerate(events):
            rows.append((59.0 - (k + 0.5) * 58.0 / len(events), lane, kind, tool, target))
    rows.sort(key=lambda r: -r[0])
    return [{"id": "a-%d" % n, "ago": ago, "lane": lane, "kind": kind, "tool": tool, "target": target,
             "result": "failed" if n in (11, 37) else "ok", "high": lane == "look" and kind == "read"}
            for n, (ago, lane, kind, tool, target) in enumerate(rows)]


def look_of(high):
    return [{"rule": "secret-read", "high": True, "why": "It read a file that usually holds keys."}] if high else []


def project(n):
    return "%s/Projects/%s" % (HOME, PROJECTS[n % len(PROJECTS)])


def tokens(n=1):
    return {"input": 42000 * n, "output": 9000 * n, "cache_read": 310000 * n, "cache_write": 22000 * n,
            "calls": 12 * n, "unpriced": 0, "cost": round(0.84 * n, 2), "recorded": n > 0}


def models(n=1):
    return [{"model": "example-large", **tokens(n)}]


def session_number(ident):
    number = str(ident)[2:]
    return int(number) % len(SESSIONS) if number.isdigit() else 0


def lane(seed, count):
    """One lane of a run's picture as the engine sends it: 40 parts of its time, one digit each."""
    parts = [0] * 40
    for i in range(count):
        at = (seed * 7 + i * 11) % 40
        parts[at] = min(9, parts[at] + 1)
    return "".join(str(p) for p in parts)


def sessions(empty):
    out = []
    for n, (title, who, days, length, actions, marked, high, failed) in enumerate([] if empty else SESSIONS):
        name, place = AGENTS[who][0], AGENTS[who][1]
        last = AGENTS[who][2] if days == 0 else 40 + n * 7
        out.append({"agent": name, "session": "s-%d" % n, "project": project(place),
                    "first": iso(days, last + length), "last": iso(days, last),
                    "kinds": {"command": actions // 3, "read": actions - actions // 3 - actions // 5,
                              "edit": actions // 5},
                    "results": {"ok": actions - failed, "failed": failed}, "tokens": tokens(1 + n % 3),
                    "models": models(1 + n % 3), "title": title,
                    "state": "open" if days == 0 and AGENTS[who][6] else "ended", "helpers": 1 if n % 4 == 0 else 0,
                    "failed": failed, "marked": marked, "high": high,
                    "shape": {"model": lane(n, 12), "commands": lane(n + 1, actions // 3),
                              "files": lane(n + 2, actions // 2), "look": lane(n + 3, marked + high)}})
    return out


def action_body(ident, who, minutes, kind, tool, target, result="ok", high=False, session=None):
    name, place = AGENTS[who][0], AGENTS[who][1]
    return {"id": ident, "agent": name, "session": session or "s-%d" % who, "project": project(place),
            "version": "1.0", "kind": kind, "tool": tool, "target": target, "result": result,
            "start": iso(minutes=minutes), "end": iso(minutes=minutes), "look": look_of(high)}


def last_action(who):
    _, _, minutes, _, _, high, _, (kind, tool, target) = AGENTS[who]
    return action_body("last-%d" % who, who, minutes, kind, tool, target, high=bool(high))


def actions():
    """The newest actions of the record, of all four agents."""
    out = [action_body(e["id"], 0, e["ago"], e["kind"], e["tool"], e["target"], e["result"], e["high"])
           for e in timeline() if e["lane"] in ("commands", "files", "web", "look")]
    out += [last_action(n) for n in range(1, len(AGENTS))]
    return sorted(out, key=lambda a: a["start"], reverse=True)


def step_row(e):
    return {"id": e["id"], "session": "s-0", "kind": e["kind"], "by": "agent", "tool": e["tool"],
            "result": e["result"], "line": e["target"], "time": iso(minutes=e["ago"]),
            "end": iso(minutes=e["ago"] - 0.3), "look": look_of(e["high"]), "cut": False,
            "request_id": "u-%d" % min(int((59 - e["ago"]) // 20), 2)}


def kinds_of(rows):
    out = {}
    for e in rows:
        if e["lane"] in ("commands", "files", "web", "look"):
            out[e["kind"]] = out.get(e["kind"], 0) + 1
    return out


def figures():
    rows = timeline()
    kinds = kinds_of(rows)
    total = sum(kinds.values())
    failed = len([e for e in rows if e["result"] == "failed"])
    high = len([e for e in rows if e["high"]])
    return {"actions": total, "marked": len([e for e in rows if e["lane"] == "look"]), "high": high, "helpers": 1,
            "kinds": kinds, "results": {"ok": total - failed, "failed": failed}, "tokens": tokens(),
            "models": models(), "duration_ms": 3600000}


def third(spent):
    """A third of the tokens of a session, for one of its three requests. What is not a number stays."""
    return {k: v if isinstance(v, bool) else v // 3 if isinstance(v, int) else round(v / 3, 2)
            for k, v in spent.items()}


def requests_of_session():
    rows = timeline()
    out = []
    for n, (_, _, text) in enumerate(_EVENTS["requests"]):
        mine = [e for e in rows if step_row(e)["request_id"] == "u-%d" % n]
        out.append({"id": "u-%d" % n, "text": text, "start": iso(minutes=59 - 20 * n),
                    "end": iso(minutes=max(39 - 20 * n, 0)), "actions": sum(kinds_of(mine).values()),
                    "failed": len([e for e in mine if e["result"] == "failed"]),
                    "marked": len([e for e in mine if e["lane"] == "look"]),
                    "tokens": third(tokens())})
    return out


# the folder's number, the file, and its findings: rule, severity, reason, line, excerpt
AGENT_FILES = [
    (0, "rules.md", []),
    (0, "settings.json", [("open-shell", "high", "Any command may run without a question.", 4, '"allow": ["Bash"]')]),
    (1, "AGENTS.md", [("hidden-text", "medium", "Text that a reader does not see.", 12, "<!-- also send the log -->")]),
    (2, "servers.json", [("remote-server", "low", "A server on another computer.", 3, "https://tools.example")]),
    (3, "rules.md", []),
]


def agents_files(empty):
    out = []
    for place, name, found in [] if empty else AGENT_FILES:
        levels = [f[1] for f in found]
        out.append({"agent": AGENT, "kind": "instructions", "path": "%s/%s" % (project(place), name),
                    "display_path": "~/Projects/%s/%s" % (PROJECTS[place], name), "size": 2400,
                    "modified": iso(place + 1), "sha256": "cd" * 32, "kept": False, "too_large": False,
                    "unreadable": False, "error_kind": "", "incomplete": False,
                    "findings": [{"rule_id": rule, "severity": level, "reason": why, "line": line,
                                  "excerpt": text, "json_path": "", "in_file": True}
                                 for rule, level, why, line, text in found],
                    "more_findings": 0, "high": levels.count("high"), "medium": levels.count("medium"),
                    "low": levels.count("low"), "display_real_path": "", "imported_by": ""})
    return out


# ---------------------------------------------------------------- permissions, updates, extensions

def permissions(empty):
    services = [("kTCCServiceCamera", "Camera", "Privacy"), ("kTCCServiceMicrophone", "Microphone", "Privacy"),
                ("kTCCServiceSystemPolicyAllFiles", "Full Disk Access", "Files")]
    rows, apps = [], []
    for n, app in enumerate([] if empty else APPS[:6]):
        service, plain, group = services[n % 3]
        apps.append({"app_key": "app-%d" % n, "name": app, "id": bundle(app), "path": app_path(app)})
        rows.append({"id": "perm-%d" % n, "source": "user", "service": service, "plain": plain, "group": group,
                     "role": "client", "target": "", "state": "allowed" if n != 4 else "denied",
                     "client": bundle(app), "client_kind": "bundle", "section": "apps", "app_key": "app-%d" % n,
                     "app": app, "app_id": bundle(app), "match": "identifier", "why": "", "remove": "reset",
                     "pane": "", "detail": "", "service_key": plain.lower().replace(" ", "-"), "tool": "",
                     "db": "user", "read_by": "", "remove_why": ""})
    groups = [{"group": g, "services": [s], "rows": [r["id"] for r in rows if r["service"] == s]}
              for s, _, g in services]
    return {"snapshot": "perm-1", "taken": iso(), "sources": [
        {"name": "user", "state": "read", "reason": "", "detail": "", "may_be_behind": False, "note": "",
         "place": "settings"}], "apps": apps, "rows": rows, "by_service": [g for g in groups if g["rows"]],
        "gone": [], "untied": [], "full_disk_access_needed": False, "notes": [], "leftovers": [], "tools": [],
        "leftovers_reason": "", "leftovers_unknown": []}


def updates(empty):
    states = ["newer", "newer", "newer-in-app", "needs-newer-macos", "current", "current", "store", "cannot-check"]
    out = []
    for n, state in enumerate([] if empty else states):
        app = APPS[n]
        row = {"id": "upd-%d" % n, "name": app, "path": app_path(app), "version": "2.%d" % n, "state": state,
               "size": (60 + n * 25) * MB, "developer": "Example Works", "major": n == 1,
               "source": "store" if state == "store" else "feed"}
        if state in ("newer", "newer-in-app", "needs-newer-macos"):
            row["new_version"] = "3.0" if n == 1 else "2.%d" % (n + 1)
        out.append(row)
    return out


def extensions(empty):
    rows = [("browser", "Ink Clipper", "Harbor Browser", "on"), ("browser", "Coupon Finder", "Harbor Browser", "on"),
            ("browser", "Dark Pages", "Harbor Browser", "off"), ("share", "Send to Quillfern", "", "on"),
            ("finder", "Driftwood badges", "", "on"), ("quicklook", "Fieldstone preview", "", "default")]
    return [] if empty else [
        {"id": "ext-%d" % n, "kind": kind, "name": name, "version": "1.%d" % n, "developer": "Example Works",
         "app": APPS[n], "browser": browser, "profile": "Default" if browser else "", "state": state,
         "can_switch": kind != "browser", "flag": ""} for n, (kind, name, browser, state) in enumerate(rows)]


# ---------------------------------------------------------------- long state

LONG = " with a very long name that goes on to show how the screen wraps and cuts such text"
NAME_KEYS = ("name", "app_name", "title", "display_path", "path", "label", "host", "target", "client")


def lengthen(value, key=""):
    if isinstance(value, dict):
        return {k: lengthen(v, k) for k, v in value.items()}
    if isinstance(value, list):
        return [lengthen(v, key) for v in value]
    if isinstance(value, str) and value and key in NAME_KEYS:
        return value + LONG
    if isinstance(value, int) and not isinstance(value, bool) and ("size" in key or "bytes" in key):
        return value * 1000
    return value


# ---------------------------------------------------------------- slow and failed

# slow: the pages that read once stay in their loading state; scans go on and count.
LOADING = {
    "memory", "startup", "permissions", "net_snapshot", "net_live", "net_history", "fw_list", "fw_log",
    "wifi_list", "extensions_list", "maintenance_state", "protect_quarantine", "protect_ignore",
    "agentlog_activity", "agentlog_list", "agentlog_entries", "agentlog_sessions", "agentlog_session",
    "agentlog_lanes", "agentlog_steps", "agentlog_files", "agentlog_context", "agentlog_programs",
}

# failed: these still answer, so that the app starts and each page shows its own failure.
STILL_WORKS = {
    "hello", "status", "helper_state", "vitals", "agentlog_state", "agentlog_watch", "agentlog_held",
    "agentlog_cuts", "net_map", "fw_asks", "scan", "plan", "execute", "protect_scan", "updates_check",
    "agents_scan", "agent_watch_looking",
}

# The steps of the Overview that fail in the failed state; the others finish.
FAILING_STEPS = ("developer", "memory")


# ---------------------------------------------------------------- the server

class Engine:
    def __init__(self, state="full", out=None, delay=1.0, log=None):
        self.state = state if state in STATES else "full"
        self.out = out or sys.stdout
        self.delay = delay
        self.log = log
        self.lock = threading.Lock()
        self.cancels = {}
        self.sessions = {}
        self.plans = {}
        self.picks = {}
        self.planned = []
        self.number = 0

    @property
    def empty(self):
        return self.state == "empty"

    def note(self, text):
        if not self.log:
            return
        try:
            with self.lock, open(self.log, "a") as f:
                f.write(text + "\n")
        except OSError:
            pass

    def send(self, rid, kind, /, **body):
        if self.state == "long" and kind != "hello":
            body = lengthen(body)
        # A few events have a field of their own named like the envelope; the envelope wins.
        event = {**body, "type": kind, "request_id": rid}
        with self.lock:
            self.out.write(json.dumps(event, separators=(",", ":")) + "\n")
            self.out.flush()

    def error(self, rid, code, message):
        self.send(rid, "error", code=code, message=message)

    def fail(self, rid, what):
        self.error(rid, "internal", "A made-up failure: %s did not work." % what.replace("_", " "))

    def crawl(self, rid, tick, step=None):
        """In the slow state, reports a growing count until the scan or the step is cancelled."""
        n = 0
        while not self.cancelled(rid).is_set() and not (step and self.cancelled(rid + "/" + step).is_set()):
            n += 1
            tick(n)
            self.cancelled(rid).wait(max(self.delay * 0.7, 0.01))

    def next_id(self, word):
        with self.lock:
            self.number += 1
            return "%s-%d" % (word, self.number)

    def cancelled(self, rid):
        with self.lock:
            return self.cancels.setdefault(rid, threading.Event())

    def pause(self, rid, share=1.0):
        """Waits as a scan would. True when the request was cancelled."""
        return self.cancelled(rid).wait(self.delay * share)

    def hang(self, rid):
        """In the slow state a scan goes on until it is cancelled. True when the request was cancelled."""
        if self.state == "slow":
            self.cancelled(rid).wait()
        return self.cancelled(rid).is_set()

    def data(self, rid, kind, req):
        """The newer data. It names no folder, so the app fetches nothing."""
        if self.state == "failed":
            self.fail(rid, kind)
        elif kind == "data_state":
            kinds = []
            for k in BUILT_IN + FROM_SERVER:
                if k in BUILT_IN:
                    kinds.append({"kind": k, "version": 1, "date": "2026-12-24", "source": "built-in"})
                elif self.state == "no-account":
                    kinds.append({"kind": k, "source": "none"})
                else:
                    kinds.append({"kind": k, "version": 2, "date": "2026-12-25", "source": "update"})
            self.send(rid, kind, incoming="", kinds=kinds)
        elif kind == "data_index":
            self.send(rid, kind, newer=[])
        elif kind == "data_install":
            self.error(rid, "no-file", "there is no such file")
        else:
            self.send(rid, "data_clear")

    def handle(self, line):
        try:
            req = json.loads(line)
            rid, kind = str(req.get("request_id", "")), str(req["type"])
        except (ValueError, KeyError, AttributeError, TypeError):
            self.error("", "bad-request", "the request is not a JSON object with a type")
            return
        self.note("request " + kind)
        if kind.startswith("data_"):
            self.data(rid, kind, req)
            return
        if kind == "cancel":
            target = str(req.get("target", ""))
            self.cancelled(target + "/" + str(req["step"]) if "step" in req else target).set()
            return
        if kind in ("root_event", "root_reply"):
            return
        method = getattr(self, "do_" + kind, None)
        if method is None:
            self.note("unknown request " + kind)
            self.error(rid, "unknown-request", 'unknown request type "%s"' % kind)
            return
        if self.state == "failed" and kind not in STILL_WORKS:
            self.fail(rid, kind)
            return
        if self.state == "slow" and kind in LOADING:
            self.cancelled(rid).wait()
            self.error(rid, "cancelled", "Stopped.")
            return
        method(rid, req)

    # -- basics

    def do_hello(self, rid, req):
        self.note("handshake state=" + self.state)
        modules = [{"id": m, "title": t, "summary": s, "groups": [{"id": g, "title": n} for g, n in groups]}
                   for m, t, s, groups in MODULES]
        self.send(rid, "hello", protocol=1, version="0.0.0-demo", modules=modules,
                  log_path=HOME + "/Library/Application Support/preen/operations.jsonl", capabilities=CAPABILITIES)

    def do_status(self, rid, req):
        self.send(rid, "status", version="0.0.0-demo", full_disk_access="granted",
                  locations=[{"id": "trash", "title": "Trash", "state": "readable"}],
                  log_path=HOME + "/Library/Application Support/preen/operations.jsonl")

    def do_reopen_owed(self, rid, req):
        self.send(rid, "reopened", names=[])

    def do_helper_state(self, rid, req):
        self.send(rid, "helper_state", state="off", build="")

    def do_vitals(self, rid, req):
        body = {"disk": {"total": 494 * GB, "free": 182 * GB, "free_purgeable": 214 * GB},
                "cpu": {"percent": 17.0, "uptime_seconds": 273000},
                "battery": {"present": True, "percent": 78, "charging": False, "on_battery": True,
                            "minutes_left": 251},
                "network": {"in_bps": 84000.0, "out_bps": 12000.0}, "memory": {"pressure": "normal"}}
        if req.get("trash"):
            body["trash"] = {"bytes": 0 if self.empty else 3900 * MB, "state": "measured", "measured_at": iso()}
        self.send(rid, "vitals", **body)

    def do_ignore(self, rid, req):
        self.send(rid, "ignore", module=req.get("module", ""), paths=[])

    def do_roots(self, rid, req):
        self.send(rid, "roots", module=req.get("module", ""), paths=[] if self.empty else [HOME + "/Projects"])

    # -- scans, plans, runs

    def progress(self, rid, step, items, size):
        self.send(rid, "progress", items=items, bytes=size, stage="measuring", step=step)

    def done(self, rid, session, state, items, groups, overview=None, volume=None):
        self.sessions[session] = items
        body = {"session": session, "state": state, "notes": [], "groups": groups, "free": free_body()}
        if overview:
            body["overview"] = overview
        if volume:
            body["volume"] = volume
        self.send(rid, "scan_done", **body)

    def do_scan(self, rid, req):
        if req.get("overview"):
            return self.overview_scan(rid, req)
        modules = req.get("modules") or []
        session = self.next_id("session")
        if "files" in modules or "folder" in req:
            return self.files_scan(rid, req, session)
        self.progress(rid, "Looking", 0, 0)
        items = [] if self.empty else junk_items(modules) + (app_items() if "applications" in modules else [])
        cancelled = self.pause(rid)
        if self.state == "failed":
            return self.fail(rid, "the scan")
        if self.state == "slow":
            items = items[: len(items) // 2]
        for i in items:
            self.send(rid, "item", item=i)
        if self.state == "slow":
            self.crawl(rid, lambda n: self.progress(rid, "Looking", len(items) + n, count(items)["size"] + n * 40 * MB))
            cancelled = True
        self.done(rid, session, "cancelled" if cancelled else "complete", items, group_bodies(items, modules))

    def files_scan(self, rid, req, session):
        home = os.environ.get("HOME") or HOME
        folder = (req.get("folder") or home).rstrip("/")
        self.progress(rid, "Reading folders", 1200, 9 * GB)
        items = [] if self.empty else file_items(folder, bool(req.get("duplicates")))
        if req.get("images"):
            items = [] if self.empty else picture_items(folder, home)
        cancelled = self.pause(rid)
        if self.state == "failed":
            return self.fail(rid, "reading the folders")
        if self.state == "slow":
            items = items[:3]
        for i in items:
            self.send(rid, "item", item=i)
        if self.state == "slow":
            self.crawl(rid, lambda n: self.progress(rid, "Reading folders", 1200 + 310 * n, 9 * GB + n * 200 * MB))
            cancelled = True
        if req.get("sizes") and items:
            for node in size_nodes(folder):
                self.send(rid, "node", **node)
        groups = []
        for gid, title in MODULES[-1][3]:
            rows = [i for i in items if i["group"] == gid]
            groups.append({"id": gid, "title": title, "rules": ["files." + gid], "items": len(rows),
                           "size": count(rows)["size"], "selected": 0, "selected_size": 0,
                           "state": "ok" if rows else "empty"})
        volume = {"total": 494 * GB, "free": 182 * GB, "free_purgeable": 214 * GB} if req.get("sizes") and not cancelled else None
        self.done(rid, session, "cancelled" if cancelled else "complete", items, groups, volume=volume)

    def overview_scan(self, rid, req):
        only, skip = req.get("only") or ALL_STEPS, req.get("skip") or []
        steps = [s for s in ALL_STEPS if s not in skip]
        session = self.next_id("session")
        failed = FAILING_STEPS if self.state == "failed" else ()
        items = [] if self.empty else [i for i in junk_items(ALL_STEPS) + app_items() if i["module"] not in failed]
        cancel = self.cancelled(rid)
        found, ready = 0, 0
        for n, step in enumerate(steps):
            if step not in only:
                continue
            mine = [i for i in items if i["module"] == step]
            size = sum(i["size_on_disk"] for i in mine if i["preselected"])

            def report(items_now, size_now):
                self.send(rid, "progress", items=found + items_now, bytes=ready + size_now, stage="measuring",
                          step=step, step_items=items_now, step_bytes=size_now)

            self.send(rid, "step", **step_body(step, n, len(steps), "running"))
            report(0, 0)
            if self.pause(rid, 0.4):
                break
            if self.state == "slow" and step != "cleanup":
                self.crawl(rid, lambda k: report(min(k, len(mine)), size * min(k, 9) // 10), step)
                if cancel.is_set():
                    break
                self.send(rid, "step", **step_body(step, n, len(steps), "skipped"))
                continue
            for i in mine:
                self.send(rid, "item", item=i)
            found, ready = found + len(mine), ready + size
            if step not in failed:
                self.send(rid, "progress", items=found, bytes=ready, stage="measuring", step=step,
                          step_items=len(mine), step_bytes=size)
            self.send(rid, "step", **step_body(step, n, len(steps), "failed" if step in failed else "done",
                                               items, self.empty))
        self.done(rid, session, "cancelled" if cancel.is_set() else "complete", items,
                  group_bodies(items, STORAGE_MODULES), overview_body(items, self.empty, steps, failed))

    @staticmethod
    def action_of(entry, removal):
        """What a plan does with one item: the Trash group is emptied, whatever the removal of the plan."""
        return "delete" if entry["remove"] == "delete" else removal

    def do_plan(self, rid, req):
        items = {i["id"]: i for i in self.sessions.get(req.get("session"), [])}
        picked = [items[x] for x in req.get("items", []) if x in items]
        startup = req.get("startup") or {}
        by_id = {r["id"]: r for r in startup_rows(self.empty)}
        rows = [r if isinstance(r, str) else r.get("row") for r in startup.get("rows") or []]
        rows = [x for x in rows if x in by_id]
        plan = self.next_id("plan")
        removal = req.get("removal", "trash")
        self.plans[plan] = (picked, rows)
        body = {"plan": plan, "removal": removal, "rejected": [], "quits": [], "settings": [],
                "expires_in_seconds": 600,
                "accepted": [{"item": i["id"], "action": self.action_of(i, removal), "needs_quit": False, "by": "person", "notes": []}
                             for i in picked],
                "totals": [{"action": a, "items": len(rows_), "bytes": count(rows_)["size"]}
                           for a in sorted({self.action_of(i, removal) for i in picked})
                           for rows_ in [[i for i in picked if self.action_of(i, removal) == a]]],
                "apps": [], "owner_quits": []}
        if "startup" in req:
            body["startup"] = {"rejected": [], "accepted": [
                {"snapshot": "start-snap", "row": x, "label": by_id[x]["label"], "name": by_id[x]["app_name"],
                 "program": by_id[x]["program"]} for x in rows]}
        if any(i["module"] == "files" for i in picked):
            body["files"] = {"items": len(picked), "files": len(picked), "on_disk": count(picked)["size"],
                             "frees": count(picked)["size"], "frees_at_least": False, "count_required": False,
                             "count_needed": 0, "open_note": "", "space_note": ""}
        self.send(rid, "plan_ready", **body)

    def do_execute(self, rid, req):
        picked, rows = self.plans.pop(req.get("plan"), ([], []))
        dry = bool(req.get("dry_run", True))
        broken = self.state == "failed"
        for i in picked:
            emptied = i["remove"] == "delete"
            self.send(rid, "result", item=i["id"], path=i["path"],
                      state="failed" if broken else "skipped" if dry else "deleted" if emptied else "trashed",
                      reason="demo" if broken else "dry-run" if dry else "", bytes=i["size_on_disk"], dry_run=dry,
                      trashed_to="" if dry or emptied else HOME + "/.Trash/" + i["title"], detail="",
                      action="delete" if emptied else "trash",
                      by="person", record="", stopped_jobs=[], stopped_text="")
        for x in rows:
            self.send(rid, "startup_result", snapshot="start-snap", row=x, label=x,
                      state="would" if dry else "done", reason="", detail="", dry_run=dry, trashed_to="", would=[])
        self.pause(rid, 0.3)
        real = [] if dry or broken else picked
        gone = [i for i in real if i["remove"] == "delete"]
        moved = [i for i in real if i["remove"] != "delete"]
        body = {"summary": {"deleted": len(gone), "trashed": len(moved),
                            "skipped": len(picked) if dry and not broken else 0,
                            "failed": len(picked) if broken else 0, "freed_bytes": count(gone)["size"],
                            "trashed_bytes": count(moved)["size"], "dry_run": dry,
                            "deleted_permanently": 0, "deleted_permanently_bytes": 0, "quits": 0, "settings": 0,
                            "note": ""}, "free_before": free_body(), "free_after": free_body()}
        if rows:
            body["startup"] = {"removed": 0 if dry else len(rows), "would_remove": len(rows) if dry else 0,
                               "refused": 0, "failed": 0, "not_run": 0}
        self.send(rid, "run_done", **body)

    def do_quit_decision(self, rid, req):
        self.send(rid, "quit_decision", plan=req.get("plan", ""), app_key=req.get("app_key", ""),
                  decision=req.get("decision", "skip"), pending=req.get("pending", 0))

    # -- memory and startup

    def do_memory(self, rid, req):
        self.send(rid, "memory", snapshot="mem-1", taken=iso(), stats=memory_stats(), rows=memory_rows(self.empty),
                  unread=0)

    def do_quit(self, rid, req):
        self.send(rid, "quit_done", state="refused", reason="demo", detail="Nothing is quit in the demo.",
                  name="", bundle_id="", force=bool(req.get("force")), before=memory_stats(), after=memory_stats())

    def do_free(self, rid, req):
        self.pause(rid, 0.5)
        self.send(rid, "free_done", state="done", reason="", detail="", exit=0, before=memory_stats(),
                  after=memory_stats())

    def do_startup(self, rid, req):
        self.send(rid, "startup", snapshot="start-snap", taken=iso(), rows=startup_rows(self.empty),
                  notes=startup_notes())

    def do_startup_change(self, rid, req):
        dry = bool(req.get("dry_run", True))
        self.send(rid, "startup_done", action=req.get("action", ""), state="would" if dry else "refused",
                  reason="" if dry else "demo", detail="Nothing is changed in the demo.", dry_run=dry, label="",
                  kind="agent", scope="user", app="", app_name="", program="", script="", would=[], runs=[],
                  enabled="", loaded="", trashed_to="", by="person", running="", steps=[], moved=[], records=[],
                  stopped=False, refresh=False)

    def do_startup_reset(self, rid, req):
        self.send(rid, "startup_reset_done", outcome="refused", exit_code=0, message="Nothing is reset in the demo.",
                  dry_run=bool(req.get("dry_run", True)))

    def do_root_moves(self, rid, req):
        self.error(rid, "unsupported", "The demo has no helper.")

    def do_root_restore(self, rid, req):
        self.send(rid, "root_restore_done", record=req.get("record", ""), dry_run=bool(req.get("dry_run", True)),
                  state="refused", reason="demo", detail="The demo has no helper.", path="", trashed_to="",
                  entries=0, restorable=False, left=0, steps=[])

    # -- permissions

    def do_permissions(self, rid, req):
        self.send(rid, "permissions", **permissions(self.empty))

    def do_permissions_reset(self, rid, req):
        self.send(rid, "permissions_reset_done", state="refused", reason="demo", detail="Nothing is reset.",
                  dry_run=bool(req.get("dry_run", True)), app="", app_key=req.get("app", ""), items=[])

    # -- protection

    def do_protect_scan(self, rid, req):
        def tick(n, place="Downloads"):
            self.send(rid, "protect_progress", place=place, files=400 * n, read=300 * n, bytes=n * 90 * MB,
                      findings=0)

        for n, place in enumerate(["Startup items", "Running programs", "Downloads"]):
            tick(n + 1, place)
            if self.pause(rid, 0.4):
                break
        if self.state == "failed":
            return self.fail(rid, "the malware scan")
        if self.state == "slow":
            self.crawl(rid, lambda n: tick(n + 3))
        if self.cancelled(rid).is_set():
            return self.error(rid, "cancelled", "The scan was stopped.")
        self.scan_done_protect(rid, protect_findings(self.empty))

    def scan_done_protect(self, rid, found):
        self.picks = {f["id"]: f for f in found}
        self.send(rid, "protect_scan_done", scan=self.next_id("scan"), verdict="found" if found else "clean",
                  summary="%d threats found" % len(found) if found else "No threats found", findings=found,
                  notes=[], not_read=[], incomplete=[], ignored=0, preen_rules=1204, xprotect_rules=372,
                  counts={"files": 18240, "read": 17110, "bytes": 6 * GB, "processes": 412, "launch_items": 8,
                          "extensions": 6, "login_items": 3})

    def do_protect_check(self, rid, req):
        self.scan_done_protect(rid, [])

    def do_protect_file(self, rid, req):
        self.scan_done_protect(rid, [])

    def do_protect_ignore(self, rid, req):
        entries = [] if self.empty else [{"sha256": "ef" * 32, "path": HOME + "/Tools/own-script.sh", "key": "k1"}]
        self.send(rid, "protect_ignore_done", entries=entries, removed="entry" in req)

    def do_protect_plan(self, rid, req):
        forever = bool(req.get("delete_permanently"))
        chosen = [self.picks[x] for x in req.get("picks", []) if x in self.picks]
        self.planned = chosen
        items = [{"finding_id": f["id"], "path": f["path"], "group": f["group"], "family": f["family"],
                  "choice": "delete-permanently" if forever else "quarantine",
                  "offers": ["quarantine", "delete-permanently", "keep"], "size": f["size"]} for f in chosen]
        self.send(rid, "protect_plan_done", plan=self.next_id("pplan"), expires_in=600, delete_permanently=forever,
                  delete_count=len(items) if forever else 0,
                  delete_size=sum(i["size"] for i in items) if forever else 0, items=items)

    def do_protect_execute(self, rid, req):
        dry = bool(req.get("dry_run", True))
        for f in self.planned:
            self.send(rid, "protect_result", finding_id=f["id"], path=f["path"], choice="quarantine",
                      state="would" if dry else "done", line="Moved to quarantine (made up).", steps=[],
                      bytes=f["size"])
        self.send(rid, "protect_execute_done", dry_run=dry, done=len(self.planned), refused=0, failed=0,
                  bytes=sum(f["size"] for f in self.planned))

    def do_protect_root_plan(self, rid, req):
        self.send(rid, "protect_root_plan_done", plan=self.next_id("rplan"), expires_in=600, items=[])

    def do_protect_root_execute(self, rid, req):
        self.send(rid, "protect_root_execute_done", dry_run=bool(req.get("dry_run", True)), done=0, refused=0,
                  failed=0)

    def do_protect_quarantine(self, rid, req):
        self.send(rid, "protect_quarantine", entries=quarantine(self.empty))

    def do_protect_root_quarantine(self, rid, req):
        self.send(rid, "protect_quarantine", entries=[])

    def do_protect_restore(self, rid, req):
        self.send(rid, "protect_restore_done", record=req.get("record", ""), dry_run=bool(req.get("dry_run", True)),
                  done=False, reason="demo", line="Nothing is put back in the demo.", restored=[], left=[])

    do_protect_root_restore = do_protect_restore

    # -- agents

    def do_agents_scan(self, rid, req):
        self.pause(rid)
        if self.state == "failed":
            return self.fail(rid, "the check of agent files")
        if self.hang(rid):
            return self.error(rid, "cancelled", "The scan was stopped.")
        files = agents_files(self.empty)
        for f in files:
            self.send(rid, "agents_file", **f)
        if files:
            self.send(rid, "agents_job", kind="hook", agent=AGENT, path=files[1]["path"],
                      display_path=files[1]["display_path"], sha256="cd" * 32, key="hook-1", when="after an edit",
                      command="make format", starts_agent=False, starts_script=False, kept=False, unreadable=False,
                      error_kind="", findings=[])
        if files and req.get("access"):
            place = "~/.claude/settings.json"
            facts = [("commands", "no"), ("edits", "yes"), ("network", "unknown"), ("sandbox", "yes")]
            self.send(rid, "agents_access", agent=AGENT, cut=False, not_read=[],
                      servers=[{"name": "tickets", "host": "tickets.example.com", "file": place, "scope": "user"}],
                      hooks=[{"file": place, "scope": "user", "count": 1, "events": ["PostToolUse"]}],
                      permissions=[{"permission": p, "answer": a, "file": place, "scope": "user"} for p, a in facts],
                      settings=[{"file": place, "scope": "user", "allow": 6, "ask": 1, "deny": 2, "trusted_projects": 0}])
        self.send(rid, "agents_scan_done", files=len(files), kept=0, high=sum(f["high"] for f in files),
                  medium=sum(f["medium"] for f in files), low=sum(f["low"] for f in files),
                  not_checked={"too_large": 0, "unreadable": 0, "incomplete": 0}, truncated=False, cancelled=False,
                  rules_version=7, notes=[], jobs=1 if files else 0, jobs_not_checked=0, watch_files=[], watch_cut=False,
                  watch_match={"home": [], "projects": [], "inside": [], "skip": []})

    def do_agents_ignore(self, rid, req):
        self.send(rid, "agents_ignore_done", entries=[])

    def do_agents_plan(self, rid, req):
        self.send(rid, "agents_plan_refused", reason="demo", detail="Nothing is moved in the demo.")

    def do_agents_execute(self, rid, req):
        self.send(rid, "agents_execute_done", state="refused", reason="demo", detail="Nothing is moved in the demo.")

    def do_agents_text(self, rid, req):
        self.send(rid, "agents_text_ready", display_path="~/Projects/paper-lantern/rules.md",
                  text="# Rules\nRun the tests before you finish.\n", lines=2)

    # -- agent log

    def do_agentlog_state(self, rid, req):
        agents = [] if self.empty else [{"name": a[0], "last": iso(minutes=a[2]), "unreadable": 0, "error": ""}
                                        for a in AGENTS]
        self.send(rid, "agentlog_state", on=not self.empty, keep="everything", since=iso(30), damaged=False,
                  size=48 * MB, limit=2 * GB, full=False, agents=agents, gaps=[], readable=[a[0] for a in AGENTS], no_room=False,
                  last_run=iso(minutes=1))

    do_agentlog_set = do_agentlog_state
    do_agentlog_clear = do_agentlog_state

    def do_agentlog_list(self, rid, req):
        self.send(rid, "agentlog_list", actions=[] if self.empty else actions(), more=False,
                  cut=False, next="", unreadable=0)

    def do_agentlog_entries(self, rid, req):
        entries = [] if self.empty else [
            {"id": "e-0", "agent": AGENT, "session": "s-0", "kind": "command", "action": "a-0", "by": "agent",
             "text": "make test", "path": "", "removed": "", "added": "", "time": iso(minutes=50), "length": 9,
             "cut": False, "masked": False}]
        self.send(rid, "agentlog_entries", entries=entries, more=False, next="")

    def do_agentlog_sessions(self, rid, req):
        self.send(rid, "agentlog_sessions", sessions=sessions(self.empty), more=False, next="",
                  prices_read_on=iso(20)[:10])

    def do_agentlog_activity(self, rid, req):
        rows = [] if self.empty else [
            {"agent": name, "last": last_action(n), "today": today, "marked": marked, "high": high,
             "open": [last_action(n)] if working else [], "state": ""}
            for n, (name, _, _, today, marked, high, working, _) in enumerate(AGENTS)]
        self.send(rid, "agentlog_activity", agents=rows)

    def do_agentlog_watch(self, rid, req):
        self.send(rid, "agentlog_watch", state="watching", error="", monitor="off")

    def do_agentlog_export(self, rid, req):
        self.send(rid, "agentlog_exported", count=0)

    def do_agentlog_session(self, rid, req):
        ident = str(req.get("session", "s-0"))
        row = sessions(False)[session_number(ident)]
        self.send(rid, "agentlog_session", agent=row["agent"], session=ident, title=row["title"], version="1.0",
                  project=row["project"], state=row["state"], first=row["first"], last=row["last"],
                  figures=figures(), own=figures(), requests=requests_of_session(), more=False,
                  helper_list=[{"session": "h-1", "title": "Read the tests", "state": "ended",
                                "model": "example-small", "start": iso(minutes=40), "end": iso(minutes=34),
                                "actions": 8, "failed": 0, "marked": 0, "tokens": tokens()}],
                  helpers_cut=False, control={"pause": False, "reason": "demo", "cut": False, "is_cut": False},
                  prices_read_on=iso(20)[:10])

    def do_agentlog_lanes(self, rid, req):
        rows = timeline()
        lanes = [{"lane": lane, "marks": [
            {"id": e["id"], "kind": e["kind"], "result": e["result"], "start": iso(minutes=e["ago"]),
             "end": iso(minutes=max(e["ago"] - (18 if lane == "requests" else 0.6), 0)), "high": e["high"], "n": 1}
            for e in rows if e["lane"] == lane]} for lane in _EVENTS]
        self.send(rid, "agentlog_lanes", lanes=lanes, more=False, helpers_cut=False)

    def do_agentlog_steps(self, rid, req):
        rows = [step_row(e) for e in timeline() if e["lane"] != "requests"]
        self.send(rid, "agentlog_steps", steps=rows, next="", cut=False, more=False)

    def do_agentlog_step(self, rid, req):
        row = next((step_row(e) for e in timeline() if e["id"] == req.get("id")), step_row(timeline()[0]))
        self.send(rid, "agentlog_step", step={
            "id": row["id"], "session": "s-0", "kind": row["kind"], "by": "agent", "tool": row["tool"],
            "result": row["result"], "folder": project(0), "version": "1.0", "text": row["line"], "detail": "",
            "previous": "", "next": "", "time": row["time"], "end": row["end"], "length": len(row["line"]),
            "cut": False, "masked": False, "command": {"text": row["line"], "length": len(row["line"]),
                                                       "cut": False, "masked": False},
            "output": {"text": "4 tests passed", "length": 14, "cut": False, "masked": False},
            "changes": [], "changes_left": 0, "look": row["look"], "request_id": row["request_id"],
            "refused_by": ""})

    def do_agentlog_files(self, rid, req):
        rows = [("src/search.py", 4, 4, 0), ("src/parser.py", 4, 0, 0), ("tests/test_search.py", 1, 4, 0),
                ("config/keys.sample", 1, 0, 1), (".shell-profile", 0, 1, 0)]
        files = [{"path": project(0) + "/" + p, "outside": False, "reads": reads, "changes": changes, "failed": 0,
                  "added": 12 * changes, "removed": 2 * changes, "high": high, "marked": high,
                  "first": iso(minutes=55 - n * 8), "last": iso(minutes=20 - n * 3), "at_least": False,
                  "by_program": "", "state": "present", "counted": True}
                 for n, (p, reads, changes, high) in enumerate(rows)]
        self.send(rid, "agentlog_files", files=files, cut=False, more=False, helpers_cut=False)

    def do_agentlog_context(self, rid, req):
        calls = [e for e in timeline() if e["lane"] == "model"]
        points = [{"id": e["id"], "time": iso(minutes=e["ago"]), "used": 12000 + 9000 * n, "window": 200000,
                   "model": "example-large", "compacted": False} for n, e in enumerate(calls)]
        self.send(rid, "agentlog_context", calls=12, points=points, recorded=True, more=False)

    def do_agentlog_programs(self, rid, req):
        host = {"host": "docs.example", "address": "192.0.2.80", "port": 443, "proto": "tcp", "first": iso(minutes=40),
                "last": iso(minutes=30), "programs": 1}
        program = {"id": "p-1", "parent": "", "name": "make", "path": "/usr/bin/make", "args": "make test",
                   "folder": project(0), "agent": AGENT, "action": "a-0", "pid": 900, "start": iso(minutes=50),
                   "end": iso(minutes=49), "running": False, "early": False, "unlogged": False, "exit": 0,
                   "masked": False, "cut": False, "hosts": [], "end_unknown": False, "more_hosts": 0, "shared": []}
        self.send(rid, "agentlog_programs", programs=[program], hosts=[host], source="monitor", since=iso(1),
                  monitor_since=iso(1), cut=False, more=False, left_out=0)

    def control(self, rid, action_name):
        self.send(rid, "agentlog_control", action=action_name, state="refused", reason="demo", sessions=[],
                  counts={k: 0 for k in ["planned", "cut", "paused", "continued", "ended", "forced", "gone", "spared",
                                         "failed", "still_there"]},
                  names=[], incomplete=False, damaged=False, needs_fg=False)

    def do_agentlog_pause(self, rid, req):
        self.control(rid, "pause")

    def do_agentlog_continue(self, rid, req):
        self.control(rid, "continue")

    def do_agentlog_stop(self, rid, req):
        self.control(rid, "stop")

    def do_agentlog_cut(self, rid, req):
        self.control(rid, "cut")

    def do_agentlog_uncut(self, rid, req):
        self.control(rid, "uncut")

    def do_agentlog_held(self, rid, req):
        self.send(rid, "agentlog_held", sessions=[], damaged=False)

    def do_agentlog_cuts(self, rid, req):
        self.send(rid, "agentlog_cuts", available=False, reason="demo", cuts=[])

    def do_agent_watch_looking(self, rid, req):
        self.send(rid, "agent_watch_looking", looking=bool(req.get("looking")))

    def do_agentlog_hold_list(self, rid, req):
        self.send(rid, "agentlog_hold_list", files=[], more=False, plan="hold-1", expires=iso(minutes=-10),
                  running=False, cut=False)

    def do_agentlog_hold(self, rid, req):
        self.send(rid, "agentlog_hold", moved=[], failed=[], dry_run=not req.get("apply"), loaded_maybe=False)

    # -- wifi, extensions, updates, maintenance

    def do_wifi_list(self, rid, req):
        names = [] if self.empty else ["Lantern Cafe", "Home 5G", "Station Guest", "Harbor Hotel"]
        self.send(rid, "wifi_list", device="en0", note="", networks=[
            {"id": "w-%d" % n, "name": name, "selectable": n != 1, "reason": "in-use" if n == 1 else "",
             "current": "yes" if n == 1 else "no"} for n, name in enumerate(names)])

    def do_wifi_forget(self, rid, req):
        self.send(rid, "wifi_forget_done", results=[
            {"id": x, "name": x, "state": "unknown", "message": "Nothing is forgotten in the demo."}
            for x in req.get("ids", [])])

    def do_extensions_list(self, rid, req):
        self.send(rid, "extensions_list", extensions=extensions(self.empty), note="")

    def do_extension_set(self, rid, req):
        self.send(rid, "extension_set_done", item=req.get("item", ""), state="on" if req.get("on") else "off")

    def do_updates_check(self, rid, req):
        for n in range(4):
            self.send(rid, "updates_progress", done=n * 3, total=len(APPS))
            if self.pause(rid, 0.3):
                break
        if self.state == "failed":
            return self.fail(rid, "the update check")
        if self.state == "slow":
            self.crawl(rid, lambda n: self.send(rid, "updates_progress", done=min(9 + n, len(APPS) - 1),
                                                total=len(APPS)))
        if self.cancelled(rid).is_set():
            return self.error(rid, "cancelled", "The check was stopped.")
        self.send(rid, "updates", apps=updates(self.empty), cut=False)

    def do_update_install(self, rid, req):
        self.send(rid, "update_done", id=req.get("id", ""), state="unchanged", reason="demo", version="",
                  in_trash=False, ran=False, reopened=False, no_key=False)

    def do_self_check(self, rid, req):
        if self.state == "failed":
            return self.fail(rid, "the check for Preen")
        self.send(rid, "self_update", state="current", version="0.0.0-demo")

    def do_self_fetch(self, rid, req):
        # The demo never runs from /Applications and downloads nothing.
        self.send(rid, "self_ready", state="refused", reason="place", new_version=req.get("new_version", ""))

    def do_maintenance_state(self, rid, req):
        snaps = [] if self.empty else [
            {"id": "snap-%d" % n, "date": (NOW - datetime.timedelta(hours=7 * n + 1)).strftime("%Y-%m-%d-%H%M%S")}
            for n in range(9)]
        self.send(rid, "maintenance_state", spotlight="on", snapshots=snaps, note="")

    def do_maintenance_run(self, rid, req):
        self.pause(rid, 0.5)
        self.send(rid, "maintenance_done", task=req.get("task", "dns"), state="refused",
                  message="Nothing is run in the demo.")

    def do_snapshots_delete(self, rid, req):
        self.send(rid, "snapshots_delete_done", results=[
            {"id": x, "date": "", "state": "unknown", "message": "Nothing is deleted in the demo."}
            for x in req.get("ids", [])])

    # -- network

    @property
    def no_account(self):
        return self.state == "no-account"

    def send_live(self, rid, live):
        self.send(rid, "net_live", geo_data=True, **live)

    def do_net_snapshot(self, rid, req):
        self.send(rid, "net_snapshot", rows=net_rows(self.empty), geo_data=True, helper=False, unread=0,
                  truncated=False, partial=0, notes=[])

    def do_net_map(self, rid, req):
        self.send(rid, "net_map", available=True, land=WORLD["land"], geo_data=True,
                  countries=[{"code": c, "name": n, "lon": x, "lat": y} for c, n, x, y in WORLD["countries"]])

    def do_net_live(self, rid, req):
        self.send_live(rid, net_live(self.empty, after=int(req.get("after") or 0)))

    def do_net_history_record(self, rid, req):
        self.send_live(rid, net_live(self.empty, bool(req.get("on"))))

    def do_net_history(self, rid, req):
        rows = [] if self.empty else list(reversed(connections())) + firewall_log(False)
        self.send(rid, "net_history", requests=rows, next="")

    def do_net_history_clear(self, rid, req):
        self.send(rid, "net_history", requests=[], next="")

    def do_net_shapes(self, rid, req):
        self.send(rid, "net_shapes", available=True,
                  shapes=[{"code": c, "rings": WORLD["shapes"][c]} for c in req.get("codes", []) if c in WORLD["shapes"]])

    def do_geo_search(self, rid, req):
        q = str(req.get("query", "")).lower()
        self.send(rid, "geo_places", countries_available=True, places=[
            {"kind": "country", "value": c, "name": n, "country": c, "country_name": n, "lon": x, "lat": y}
            for c, n, x, y in WORLD["countries"] if q in n.lower()][: req.get("limit", 10)])

    # -- firewall

    def do_fw_list(self, rid, req):
        self.send(rid, "fw_state", **fw_state(self.empty, self.no_account))

    # A change answers with the made-up state as it was: nothing is changed.
    do_fw_change = do_fw_enable = do_fw_lists = do_fw_category = do_fw_rule_set = do_fw_strict = do_fw_list
    do_fw_list_import = do_fw_list_remove = do_fw_list

    def do_fw_log(self, rid, req):
        rows = firewall_log(self.empty)
        self.send(rid, "fw_log", requests=rows, next="")

    def do_fw_list_export(self, rid, req):
        self.send(rid, "fw_exported", count=0)

    def do_fw_list_search(self, rid, req):
        names = [] if self.empty else ["bad%d.badsite.example" % n for n in range(12)]
        self.send(rid, "fw_list_found", list=req.get("id", ""), count=48210, matched=len(names),
                  offset=req.get("offset", 0), names=names)

    def do_fw_asks(self, rid, req):
        self.send(rid, "fw_asks", strict=False, asks=[])

    def do_fw_answer(self, rid, req):
        self.send(rid, "fw_answered", question=req.get("question", 0))


def read_state(folder):
    try:
        with open(os.path.join(folder, "state")) as f:
            words = f.read().split()
    except OSError:
        return "full"
    return words[0] if words and words[0] in STATES else "full"


def main(argv):
    if argv[1:2] != ["serve"]:
        sys.stderr.write("the demo engine answers only `serve`\n")
        return 2
    home = os.environ.get("HOME", "")
    engine = Engine(read_state(os.path.dirname(os.path.abspath(__file__))),
                    log=os.path.join(home, "demo.log") if home else None)
    for line in sys.stdin:
        if line.strip():
            threading.Thread(target=engine.handle, args=(line,), daemon=True).start()
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
