import Testing
import PreenMonitorCore

private func file(_ inode: UInt64) -> FileIdentity {
    FileIdentity(device: 1, inode: inode, size: 10, changeSeconds: 5, changeNanoseconds: 0)
}

private let program = file(1)
private let script = file(2)
private let decision = ExecDecision(ownTeamID: "OWN", ownIdentifiers: ["dev.preen"])

private func table() -> VerdictTable { VerdictTable(rulesVersion: 1) }

private func decide(
    _ p: ProgramFacts, _ t: VerdictTable, now: UInt64 = 0, deadline: UInt64 = 10_000_000_000
) -> ExecAnswer {
    decision.decide(p, table: t, nowNanoseconds: now, deadlineNanoseconds: deadline)
}

private let ask = ExecAnswer.ask(waitNanoseconds: 2_000_000_000)

@Suite struct ExecDecisionTests {
    @Test func platformBinaryIsAllowed() {
        var t = table()
        t.deny(file: program, family: "bad")
        #expect(decide(ProgramFacts(file: program, isPlatformBinary: true), t) == .allow(.platform))
    }

    @Test func preenIsAllowed() {
        var t = table()
        t.deny(file: program, family: "bad")
        let p = ProgramFacts(file: program, teamID: "OWN", signingID: "dev.preen", signatureValid: true)
        #expect(decide(p, t) == .allow(.preen))
    }

    @Test func preenNeedsTeamIdentifierAndNoScript() {
        var p = ProgramFacts(file: program, teamID: "OWN", signingID: "other", signatureValid: true)
        #expect(decide(p, table()) == ask)
        p.signingID = "dev.preen"
        p.script = script
        #expect(decide(p, table()) == ask)
        let noTeam = ExecDecision(ownTeamID: "", ownIdentifiers: ["dev.preen"])
        let unsignedTeam = ProgramFacts(file: program, signingID: "dev.preen", signatureValid: true)
        #expect(noTeam.decide(unsignedTeam, table: table(), nowNanoseconds: 0, deadlineNanoseconds: 10_000_000_000) == ask)
    }

    @Test func keptFileIsAllowed() {
        var t = table()
        t.keep(program)
        #expect(decide(ProgramFacts(file: program), t) == .allow(.kept))
    }

    @Test func deniedInOrderFileCDHashTeam() {
        var t = table()
        t.deny(team: "T", family: "team")
        let p = ProgramFacts(file: program, cdhash: "ab", teamID: "T", signatureValid: true)
        #expect(decide(p, t) == .deny(family: "team", by: .team("T")))
        t.deny(cdhash: "ab", family: "hash")
        #expect(decide(p, t) == .deny(family: "hash", by: .cdhash("ab")))
        t.deny(file: program, family: "file")
        #expect(decide(p, t) == .deny(family: "file", by: .file))
    }

    @Test func cleanFileIsAllowed() {
        var t = table()
        t.markClean(program, rulesVersion: 1)
        #expect(decide(ProgramFacts(file: program), t) == .allow(.clean))
    }

    @Test func unknownIsAsked() {
        #expect(decide(ProgramFacts(file: program), table()) == ask)
    }

    @Test func platformInterpreterIsJudgedByItsScript() {
        let p = ProgramFacts(
            file: program, script: script, cdhash: "ab", teamID: "T",
            isPlatformBinary: true, signatureValid: true)
        var t = table()
        t.deny(cdhash: "ab", family: "hash")
        t.deny(team: "T", family: "team")
        t.deny(file: program, family: "shell")
        #expect(decide(p, t) == ask)
        t.markClean(script, rulesVersion: 1)
        #expect(decide(p, t) == .allow(.clean))
        t.keep(script)
        #expect(decide(p, t) == .allow(.kept))
        t.forget(script)
        t.deny(file: script, family: "bad")
        #expect(decide(p, t) == .deny(family: "bad", by: .file))
    }

    @Test func cleanProgramWithDeniedScriptIsDenied() {
        var t = table()
        t.markClean(program, rulesVersion: 1)
        t.deny(file: script, family: "bad")
        #expect(decide(ProgramFacts(file: program, script: script), t) == .deny(family: "bad", by: .file))
    }

    @Test func programAndScriptAreBothJudged() {
        let p = ProgramFacts(file: program, script: script)
        var t = table()
        t.keep(program)
        #expect(decide(p, t) == ask)
        t.markClean(script, rulesVersion: 1)
        #expect(decide(p, t) == .allow(.kept))
        t.forget(program)
        t.markClean(program, rulesVersion: 1)
        #expect(decide(p, t) == .allow(.clean))
        t.keep(script)
        #expect(decide(p, t) == .allow(.kept))
    }

    @Test func keptWinsOverDeniedCDHashAndTeam() {
        var t = table()
        t.keep(program)
        t.deny(file: program, family: "file")
        t.deny(cdhash: "ab", family: "hash")
        t.deny(team: "T", family: "team")
        let p = ProgramFacts(file: program, cdhash: "ab", teamID: "T", signatureValid: true)
        #expect(decide(p, t) == .allow(.kept))
    }

    @Test func invalidSignatureMatchesNothingBySignature() {
        var t = table()
        t.deny(cdhash: "ab", family: "hash")
        t.deny(team: "OWN", family: "team")
        let p = ProgramFacts(file: program, cdhash: "ab", teamID: "OWN", signingID: "dev.preen")
        #expect(decide(p, t) == ask)
    }

    @Test func emptyCDHashAndTeamNeverMatch() {
        var t = table()
        t.deny(cdhash: "", family: "hash")
        t.deny(team: "", family: "team")
        #expect(t.deniedCDHashes.isEmpty && t.deniedTeams.isEmpty)
        #expect(decide(ProgramFacts(file: program, signatureValid: true), t) == ask)
    }

    @Test func deadlineInThePastOrNow() {
        let p = ProgramFacts(file: program)
        #expect(decide(p, table(), now: 100, deadline: 50) == .allow(.noTime))
        #expect(decide(p, table(), now: 100, deadline: 100) == .allow(.noTime))
        #expect(decide(p, table(), now: 100, deadline: 101) == .allow(.noTime))
    }

    @Test func deadlineNearTheMaximum() {
        let p = ProgramFacts(file: program)
        #expect(decide(p, table(), now: 0, deadline: .max) == ask)
        #expect(decide(p, table(), now: .max - 10, deadline: .max) == .ask(waitNanoseconds: 5))
        #expect(decide(p, table(), now: .max, deadline: .max) == .allow(.noTime))
    }

    @Test func halfOfTheTimeBelowTheMaximum() {
        let p = ProgramFacts(file: program)
        #expect(decide(p, table(), now: 1_000, deadline: 3_000) == .ask(waitNanoseconds: 1_000))
    }
}
