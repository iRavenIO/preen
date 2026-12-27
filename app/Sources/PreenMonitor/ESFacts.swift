import Darwin
import EndpointSecurity
import PreenMonitorCore

/// Copies what the engine needs out of a message. Nothing here keeps a pointer into it.
enum ESFacts {
    private static func bytes(_ token: es_string_token_t) -> UnsafeRawBufferPointer {
        guard let data = token.data, token.length > 0 else { return UnsafeRawBufferPointer(start: nil, count: 0) }
        return UnsafeRawBufferPointer(start: data, count: token.length)
    }

    static func string(_ token: es_string_token_t) -> String { String(decoding: bytes(token), as: UTF8.self) }

    static func identity(_ file: UnsafeMutablePointer<es_file_t>) -> FileIdentity {
        let s = file.pointee.stat
        return FileIdentity(
            device: Int64(s.st_dev), inode: s.st_ino, size: s.st_size,
            changeSeconds: Int64(s.st_ctimespec.tv_sec), changeNanoseconds: Int64(s.st_ctimespec.tv_nsec))
    }

    /// Nil when the bytes do not name the file, see `usablePath`.
    static func path(_ file: UnsafeMutablePointer<es_file_t>) -> String? {
        usablePath(bytes(file.pointee.path), truncated: file.pointee.path_truncated)
    }

    static func path(in directory: UnsafeMutablePointer<es_file_t>, name: es_string_token_t) -> String? {
        joinedPath(directory: path(directory), name: bytes(name))
    }

    static func signatureValid(_ process: UnsafeMutablePointer<es_process_t>) -> Bool {
        // CS_VALID
        process.pointee.codesigning_flags & 0x1 != 0
    }

    private static func hex(_ cdhash: es_cdhash_t) -> String {
        withUnsafeBytes(of: cdhash) { bytes in
            if bytes.allSatisfy({ $0 == 0 }) { return "" }
            let digits = Array("0123456789abcdef".utf8)
            var out: [UInt8] = []
            for byte in bytes {
                out.append(digits[Int(byte >> 4)])
                out.append(digits[Int(byte & 0xf)])
            }
            return String(decoding: out, as: UTF8.self)
        }
    }

    struct Start {
        var facts: ProgramFacts
        var path: String
        var scriptPath: String?
    }

    /// A path that cannot be used is empty: the table still judges the file by
    /// its identity and signature, and a check that cannot be sent is counted.
    static func programStart(_ message: UnsafePointer<es_message_t>) -> Start {
        let target = message.pointee.event.exec.target
        let path = path(target.pointee.executable) ?? ""
        var script: FileIdentity?
        var scriptPath: String?
        if message.pointee.version >= 2, let file = message.pointee.event.exec.script {
            script = identity(file)
            scriptPath = Self.path(file) ?? ""
        }
        let facts = ProgramFacts(
            file: identity(target.pointee.executable), script: script, cdhash: hex(target.pointee.cdhash),
            teamID: string(target.pointee.team_id), signingID: string(target.pointee.signing_id),
            isPlatformBinary: target.pointee.is_platform_binary, signatureValid: signatureValid(target))
        return Start(facts: facts, path: path, scriptPath: scriptPath)
    }

    /// Nanoseconds for a tick count of the clock that message deadlines use.
    static func nanoseconds(_ ticks: UInt64) -> UInt64 {
        var base = mach_timebase_info_data_t()
        guard mach_timebase_info(&base) == KERN_SUCCESS else { return 0 }
        return scaledNanoseconds(ticks: ticks, numer: base.numer, denom: base.denom)
    }

    /// NOT_PERMITTED is what macOS answers without Full Disk Access.
    static func failure(_ result: es_new_client_result_t) -> ClientFailure {
        result == ES_NEW_CLIENT_RESULT_ERR_NOT_PERMITTED ? .noAccess : .other
    }

    static func name(_ result: es_new_client_result_t) -> String {
        switch result {
        case ES_NEW_CLIENT_RESULT_SUCCESS: "success"
        case ES_NEW_CLIENT_RESULT_ERR_INVALID_ARGUMENT: "invalid argument"
        case ES_NEW_CLIENT_RESULT_ERR_INTERNAL: "internal error"
        case ES_NEW_CLIENT_RESULT_ERR_NOT_ENTITLED: "not entitled"
        case ES_NEW_CLIENT_RESULT_ERR_NOT_PERMITTED: "not permitted"
        case ES_NEW_CLIENT_RESULT_ERR_NOT_PRIVILEGED: "not privileged"
        case ES_NEW_CLIENT_RESULT_ERR_TOO_MANY_CLIENTS: "too many clients"
        default: "unknown result"
        }
    }
}
