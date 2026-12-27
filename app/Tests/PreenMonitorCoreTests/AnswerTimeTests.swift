import Testing
import PreenMonitorCore

// The answer about a program already checked takes under 1 ms in 99 of 100 cases.

/// Says clean at once, which fills the table through the engine's own path.
private final class CleanChecker: FileChecker, @unchecked Sendable {
    /// Read and written on the one thread of the test.
    var checks = 0
    func check(path: String, file: FileIdentity, reply: @escaping @Sendable (CheckResult) -> Void) {
        checks += 1
        reply(.clean(rulesVersion: 1))
    }
    func checkLater(path: String, file: FileIdentity?, program: Bool) {}
    func eventsMissed(_ count: UInt64) {}
    func stopped(path: String, file: FileIdentity, family: String, what: StoppedWhat, rule: StopRule) {}
    func started(path: String, file: FileIdentity) {}
}

private struct StillClock: MonitorClock {
    func now() -> UInt64 { 0 }
    func after(_ nanoseconds: UInt64, _ body: @escaping @Sendable () -> Void) {}
}

private func start(_ engine: MonitorEngine, _ inode: UInt64) {
    let file = FileIdentity(device: 1, inode: inode, size: 10, changeSeconds: 5, changeNanoseconds: 0)
    let facts = ProgramFacts(file: file, cdhash: "ab", teamID: "T", signingID: "a.program", signatureValid: true)
    engine.programStart(facts: facts, path: "/p", scriptPath: nil, deadlineNanoseconds: 10_000_000_000) { _ in }
}

@Suite struct AnswerTimeTests {
    @Test func aProgramAlreadyCheckedIsAnsweredUnderOneMillisecond() {
        let checker = CleanChecker()
        let engine = MonitorEngine(
            decision: ExecDecision(ownTeamID: "OWN", ownIdentifiers: ["dev.preen"]),
            checker: checker, clock: StillClock(), rulesVersion: 1)
        let full = UInt64(VerdictTable(rulesVersion: 1).cleanLimit)
        for inode in 0..<full { start(engine, inode) }

        let clock = ContinuousClock()
        var times: [Duration] = []
        times.reserveCapacity(100_000)
        for n in 0..<100_000 {
            let inode = UInt64(n) % full
            times.append(clock.measure { start(engine, inode) })
        }
        // Every answer after the first of each file came from the table.
        #expect(checker.checks == Int(full))
        times.sort()
        let p99 = times[times.count * 99 / 100]
        print("Answer for a checked program, table of \(full): 99th percentile \(p99)")
        #expect(p99 < .milliseconds(1))
    }
}
