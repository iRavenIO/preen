import Foundation
import PreenKit

/// Reads `<address>/app.json`: at most 4 KiB, 15 s in all, no redirect to another host.
/// No cookie and no cache go with it, and the headers name no version and no language of this Mac.
enum ServerFactsFetch {
    static let time: TimeInterval = 15

    private final class SameHost: NSObject, URLSessionTaskDelegate, Sendable {
        func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                        newRequest request: URLRequest) async -> URLRequest? {
            guard let from = task.originalRequest?.url, let to = request.url,
                  to.host()?.lowercased() == from.host()?.lowercased(), to.port == from.port,
                  to.scheme?.lowercased() == from.scheme?.lowercased() else { return nil }
            return request
        }
    }

    static func fetch(_ address: URL, time: TimeInterval = time) async throws -> ServerFacts {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.timeoutIntervalForRequest = time
        configuration.timeoutIntervalForResource = time
        configuration.httpCookieStorage = nil
        configuration.urlCache = nil
        // Else the request names the app's build, the system's versions and the person's languages.
        configuration.httpAdditionalHeaders = ["User-Agent": "Preen", "Accept-Language": "en"]
        let session = URLSession(configuration: configuration)
        defer { session.invalidateAndCancel() }
        let (bytes, response) = try await session.bytes(from: address.appendingPathComponent("app.json"),
                                                        delegate: SameHost())
        let status = (response as? HTTPURLResponse)?.statusCode
        guard status == 200 else { throw status == 404 ? ServerFactsProblem.missing : ServerFactsProblem.unreadable }
        var data = Data()
        for try await byte in bytes {
            data.append(byte)
            guard data.count <= ServerFacts.maxSize else { throw ServerFactsProblem.unreadable }
        }
        guard let facts = ServerFacts.parse(data) else { throw ServerFactsProblem.unreadable }
        return facts
    }
}
