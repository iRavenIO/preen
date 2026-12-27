/// What is known about a program that is about to start.
public struct ProgramFacts: Sendable {
    public var file: FileIdentity
    public var script: FileIdentity?
    /// Lower-case hex, empty when unsigned.
    public var cdhash: String
    /// Empty when there is none.
    public var teamID: String
    public var signingID: String
    public var isPlatformBinary: Bool
    public var signatureValid: Bool

    public init(
        file: FileIdentity, script: FileIdentity? = nil, cdhash: String = "", teamID: String = "",
        signingID: String = "", isPlatformBinary: Bool = false, signatureValid: Bool = false
    ) {
        self.file = file
        self.script = script
        self.cdhash = cdhash
        self.teamID = teamID
        self.signingID = signingID
        self.isPlatformBinary = isPlatformBinary
        self.signatureValid = signatureValid
    }
}

public enum ExecAnswer: Equatable, Sendable {
    case allow(AllowReason)
    case deny(family: String, by: StopRule)
    case ask(waitNanoseconds: UInt64)
}

/// Which rule of the table refused: the helper lists a refusal by it.
public enum StopRule: Equatable, Sendable {
    case file
    case team(String)
    case cdhash(String)
}

public enum AllowReason: Equatable, Sendable {
    case platform, preen, kept, clean, noTime
}

public struct ExecDecision: Sendable {
    public var ownTeamID: String
    public var ownIdentifiers: Set<String>
    public var maxWaitNanoseconds: UInt64

    public init(ownTeamID: String, ownIdentifiers: Set<String>, maxWaitNanoseconds: UInt64 = 2_000_000_000) {
        self.ownTeamID = ownTeamID
        self.ownIdentifiers = ownIdentifiers
        self.maxWaitNanoseconds = maxWaitNanoseconds
    }

    public func decide(
        _ p: ProgramFacts, table: VerdictTable, nowNanoseconds: UInt64, deadlineNanoseconds: UInt64
    ) -> ExecAnswer {
        if p.isPlatformBinary, p.script == nil { return .allow(.platform) }
        if p.script == nil, p.signatureValid, !ownTeamID.isEmpty, p.teamID == ownTeamID,
            ownIdentifiers.contains(p.signingID)
        {
            return .allow(.preen)
        }

        // A platform interpreter is not judged, only the script it runs.
        var parts: [Verdict] = []
        if !p.isPlatformBinary { parts.append(programVerdict(p, table)) }
        if let script = p.script { parts.append(fileVerdict(script, table)) }

        for case .denied(let family, let rule) in parts { return .deny(family: family, by: rule) }
        if parts.contains(.unknown) {
            return askOrAllow(now: nowNanoseconds, deadline: deadlineNanoseconds)
        }
        return .allow(parts.contains(.kept) ? .kept : .clean)
    }

    private enum Verdict: Equatable {
        case kept, clean, unknown
        case denied(String, StopRule)
    }

    private func fileVerdict(_ file: FileIdentity, _ table: VerdictTable) -> Verdict {
        if table.keptFiles.contains(file) { return .kept }
        if let family = table.deniedFiles[file] { return .denied(family, .file) }
        return table.isClean(file) ? .clean : .unknown
    }

    private func programVerdict(_ p: ProgramFacts, _ table: VerdictTable) -> Verdict {
        let byFile = fileVerdict(p.file, table)
        switch byFile {
        case .kept, .denied: return byFile
        case .clean, .unknown: break
        }
        // The table never holds an empty cdhash or team, so those cannot match.
        if p.signatureValid {
            if let family = table.deniedCDHashes[p.cdhash] { return .denied(family, .cdhash(p.cdhash)) }
            if let family = table.deniedTeams[p.teamID] { return .denied(family, .team(p.teamID)) }
        }
        return byFile
    }

    private func askOrAllow(now: UInt64, deadline: UInt64) -> ExecAnswer {
        guard deadline > now else { return .allow(.noTime) }
        let wait = min(maxWaitNanoseconds, (deadline - now) / 2)
        return wait == 0 ? .allow(.noTime) : .ask(waitNanoseconds: wait)
    }
}
