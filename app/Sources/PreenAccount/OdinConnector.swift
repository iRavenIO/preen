import Foundation
import Odin
import PreenKit

/// The network side of `ServerModel`.
public struct OdinConnector: ServerConnector {
    private let store: PreferenceStore

    public init(store: PreferenceStore) { self.store = store }

    public func facts(_ address: URL) async throws -> ServerFacts {
        try await ServerFactsFetch.fetch(address)
    }

    public func release(_ address: URL, client: String) async -> Bool {
        await ReleaseStore.release(address, client: client, from: KeychainStore.shared)
    }

    @MainActor public func account(_ address: URL, facts: ServerFacts) -> (service: AccountService, source: DataSource?)? {
        AccountConfig(address: address, client: facts.client, space: facts.space).make(store: store)
    }
}
