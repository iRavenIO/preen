import Foundation
import Odin

/// The store of the accounts in use. It remembers the names asked for, so that
/// a locked Keychain is seen before a sign-out, without a call to the server.
final class NamedStore: TokenStore, @unchecked Sendable {
    static let keychain = NamedStore(KeychainStore.shared)

    private let inner: any TokenStore
    private let lock = NSLock()
    private var names: Set<String> = []

    init(_ inner: any TokenStore) { self.inner = inner }

    /// Throws when the store cannot be read.
    func check() throws {
        for name in lock.withLock({ names }) { _ = try inner.read(name) }
    }

    func read(_ name: String) throws -> Secret? {
        _ = lock.withLock { names.insert(name) }
        return try inner.read(name)
    }
    func write(_ value: Secret, as name: String) throws { try inner.write(value, as: name) }
    func remove(_ name: String) throws { try inner.remove(name) }
}

/// Releases the session of an earlier server or client. The library's sign-out
/// removes the entry first and then revokes it, so only the removal is waited
/// for. A new instance each time: the library then reads the entry anew.
final class ReleaseStore: TokenStore, @unchecked Sendable {
    private let inner: any TokenStore
    private let gone: @Sendable () -> Void
    private let lock = NSLock()
    private var wasRead = false
    private var wasRemoved = false

    private init(_ inner: any TokenStore, gone: @escaping @Sendable () -> Void) {
        self.inner = inner
        self.gone = gone
    }

    /// True when nothing of the session is left on this Mac. The revoke goes on
    /// by itself, within the library's time limit, and its failure is not shown.
    static func release(_ address: URL, client: String, from inner: any TokenStore) async -> Bool {
        let (results, out) = AsyncStream<Bool>.makeStream()
        let store = ReleaseStore(inner) { out.yield(true) }
        guard let odin = try? AccountConfig.client(address, client, store, space: "") else { return false }
        Task {
            do {
                _ = try await odin.auth.signOut()
                out.yield(true)
            } catch {
                out.yield(store.lock.withLock { store.wasRemoved })
            }
        }
        for await result in results { return result }
        return false
    }

    func read(_ name: String) throws -> Secret? {
        let value = try inner.read(name)
        lock.withLock { wasRead = true }
        return value
    }
    func write(_ value: Secret, as name: String) throws { try inner.write(value, as: name) }
    /// An entry that was never read is kept: it could not be revoked.
    func remove(_ name: String) throws {
        guard lock.withLock({ wasRead }) else { throw CocoaError(.fileReadNoPermission) }
        try inner.remove(name)
        lock.withLock { wasRemoved = true }
        gone()
    }
}
