import Foundation
import PreenMonitorCore
import Security
import XPC
import os

/// The monitor's connection to the root helper, on the helper's service for the
/// monitor. It is the only file of the monitor that uses XPC and the
/// code-signing calls; app/Tools/check-sources.sh holds it to them. One object
/// is one connection: the link makes a new one after a loss.
final class HelperConnection: HelperChannel, @unchecked Sendable {
    static let service = "dev.koushamad.preen.helper.monitor"
    /// The helper's identifier in its signature.
    static let identifier = "dev.koushamad.preen.helper"
    private static let key = "json"
    private static let maxBytes = 65_536

    private let queue = DispatchQueue(label: "dev.koushamad.preen.monitor.connection", qos: .userInteractive)
    // Set once in init. Nil when nothing may be sent: the calls on it are safe from any thread.
    private let connection: xpc_connection_t?

    init(onMessage: @escaping @Sendable ([UInt8]) -> Void, onClosed: @escaping @Sendable () -> Void) {
        // Without a team the helper cannot be told apart from another program.
        guard let team = Self.ownTeam() else {
            connection = nil
            queue.async { onClosed() }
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
            connection = nil
            queue.async { onClosed() }
            return
        }
        let ended = OSAllocatedUnfairLock(initialState: false)
        xpc_connection_set_event_handler(made) { event in
            let type = xpc_get_type(event)
            if type == XPC_TYPE_DICTIONARY {
                // A push that cannot be read is told as an empty one, which the link takes as a broken line.
                onMessage(Self.read(event) ?? [])
            } else if type == XPC_TYPE_ERROR {
                let first = ended.withLock { done in
                    defer { done = true }
                    return !done
                }
                if first { onClosed() }
            }
        }
        xpc_connection_resume(made)
        connection = made
    }

    func send(_ message: [UInt8], reply: @escaping @Sendable ([UInt8]?) -> Void) {
        guard let connection else {
            queue.async { reply(nil) }
            return
        }
        let object = xpc_dictionary_create(nil, nil, 0)
        message.withUnsafeBytes { bytes in
            if let base = bytes.baseAddress { xpc_dictionary_set_data(object, Self.key, base, bytes.count) }
        }
        // The system calls this once, with an error when no reply will come.
        xpc_connection_send_message_with_reply(connection, object, queue) { answer in
            reply(Self.read(answer))
        }
    }

    func cancel() {
        if let connection { xpc_connection_cancel(connection) }
    }

    /// The bytes of a message, or nil when it is no dictionary or its data is missing or out of bounds.
    private static func read(_ object: xpc_object_t) -> [UInt8]? {
        guard xpc_get_type(object) == XPC_TYPE_DICTIONARY else { return nil }
        var length = 0
        guard let bytes = xpc_dictionary_get_data(object, key, &length), length >= 1, length <= maxBytes
        else { return nil }
        return [UInt8](UnsafeRawBufferPointer(start: bytes, count: length))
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
