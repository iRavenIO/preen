import Foundation
import Testing
@testable import PreenKit
@testable import PreenUI

/// Pictures of the removal from Folder sizes.
@Suite(.serialized) @MainActor
struct FilesSizesScreenTests {
    private func node(_ id: Int, _ parent: Int, _ name: String, _ kind: String, _ gb: Double, why: String = "") -> SizeNode {
        var n = SizeNode(id: id, parent: parent, name: name, kind: kind, onDisk: Int64(gb * 1e9), logical: Int64(gb * 1e9),
                         cloud: 0, entries: kind == "folder" ? 1200 : 1, partial: false)
        if why.isEmpty { n.itemID = "size-\(id)" } else { n.why = why }
        return n
    }

    private var tree: [SizeNode] {
        [node(1, 0, "Home", "folder", 96, why: "root"),
         node(2, 1, "Old projects and everything that came with them over the years", "folder", 38),
         node(3, 1, "Movies", "folder", 25), node(4, 1, "Library", "folder", 18, why: "app-data"),
         node(5, 1, "Desktop", "folder", 9), node(6, 1, "archive.zip", "file", 5),
         node(7, 1, "Photos Library.photoslibrary", "package", 1, why: "app-library")]
    }

    private func scanned() async -> (ScreenEngine, AppModel, FilesModel, TestClock) {
        let e = ScreenEngine(), clock = TestClock()
        e.script("scan", Recorded.sizesScan(tree))
        e.helloResult = Recorded.filesHello
        let app = AppModel(client: e, now: { clock.date }, preferences: Preferences(store: MemoryPreferenceStore()),
                           home: Recorded.home, ownerCheck: UIOwnerCheck())
        await app.start()
        app.chooseScreen("files")
        let m = app.files!
        m.chooseFolder(Recorded.home)
        await m.scan()
        await m.scanSizes()
        m.preferences.sizesView = .list
        m.dryRun = false
        return (e, app, m, clock)
    }

    private func tick(_ m: FilesModel, _ ids: [Int]) {
        for n in m.sizeNodes where ids.contains(n.id) { m.toggleSize(n) }
    }

    private func planned(count: Int = 0) -> [ScreenEngine.Step] {
        func yes(_ id: String, _ gb: Double, _ entries: Int64, changed: String = "", synced: String = "") -> AcceptedBody {
            var a = AcceptedBody(item: id, action: "trash")
            a.sizeOnDisk = Int64(gb * 1e9); a.entries = entries; a.changed = changed; a.synced = synced
            return a
        }
        var files = FilesPlanBody()
        files.countRequired = count > 0; files.countNeeded = count
        return [.event(.planReady(PlanReadyEvent(
            requestID: "x", plan: "p", accepted: [yes("size-2", 38, 1200, changed: "Changed 3 days ago"),
                                                  yes("size-5", 9, 340, synced: "icloud"), yes("size-6", 5, 1)],
            rejected: [RejectedBody(item: "size-3", reason: "holds-protected")], files: files)))]
    }

    private func result(_ id: String, _ state: String, _ reason: String = "") -> ScreenEngine.Step {
        .event(.result(ResultEvent(requestID: "x", item: id, path: "", state: state, reason: reason, bytes: 1,
                                   dryRun: false, trashedTo: "")))
    }

    @Test func theListAndTheMapWithTicks() async throws {
        let (_, app, m, _) = await scanned()
        tick(m, [2, 6])
        try await snapshot("files-08-sizes-list", window(app))
        m.preferences.sizesView = .map
        try await snapshot("files-08b-sizes-map-ticked", window(app))
    }

    @Test func theQuestionAndTheSecondYes() async throws {
        let (e, app, m, clock) = await scanned()
        tick(m, [2, 3, 5, 6])
        e.script("plan", planned())
        await m.askSizeRemoval()
        m.checkSize("size-2", true)
        clock.advance(FilesModel.armAfter)
        #expect(m.sizeQuestion?.rows.count == 3 && m.sizeQuestion?.refused.count == 1)
        try await snapshot("files-08c-sizes-question", window(app))
        m.cancelSizeQuestion()
        e.script("plan", planned(count: 3))
        await m.askSizeRemoval()
        m.checkSize("size-2", true); m.checkSize("size-5", true)
        clock.advance(FilesModel.armAfter)
        await m.moveSizes()
        #expect(m.sizeQuestion?.secondAsk == true)
        clock.advance(FilesModel.armAfter)
        m.refreshArming()
        try await snapshot("files-08d-sizes-question-twice", window(app))
    }

    @Test func runningAndWhatStayed() async throws {
        let (e, app, m, clock) = await scanned()
        tick(m, [2, 3, 5, 6])
        e.script("plan", planned())
        e.script("execute", [result("size-2", "trashed"), .hold])
        await m.askSizeRemoval()
        m.checkSize("size-2", true); m.checkSize("size-5", true)
        clock.advance(FilesModel.armAfter)
        let move = Task { await m.moveSizes() }
        try await waitUntil("the first result") { if case .running(1, _, _, _) = m.state { true } else { false } }
        try await snapshot("files-08e-sizes-running", window(app))
        move.cancel()
        await move.value
        m.startOver()
        let (e2, app2, m2, clock2) = await scanned()
        tick(m2, [2, 3, 5, 6])
        e2.script("plan", planned())
        e2.script("execute", [result("size-2", "trashed"), result("size-5", "failed", "trash-failed"),
                              result("size-6", "skipped", "cancelled"),
                              .event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(dryRun: false),
                                                           freeBefore: FreeBody(raw: 1), freeAfter: FreeBody(raw: 1))))])
        await m2.askSizeRemoval()
        m2.checkSize("size-2", true); m2.checkSize("size-5", true)
        clock2.advance(FilesModel.armAfter)
        await m2.moveSizes()
        #expect(m2.sizeNotice?.contains(SizeRemoveText.trashRefused) == true)
        try await snapshot("files-08f-sizes-report", window(app2))
    }
}
