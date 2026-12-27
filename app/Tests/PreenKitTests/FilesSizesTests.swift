import Foundation
import Testing
@testable import PreenKit

// The Folder sizes list of the Files module: the node event, the scan that asks
// for it, the shown folder and the way through the tree, the share bar, the
// notes of the walk and the progress of the measuring.

// MARK: Builders

private func node(_ id: Int, _ parent: Int, _ name: String, kind: String = "folder", mb: Int64) -> SizeNode {
    SizeNode(id: id, parent: parent, name: name, kind: kind, onDisk: mb * 1_000_000, logical: mb * 1_000_000, entries: 1)
}

/// Root (100) holds A (60, holds A1 and A2), B (30, an empty folder), p.app (6, a package with a child), f (3, a file)
/// and the smaller line (1). A1 holds A1x.
private func tree() -> [SizeNode] {
    [
        node(1, 0, "Root", mb: 100),
        node(2, 1, "A", mb: 60),
        node(3, 1, "B", mb: 30),
        node(4, 1, "p.app", kind: "package", mb: 6),
        node(5, 1, "f", kind: "file", mb: 3),
        node(6, 1, "", kind: "smaller", mb: 1),
        node(7, 2, "A1", mb: 50),
        node(8, 2, "A2", mb: 10),
        node(9, 4, "Contents", mb: 6),
        node(10, 7, "A1x", mb: 50),
    ]
}

private func sizesScan(_ nodes: [SizeNode], notes: [NoteBody] = [], progress: [ProgressEvent] = []) -> [Step] {
    progress.map { Step.event(.progress($0)) } + nodes.map { Step.event(.node(NodeEvent(requestID: "x", node: $0))) } + [
        .event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", state: "finished", notes: notes,
                                       groups: [group("large-old", title: "Large and old files", items: 0, size: 0)],
                                       free: FreeBody(raw: 1000, withPurgeable: 2000))))
    ]
}

/// A model whose first scan finished and whose sizes scan answered with `steps`.
@MainActor
private func sized(_ steps: [Step], clock: Clock = Clock()) async -> (FilesModel, ScriptedEngine) {
    let e = ScriptedEngine()
    e.scriptEach("scan", [sizesScan([]), steps])
    let m = FilesModel(client: e, now: { clock.date },
                       preferences: Preferences(store: MemoryPreferenceStore()), home: "/Users/t")
    m.chooseFolder("/Users/t/Documents")
    await m.scan()
    await m.scanSizes()
    return (m, e)
}

@MainActor
struct FilesSizesTests {
    @Test func testASizeNodeWithoutItsOptionalFieldsDecodes() throws {
        let base = #""id":4,"name":"A","kind":"folder","size_on_disk":10,"size":12,"entries":3"#
        for extra in ["", #","parent":2"#, #","cloud":5"#, #","partial":true"#] {
            let n = try JSONDecoder().decode(SizeNode.self, from: Data("{\(base)\(extra)}".utf8))
            #expect(n.id == 4 && n.name == "A" && n.onDisk == 10 && n.logical == 12 && n.entries == 3)
            #expect(n.parent == (extra.contains("parent") ? 2 : 0))
            #expect(n.cloud == (extra.contains("cloud") ? 5 : 0))
            #expect(n.partial == extra.contains("partial"))
        }
    }

    @Test func testASizeNodeWithoutAnIdStillFails() {
        let line = #"{"name":"A","kind":"folder","size_on_disk":10,"size":12,"entries":3}"#
        #expect(throws: DecodingError.self) { try JSONDecoder().decode(SizeNode.self, from: Data(line.utf8)) }
    }

    @Test func decodesNodeWithDefaults() throws {
        let full = #"{"type":"node","request_id":"2","id":2,"parent":1,"name":"film.mov","kind":"file","size_on_disk":4096,"size":4000,"cloud":7,"entries":1,"partial":true}"#
        guard case .node(let n) = try EngineEvent.decode(line: Data(full.utf8)) else { Issue.record("not a node"); return }
        #expect(n.requestID == "2")
        #expect(n.node == SizeNode(id: 2, parent: 1, name: "film.mov", kind: "file", onDisk: 4096, logical: 4000, cloud: 7, entries: 1, partial: true))
        let root = #"{"type":"node","request_id":"3","id":1,"name":"t","kind":"folder","size_on_disk":10,"size":9,"entries":4}"#
        let ev = try EngineEvent.decode(line: Data(root.utf8))
        #expect(ev.requestID == "3" && !ev.isTerminal)
        guard case .node(let r) = ev else { Issue.record("not a node"); return }
        #expect(r.node.parent == 0 && r.node.cloud == 0 && !r.node.partial && r.node.entries == 4)
    }

    @Test func scanRequestHasSizesOnlyWhenAsked() throws {
        let on = try JSONSerialization.jsonObject(with: EngineRequest.scanFiles(folder: "/f", minSize: 1, recentDays: 7, duplicates: false, sizes: true)
            .encoded(id: "t")) as? [String: Any]
        #expect(on?["sizes"] as? Bool == true && on?["duplicates"] == nil)
        let off = try JSONSerialization.jsonObject(with: EngineRequest.scanFiles(folder: "/f", minSize: 1, recentDays: 7, duplicates: false, sizes: false)
            .encoded(id: "t")) as? [String: Any]
        #expect(off?["sizes"] == nil)
    }

    @Test func scanSizesShowsTheRoot() async throws {
        let (m, e) = await sized(sizesScan(tree()))
        guard case .scanFiles(let folder, _, _, let dup, let sizes) = try #require(e.requests.last) else {
            Issue.record("not a files scan"); return
        }
        #expect(folder == "/Users/t/Documents" && !dup && sizes)
        guard case .scanFiles(_, _, _, _, let firstSizes) = try #require(e.requests.first) else { Issue.record("wrong event"); return }
        #expect(!firstSizes, "the first scan does not measure")
        #expect(m.state == .list && m.list == .sizes && m.sizesScanned && !m.duplicatesScanned)
        #expect(m.shownSizeFolder?.id == 1 && m.sizeCrumbs.map(\.id) == [1])
        #expect(!m.canSizeGoBack && !m.canSizeGoForward)
    }

    @Test func theDiskAboveTheList() async throws {
        var steps = sizesScan(tree())
        let volume = VolumeBody(total: 1_000_000, free: 250_000, freePurgeable: 350_000)
        steps[steps.count - 1] = .event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", volume: volume)))
        let (m, _) = await sized(steps)
        let d = try #require(m.sizesDisk)
        #expect(d.headline == "250 KB free of 1.00 MB")
        #expect(abs(d.bar.used - 0.65) < 0.001 && abs(d.bar.purgeable - 0.1) < 0.001)
        let root = try #require(m.shownSizeFolder)
        #expect(d.folder == FilesText.sizesOfDisk(root.name, root.onDisk, of: 1_000_000))
        m.startOver()
        #expect(m.sizesDisk == nil && m.sizesVolume == nil)

        let (old, _) = await sized(sizesScan(tree()))
        #expect(old.sizesDisk == nil, "an engine that says nothing of the disk gives no bar")
    }

    @Test func theFoldersPartOfTheDisk() {
        #expect(FilesText.sizesOfDisk("Movies", 25_000_000_000, of: 500_000_000_000) == "Movies: 25.0 GB, 5% of the disk")
        #expect(FilesText.sizesOfDisk("A", 1_000, of: 500_000_000_000) == "A: 1.00 KB, less than 1% of the disk")
        #expect(FilesText.sizesOfDisk("A", 0, of: 100) == "A: 0 bytes, 0% of the disk")
        #expect(FilesText.sizesOfDisk("A", 300, of: 100).hasSuffix("100% of the disk"))
    }

    @Test func theVolumeDecodesAndMayBeMissing() throws {
        func done(_ extra: String) throws -> ScanDoneEvent {
            try JSONDecoder().decode(ScanDoneEvent.self, from: Data(#"{"request_id":"1","state":"finished"\#(extra)}"#.utf8))
        }
        #expect(try done("").volume == nil)
        #expect(try done(#","volume":{"total":9,"free":1,"free_purgeable":2}"#).volume == VolumeBody(total: 9, free: 1, freePurgeable: 2))
    }

    @Test func scanSizesOnlyFromTheList() async {
        let e = ScriptedEngine()
        let m = FilesModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()), home: "/Users/t")
        m.chooseFolder("/Users/t/Documents")
        await m.scanSizes()
        #expect(e.requests.isEmpty && !m.sizesScanned)
    }

    @Test func childrenKeepEngineOrder() async {
        // The engine sends the children largest first; the list keeps its order even where sizes say otherwise.
        let nodes = [node(1, 0, "Root", mb: 10), node(2, 1, "small", mb: 1), node(3, 1, "big", mb: 9)]
        let (m, _) = await sized(sizesScan(nodes))
        #expect(m.shownSizeChildren.map(\.name) == ["small", "big"])
        #expect(m.sizeNodes.map(\.id) == [1, 2, 3])
    }

    @Test func openGoesIntoAFolderOnly() async {
        let (m, _) = await sized(sizesScan(tree()))
        let kids = m.shownSizeChildren
        #expect(kids.map(\.id) == [2, 3, 4, 5, 6])
        let a = kids[0], b = kids[1], pkg = kids[2], file = kids[3], smaller = kids[4]
        #expect(m.canOpen(a))
        #expect(!m.canOpen(b), "an empty folder does not open")
        #expect(!m.canOpen(pkg), "a package does not open, even with listed children")
        #expect(!m.canOpen(file) && !m.canOpen(smaller))
        for n in [b, pkg, file, smaller] { m.openSize(n) }
        #expect(m.shownSizeFolder?.id == 1 && !m.canSizeGoBack)
        m.openSize(a)
        #expect(m.shownSizeFolder?.id == 2 && m.shownSizeChildren.map(\.id) == [7, 8])
    }

    @Test func backAndForwardWalkTheTrail() async {
        let (m, _) = await sized(sizesScan(tree()))
        let all = m.sizeNodes
        m.openSize(all[1])   // A
        m.openSize(all[6])   // A1
        #expect(m.sizeCrumbs.map(\.id) == [1, 2, 7])
        m.sizeGoBack()
        #expect(m.sizeCrumbs.map(\.id) == [1, 2] && m.canSizeGoForward)
        m.sizeGoBack()
        #expect(m.sizeCrumbs.map(\.id) == [1] && !m.canSizeGoBack)
        m.sizeGoBack()
        #expect(m.sizeCrumbs.map(\.id) == [1], "nothing further back")
        m.sizeGoForward()
        m.sizeGoForward()
        #expect(m.sizeCrumbs.map(\.id) == [1, 2, 7] && !m.canSizeGoForward)
        m.sizeGoBack()
        m.openSize(all[7])   // A2: has no children, does not open
        #expect(m.sizeCrumbs.map(\.id) == [1, 2] && m.canSizeGoForward, "a refused open keeps Forward")
        m.sizeGoBack()
        m.openSize(all[1])
        #expect(!m.canSizeGoForward, "a new open clears Forward")
    }

    @Test func crumbCutsTheTrail() async {
        let (m, _) = await sized(sizesScan(tree()))
        let all = m.sizeNodes
        m.openSize(all[1]); m.openSize(all[6])
        m.sizeGoForward()
        m.sizeGo(to: all[6])
        #expect(m.sizeCrumbs.map(\.id) == [1, 2, 7] && m.canSizeGoBack, "the shown folder is no move")
        let backBefore = m.canSizeGoBack
        m.sizeGo(to: all[0])
        #expect(m.sizeCrumbs.map(\.id) == [1] && backBefore && !m.canSizeGoForward)
        m.sizeGoBack()
        #expect(m.sizeCrumbs.map(\.id) == [1, 2, 7], "Back returns to where the crumb was clicked")
        m.sizeGo(to: all[9])
        #expect(m.sizeCrumbs.map(\.id) == [1, 2, 7], "a node not in the trail is no move")
    }

    @Test func shareIsOfTheShownFolder() async {
        let (m, _) = await sized(sizesScan(tree()))
        let all = m.sizeNodes
        #expect(m.sizeShare(all[1]) == 0.6)
        m.openSize(all[1])
        #expect(m.sizeShare(all[6]) == 50.0 / 60.0)
        let huge = node(99, 2, "x", mb: 600)
        #expect(m.sizeShare(huge) == 1, "clamped to the whole")
        let (z, _) = await sized(sizesScan([node(1, 0, "Root", mb: 0), node(2, 1, "a", mb: 0)]))
        #expect(z.sizeShare(z.sizeNodes[1]) == 0, "an empty folder gives no share")
    }

    @Test func capAndFailNotesAreRead() async {
        let cap = NoteBody(rule: filesSizesRule, path: "/Users/t/Documents", reason: "size-cap")
        let (m, _) = await sized(sizesScan(tree(), notes: [cap]))
        #expect(m.sizesCapped && !m.sizesFailed)
        #expect(!m.noteLines.contains { $0.id.contains("size-cap") }, "the sizes notes stay out of Not Looked At")
        let fail = NoteBody(rule: filesSizesRule, path: "/Users/t/Documents", reason: "size-failed")
        let (f, _) = await sized(sizesScan([], notes: [fail]))
        #expect(f.sizesFailed && !f.sizesCapped && f.shownSizeFolder == nil)
        let other = NoteBody(rule: "files.large-old", path: "/Users/t", reason: "size-cap")
        let (o, _) = await sized(sizesScan(tree(), notes: [other]))
        #expect(!o.sizesCapped, "only notes of files.sizes count")
    }

    @Test func progressCarriesSizeCounts() async throws {
        let e = ScriptedEngine()
        e.scriptEach("scan", [sizesScan([]), [.hold]])
        let m = FilesModel(client: e, now: { Date(timeIntervalSince1970: 1_000_000) },
                           preferences: Preferences(store: MemoryPreferenceStore()), home: "/Users/t")
        m.chooseFolder("/Users/t/Documents")
        await m.scan()
        #expect(m.sizeCount == nil && m.sizeBytes == nil)
        let t = Task { await m.scanSizes() }
        await waitUntil("scanning") { if case .scanning = m.state { true } else { false } }
        e.push(.progress(ProgressEvent(requestID: "x", items: 12, bytes: 3_000, stage: .sizes)))
        await waitUntil("measuring") { m.sizeCount == 12 }
        #expect(m.sizeBytes == 3_000)
        e.push(.progress(ProgressEvent(requestID: "x", items: 20, bytes: 9_000, stage: .unknown)))
        await waitUntil("other stage") { m.sizeCount == nil }
        #expect(m.sizeBytes == nil, "nil outside the sizes stage")
        e.push(.progress(ProgressEvent(requestID: "x", items: 30, bytes: 10_000, stage: .sizes)))
        await waitUntil("measuring again") { m.sizeCount == 30 }
        for n in tree() { e.push(.node(NodeEvent(requestID: "x", node: n))) }
        e.push(.scanDone(ScanDoneEvent(requestID: "x", session: "s2", state: "finished", notes: [],
                                       groups: [], free: FreeBody(raw: 1, withPurgeable: 1))))
        e.finishHeld()
        await finish(t)
        #expect(m.sizeCount == nil && m.sizeBytes == nil, "nil again once the scan is done")
        #expect(m.sizesScanned && m.sizeNodes.count == 10)
    }

    @Test func resetClearsTheTree() async {
        let (m, _) = await sized(sizesScan(tree()))
        m.openSize(m.sizeNodes[1])
        m.startOver()
        #expect(m.sizeNodes.isEmpty && !m.sizesScanned && m.sizeCount == nil && m.sizeBytes == nil)
        #expect(m.shownSizeFolder == nil && m.sizeCrumbs.isEmpty && !m.canSizeGoBack && !m.canSizeGoForward)
        #expect(m.list == .largeOld)
    }
}

// MARK: Moving to the Trash

private func removable(_ id: Int, _ parent: Int, _ name: String, kind: String = "folder", mb: Int64) -> SizeNode {
    var n = node(id, parent, name, kind: kind, mb: mb)
    n.itemID = "size-\(id)"
    return n
}

private func planned(_ ids: [String]) -> [Step] {
    [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1", accepted: ids.map { AcceptedBody(item: $0, action: "trash") })))]
}

@MainActor
struct FilesSizesRemoveTests {
    private func tree() -> [SizeNode] {
        [node(1, 0, "Root", mb: 100), removable(2, 1, "old", mb: 60), removable(3, 1, "f", kind: "file", mb: 3),
         node(4, 1, "Library", mb: 10), removable(5, 2, "inside", mb: 5)]
    }

    @Test func aNodeWithoutAnItemIsNeverTicked() async {
        let (m, e) = await sized(sizesScan(tree()))
        let before = e.requests.count
        m.toggleSize(m.sizeNodes[3])
        await m.askSizeRemoval()
        #expect(m.sizeTicked.isEmpty && m.sizeQuestion == nil && e.requests.count == before)
    }

    @Test func nothingMovesUntilEveryFolderIsTicked() async {
        let (m, e) = await sized(sizesScan(tree()))
        e.script("plan", planned(["size-2", "size-3"]))
        m.toggleSize(m.sizeNodes[1]); m.toggleSize(m.sizeNodes[2])
        await m.askSizeRemoval()
        #expect(m.sizeQuestion?.rows.map(\.isFolder) == [true, false])
        #expect(m.sizeQuestion?.checked.isEmpty == true && m.sizeQuestion?.canMove == false)
        let before = e.requests.count
        await m.moveSizes()
        #expect(e.requests.count == before, "nothing is run without the folder's box")
        m.checkSize("size-2", true)
        #expect(m.sizeQuestion?.canMove == true)
    }

    @Test func aMovedNodeLeavesTheTreeAndItsFolders() async {
        let (m, _) = await sized(sizesScan(tree()))
        m.dropSizeNode(2)
        #expect(m.sizeNodes.map(\.id) == [1, 3, 4])
        #expect(m.sizeNodes[0].onDisk == 40_000_000)
    }
}

private func planOf(_ items: [(String, Int64, String)], count: Int = 0) -> [Step] {
    let accepted = items.map { id, entries, synced in
        var a = AcceptedBody(item: id, action: "trash")
        a.entries = entries; a.synced = synced
        a.sizeOnDisk = id == "size-2" ? 60_000_000 : 3_000_000
        return a
    }
    var files = FilesPlanBody()
    files.countRequired = count > 0; files.countNeeded = count
    return [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1", accepted: accepted, files: files)))]
}

private func result(_ id: String, _ state: String = "trashed", _ reason: String = "") -> Step {
    .event(.result(ResultEvent(requestID: "x", item: id, path: "", state: state, reason: reason, bytes: 1,
                               dryRun: false, trashedTo: "")))
}

private let runEnd = Step.event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(dryRun: false),
                                                      freeBefore: FreeBody(raw: 1), freeAfter: FreeBody(raw: 1))))

private func executes(_ e: ScriptedEngine) -> Int {
    e.requests.filter { if case .execute = $0 { true } else { false } }.count
}

@MainActor
struct FilesSizesRunTests {
    private let tree = [node(1, 0, "Root", mb: 100), removable(2, 1, "old", mb: 60),
                        removable(3, 1, "f", kind: "file", mb: 3), removable(5, 2, "inside", mb: 5)]

    /// A model in a real run, with the folder and the file ticked and the folder's box on.
    private func asked(_ plans: [[Step]], run: [Step], clock: Clock = Clock()) async -> (FilesModel, ScriptedEngine) {
        let (m, e) = await sized(sizesScan(tree), clock: clock)
        m.dryRun = false
        e.scriptEach("plan", plans)
        e.script("execute", run)
        m.toggleSize(m.sizeNodes[1]); m.toggleSize(m.sizeNodes[2])
        await m.askSizeRemoval()
        m.checkSize("size-2", true)
        clock.advance(FilesModel.armAfter)
        return (m, e)
    }

    private let both = planOf([("size-2", 3, ""), ("size-3", 1, "")])

    @Test func aMoveRunsToItsEndAndNamesWhatStayed() async {
        let (m, _) = await asked([both, both], run: [result("size-2"), result("size-3", "failed", "file-open"), runEnd])
        #expect(m.sizeQuestion?.rows.map(\.path) == ["~/Documents/old", "~/Documents/f"])
        await m.moveSizes()
        #expect(m.state == .list && m.sizeNodes.map(\.id) == [1, 3])
        #expect(m.sizeNotice?.contains("~/Documents/f: ") == true)
        #expect(m.sizeNotice?.contains(SizeRemoveText.old) == false)
        // The report names the move and marks what failed, apart from what was only stopped.
        #expect(m.sizeReport?.head == "Moved 1 item to the Trash.")
        #expect(m.sizeReport?.stayed.map(\.failed) == [true] && m.sizeReport?.notice == m.sizeNotice)
    }

    @Test func theYesNamesItsSizeAndSaysWhyItIsOff() async {
        let (m, _) = await asked([both], run: [runEnd])
        m.checkSize("size-2", false)
        guard let q = m.sizeQuestion else { Issue.record("no question"); return }
        #expect(SizeRemoveText.confirmButton(q) == "Move 63.0 MB to Trash")
        #expect(!q.canMove, "one box is still empty")
    }

    @Test func aFileThatCameInWhileTheQuestionWaitedAsksAgain() async {
        let more = planOf([("size-2", 4, ""), ("size-3", 1, "")])
        let (m, e) = await asked([both, more], run: [])
        await m.moveSizes()
        #expect(executes(e) == 0)
        #expect(m.sizeNotice == SizeRemoveText.askedAgain)
        #expect(m.sizeQuestion?.rows.first?.detail.contains("4 ") == true && m.sizeQuestion?.checked.isEmpty == true)
    }

    @Test func aSyncedFileHasItsOwnBoxAndLine() async {
        let (m, _) = await asked([planOf([("size-2", 3, ""), ("size-3", 1, "icloud")])], run: [])
        #expect(m.sizeQuestion?.rows.last?.cloud == "Also leaves iCloud and your other devices.")
        #expect(m.sizeQuestion?.canMove == false)
        m.checkSize("size-3", true)
        #expect(m.sizeQuestion?.canMove == true)
    }

    @Test func aRefusedRunSaysWhyAndNotThatSizesAreOld() async {
        let (m, _) = await asked([both, both], run: [.event(.error(ErrorEvent(code: "busy", message: "held")))])
        await m.moveSizes()
        #expect(m.state == .list && m.sizeNotice == SizeRemoveText.busy)
    }

    @Test func anOldListSaysSo() async {
        let (m, _) = await asked([both, [.event(.error(ErrorEvent(code: "scan-expired", message: "x")))]], run: [])
        await m.moveSizes()
        #expect(m.sizeNotice == SizeRemoveText.listOld)
    }

    @Test func stopReachesTheRunAndALostHelperIsAnInterruptedMove() async {
        let (m, e) = await asked([both, both], run: [result("size-2"), .hold])
        let move = Task { await m.moveSizes() }
        await waitUntil("the first result") { !m.runOutcomes.isEmpty }
        #expect(!m.isPreparingPlan)
        await m.cancel()
        #expect(e.requests.contains { if case .cancel = $0 { true } else { false } })
        await m.engineDidExit(EngineExit(status: 1, bySignal: false, requested: false))
        e.finishHeld()
        await move.value
        guard case .interrupted(let message, _, let outcomes, _) = m.state else { Issue.record("\(m.state)"); return }
        #expect(message.contains("Some items may already be in the Trash") && outcomes.count == 1)
    }

    @Test func theSecondYesDoesNotTakeThePressOfTheFirst() async {
        let clock = Clock()
        let large = planOf([("size-2", 3, ""), ("size-3", 1, "")], count: 2)
        let (m, e) = await asked([large, large], run: [result("size-2"), result("size-3"), runEnd], clock: clock)
        await m.moveSizes()
        await m.moveSizes()
        #expect(executes(e) == 0 && m.sizeQuestion?.secondAsk == true)
        clock.advance(FilesModel.armAfter)
        await m.moveSizes()
        #expect(executes(e) == 1)
    }
}

@MainActor
struct SizeReasonTests {
    @Test(arguments: [("cancelled", SizeRemoveText.stopped), ("trash-failed", SizeRemoveText.trashRefused),
                      ("changed", "It changed after the scan"), ("gone", "already gone"),
                      ("open-failed", "could not open it safely"), ("log-failed", "could not write its log"),
                      ("holds-synced", "synced folder"), ("holds-protected", "protected place"),
                      ("protected", "protected"), ("virtual-machine", "virtual machine"),
                      ("app-library", "library of an app"), ("other-volume", "another volume"),
                      ("cloud-only", "cloud only"), ("locked", "locked"), ("partial", "could not be read"),
                      ("file-open", "open"), ("something-new", SizeRemoveText.leftAlone)])
    func eachReasonHasItsOwnWords(code: String, words: String) {
        let text = SizeRemoveText.stayed(reason: code)
        #expect(text.contains(words), "\(code): \(text)")
        #expect((text == SizeRemoveText.trashRefused) == (code == "trash-failed"))
    }
}

@Suite struct FilesHeadTests {
    @Test func onlyTheSearchesWithALeastSizeNameIt() {
        func head(_ l: FilesList, _ folder: String) -> String {
            FilesText.head(l, folder: folder, home: "/Users/t", largeFloor: "50 MB", caption: FilesText.listCaption(l))
        }
        #expect(head(.largeOld, "/Users/t/Movies").hasPrefix("~/Movies, 50 MB or more. "))
        #expect(head(.duplicates, "/Users/t").hasPrefix("Home folder, 100 KB or more. "))
        #expect(head(.downloads, "/Users/t/Movies") == FilesText.listCaption(.downloads))
        #expect(head(.sizes, "/Users/t") == "Everything in your home folder, largest first.")
        #expect(head(.sizes, "/Users/t/Movies") == "Everything in this folder, largest first.")
    }
}
