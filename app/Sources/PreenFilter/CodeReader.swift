import Foundation
import PreenFilterCore
import Security
import os

/// Reads the running code behind an audit token, never behind a process number. It is the only file of
/// the filter that reads signatures and files; app/Tools/check-sources.sh holds it to that.
final class CodeReader: @unchecked Sendable {
    /// How long one flow waits for the signatures it needs.
    static let patience = DispatchTimeInterval.milliseconds(200)
    /// How long a paused flow waits when that was not enough. Then it is decided with what is known.
    static let latePatience = DispatchTimeInterval.seconds(2)
    private static let maxReading = 1024

    private struct State {
        var cache = BoundedCache<Data, CodeFacts>()
        var reading: [Data: DispatchGroup] = [:]
        var watch = ReadWatch()
        /// Flows decided without a signature, because a read was late or not taken.
        var slow: UInt64 = 0
    }

    private let state = OSAllocatedUnfairLock(uncheckedState: State())
    /// Reads that hang must not take one thread after another, so few run at a time and the rest wait.
    private let work: OperationQueue = {
        let queue = OperationQueue()
        queue.maxConcurrentOperationCount = readsAtOnce
        queue.qualityOfService = .userInitiated
        return queue
    }()
    private let log = Logger(subsystem: "dev.koushamad.preen.network", category: "code")
    /// Called when reads may have become stuck, or stopped being so. Set before the first read.
    var changed: @Sendable () -> Void = {}

    /// Whether reads hang, so that no new signature is read.
    var stuck: Bool { state.withLockUnchecked { $0.watch.stuck(now: DispatchTime.now().uptimeNanoseconds) } }

    /// Nil when the code cannot be read by `deadline`. A slow read goes on and serves later flows.
    func facts(_ token: Data?, until deadline: DispatchTime) -> CodeFacts? {
        guard let token else { return nil }
        let (kept, group): (CodeFacts?, DispatchGroup?) = state.withLockUnchecked { s in
            if let facts = s.cache[token] { return (facts, nil) }
            if let group = s.reading[token] { return (nil, group) }
            guard s.reading.count < Self.maxReading else {
                s.slow += 1
                return (nil, nil)
            }
            let group = DispatchGroup()
            s.reading[token] = group
            group.enter()
            work.addOperation { [self] in
                let read = state.withLockUnchecked { $0.watch.began(at: DispatchTime.now().uptimeNanoseconds) }
                let after = DispatchTime.now() + .nanoseconds(Int(readStuckNanoseconds) + 100_000_000)
                DispatchQueue.global(qos: .utility).asyncAfter(deadline: after) { [weak self] in self?.changed() }
                let facts = Self.inspect(token)
                state.withLockUnchecked { s in
                    if let facts { s.cache.keep(token, facts) }
                    s.reading[token] = nil
                    s.watch.ended(read)
                }
                group.leave()
                changed()
            }
            return (nil, group)
        }
        guard let group else { return kept }
        if group.wait(timeout: deadline) == .timedOut {
            let count = state.withLockUnchecked { s in
                s.slow += 1
                return s.slow
            }
            log.notice("flows that did not wait for a signature: \(count, privacy: .public)")
            return nil
        }
        return state.withLockUnchecked { $0.cache[token] }
    }

    /// What is known of the token now, without a read.
    func kept(_ token: Data?) -> CodeFacts? {
        guard let token else { return nil }
        return state.withLockUnchecked { $0.cache[token] }
    }

    func isReading(_ token: Data?) -> Bool {
        guard let token else { return false }
        return state.withLockUnchecked { $0.reading[token] != nil }
    }

    /// Calls `done` on `queue` when the token's read has ended, at once when none is going on.
    func whenRead(_ token: Data?, on queue: DispatchQueue, _ done: @escaping @Sendable () -> Void) {
        let group = token.flatMap { token in state.withLockUnchecked { $0.reading[token] } } ?? DispatchGroup()
        group.notify(queue: queue, execute: done)
    }

    /// Whether the process of the token, in this version of it, still runs.
    static func alive(_ token: Data) -> Bool { running(token) != nil || !program(token).gone }

    private static func running(_ token: Data) -> SecCode? {
        var code: SecCode?
        let attributes = [kSecGuestAttributeAudit: token] as CFDictionary
        guard SecCodeCopyGuestWithAttributes(nil, attributes, [], &code) == errSecSuccess else { return nil }
        return code
    }

    /// The path of the program, empty when macOS gives none, and whether the process has ended.
    private static func program(_ token: Data) -> (path: String, gone: Bool) {
        guard token.count == MemoryLayout<audit_token_t>.size else { return ("", true) }
        var audit = token.withUnsafeBytes { $0.loadUnaligned(as: audit_token_t.self) }
        var bytes = [UInt8](repeating: 0, count: 4 * Int(MAXPATHLEN))
        let length = proc_pidpath_audittoken(&audit, &bytes, UInt32(bytes.count))
        let gone = processIsGone(pathLength: length, error: errno)
        return (String(decoding: bytes.prefix(Int(max(length, 0))), as: UTF8.self), gone)
    }

    /// What the kernel says of a running process whose signature cannot be read. Nil when it has ended.
    private static func unread(_ token: Data) -> CodeFacts? {
        let (path, gone) = program(token)
        if gone { return nil }
        let audit = token.withUnsafeBytes { $0.loadUnaligned(as: audit_token_t.self) }
        let identifier = SecTaskCreateWithAuditToken(nil, audit).flatMap { SecTaskCopySigningIdentifier($0, nil) }
        return unreadableCode(
            identifier: identifier as String? ?? "", path: path, claim: outermostApp(ofProgram: path).flatMap(claim))
    }

    private static func inspect(_ token: Data) -> CodeFacts? {
        // A program that deletes its own file cannot be looked up any more, and still runs.
        guard let code = running(token) else { return unread(token) }
        var staticCode: SecStaticCode?
        guard SecCodeCopyStaticCode(code, [], &staticCode) == errSecSuccess, let staticCode else { return unread(token) }
        var info: CFDictionary?
        guard SecCodeCopySigningInformation(staticCode, SecCSFlags(rawValue: kSecCSSigningInformation), &info)
            == errSecSuccess, let values = info as? [String: Any]
        else { return unread(token) }
        let team = values[kSecCodeInfoTeamIdentifier as String] as? String
        let path = (values[kSecCodeInfoMainExecutable as String] as? URL)?.path ?? ""
        let intact = SecCodeCheckValidity(code, [], nil) == errSecSuccess
        let signed = SigningRead(
            identifier: values[kSecCodeInfoIdentifier as String] as? String ?? "", claimedTeam: team,
            hash: (values[kSecCodeInfoUnique as String] as? Data).map { [UInt8]($0) } ?? [], path: path,
            intact: intact,
            teamProven: intact && (team.flatMap(teamRequirement).map { meets(code, $0) } ?? false),
            // "anchor apple" is Apple's own software. "anchor apple generic" would take in every developer.
            apple: intact && meets(code, "anchor apple"))
        return codeFacts(signed, claim: outermostApp(ofProgram: path).flatMap(claim))
    }

    private static func meets(_ code: SecCode, _ text: String) -> Bool {
        var requirement: SecRequirement?
        guard SecRequirementCreateWithString(text as CFString, [], &requirement) == errSecSuccess, let requirement
        else { return false }
        return SecCodeCheckValidity(code, [], requirement) == errSecSuccess
    }

    private static func claim(app: String) -> (bundleID: String?, name: String?)? {
        let plist = app + "/Contents/Info.plist"
        let fd = Foundation.open(plist, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)
        guard fd >= 0 else { return nil }
        defer { close(fd) }
        var about = stat()
        guard fstat(fd, &about) == 0, about.st_mode & S_IFMT == S_IFREG, about.st_size > 0,
            about.st_size <= infoPlistMaxBytes
        else { return nil }
        var bytes = [UInt8](repeating: 0, count: Int(about.st_size))
        var have = 0
        while have < bytes.count {
            let got = bytes.withUnsafeMutableBytes { read(fd, $0.baseAddress! + have, $0.count - have) }
            guard got > 0 else { return nil }
            have += got
        }
        return appClaim(Data(bytes))
    }
}
