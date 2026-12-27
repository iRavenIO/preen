#!/usr/bin/python3 -IB
"""Carries the app's facts to the demo on the website, and tells when the two differ.

    site.py <folder>          writes app.json and app.css into the folder
    site.py --check <folder>  writes nothing. It fails when the files there are not those of this app, or when
                              the demo shows words that stand in no source of the app

What it carries: the sidebar and its names, the texts of the help, the colours, the made-up data of engine.py and
the outline of the world. The demo writes each word of the app as w('...'); a changing part of it is {}.
"""
import datetime
import importlib.util
import json
import os
import re
import sys

sys.dont_write_bytecode = True
HERE = os.path.dirname(os.path.abspath(__file__))
SOURCES = os.path.join(HERE, "..", "..", "Sources")
CORE = os.path.join(HERE, "..", "..", "..", "core")


def read(*path):
    with open(os.path.join(*path), encoding="utf-8") as f:
        return f.read()


def load_engine():
    spec = importlib.util.spec_from_file_location("engine", os.path.join(HERE, "engine.py"))
    engine = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(engine)
    return engine


def only(row, *keys):
    return {k: row[k] for k in keys if k in row and row[k] not in ("", None, False, [])}


def data(e):
    """The made-up data of the stand-in, each date as minutes before now."""
    def ago(stamp):
        then = datetime.datetime.strptime(stamp, "%Y-%m-%dT%H:%M:%SZ")
        return int((e.NOW - then).total_seconds() // 60)

    def dated(row, out, **names):
        for new, old in names.items():
            if row.get(old):
                out[new] = ago(row[old])
        return out

    items = []
    for i in e.junk_items([m[0] for m in e.MODULES]):
        items.append({"id": i["id"], "module": i["module"], "group": i["group"], "path": i["path"],
                      "size": i["size_on_disk"], "safe": i["risk"] == "safe", "on": i["preselected"], "gone": i["remove"] == "delete", "ago": ago(i["last_used"])})
    apps = {}
    left = []
    for i in e.app_items():
        if i["group"] == "leftovers":
            left.append({"name": i["app_name"], "path": i["path"], "size": i["size_on_disk"]})
            continue
        app = apps.setdefault(i["app_key"], {"name": i["app_name"], "ago": ago(i["last_used"]), "size": 0, "data": 0})
        app["size"] += i["size_on_disk"]
        if i["part"] != "bundle":
            app["data"] += i["size_on_disk"]
        for key, on in (("unused", i["unused"]), ("open", bool(i["blocked"])), ("admin", bool(i.get("needs_helper")))):
            if on:
                app[key] = True
    live = [dated(r, only(r, "name", "host", "place", "country_name", "lon", "lat", "blocked", "blocked_list"), ago="at")
            for r in e.connections()]
    log = [dated(r, only(r, "name", "host", "country_name", "blocked_list"), ago="at") for r in e.firewall_log(False)]
    net = [only(a, "name", "requests", "bytes_in", "blocked") for a in e.net_live(False)["apps"]]
    runs = []
    for s in e.sessions(False):
        runs.append({"title": s["title"], "agent": s["agent"], "project": s["project"].rsplit("/", 1)[-1],
                     "ago": ago(s["last"]), "minutes": ago(s["first"]) - ago(s["last"]), "actions": sum(s["kinds"].values()),
                     "failed": s["failed"], "marked": s["marked"], "high": s["high"], "tokens": sum(
                         s["tokens"][k] for k in ("input", "output", "cache_read", "cache_write")),
                     "calls": s["tokens"]["calls"], "cost": s["tokens"]["cost"], "shape": s["shape"]})
    return {
        "items": items, "apps": list(apps.values()), "leftovers": left, "memory": e.memory_stats(),
        "memoryApps": [only(r, "name", "footprint", "share") for r in e.memory_rows(False)],
        "startup": [only(r, "app_name", "label", "enabled", "running", "broken", "broken_why", "signed_by", "program")
                    for r in e.startup_rows(False)],
        "files": [{"group": g, "path": p, "size": s, "days": d} for g, p, s, d in e.FILES],
        "duplicates": [{"copies": list(c), "size": s, "days": d} for c, s, d in e.DUPLICATES],
        "updates": [only(u, "name", "version", "new_version", "state", "size") for u in e.updates(False)],
        "extensions": [only(x, "kind", "name", "version", "developer", "app", "browser", "state") for x in e.extensions(False)],
        "threats": [only(t, "id", "path", "group", "family", "size", "running") for t in e.protect_findings(False)],
        "quarantine": [dated(q, only(q, "path", "family", "size"), ago="time") for q in e.quarantine(False)],
        "live": live, "network": net, "log": log,
        "lists": [only(r, "id", "name", "category", "on", "domains") for r in e.firewall_lists()],
        "rules": [{"action": r["action"], "value": r["value"]} for r in e.fw_state(False)["rules"]],
        "permissions": [only(r, "app", "plain", "group", "state") for r in e.permissions(False)["rows"]],
        "agents": [{"name": a[0], "project": e.PROJECTS[a[1]], "ago": a[2], "today": a[3], "marked": a[4], "high": a[5],
                    "working": a[6], "last": list(a[7])} for a in e.AGENTS],
        "runs": runs,
        "steps": [only(s, "ago", "lane", "kind", "tool", "target", "result", "high") for s in e.timeline()],
        "agentFiles": [{"path": "~/Projects/%s/%s" % (e.PROJECTS[p], name), "found": [
            {"level": level, "reason": why, "line": line, "text": text} for _, level, why, line, text in found]}
            for p, name, found in e.AGENT_FILES],
    }


def world(e):
    """The land as one outline on a sheet of 1000 by 500, whole numbers, without the smallest islands and Antarctica."""
    out = []
    for shape in e.WORLD["land"]:
        points = shape[0] if isinstance(shape[0][0], list) else shape
        line = []
        for lon, lat in points:
            at = (round((lon + 180) / 360 * 1000), round((90 - lat) / 180 * 500))
            if not line or line[-1] != at:
                line.append(at)
        wide = max(p[0] for p in line) - min(p[0] for p in line)
        if len(line) > 3 and wide > 3 and min(p[1] for p in line) < 405:
            out.append("M" + "L".join("%d %d" % p for p in line) + "Z")
    return "".join(out)


def sidebar():
    text = read(SOURCES, "PreenKit", "ModuleNames.swift")
    names = dict(re.findall(r'^\s+"([a-z-]+)": "([^"]+)",$', text, re.M))
    rows = re.findall(r'Section\(title: (nil|"[^"]+"), ids: \[([^\]]+)\]\)', text)
    return [{"title": "" if t == "nil" else t.strip('"'), "rows": [{"id": i, "name": names[i]} for i in re.findall(r'"([^"]+)"', ids)]}
            for t, ids in rows]


def help_texts():
    text = read(SOURCES, "PreenUI", "HelpView.swift")
    return [{"id": i, "name": n, "text": t} for i, n, t in re.findall(r'Entry\(id: "([^"]+)", name: "([^"]+)",\s*text: "([^"]+)"\)', text)]


def colours():
    """The palette of the app as variables of CSS, for the light and the dark look."""
    text = read(SOURCES, "PreenUI", "Theme.swift")
    text = text[text.index("enum Palette"):text.index("enum Kind")]
    pairs = {n: (l, d) for n, l, d in re.findall(r"let (\w+)Hex: \(light: UInt32, dark: UInt32\) = \(0x(\w{6}), 0x(\w{6})\)", text)}

    def clear(value, part):
        r, g, b = (int(value[i:i + 2], 16) for i in (0, 2, 4))
        return "rgb(%d %d %d/%s)" % (r, g, b, part)

    look = {}
    for name, value in re.findall(r"static let (\w+) = (.+)", text):
        two = re.fullmatch(r"dynamic\(0x(\w{6}), 0x(\w{6})\)", value)
        named = re.fullmatch(r"dynamic\((\w+)Hex\)", value)
        glass = re.fullmatch(r"dynamic\(hex\(0x(\w{6}), ([\d.]+)\), hex\(0x(\w{6}), ([\d.]+)\)\)", value)
        veil = re.fullmatch(r"veil\(light: ([\d.]+), dark: ([\d.]+)\)", value)
        flat = re.fullmatch(r"flat\(0x(\w{6})\)", value)
        if two or named:
            look[name] = tuple("#" + v.lower() for v in (two.groups() if two else pairs[named[1]]))
        elif glass:
            look[name] = (clear(glass[1], glass[2]), clear(glass[3], glass[4]))
        elif veil:
            look[name] = (clear("24102F", veil[1]), clear("F5EFF7", veil[2]))
        elif flat:
            look[name] = ("#" + flat[1].lower(),) * 2
    lines = ["/* Written by app/Tools/demo/site.py of Preen from Theme.swift. Do not edit. */"]
    for n, rule in enumerate((".pv", '.pv[data-look="dark"]')):
        lines.append(rule + "{" + ";".join("--%s:%s" % (k.lower(), v[n]) for k, v in look.items()) + "}")
    return "\n".join(lines) + "\n"


def files():
    e = load_engine()
    facts = {"sidebar": sidebar(), "help": help_texts(), "world": world(e), **data(e)}
    body = "{\n" + ",\n".join("%s:%s" % (json.dumps(k), json.dumps(v, ensure_ascii=False, separators=(",", ":"))) for k, v in facts.items()) + "\n}\n"
    return {"app.json": body, "app.css": colours()}


# ---------------------------------------------------------------- the words

def source_words():
    """Every text in the app's sources, a changing part as {}, one per line."""
    out = []
    for top, kinds in ((SOURCES, (".swift",)), (CORE, (".go", ".toml", ".json", ".yaml", ".yml"))):
        for folder, folders, names in os.walk(top):
            folders[:] = [f for f in folders if f not in ("testdata", ".build")]
            out += [read(folder, n) for n in names if n.endswith(kinds) and not n.endswith("_test.go")]
    out.append(read(HERE, "engine.py"))
    text = "\n".join(out)
    text = re.sub(r"\\u\{?([0-9a-fA-F]{4})\}?", lambda m: chr(int(m[1], 16)), text)
    # An inner call may hold brackets of its own, up to three deep.
    inner = r"[^()]*"
    for _ in range(3):
        inner = r"(?:[^()]|\(%s\))*" % inner
    return re.sub(r"\\\(%s\)" % inner, "{}", text)


def unknown_words(folder):
    text = source_words()
    missing = []
    for name in sorted(os.listdir(folder)):
        if not name.endswith(".js"):
            continue
        for word in re.findall(r"\bw\('((?:[^'\\]|\\.)*)'", read(folder, name)):
            word = word.replace("\\'", "'")
            if word in text:
                continue
            # The app puts some lines together: then each sentence and each part between two changing ones must be there.
            for piece in re.split(r"\{\}|\d+|(?<=[.:]) ", word):
                if len(piece.strip(" .,:?")) > 2 and piece.strip(" .,:?") not in text:
                    missing.append("%s: %s (in: %s)" % (name, piece.strip(), word))
    return missing


def main(args):
    check = args[:1] == ["--check"]
    folder = args[-1] if args else ""
    if len(args) != 1 + check or not os.path.isdir(folder):
        sys.exit(__doc__)
    if not check:
        for name, body in files().items():
            with open(os.path.join(folder, name), "w", encoding="utf-8") as f:
                f.write(body)
        return
    faults = ["%s is not that of this app. Write it anew: site.py <folder>" % n for n, body in files().items()
              if not os.path.exists(os.path.join(folder, n)) or read(folder, n) != body]
    faults += ["no source of the app has these words: " + w for w in unknown_words(folder)]
    if faults:
        sys.exit("\n".join(faults))
    print("The demo has the words, the colours and the data of this app.")


if __name__ == "__main__":
    main(sys.argv[1:])
