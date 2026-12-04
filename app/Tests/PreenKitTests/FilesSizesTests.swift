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
private func sized(_ steps: [Step]) async -> (FilesModel, ScriptedEngine) {
    let e = ScriptedEngine()
    e.scriptEach("scan", [sizesScan([]), steps])
    let m = FilesModel(client: e, now: { Date(timeIntervalSince1970: 1_000_000) },
                       preferences: Preferences(store: MemoryPreferenceStore()), home: "/Users/t")
    m.chooseFolder("/Users/t/Documents")
    await m.scan()
    await m.scanSizes()
    return (m, e)
}

@MainActor
struct FilesSizesTests {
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
        guard case .scanFiles(_, _, _, _, let firstSizes) = try #require(e.requests.first) else { return }
        #expect(!firstSizes, "the first scan does not measure")
        #expect(m.state == .list && m.list == .sizes && m.sizesScanned && !m.duplicatesScanned)
        #expect(m.shownSizeFolder?.id == 1 && m.sizeCrumbs.map(\.id) == [1])
        #expect(!m.canSizeGoBack && !m.canSizeGoForward)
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
        e.push(.progress(ProgressEvent(requestID: "x", items: 12, bytes: 3_000, stage: filesSizesStage)))
        await waitUntil("measuring") { m.sizeCount == 12 }
        #expect(m.sizeBytes == 3_000)
        e.push(.progress(ProgressEvent(requestID: "x", items: 20, bytes: 9_000, stage: "files")))
        await waitUntil("other stage") { m.sizeCount == nil }
        #expect(m.sizeBytes == nil, "nil outside the sizes stage")
        e.push(.progress(ProgressEvent(requestID: "x", items: 30, bytes: 10_000, stage: filesSizesStage)))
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
