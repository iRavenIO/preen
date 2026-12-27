import Foundation
import Odin
import PreenKit

/// The files of the shared space, reading only. Nothing about this Mac goes with
/// a request but the name of the file.
public struct OdinData: DataSource {
    /// The longest each may take in all, and the longest silence of a download.
    static let fileTime = Duration.seconds(900)
    static let indexTime = Duration.seconds(30)
    static let silence = Duration.seconds(60)

    private let files: SpaceFiles
    private let large: SpaceFiles
    private let fileTime: Duration
    private let indexTime: Duration

    init(_ odin: OdinClient, space: String, fileTime: Duration = Self.fileTime,
         indexTime: Duration = Self.indexTime) throws {
        files = try odin.withTimeout(indexTime).space(space).files
        // For a stream the library's limit is the silence between two pieces.
        large = try odin.withTimeout(Self.silence).space(space).files
        self.fileTime = fileTime
        self.indexTime = indexTime
    }

    public func index() async throws -> Data {
        let files = files
        let data = try await mapped {
            try await Self.within(indexTime) { try await files.read("index.json").data }
        }
        guard data.count <= DataSources.maxIndex else { throw DataFetchProblem.tooLarge }
        return data
    }

    /// The library writes the file beside its place and moves it there when the
    /// checksum agrees. Preen writes nothing itself; it watches the folder and
    /// stops the download when a file there grows above `size`, or when it takes
    /// too long. The folder is Preen's own and empty before each file.
    public func fetch(file: String, size: Int64, to: URL) async throws {
        let folder = to.deletingLastPathComponent(), large = large
        try await mapped {
            try await Self.within(fileTime) {
                try await withThrowingTaskGroup(of: Void.self) { group in
                    group.addTask { _ = try await large.download(file, to: to) }
                    group.addTask {
                        while try Self.largest(in: folder) <= size {
                            try await Task.sleep(for: .milliseconds(50))
                        }
                        throw DataFetchProblem.tooLarge
                    }
                    defer { group.cancelAll() }
                    try await group.next()
                }
            }
        }
        guard try Self.largest(in: folder) <= size else { throw DataFetchProblem.tooLarge }
    }

    /// `work`, ended after `limit` in all.
    private static func within<T: Sendable>(_ limit: Duration,
                                            _ work: @escaping @Sendable () async throws -> T) async throws -> T {
        try await withThrowingTaskGroup(of: T.self) { group in
            group.addTask(operation: work)
            group.addTask {
                try await Task.sleep(for: limit)
                throw DataFetchProblem.tooSlow
            }
            defer { group.cancelAll() }
            guard let first = try await group.next() else { throw CancellationError() }
            return first
        }
    }

    /// The size of the largest file. It throws when the folder or a file cannot be read, so that the limit
    /// never falls away.
    static func largest(in folder: URL) throws -> Int64 {
        var most: Int64 = 0
        for name in try FileManager.default.contentsOfDirectory(atPath: folder.path) {
            do {
                let about = try FileManager.default.attributesOfItem(atPath: folder.appendingPathComponent(name).path)
                most = max(most, about[.size] as? Int64 ?? 0)
            } catch CocoaError.fileReadNoSuchFile {
                // Moved to its place since the folder was listed.
            }
        }
        return most
    }

    private func mapped<T>(_ work: () async throws -> T) async throws -> T {
        do { return try await work() } catch let error as OdinError {
            if error.reason == .answerTooLarge { throw DataFetchProblem.tooLarge }
            if error.status == 404 { throw DataFetchProblem.notThere }
            throw OdinAccount.problem(error)
        }
    }
}
