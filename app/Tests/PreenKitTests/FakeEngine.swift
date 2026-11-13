import Foundation
@testable import PreenKit

/// A shell script that stands in for the engine. It reads one request per
/// line, finds `$id` and `$type`, and runs the `case` arms the test gives.
struct FakeEngine {
    let dir: URL
    let script: URL

    static let helloOK = #"""
    hello) printf '{"type":"hello","request_id":"%s","protocol":1,"version":"fake"}\n' "$id";;
    """#

    static let item = #"""
    {"type":"item","request_id":"%s","item":{"id":"i1","path":"/Users/test/Library/Logs/a.log","rule":"cleanup.user-logs","module":"cleanup","group":"user-logs","title":"User logs","risk":"safe","remove":"delete","preselected":true,"size_on_disk":4096,"nominal_size":9,"last_used":null,"partial":false,"blocked":"","blocked_by":""}}
    """#

    static let scanDone = #"""
    {"type":"scan_done","request_id":"%s","session":"s1","state":"finished","notes":[],"groups":[{"id":"user-logs","title":"Logs","rules":["cleanup.user-logs"],"items":1,"size":4096,"selected":1,"selected_size":4096,"state":"ok"}],"free":{"raw":1000,"with_purgeable":2000}}
    """#

    /// - Parameters:
    ///   - prelude: shell run before the request loop.
    ///   - arms: `case` arms, one per request type, using `$id` and `$type`.
    init(prelude: String = "", arms: String) throws {
        dir = FileManager.default.temporaryDirectory.appendingPathComponent("preen-fake-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        script = dir.appendingPathComponent("engine.sh")
        let body = """
        #!/bin/sh
        \(prelude)
        while IFS= read -r line; do
          id=$(printf '%s' "$line" | sed -n 's/.*"request_id":"\\([^"]*\\)".*/\\1/p')
          type=$(printf '%s' "$line" | sed -n 's/.*"type":"\\([^"]*\\)".*/\\1/p')
          case "$type" in
          \(arms)
          esac
        done

        """
        try body.write(to: script, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: script.path)
    }

    func client(grace: Duration = .seconds(5)) -> EngineClient {
        EngineClient(executable: script, grace: grace)
    }

    func cleanup() { try? FileManager.default.removeItem(at: dir) }
}

func collect(_ call: EngineCall) async throws -> [EngineEvent] {
    var out: [EngineEvent] = []
    for try await e in call.events { out.append(e) }
    return out
}
