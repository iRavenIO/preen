import Foundation
import Testing

@testable import PreenFilterCore

// The files core/helper/testdata/filter_*.jsonl tie both sides of the wire: the helper's test makes
// one and reads the other, these tests do the reverse.
private func wireLines(_ name: String, from file: String = #filePath) throws -> [[UInt8]] {
    var dir = URL(fileURLWithPath: file)
    repeat { dir.deleteLastPathComponent() }
    while dir.path != "/" && !FileManager.default.fileExists(atPath: dir.appendingPathComponent("core/helper/testdata").path)
    let text = try String(contentsOf: dir.appendingPathComponent("core/helper/testdata/\(name)"), encoding: .utf8)
    return text.split(separator: "\n").map { [UInt8]($0.utf8) }
}

@Test func theFilterReadsWhatTheHelperSends() throws {
    let messages = try wireLines("filter_from_helper.jsonl").map { FilterHelperMessage.decode($0) }
    try #require(messages.count == 11)
    guard case .hello(let own)? = messages[0], case .rules(let part)? = messages[1],
        case .recordsOK(let batch)? = messages[2], case .error(let code, _, nil)? = messages[3],
        case .rules(let strict)? = messages[4]
    else {
        Issue.record("\(messages)")
        return
    }
    #expect(own.identifiers.contains("dev.koushamad.preen.network"))
    #expect(part.generation == 1 && part.part == 0 && part.last && !part.strict && !part.ask)
    #expect(part.rules.count == 8)
    #expect(FilterRules(part.rules) != nil)
    #expect(batch == 9 && code == "bad-request")
    #expect(strict.generation == 2 && strict.strict && !strict.ask && strict.rules.isEmpty)
    #expect(messages[5] == .present(true))
    #expect(messages[6] == .answer(question: 3, allow: true))
    #expect(messages[7] == .error(code: "failed", message: "the question is open already", question: 4))
    #expect(messages[8] == .cuts(CutsPart(revision: 0, part: 0, last: true, procs: [])))
    #expect(
        messages[9]
            == .cuts(
                CutsPart(
                    revision: 1, part: 0, last: true,
                    procs: [CutProc(pid: 100, version: 1), CutProc(pid: 101, version: 2)])))
    #expect(messages[10] == .cutAnswer(id: 1, CutProc(pid: 100, version: 1), cut: true))
}

@Test func theFilterWritesWhatTheHelperReads() throws {
    let facts: [UInt8] = [0x20, 0x01, 0x0d, 0xb8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1]
    let lines = try wireLines("filter_from_filter.jsonl")
    try #require(lines.count == 8)
    #expect(FilterRequest.hello(build: "200").encoded() == lines[0])
    #expect(FilterRequest.state(.on, rules: 0).encoded() == lines[1])
    #expect(FilterRequest.state(.fault, rules: 7).encoded() == lines[2])
    let question = Question(
        id: 3, name: "App", bundleID: "com.example.app", team: "ABCDE12345", host: "example.com", address: facts,
        port: 443, canAlways: true, way: .out)
    #expect(FilterRequest.ask(question).encoded() == lines[3])
    #expect(FilterRequest.askEnd(3).encoded() == lines[4])
    #expect(FilterRequest.cutsReady.encoded() == lines[6])
    #expect(FilterRequest.cutCheck(id: 1, CutProc(pid: 100, version: 1)).encoded() == lines[7])

    let code = CodeFacts(
        identifier: "com.example.app", team: "ABCDE12345", valid: true, bundleID: "com.example.app", name: "App",
        codeID: "a")
    let full = FlowRecord(
        FlowFacts(app: code, program: nil, address: [192, 0, 2, 1], host: "example.com", port: 443),
        blocked: true, by: "0000000000000001", time: 1_700_000_000, bytesIn: 10, bytesOut: 20)
    let bare = FlowRecord(
        FlowFacts(app: nil, program: nil, address: facts, port: 0, proto: .other, way: .inbound),
        blocked: false, by: nil, time: 0)
    #expect(FilterRequest.records(RecordBatch(id: 1, records: [full, bare], dropped: 2)).encoded() == lines[5])
}
