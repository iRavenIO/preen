import Foundation
import Testing
@testable import PreenKit

// The Duplicates list of the Files module: the wire fields, the groups and their
// order, the copy that stays, the group action, the last copy that is never
// ticked, and the scan that compares contents.

// MARK: Builders

private func dupItem(_ id: String, group: String, keep: Bool = false, mb: Int64 = 10, frees: Int64? = nil,
                     dir: String = "Documents", listGroup: String = "duplicates", alsoIn: [String] = ["large-old"]) -> ItemBody {
    var f = FilesFields()
    f.kind = "other"; f.lastOpenedSource = "modified"; f.sharesBlocks = "none"
    f.frees = frees ?? mb * 1_000_000
    f.dupGroup = group; f.dupKeep = keep; f.alsoIn = alsoIn
    f.modified = "2026-01-01T00:00:00Z"
    return ItemBody(id: id, path: "/Users/t/\(dir)/\(id).bin", rule: "files.duplicates", module: "files", group: listGroup,
                    title: "\(id).bin", risk: "review", remove: "trash", preselected: false,
                    sizeOnDisk: mb * 1_000_000, nominalSize: mb * 1_000_000, lastUsed: f.modified, files: f)
}

private func plainItem(_ id: String) -> ItemBody {
    var f = FilesFields()
    f.kind = "video"; f.lastOpenedSource = "modified"; f.sharesBlocks = "none"; f.frees = 1_000_000
    return ItemBody(id: id, path: "/Users/t/Movies/\(id).mov", rule: "files.large-old", module: "files", group: "large-old",
                    title: "\(id).mov", risk: "review", remove: "trash", preselected: false,
                    sizeOnDisk: 1_000_000, nominalSize: 1_000_000, lastUsed: "2020-01-01T00:00:00Z", files: f)
}

private func dupScan(_ items: [ItemBody], notes: [NoteBody] = [], progress: [ProgressEvent] = []) -> [Step] {
    progress.map { Step.event(.progress($0)) } + items.map { Step.event(.item(ItemEvent(requestID: "x", item: $0))) } + [
        .event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", state: "finished", notes: notes,
                                       groups: [group("large-old", title: "Large and old files", items: 0, size: 0)],
                                       free: FreeBody(raw: 1000, withPurgeable: 2000))))
    ]
}

@MainActor
private func dupScanned(_ items: [ItemBody]) async -> (FilesModel, ScriptedEngine) {
    let e = ScriptedEngine()
    e.script("scan", dupScan(items))
    let m = FilesModel(client: e, now: { Date(timeIntervalSince1970: 1_000_000) },
                       preferences: Preferences(store: MemoryPreferenceStore()), home: "/Users/t")
    m.chooseFolder("/Users/t/Documents")
    await m.scan()
    return (m, e)
}

/// Three copies of group A (a2 is the engine's mark), two of group B, one single copy of C, and one plain file.
private func threeGroups() -> [ItemBody] {
    [
        dupItem("a1", group: "A", mb: 50, dir: "Desktop"),
        dupItem("a2", group: "A", keep: true, mb: 50),
        dupItem("a3", group: "A", mb: 50, dir: "Movies"),
        dupItem("b1", group: "B", keep: true, mb: 20),
        dupItem("b2", group: "B", mb: 20, dir: "Downloads"),
        dupItem("c1", group: "C", keep: true, mb: 99),
        plainItem("p1"),
    ]
}

@MainActor
struct FilesDuplicatesTests {
    @Test func decodesDupFields() throws {
        let json = Data("""
        {"id":"i1","path":"/Users/t/a.bin","rule":"files.duplicates","module":"files","group":"duplicates","title":"a.bin",
         "risk":"review","remove":"trash","preselected":false,"size_on_disk":10,"nominal_size":10,"dup_group":"g7","dup_keep":true}
        """.utf8)
        let it = try JSONDecoder().decode(ItemBody.self, from: json)
        #expect(it.files.dupGroup == "g7" && it.files.dupKeep)
        let bare = try JSONDecoder().decode(ItemBody.self, from: Data(#"{"id":"i2","path":"/a","rule":"r","module":"files","group":"large-old","title":"a","risk":"review","remove":"trash","preselected":false,"size_on_disk":1,"nominal_size":1}"#.utf8))
        #expect(bare.files.dupGroup.isEmpty && !bare.files.dupKeep)
    }

    @Test func scanRequestHasDuplicatesOnlyWhenAsked() throws {
        let on = try JSONSerialization.jsonObject(with: EngineRequest.scanFiles(folder: "/f", minSize: 1, recentDays: 7, duplicates: true, sizes: false)
            .encoded(id: "t")) as? [String: Any]
        #expect(on?["duplicates"] as? Bool == true)
        let off = try JSONSerialization.jsonObject(with: EngineRequest.scanFiles(folder: "/f", minSize: 1, recentDays: 7, duplicates: false, sizes: false)
            .encoded(id: "t")) as? [String: Any]
        #expect(off?["duplicates"] == nil)
        #expect(off?["min_size"] as? Int == 1 && off?["recent_days"] as? Int == 7)
    }

    @Test func groupsDropSingles() async {
        let (m, _) = await dupScanned(threeGroups())
        #expect(m.duplicateGroups.map(\.id) == ["A", "B"])
        #expect(m.duplicateGroups[0].copies.map(\.id) == ["a1", "a2", "a3"], "copies by path: Desktop, Documents, Movies")
    }

    @Test func groupsSortGainFirstSharedLast() {
        let items = [
            dupItem("s1", group: "S", keep: true, mb: 900, frees: 0), dupItem("s2", group: "S", mb: 900, frees: 0),
            dupItem("x1", group: "X", keep: true, mb: 5), dupItem("x2", group: "X", mb: 5),
            dupItem("y1", group: "Y", keep: true, mb: 30), dupItem("y2", group: "Y", mb: 30), dupItem("y3", group: "Y", mb: 30),
            dupItem("z1", group: "Z", keep: true, mb: 5), dupItem("z2", group: "Z", mb: 5),
        ]
        let g = FilesModel.groups(items)
        #expect(g.map(\.id) == ["Y", "X", "Z", "S"])
        #expect(g[0].gain == 60_000_000 && !g[0].shared)
        #expect(g[3].shared && g[3].gain == 0)
    }

    @Test func suggestedIsTheEnginesMark() async {
        let (m, _) = await dupScanned(threeGroups())
        let a = m.duplicateGroups[0]
        #expect(a.suggested == "a2" && m.keptCopy(a) == "a2")
        #expect(a.gain == 100_000_000)
        let unmarked = FilesModel.groups([dupItem("q2", group: "Q"), dupItem("q1", group: "Q")])
        #expect(unmarked[0].suggested == "q1", "no mark: the first copy by path")
        #expect(m.selected.isEmpty, "the scan ticks nothing")
    }

    @Test func selectOthersTicksAllButTheKept() async {
        let (m, _) = await dupScanned(threeGroups())
        let a = m.duplicateGroups[0]
        m.selectOthers(in: a)
        #expect(m.selected == ["a1", "a3"])
        #expect(m.selection.count == 2 && m.selection.onDisk == 100_000_000)
    }

    @Test func selectOthersLeavesOtherGroupsAlone() async {
        let (m, _) = await dupScanned(threeGroups())
        m.toggle(m.items.first { $0.id == "b2" }!)
        m.toggle(m.items.first { $0.id == "p1" }!)
        m.selectOthers(in: m.duplicateGroups[0])
        #expect(m.selected == ["a1", "a3", "b2", "p1"])
    }

    @Test func keepThisOneMovesTheMark() async {
        let (m, _) = await dupScanned(threeGroups())
        let a = m.duplicateGroups[0]
        m.selectOthers(in: a)
        let a3 = a.copies.first { $0.id == "a3" }!
        m.keep(a3, in: a)
        #expect(m.keptCopy(a) == "a3")
        #expect(m.selected == ["a1"], "the kept copy is unticked")
        m.selectOthers(in: a)
        #expect(m.selected == ["a1", "a2"])
        m.startOver()
        #expect(m.keptByGroup.isEmpty)
    }

    @Test func tickingTheLastCopyIsRefused() async {
        let (m, _) = await dupScanned(threeGroups())
        let b1 = m.items.first { $0.id == "b1" }!, b2 = m.items.first { $0.id == "b2" }!
        m.toggle(b1)
        #expect(m.selected == ["b1"])
        m.toggle(b2)
        #expect(m.selected == ["b1"], "b2 is the last unticked copy of B")
        m.toggle(b1)
        m.toggle(b2)
        #expect(m.selected == ["b2"])
    }

    @Test func testASingleCopyWithADupGroupCannotBeTickedAsThePlanRefusesIt() async {
        let (m, _) = await dupScanned(threeGroups())
        let c1 = m.items.first { $0.id == "c1" }!
        m.toggle(c1)
        #expect(m.selected.isEmpty)
    }

    @Test func testTheLastUntickedCopyOfAGroupStillCannotBeTicked() async {
        let (m, _) = await dupScanned(threeGroups())
        let a = ["a1", "a2", "a3"].map { id in m.items.first { $0.id == id }! }
        m.toggle(a[0]); m.toggle(a[1])
        m.toggle(a[2])
        #expect(m.selected == ["a1", "a2"])
    }

    @Test func testASingleCopyThatIsLockedStillCannotBeTicked() async {
        var locked = dupItem("l1", group: "L", keep: true)
        locked.files.locked = "locked"
        let (m, _) = await dupScanned([locked, plainItem("p1")])
        m.toggle(m.items.first { $0.id == "l1" }!)
        #expect(m.selected.isEmpty)
    }

    @Test func largeOldHidesPlainDuplicates() async {
        let items = [
            dupItem("d1", group: "D", keep: true, alsoIn: []), dupItem("d2", group: "D", alsoIn: ["large-old"]),
            dupItem("d3", group: "E", listGroup: "large-old", alsoIn: ["duplicates"]), plainItem("p1"),
        ]
        let (m, _) = await dupScanned(items)
        #expect(Set(m.largeOldItems.map(\.id)) == ["d2", "d3", "p1"])
        #expect(Set(m.duplicateItems.map(\.id)) == ["d1", "d2", "d3"])
    }

    @Test func scanDuplicatesReplacesResults() async throws {
        let e = ScriptedEngine()
        e.scriptEach("scan", [dupScan([plainItem("p1")]), dupScan(threeGroups(), notes: [
            NoteBody(rule: "files.duplicates", path: "/Users/t/Documents", reason: "unreadable", detail: "2 files could not be read"),
        ])])
        let m = FilesModel(client: e, now: { Date(timeIntervalSince1970: 1_000_000) },
                           preferences: Preferences(store: MemoryPreferenceStore()), home: "/Users/t")
        m.chooseFolder("/Users/t/Documents")
        m.setSizeFloor(.mb100)
        await m.scan()
        #expect(m.state == .list && !m.duplicatesScanned && m.list == .largeOld)
        m.toggle(m.items[0])
        await m.scanDuplicates()
        #expect(m.state == .list && m.duplicatesScanned && m.list == .duplicates)
        #expect(m.items.count == 7 && m.selected.isEmpty)
        #expect(m.duplicateNoteLines.count == 1 && m.noteLines.isEmpty)
        #expect(e.requests.count == 2)
        guard case .scanFiles(let folder, let min, let days, let dup, _) = try #require(e.requests.last) else {
            Issue.record("not a files scan"); return
        }
        #expect(folder == "/Users/t/Documents" && min == FilesText.SizeFloor.mb100.rawValue && days == FilesModel.recentDays && dup)
        guard case .scanFiles(_, _, _, let firstDup, _) = try #require(e.requests.first) else { Issue.record("wrong event"); return }
        #expect(!firstDup)
    }

    @Test func progressCarriesReadBytes() throws {
        let line = Data(#"{"type":"progress","request_id":"2","items":3,"bytes":30,"stage":"duplicates","read_bytes":4096,"read_left":8192}"#.utf8)
        let p = try JSONDecoder().decode(ProgressEvent.self, from: line)
        #expect(p.stage == .duplicates && p.readBytes == 4096 && p.readLeft == 8192)
        let plain = try JSONDecoder().decode(ProgressEvent.self, from: Data(#"{"request_id":"2","items":1,"bytes":1}"#.utf8))
        #expect(plain.readBytes == nil && plain.readLeft == nil)
        #expect(FilesText.comparingLine(read: 4096, left: 8192).hasPrefix("Comparing files: "))
    }
}
