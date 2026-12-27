import Foundation
import SystemExtensions
import Testing
@testable import PreenKit

@Suite struct MonitorStateTests {
    private static func up(_ state: MonitorStatus.Report, missed: UInt64 = 0, gaps: UInt64 = 0) -> MonitorAnswer {
        .status(MonitorStatus(connected: true, build: "10", state: state, gaps: gaps, missed: missed))
    }
    private static let down = MonitorAnswer.status(MonitorStatus(connected: false))
    private static let enabled = MonitorInstall.enabled(build: "10")

    static let table: [(MonitorFacts, MonitorState)] = [
        (MonitorFacts(bundled: false), .notBundled),
        (MonitorFacts(bundled: false, install: .unknown), .notBundled),
        (MonitorFacts(bundled: false, install: enabled, answer: up(.on)), .on),
        (MonitorFacts(bundled: false, inApplications: false), .notBundled),
        (MonitorFacts(inApplications: false, helper: .notInstalled), .notInApplications),
        (MonitorFacts(needsRestart: true), .afterRestart),
        (MonitorFacts(install: .uninstalling), .afterRestart),
        (MonitorFacts(install: enabled, helper: .notInstalled), .needsHelper),
        (MonitorFacts(helper: .needsApproval), .needsHelper),
        (MonitorFacts(install: enabled, helper: .noAnswer), .needsHelper),
        (MonitorFacts(install: enabled, answer: .noService), .needsHelper),
        (MonitorFacts(install: enabled, helper: .starting), .starting),
        (MonitorFacts(helper: .updating), .off),
        (MonitorFacts(), .off),
        (MonitorFacts(install: .disabled, answer: down), .off),
        (MonitorFacts(install: .unknown, answer: down), .off),
        (MonitorFacts(install: .unknown, answer: up(.on)), .on),
        (MonitorFacts(install: .waitingForApproval, answer: down), .waitingForApproval),
        (MonitorFacts(install: enabled, answer: up(.needsAccess)), .needsAccess),
        (MonitorFacts(install: enabled, answer: up(.none)), .starting),
        (MonitorFacts(install: enabled, answer: up(.fault)), .stopped),
        (MonitorFacts(install: enabled, answer: up(.on)), .on),
        (MonitorFacts(install: enabled, answer: up(.on, missed: 1)), .missed),
        (MonitorFacts(install: enabled, answer: up(.on, gaps: 1)), .missed),
        (MonitorFacts(install: enabled, answer: up(.on, missed: 3), coveredMissed: 3), .on),
        (MonitorFacts(install: enabled, answer: up(.on, missed: 4), coveredMissed: 3), .missed),
        (MonitorFacts(install: enabled, answer: down), .starting),
        (MonitorFacts(install: enabled, answer: down, disconnectedFor: 29), .starting),
        (MonitorFacts(install: enabled, answer: down, disconnectedFor: 30), .stopped),
        (MonitorFacts(install: enabled, answer: .failed, disconnectedFor: 30), .stopped),
    ]

    @Test(arguments: table.indices) func stateTable(_ i: Int) {
        let (facts, state) = Self.table[i]
        #expect(MonitorState.of(facts) == state, "row \(i)")
    }

    @Test func everyStateHasItsLine() {
        let lines: [MonitorState: String] = [
            .notBundled: "This copy of Preen has no real-time protection.",
            .notInApplications: "Move Preen to the Applications folder first.",
            .needsHelper: "Real-time protection needs Preen's helper.",
            .off: "Real-time protection is off.",
            .waitingForApproval: "Switch on Preen Monitor in System Settings, under Endpoint Security Extensions. It has a switch of its own.",
            .needsAccess: "Preen Monitor needs Full Disk Access to check files.",
            .starting: "Real-time protection is starting.",
            .on: "Real-time protection is on.",
            .missed: "Some changes were not checked. Scan now to be sure.",
            .stopped: "Real-time protection stopped. Your Mac is not being watched.",
            .afterRestart: "Restart your Mac to finish.",
        ]
        #expect(lines.count == MonitorState.allCases.count)
        for (state, line) in lines { #expect(MonitorText.line(state) == line) }
    }

    @Test func everyErrorHasOneSentenceWithoutACode() {
        let all = MonitorError.allCases.map(MonitorText.sentence)
        #expect(Set(all).count == all.count)
        for s in all {
            #expect(s.hasSuffix(".") && !s.dropLast().contains("."))
            let digits = s.filter { $0.isNumber }
            #expect(digits.isEmpty)
        }
    }

    @Test func everyCodeOfMacOSMaps() {
        let want: [MonitorError] = [.other, .missingEntitlement, .wrongPlace, .notFound, .missingIdentifier, .duplicate,
                                    .unknownCategory, .badSignature, .invalid, .forbidden, .cancelled, .superseded, .needsAuthorization]
        for (i, error) in want.enumerated() {
            let ns = NSError(domain: OSSystemExtensionErrorDomain, code: i + 1)
            #expect(SystemMonitorService.error(for: ns) == error, "code \(i + 1)")
        }
        #expect(SystemMonitorService.error(for: NSError(domain: OSSystemExtensionErrorDomain, code: 999)) == .other)
        #expect(SystemMonitorService.error(for: NSError(domain: "x", code: 4)) == .other)
    }

    @Test func replacementComparesNumbers() {
        #expect(MonitorRules.replaces(ours: "00000010", theirs: "00000009"))
        #expect(MonitorRules.replaces(ours: "10", theirs: "00000009"))
        #expect(MonitorRules.replaces(ours: "00000010", theirs: "10"))
        #expect(!MonitorRules.replaces(ours: "00000009", theirs: "00000010"))
        #expect(!MonitorRules.replaces(ours: "", theirs: "1"))
        #expect(!MonitorRules.replaces(ours: "2", theirs: "1.0"))
    }

    @Test func moreThanOneEntry() {
        #expect(MonitorRules.install([]) == MonitorInstall.none)
        let old = MonitorEntry(build: "00000009", enabled: true), new = MonitorEntry(build: "00000010", enabled: true)
        #expect(MonitorRules.install([new, old]) == .enabled(build: "00000010"))
        #expect(MonitorRules.install([old, new]) == .enabled(build: "00000010"))
        let going = MonitorEntry(build: "00000011", enabled: true, uninstalling: true)
        #expect(MonitorRules.install([going, old]) == .enabled(build: "00000009"))
        #expect(MonitorRules.install([going]) == .uninstalling)
        #expect(MonitorRules.install([going, MonitorEntry(build: "12", awaitingApproval: true)]) == .waitingForApproval)
        #expect(MonitorRules.install([MonitorEntry(build: "12")]) == .disabled)
    }

    private func decode(_ fields: [String: Any]) -> MonitorAnswer {
        var object = fields
        if object["id"] == nil { object["id"] = "q" }
        return MonitorWire.decodeStatus((try? JSONSerialization.data(withJSONObject: object)) ?? Data(), id: "q")
    }

    @Test func strictDecoding() {
        let good = FakeMonitorClient.fields(connected: true, state: "needs-access", gaps: 2, missed: 3)
        #expect(decode(good) == .status(MonitorStatus(connected: true, build: "00000010", state: .needsAccess, gaps: 2, missed: 3)))
        let wrong: [(String, Any?)] = [("id", "other"), ("extra", 1), ("state", "ON"), ("connected", 1), ("connected", "true"),
                                       ("missed", -1), ("missed", "0"), ("gaps", nil), ("build", 10), ("type", "status")]
        for (key, value) in wrong {
            var bad = good
            bad[key] = value
            #expect(decode(bad) == .failed, "\(key)")
        }
        #expect(MonitorWire.decodeStatus(Data("[]".utf8), id: "q") == .failed)
    }

    @Test func aHelperWithoutTheOperationHasNoService() {
        #expect(decode(["type": "error", "code": "unsupported", "message": "x"]) == .noService)
        #expect(decode(["type": "error", "code": "bad-request", "message": "unknown op"]) == .noService)
        #expect(decode(["type": "error", "code": "bad-request", "message": "other"]) == .failed)
        #expect(decode(["type": "error", "code": "not-admin", "message": "x"]) == .failed)
    }
}
