import Darwin
import EndpointSecurity
import PreenMonitorCore
import os

/// What followed programs do, from a client of its own that only listens. It answers nothing, so it can never
/// delay a program. It reads nothing until the helper can follow, and takes file events only while something is followed.
final class ESFollow: @unchecked Sendable {
    // Set once in init. The calls that take it are safe from any thread.
    private let client: OpaquePointer
    private let queue = DispatchQueue(label: "monitor.follow")
    private let follower: Follower
    // Used on `queue` only: a subscription failed, and only `listen` may say again that it hears.
    private var broken = false
    private let failed: @Sendable () -> Void

    private static let processes = [ES_EVENT_TYPE_NOTIFY_EXEC, ES_EVENT_TYPE_NOTIFY_FORK, ES_EVENT_TYPE_NOTIFY_EXIT]
    private static let files = [
        ES_EVENT_TYPE_NOTIFY_CREATE, ES_EVENT_TYPE_NOTIFY_CLOSE, ES_EVENT_TYPE_NOTIFY_RENAME,
        ES_EVENT_TYPE_NOTIFY_UNLINK, ES_EVENT_TYPE_NOTIFY_CLONE, ES_EVENT_TYPE_NOTIFY_LINK,
        ES_EVENT_TYPE_NOTIFY_EXCHANGEDATA,
    ]

    private init(client: OpaquePointer, follower: Follower, failed: @escaping @Sendable () -> Void) {
        self.client = client
        self.follower = follower
        self.failed = failed
    }

    /// `failed` is called when a later subscription fails, so that `listen` is tried again.
    static func make(follower: Follower, log: Logger, failed: @escaping @Sendable () -> Void) -> ESFollow? {
        var made: OpaquePointer?
        // The number of the last message, to count what macOS dropped. Used by the handler only.
        nonisolated(unsafe) var last: UInt64?
        let result = es_new_client(&made) { _, message in
            if message.pointee.version >= 4 {
                let number = message.pointee.global_seq_num
                if let last, number > last &+ 1 { follower.missed(number &- last &- 1) }
                last = number
            }
            ESFollow.handle(message, follower)
        }
        log.log("follow client: \(ESFacts.name(result), privacy: .public)")
        guard result == ES_NEW_CLIENT_RESULT_SUCCESS, let made else { return nil }
        // A new client has no subscription; its own process is left out like in the others.
        var token = audit_token_t()
        var count = mach_msg_type_number_t(MemoryLayout<audit_token_t>.size / MemoryLayout<natural_t>.size)
        let status = withUnsafeMutablePointer(to: &token) {
            $0.withMemoryRebound(to: integer_t.self, capacity: Int(count)) {
                task_info(mach_task_self_, task_flavor_t(TASK_AUDIT_TOKEN), $0, &count)
            }
        }
        if status != KERN_SUCCESS || es_mute_process(made, &token) != ES_RETURN_SUCCESS {
            log.error("follow client: own process not muted")
        }
        let follow = ESFollow(client: made, follower: follower, failed: failed)
        // Two changes can be told in the wrong order, so the queue asks what is wanted now.
        follower.onWantsChanged { [weak follow] _ in
            guard let follow else { return }
            follow.queue.async {
                if !follow.subscribe(follower.wants) { follow.failed() }
            }
        }
        return follow
    }

    /// Subscribes to all it may ever need, so that a failure shows before the helper is told anything.
    /// True when the follower hears what programs do.
    func listen() -> Bool {
        queue.sync {
            broken = false
            guard subscribe(.files) else { return false }
            return subscribe(follower.wants)
        }
    }

    /// Starts, forks and ends stay subscribed; file events only while something is followed.
    private func subscribe(_ wants: FollowWants) -> Bool {
        var ok = es_subscribe(client, Self.processes, UInt32(Self.processes.count)) == ES_RETURN_SUCCESS
        if wants == .files {
            ok = es_subscribe(client, Self.files, UInt32(Self.files.count)) == ES_RETURN_SUCCESS && ok
        } else if es_unsubscribe(client, Self.files, UInt32(Self.files.count)) != ES_RETURN_SUCCESS {
            Logger(subsystem: "dev.koushamad.preen.monitor", category: "follow").error("unsubscribe failed")
        }
        if !ok {
            broken = true
            Logger(subsystem: "dev.koushamad.preen.monitor", category: "follow").error("subscription failed")
        }
        follower.clientHears(!broken)
        return !broken
    }

    private static func key(_ token: audit_token_t) -> ProcKey {
        ProcKey(pid: audit_token_to_pid(token), version: UInt32(bitPattern: audit_token_to_pidversion(token)))
    }

    private static func parent(_ process: UnsafeMutablePointer<es_process_t>, _ version: UInt32) -> ProcKey? {
        version >= 4 ? key(process.pointee.parent_audit_token) : nil
    }

    private static func nanoseconds(_ time: timespec) -> Int64 {
        Int64(time.tv_sec) * 1_000_000_000 + Int64(time.tv_nsec)
    }

    private static func handle(_ message: UnsafePointer<es_message_t>, _ follower: Follower) {
        // Nothing is read while no helper can follow.
        if follower.wants == .nothing { return }
        let version = message.pointee.version
        let process = message.pointee.process
        let actor = key(process.pointee.audit_token)
        let time = nanoseconds(message.pointee.time)
        func file(_ op: FollowOp, _ path: String?, to: String? = nil) {
            follower.file(actor, parent: parent(process, version), time: time, op: op, path: path, to: to)
        }
        func changes(_ event: FollowedFile) {
            for change in followedChanges(event) { file(change.op, change.path) }
        }
        switch message.pointee.event_type {
        case ES_EVENT_TYPE_NOTIFY_FORK:
            follower.forked(key(message.pointee.event.fork.child.pointee.audit_token), parent: actor)
        case ES_EVENT_TYPE_NOTIFY_EXEC:
            let target = message.pointee.event.exec.target
            var start = time
            if version >= 3 {
                let at = target.pointee.start_time
                start = Int64(at.tv_sec) * 1_000_000_000 + Int64(at.tv_usec) * 1000
            }
            var folder: String?
            if version >= 3 { folder = ESFacts.path(message.pointee.event.exec.cwd) }
            let arguments = ESArguments.read(message)
            follower.started(
                FollowExec(
                    old: actor, key: key(target.pointee.audit_token), parent: parent(target, version),
                    ppid: target.pointee.ppid, uid: audit_token_to_euid(target.pointee.audit_token), start: start,
                    time: time,
                    path: ESFacts.path(target.pointee.executable) ?? "", folder: folder, args: arguments.args,
                    argsCut: arguments.cut))
        case ES_EVENT_TYPE_NOTIFY_EXIT:
            follower.exited(actor, time: time, code: followExitCode(status: message.pointee.event.exit.stat))
        case ES_EVENT_TYPE_NOTIFY_CREATE:
            let event = message.pointee.event.create
            switch event.destination_type {
            case ES_DESTINATION_TYPE_EXISTING_FILE:
                file(.create, ESFacts.path(event.destination.existing_file))
            case ES_DESTINATION_TYPE_NEW_PATH:
                file(
                    .create,
                    ESFacts.path(in: event.destination.new_path.dir, name: event.destination.new_path.filename))
            default:
                break
            }
        case ES_EVENT_TYPE_NOTIFY_CLOSE:
            let event = message.pointee.event.close
            changes(
                .closed(
                    ESFacts.path(event.target), modified: event.modified, messageVersion: version,
                    mappedWritable: event.was_mapped_writable))
        case ES_EVENT_TYPE_NOTIFY_CLONE:
            let event = message.pointee.event.clone
            changes(.cloned(to: ESFacts.path(in: event.target_dir, name: event.target_name)))
        case ES_EVENT_TYPE_NOTIFY_LINK:
            let event = message.pointee.event.link
            changes(.hardLinked(to: ESFacts.path(in: event.target_dir, name: event.target_filename)))
        case ES_EVENT_TYPE_NOTIFY_EXCHANGEDATA:
            changes(
                .exchanged(
                    ESFacts.path(message.pointee.event.exchangedata.file1),
                    ESFacts.path(message.pointee.event.exchangedata.file2)))
        case ES_EVENT_TYPE_NOTIFY_RENAME:
            let event = message.pointee.event.rename
            var to: String?
            if event.destination_type == ES_DESTINATION_TYPE_EXISTING_FILE {
                to = ESFacts.path(event.destination.existing_file)
            } else {
                to = ESFacts.path(in: event.destination.new_path.dir, name: event.destination.new_path.filename)
            }
            // Without the new name the move is counted as lost.
            file(.moved, ESFacts.path(event.source), to: to)
        case ES_EVENT_TYPE_NOTIFY_UNLINK:
            file(.delete, ESFacts.path(message.pointee.event.unlink.target))
        default:
            break
        }
    }
}
