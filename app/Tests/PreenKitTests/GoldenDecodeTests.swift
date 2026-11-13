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
    #expect(e["plan"] as? String == "p" && e["dry_run"] as? Bool == true)
    let i = try obj(.ignore(op: .add, module: "cleanup", path: "/x"))
    #expect(i["op"] as? String == "add" && i["module"] as? String == "cleanup" && i["path"] as? String == "/x")
    let c = try obj(.cancel(target: "2"))
    #expect(c["target"] as? String == "2")
    let s = try obj(.scan(modules: ["cleanup"]))
    #expect(s["modules"] as? [String] == ["cleanup"])
}
