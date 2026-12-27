import Foundation
import PreenFilterCore
import Security
import XPC
import os

/// The filter's connection to the root helper, on the helper's service for the filter. It is the only
/// file of the filter that uses XPC; app/Tools/check-sources.sh holds it to that.
/// Everything here runs on `queue`, which is the engine's, so messages keep their order both ways.
final class HelperLink: FilterHelperLine, @unchecked Sendable {
    static let service = "dev.koushamad.preen.helper.network"
    /// The helper's identifier in its signature.
    static let identifier = "dev.koushamad.preen.helper"
    private static let key = "json"

    private let queue: DispatchQueue
    private var connection: xpc_connection_t?
    private var pauses = Pauses()
    private var stopped = false
    private var connected: () -> Void = {}
    private var lost: () -> Void = {}
    private var received: ([UInt8]) -> Void = { _ in }
    private let log = Logger(subsystem: "dev.koushamad.preen.network", category: "helper")

    init(queue: DispatchQueue) { self.queue = queue }

    func start(
        connected: @escaping () -> Void, lost: @escaping () -> Void, received: @escaping ([UInt8]) -> Void
    ) {
        self.connected = connected
        self.lost = lost
        self.received = received
        make()
    }

    func stop() {
        stopped = true
        if let connection { xpc_connection_cancel(connection) }
        connection = nil
    }

    func send(_ message: [UInt8]) {
        guard let connection else { return }
        let object = xpc_dictionary_create(nil, nil, 0)
        message.withUnsafeBytes { bytes in
            if let base = bytes.baseAddress { xpc_dictionary_set_data(object, Self.key, base, bytes.count) }
        }
        xpc_connection_send_message(connection, object)
    }

    private func make() {
        guard !stopped, connection == nil else { return }
        // Without a team the helper cannot be told apart from another program. It will not get one later.
        guard let team = Self.ownTeam() else {
            log.error("no Developer ID signature, so no connection to the helper")
            return
        }
        let requirement = Self.requirement(team: team)
        // The requirement is set before the connection is resumed: nothing is
        // sent to, or read from, a program that does not meet it.
        let made = xpc_connection_create_mach_service(Self.service, queue, UInt64(XPC_CONNECTION_MACH_SERVICE_PRIVILEGED))
        guard xpc_connection_set_peer_code_signing_requirement(made, requirement) == 0 else {
            xpc_connection_cancel(made)
            // Releasing a connection that was never resumed ends the process, so it is kept.
            _ = Unmanaged.passRetained(made as AnyObject)
            log.error("the requirement for the helper was refused")
            return
        }
        xpc_connection_set_event_handler(made) { [weak self] event in
            self?.take(event)
        }
        connection = made
        xpc_connection_resume(made)
        connected()
    }

    private func take(_ event: xpc_object_t) {
        let type = xpc_get_type(event)
        if type == XPC_TYPE_DICTIONARY {
            let bytes = Self.read(event)
            if !bytes.isEmpty { pauses.reset() }
            received(bytes)
        } else if type == XPC_TYPE_ERROR {
            // Only the first error of the connection in use counts: its handler is the only one left.
            guard let ended = connection else { return }
            connection = nil
            xpc_connection_set_event_handler(ended) { _ in }
            xpc_connection_cancel(ended)
            lost()
            let wait = pauses.take()
            log.notice("helper lost, next try in \(wait, privacy: .public) seconds")
            queue.asyncAfter(deadline: .now() + .seconds(wait)) { [weak self] in self?.make() }
        }
    }

    private static func read(_ object: xpc_object_t) -> [UInt8] {
        var length = 0
        let bytes = xpc_dictionary_get_data(object, key, &length)
        return helperBytes(bytes, length: length)
    }

    /// The team of this program's own Developer ID signature, or nil for any other signature.
    private static func ownTeam() -> String? {
        var code: SecCode?
        guard SecCodeCopySelf([], &code) == errSecSuccess, let code else { return nil }
        var staticCode: SecStaticCode?
        guard SecCodeCopyStaticCode(code, [], &staticCode) == errSecSuccess, let staticCode else { return nil }
        var info: CFDictionary?
        guard SecCodeCopySigningInformation(staticCode, SecCSFlags(rawValue: kSecCSSigningInformation), &info) == errSecSuccess,
              let values = info as? [String: Any] else { return nil }
        // Only a team id can go into the requirement text.
        guard let team = values[kSecCodeInfoTeamIdentifier as String] as? String, team.utf8.count == 10,
              team.utf8.allSatisfy({ ($0 >= 65 && $0 <= 90) || ($0 >= 48 && $0 <= 57) }) else { return nil }
        guard let chain = values["certificates"] as? [SecCertificate], chain.count >= 2,
              let leaf = SecCertificateCopySubjectSummary(chain[0]) as String?,
              let authority = SecCertificateCopySubjectSummary(chain[1]) as String?,
              leaf.hasPrefix("Developer ID Application:"),
              authority == "Developer ID Certification Authority" else { return nil }
        return team
    }

    /// The helper's identifier, signed by Apple's Developer ID chain, by this program's team.
    private static func requirement(team: String) -> String {
        "identifier \"\(identifier)\""
            + " and anchor apple generic"
            + " and certificate 1[field.1.2.840.113635.100.6.2.6]"
            + " and certificate leaf[field.1.2.840.113635.100.6.1.13]"
            + " and certificate leaf[subject.OU] = \"\(team)\""
    }
}
