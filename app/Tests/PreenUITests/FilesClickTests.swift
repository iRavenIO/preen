import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Clicks the Large Files screen in a real (off-screen) window, the way a person
/// does: a mouse down and a mouse up at one point, through hit testing. Each point
/// is found from the frame the view reports, never from a guess.
@Suite(.serialized) @MainActor
struct FilesClickTests {
    private let size = NSSize(width: 1100, height: 900)
    private let recorder = FrameRecorder()

    private func host<V: View>(_ view: V) async throws -> NSWindow {
        _ = NSApplication.shared
        let s = size
        let rec = recorder
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: s),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        let hv = NSHostingView(rootView: ZStack { Backdrop(); view }.frame(width: s.width, height: s.height)
            .environment(\.renderNow, Recorded.now).recordingStill(rec).preferredColorScheme(.dark))
        w.contentView = hv
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(300))
        try await settle(w, recorder)
        return w
    }

    private func frame(_ w: NSWindow, _ name: String) -> NSRect? {
        guard let f = recorder.frames[name], let h = w.contentView?.bounds.height else { return nil }
        return NSRect(x: f.minX, y: h - f.maxY, width: f.width, height: f.height)
    }

    private func click(_ w: NSWindow, at p: NSPoint) async throws {
        try await Mouse.click(w, at: p, recorder: recorder)
    }

    private func centre(_ r: NSRect) -> NSPoint { NSPoint(x: r.midX, y: r.midY) }

    private func clickFrame(_ w: NSWindow, _ name: String) async throws {
        try await click(w, at: centre(try #require(frame(w, name), "\(name) was not found")))
    }

    // MARK: Builders

    private func model(_ e: ScreenEngine, clock: TestClock = TestClock(), developer: Bool = false) async -> FilesModel {
        e.helloResult = Recorded.filesHello
        let app = AppModel(client: e, now: { clock.date },
                           preferences: developer ? uiDevPrefs() : Preferences(store: MemoryPreferenceStore()), home: Recorded.home, ownerCheck: UIOwnerCheck())
        await app.start()
        return app.files!
    }

    private func scanned(_ items: [ItemBody], clock: TestClock = TestClock()) async -> (ScreenEngine, FilesModel, TestClock) {
        let e = ScreenEngine()
        e.script("scan", Recorded.filesScan(items))
        let m = await model(e, clock: clock)
        m.chooseFolder("\(Recorded.home)/Movies")
        await m.scan()
        return (e, m, clock)
    }

    private func waitFor(_ what: String, _ cond: () -> Bool) async throws {
        try await waitUntil(what) { cond() }
    }

    @Test func theDownloadsListIsOpenedAndASourceTickIsClicked() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.filesScan(Recorded.downloadsMix(), notes: Recorded.downloadsNotes))
        let m = await model(e)
        m.chooseFolder("\(Recorded.home)/Movies")
        await m.scan()
        let w = try await host(FilesView(model: m)); defer { w.close() }
        #expect(m.list == .largeOld)
        try await clickFrame(w, "files-list:downloads")
        #expect(m.list == .downloads && m.selected.isEmpty)
        try await clickFrame(w, "files-source-tick:airdrop")
        #expect(m.selected == ["d4"])
        try await clickFrame(w, "files-source-tick:airdrop")
        #expect(m.selected.isEmpty)
        // A row is ticked by its own tick; the source tick then shows some.
        try await clickFrame(w, "files-tick:d1")
        #expect(m.selected == ["d1"] && m.sourceTick(m.downloadSources.first { $0.id == "safari" }!) == .mixed)
        try await clickFrame(w, "files-source-tick:safari")
        #expect(m.selected == ["d1", "d2", "d3", "d6"], "the source tick takes every row a person can tick, never-auto d6 too")
        try await clickFrame(w, "files-list:largeOld")
        #expect(m.list == .largeOld && m.selected == ["d1", "d2", "d3", "d6"])
    }

    @Test func selectTheOtherCopiesTicksTwoOfThree() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.filesScan(Recorded.duplicatesMix(), notes: Recorded.duplicatesNotes))
        let m = await model(e)
        m.chooseFolder("\(Recorded.home)/Movies")
        await m.scan()
        await m.scanDuplicates()
        let w = try await host(FilesView(model: m)); defer { w.close() }
        #expect(m.list == .duplicates && m.selected.isEmpty)
        try await clickFrame(w, "files-dup-group:g-film")
        #expect(m.openDuplicateGroup == "g-film")
        try await clickFrame(w, "files-dup-select:g-film")
        #expect(m.selected == ["m2", "m3"], "every copy but the one that stays")
        #expect(m.selection.line == "2 items selected, \(SizeText.format(2_800_000_000)) on disk")
        // The main button says what it acts on.
        // Without this AppKit builds no accessibility tree, unless another test in the process asked for it.
        _ = NSApplication.shared.perform(Selector(("accessibilitySetValue:forAttribute:")),
                                         with: true, with: "AXEnhancedUserInterface")
        var labels: [String] = []
        let content = try #require(w.contentView)
        let wanted = "Move \(SizeText.format(2_800_000_000)) to Trash"
        for _ in 0..<100 where !labels.contains(wanted) {
            try await Task.sleep(for: .milliseconds(10))
            labels = []
            names(content, into: &labels)
        }
        #expect(labels.contains(wanted), "\(labels)")
    }

    private func names(_ node: Any, _ depth: Int = 0, into found: inout [String]) {
        guard depth < 40, let o = node as? NSObject else { return }
        if o.responds(to: Selector(("accessibilityLabel"))), let l = o.value(forKey: "accessibilityLabel") as? String {
            found.append(l)
        }
        guard o.responds(to: Selector(("accessibilityChildren"))) else { return }
        for c in o.value(forKey: "accessibilityChildren") as? [Any] ?? [] { names(c, depth + 1, into: &found) }
    }

    @Test func clickingAFolderOpensItAndBackReturns() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.sizesScan())
        let m = await model(e)
        m.chooseFolder(Recorded.home)
        await m.scan()
        await m.scanSizes()
        m.preferences.sizesView = .list
        let w = try await host(FilesView(model: m)); defer { w.close() }
        #expect(m.list == .sizes && m.shownSizeFolder?.name == "Home")
        try await clickFrame(w, "files-size-row:3")
        #expect(m.shownSizeFolder?.name == "Movies")
        #expect(m.sizeCrumbs.map(\.name) == ["Home", "Movies"], "the breadcrumb reads Home > Movies")
        #expect(m.shownSizeChildren.map(\.name) == ["Wedding.mov", "Trips"])
        try await clickFrame(w, "files-size-back")
        #expect(m.shownSizeFolder?.name == "Home" && m.sizeCrumbs.map(\.name) == ["Home"])
        #expect(m.canSizeGoForward)
    }

    // MARK: The start screen

    @Test func aQuickFolderIsChosenByAClickAndStillNeedsTheScanButton() async throws {
        let e = ScreenEngine()
        let m = await model(e)
        let w = try await host(FilesView(model: m)); defer { w.close() }
        #expect(m.folder == nil)
        try await clickFrame(w, "files-scan")
        #expect(m.state == .start && e.filesScanRequests.isEmpty, "no folder, no scan")
        try await clickFrame(w, "files-quick:Movies")
        #expect(m.folder == "\(Recorded.home)/Movies" && m.state == .start && e.filesScanRequests.isEmpty)
        try await clickFrame(w, "files-quick:Downloads")
        #expect(m.folder == "\(Recorded.home)/Downloads")
        for name in ["Desktop", "Music", "Pictures", "Documents"] {
            try await clickFrame(w, "files-quick:\(name)")
            #expect(m.folder == "\(Recorded.home)/\(name)", Comment(rawValue: name))
        }
    }

    @Test func theTenMegabyteAndFiveGigabyteChoicesAreClicked() async throws {
        let m = await model(ScreenEngine())
        let w = try await host(FilesView(model: m)); defer { w.close() }
        for (title, floor) in [("10 MB", FilesText.SizeFloor.mb10), ("5 GB", .gb5), ("100 MB", .mb100)] {
            try await clickFrame(w, "files-size:\(title)")
            #expect(m.sizeFloor == floor, Comment(rawValue: title))
        }
    }

    @Test func theAllowAccessButtonShowsOnlyAfterAFolderMacOSKeptPreenOutOf() async throws {
        // The button opens System Settings, so this test looks at it and does not press it.
        let e = ScreenEngine()
        let folder = "\(Recorded.home)/Desktop"
        e.script("scan", [.event(.error(ErrorEvent(requestID: "x", code: "bad-request",
            message: "scanner: files option: search folder refused: \(folder) cannot be read: lstat \(folder): operation not permitted")))])
        let m = await model(e)
        let w = try await host(FilesView(model: m)); defer { w.close() }
        #expect(frame(w, "files-start-allow-access") == nil)
        try await clickFrame(w, "files-quick:Desktop")
        try await clickFrame(w, "files-scan")
        try await waitFor("the refusal") { m.startNeedsAccess }
        try await Task.sleep(for: .milliseconds(200))
        let b = try #require(frame(w, "files-start-allow-access"), "no Allow Access button")
        #expect(b.width >= 40 && b.height >= 20, "a hit area too small: \(b)")
    }

    @Test func theSizeAndAgeControlsAreClickedAndTheScanSendsWhatTheyChose() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.filesScan([Recorded.fileItem("a", "a.mov", mb: 100, days: 400)]))
        let m = await model(e)
        let w = try await host(FilesView(model: m)); defer { w.close() }
        try await clickFrame(w, "files-quick:Documents")
        try await clickFrame(w, "files-size:500 MB")
        #expect(m.sizeFloor == .mb500)
        try await clickFrame(w, "files-size:1 GB")
        #expect(m.sizeFloor == .gb1)
        try await clickFrame(w, "files-age:2 years")
        #expect(m.age == .twoYears)
        try await clickFrame(w, "files-age:1 year")
        #expect(m.age == .oneYear)
        try await clickFrame(w, "files-scan")
        try await waitFor("the scan") { m.state == .list }
        #expect(e.filesScanRequests == [.init(folder: "\(Recorded.home)/Documents", minSize: 1_000_000_000, recentDays: 7)])
    }

    // MARK: Ticking

    @Test func aRowIsTickedAtItsFarLeftMiddleAndFarRightAndItsTickKeepsItsOwnClick() async throws {
        let (_, m, _) = await scanned(Recorded.filesMix())
        let w = try await host(FilesView(model: m)); defer { w.close() }
        let row = try #require(frame(w, "files-row:film"), "the row was not found")
        let tick = try #require(frame(w, "files-tick:film"))
        #expect(tick.width >= TickBox.target && tick.height >= TickBox.target)
        // Far left: the edge of the row, left of the tick.
        try await click(w, at: NSPoint(x: row.minX + 2, y: row.midY))
        #expect(m.selected == ["film"], "far left")
        // The middle of the row.
        try await click(w, at: NSPoint(x: row.midX, y: row.midY))
        #expect(m.selected.isEmpty, "middle")
        // Far right: past the size, at the edge.
        try await click(w, at: NSPoint(x: row.maxX - 2, y: row.midY))
        #expect(m.selected == ["film"], "far right")
        // The tick itself ticks once, not twice.
        try await click(w, at: centre(tick))
        #expect(m.selected.isEmpty, "the tick")
        try await click(w, at: centre(tick))
        #expect(m.selected == ["film"], "the tick again")
    }

    @Test func aRowThatCannotBeSelectedHasNoTickAndAClickDoesNothing() async throws {
        let (_, m, _) = await scanned(Recorded.filesMix())
        let w = try await host(FilesView(model: m)); defer { w.close() }
        for id in ["open", "locked", "vm"] {
            let row = try #require(frame(w, "files-row:\(id)"), "row \(id) was not found")
            #expect(frame(w, "files-tick:\(id)") == nil, "\(id) has a tick")
            #expect(frame(w, "files-notick:\(id)") != nil)
            try await click(w, at: NSPoint(x: row.midX, y: row.midY))
            try await click(w, at: NSPoint(x: row.minX + 2, y: row.midY))
            try await click(w, at: NSPoint(x: row.maxX - 2, y: row.midY))
        }
        #expect(m.selected.isEmpty)
    }

    @Test func showInAnotherModuleButtonOnAnOfferedRowShowsThatScreenAndTicksNothing() async throws {
        let (_, m, _) = await scanned(Recorded.filesMix())
        var shown: [String] = []
        m.canShowModule = { $0 == "virtual-machines" }
        m.onShowModule = { shown.append($0) }
        let w = try await host(FilesView(model: m)); defer { w.close() }
        try await clickFrame(w, "files-show:vm")
        #expect(shown == ["virtual-machines"] && m.selected.isEmpty)
    }

    @Test func theFiltersAndTheSortAreClicked() async throws {
        let (_, m, _) = await scanned(Recorded.filesMix())
        let w = try await host(FilesView(model: m)); defer { w.close() }
        try await clickFrame(w, "files-filter:Old")
        #expect(m.filter == .old)
        // The sort is a menu of the system, which a test cannot open: the button is there and says what is chosen.
        #expect(frame(w, "sort-by")?.height == Metrics.control)
        m.sort = .name
        try await clickFrame(w, "files-filter:All")
        #expect(m.filter == .all)
    }

    // MARK: The main button and the confirmation

    @Test func theMainButtonDoesNothingWithNothingTickedAndOpensTheConfirmationFromThePlan() async throws {
        let (e, m, _) = await scanned(Recorded.filesMix())
        e.script("plan", [Recorded.filesPlan(["film"], onDisk: 4_200_000_000, frees: 4_200_000_000)])
        let w = try await host(FilesView(model: m)); defer { w.close() }
        try await clickFrame(w, "files-clean")
        #expect(m.state == .list && e.filesPlanRequests.isEmpty)
        m.toggle(m.items.first { $0.id == "film" }!)
        try await Task.sleep(for: .milliseconds(200))
        try await clickFrame(w, "files-clean")
        try await waitFor("the confirmation") { if case .confirm = m.state { true } else { false } }
        #expect(e.filesPlanRequests == [.init(items: ["film"], confirmed: [:], count: nil)])
        #expect(e.executed.isEmpty)
    }

    @Test func cancelSendsNothingAndTheButtonIsUnarmedAtFirst() async throws {
        let clock = TestClock()
        let (e, m, _) = await scanned(Recorded.filesMix(), clock: clock)
        e.script("plan", [Recorded.filesPlan(["film"], onDisk: 4_200_000_000, frees: 4_200_000_000)])
        e.script("execute", Recorded.filesRun(["film"]))
        m.toggle(m.items.first { $0.id == "film" }!)
        await m.clean()
        let w = try await host(FilesView(model: m)); defer { w.close() }
        // Not armed: the button does nothing.
        try await clickFrame(w, "files-confirm")
        #expect(e.executed.isEmpty)
        if case .confirm = m.state {} else { Issue.record("closed by an unarmed click") }
        let plansBefore = e.filesPlanRequests.count
        try await clickFrame(w, "files-confirm-cancel")
        #expect(m.state == .list && m.selected == ["film"])
        #expect(e.executed.isEmpty && e.filesPlanRequests.count == plansBefore)
    }

    @Test func armedConfirmationSendsExactlyOneTrashRun() async throws {
        let clock = TestClock()
        let (e, m, _) = await scanned(Recorded.filesMix(), clock: clock)
        e.script("plan", [Recorded.filesPlan(["film"], onDisk: 4_200_000_000, frees: 4_200_000_000)])
        e.script("execute", Recorded.filesRun(["film"]))
        m.toggle(m.items.first { $0.id == "film" }!)
        await m.clean()
        let w = try await host(FilesView(model: m)); defer { w.close() }
        try await arm(clock, m)
        try await clickFrame(w, "files-confirm")
        try await waitFor("the run") { if case .done = m.state { true } else { false } }
        #expect(e.executed == [.init(dryRun: false, removal: .trash, confirmedPermanent: nil)])
        #expect(e.filesPlanRequests.allSatisfy { $0.count == nil })
    }

    @Test func aWrongOrEmptyCountNeverArmsAndTheRightCountSendsOneRunWithTheCount() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let items = Recorded.filesMany()
        e.script("scan", Recorded.filesScan(items))
        let m = await model(e, clock: clock)
        m.chooseFolder("\(Recorded.home)/Movies"); await m.scan()
        for it in m.items { m.toggle(it) }
        let ids = m.items.map(\.id)
        e.scriptEach("plan", [[Recorded.filesPlan(ids, onDisk: 20_000_000_000, frees: 20_000_000_000, countNeeded: 30, plan: "p1")],
                              [Recorded.filesPlan(ids, onDisk: 20_000_000_000, frees: 20_000_000_000, countNeeded: 30, plan: "p2")]])
        e.script("execute", Recorded.filesRun(ids))
        await m.clean()
        let w = try await host(FilesView(model: m)); defer { w.close() }
        try await arm(clock, m)
        // Armed by time, but the count is empty: nothing happens.
        try await clickFrame(w, "files-confirm")
        #expect(e.executed.isEmpty && e.filesPlanRequests.count == 1)
        for wrong in ["3", "29", "31", "x30", "030", "030 ", "0030", "3 0", "\u{06F3}\u{06F0}"] {
            m.setTypedCount(wrong)
            // The model itself refuses these: the click is not merely too early.
            #expect(!m.countIsRight && !m.canConfirm, "the model armed by \(wrong.debugDescription)")
            try await clickFrame(w, "files-confirm")
            #expect(e.executed.isEmpty && e.filesPlanRequests.count == 1, "count \(wrong)")
        }
        m.setTypedCount("30")
        try await Task.sleep(for: .milliseconds(100))
        try await clickFrame(w, "files-confirm")
        try await waitFor("the run") { if case .done = m.state { true } else { false } }
        #expect(e.filesPlanRequests.map(\.count) == [nil, 30])
        #expect(e.executed.count == 1 && e.executed[0].removal == .trash && e.executed[0].confirmedPermanent == nil)
    }

    @Test func anAskFirstSwitchIsClickedAndTheItemRunsOnlyWithItsSwitchOn() async throws {
        let clock = TestClock()
        let (e, m, _) = await scanned(Recorded.filesMix(), clock: clock)
        e.scriptEach("plan", [
            [Recorded.filesPlan(["film"], rejected: [RejectedBody(item: "lib", reason: "needs-confirmation")], onDisk: 4_200_000_000, frees: 4_200_000_000, plan: "p1")],
            [Recorded.filesPlan(["film", "lib"], onDisk: 9_700_000_000, frees: 9_700_000_000, plan: "p2")],
        ])
        e.script("execute", Recorded.filesRun(["film", "lib"]))
        for id in ["film", "lib"] { m.toggle(m.items.first { $0.id == id }!) }
        await m.clean()
        let w = try await host(FilesView(model: m)); defer { w.close() }
        #expect(!m.isAskOn("lib"))
        try await clickFrame(w, "ask:lib")
        try await waitFor("the switch") { m.isAskOn("lib") }
        #expect(e.filesPlanRequests.map(\.confirmed) == [[:], ["lib": true]])
        try await arm(clock, m)
        try await clickFrame(w, "files-confirm")
        try await waitFor("the run") { if case .done = m.state { true } else { false } }
        #expect(e.executed.count == 1)
    }

    // MARK: After the run

    @Test func scanAgainOnTheDoneScreenScansTheSameFolderAgain() async throws {
        let clock = TestClock()
        let (e, m, _) = await scanned(Recorded.filesMix(), clock: clock)
        e.script("plan", [Recorded.filesPlan(["film"], onDisk: 4_200_000_000, frees: 4_200_000_000)])
        e.script("execute", Recorded.filesRun(["film"]))
        m.toggle(m.items.first { $0.id == "film" }!)
        await m.clean(); clock.advance(1); m.refreshArming(); await m.confirm()
        guard case .done = m.state else { Issue.record("not done: \(m.state)"); return }
        let w = try await host(FilesView(model: m)); defer { w.close() }
        let before = e.filesScanRequests.count
        try await clickFrame(w, "done-scan-again")
        try await waitFor("the second scan") { m.state == .list && e.filesScanRequests.count == before + 1 }
        #expect(e.filesScanRequests.last?.folder == "\(Recorded.home)/Movies")
        #expect(m.selected.isEmpty, "nothing is ticked again")
    }

    @Test func backFromTheListLeadsToTheStartAndKeepsTheFolder() async throws {
        let (_, m, _) = await scanned(Recorded.filesMix())
        let w = try await host(FilesView(model: m)); defer { w.close() }
        try await clickFrame(w, "files-back")
        #expect(m.state == .start && m.folder == "\(Recorded.home)/Movies")
    }

    // MARK: The list named in the confirmation

    private func keyDown(_ w: NSWindow, _ chars: String, code: UInt16) throws -> NSEvent {
        try #require(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                                      windowNumber: w.windowNumber, context: nil, characters: chars, charactersIgnoringModifiers: chars,
                                      isARepeat: false, keyCode: code))
    }

    @Test func everyTickedItemIsNamedInTheCardAndTheHiddenOnesAreCounted() async throws {
        let items = [Recorded.fileItem("big1", "Holiday 2023.mov", mb: 4_200, days: 430), Recorded.fileItem("big2", "Wedding.mov", mb: 2_100, days: 700),
                     Recorded.fileItem("s1", "Notes.zip", mb: 120, days: 500, kind: "archive"), Recorded.fileItem("s2", "Old.dmg", mb: 300, days: 900),
                     Recorded.fileItem("s3", "Scan.mov", mb: 80, days: 610)]
        let (e, m, _) = await scanned(items)
        for it in m.items { m.toggle(it) }
        m.filter = .large
        e.script("plan", [Recorded.filesPlan(items.map(\.id), onDisk: 6_800_000_000, frees: 6_800_000_000)])
        await m.clean()
        let w = try await host(FilesView(model: m)); defer { w.close() }
        try await waitFor("the card") { frame(w, "files-confirm-items") != nil }
        for id in items.map(\.id) { #expect(frame(w, "files-confirm-row:\(id)") != nil, "\(id) is not named") }
        #expect(frame(w, "files-confirm-hidden") != nil)
    }

    @Test func aLongListInTheCardShowsSixRowsAndScrolls() async throws {
        let (e, m, _) = await scanned(Recorded.filesMany())
        let ids = Array(m.items.prefix(9).map(\.id))
        for id in ids { m.toggle(m.items.first { $0.id == id }!) }
        e.script("plan", [Recorded.filesPlan(ids, onDisk: 6_000_000_000, frees: 6_000_000_000)])
        await m.clean()
        let w = try await host(FilesView(model: m)); defer { w.close() }
        try await waitFor("the card") { frame(w, "files-confirm-items") != nil }
        let list = try #require(frame(w, "files-confirm-items"))
        let rows = (0..<9).compactMap { frame(w, "files-confirm-row:\(ids[$0])") }
        #expect(rows.count == 9, "a row was not laid out")
        #expect(list.height < CGFloat(7) * FilesConfirmView.rowHeight, "the list shows more than about six rows: \(list.height)")
        #expect(list.height >= CGFloat(6) * FilesConfirmView.rowHeight)
    }

    @Test func returnNeverConfirmsEvenWithTheRightCountTypedAndTheButtonArmed() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        e.script("scan", Recorded.filesScan(Recorded.filesMany()))
        let m = await model(e, clock: clock)
        m.chooseFolder("\(Recorded.home)/Movies"); await m.scan()
        for it in m.items { m.toggle(it) }
        let ids = m.items.map(\.id)
        e.script("plan", [Recorded.filesPlan(ids, onDisk: 20_000_000_000, frees: 20_000_000_000, countNeeded: 30, plan: "p1")])
        e.script("execute", Recorded.filesRun(ids))
        await m.clean()
        let w = try await host(FilesView(model: m)); defer { w.close() }
        try await arm(clock, m)
        try await clickFrame(w, "files-count-field")
        m.setTypedCount("30")
        try await Task.sleep(for: .milliseconds(100))
        #expect(m.canConfirm)
        let down = try keyDown(w, "\r", code: 36)
        _ = w.performKeyEquivalent(with: down)
        w.sendEvent(down)
        try await Task.sleep(for: .milliseconds(300))
        if case .confirm = m.state {} else { Issue.record("Return left the confirmation: \(m.state)") }
        #expect(e.executed.isEmpty && e.filesPlanRequests.count == 1)
    }

    // MARK: The Done screen

    @Test func theDoneScreenOfFilesShowsNoDeletedCounterAndOneSpaceLine() async throws {
        let clock = TestClock()
        let (e, m, _) = await scanned(Recorded.filesMix(), clock: clock)
        e.script("plan", [Recorded.filesPlan(["film"], onDisk: 4_200_000_000, frees: 4_200_000_000)])
        e.script("execute", Recorded.filesRun(["film"]))
        m.toggle(m.items.first { $0.id == "film" }!)
        await m.clean(); clock.advance(1); m.refreshArming(); await m.confirm()
        guard case .done = m.state else { Issue.record("not done: \(m.state)"); return }
        let w = try await host(FilesView(model: m)); defer { w.close() }
        try await waitFor("the counters") { recorder.marks["done-counters"] != nil }
        let counters = (recorder.marks["done-counters"] ?? "").split(separator: "|").map(String.init)
        #expect(counters == ["Moved to Trash", "Left alone", "Failed"], "\(counters)")
        #expect(recorder.marks["done-space-line"] == "banner", "the report's own Trash line shows beside the note")
    }
}
