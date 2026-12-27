import EndpointSecurity
import PreenMonitorCore
import os

/// Held files only: macOS sends opens of the listed paths and no others.
/// Any failure leaves the monitor running without holds.
final class ESClientB: @unchecked Sendable {
    // Set once in init. The calls that take it are safe from any thread.
    private let client: OpaquePointer

    private init(client: OpaquePointer) { self.client = client }

    static func make(engine: MonitorEngine, log: Logger) -> Result<ESClientB, ClientFailure> {
        var made: OpaquePointer?
        let result = es_new_client(&made) { client, message in
            ESClientB.handle(client, message, engine)
        }
        log.log("client B: \(ESFacts.name(result), privacy: .public)")
        guard result == ES_NEW_CLIENT_RESULT_SUCCESS, let made else { return .failure(ESFacts.failure(result)) }

        // The order matters: clear the default target mutes, invert, then subscribe.
        let events = [ES_EVENT_TYPE_AUTH_OPEN]
        guard es_unmute_all_target_paths(made) == ES_RETURN_SUCCESS,
            es_invert_muting(made, ES_MUTE_INVERSION_TYPE_TARGET_PATH) == ES_RETURN_SUCCESS,
            es_subscribe(made, events, UInt32(events.count)) == ES_RETURN_SUCCESS
        else {
            log.error("client B: setup failed, no holds")
            _ = es_delete_client(made)
            return .failure(.other)
        }
        return .success(ESClientB(client: made))
    }

    func hold(path: String) -> Bool {
        guard Self.usable(path) else { return false }
        return es_mute_path(client, path, ES_MUTE_PATH_TYPE_TARGET_LITERAL) == ES_RETURN_SUCCESS
    }

    @discardableResult
    func release(path: String) -> Bool {
        guard Self.usable(path) else { return false }
        return es_unmute_path(client, path, ES_MUTE_PATH_TYPE_TARGET_LITERAL) == ES_RETURN_SUCCESS
    }

    // A zero byte would cut the C string short and name another file.
    private static func usable(_ path: String) -> Bool {
        !path.isEmpty && !path.utf8.contains(0)
    }

    private static func handle(
        _ client: OpaquePointer, _ message: UnsafePointer<es_message_t>, _ engine: MonitorEngine
    ) {
        guard message.pointee.event_type == ES_EVENT_TYPE_AUTH_OPEN else { return }
        if message.pointee.version >= 2 {
            engine.sequence(eventType: message.pointee.event_type.rawValue, number: message.pointee.seq_num)
        }
        let process = message.pointee.process
        let isPreen = engine.isPreen(
            teamID: ESFacts.string(process.pointee.team_id),
            signingID: ESFacts.string(process.pointee.signing_id), signatureValid: ESFacts.signatureValid(process))
        let file = message.pointee.event.open.file
        let allow = engine.openHeld(
            file: ESFacts.identity(file), path: ESFacts.path(file), openerIsPreen: isPreen)
        _ = es_respond_flags_result(client, message, allow ? UInt32.max : 0, false)
    }
}
