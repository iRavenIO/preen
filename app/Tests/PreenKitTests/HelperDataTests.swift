import CryptoKit
import Foundation
import Testing
@testable import PreenKit

/// A helper that takes a data file, and notes every message.
private final class DataHelper: HelperClient, @unchecked Sendable {
    private let lock = NSLock()
    private var log: [[String: Any]] = []
    var capabilities = #"["protect","data"]"#
    /// The op that is refused, with its code. `lost` breaks the connection.
    var refuse: [String: String] = [:]
    /// The index of a part that is refused.
    var badPart: Int?

    var messages: [[String: Any]] { lock.withLock { log } }
    var ops: [String] { messages.compactMap { $0["op"] as? String } }
    func ownTeam() -> String? { "AAAAAAAAAA" }

    func send(_ request: HelperRequest, timeout: Duration,
              onEvent: (@Sendable (Data) -> Void)?) async -> Result<HelperReply, HelperFailure> {
        let m = (try? JSONSerialization.jsonObject(with: request.json)) as? [String: Any] ?? [:]
        lock.withLock { log.append(m) }
        let op = m["op"] as? String ?? ""
        var code = refuse[op]
        if op == "data_part", let badPart, m["index"] as? Int == badPart { code = code ?? "bad-request" }
        if code == "lost" { return .failure(.connection("gone")) }
        let reply: String
        if let code {
            reply = #"{"type":"error","code":"\#(code)","message":"m"}"#
        } else {
            reply = switch op {
            case "hello": #"{"type":"hello","capabilities":\#(capabilities)}"#
            case "data_begin": #"{"type":"data_begun","token":"0123456789abcdef0123456789abcdef"}"#
            case "data_part": #"{"type":"data_part","index":0}"#
            case "data_end": #"{"type":"data_installed","kind":"malware","version":7,"loaded":true}"#
            default: #"{"type":"ok"}"#
            }
        }
        return .success(HelperReply(events: [], reply: Data(reply.utf8)))
    }
}

private func file(_ count: Int) throws -> (URL, Data) {
    let data = Data((0..<count).map { UInt8(truncatingIfNeeded: $0 &* 7) })
    let url = FileManager.default.temporaryDirectory.appendingPathComponent("preen-part-\(UUID().uuidString)")
    try data.write(to: url)
    return (url, data)
}

private func problem(_ helper: DataHelper, _ url: URL) async -> HelperDataProblem? {
    do { try await helper.installData(kind: "malware", file: url); return nil } catch { return error as? HelperDataProblem }
}

struct HelperDataTests {
    @Test func theBytesGoInOrderWithTheirSizeAndSum() async throws {
        let (url, data) = try file(32_768 * 2 + 5)
        defer { try? FileManager.default.removeItem(at: url) }
        let helper = DataHelper()
        try await helper.installData(kind: "malware", file: url)
        #expect(helper.ops == ["hello", "data_begin", "data_part", "data_part", "data_part", "data_end"])
        let begin = helper.messages[1]
        #expect(begin["size"] as? Int == data.count)
        #expect(begin["sha256"] as? String == SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined())
        let parts = helper.messages.filter { $0["op"] as? String == "data_part" }
        #expect(parts.compactMap { $0["index"] as? Int } == [0, 1, 2])
        let sent = parts.compactMap { Data(base64Encoded: $0["bytes"] as? String ?? "") }
        #expect(sent.map(\.count) == [32_768, 32_768, 5])
        #expect(sent.reduce(Data(), +) == data)
        // No path goes to the helper, and every id fits.
        for m in helper.messages {
            #expect(!"\(m)".contains(url.lastPathComponent))
            #expect((m["id"] as? String ?? "").count <= 64)
        }
    }

    @Test func nothingIsSentToAHelperWithoutData() async throws {
        let (url, _) = try file(10)
        defer { try? FileManager.default.removeItem(at: url) }
        let helper = DataHelper()
        helper.capabilities = #"["protect"]"#
        #expect(await problem(helper, url) == .unavailable)
        #expect(helper.ops == ["hello"])
    }

    @Test(arguments: [("data_begin", "busy", HelperDataProblem.busy), ("data_begin", "too-large", .refused("too-large")),
                      ("data_end", "bad-signature", .refused("bad-signature")), ("data_end", "lost", .unavailable)])
    func aRefusalOrALostConnectionIsNamed(_ op: String, _ code: String, _ wanted: HelperDataProblem) async throws {
        let (url, _) = try file(10)
        defer { try? FileManager.default.removeItem(at: url) }
        let helper = DataHelper()
        helper.refuse[op] = code
        #expect(await problem(helper, url) == wanted)
        #expect((helper.ops.last == "data_abort") == (op != "data_begin"))
    }

    @Test func aRefusalInTheMiddleStopsAndAborts() async throws {
        let (url, _) = try file(32_768 * 3)
        defer { try? FileManager.default.removeItem(at: url) }
        let helper = DataHelper()
        helper.badPart = 1
        #expect(await problem(helper, url) == .refused("bad-request"))
        #expect(helper.ops == ["hello", "data_begin", "data_part", "data_part", "data_abort"])
    }

    @Test func noHelperIsNotAsked() async throws {
        let helper = DataHelper()
        let sender = HelperDataSender(client: helper, installed: { false })
        await #expect(throws: HelperDataProblem.notInstalled) {
            try await sender.install(kind: "malware", file: URL(fileURLWithPath: "/nonexistent"))
        }
        #expect(helper.ops.isEmpty)
    }
}
