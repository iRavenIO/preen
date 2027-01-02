import CryptoKit
import Foundation

/// A new data file for the parts that run as root, over the helper's
/// `data_begin`, `data_part`, `data_end` and `data_abort` ("New data files" in
/// `core/helper/README.md`). The bytes go, never a path. The helper checks them.

extension HelperClient {
    /// The most bytes of one part, as the helper says.
    public static var dataPartSize: Int { 32_768 }

    /// Whether `hello` lists `data`.
    public func takesData(_ capability: String = "data") async -> Bool {
        let hello = try? await ask(["op": "hello"], id: "data-" + UUID().uuidString, expect: "hello", timeout: .seconds(10))
        return (hello?["capabilities"] as? [String])?.contains(capability) == true
    }

    /// Sends one file. Only when `hello` lists `data`. Throws `HelperDataProblem`.
    /// `not-newer` is thrown as a refusal too: the helper has the data.
    public func installData(kind: String, file: URL) async throws {
        try await send(kind: kind, file: file, needs: "data", ends: "data_installed", within: .seconds(300))
    }

    /// Sends the package of a newer Preen. It returns when the helper has checked it; the install follows, and the
    /// package of the release ends and opens Preen.
    public func installPreen(file: URL) async throws {
        try await send(kind: "preen", file: file, needs: "self-update", ends: "preen_updating", within: .seconds(1200))
    }

    private func send(kind: String, file: URL, needs: String, ends: String, within: Duration) async throws {
        let id = "data-" + UUID().uuidString
        let hello = try await ask(["op": "hello"], id: id + "-h", expect: "hello", timeout: .seconds(10))
        guard (hello["capabilities"] as? [String])?.contains(needs) == true else { throw HelperDataProblem.unavailable }

        let (size, sum) = try DataSum.of(file)
        let begun = try await ask(["op": "data_begin", "kind": kind, "size": size, "sha256": sum],
                                  id: id + "-b", expect: "data_begun", timeout: .seconds(30))
        guard let token = begun["token"] as? String else { throw HelperDataProblem.unavailable }
        do {
            let handle = try FileHandle(forReadingFrom: file)
            defer { try? handle.close() }
            var index = 0
            while let part = try handle.read(upToCount: Self.dataPartSize), !part.isEmpty {
                try Task.checkCancellation()
                _ = try await ask(["op": "data_part", "token": token, "index": index, "bytes": part.base64EncodedString()],
                                  id: id + "-\(index)", expect: "data_part", timeout: .seconds(30))
                index += 1
            }
            _ = try await ask(["op": "data_end", "token": token], id: id + "-e", expect: ends, timeout: within)
        } catch {
            _ = try? await ask(["op": "data_abort", "token": token], id: id + "-a", expect: "ok", timeout: .seconds(10))
            throw error as? HelperDataProblem ?? HelperDataProblem.unavailable
        }
    }

    private func ask(_ fields: [String: Any], id: String, expect: String,
                     timeout: Duration) async throws -> [String: Any] {
        var object = fields
        object["id"] = id
        guard let json = try? JSONSerialization.data(withJSONObject: object, options: [.sortedKeys, .withoutEscapingSlashes])
        else { throw HelperDataProblem.unavailable }
        guard case .success(let reply) = await send(HelperRequest(id: id, json: json), timeout: timeout, onEvent: nil),
              let answer = (try? JSONSerialization.jsonObject(with: reply.reply)) as? [String: Any]
        else { throw HelperDataProblem.unavailable }
        if answer["type"] as? String == "error" {
            let code = answer["code"] as? String ?? ""
            throw code == "busy" ? HelperDataProblem.busy : HelperDataProblem.refused(code)
        }
        guard answer["type"] as? String == expect else { throw HelperDataProblem.unavailable }
        return answer
    }
}

/// The size and SHA-256 of a file.
enum DataSum {
    static func of(_ file: URL) throws -> (Int64, String) {
        do {
            let handle = try FileHandle(forReadingFrom: file)
            defer { try? handle.close() }
            var hash = SHA256()
            var size: Int64 = 0
            while let part = try handle.read(upToCount: 32_768), !part.isEmpty {
                hash.update(data: part)
                size += Int64(part.count)
            }
            return (size, hash.finalize().map { String(format: "%02x", $0) }.joined())
        } catch {
            throw HelperDataProblem.unavailable
        }
    }
}

/// The helper of this Mac. `installed` is false when there is none to ask.
public struct HelperDataSender: HelperDataInstalling {
    private let client: HelperClient
    private let installed: @MainActor @Sendable () -> Bool
    public init(client: HelperClient, installed: @escaping @MainActor @Sendable () -> Bool) {
        self.client = client; self.installed = installed
    }

    public func ready() async -> Bool {
        guard await installed() else { return false }
        return await client.takesData()
    }

    public func install(kind: String, file: URL) async throws {
        guard await installed() else { throw HelperDataProblem.notInstalled }
        try await client.installData(kind: kind, file: file)
    }
}

/// Updates Preen itself through the helper. `usable` is false when there is none, or one of another version.
public struct HelperPreenInstaller: PreenInstalling {
    private let client: HelperClient
    private let usable: @MainActor @Sendable () -> Bool
    public init(client: HelperClient, usable: @escaping @MainActor @Sendable () -> Bool) {
        self.client = client; self.usable = usable
    }

    public func ready() async -> Bool {
        guard await usable() else { return false }
        return await client.takesData("self-update")
    }

    public func install(_ file: URL) async throws { try await client.installPreen(file: file) }
}
