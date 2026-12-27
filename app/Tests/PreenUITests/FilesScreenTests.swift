import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Pictures of the Large Files screens, written to PREEN_SCREENS_DIR as the other screen tests do.
@Suite(.serialized) @MainActor
struct FilesScreenTests {
    /// A window on the Large Files screen. The model asks the clock the test moves.
    private func filesWindow(_ e: ScreenEngine, clock: TestClock = TestClock()) async -> (AppModel, FilesModel) {
        e.helloResult = Recorded.filesHello
        let app = AppModel(client: e, now: { clock.date }, preferences: Preferences(store: MemoryPreferenceStore()), home: Recorded.home, ownerCheck: UIOwnerCheck())
        await app.start()
        app.chooseScreen("files")
        return (app, app.files!)
    }

    private func scanned(_ items: [ItemBody], clock: TestClock = TestClock()) async -> (ScreenEngine, AppModel, FilesModel, TestClock) {
        let e = ScreenEngine()
        e.script("scan", Recorded.filesScan(items))
        let (app, m) = await filesWindow(e, clock: clock)
        m.chooseFolder("\(Recorded.home)/Movies")
        await m.scan()
        return (e, app, m, clock)
    }

    @Test func startWithAFolderToChoose() async throws {
        let (app, m) = await filesWindow(ScreenEngine())
        #expect(m.state == .start && m.folder == nil && !m.canScan)
        try await snapshot("files-01-start", window(app))
    }

    @Test func startWithTheFolderChosen() async throws {
        let (app, m) = await filesWindow(ScreenEngine())
        m.chooseFolder("\(Recorded.home)/Movies")
        m.setSizeFloor(.mb100)
        #expect(m.canScan)
        try await snapshot("files-01b-start-chosen", window(app))
    }

    @Test func theListWithAMixOfFiles() async throws {
        let (_, app, m, _) = await scanned(Recorded.filesMix())
        #expect(m.state == .list && m.selected.isEmpty)
        try await snapshot("files-02-list", window(app), tall: true)
    }

    @Test func theListWithSomeRowsTickedAndTheNotesOpen() async throws {
        let (_, app, m, _) = await scanned(Recorded.filesMix())
        for id in ["film", "zip", "scans"] { m.toggle(m.items.first { $0.id == id }!) }
        try await snapshot("files-02b-list-ticked", window(app))
    }

    @Test func theDownloadsListGroupedBySource() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.filesScan(Recorded.downloadsMix(), notes: Recorded.downloadsNotes))
        let (app, m) = await filesWindow(e)
        m.chooseFolder("\(Recorded.home)/Movies")
        await m.scan()
        m.list = .downloads
        m.toggleSource("safari")
        #expect(m.downloadSources.map(\.name) == ["AirDrop", "mail", "Safari", "Other"])
        #expect(m.selected == ["d1", "d2", "d3", "d6"])
        try await snapshot("files-05-downloads", window(app), tall: true)
    }

    @Test func filesDuplicatesStart() async throws {
        let (_, app, m, _) = await scanned(Recorded.filesMix())
        m.list = .duplicates
        #expect(!m.duplicatesScanned)
        try await snapshot("files-06-duplicates-start", window(app))
    }

    @Test func filesDuplicatesGroups() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.filesScan(Recorded.duplicatesMix(), notes: Recorded.duplicatesNotes))
        let (app, m) = await filesWindow(e)
        m.chooseFolder("\(Recorded.home)/Movies")
        await m.scan()
        await m.scanDuplicates()
        #expect(m.list == .duplicates && m.duplicatesScanned)
        #expect(m.duplicateGroups.map(\.id) == ["g-film", "g-zip"] && m.duplicateGroups[1].shared)
        m.openDuplicateGroup = "g-film"
        m.selectOthers(in: m.duplicateGroups[0])
        #expect(m.selected == ["m2", "m3"])
        try await snapshot("files-06b-duplicates-groups", window(app), tall: true)
    }

    @Test func filesSizesStart() async throws {
        let (_, app, m, _) = await scanned(Recorded.filesMix())
        m.list = .sizes
        #expect(!m.sizesScanned)
        try await snapshot("files-07-sizes-start", window(app))
    }

    @Test func filesSizesTree() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.sizesScan())
        let (app, m) = await filesWindow(e)
        m.chooseFolder(Recorded.home)
        await m.scan()
        await m.scanSizes()
        #expect(m.list == .sizes && m.sizesScanned)
        #expect(m.shownSizeFolder?.name == "Home")
        #expect(m.shownSizeChildren.map(\.id) == [2, 3, 4, 5, 6])
        // The list; the map has its own pictures.
        m.preferences.sizesView = .list
        try await snapshot("files-07b-sizes-tree", window(app), tall: true)
    }

    @Test func theOldFilterSortedByLastOpened() async throws {
        let (_, app, m, _) = await scanned(Recorded.filesMix())
        m.filter = .old; m.sort = .lastOpened
        try await snapshot("files-02c-list-old", window(app))
    }

    private func confirming(count: Bool = false) async throws -> (ScreenEngine, AppModel, FilesModel, TestClock) {
        let items = count ? Recorded.filesMany() : Recorded.filesMix()
        let (e, app, m, clock) = await scanned(items)
        if count {
            for it in m.items { m.toggle(it) }
            // The plan's totals are the sum of its items, as the engine adds them: the footer and the card agree.
            let total = m.items.reduce(Int64(0)) { $0 + $1.sizeOnDisk }
            e.script("plan", [Recorded.filesPlan(m.items.map(\.id), onDisk: total, frees: total, countNeeded: 30)])
        } else {
            for id in ["film", "zip", "scans", "lib", "sync"] { m.toggle(m.items.first { $0.id == id }!) }
            e.script("plan", [Recorded.filesPlan(["film", "zip"], rejected: [
                RejectedBody(item: "scans", reason: "file-open", detail: "Preview has it open"),
                RejectedBody(item: "lib", reason: "needs-confirmation"), RejectedBody(item: "sync", reason: "needs-confirmation"),
            ], onDisk: 5_020_000_000, frees: 5_020_000_000)])
        }
        await m.clean()
        clock.advance(1); m.refreshArming()
        return (e, app, m, clock)
    }

    @Test func theConfirmation() async throws {
        let (_, app, m, _) = try await confirming()
        guard case .confirm(let c) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(c.asks.count == 2 && c.askOn.isEmpty && c.refused.count == 1)
        try await snapshot("files-03-confirm", window(app))
    }

    /// Five items ticked under All, the Large filter on: the list behind shows two, the card names all five.
    @Test func theConfirmationNamesTheTickedItemsTheListBehindDoesNotShow() async throws {
        let items = [Recorded.fileItem("big1", "Holiday 2023.mov", mb: 4_200, days: 430), Recorded.fileItem("big2", "Wedding.mov", mb: 2_100, days: 700),
                     Recorded.fileItem("s1", "Notes.zip", mb: 120, days: 500, kind: "archive", dir: "Documents"),
                     Recorded.fileItem("s2", "Old backup.dmg", mb: 300, days: 900, kind: "disk-image", dir: "Downloads"),
                     Recorded.fileItem("s3", "Scan.mov", mb: 80, days: 610)]
        let (e, app, m, clock) = await scanned(items)
        for it in m.items { m.toggle(it) }
        m.filter = .large
        e.script("plan", [Recorded.filesPlan(items.map(\.id), onDisk: items.reduce(0) { $0 + $1.sizeOnDisk },
                                            frees: items.reduce(0) { $0 + $1.sizeOnDisk })])
        await m.clean()
        clock.advance(1); m.refreshArming()
        #expect(m.confirmedItems.count == 5 && m.confirmedHiddenCount == 3)
        try await snapshot("files-03c-confirm-hidden", window(app))
    }

    /// More items than the card shows at once: the list scrolls.
    @Test func theConfirmationOfManyItemsScrollsItsList() async throws {
        let items = Recorded.filesMany()
        let (e, app, m, clock) = await scanned(items)
        for it in m.items.prefix(9) { m.toggle(it) }
        let ids = m.items.prefix(9).map(\.id)
        let total = m.items.prefix(9).reduce(Int64(0)) { $0 + $1.sizeOnDisk }
        e.script("plan", [Recorded.filesPlan(Array(ids), onDisk: total, frees: total)])
        await m.clean()
        clock.advance(1); m.refreshArming()
        try await snapshot("files-03d-confirm-scrolling", window(app))
    }

    @Test func theConfirmationWithAnItemThatAsksFirstSwitchedOn() async throws {
        let (e, app, m, clock) = try await confirming()
        e.script("plan", [Recorded.filesPlan(["film", "zip", "lib"], rejected: [
            RejectedBody(item: "scans", reason: "file-open", detail: "Preview has it open"),
            RejectedBody(item: "sync", reason: "needs-confirmation")], onDisk: 10_520_000_000, frees: 10_520_000_000)])
        await m.setAsk("lib", on: true)
        clock.advance(1); m.refreshArming()
        try await snapshot("files-03b-confirm-switch-on", window(app))
    }

    @Test func theConfirmationThatNeedsTheCountTyped() async throws {
        let (_, app, m, _) = try await confirming(count: true)
        guard case .confirm(let c) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(c.summary.countRequired && c.summary.countNeeded == 30)
        m.setTypedCount("30")
        try await snapshot("files-04-confirm-count", window(app))
    }

    @Test func theConfirmationBeforeTheCountIsTyped() async throws {
        let (_, app, m, _) = try await confirming(count: true)
        #expect(!m.canConfirm)
        try await snapshot("files-04b-confirm-count-empty", window(app))
    }

    @Test func doneWithWhatWasMovedAndWhatWasLeftAlone() async throws {
        let (e, app, m, clock) = try await confirming()
        e.script("execute", Recorded.filesRun(["film", "zip"]))
        await m.confirm()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.trashed == 2)
        try await snapshot("files-05-done", window(app))
    }

    @Test func doneWithSomeLeftAloneForTheirOwnReasons() async throws {
        let (e, app, m, _) = try await confirming()
        e.script("execute", Recorded.filesRun(["film", "zip"], skipped: ["zip": ("changed", "")]))
        await m.confirm()
        try await snapshot("files-05b-done-left-alone", window(app))
    }

    @Test func theListWithASearchTyped() async throws {
        let (_, app, m, _) = await scanned(Recorded.filesMix())
        m.query = "mov"
        #expect(!m.rows.isEmpty && m.rows.count < m.items.count)
        try await snapshot("files-02d-list-search", window(app))
    }

    @Test func aFolderMacOSWillNotLetPreenReadOffersAllowAccess() async throws {
        let folder = "\(Recorded.home)/Desktop"
        let e = ScreenEngine()
        e.script("scan", [.event(.error(ErrorEvent(requestID: "x", code: "bad-request",
            message: "scanner: files option: search folder refused: \(folder) cannot be read: lstat \(folder): operation not permitted")))])
        let (app, m) = await filesWindow(e)
        m.chooseFolder(folder)
        await m.scan()
        #expect(m.state == .start && m.startNeedsAccess)
        try await snapshot("files-06b-folder-no-access", window(app))
    }

    @Test func aFolderTheEngineRefusedStaysOnStart() async throws {
        let e = ScreenEngine()
        e.script("scan", [.event(.error(ErrorEvent(requestID: "x", code: "bad-request",
            message: "scanner: files option: search folder refused: /etc is not inside the home folder \(Recorded.home)")))])
        let (app, m) = await filesWindow(e)
        m.chooseFolder("/etc")
        await m.scan()
        #expect(m.state == .start && m.startMessage != nil)
        try await snapshot("files-06-folder-refused", window(app))
    }

    @Test func scanningAFolder() async throws {
        let e = ScreenEngine()
        e.script("scan", [.event(.progress(ProgressEvent(requestID: "x", items: 14, bytes: 21_400_000_000))), .hold])
        let (app, m) = await filesWindow(e)
        m.chooseFolder("\(Recorded.home)/Movies")
        let t = Task { await m.scan() }
        try await waitUntil("the scan") { if case .scanning(let n, _) = m.state, n > 0 { true } else { false } }
        try await snapshot("files-07-scanning", window(app))
        e.finishHeld(); await t.value
    }

    @Test func nothingFound() async throws {
        let (_, app, m, _) = await scanned([])
        #expect(m.items.isEmpty)
        try await snapshot("files-08-nothing-found", window(app))
    }
}
