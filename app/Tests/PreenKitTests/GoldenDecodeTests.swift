import Foundation
import Testing
@testable import PreenKit

private func repoRoot(from file: String = #filePath) -> URL? {
    var dir = URL(fileURLWithPath: file).deletingLastPathComponent()
    for _ in 0..<10 {
        if FileManager.default.fileExists(atPath: dir.appendingPathComponent("core/serve/testdata").path) { return dir }
        dir.deleteLastPathComponent()
    }
    return nil
}

private func fill(_ line: String) -> String {
    var s = line
    s = s.replacingOccurrences(of: "\"$SIZE\"", with: "4096")
    s = s.replacingOccurrences(of: "\"$DATE\"", with: "\"2026-11-13T10:00:00Z\"")
    s = s.replacingOccurrences(of: "$HOME", with: "/Users/test")
    s = s.replacingOccurrences(of: "$PLAN", with: "3f9a1c0de2b45a67")
    s = s.replacingOccurrences(of: "$SESSION", with: "9b8c7d6e5f4a3b21")
    var out = ""
    var rest = Substring(s)
    while let r = rest.range(of: "$ITEM[") {
        out += rest[..<r.lowerBound]
        rest = rest[r.upperBound...]
        let digits = rest.prefix { $0.isNumber }
        rest = rest.dropFirst(digits.count + 1)  // digits and "]"
        out += "a1b2c3d4e5f6000\(digits)"
    }
    return out + rest
}

@Test func everyRecordedEventDecodes() throws {
    let root = try #require(repoRoot(), "repo root not found")
    let dir = root.appendingPathComponent("core/serve/testdata")
    let files = try FileManager.default.contentsOfDirectory(atPath: dir.path)
        .filter { $0.hasSuffix(".out.jsonl") }.sorted()
    #expect(files.count >= 8)
    var total = 0
    var types = Set<String>()
    for f in files {
        let text = try String(contentsOf: dir.appendingPathComponent(f), encoding: .utf8)
        for line in text.split(separator: "\n") where !line.isEmpty {
            let data = Data(fill(String(line)).utf8)
            let ev = try EngineEvent.decode(line: data)
            if case .unknown(let t, _) = ev { Issue.record("\(f): unknown type \(t)") }
            if case .item(let i) = ev {
                #expect(i.item.sizeOnDisk == 4096)
                #expect(i.item.lastUsed == "2026-11-13T10:00:00Z")
            }
            if case .scanDone(let s) = ev { #expect(s.free.raw == 1000 && !s.session.isEmpty) }
            if case .runDone(let r) = ev { #expect(r.summary.freedBytes == 4096 || r.summary.dryRun || r.summary.freedBytes == 0) }
            types.insert(String(describing: ev).prefix { $0 != "(" }.description)
            total += 1
        }
    }
    #expect(total > 30)
    for t in ["hello", "item", "scanDone", "planReady", "result", "runDone", "ignore", "error"] {
        #expect(types.contains(t), "no recorded \(t) event")
    }
}

@Test func decodingToleratesUnknownAndMissingFields() throws {
    let hello = #"{"type":"hello","request_id":"1","protocol":1,"version":"x","future":{"a":1}}"#
    guard case .hello(let h) = try EngineEvent.decode(line: Data(hello.utf8)) else { Issue.record("not hello"); return }
    #expect(h.modules == nil)

    let rich = #"{"type":"hello","request_id":"1","protocol":1,"version":"x","modules":[{"id":"cleanup","title":"Cleanup","summary":"s","groups":[{"id":"g","title":"G"}],"icon":"x"}]}"#
    guard case .hello(let h2) = try EngineEvent.decode(line: Data(rich.utf8)) else { return }
    #expect(h2.modules?.first?.groups.first?.title == "G")

    let scan = #"{"type":"scan_done","request_id":"2","session":"s","state":"finished","groups":[{"id":"g","title":"Title","state":"ok","extra":1}]}"#
    guard case .scanDone(let s) = try EngineEvent.decode(line: Data(scan.utf8)) else { return }
    #expect(s.groups[0].title == "Title" && s.notes.isEmpty && s.free == FreeBody())

    let status = #"{"type":"status","request_id":"3","version":"1.0","full_disk_access":"denied","locations":[{"id":"mail","title":"Mail","state":"not readable"}]}"#
    guard case .status(let st) = try EngineEvent.decode(line: Data(status.utf8)) else { Issue.record("not status"); return }
    #expect(st.fullDiskAccess == "denied" && st.locations[0].state == "not readable")
    #expect(EngineEvent.status(st).isTerminal)

    let odd = #"{"type":"brand_new","request_id":"9"}"#
    #expect(try EngineEvent.decode(line: Data(odd.utf8)) == .unknown(type: "brand_new", requestID: "9"))
}

@Test func requestsEncodeWithProtocolFieldNames() throws {
    func obj(_ r: EngineRequest) throws -> [String: Any] {
        try #require(try JSONSerialization.jsonObject(with: r.encoded(id: "7")) as? [String: Any])
    }
    let h = try obj(.hello(protocolVersion: 1))
    #expect(h["type"] as? String == "hello" && h["protocol"] as? Int == 1 && h["request_id"] as? String == "7")
    let p = try obj(.plan(session: "s", items: ["a", "b"], confirmed: ["a": true]))
    #expect(p["session"] as? String == "s" && p["items"] as? [String] == ["a", "b"])
    #expect((p["confirmed"] as? [String: Bool]) == ["a": true])
    let e = try obj(.execute(plan: "p", dryRun: true))
    #expect(e["plan"] as? String == "p")
    // A JSON boolean, not 1 or "true": checked on the text itself.
    let dryText = String(decoding: try EngineRequest.execute(plan: "p", dryRun: true).encoded(id: "7"), as: UTF8.self)
    let realText = String(decoding: try EngineRequest.execute(plan: "p", dryRun: false).encoded(id: "7"), as: UTF8.self)
    #expect(dryText.contains(#""dry_run":true"#), "\(dryText)")
    #expect(realText.contains(#""dry_run":false"#), "\(realText)")
    let i = try obj(.ignore(op: .add, module: "cleanup", path: "/x"))
    #expect(i["op"] as? String == "add" && i["module"] as? String == "cleanup" && i["path"] as? String == "/x")
    let c = try obj(.cancel(target: "2"))
    #expect(c["target"] as? String == "2")
    let s = try obj(.scan(modules: ["cleanup"]))
    #expect(s["modules"] as? [String] == ["cleanup"])
}

@Test func runDoneDecodesFreeSpaceAndError() throws {
    let real = #"{"type":"run_done","request_id":"4","summary":{"deleted":1,"trashed":0,"skipped":0,"failed":1,"freed_bytes":4096,"trashed_bytes":0,"dry_run":false},"error":{"code":"io","message":"disk gone"},"free_before":{"raw":1000},"free_after":{"raw":5096}}"#
    guard case .runDone(let r) = try EngineEvent.decode(line: Data(real.utf8)) else { Issue.record("not run_done"); return }
    #expect(r.error == ErrorBody(code: "io", message: "disk gone"))
    #expect(r.freeBefore == FreeBody(raw: 1000) && r.freeBefore?.withPurgeable == nil)
    #expect(r.freeAfter?.raw == 5096 && r.freeAfter?.withPurgeable == nil)
    #expect(EngineEvent.runDone(r).isTerminal)

    let dry = #"{"type":"run_done","request_id":"5","summary":{"deleted":1,"dry_run":true}}"#
    guard case .runDone(let d) = try EngineEvent.decode(line: Data(dry.utf8)) else { Issue.record("not run_done"); return }
    #expect(d.error == nil && d.freeBefore == nil && d.freeAfter == nil && d.summary.dryRun)

    // The scan's free space keeps its purgeable figure.
    let scan = #"{"type":"scan_done","request_id":"2","session":"s","state":"finished","free":{"raw":1,"with_purgeable":2}}"#
    guard case .scanDone(let s) = try EngineEvent.decode(line: Data(scan.utf8)) else { return }
    #expect(s.free == FreeBody(raw: 1, withPurgeable: 2))
}

@Test func partThreeFieldsDecodeAndAreOptional() throws {
    let item = #"{"type":"item","request_id":"2","item":{"id":"a","remove":"command","command":["--no-cache","simctl","delete","U"],"label":"Old iPhone","size_from_tool":true,"tool_refuses":true}}"#
    guard case .item(let i) = try EngineEvent.decode(line: Data(item.utf8)) else { Issue.record("not item"); return }
    #expect(i.item.command == ["--no-cache", "simctl", "delete", "U"] && i.item.label == "Old iPhone")
    #expect(i.item.sizeFromTool && i.item.toolRefuses)

    let old = #"{"type":"item","request_id":"2","item":{"id":"a","remove":"trash"}}"#
    guard case .item(let o) = try EngineEvent.decode(line: Data(old.utf8)) else { Issue.record("not item"); return }
    #expect(o.item.command == nil && o.item.label == "" && !o.item.sizeFromTool && !o.item.toolRefuses)

    let scan = #"{"type":"scan_done","request_id":"2","session":"s","state":"finished","notes":[{"rule":"r","path":"p","reason":"tool-failed","detail":"exit 1","bytes":7},{"rule":"r","reason":"link"}]}"#
    guard case .scanDone(let s) = try EngineEvent.decode(line: Data(scan.utf8)) else { Issue.record("not scan_done"); return }
    #expect(s.notes[0].detail == "exit 1" && s.notes[0].bytes == 7 && s.notes[1].detail == "" && s.notes[1].bytes == 0)

    let result = #"{"type":"result","request_id":"4","item":"a","state":"failed","reason":"command-failed","detail":"exit status 1; the item is still there"}"#
    guard case .result(let r) = try EngineEvent.decode(line: Data(result.utf8)) else { Issue.record("not result"); return }
    #expect(r.detail == "exit status 1; the item is still there")

    let roots = #"{"type":"roots","request_id":"5","module":"developer","paths":["/Users/t/Code"],"future":1}"#
    let ev = try EngineEvent.decode(line: Data(roots.utf8))
    guard case .roots(let rr) = ev else { Issue.record("not roots"); return }
    #expect(rr.module == "developer" && rr.paths == ["/Users/t/Code"] && ev.isTerminal && ev.requestID == "5")
    guard case .roots(let bare) = try EngineEvent.decode(line: Data(#"{"type":"roots"}"#.utf8)) else { return }
    #expect(bare.paths.isEmpty && bare.module == "")
}

@Test func theApplicationsRecordingDecodesWithItsAppFields() throws {
    let root = try #require(repoRoot(), "repo root not found")
    let url = root.appendingPathComponent("core/serve/testdata/apps.out.jsonl")
    let text = try String(contentsOf: url, encoding: .utf8)
    var items: [ItemBody] = []
    var groups: [GroupBody] = []
    for line in text.split(separator: "\n") where !line.isEmpty {
        switch try EngineEvent.decode(line: Data(fill(String(line)).utf8)) {
        case .item(let i): items.append(i.item)
        case .scanDone(let s): groups = s.groups
        case .unknown(let t, _): Issue.record("unknown type \(t)")
        default: break
        }
    }
    #expect(items.count == 6)
    #expect(items.allSatisfy { $0.module == "applications" && !$0.preselected && $0.remove == "trash" })
    let parts = Set(items.map(\.part))
    #expect(parts == ["bundle", "support", "caches", "scripts"])
    #expect(Set(items.map(\.match)).isSuperset(of: ["bundle", "id", "name"]))
    #expect(items.filter(\.appDefault).count == 3)
    #expect(items.filter { !$0.appKey.isEmpty }.count == 4 && items.filter { $0.group == "leftovers" }.allSatisfy { $0.appKey.isEmpty })
    #expect(groups.map(\.id) == ["installed-apps", "leftovers"])
    // The hello of the recording lists the engine's capabilities.
    guard case .hello(let h) = try EngineEvent.decode(line: Data(try #require(text.split(separator: "\n").first).utf8)) else {
        Issue.record("the first line is not hello"); return
    }
    #expect(h.capabilities.contains("memory"))
}

@Test func theMemoryRecordingsDecodeWithTheirFields() throws {
    let root = try #require(repoRoot(), "repo root not found")
    let dir = root.appendingPathComponent("core/serve/testdata/memory")
    let files = try FileManager.default.contentsOfDirectory(atPath: dir.path)
        .filter { $0.hasSuffix(".out.jsonl") }.sorted()
    #expect(files.count == 7)
    var events: [EngineEvent] = []
    for f in files {
        let text = try String(contentsOf: dir.appendingPathComponent(f), encoding: .utf8)
        for line in text.split(separator: "\n") where !line.isEmpty {
            let ev = try EngineEvent.decode(line: Data(fill(String(line)).utf8))
            if case .unknown(let t, _) = ev { Issue.record("\(f): unknown type \(t)") }
            events.append(ev)
        }
    }
    for ev in events {
        if case .hello(let h) = ev { #expect(h.capabilities.contains("memory")) }
    }
    let snapshots = events.compactMap { if case .memory(let m) = $0 { m } else { nil } }
    #expect(snapshots.count == 5)
    let first = try #require(snapshots.first)
    #expect(first.snapshot == "$SNAP" && first.taken == "2026-11-13T10:00:00Z" && first.unread == 3)
    #expect(first.stats.installed == 17_179_869_184 && first.stats.pressure == "normal" && first.stats.swapTotal == 2_147_483_648)
    #expect(first.rows.map(\.name) == ["Notes", "Other", "Finder", "Terminal", "preen-engine", "Agent", "lone"])
    #expect(first.rows[0].id == "/Applications/Notes.app" && first.rows[0].bundleID == "org.example.notes")
    #expect(first.rows[0].quittable && first.rows[0].whyNot == "" && first.rows[0].footprint == 419_430_400)
    #expect(first.rows.dropFirst(2).map(\.whyNot) == ["system", "preen", "preen", "background", "not-an-app"])
    #expect(first.rows[4].bundleID == "" && first.rows[4].id == "pid:180")

    let quits = events.compactMap { if case .quitDone(let q) = $0 { q } else { nil } }
    #expect(Set(quits.map(\.state)) == ["quit", "still-running", "gone", "refused"])
    let done = try #require(quits.first { $0.state == "quit" && !$0.force })
    #expect(done.before?.free == 360_448_000 && done.after?.free == 376_832_000 && done.bundleID == "org.example.notes")
    let forced = try #require(quits.first { $0.force && $0.state == "quit" })
    #expect(forced.name == "Other")
    let refused = quits.filter { $0.state == "refused" }
    #expect(refused.map(\.reason).contains("force-not-allowed") && refused.map(\.reason).contains("changed"))
    #expect(refused.allSatisfy { $0.before == nil && $0.after == nil })

    let frees = events.compactMap { if case .freeDone(let f) = $0 { f } else { nil } }
    #expect(frees.map(\.state).sorted() == ["done", "refused"])
    #expect(frees.first { $0.reason == "needs-root" }?.exit == -1)
    #expect(frees.first { $0.state == "done" }?.after?.free == 360_448_000)

    let errors = events.compactMap { if case .error(let e) = $0 { e } else { nil } }
    #expect(Set(errors.map(\.code)) == ["unknown-snapshot", "unknown-row", "bad-request"])
    for ev in events { if case .memory = ev { #expect(ev.isTerminal) }; if case .quitDone = ev { #expect(ev.isTerminal) } }
}

@Test func theStartupRecordingsDecodeWithTheirFields() throws {
    let root = try #require(repoRoot(), "repo root not found")
    let dir = root.appendingPathComponent("core/serve/testdata/startup")
    let files = try FileManager.default.contentsOfDirectory(atPath: dir.path)
        .filter { $0.hasSuffix(".out.jsonl") }.sorted()
    #expect(files.count == 9)
    func read(_ f: String) throws -> [EngineEvent] {
        let text = try String(contentsOf: dir.appendingPathComponent(f), encoding: .utf8)
        let t = text.replacingOccurrences(of: "\"$SNAP\"", with: "\"snap1\"")
            .replacingOccurrences(of: "\"$DATE\"", with: "\"2026-11-15T10:00:00Z\"")
            .replacingOccurrences(of: "$HOME", with: "/Users/test")
            .replacingOccurrences(of: "$SYS", with: "")
            .replacingOccurrences(of: "$UID", with: "501")
        return try t.split(separator: "\n").filter { !$0.isEmpty }.map {
            let ev = try EngineEvent.decode(line: Data($0.utf8))
            if case .unknown(let t, _) = ev { Issue.record("\(f): unknown type \(t)") }
            return ev
        }
    }
    var all: [EngineEvent] = []
    for f in files where f != "nohello.out.jsonl" { all += try read(f) }

    // The hello of a recording offers startup.
    for ev in all { if case .hello(let h) = ev { #expect(h.capabilities.contains("startup")) } }

    let lists = all.compactMap { if case .startup(let s) = $0 { s } else { nil } }
    #expect(lists.count >= 12)
    let list = try #require(try read("list.out.jsonl").compactMap { if case .startup(let s) = $0 { s } else { nil } }.first)
    #expect(list.snapshot == "snap1" && list.taken == "2026-11-15T10:00:00Z" && list.rows.map(\.id) == ["r1", "r2", "r3", "r4", "r5"])
    let r1 = list.rows[0], r2 = list.rows[1], r3 = list.rows[2], r5 = list.rows[4]
    #expect(r1.label == "com.apple.thing" && r1.whyNot == "apple" && r1.locks == ["apple"] && r1.change == "you")
    #expect(r2.label == "com.example.alpha" && r2.enabled == "on" && r2.running == "yes" && r2.pid == 812)
    #expect(r2.program == "/usr/local/bin/tool" && r2.programState == "present" && r2.starts == ["at load"])
    #expect(r2.kind == "agent" && r2.scope == "user" && r2.whyNot == "" && !r2.broken)
    #expect(r3.enabled == "off" && r3.loaded == "no" && r3.running == "no")
    #expect(r5.kind == "daemon" && r5.scope == "system" && r5.change == "administrator")
    #expect(list.notes.appleJobsKnown && list.notes.appleJobs == 0 && list.notes.staleOverridesKnown)
    #expect(list.notes.openAtLogin.contains("System Settings"))
    #expect(StartupText.notes(list.notes).count == 3)
    // What the window offers follows from the engine's own fields.
    #expect(StartupText.control(r1) == .locked("apple"))
    #expect(StartupText.control(r2) == .person(toggle: .disable, remove: true))
    #expect(StartupText.control(r3) == .person(toggle: .enable, remove: true))
    #expect(StartupText.control(r5) == .administrator(command: "sudo preen root disable-daemon com.example.daemon", action: .disable))

    let dones = all.compactMap { if case .startupDone(let d) = $0 { d } else { nil } }
    #expect(Set(dones.map(\.state)) == ["done", "refused"])
    let off = try #require(dones.first { $0.action == "disable" && $0.state == "done" && !$0.dryRun })
    #expect(off.enabled == "off" && off.loaded == "no" && off.runs.count == 2 && off.runs.allSatisfy { $0.exit == 0 })
    #expect(off.label == "com.example.alpha" && off.program == "/usr/local/bin/tool")
    let dry = dones.filter { $0.dryRun && $0.reason.isEmpty }
    #expect(dry.count == 3 && dry.allSatisfy { $0.state == "done" && $0.would.count == 3 && $0.runs.isEmpty })
    let removed = try #require(dones.first { $0.action == "remove" && !$0.dryRun })
    #expect(removed.trashedTo == "/Users/test/.Trash/com.example.gamma.plist" && removed.detail.contains("Trash"))
    let refused = dones.filter { $0.state == "refused" }
    #expect(Set(refused.map(\.reason)) == ["apple", "not-offered", "changed"])
    #expect(refused.allSatisfy { $0.enabled == "" && $0.runs.isEmpty })
    #expect(refused.filter(StartupText.isOutOfDate).count == 2)
    for r in refused { #expect(StartupText.reason(r.reason) != r.reason) }
    #expect(StartupText.outcome(off, name: "Alpha") == "Alpha is switched off.")

    let errors = try read("errors.out.jsonl").compactMap { if case .error(let e) = $0 { e } else { nil } }
    #expect(errors.map(\.code) == ["unknown-snapshot", "unknown-row", "bad-request", "bad-request", "bad-request",
                                    "bad-request", "bad-request", "bad-request"])
    for ev in all { if case .startup = ev { #expect(ev.isTerminal) }; if case .startupDone = ev { #expect(ev.isTerminal) } }

    // Before hello, the engine answers both requests with an error.
    let early = try String(contentsOf: dir.appendingPathComponent("nohello.out.jsonl"), encoding: .utf8)
    let earlyEvents = try early.split(separator: "\n").map { try EngineEvent.decode(line: Data($0.utf8)) }
    #expect(earlyEvents.count == 2)
    for ev in earlyEvents { if case .error(let e) = ev { #expect(e.code == "hello-required") } else { Issue.record("not an error") } }
}

@Test func everyReasonTheWindowWordsIsAReasonOfTheEngine() throws {
    let root = try #require(repoRoot(), "repo root not found")
    let text = try String(contentsOf: root.appendingPathComponent("core/serve/testdata/startup-reasons.txt"), encoding: .utf8)
    let known = Set(text.split(separator: "\n").map(String.init))
    #expect(!known.isEmpty)
    for code in StartupText.lockCodes + StartupText.answerCodes {
        #expect(known.contains(code), "\(code) is not in startup-reasons.txt")
        #expect(StartupText.reason(code) != code, "\(code) has no words in the window")
    }
    for code in StartupText.lockCodes { #expect(StartupText.lock(code) != code) }
}
