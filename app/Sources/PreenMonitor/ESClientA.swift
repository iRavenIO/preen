import Darwin
import EndpointSecurity
import PreenMonitorCore
import os

/// A retained message and its client, to answer later from another thread.
private struct HeldMessage: @unchecked Sendable {
    let client: OpaquePointer
    let message: UnsafePointer<es_message_t>

    /// Called exactly once.
    func answer(_ allow: Bool) {
        _ = es_respond_auth_result(client, message, allow ? ES_AUTH_RESULT_ALLOW : ES_AUTH_RESULT_DENY, false)
        es_release_message(message)
    }
}

/// Programs and changed files.
struct ESClientA {
    private let client: OpaquePointer

    static func make(engine: MonitorEngine, log: Logger) -> Result<ESClientA, ClientFailure> {
        var made: OpaquePointer?
        let result = es_new_client(&made) { client, message in
            ESClientA.handle(client, message, engine)
        }
        log.log("client A: \(ESFacts.name(result), privacy: .public)")
        guard result == ES_NEW_CLIENT_RESULT_SUCCESS, let made else { return .failure(ESFacts.failure(result)) }

        if !ESClientA.muteSelf(made) { log.error("client A: own process not muted") }

        let events = [
            ES_EVENT_TYPE_AUTH_EXEC, ES_EVENT_TYPE_NOTIFY_CLOSE, ES_EVENT_TYPE_NOTIFY_RENAME,
            ES_EVENT_TYPE_NOTIFY_UNLINK, ES_EVENT_TYPE_NOTIFY_CLONE,
            ES_EVENT_TYPE_NOTIFY_LINK,
        ]
        guard es_subscribe(made, events, UInt32(events.count)) == ES_RETURN_SUCCESS else {
            log.error("client A: subscribe failed")
            _ = es_delete_client(made)
            return .failure(.other)
        }
        return .success(ESClientA(client: made))
    }

    private static func muteSelf(_ client: OpaquePointer) -> Bool {
        var token = audit_token_t()
        var count = mach_msg_type_number_t(MemoryLayout<audit_token_t>.size / MemoryLayout<natural_t>.size)
        let status = withUnsafeMutablePointer(to: &token) {
            $0.withMemoryRebound(to: integer_t.self, capacity: Int(count)) {
                task_info(mach_task_self_, task_flavor_t(TASK_AUDIT_TOKEN), $0, &count)
            }
        }
        return status == KERN_SUCCESS && es_mute_process(client, &token) == ES_RETURN_SUCCESS
    }

    private static func handle(
        _ client: OpaquePointer, _ message: UnsafePointer<es_message_t>, _ engine: MonitorEngine
    ) {
        if message.pointee.version >= 2 {
            engine.sequence(eventType: message.pointee.event_type.rawValue, number: message.pointee.seq_num)
        }
        switch message.pointee.event_type {
        case ES_EVENT_TYPE_AUTH_EXEC:
            programStart(client, message, engine)
        case ES_EVENT_TYPE_NOTIFY_CLOSE:
            guard
                closeMayHaveChanged(
                    modified: message.pointee.event.close.modified, messageVersion: message.pointee.version,
                    mappedWritable: message.pointee.event.close.was_mapped_writable)
            else { return }
            let file = message.pointee.event.close.target
            changed(ESFacts.path(file), ESFacts.identity(file), .closedAfterWrite, engine)
        case ES_EVENT_TYPE_NOTIFY_RENAME:
            movedIn(message, engine)
        case ES_EVENT_TYPE_NOTIFY_CLONE:
            let event = message.pointee.event.clone
            changed(ESFacts.path(in: event.target_dir, name: event.target_name), nil, .movedIn, engine)
        case ES_EVENT_TYPE_NOTIFY_UNLINK:
            let target = message.pointee.event.unlink.target
            engine.fileRemoved(
                file: ESFacts.identity(target), path: ESFacts.path(target),
                links: UInt64(target.pointee.stat.st_nlink))
        case ES_EVENT_TYPE_NOTIFY_LINK:
            let event = message.pointee.event.link
            guard let path = ESFacts.path(in: event.target_dir, name: event.target_filename) else {
                return engine.eventsMissed(1)
            }
            engine.linked(path: path, file: ESFacts.identity(event.source))
        default:
            break
        }
    }

    private static func programStart(
        _ client: OpaquePointer, _ message: UnsafePointer<es_message_t>, _ engine: MonitorEngine
    ) {
        let start = ESFacts.programStart(message)
        es_retain_message(message)
        let held = HeldMessage(client: client, message: message)
        engine.programStart(
            facts: start.facts, path: start.path, scriptPath: start.scriptPath,
            deadlineNanoseconds: ESFacts.nanoseconds(message.pointee.deadline)
        ) { held.answer($0) }
    }

    private static func movedIn(_ message: UnsafePointer<es_message_t>, _ engine: MonitorEngine) {
        let event = message.pointee.event.rename
        var path: String?
        switch event.destination_type {
        case ES_DESTINATION_TYPE_EXISTING_FILE:
            path = ESFacts.path(event.destination.existing_file)
        case ES_DESTINATION_TYPE_NEW_PATH:
            path = ESFacts.path(in: event.destination.new_path.dir, name: event.destination.new_path.filename)
        default:
            return
        }
        let old = ESFacts.path(event.source)
        if event.source.pointee.stat.st_mode & S_IFMT == S_IFDIR {
            if let old, let path {
                engine.folderMoved(from: old, to: path)
            } else {
                engine.eventsMissed(1)
            }
        }
        changed(path, ESFacts.identity(event.source), .movedIn, engine, from: old)
    }

    private static func changed(
        _ path: String?, _ file: FileIdentity?, _ kind: ChangeKind, _ engine: MonitorEngine, from: String? = nil
    ) {
        guard let path else { return engine.eventsMissed(1) }
        engine.fileChanged(path: path, file: file, kind: kind, from: from)
    }
}
