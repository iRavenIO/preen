import Foundation
import Testing
@testable import PreenKit

// The findings of the review of UI round 2a, each with a test that fails without the fix.

private func outcome(_ id: String, _ state: String, reason: String = "", bytes: Int64 = 10) -> ItemOutcome {
    ItemOutcome(itemID: id, path: "/p/\(id)", state: state, reason: reason, bytes: bytes, trashedTo: "")
}

private func report(deleted: Int = 0, trashed: Int = 0, skipped: Int = 0, failed: Int = 0, freed: Int64 = 0,
                    trashedBytes: Int64 = 0, dry: Bool = false, results: [ItemOutcome] = [],
                    rejections: [Rejection] = []) -> DoneReport {
    DoneReport(deleted: deleted, trashed: trashed, skipped: skipped, failed: failed, freedBytes: freed,
               trashedBytes: trashedBytes, dryRun: dry, results: results, rejections: rejections,
               freeBefore: nil, freeAfter: nil)
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct ResultWordTests {
    // 1. The yes of a permanent run says so.
    @Test func thePermanentYesSaysPermanentlyAndCleanOnlyWhenNothingIsPermanent() {
        let some = PlanReadyEvent(requestID: "x", plan: "p", removal: "delete-permanently",
                                  totals: [PlanTotal(action: "delete-permanently", items: 2, bytes: 1_030_000_000)])
        #expect(PermanentPreview(plan: some, items: [:]).buttonLabel == "Delete 1.03 GB Permanently")
        let none = PlanReadyEvent(requestID: "x", plan: "p", removal: "delete-permanently",
                                  totals: [PlanTotal(action: "trash", items: 2, bytes: 100)])
        #expect(PermanentPreview(plan: none, items: [:]).buttonLabel == "Clean")
    }

    // 2. A partly deleted item is never "Nothing was removed".
    @Test func aPartlyDeletedItemIsNotNothingWasRemoved() {
        let r = report(failed: 1, results: [outcome("a", "failed", reason: "incomplete", bytes: 50)])
        #expect(r.partlyDeleted.count == 1 && r.didAnything && !r.removedAnything)
        #expect(r.title == "Partly cleaned, 1 item failed" && !r.wentWell)
        #expect(r.nothingLine == nil)
        // With nothing freed by the item, it is a plain failure: nothing was removed.
        let none = report(failed: 1, results: [outcome("a", "failed", reason: "incomplete", bytes: 0)])
        #expect(!none.didAnything && none.title == "Nothing was cleaned" && none.nothingLine != nil)
    }

    // 3. The nothing line keys on counts, not bytes.
    @Test func aRealDeleteOfZeroBytesIsNotNothingWasRemoved() {
        let r = report(deleted: 1, freed: 0, results: [outcome("a", "deleted", bytes: 0)])
        #expect(r.title == "Cleaned" && r.nothingLine == nil)
        #expect(r.noSpaceLine == "What was removed took no space.")
        let nothing = report(failed: 1, results: [outcome("a", "failed", reason: "remove-failed")])
        #expect(nothing.nothingLine == "Nothing was removed. See below why." && nothing.noSpaceLine == nil)
        let dry = report(deleted: 1, dry: true)
        #expect(dry.nothingLine == nil && dry.noSpaceLine == "What would be removed takes no space.")
    }

    // 4. A failed command does not say the item is still there.
    @Test func aFailedCommandSaysPartOfTheItemMayBeGone() {
        let s = ResultText.words(reason: "command-failed")
        #expect(s == "The tool's command failed. Part of the item may already be gone. Scan again to see what is left.")
        #expect(!s.contains("still there"))
    }

    // 5. The fallback sentence is neutral.
    @Test func theFallbackSentenceDoesNotClaimThePlanLeftTheItemAlone() {
        let failed = ItemOutcome(itemID: "a", path: "/p", state: "failed", reason: "brand-new", bytes: 0, trashedTo: "")
        #expect(failed.reasonText == "Preen has no sentence for this result. Its log has the details.")
        #expect(!failed.reasonText.contains("left this alone"))
    }

    // 6. A file under /Library is not promised a removal.
    @Test func aSystemFileOfAnInstalledAppIsOnlyListed() {
        var it = ItemBody(id: "s")
        it.part = "system"; it.app = "com.acme.foo"; it.path = "/Library/LaunchDaemons/com.acme.foo.plist"
        let note = AppText.systemNote(it)
        #expect(note.text == "Needs an administrator. Preen lists it but does not remove it." && note.commands.isEmpty)
        #expect(!note.text.contains("removes it after"))
    }

    // 8. A second press of Restart does nothing while the first is going.
    @Test func aSecondRestartWhileOneRunsStartsNoSecondHelper() async {
        let e = ScriptedEngine()
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                            modules: [HelloModule(id: "cleanup", title: "Cleanup")]))
        let app = AppModel(client: e, preferences: kitDevPrefs())
        await app.start()
        e.gateRestart()
        let first = Task { await app.restartEngine() }
        await waitUntil("the first restart to begin") { app.isRestarting }
        await app.restartEngine()
        #expect(e.restarts == 0, "the second press did not restart anything")
        e.releaseRestart()
        await first.value
        #expect(e.restarts == 1 && !app.isRestarting && app.state == .ready)
        await app.restartEngine()
        #expect(e.restarts == 2, "a press after the first has ended works again")
    }

    // 9. The Overview's Done screen tells the truth with one count for each thing.
    @Test func theOverviewDoneScreenCountsOnceAndTheTickIsHonest() {
        var s = report(deleted: 1, trashed: 0, skipped: 1, failed: 1, freed: 100,
                       results: [outcome("a", "deleted"), outcome("b", "skipped", reason: "owner-running"),
                                 outcome("c", "failed", reason: "remove-failed")],
                       rejections: [Rejection(itemID: "d", path: "/p/d", title: "D", reason: "needs-confirmation", detail: "")])
        s.leftByChoice = [Confirmation(itemID: "e", title: "E", path: "/p/e", size: 1)]
        var r = OverviewReport(storage: s)
        r.startup = [OverviewStartupOutcome(row: "r1", label: "l", name: "N", program: "", state: "refused", reason: "changed",
                                            detail: "", trashedTo: "", dryRun: false, would: []),
                     OverviewStartupOutcome(row: "r2", label: "l2", name: "N2", program: "", state: "done", reason: "",
                                            detail: "", trashedTo: "", dryRun: false, would: [])]
        r.startupRejections = [OverviewStartupRejection(row: "r3", name: "N3", reason: "not-broken", detail: "")]
        // Left alone: the skipped item, the plan's refusal, the item left off, the startup refusal, the startup rejection.
        #expect(r.leftAloneCount == 5)
        #expect(r.failedStorage.count == 1 && r.startupHandled.map(\.row) == ["r2"] && r.startupLeftAlone.map(\.row) == ["r1"])
        #expect(!r.wentWell && r.problemCount >= 4)
        #expect(OverviewText.doneTitle(r) == "Clean finished, 1 item failed")
        // Nothing wrong: a tick and the plain title.
        var ok = OverviewReport(storage: report(deleted: 1, freed: 100, results: [outcome("a", "deleted")]))
        ok.startup = []
        #expect(ok.wentWell && OverviewText.doneTitle(ok) == "Clean finished")
        // Nothing removed at all is not "finished" with a tick.
        let none = OverviewReport(storage: report(failed: 1, results: [outcome("a", "failed", reason: "remove-failed")]))
        #expect(!none.wentWell && OverviewText.doneTitle(none) == "Nothing was cleaned")
    }

    // 11. A plan that is too old because the scan expired says "Scan Again".
    @Test func anExpiredScanAtTheYesSaysScanAgain() async {
        let e = ScriptedEngine()
        var good = item("a", size: 100)
        good.remove = "trash"; good.canDeletePermanently = true; good.risk = "review"
        e.script("scan", scanSteps([good], groups: [group("g1", items: 1, size: 100)]))
        let clock = Clock()
        let m = makeModel(e, clock: clock, developerMode: false, supportsPermanentDelete: true)
        await m.scan()
        m.setRemoval(.deletePermanently)
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
            accepted: [AcceptedBody(item: "a", action: "delete-permanently")], removal: "delete-permanently",
            totals: [PlanTotal(action: "delete-permanently", items: 1, bytes: 100)])))])
        await m.clean()
        clock.advance(16 * 60)
        await m.confirmPlan()
        #expect(m.planNotice == EngineText.planTooOldNewScan && m.planNotice?.hasSuffix("Scan again.") == true)
        #expect(e.requests.filter { $0.type == "execute" }.isEmpty)
    }

    // 13. Two leftovers never share one name.
    @Test func twoLeftoversWithTheSameNameAreToldApartByTheirIDs() {
        func leftover(_ id: String, app: String, path: String) -> ItemBody {
            var i = ItemBody(id: id)
            i.app = app; i.appName = app; i.path = path
            return i
        }
        let a = leftover("1", app: "com.one.helper", path: "/p/1")
        let b = leftover("2", app: "com.two.helper", path: "/p/2")
        let c = leftover("3", app: "com.one.helper", path: "/p/3")
        let d = leftover("4", app: "com.gone.virtualbox", path: "/p/4")
        let names = AppText.leftoverNames([a, b, c, d])
        #expect(names["1"] == "one.helper" && names["2"] == "two.helper")
        #expect(names["3"] == names["1"], "two parts of one app keep one name")
        #expect(names["4"] == "Virtualbox", "a name that is alone stays as it was")
        #expect(Set(names.values).count == 3)
    }

    // 14. Items the person's Stop left alone are not problems.
    @Test func itemsNotReachedBecauseOfStopAreNotProblemsAndSaySo() {
        let r = report(deleted: 1, skipped: 2, freed: 10,
                       results: [outcome("a", "deleted"), outcome("b", "skipped", reason: "cancelled"), outcome("c", "skipped", reason: "cancelled")])
        #expect(r.problemCount == 0 && r.title == "Cleaned" && r.wentWell)
        #expect(r.stoppedCount == 2 && r.stoppedLine == "You stopped the clean before these were reached: 2 items were left as they were.")
        #expect(r.leftAlone.count == 2, "they are still listed")
        let mixed = report(deleted: 1, skipped: 2, freed: 10,
                           results: [outcome("a", "deleted"), outcome("b", "skipped", reason: "cancelled"), outcome("c", "skipped", reason: "owner-running")])
        #expect(mixed.problemCount == 1)
        #expect(report(skipped: 1, results: [outcome("a", "skipped", reason: "cancelled")]).stoppedLine?.contains("1 item was left as it was") == true)
    }
}

// MARK: Sizes and the first-launch screen

private func swiftSources(from file: String = #filePath) -> [(String, String)] {
    var dir = URL(fileURLWithPath: file).deletingLastPathComponent()
    for _ in 0..<10 {
        let src = dir.appendingPathComponent("Sources")
        if FileManager.default.fileExists(atPath: src.appendingPathComponent("PreenKit").path) {
            var out: [(String, String)] = []
            for sub in ["PreenKit", "PreenUI"] {
                let d = src.appendingPathComponent(sub)
                for f in (try? FileManager.default.contentsOfDirectory(atPath: d.path)) ?? [] where f.hasSuffix(".swift") {
                    if let s = try? String(contentsOf: d.appendingPathComponent(f), encoding: .utf8) { out.append((sub + "/" + f, s)) }
                }
            }
            return out
        }
        dir.deleteLastPathComponent()
    }
    return []
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct SizeUnitTests {
    private static let wrong = #"\b(kB|KiB|MiB|GiB|TiB|PiB)\b"#

    @Test func noSizeIsEverWrittenWithAUnitOtherThanTheFindersDecimalOnes() {
        for bytes: Int64 in [0, 1, 999, 1_000, 12_345, 999_999, 1_000_000, 123_456_789, 4_000_000_000, 1_030_000_000, 5_000_000_000_000, Int64.max] {
            let s = SizeText.format(bytes)
            #expect(s.range(of: Self.wrong, options: .regularExpression) == nil, Comment(rawValue: s))
            #expect(s.range(of: #"^\d+(\.\d+)? (bytes?|KB|MB|GB|TB|PB)$"#, options: .regularExpression) != nil, Comment(rawValue: s))
        }
        #expect(SizeText.format(12_345) == "12.3 KB" && SizeText.format(1_030_000_000) == "1.03 GB")
        #expect(MemoryText.size(16 * 1024 * 1024 * 1024) == "16.0 GB")
    }

    @Test func noSourceFileOfTheAppWritesAnotherUnitOnTheScreen() throws {
        let files = swiftSources()
        #expect(files.count > 30, "the sources were read: \(files.count)")
        for (name, text) in files {
            // Comments may talk about units; strings that reach the screen may not.
            for line in text.split(separator: "\n") where !line.trimmingCharacters(in: .whitespaces).hasPrefix("//") {
                #expect(line.range(of: Self.wrong, options: .regularExpression) == nil, "\(name): \(line)")
            }
        }
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct FirstLaunchTextTests {
    @Test func theScreenIsATitleTwoShortLinesAndTwoButtons() {
        #expect(FirstLaunchText.title == "Let Preen see everything")
        let withList = FirstLaunchText.readLine(unreadable: ["Trash"])
        let without = FirstLaunchText.readLine(unreadable: [])
        for line in [withList, without, FirstLaunchText.withoutLine] { #expect(line.count < 120, Comment(rawValue: line)) }
        #expect(FirstLaunchText.withoutLine.contains("works without it") && FirstLaunchText.withoutLine.contains("cannot read some groups"))
        #expect(withList.contains("read these folders") && without.contains("folders that macOS protects"))
        #expect(FirstLaunchText.openSettingsButton == "Open System Settings" && FirstLaunchText.continueButton == "Continue Without It")
        for text in [FirstLaunchText.title, withList, without, FirstLaunchText.withoutLine] { #expect(!text.contains("\u{2014}")) }
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct ReportTitleTests {
    // A problem is a failed item, or one left alone for a reason other than gone, ignored or stopped.
    @Test func leftAloneIsNotCalledAProblemAndAFailureIs() {
        let left = report(deleted: 1, skipped: 2, freed: 10, results: [outcome("a", "deleted"),
            outcome("b", "skipped", reason: "owner-running"), outcome("c", "skipped", reason: "changed")])
        #expect(left.title == "Clean finished. 2 items were left alone.")
        let both = report(deleted: 1, skipped: 1, failed: 1, freed: 10, results: [outcome("a", "deleted"),
            outcome("b", "skipped", reason: "changed"), outcome("c", "failed", reason: "trash-failed")])
        #expect(both.title == "Clean finished, 1 item failed" && !both.wentWell)
    }
}

@Suite struct StillThereTests {
    @Test func aDeleteMacOSStoppedSaysSoInPlainWords() {
        #expect(ResultText.text(reason: "incomplete", detail: "part of it was deleted and cannot be put back; 2 entries are left at the path; the first cause: permission denied")
                == "Part of it was deleted and cannot be put back. 2 files are still there: macOS did not allow it.")
    }
}
