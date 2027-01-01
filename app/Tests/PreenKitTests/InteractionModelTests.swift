import Foundation
import Testing
@testable import PreenKit

// The model side of the interaction mechanics. Names and paths are
// shown safely; a long list is sorted once per input; a large scan reaches the
// screen in a few steps and loses no item; Stop and the plan phase have their own
// state; the menu commands know when they can act; the window opens on the last screen.

private func bigItems(_ n: Int, group: String = "g1") -> [ItemBody] {
    var out: [ItemBody] = []
    out.reserveCapacity(n)
    for i in 0..<n {
        let size = Int64((i * 7919) % 100_000 + 1)
        var date: String? = nil
        if i % 5 != 0 {
            let month = 1 + i % 9, day = 10 + i % 18, hour = i % 10, minute = 10 + i % 6
            date = "2026-0\(month)-\(day)T0\(hour):\(minute):00Z"
        }
        out.append(ItemBody(id: "i\(i)", path: "/Users/t/Library/Caches/app\(i % 97)/item-\(i)", rule: "r", module: "cleanup",
                            group: group, title: "Item \(i)", risk: "safe", remove: "delete", preselected: i % 3 == 0,
                            sizeOnDisk: size, nominalSize: 1, lastUsed: date))
    }
    return out
}

@MainActor
private func scannedBig(_ n: Int, _ e: ScriptedEngine = ScriptedEngine()) async -> ModuleModel {
    e.script("scan", scanSteps(bigItems(n), groups: [group("g1", items: n, size: Int64(n) * 50_000)]))
    let m = makeModel(e)
    await m.scan()
    return m
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct DisplayTextTests {
    @Test func aRightToLeftOverrideIsTakenOutOfAName() {
        let crafted = "invoice\u{202E}gpj.exe"
        let shown = DisplayText.safe(crafted)
        #expect(!shown.unicodeScalars.contains { $0.value == 0x202E })
        #expect(shown == "invoice?gpj.exe")
        for v in [0x202A, 0x202B, 0x202C, 0x202D, 0x2066, 0x2067, 0x2068, 0x2069] as [UInt32] {
            let s = "a" + String(Character(Unicode.Scalar(v)!)) + "b"
            #expect(DisplayText.safe(s) == "a?b", "U+\(String(v, radix: 16)) must not reach the screen")
        }
    }

    @Test func aPersianNameWithAZeroWidthNonJoinerIsUnchanged() {
        let name = "می\u{200C}خواهم"
        #expect(name.unicodeScalars.contains { $0.value == 0x200C })
        #expect(DisplayText.safe(name) == name)
        #expect(AppText.visible(name) == name)
        #expect(StartupText.visible(name) == name)
    }

    @Test func anEmojiSequenceWithAJoinerIsUnchanged() {
        let family = "\u{1F468}\u{200D}\u{1F469}\u{200D}\u{1F467}"
        #expect(DisplayText.safe(family) == family)
        #expect(DisplayText.safe("Photos \(family).app") == "Photos \(family).app")
    }

    @Test func hiddenAndControlCharactersAreReplaced() {
        #expect(DisplayText.safe("a\u{200B}b") == "a?b")
        #expect(DisplayText.safe("a\u{FEFF}b") == "a?b")
        #expect(DisplayText.safe("a\nb\tc") == "a?b?c")
        #expect(DisplayText.safe("a\u{2028}b") == "a?b")
        #expect(DisplayText.safe("plain name.app") == "plain name.app")
        // Startup shows a line break as a space, as it always did.
        #expect(StartupText.visible("a\nb") == "a b")
    }

    @Test func aLongPathIsCutInTheMiddleAndKeepsItsEnd() {
        let path = "/Users/t/" + String(repeating: "deep/", count: 58) + "last-folder-name.cache"
        #expect(path.count > 300)
        let shown = DisplayText.path(path, limit: 100)
        #expect(shown.count == 100)
        #expect(shown.contains("\u{2026}"))
        #expect(shown.hasPrefix("/Users/t/deep/"))
        #expect(shown.hasSuffix("last-folder-name.cache"))
        // A short path is left as it is, and so is one at the limit.
        #expect(DisplayText.path("/Users/t/x") == "/Users/t/x")
        #expect(DisplayText.path(String(repeating: "a", count: 240)).count == 240)
        #expect(DisplayText.path(path).count == 240)
    }

    @Test func aCutNeverSplitsAnEmojiSequence() {
        let family = "\u{1F468}\u{200D}\u{1F469}\u{200D}\u{1F467}"
        let path = String(repeating: family, count: 200)
        let shown = DisplayText.path(path, limit: 51)
        #expect(shown.count == 51)
        #expect(shown.hasPrefix(family) && shown.hasSuffix(family))
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct SortOncePerInputTests {
    @Test func aListOf5000IsSortedOnceForTheSameInputsWhateverIsRedrawn() async {
        let m = await scannedBig(5_000)
        #expect(m.items.count == 5_000)
        #expect(m.arrangeRuns == 0)
        var first: [ItemBody] = []
        for _ in 0..<20 { first = m.arrangedItems(inGroup: "g1") }
        #expect(m.arrangeRuns == 1, "twenty redraws, one sort")
        #expect(first.count == 5_000)
        #expect(first.first!.sizeOnDisk >= first.last!.sizeOnDisk)
        // A new sort is one more.
        m.reviewSort = .name
        for _ in 0..<20 { _ = m.arrangedItems(inGroup: "g1") }
        #expect(m.arrangeRuns == 2)
        // A new search text is one more, and its result is filtered.
        m.reviewQuery = "item-12"
        var hits: [ItemBody] = []
        for _ in 0..<20 { hits = m.arrangedItems(inGroup: "g1") }
        #expect(m.arrangeRuns == 3)
        #expect(!hits.isEmpty && hits.allSatisfy { $0.path.contains("item-12") })
        // Typing spaces around the same text is the same input.
        m.reviewQuery = "  item-12 "
        _ = m.arrangedItems(inGroup: "g1")
        #expect(m.arrangeRuns == 3)
        // Back to a list seen before: it is kept, not made again.
        m.reviewQuery = ""
        m.reviewSort = .size
        _ = m.arrangedItems(inGroup: "g1")
        #expect(m.arrangeRuns == 3, "a list made before and not out of date is kept")
    }

    @Test func aChangeOfTheItemsMakesTheListAgainOnce() async {
        let m = await scannedBig(2_000)
        _ = m.arrangedItems(inGroup: "g1")
        _ = m.arrangedItems(inGroup: "g1")
        #expect(m.arrangeRuns == 1)
        m.items.removeFirst()
        for _ in 0..<5 { _ = m.arrangedItems(inGroup: "g1") }
        #expect(m.arrangeRuns == 2, "the items changed: one more sort, not five")
        #expect(m.arrangedItems(inGroup: "g1").count == 1_999)
    }

    @Test func theDateSortReadsEachDateTextOnceAndNeverAgain() async {
        let m = await scannedBig(5_000)
        m.reviewSort = .date
        let before = DateParser.shared.reads
        let sorted = m.arrangedItems(inGroup: "g1")
        let firstReads = DateParser.shared.reads - before
        // At most one read per distinct text (a few hundred), not one per comparison (tens of thousands).
        let distinct = Set(m.items.compactMap(\.lastUsed)).count
        #expect(firstReads <= distinct, "\(firstReads) reads for \(distinct) distinct dates")
        // Dated items first, newest first; the ones with no date last.
        let dated = sorted.prefix { $0.lastUsed != nil }
        #expect(dated.count == m.items.filter { $0.lastUsed != nil }.count)
        let dates = dated.compactMap { AppList.date($0.lastUsed) }
        #expect(dates == dates.sorted(by: >))
        // Another search over the same items reads nothing new.
        let mid = DateParser.shared.reads
        m.reviewQuery = "item-1"
        _ = m.arrangedItems(inGroup: "g1")
        #expect(DateParser.shared.reads == mid)
    }

    @Test func theDateSortOf20000ItemsIsFast() {
        let items = bigItems(20_000)
        // The time of this thread's own work: the clock on the wall also counts the wait for a busy Mac.
        let start = clock_gettime_nsec_np(CLOCK_THREAD_CPUTIME_ID)
        let out = ReviewList.arrange(items, query: "", sort: .date)
        let took = Double(clock_gettime_nsec_np(CLOCK_THREAD_CPUTIME_ID) - start) / 1e9
        #expect(out.count == 20_000)
        quick(.seconds(took), under: .seconds(2))
    }

    @Test func theAppsListIsMadeOncePerFilterSortAndSearch() async {
        let e = ScriptedEngine()
        let apps: [ItemBody] = (0..<300).flatMap { i -> [ItemBody] in
            ["bundle", "caches"].map { part in
                ItemBody(id: "\(part)\(i)", path: "/Applications/App\(i).app/\(part)", rule: "apps.\(part)", module: "applications",
                         group: "installed-apps", title: part, risk: "safe", remove: "trash", preselected: false,
                         sizeOnDisk: Int64(i + 1) * 1_000, nominalSize: 1, appKey: "k\(i)", app: "com.example.app\(i)",
                         appName: "App \(i)", part: part, appDefault: true)
            }
        }
        e.script("scan", scanSteps(apps, groups: [group("installed-apps", items: apps.count, size: 1)]))
        let m = ModuleModel(id: "applications", title: "Applications", summary: "s", groups: [], client: e,
                            now: { Date() }, preferences: kitDevPrefs())
        await m.scan()
        let base = m.arrangeRuns
        for _ in 0..<30 { _ = m.appListing }
        #expect(m.arrangeRuns == base + 1)
        #expect(m.appListing.allApps.count == 300)
        m.appQuery = "App 17"
        let found = m.appListing
        #expect(m.arrangeRuns == base + 1, "a search filters the list already sorted")
        #expect(!found.apps.isEmpty && found.apps.count < 300 && found.allApps.count == 300)
        m.appSort = .name
        for _ in 0..<30 { _ = m.appListing }
        #expect(m.arrangeRuns == base + 2)
        m.appFilter = .unused
        _ = m.appListing
        #expect(m.arrangeRuns == base + 3)
    }

    @Test func theSearchAndSortOfAReviewOutliveTheViewAndEndWithTheScan() async {
        let m = await scannedBig(50)
        m.reviewQuery = "item-4"
        m.reviewSort = .name
        m.appQuery = "zoom"
        // Nothing here is the view's: a view made again finds them as they were.
        #expect(m.reviewQuery == "item-4" && m.reviewSort == .name && m.appQuery == "zoom")
        m.startOver()
        #expect(m.reviewQuery.isEmpty && m.reviewSort == .size && m.appQuery.isEmpty)
    }

    @Test func theStartupListIsFilteredAndSortedOnceForTheSameInputs() async {
        let e = ScriptedEngine()
        let rows: [StartupRowBody] = (0..<200).map { i in
            StartupRowBody(id: "r\(i)", kind: "agent", scope: "user", label: "com.example.item\(i)",
                           plist: "/Users/t/Library/LaunchAgents/com.example.item\(i).plist", app: "", appName: "",
                           program: "/usr/local/bin/tool\(i)", programState: "present", starts: ["at load"],
                           enabled: i % 2 == 0 ? "on" : "off", loaded: "yes", running: "no", broken: false, brokenWhy: "",
                           change: "you", whyNot: "", locks: [])
        }
        e.script("startup", [.event(.startup(StartupEvent(requestID: "x", snapshot: "s", taken: "2026-11-15T10:00:00Z",
                                                          rows: rows, notes: StartupNotes())))])
        let m = StartupModel(client: e, now: { Date() })
        await m.screenAppeared()
        for _ in 0..<25 { _ = m.sections }
        #expect(m.sectionRuns == 1)
        m.search = "item1"
        for _ in 0..<25 { _ = m.sections }
        #expect(m.sectionRuns == 2)
        m.filter = .on
        _ = m.sections
        #expect(m.sectionRuns == 3)
        #expect(m.sections.flatMap(\.rows).allSatisfy { $0.enabled == "on" })
    }
}

/// Counts how often the model asks for the date.
private final class EventCount: @unchecked Sendable {
    private let lock = NSLock()
    private var n = 0
    var count: Int { lock.withLock { n } }
    func tick() -> Date {
        lock.withLock { n += 1 }
        return Date(timeIntervalSince1970: 1_000_000)
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct ScanBatchingTests {
    @Test func aScanOf5000ItemsReachesTheScreenInAFewStepsAndLosesNone() async {
        let e = ScriptedEngine()
        e.script("scan", [.hold])
        // Both clocks stand still until the test moves them, so the load of the Mac changes nothing.
        let clock = MemoryClock(), events = EventCount()
        let base = ContinuousClock.now, start = clock.date
        let m = ModuleModel(id: "cleanup", title: "Cleanup", client: e, now: { events.tick() },
                            preferences: Preferences(store: MemoryPreferenceStore()),
                            scanNow: { base.advanced(by: .seconds(clock.date.timeIntervalSince(start))) },
                            scanTicker: clock)
        let t = Task { await m.scan() }
        let all = bigItems(5_000)
        var sent = 0
        // The model reads its date once when the scan starts and once for every event it takes in.
        func send(upTo n: Int) async {
            for i in sent..<n { e.push(.item(ItemEvent(requestID: "x", item: all[i]))) }
            sent = n
            await waitUntil("\(n) items taken in") { events.count == n + 1 }
        }
        // The first item is shown at once, the rest of its batch when the wait ends.
        await send(upTo: 1_000)
        #expect(m.scanPublishes == 1 && m.items.count == 1)
        for (step, n) in [1_000, 2_000, 3_000, 4_000, 4_998].enumerated() {
            if step > 0 { await send(upTo: n) }
            #expect(m.scanPublishes == step + 1, "nothing is shown before the wait ends")
            await waitUntil("the wait") { clock.sleepers == 1 }
            clock.advance(0.125)
            await waitUntil("batch \(step + 1)") { m.items.count == n }
            #expect(m.scanPublishes == step + 2)
        }
        // After a quiet moment the next item is shown at once; the one right behind it is held.
        clock.advance(0.125)
        await send(upTo: 4_999)
        #expect(m.scanPublishes == 7 && m.items.count == 4_999)
        await send(upTo: 5_000)
        #expect(m.scanPublishes == 7 && m.items.count == 4_999)
        // The end of the scan shows what is held.
        e.push(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", state: "finished",
                                       groups: [group("g1", items: 5_000, size: 5_000 * 50_000)])))
        e.finishHeld()
        await finish(t)
        #expect(m.scanPublishes == 8)
        #expect(m.state == .results)
        #expect(m.items.count == 5_000)
        #expect(m.items.map(\.id) == (0..<5_000).map { "i\($0)" }, "every item arrived, in order")
        let expected = all.reduce(Int64(0)) { $0 + $1.sizeOnDisk }
        #expect(m.items.reduce(Int64(0)) { $0 + $1.sizeOnDisk } == expected)
    }

    @Test func itemsThatArriveSlowlyAreShownWithoutAnotherEvent() async {
        let e = ScriptedEngine()
        e.script("scan", [.event(.item(ItemEvent(requestID: "x", item: item("a")))), .hold])
        let m = makeModel(e)
        let t = Task { await m.scan() }
        await waitUntil { m.state == .scanning(items: 1, bytes: 100) }
        for id in ["b", "c", "d"] { e.push(.item(ItemEvent(requestID: "x", item: item(id)))) }
        // No event follows: the batch is shown by itself, within a moment.
        await waitUntil { m.state == .scanning(items: 4, bytes: 400) }
        #expect(m.items.count == 4)
        e.push(scanDone(state: "finished"))
        e.finishHeld()
        await finish(t)
        #expect(m.state == .results)
        #expect(m.items.count == 4)
    }

    @Test func aCancelledScanDropsWhatWasHeld() async {
        let e = ScriptedEngine()
        e.script("scan", [.event(.item(ItemEvent(requestID: "x", item: item("a")))),
                          .event(.item(ItemEvent(requestID: "x", item: item("b")))), .hold])
        e.onCancel = [scanDone(state: "cancelled")]
        let m = makeModel(e)
        let t = Task { await m.scan() }
        await waitUntil { if case .scanning(let n, _) = m.state { n >= 1 } else { false } }
        await m.cancel()
        await finish(t)
        #expect(m.state == .start && m.items.isEmpty)
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct WaitingStateTests {
    @Test func stopTwiceSendsOneCancelAndSaysStopping() async {
        let e = ScriptedEngine()
        e.script("scan", [.event(.item(ItemEvent(requestID: "x", item: item("a")))), .hold])
        let m = makeModel(e)
        let t = Task { await m.scan() }
        await waitUntil { m.state == .scanning(items: 1, bytes: 100) }
        #expect(!m.isStopping)
        await m.cancel()
        // The engine answers only when the test says so; an answer at once could end the scan before this look.
        #expect(m.isStopping)
        await m.cancel()
        e.push(scanDone(state: "cancelled"))
        e.finishHeld()
        await finish(t)
        #expect(e.requests.filter { if case .cancel = $0 { true } else { false } }.count == 1)
        #expect(m.state == .start && !m.isStopping)
    }

    @Test func thePlanPhaseHasItsOwnFlagUntilTheRunStarts() async {
        let e = ScriptedEngine()
        let (m, _, _) = await scanned(e)
        e.script("plan", [.hold])
        e.script("execute", [.hold])
        let t = Task { await m.clean() }
        await waitUntil { if case .running = m.state { true } else { false } }
        #expect(m.isPreparingPlan, "the plan is being made: nothing has run")
        e.push(.planReady(PlanReadyEvent(requestID: "x", plan: "p1", accepted: [AcceptedBody(item: "a", action: "delete"),
                                                                                  AcceptedBody(item: "b", action: "delete")])))
        e.finishHeld()
        await waitUntil("the run to start") { !m.isPreparingPlan }
        if case .running(let done, let total, _, _) = m.state { #expect(done == 0 && total == 2) } else { Issue.record("not running: \(m.state)") }
        for id in ["a", "b"] {
            e.push(.result(ResultEvent(requestID: "x", item: id, path: "/Users/t/\(id)", state: "deleted", reason: "", bytes: 0, dryRun: true)))
        }
        e.push(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(deleted: 2, freedBytes: 300, dryRun: true))))
        e.finishHeld()
        await finish(t)
        if case .done = m.state {} else { Issue.record("not done: \(m.state)") }
        #expect(!m.isPreparingPlan)
    }

    @Test func stopDuringThePlanPhaseSaysStoppingAndStartsNoRun() async {
        let e = ScriptedEngine()
        let (m, _, _) = await scanned(e)
        e.script("plan", [.hold])
        let t = Task { await m.clean() }
        await waitUntil { m.isPreparingPlan }
        await m.cancel()
        #expect(m.isStopping)
        e.push(.planReady(PlanReadyEvent(requestID: "x", plan: "p1", accepted: [AcceptedBody(item: "a", action: "delete")])))
        e.finishHeld()
        await finish(t)
        #expect(!e.requests.contains { if case .execute = $0 { true } else { false } }, "the run was not started")
        if case .done(let r) = m.state { #expect(r.cancelledBeforeRun) } else { Issue.record("not done: \(m.state)") }
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct MenuCommandModelTests {
    private func hello() -> HelloEvent {
        HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                   modules: [HelloModule(id: "cleanup", title: "Cleanup"), HelloModule(id: "applications", title: "Applications"),
                             HelloModule(id: "developer", title: "Developer")],
                   capabilities: ["memory", "startup"])
    }

    private func ready(_ e: ScriptedEngine = ScriptedEngine(), store: MemoryPreferenceStore = MemoryPreferenceStore()) async -> AppModel {
        e.helloResult = .success(hello())
        let app = AppModel(client: e, preferences: Preferences(store: store))
        await app.start()
        return app
    }

    private func group1() -> [GroupBody] { [group("g1", items: 3, size: 600)] }

    private func scanScript(_ e: ScriptedEngine) {
        e.script("scan", scanSteps([item("a", size: 100), item("b", size: 200), item("c", size: 300, pre: false)], groups: group1()))
    }

    @Test func theSidebarOrderIsOneListForTheSidebarAndTheViewMenu() async {
        let app = await ready()
        #expect(app.sidebarOrder == ["cleanup", "applications", "memory", "startup", "developer"])
        #expect(app.screenName("cleanup") == "Junk Files" && app.screenName("developer") == "Code and Builds")
    }

    @Test func sidebarSwitchesWhileAModuleScans() async {
        let e = ScriptedEngine()
        let app = await ready(e)
        #expect(app.switchBlockedReason == nil && app.canSwitchScreen)
        e.script("scan", [.event(.item(ItemEvent(requestID: "x", item: item("a")))), .hold])
        e.onCancel = [scanDone(state: "cancelled")]
        let m = app.modules[0]
        let t = Task { await m.scan() }
        await waitUntil { m.state == .scanning(items: 1, bytes: 100) }
        #expect(app.switchBlockedReason == nil && app.canSwitchScreen && app.screenIsScanning(m.id))
        #expect(app.chooseScreen("developer"))
        #expect(app.selectedModuleID == "developer")
        // The scan goes on while its screen is hidden; Stop acts on the screen shown, which has nothing to stop.
        #expect(m.state == .scanning(items: 1, bytes: 100) && !app.canStop)
        #expect(app.chooseScreen(m.id) && app.canStop)
        await app.stopCurrent()
        await finish(t)
        #expect(!app.screenIsScanning(m.id))
    }

    @Test func aWaitingQuestionGivesItsReason() async {
        let e = ScriptedEngine()
        let clock = Clock()
        e.helloResult = .success(hello())
        let app = AppModel(client: e, now: { clock.date }, preferences: kitDevPrefs())
        await app.start()
        scanScript(e)
        let m = app.modules[0]
        await m.scan()
        m.setDryRun(false)
        await m.clean()
        #expect(m.cleanPrompt != nil)
        #expect(app.switchBlockedReason?.hasPrefix("A question is waiting") == true)
        m.cancelCleanPrompt()
        #expect(app.switchBlockedReason == nil)
    }

    @Test func scanAgainStartsOverAndScansTheShownModule() async {
        let e = ScriptedEngine()
        let app = await ready(e)
        scanScript(e)
        #expect(app.canScanAgain, "a module at its start screen can scan")
        let m = app.modules[0]
        await m.scan()
        #expect(m.state == .results && app.canScanAgain)
        let before = e.requests.filter { $0 == .scan(modules: ["cleanup"]) }.count
        await app.scanAgain()
        #expect(e.requests.filter { $0 == .scan(modules: ["cleanup"]) }.count == before + 1)
        #expect(m.state == .results)
    }

    @Test func scanAgainAndStopAreOffWhereTheyCannotAct() async {
        let e = ScriptedEngine()
        let app = await ready(e)
        #expect(!app.canStop)
        e.script("scan", [.hold])
        e.onCancel = [scanDone(state: "cancelled")]
        let m = app.modules[0]
        let t = Task { await m.scan() }
        await waitUntil { if case .scanning = m.state { true } else { false } }
        #expect(!app.canScanAgain && app.canStop)
        await app.stopCurrent()
        #expect(!app.canStop, "one Stop is enough")
        await finish(t)
        #expect(app.canScanAgain)
    }

    @Test func selectAllAndSelectNoneActOnTheOpenReviewOnly() async {
        let e = ScriptedEngine()
        let app = await ready(e)
        scanScript(e)
        let m = app.modules[0]
        await m.scan()
        #expect(!app.canSelectAll && !app.canSelectNone, "the tiles have no list")
        m.openReview(group: "g1")
        #expect(m.selected == ["a", "b"])
        #expect(app.canSelectAll && app.canSelectNone, "two of three: mixed")
        app.selectAll()
        #expect(m.selected == ["a", "b", "c"])
        #expect(!app.canSelectAll && app.canSelectNone)
        app.selectNone()
        #expect(m.selected.isEmpty)
        #expect(app.canSelectAll && !app.canSelectNone)
        // From mixed, None clears everything.
        m.toggle(m.items[0])
        app.selectNone()
        #expect(m.selected.isEmpty)
    }

    @Test func findIsOnlyOnAScreenWithASearchField() async {
        let e = ScriptedEngine()
        let app = await ready(e)
        scanScript(e)
        let m = app.modules[0]
        #expect(!app.canFind)
        app.requestFind()
        #expect(app.findCount == 0)
        await m.scan()
        #expect(!app.canFind, "the tiles have none")
        m.openReview(group: "g1")
        #expect(app.canFind)
        app.requestFind()
        app.requestFind()
        #expect(app.findCount == 2)
    }
}
