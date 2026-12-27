#!/usr/bin/env python3
"""Checks the stand-in engine against the client's Swift sources, without building Swift.

It reads the request types and the event types out of app/Sources/PreenKit, sends the engine every
request type and checks each answer against the Swift type that decodes it: the fields that must be
there, the kind of each value, the words of each enum, and no field the type does not know.

PREEN_SOURCES names another PreenKit folder.
"""
import datetime
import io
import json
import os
import pathlib
import re
import subprocess
import sys
import tempfile
import threading
import unittest

HERE = pathlib.Path(__file__).resolve().parent
SOURCES = pathlib.Path(os.environ.get("PREEN_SOURCES", HERE.parent.parent / "Sources" / "PreenKit"))
sys.dont_write_bytecode = True
sys.path.insert(0, str(HERE))
import engine  # noqa: E402

NO_ANSWER = {"cancel", "root_event", "root_reply"}


def read_sources():
    text = "\n".join(p.read_text() for p in sorted(SOURCES.glob("*.swift")))
    text = re.sub(r"/\*.*?\*/", "", text, flags=re.S)
    return re.sub(r"(?m)^\s*//.*$|(?<=[\s{};,)])//[^\"\n]*$", "", text)


def closing(blank, start):
    depth = 0
    for i in range(start, len(blank)):
        depth += {"{": 1, "}": -1}.get(blank[i], 0)
        if depth == 0:
            return i
    return len(blank)


def top_level(body):
    """The body with the inside of every inner block taken out."""
    out, depth = [], 0
    for ch in body:
        if ch == "}":
            depth -= 1
        if depth == 0:
            out.append(ch)
        if ch == "{":
            depth += 1
    return "".join(out)


def without_nested_types(body):
    head = r"\b(?:struct|enum|class)[ \t]+\w+[^{\n=()]*\{"
    while True:
        m = re.search(head, body)
        if not m:
            return body
        body = body[:m.start()] + body[closing(body, m.end() - 1) + 1:]


def declarators(decl):
    """The names of one `let` or `var` line with their kinds. A kind that is not written comes from the default, and
    a name with neither shares the kind of the name after it, as in `var a, b: String`."""
    blank = re.sub(r'"(?:\\.|[^"\\\n])*"', lambda m: '"' + "_" * (len(m.group()) - 2) + '"', decl)
    parts, depth, start = [], 0, 0
    for i, ch in enumerate(blank):
        depth += {"(": 1, "[": 1, "<": 1, ")": -1, "]": -1, ">": -1}.get(ch, 0)
        if ch == "," and depth == 0:
            parts.append(decl[start:i])
            start = i + 1
    parts.append(decl[start:])
    out, shared = [], ""
    for part in reversed(parts):
        m = re.match(r"\s*`?(\w+)`?\s*(?::\s*(\[[^=]*\]\??|[\w.]+\??))?\s*(?:=\s*(.*))?$", part.rstrip())
        if not m:
            continue
        name, kind, default = m.groups()
        if kind:
            shared = kind
        elif default is None:
            kind = shared
        else:
            kind = kind_of_value(default.strip())
        out.append((name, (kind or "").strip(), default is not None))
    return out[::-1]


def kind_of_value(text):
    for pattern, kind in ((r'".*"', "String"), (r"true|false", "Bool"), (r"-?[\d_]+", "Int"), (r"-?\d+\.\d+", "Double")):
        if re.fullmatch(pattern, text):
            return kind
    m = re.fullmatch(r"(\[.*\])\(\)", text) or re.match(r"([A-Z]\w*)(?:\(|\.[a-z])", text)
    return m.group(1) if m else ""


class Types:
    def __init__(self, text):
        blank = re.sub(r'"(?:\\.|[^"\\\n])*"', lambda m: '"' + "_" * (len(m.group()) - 2) + '"', text)
        spans = []
        head = r"\b(struct|enum|class|actor|extension)[ \t]+([\w.]+)(?:<[^>{]*>)?([^{\n=()]*)\{"
        for m in re.finditer(head, blank):
            spans.append((m.start(), closing(blank, m.end() - 1), m.group(1), m.group(2), m.group(3), m.end()))
        self.all = {}
        for start, end, kind, name, inherits, body_start in spans:
            outer = [s[3] for s in spans if s[0] < start and s[1] > end]
            full = ".".join(outer + [name])
            entry = self.all.setdefault(full, {"kind": "", "inherits": "", "bodies": []})
            entry["bodies"].append(text[body_start:end])
            if kind != "extension":
                entry["kind"] = kind
                entry["inherits"] = inherits

    def find(self, name, inside):
        parts = inside.split(".") if inside else []
        for n in range(len(parts), -1, -1):
            full = ".".join(parts[:n] + [name])
            if self.all.get(full, {}).get("kind"):
                return full
        hits = [k for k, v in self.all.items() if v["kind"] and k.split(".")[-1] == name]
        return hits[0] if len(hits) == 1 else None

    def raw_values(self, full):
        words = []
        for body in self.all[full]["bodies"]:
            for line in re.findall(r"(?:^|[{;\n])\s*case\s+([^\n;{}]+)", top_level(body)):
                for part in line.split(","):
                    m = re.match(r'\s*`?(\w+)`?\s*(?:=\s*"([^"]*)")?\s*$', part)
                    if m:
                        words.append(m.group(2) if m.group(2) is not None else m.group(1))
        return words

    def fields(self, full):
        """{wire key: (type, required)} of a struct."""
        entry = self.all[full]
        keys, decoders, props = {}, [], []
        for body in entry["bodies"]:
            for m in re.finditer(r"enum\s+\w*Keys\s*:[^{]*CodingKey[^{]*\{([^}]*)\}", body):
                for line in re.findall(r"case\s+([^\n;]+)", m.group(1)):
                    for part in line.split(","):
                        k = re.match(r'\s*`?(\w+)`?\s*(?:=\s*"([^"]*)")?', part)
                        if k:
                            keys[k.group(1)] = k.group(2) if k.group(2) is not None else k.group(1)
            body = without_nested_types(body)
            blank = re.sub(r'"(?:\\.|[^"\\\n])*"', lambda m: '"' + "_" * (len(m.group()) - 2) + '"', body)
            for m in re.finditer(r"init\(from\s+\w+\s*:[^{]*\{", blank):
                decoders.append(body[m.end():closing(blank, m.end() - 1)])
            for line in re.split(r"[\n;]", top_level(body)):
                m = re.match(r"\s*(?:public |internal )?(?:private\(set\) )?(let|var)\s+(.*)$", line)
                if not m or "{" in m.group(2):
                    continue
                for name, kind, has_default in declarators(m.group(2)):
                    props.append((name, kind, m.group(1) == "let" and has_default))
        types = {name: kind for name, kind, _ in props}
        out = {}
        if not decoders:
            for name, kind, fixed in props:
                if fixed or (keys and name not in keys):
                    continue
                out[keys.get(name, name)] = (kind.rstrip("?"), not kind.endswith("?"))
            return out
        for name, wire in keys.items():
            out[wire] = (types.get(name, "").rstrip("?"), False)
        for body in decoders:
            call = r"(try\??)?\s*\w+\.(decode|decodeIfPresent)\(\s*([\[\]\w.: ]+?)\.self,\s*forKey:\s*\.(\w+)\)"
            for m in re.finditer(call, body):
                wire = keys.get(m.group(4), m.group(4))
                out[wire] = (m.group(3), m.group(2) == "decode" and m.group(1) != "try?")
            for m in re.finditer(r"\w+\.(flag|list|value|time|text|number)\(\s*\.(\w+)", body):
                wire = keys.get(m.group(2), m.group(2))
                out.setdefault(wire, (types.get(m.group(2), "").rstrip("?"), False))
            for m in re.finditer(r"\b([A-Z]\w+)\(from:\s*\w+\)", body):
                inner = self.find(m.group(1), full)
                if inner:
                    out.update(self.fields(inner))
        return out

    def check(self, value, kind, inside, where, faults):
        kind = kind.strip().rstrip("?")
        if not kind:
            return
        pair = re.fullmatch(r"\[\s*(\w+)\s*:\s*(.+)\]", kind)
        if pair:
            if not isinstance(value, dict):
                return faults.append(where + " is not an object")
            for k, v in value.items():
                self.check(v, pair.group(2), inside, where + "." + k, faults)
            return
        if kind.startswith("["):
            if not isinstance(value, list):
                return faults.append(where + " is not a list")
            for n, v in enumerate(value):
                self.check(v, kind[1:-1], inside, "%s[%d]" % (where, n), faults)
            return
        integer = isinstance(value, int) and not isinstance(value, bool)
        simple = {
            "String": isinstance(value, str), "Bool": isinstance(value, bool),
            "Double": integer or isinstance(value, float), "Int": integer, "Int32": integer, "Int64": integer,
            "UInt64": integer and value >= 0, "UInt16": integer and 0 <= value < 65536,
            "UInt8": integer and 0 <= value < 256, "Date": integer or isinstance(value, (str, float)),
        }
        if kind in simple:
            if not simple[kind]:
                faults.append("%s is not a %s: %r" % (where, kind, value))
            return
        full = self.find(kind, inside)
        if not full:
            return faults.append("%s: no Swift type %s" % (where, kind))
        if self.all[full]["kind"] == "enum":
            if value not in self.raw_values(full):
                faults.append("%s: %r is not a case of %s" % (where, value, full))
            return
        self.check_object(value, full, where, faults)

    def check_object(self, value, full, where, faults, envelope=()):
        if not isinstance(value, dict):
            return faults.append(where + " is not an object")
        fields = self.fields(full)
        for wire, (kind, required) in fields.items():
            if wire not in value or value[wire] is None:
                if required:
                    faults.append("%s.%s is missing (%s)" % (where, wire, full))
                continue
            self.check(value[wire], kind, full, where + "." + wire, faults)
        for extra in sorted(set(value) - set(fields) - set(envelope)):
            faults.append("%s.%s is unknown to %s" % (where, extra, full))


TEXT = read_sources()
TYPES = Types(TEXT)


def request_types():
    body = re.search(r"public var type: String \{\s*switch self \{(.*?)\n        \}", TEXT, re.S).group(1)
    names = set(re.findall(r'"([a-z_]+)"', body)) - {"agentlog_"}
    names |= {"agentlog_" + w for w in TYPES.raw_values(TYPES.find("AgentControlAction", ""))}
    return names


def event_types():
    body = re.search(r"switch env\.type \{(.*?)\n        default:", TEXT, re.S).group(1)
    out = {}
    for names, rest in re.findall(r'case ((?:"\w+"(?:, )?)+)(?: where [^:]+)?:(.*?)(?=\n\s*case "|\Z)', body, re.S):
        found = re.search(r"decoder\.decode\((\w+)\.self", rest)
        for name in re.findall(r"\w+", names):
            # `quit_done` has two forms; the one without an app key is read last and kept.
            if found:
                out[name] = found.group(1)
    return out


def fields_of(kind):
    """The fields a client would send with one request."""
    return {
        "scan": {"modules": ["cleanup", "applications"]}, "net_live": {"after": 0}, "agentlog_session": {"session": "s-1"},
        "agentlog_step": {"id": "a-2"}, "net_shapes": {"codes": ["DE"]}, "geo_search": {"query": "ger"},
        "wifi_forget": {"ids": ["w-0"]}, "snapshots_delete": {"ids": ["snap-0"]},
    }.get(kind, {})


class Session:
    def __init__(self, state="full"):
        self.out = io.StringIO()
        self.engine = engine.Engine(state, out=self.out, delay=0)

    def ask(self, kind, rid="1", **fields):
        start = self.out.tell()
        self.engine.handle(json.dumps({"type": kind, "request_id": rid, **fields}))
        return [json.loads(line) for line in self.out.getvalue()[start:].splitlines()]


class EngineTests(unittest.TestCase):
    def assert_fits(self, events):
        kinds = event_types()
        faults = []
        for ev in events:
            self.assertIn(ev["type"], kinds, "the client has no event " + ev["type"])
            full = TYPES.find(kinds[ev["type"]], "")
            envelope = ["type", "request_id"]
            if ev["type"] == "node":
                envelope.append("node")
            TYPES.check_object(ev, full, ev["type"], faults, envelope)
        self.assertEqual([], sorted(set(faults))[:40])

    def test_reads_the_sources(self):
        self.assertGreater(len(request_types()), 90)
        self.assertGreater(len(event_types()), 90)
        self.assertIn("bundle_id", TYPES.fields("MemoryRow"))
        self.assertTrue(TYPES.fields("WifiList") and TYPES.fields("StepBody")["step"])

    def test_every_request_is_answered_and_fits(self):
        for state in engine.STATES:
            if state == "slow":
                continue
            session = Session(state)
            session.ask("hello")
            for kind in sorted(request_types()):
                with self.subTest(state=state, request=kind):
                    events = session.ask(kind, **fields_of(kind))
                    if kind in NO_ANSWER:
                        self.assertEqual([], events)
                        continue
                    self.assertTrue(events, "no answer")
                    self.assertNotIn("unknown-request", [e.get("code") for e in events])
                    self.assert_fits(events)

    def test_scan_plan_run(self):
        for state in ("full", "long", "empty"):
            session = Session(state)
            session.ask("hello")
            for scan in ({"overview": True}, {"modules": ["files"]}, {"modules": ["applications"]},
                         {"overview": True, "only": ["startup"], "base": "x"}):
                events = session.ask("scan", **scan)
                self.assert_fits(events)
                done = events[-1]
                self.assertEqual("scan_done", done["type"])
                ids = [e["item"]["id"] for e in events if e["type"] == "item"][:3]
                extra = {"startup": {"rows": ["start-6"]}} if scan.get("overview") else {}
                plan = session.ask("plan", session=done["session"], items=ids, confirmed={}, **extra)
                self.assert_fits(plan)
                for dry in (True, False):
                    run = session.ask("execute", plan=plan[0]["plan"], dry_run=dry)
                    self.assert_fits(run)
                    self.assertEqual("run_done", run[-1]["type"])

    def test_protection_plan_and_run(self):
        session = Session()
        session.ask("protect_scan")
        self.assert_fits(session.ask("protect_plan", picks=["threat-1"], keeps=[]))
        self.assert_fits(session.ask("protect_execute", plan="x", dry_run=True))

    def test_protection_runs_what_was_planned(self):
        session = Session()
        session.ask("protect_scan")
        items = session.ask("protect_plan", picks=["threat-1", "threat-2"], keeps=[])[0]["items"]
        run = session.ask("protect_execute", plan="x", dry_run=True)
        self.assertEqual([i["finding_id"] for i in items], [e["finding_id"] for e in run[:-1]])
        self.assertEqual((len(items), sum(i["size"] for i in items)), (run[-1]["done"], run[-1]["bytes"]))

    def test_one_source_of_numbers(self):
        session = Session()
        events = session.ask("scan", overview=True)
        items = [e["item"] for e in events if e["type"] == "item"]
        summary = events[-1]["overview"]["summary"]
        ticked = sum(i["size_on_disk"] for i in items if i["preselected"])
        self.assertEqual(ticked, summary["storage"]["ready"]["size"])
        self.assertEqual(ticked, sum(g["selected_size"] for g in events[-1]["groups"]))
        self.assertAlmostEqual(18.5, ticked / engine.GB, delta=0.1)
        for app in summary["apps"]["unused"]:
            mine = [i["size_on_disk"] for i in items if i["app_key"] == app["app_key"]]
            self.assertEqual(sum(mine), app["size"])
        self.assertEqual(summary["startup"]["rows"], len(session.ask("startup")[0]["rows"]))

    def test_the_data_of_the_pages(self):
        session = Session()
        live = session.ask("net_live", after=0)[0]
        self.assertEqual((15, 3), (len(live["events"]), len(live["blocked"])))
        self.assertEqual([], session.ask("net_live", after=live["seq"])[0]["events"])
        self.assertGreater(len(session.ask("net_map")[0]["land"]), 100)
        self.assertEqual(1, len(session.ask("net_shapes", codes=["DE"])[0]["shapes"]))
        self.assertEqual(20, len(session.ask("fw_log")[0]["requests"]))
        self.assertEqual(4, len(session.ask("agentlog_activity")[0]["agents"]))
        self.assertEqual(8, len(session.ask("agentlog_sessions")[0]["sessions"]))
        lanes = session.ask("agentlog_lanes")[0]["lanes"]
        self.assertEqual(8, len(lanes))
        self.assertEqual(60, sum(len(lane["marks"]) for lane in lanes))
        self.assertEqual(5, len(session.ask("agentlog_files")[0]["files"]))
        self.assertEqual(5, len([e for e in session.ask("agents_scan") if e["type"] == "agents_file"]))
        self.assertEqual(3, len(session.ask("protect_quarantine")[0]["entries"]))

    def test_apps_can_be_uninstalled(self):
        items = [e["item"] for e in Session().ask("scan", modules=["applications"]) if e["type"] == "item"]
        bundles = [i for i in items if i["part"] == "bundle"]
        self.assertEqual(len(engine.APPS), len(bundles))
        self.assertTrue(all(i["last_used"] for i in bundles))
        self.assertGreater(len({i["last_used"][:10] for i in bundles}), 5)
        self.assertEqual(1, len([i for i in bundles if i.get("needs_helper")]))
        running = [i for i in bundles if i["blocked"] == "owner-running"]
        self.assertEqual([("app", True)], [(i["owner_kind"], i["owner_quittable"]) for i in running])
        free = [i for i in bundles if i["app_default"] and not i["blocked"] and not i["partial"]]
        self.assertEqual(len(engine.APPS) - 2, len(free))
        self.assertEqual(2, len([i for i in items if i["group"] == "leftovers"]))

    def test_startup_words_the_app_knows(self):
        rows = Session().ask("startup")[0]["rows"]
        for row in rows:
            self.assertIn(row["kind"], ("agent", "daemon", "app-service", "login-helper"))
            self.assertIn(row["enabled"], ("on", "off"))
            self.assertIn(row["running"], ("yes", "no"))
            self.assertEqual(("you", "user", ""), (row["change"], row["scope"], row["why_not"]))
        self.assertEqual({"on", "off"}, {r["enabled"] for r in rows})
        self.assertIn("yes", {r["running"] for r in rows})
        broken = [r for r in rows if r["broken"]]
        self.assertEqual(2, len(broken))
        self.assertTrue(all("remove" in r["actions"] for r in broken))

    def test_each_step_reports_its_own_numbers(self):
        events = Session().ask("scan", overview=True)
        storage = {e["step"]: e["figures"]["storage"]["ready"] for e in events
                   if e["type"] == "step" and e["state"] == "done" and "storage" in e["figures"]}
        self.assertEqual(4, len(storage))
        self.assertEqual(4, len({(v["items"], v["size"]) for v in storage.values()}))
        ready = events[-1]["overview"]["summary"]["storage"]["ready"]
        self.assertEqual(ready["items"], sum(v["items"] for v in storage.values()))
        self.assertEqual(ready["size"], sum(v["size"] for v in storage.values()))
        sizes = [e["bytes"] for e in events if e["type"] == "progress"]
        self.assertEqual(sorted(sizes), sizes)
        self.assertEqual((0, ready["size"]), (sizes[0], sizes[-1]))

    def test_large_files(self):
        with tempfile.TemporaryDirectory() as root:
            home = os.path.join(os.path.realpath(root), "preen-look-home.test")
            os.mkdir(home)
            old, os.environ["HOME"] = os.environ.get("HOME", ""), home
            try:
                session = Session()
                ask = lambda **f: session.ask("scan", modules=["files"], **f)
                items = [e["item"] for e in ask(folder=home) if e["type"] == "item"]
                large = [i for i in items if i["group"] == "large-old"]
                self.assertEqual(14, len(large))
                self.assertTrue(all(i["path"].startswith(home + "/") for i in items))
                self.assertGreater(len({i["path"].rsplit(".", 1)[-1] for i in large}), 8)
                events = ask(folder=home, duplicates=True, sizes=True)
                self.assert_fits(events)
                copies = [e["item"] for e in events if e["type"] == "item" and e["item"]["group"] == "duplicates"]
                self.assertEqual(4, len({i["dup_group"] for i in copies}))
                self.assertEqual(4, len([i for i in copies if i["dup_keep"]]))
                nodes = {e["id"]: e for e in events if e["type"] == "node"}
                for node in nodes.values():
                    inside = [n["size"] for n in nodes.values() if n["parent"] == node["id"]]
                    if inside:
                        self.assertEqual(node["size"], sum(inside))
                events = ask(folder=home, images=True)
                self.assert_fits(events)
                pictures = [e["item"] for e in events if e["type"] == "item"]
                self.assertEqual(8, len(pictures))
                for p in pictures:
                    st = os.stat(p["path"])
                    self.assertEqual((st.st_ino, st.st_size, st.st_ctime_ns),
                                     tuple(p["file_id"][k] for k in ("inode", "size", "ctime_ns")))
            finally:
                os.environ["HOME"] = old
        self.assertEqual([], engine.picture_items("/Users/someone", "/Users/someone"))

    def test_failed_pages(self):
        session = Session("failed")
        self.assertEqual("agentlog_state", session.ask("agentlog_state")[0]["type"])
        for kind in ("memory", "startup", "fw_list", "agentlog_activity"):
            self.assertEqual("error", session.ask(kind)[0]["type"])
        for scan in ({"modules": ["cleanup"]}, {"modules": ["files"]}):
            events = session.ask("scan", **scan)
            self.assertEqual(("progress", "error"), (events[0]["type"], events[-1]["type"]))
        events = session.ask("scan", overview=True)
        self.assert_fits(events)
        states = {e["step"]: e["state"] for e in events if e["type"] == "step"}
        self.assertEqual("failed", states["developer"])
        self.assertEqual("done", states["cleanup"])

    def test_unknown_request(self):
        events = Session().ask("make_coffee")
        self.assertEqual("unknown-request", events[0]["code"])
        self.assert_fits(events)

    def test_states(self):
        self.assertEqual("internal", Session("failed").ask("memory")[0]["code"])
        self.assertEqual("hello", Session("failed").ask("hello")[0]["type"])
        self.assertEqual([], Session("empty").ask("memory")[0]["rows"])
        long = Session("long").ask("memory")[0]["rows"][0]
        self.assertIn(engine.LONG, long["name"])

    def test_built_in_kinds_are_those_of_the_makefile(self):
        text = (HERE.parents[2] / "Makefile").read_text()
        kinds = re.search(r"^BUILT_IN := (.+)$", text, re.M)[1].split()
        self.assertEqual(sorted(kinds), sorted(engine.BUILT_IN))
        self.assertEqual([], [k for k in engine.FROM_SERVER if k in kinds])

    def test_slow_scan_goes_on_until_cancelled(self):
        with tempfile.TemporaryDirectory() as folder:
            copy = pathlib.Path(folder, "preen")
            copy.write_bytes((HERE / "engine.py").read_bytes())
            pathlib.Path(folder, "world.json").write_bytes((HERE / "world.json").read_bytes())
            pathlib.Path(folder, "state").write_text("slow\n")
            p = subprocess.Popen([sys.executable, "-I", str(copy), "serve"], stdin=subprocess.PIPE,
                                 stdout=subprocess.PIPE, text=True, env={"HOME": folder})
            timer = threading.Timer(0, lambda: None)
            try:
                def put(**line):
                    p.stdin.write(json.dumps(line) + "\n")
                    p.stdin.flush()

                def until(rid, kind):
                    while True:
                        ev = json.loads(p.stdout.readline())
                        if (ev["request_id"], ev["type"]) == (rid, kind):
                            return ev

                # A cancel that is not obeyed would keep the progress coming for ever: the killed process
                # ends the reading, and reading an empty line fails the test.
                timer = threading.Timer(20, p.kill)
                timer.start()
                put(type="hello", request_id="1")
                put(type="scan", request_id="2", modules=["cleanup"])
                put(type="memory", request_id="m")
                for _ in range(3):
                    until("2", "progress")
                put(type="cancel", request_id="3", target="2")
                self.assertEqual("cancelled", until("2", "scan_done")["state"])
                put(type="cancel", request_id="4", target="m")
                self.assertEqual("cancelled", until("m", "error")["code"])
                put(type="scan", request_id="5", overview=True)
                until("5", "progress")
                put(type="cancel", request_id="6", target="5")
                self.assertEqual("cancelled", until("5", "scan_done")["state"])
                p.stdin.close()
                p.wait(timeout=10)
                self.assertIn("handshake state=slow", pathlib.Path(folder, "demo.log").read_text())
            finally:
                timer.cancel()
                if p.poll() is None:
                    p.kill()
                p.stdout.close()


if __name__ == "__main__":
    unittest.main()
