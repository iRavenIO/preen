import Foundation
import Testing
@testable import PreenKit

private final class Seen: @unchecked Sendable {
    private let lock = NSLock()
    private var paths: Set<String> = []
    func add(_ changes: [FolderChange]) { lock.withLock { paths.formUnion(changes.map(\.path)) } }
    func has(_ path: String) -> Bool { lock.withLock { paths.contains(path) } }
}

@MainActor
@Suite struct FolderEventsTests {
    /// The real FSEvents, in a folder of the test's own.
    @Test(.timeLimit(.minutes(1))) func aWrittenFileIsReported() async throws {
        let made = FileManager.default.temporaryDirectory.appendingPathComponent("preen-events-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: made.appendingPathComponent("folder"), withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: made) }
        // The system reports resolved paths.
        let real = try #require(realpath(made.path, nil))
        defer { free(real) }
        let dir = String(cString: real)
        let lone = dir + "/lone.json", inside = dir + "/folder/CLAUDE.md"
        try Data("a".utf8).write(to: URL(fileURLWithPath: lone))
        let seen = Seen()
        let events = FolderEvents(latency: 0.2)
        events.start([dir + "/folder", lone]) { seen.add($0) }
        defer { events.stop() }
        let end = Date().addingTimeInterval(10)
        var i = 0
        while Date() < end, !(seen.has(inside) && seen.has(lone)) {
            i += 1
            try Data("\(i)".utf8).write(to: URL(fileURLWithPath: inside))
            try Data("\(i)".utf8).write(to: URL(fileURLWithPath: lone))
            try await Task.sleep(for: .milliseconds(300))
        }
        #expect(seen.has(inside), "a file in a watched folder")
        #expect(seen.has(lone), "a watched file")
    }
}
