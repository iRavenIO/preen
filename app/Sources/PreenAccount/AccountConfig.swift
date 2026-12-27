import Foundation
import Odin
import PreenKit

/// One server, ready to sign in to: the address, the client and the space.
struct AccountConfig: Sendable, Equatable {
    /// Where a sign-in through a provider comes back to.
    static let redirect = URL(string: "dev.koushamad.preen:/callback")!

    var address: URL
    var client: String
    /// Empty: an account and no data.
    var space: String

    /// The account and, with a space, the files of the server. Nil when the library takes none of it.
    func make(store: PreferenceStore) -> (service: AccountService, source: DataSource?)? {
        guard let odin = try? Self.client(address, client, NamedStore.keychain, space: space) else { return nil }
        let source = space.isEmpty ? nil : (try? OdinData(odin, space: space))
        return (OdinAccount(odin, store: store, tokens: NamedStore.keychain), source)
    }

    /// Facts only: no trace and no content leaves the Mac. An answer is small; a
    /// file is streamed to the disk and is not bound by the limit.
    static func client(_ url: URL, _ id: String, _ tokens: any TokenStore, space: String = "spc",
                       web: any WebSignIn = SystemWebSignIn()) throws -> OdinClient {
        try OdinClient(baseURL: url, clientId: id, redirectURL: redirect,
                       scopes: space.isEmpty ? [] : ["muninn.user"],
                       maxAnswerBytes: DataSources.maxIndex, capture: .facts, tokenStore: tokens, webSignIn: web)
    }
}
