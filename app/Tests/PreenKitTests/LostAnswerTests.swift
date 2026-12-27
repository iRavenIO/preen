import Testing
@testable import PreenKit

@Suite struct LostAnswerTests {
    @Test(arguments: ["no-helper", "no-answer", "bad-reply", "cancelled"])
    func aSentChangeWithNoAnswerClaimsNothing(reason: String) {
        let done = StartupDoneEvent(requestID: "x", action: "remove", state: "failed", reason: reason)
        #expect(StartupText.outcome(done, name: "X")
            == "It is not known what changed for X: the helper's answer was lost. Look at the list again.")
    }

    @Test func aThreatRunWithoutItsLastAnswerNamesWhatWasHandled() {
        let report = OverviewThreatReport(dryRun: false, results: [
            ProtectResultEvent(requestID: "x", findingID: "f1", path: "/tmp/a", state: "done", line: "Moved"),
        ]).endedEarlyReport()
        #expect(report.done == 1 && report.notRun == OverviewText.threatsNotAll)
        let lines = OverviewText.threatDoneLines(report)
        #expect(lines.contains("1 threat moved to quarantine."))
        #expect(lines.contains { $0.hasSuffix(": moved to quarantine.") })
    }

    @Test func aChangedFolderInTheTrashIsToldSo() {
        #expect(ResultText.text(reason: "changed-to-trash", detail: "")
            == "It changed after the scan, so it went to the Trash and was not deleted.")
    }
}
