import Foundation

@testable import PreenFilterCore

let second: UInt64 = 1_000_000_000
let teamA = "ABCDE12345"
let teamB = "ZYXWV98765"

func ruleID(_ n: Int) -> String { String(repeating: "0", count: 16 - String(n).count) + String(n) }

func app(
    _ identifier: String = "com.example.app", team: String? = teamA, valid: Bool = true, apple: Bool = false,
    codeID: String = "hash1"
) -> CodeFacts {
    CodeFacts(
        identifier: identifier, team: team, valid: valid, apple: apple, bundleID: identifier, name: "Example",
        codeID: codeID)
}

func flow(
    _ code: CodeFacts? = app(), to address: String = "93.184.216.34", port: UInt16 = 443, proto: FlowProto = .tcp,
    way: FlowWay = .out
) -> FlowFacts {
    FlowFacts(app: code, program: nil, address: parseAddress(address) ?? [], port: port, proto: proto, way: way)
}

func rule(
    _ n: Int, _ action: FilterAction, _ bundleID: String = "com.example.app", team: String? = nil,
    kind: FilterKind = .app, value: String = "", direction: FilterDirection = .both
) -> FilterRule {
    FilterRule(
        id: ruleID(n), action: action, kind: kind, value: value, direction: direction, bundleID: bundleID, team: team)
}

let ownCode = OwnCode(team: teamB, identifiers: ["dev.koushamad.preen"])

final class Line: FilterHelperLine, FlowControl {
    var sent: [String] = []
    var answers: [(UInt64, Bool)] = []
    var ended: [[UInt64]] = []
    var dead: Set<Data> = []

    func send(_ message: [UInt8]) { sent.append(String(decoding: message, as: UTF8.self)) }
    func answer(flow: UInt64, allow: Bool) { answers.append((flow, allow)) }
    func end(flows: [UInt64]) { ended.append(flows) }
    func lives(process: Data) -> Bool { !dead.contains(process) }

    func sent(_ op: String) -> [String] { sent.filter { $0.contains("\"op\":\"\(op)\"") } }
}

func ruleJSON(_ r: FilterRule) -> String {
    let team = r.team.map { ",\"team\":\"\($0)\"" } ?? ""
    return "{\"id\":\"\(r.id)\",\"action\":\"\(r.action.rawValue)\",\"kind\":\"\(r.kind.rawValue)\","
        + "\"value\":\"\(r.value)\",\"direction\":\"\(r.direction.rawValue)\",\"bundle_id\":\"\(r.bundleID)\"\(team)}"
}

func rulesJSON(
    _ rules: [FilterRule], generation: UInt64 = 1, part: Int = 0, last: Bool = true, strict: Bool = false,
    ask: Bool = true
) -> [UInt8] {
    [UInt8](
        ("{\"type\":\"filter_rules\",\"generation\":\(generation),\"part\":\(part),\"last\":\(last),"
            + "\"strict\":\(strict),\"ask\":\(ask),\"rules\":[\(rules.map(ruleJSON).joined(separator: ","))]}").utf8)
}

let present = [UInt8](#"{"type":"filter_present","present":true}"#.utf8)

let helloJSON = [UInt8](
    "{\"type\":\"filter_hello\",\"team\":\"\(teamB)\",\"identifiers\":[\"dev.koushamad.preen\"]}".utf8)
