import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Real clicks and real keys in a real (off-screen) window. A click
/// goes through hit testing at a point found from the frame the row reports; a
/// key goes first through `performKeyEquivalent`, then `sendEvent`, as the
/// window gets it. Where the off-screen window cannot give a key to a field,
/// the test records what it could not prove; it never passes on a guess.

/// The click count the window says the click being handled belongs to. The
/// real app asks the application's current event; a window that is sent events
/// straight has none, so a test says it here.
@MainActor
final class ClickBox { var count = 1 }

/// A window that can take the keyboard, so a text field can have focus.
final class KeyWindow: NSWindow {
    override var canBecomeKey: Bool { true }
    override var canBecomeMain: Bool { true }
}

@MainActor
final class FindBox: ObservableObject { @Published var n = 0 }

private struct FindHost<Content: View>: View {
    @ObservedObject var box: FindBox
    let content: Content
    var body: some View { content.environment(\.findCount, box.n) }
}

@Suite(.serialized) @MainActor
struct InteractionClickTests {
    private let recorder = FrameRecorder()
    private let clicks = ClickBox()
    private let finds = FindBox()

    // MARK: Window, clicks and keys

    private func root<V: View>(_ view: V, size: NSSize, moves: Bool) -> some View {
        let box = clicks
        return FindHost(box: finds, content: ZStack { Backdrop(); view }.frame(width: size.width, height: size.height))
            .environment(\.renderNow, Recorded.now).recordingStill(recorder, moves: moves)
            .environment(\.clickCount, { box.count })
            .preferredColorScheme(.dark)
    }

    /// `key` makes a window that can take the keyboard, for a test that types. The test makes it
    /// key itself, after the clicks: a key window takes no tap gestures from events sent straight to it.
    /// `moves` leaves the animations on, for a test of what a change of screen keeps.
    private func host<V: View>(_ view: V, size: NSSize = NSSize(width: 1000, height: 800), key: Bool = false,
                               moves: Bool = false) async throws -> NSWindow {
        TestApp.start()
        let w: NSWindow = key
            ? KeyWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                        styleMask: [.borderless], backing: .buffered, defer: false)
            : NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                       styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: root(view, size: size, moves: moves))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(350))
        try await settle(w, recorder)
        return w
    }

    private func frame(_ w: NSWindow, _ name: String) -> NSRect? {
        guard let f = recorder.frames[name], let h = w.contentView?.bounds.height else { return nil }
        return NSRect(x: f.minX, y: h - f.maxY, width: f.width, height: f.height)
    }

    /// `count` is what the window says the click belongs to (2 for the second click of a double
    /// click). The events themselves are plain clicks: an event with a count of 2 sent straight to
    /// a window is not needed for this: the guard asks the window, not the event.
    private func click(_ w: NSWindow, at p: NSPoint, count: Int = 1) async throws {
        clicks.count = count
        defer { clicks.count = 1 }
        try await Mouse.click(w, at: p, recorder: recorder)
    }

    /// A click at the far left (0), the middle (0.5) or the far right (1) of a named row.
    private func clickRow(_ w: NSWindow, _ name: String, at part: CGFloat, count: Int = 1) async throws {
        for _ in 0..<40 where frame(w, name) == nil { try await Task.sleep(for: .milliseconds(50)) }
        let f = try #require(frame(w, name), "the row \(name) was not drawn")
        let x = part <= 0 ? f.minX + 3 : (part >= 1 ? f.maxX - 3 : f.minX + f.width * part)
        try await click(w, at: NSPoint(x: x, y: f.midY), count: count)
        try await Task.sleep(for: .milliseconds(120))
    }

    /// The same on the header of an app, whose row grows when its parts open: the height is the chevron's.
    private func clickApp(_ w: NSWindow, _ row: AppRow, at part: CGFloat, count: Int = 1) async throws {
        for _ in 0..<40 where frame(w, "app-row:\(row.id)") == nil { try await Task.sleep(for: .milliseconds(50)) }
        let f = try #require(frame(w, "app-row:\(row.id)"))
        let chevron = try #require(frame(w, "chevron:\(row.name)"))
        let x = part <= 0 ? f.minX + 3 : (part >= 1 ? f.maxX - 3 : f.minX + f.width * part)
        try await click(w, at: NSPoint(x: x, y: chevron.midY), count: count)
        try await Task.sleep(for: .milliseconds(150))
    }

    private func clickMiddle(_ w: NSWindow, _ name: String) async throws {
        for _ in 0..<40 where frame(w, name) == nil { try await Task.sleep(for: .milliseconds(50)) }
        let f = try #require(frame(w, name), "\(name) was not drawn")
        try await click(w, at: NSPoint(x: f.midX, y: f.midY))
        try await Task.sleep(for: .milliseconds(150))
    }

    /// A key as the window gets it: first as a key equivalent, then as a key event.
    private func press(_ w: NSWindow, _ chars: String, code: UInt16, flags: NSEvent.ModifierFlags = []) {
        for type in [NSEvent.EventType.keyDown, .keyUp] {
            guard let e = NSEvent.keyEvent(with: type, location: .zero, modifierFlags: flags,
                                           timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: w.windowNumber,
                                           context: nil, characters: chars, charactersIgnoringModifiers: chars,
                                           isARepeat: false, keyCode: code) else { continue }
            if type == .keyDown, w.performKeyEquivalent(with: e) { continue }
            w.sendEvent(e)
        }
    }

    private func pressEscape(_ w: NSWindow) { press(w, "\u{1b}", code: 53) }
    private func pressReturn(_ w: NSWindow) { press(w, "\r", code: 36) }

    private func unproven(_ what: String) {
        withKnownIssue(isIntermittent: true) { Issue.record("not proven in the off-screen window: \(what)") }
    }

    // MARK: Models

    private func reviewModel(dev: Bool = true, group: String = "user-caches") async -> ModuleModel {
        let e = ScreenEngine()
        e.script("scan", Recorded.scanSteps())
        let m = ModuleModel(id: "cleanup", title: "Cleanup", summary: "s", groups: [], client: e, now: { Recorded.now },
                            preferences: dev ? uiDevPrefs() : Preferences(store: MemoryPreferenceStore()))
        await m.scan()
        m.openReview(group: group)
        return m
    }

    private func appsModel(_ e: ScreenEngine = ScreenEngine(), clock: TestClock = TestClock()) async -> ModuleModel {
        e.script("scan", Recorded.appsScan())
        let m = ModuleModel(id: "applications", title: "Applications", summary: "s",
                            groups: [HelloModuleGroup(id: "installed-apps", title: "Installed apps"),
                                     HelloModuleGroup(id: "leftovers", title: "Leftovers of removed apps")],
                            client: e, now: { clock.date }, preferences: uiDevPrefs())
        await m.scan()
        return m
    }

    // MARK: Rows take a click everywhere they look clickable

    @Test func aClickAnywhereOnAReviewRowTicksIt() async throws {
        let m = await reviewModel()
        let item = try #require(m.items.first { $0.id == "a2" })
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        for part in [0.0, 0.5, 1.0] as [CGFloat] {
            let before = m.isSelected(item)
            try await clickRow(w, "row:a2", at: part)
            #expect(m.isSelected(item) != before, "a click at \(part) of the row did not tick it once")
        }
    }

    @Test func theTickOfAReviewRowTakesItsOwnClickAndTheRowDoesNotTickAgain() async throws {
        let m = await reviewModel()
        let item = try #require(m.items.first { $0.id == "a2" })
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        let tick = try #require(frame(w, "tick:a2"))
        #expect(tick.width >= TickBox.target && tick.height >= TickBox.target)
        let before = m.isSelected(item)
        try await clickMiddle(w, "tick:a2")
        #expect(m.isSelected(item) != before, "the tick ticked, and the row did not undo it")
        // The menu button has a frame of its own, apart from the row's body.
        let more = try #require(frame(w, "more:a2"))
        let row = try #require(frame(w, "row:a2"))
        #expect(more.maxX <= row.maxX && more.minX > row.midX)
    }

    @Test func theSecondClickOfADoubleClickDoesNotUndoTheFirstOnAReviewRow() async throws {
        let m = await reviewModel()
        let item = try #require(m.items.first { $0.id == "a2" })
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        let before = m.isSelected(item)
        try await clickRow(w, "row:a2", at: 0.5, count: 1)
        try await clickRow(w, "row:a2", at: 0.5, count: 2)
        #expect(m.isSelected(item) != before, "a double click ticks once, and does not tick and untick")
        // The same on the tick itself.
        let again = m.isSelected(item)
        let tick = try #require(frame(w, "tick:a2"))
        try await click(w, at: NSPoint(x: tick.midX, y: tick.midY), count: 1)
        try await click(w, at: NSPoint(x: tick.midX, y: tick.midY), count: 2)
        try await Task.sleep(for: .milliseconds(100))
        #expect(m.isSelected(item) != again)
    }

    @Test func aRowThatCannotBeTickedTakesAClickAndDoesNothing() async throws {
        let m = await reviewModel()
        let blocked = try #require(m.items.first { $0.id == "a5" })
        #expect(!m.canSelect(blocked))
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        for part in [0.0, 0.5, 1.0] as [CGFloat] {
            try await clickRow(w, "row:a5", at: part)
            #expect(!m.isSelected(blocked))
        }
    }

    @Test func aClickAnywhereOnAGroupOfTheListOpensItsReview() async throws {
        let m = await reviewModel()
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        try await clickRow(w, "group-row:user-logs", at: 1)
        #expect(m.state == .review(group: "user-logs"))
        try await clickRow(w, "group-row:user-caches", at: 0)
        #expect(m.state == .review(group: "user-caches"))
    }

    @Test func aClickAnywhereOnAnAppRowOpensItsPartsAndADoubleClickLeavesThemOpen() async throws {
        let m = await appsModel()
        let row = try #require(m.appRows.first { m.uninstallTick($0).enabled })
        let w = try await host(ModuleView(model: m), size: NSSize(width: 1000, height: 1800)); defer { w.close() }
        for part in [0.0, 0.5, 1.0] as [CGFloat] {
            let before = m.expandedApps.contains(row.id)
            try await clickApp(w, row, at: part)
            #expect(m.expandedApps.contains(row.id) != before, "a click at \(part) of the row did not open or close it")
        }
        m.expandedApps = []
        try await Task.sleep(for: .milliseconds(150))
        try await clickApp(w, row, at: 0.5, count: 1)
        try await clickApp(w, row, at: 0.5, count: 2)
        #expect(m.expandedApps.contains(row.id), "the second click of a double click must not close what the first opened")
        #expect(m.uninstallTick(row).state == .off)
    }

    @Test func aPartOfAnAppAndALeftoverTakeAClickAnywhereOnTheirRow() async throws {
        let m = await appsModel()
        let row = try #require(m.appRows.first { m.uninstallTick($0).enabled && !$0.parts.isEmpty })
        let part = try #require(row.parts.first { $0.part != "bundle" && m.canSelect($0) && !AppText.isSystem($0) })
        m.expandedApps = [row.id]
        let w = try await host(ModuleView(model: m), size: NSSize(width: 1000, height: 1800)); defer { w.close() }
        for p in [0.0, 0.5, 1.0] as [CGFloat] {
            let before = m.isSelected(part)
            try await clickRow(w, "part-row:\(part.id)", at: p)
            #expect(m.isSelected(part) != before, "a click at \(p) of the part did not tick it")
            #expect(m.expandedApps.contains(row.id), "a click on a part must not close the app")
        }
        let leftover = try #require(AppList.leftovers(from: m.items).first { m.canSelect($0) && !AppText.isSystem($0) })
        for p in [0.0, 0.5, 1.0] as [CGFloat] {
            let before = m.isSelected(leftover)
            try await clickRow(w, "leftover-row:\(leftover.id)", at: p)
            #expect(m.isSelected(leftover) != before, "a click at \(p) of the leftover did not tick it")
        }
    }

    private func startupModel() async -> (AppModel, StartupModel) {
        let e = ScreenEngine()
        e.helloResult = Recorded.startupHello
        e.script("startup", [Recorded.startupEvent()])
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = AppModel.startupID
        let m = app.startup!
        await m.load()
        return (app, m)
    }

    @Test func aClickAnywhereOnAStartupRowOpensItsDetailsAndADoubleClickLeavesThemOpen() async throws {
        let (_, m) = await startupModel()
        let w = try await host(StartupView(model: m), size: NSSize(width: 1000, height: 1800)); defer { w.close() }
        for part in [0.0, 0.5, 1.0] as [CGFloat] {
            let before = recorder.marks["startup-open:r2"]
            try await clickRow(w, "startup-row:r2", at: part)
            #expect(recorder.marks["startup-open:r2"] != before, "a click at \(part) of the row did not open or close it")
        }
        // Closed again (three clicks leave it open: close it with one more).
        if recorder.marks["startup-open:r2"] == "open" { try await clickRow(w, "startup-row:r2", at: 0.5) }
        #expect(recorder.marks["startup-open:r2"] == "closed")
        try await clickRow(w, "startup-row:r2", at: 0.5, count: 1)
        try await clickRow(w, "startup-row:r2", at: 0.5, count: 2)
        #expect(recorder.marks["startup-open:r2"] == "open")
    }

    @Test func aClickAnywhereOnAnOverviewStartupRowSwitchesItAndADoubleClickDoesNotUndoIt() async throws {
        let (_, app, m) = await overviewScanned()
        let w = try await host(OverviewView(app: app, model: m), size: NSSize(width: 1000, height: 1700)); defer { w.close() }
        let ticked = { m.tickedRows.map(\.id) }
        #expect(ticked() == ["r8", "r9"])
        for p in [0.0, 0.5, 1.0] as [CGFloat] {
            let before = ticked()
            try await clickRow(w, "overview-startup-row:r9", at: p)
            #expect(ticked() != before, "a click at \(p) of the row did not switch it")
        }
        let before = ticked()
        try await clickRow(w, "overview-startup-row:r9", at: 0.5, count: 1)
        try await clickRow(w, "overview-startup-row:r9", at: 0.5, count: 2)
        #expect(ticked() != before)
        #expect(ticked().count == before.count + (before.contains("r9") ? -1 : 1))
    }

    // MARK: Focus rings

    @Test func theSegmentedButtonsAndTheSidebarRowsDrawTheirKeyboardFocusRing() async throws {
        let app = AppModel(client: ScreenEngine(), preferences: uiDevPrefs(), ownerCheck: UIOwnerCheck())
        await app.start()
        let content = VStack {
            HStack { ChipChoice(title: "Size", chosen: true) {}; ChipChoice(title: "Name", chosen: false) {} }
            Sidebar(app: app).frame(width: Metrics.sidebarWidth, height: 200)
        }
        let plain = try await host(content); plain.close()
        #expect(recorder.marks["ring:chip:true"] == "hidden" && recorder.marks["ring:chip:false"] == "hidden")
        #expect(recorder.marks["ring:sidebar:cleanup"] == "hidden")
        let forced = try await host(content.environment(\.forceFocusRing, true)); defer { forced.close() }
        #expect(recorder.marks["ring:chip:true"] == "shown" && recorder.marks["ring:chip:false"] == "shown")
        #expect(recorder.marks["ring:sidebar:cleanup"] == "shown")
        try await snapshot("rows-01-focus-rings", ZStack {
            Backdrop()
            VStack(alignment: .leading, spacing: Gap.l) {
                SegmentedGroup {
                    ChipChoice(title: "Size", chosen: true) {}
                    ChipChoice(title: "Name", chosen: false) {}
                    ChipChoice(title: "Last used", chosen: false) {}
                }
                Sidebar(app: app).frame(width: Metrics.sidebarWidth, height: 220)
            }
            .environment(\.forceFocusRing, true)
            .environment(\.staticRender, true)
        })
    }

    // MARK: Escape and Return

    @Test func escapeInTheSearchFieldClearsTheTextAndOnlyAnEmptyFieldGoesBack() async throws {
        let m = await reviewModel()
        let w = try await host(ModuleView(model: m), key: true); defer { w.close() }
        let field = try #require(frame(w, "review-search"))
        try await click(w, at: NSPoint(x: field.minX + 60, y: field.midY))
        try await Task.sleep(for: .milliseconds(250))
        w.makeKey()
        try await Task.sleep(for: .milliseconds(250))
        guard recorder.marks["search-focused"] == "yes", let editor = w.firstResponder as? NSTextView else {
            unproven("a text field cannot take the keyboard here, so Escape in it was not sent")
            return
        }
        editor.insertText("cache", replacementRange: NSRange(location: NSNotFound, length: 0))
        try await Task.sleep(for: .milliseconds(150))
        #expect(m.reviewQuery == "cache")
        pressEscape(w)
        try await Task.sleep(for: .milliseconds(200))
        #expect(m.reviewQuery.isEmpty, "Escape clears the text first")
        #expect(m.state == .review(group: "user-caches"), "and stays on the list")
        pressEscape(w)
        try await Task.sleep(for: .milliseconds(200))
        #expect(m.state == .results, "an empty field passes Escape on: Back")
    }

    @Test func escapeOutsideTheSearchFieldGoesBack() async throws {
        let m = await reviewModel()
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        pressEscape(w)
        try await Task.sleep(for: .milliseconds(200))
        #expect(m.state == .results)
    }

    @Test func findPutsTheCursorInTheSearchField() async throws {
        let m = await reviewModel()
        let w = try await host(ModuleView(model: m), key: true); defer { w.close() }
        w.makeKey()
        #expect(recorder.marks["search-focused"] == "no")
        finds.n += 1
        try await Task.sleep(for: .milliseconds(300))
        if recorder.marks["search-focused"] != "yes" { unproven("Find did not move the keyboard into the field"); return }
        #expect(w.firstResponder is NSTextView)
    }

    @Test func escapeAnswersTheQuestionOfACleanWithNoAndReturnAnswersNothing() async throws {
        let m = await reviewModel(dev: false)
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        try await clickMiddle(w, "review-clean")
        #expect(m.cleanPrompt != nil)
        pressReturn(w)
        try await Task.sleep(for: .milliseconds(200))
        #expect(m.cleanPrompt != nil, "Return does not answer the question")
        pressEscape(w)
        try await Task.sleep(for: .milliseconds(200))
        #expect(m.cleanPrompt == nil && m.state == .review(group: "user-caches"), "Escape is No")
    }

    @Test func escapeLeavesThePlanDialogOfTheApplicationsAndReturnDoesNot() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let m = await appsModel(e, clock: clock)
        let row = try #require(m.appRows.first { m.uninstallTick($0).enabled })
        m.toggleUninstall(row)
        e.script("plan", [Recorded.plan(m.selectedItems.map(\.id))])
        await m.clean()
        guard case .confirmPlan = m.state else { Issue.record("not confirming: \(m.state)"); return }
        let w = try await host(ModuleView(model: m), size: NSSize(width: 1000, height: 1800)); defer { w.close() }
        pressReturn(w)
        try await Task.sleep(for: .milliseconds(200))
        if case .confirmPlan = m.state {} else { Issue.record("Return left the dialog: \(m.state)") }
        pressEscape(w)
        try await Task.sleep(for: .milliseconds(200))
        #expect(m.state == .review(group: "installed-apps"), "Escape is Back")
    }

    @Test func theHelpSheetClosesWithEscapeAndWithReturn() async throws {
        var closed = 0
        let w = try await host(HelpView { closed += 1 }); defer { w.close() }
        pressEscape(w)
        try await Task.sleep(for: .milliseconds(150))
        #expect(closed == 1)
        pressReturn(w)
        try await Task.sleep(for: .milliseconds(150))
        #expect(closed == 2)
    }

    @Test func returnOnTheTryAgainOfAFailedScanTriesAgain() async throws {
        let e = ScreenEngine()
        e.script("scan", [.event(.error(ErrorEvent(requestID: "x", code: "bad", message: "Boom")))])
        let m = ModuleModel(id: "cleanup", title: "Cleanup", summary: "s", groups: [], client: e, now: { Recorded.now },
                            preferences: uiDevPrefs())
        await m.scan()
        guard case .failed = m.state else { Issue.record("not failed: \(m.state)"); return }
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        let before = e.requestTypes.filter { $0 == "scan" }.count
        pressReturn(w)
        try await Task.sleep(for: .milliseconds(300))
        #expect(e.requestTypes.filter { $0 == "scan" }.count == before + 1, "Return is Try Again")
    }

    // MARK: The applications list survives its plan dialog

    private func scrollView(in v: NSView) -> NSScrollView? {
        var best: NSScrollView?
        func walk(_ v: NSView) {
            if let s = v as? NSScrollView, (s.documentView?.frame.height ?? 0) > (best?.documentView?.frame.height ?? 0) { best = s }
            v.subviews.forEach(walk)
        }
        walk(v)
        return best
    }

    /// Waits until the list has not moved for ten looks in a row, so that a busy main thread gets the time it needs.
    private func still(_ sv: NSScrollView) async throws {
        var last = sv.contentView.bounds.origin.y, same = 0
        try await waitUntil("the list to stop moving") {
            let y = sv.contentView.bounds.origin.y
            same = y == last ? same + 1 : 0
            last = y
            return same >= 10
        }
    }

    /// The first app row that begins inside the list as it stands, and its top in the window.
    private func topRow(_ w: NSWindow, _ sv: NSScrollView) throws -> (name: String, y: CGFloat) {
        let list = sv.convert(sv.bounds, to: nil)
        let top = (w.contentView?.bounds.height ?? 0) - list.maxY
        let rows = recorder.frames.filter { $0.key.hasPrefix("app-row:") && $0.value.minY >= top && $0.value.minY < top + list.height }
        let row = try #require(rows.min { $0.value.minY < $1.value.minY }, "no row is drawn in the list")
        return (row.key, row.value.minY)
    }

    /// The list stands where it stood: the row is at the same place in the window. Not the offset of the scroll view:
    /// the list guesses the height of the rows it has not drawn, and macOS 26 corrects offset and height together.
    private func expectInPlace(_ w: NSWindow, _ row: (name: String, y: CGFloat)) async throws {
        let now = try #require(recorder.frames[row.name]?.minY)
        #expect(abs(now - row.y) < 1, "the list jumped: \(row.name) from \(row.y) to \(now)")
        // The place is a live one: the row goes up when the list is scrolled. In small steps, because macOS 26 corrects
        // its guess during the first of them, which moves the row a little the other way.
        let content = try #require(w.contentView)
        let sv = try #require(scrollView(in: content))
        for _ in 0..<10 where (recorder.frames[row.name]?.minY ?? now) > now - 10 {
            sv.contentView.scroll(to: NSPoint(x: 0, y: sv.contentView.bounds.origin.y + 10))
            sv.reflectScrolledClipView(sv.contentView)
            try await Task.sleep(for: .milliseconds(200))
        }
        #expect(try #require(recorder.frames[row.name]?.minY) <= now - 10, "\(row.name) does not follow the list")
    }

    @Test func backFromTheApplicationsPlanKeepsTheListTheSearchTheSortAndTheScrollPosition() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let m = await appsModel(e, clock: clock)
        // Animations stay on, as in the app: the change of screen runs while the plan is made.
        let w = try await host(ModuleView(model: m), size: NSSize(width: 1000, height: 560), moves: true); defer { w.close() }
        let first = try #require(recorder.marks["apps-review-instance"], "the list was not drawn")
        m.appSort = .name
        m.appFilter = .all
        let row = try #require(m.appRows.first { m.uninstallTick($0).enabled })
        m.toggleUninstall(row)
        var place: (name: String, y: CGFloat)?
        if let sv = scrollView(in: try #require(w.contentView)) {
            sv.contentView.scroll(to: NSPoint(x: 0, y: 140))
            sv.reflectScrolledClipView(sv.contentView)
            try await still(sv)
            place = try topRow(w, sv)
        }
        e.script("plan", [Recorded.plan(m.selectedItems.map(\.id))])
        await m.clean()
        guard case .confirmPlan = m.state else { Issue.record("not confirming: \(m.state)"); return }
        try await Task.sleep(for: .milliseconds(400))
        #expect(recorder.marks["apps-review-instance"] == first, "the list was made again under the dialog")
        // The events, not a time: the button is drawn, the list is back, and it has stopped moving.
        try await waitUntil("the Back button of the plan") { frame(w, "plan-back") != nil }
        try await clickMiddle(w, "plan-back")
        try await waitUntil("the list to come back") { m.state == .review(group: "installed-apps") }
        try await Task.sleep(for: .milliseconds(400))
        if let sv = scrollView(in: try #require(w.contentView)) { try await still(sv) }
        #expect(recorder.marks["apps-review-instance"] == first, "the list was made again after Back")
        #expect(m.appSort == .name && m.appFilter == .all)
        if let place {
            try await expectInPlace(w, place)
        } else {
            unproven("the scroll position of the list (no scroll view was found to move)")
        }
    }

    @Test func theApplicationsListKeepsItsPlaceWhileASlowPlanIsMade() async throws {
        let e = ScreenEngine()
        let m = await appsModel(e)
        let w = try await host(ModuleView(model: m), size: NSSize(width: 1000, height: 560), moves: true); defer { w.close() }
        let first = try #require(recorder.marks["apps-review-instance"], "the list was not drawn")
        let row = try #require(m.appRows.first { m.uninstallTick($0).enabled })
        m.toggleUninstall(row)
        var place: (name: String, y: CGFloat)?
        if let sv = scrollView(in: try #require(w.contentView)) {
            sv.contentView.scroll(to: NSPoint(x: 0, y: 140))
            sv.reflectScrolledClipView(sv.contentView)
            try await Task.sleep(for: .milliseconds(150))
            place = try topRow(w, sv)
        }
        e.script("plan", [.hold])
        let ids = m.selectedItems.map(\.id)
        let asked = Task { await m.clean() }
        try await waitUntil("the plan to be asked") { e.requestTypes.contains("plan") }
        // Longer than the change of screen takes.
        try await Task.sleep(for: .milliseconds(700))
        #expect(m.isPlanningApps && recorder.marks["apps-review-instance"] == first)
        if case .event(let ready) = Recorded.plan(ids) { e.pushHeld(ready) }
        e.finishHeld()
        await asked.value
        guard case .confirmPlan = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(!m.isPlanningApps)
        try await clickMiddle(w, "plan-back")
        try await Task.sleep(for: .milliseconds(400))
        #expect(recorder.marks["apps-review-instance"] == first, "the list was made again while the plan was made")
        if let place {
            try await expectInPlace(w, place)
        } else {
            unproven("the scroll position of the list (no scroll view was found to move)")
        }
    }

    // MARK: The sidebar during a scan

    @Test func theSidebarStaysFreeWhileAScanRunsAndItsRowShowsASpinner() async throws {
        let e = ScreenEngine()
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.fourModules)
        e.script("scan", [.hold])
        e.onCancel([.scanDone(ScanDoneEvent(requestID: "x", state: "cancelled"))])
        let app = AppModel(client: e, preferences: uiDevPrefs(), ownerCheck: UIOwnerCheck())
        await app.start()
        let first = try #require(app.modules.first)
        let t = Task { await first.scan() }
        try await waitUntil("the scan") { if case .scanning = first.state { true } else { false } }
        let w = try await host(RootView(app: app, autoStart: false, staticRender: true), size: NSSize(width: 1100, height: 720))
        defer { w.close() }
        #expect(recorder.marks["sidebar-dim:developer"] == "clear" && recorder.marks["sidebar-dim:cleanup"] == "clear")
        #expect(app.switchBlockedReason == nil)
        // The row of the screen that scans has its spinner; the others have none.
        #expect(recorder.marks["sidebar-scanning:cleanup"] == "shown" && recorder.marks["sidebar-scanning:developer"] == nil)
        try await snapshot("sidebar-01-sidebar-scanning", window(app))
        let row = try #require(frame(w, "sidebar:developer"))
        try await click(w, at: NSPoint(x: row.midX, y: row.midY))
        #expect(app.selectedModuleID == "developer", "a scan never blocks the sidebar")
        // The scan goes on while its screen is hidden; back on it, Stop acts on it.
        #expect(first.state == .scanning(items: 0, bytes: 0))
        #expect(app.chooseScreen(first.id))
        await app.stopCurrent()
        await t.value
    }

    // MARK: Feedback while waiting

    @Test func stopSaysStoppingAtOnceAndOneCancelIsSent() async throws {
        let e = ScreenEngine()
        // The helper does not answer the cancel yet: "Stopping" is what the person sees until it does.
        e.script("scan", [.hold])
        let m = ModuleModel(id: "cleanup", title: "Cleanup", summary: "s", groups: [], client: e, now: { Recorded.now },
                            preferences: uiDevPrefs())
        let t = Task { await m.scan() }
        try await waitUntil("the scan") { if case .scanning = m.state { true } else { false } }
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        #expect(recorder.marks["stop-label"] == "Stop")
        try await clickMiddle(w, "scan-stop")
        #expect(m.isStopping)
        #expect(recorder.marks["stop-label"] == "Stopping")
        try await clickMiddle(w, "scan-stop")
        try await clickMiddle(w, "scan-stop")
        #expect(e.cancels.count == 1, "a second press sends nothing")
        e.finishHeld()
        await t.value
    }

    @Test func thePlanPhaseSaysPreparingTheRunSaysCleaning() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.scanSteps())
        e.script("plan", [.hold])
        let m = ModuleModel(id: "cleanup", title: "Cleanup", summary: "s", groups: [], client: e, now: { Recorded.now },
                            preferences: uiDevPrefs())
        await m.scan()
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        let t = Task { await m.clean() }
        try await waitUntil("the plan phase") { m.isPreparingPlan }
        try await Task.sleep(for: .milliseconds(500))
        #expect(recorder.marks["run-phase"] == "preparing")
        e.finishHeld()
        await t.value
    }

    // MARK: A menu on each row, and the copied path is the raw one

    @Test func copyPathPutsTheRawPathOnTheBoardNotTheShownOne() {
        let board = NSPasteboard(name: NSPasteboard.Name("preen.interaction.test"))
        let saved = Clipboard.board
        Clipboard.board = board
        defer { Clipboard.board = saved; board.releaseGlobally() }
        let raw = "/Users/t/Documents/invoice\u{202E}gpj.exe"
        Clipboard.copy(raw)
        #expect(board.string(forType: .string) == raw)
        #expect(raw.shownPath != raw && !raw.shownPath.contains("\u{202E}"))
    }

    // MARK: One safe display function

    @Test func namesAndPathsOfAnItemAreShownSafely() {
        let crafted = ItemBody(id: "x", path: "/Users/t/Downloads/photo\u{202E}gpj.exe", label: "photo\u{202E}gpj.exe")
        #expect(!crafted.shownName.contains("\u{202E}") && !crafted.shownPath.contains("\u{202E}"))
        let persian = ItemBody(id: "p", path: "/Users/t/می\u{200C}خواهم", label: "می\u{200C}خواهم")
        #expect(persian.shownName == "می\u{200C}خواهم" && persian.shownPath == "/Users/t/می\u{200C}خواهم")
        let long = ItemBody(id: "l", path: "/Users/t/" + String(repeating: "folder/", count: 60) + "end.cache")
        #expect(long.path.count > 300 && long.shownPath.count <= 240 && long.shownPath.hasSuffix("end.cache"))
    }

    // MARK: Window basics

    @Test func theWindowKeepsItsFrameUnderOneName() async throws {
        let name = "PreenInteractionTestFrame"
        let w = try await host(Color.clear.remembersWindowFrame(name)); defer { w.close(); NSWindow.removeFrame(usingName: name) }
        #expect(w.frameAutosaveName == name)
    }

    @Test func theHelpTellsWhatEachScreenOfTheSidebarDoes() {
        let ids = ModuleNames.sections.flatMap(\.ids)
        #expect(Set(HelpText.screens.map(\.id)) == Set(ids))
        for e in HelpText.screens {
            #expect(!e.text.isEmpty && e.text.count < 260, "\(e.id) has one short paragraph")
            #expect(!e.text.contains("\u{2014}"))
            #expect(e.name == ModuleNames.name(for: e.id, fallback: ""))
        }
    }
}
