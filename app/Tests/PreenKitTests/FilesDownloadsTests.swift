import Foundation
import Testing
@testable import PreenKit

// The Downloads list of the Files module: the wire fields, the sources and their
// order, the one group tick, the one id of an item that two lists show, and the
// untrusted text of a source.

// MARK: Builders

private func dlItem(_ id: String, source: String = "Safari", mb: Int64 = 100, addedDaysAgo: Double = 100, risk: String = "review",
                    group: String = "downloads", name: String? = nil, _ edit: (inout FilesFields) -> Void = { _ in }) -> ItemBody {
    var f = FilesFields()
    f.kind = "archive"; f.lastOpenedSource = "modified"; f.sharesBlocks = "none"; f.frees = mb * 1_000_000
    f.source = source
    let base = Date(timeIntervalSince1970: 1_000_000)
    f.added = ISO8601DateFormatter().string(from: base.addingTimeInterval(-addedDaysAgo * 86_400))
    edit(&f)
    let file = name ?? "\(id).zip"
    return ItemBody(id: id, path: "/Users/t/Downloads/\(file)", rule: group == "downloads" ? "files.downloads" : "files.large-old",
                    module: "files", group: group, title: file, risk: risk, remove: "trash", preselected: false,
                    sizeOnDisk: mb * 1_000_000, nominalSize: mb * 1_000_000,
                    lastUsed: f.added, files: f)
}

private func dlScan(_ items: [ItemBody], notes: [NoteBody] = []) -> [Step] {
    items.map { Step.event(.item(ItemEvent(requestID: "x", item: $0))) } + [
        .event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", state: "finished", notes: notes,
                                       groups: [group("large-old", title: "Large and old files", items: 0, size: 0),
                                                group("downloads", title: "Downloads", items: items.count, size: 1)],
                                       free: FreeBody(raw: 1000, withPurgeable: 2000))))
    ]
}

private func dlPlan(_ accepted: [String]) -> Step {
    .event(.planReady(PlanReadyEvent(
        requestID: "x", plan: "p1", accepted: accepted.map { AcceptedBody(item: $0, action: "trash") }, rejected: [],
        files: FilesPlanBody(items: accepted.count, files: accepted.count, onDisk: 1, frees: 1))))
}

@MainActor
private func dlScanned(_ items: [ItemBody], notes: [NoteBody] = []) async -> (FilesModel, ScriptedEngine) {
    let e = ScriptedEngine()
    e.script("scan", dlScan(items, notes: notes))
    let m = FilesModel(client: e, now: { Date(timeIntervalSince1970: 1_000_000) },
                       preferences: Preferences(store: MemoryPreferenceStore()), home: "/Users/t")
    m.chooseFolder("/Users/t/Movies")
    await m.scan()
    return (m, e)
}

private func jsonItem(_ extra: String) -> Data {
    Data("""
    {"id":"i1","path":"/Users/t/Downloads/a.zip","rule":"files.downloads","module":"files","group":"downloads","title":"a.zip",
     "risk":"review","remove":"trash","preselected":false,"size_on_disk":10,"nominal_size":10\(extra)}
    """.utf8)
}

// MARK: The wire

struct FilesDownloadsWireTests {
    @Test func theNewFieldsDecode() throws {
        let it = try JSONDecoder().decode(ItemBody.self, from: jsonItem(#","source":"Safari","folder":true,"also_in":["large-old"]"#))
        #expect(it.files.source == "Safari" && it.files.folder && it.files.alsoIn == ["large-old"])
    }

    @Test func absentFieldsMeanEmptyOrFalse() throws {
        let it = try JSONDecoder().decode(ItemBody.self, from: jsonItem(""))
        #expect(it.files.source.isEmpty && !it.files.folder && it.files.alsoIn.isEmpty)
        #expect(it.files == FilesFields())
    }
}

// MARK: Sources and their order

@MainActor
struct FilesDownloadSourceTests {
    @Test func sourcesAreByNameWithoutCaseAndOtherIsLast() async {
        let (m, _) = await dlScanned([
            dlItem("a", source: "Other"), dlItem("b", source: "safari"), dlItem("c", source: "Mail"),
            dlItem("d", source: "SAFARI"), dlItem("e", source: "AirDrop"), dlItem("f", source: ""),
        ])
        let names = m.downloadSources.map(\.name)
        #expect(names.count == 4 && names.last == "Other")
        #expect(Array(names.dropLast()) == ["AirDrop", "Mail", "safari"])
        let safari = m.downloadSources.first { $0.id == "safari" }
        #expect(Set(safari?.items.map(\.id) ?? []) == ["b", "d"])
        #expect(Set(m.downloadSources.last?.items.map(\.id) ?? []) == ["a", "f"])
    }

    @Test func otherSortsLastEvenWhenItsNameSortsFirst() async {
        let (m, _) = await dlScanned([dlItem("a", source: "Other"), dlItem("b", source: "Zed"), dlItem("c", source: "Abc")])
        #expect(m.downloadSources.map(\.name) == ["Abc", "Zed", "Other"])
    }

    @Test func insideASourceTheOldestAddedComesFirstThenSizeOrName() async {
        let items = [dlItem("new", mb: 5, addedDaysAgo: 2, name: "b.zip"), dlItem("old", mb: 1, addedDaysAgo: 300, name: "c.zip"),
                     dlItem("mid", mb: 9, addedDaysAgo: 50, name: "a.zip"),
                     dlItem("none", mb: 3, name: "d.zip") { $0.added = nil }]
        let (m, _) = await dlScanned(items)
        #expect(m.downloadsSort == .added)
        #expect(m.downloadSources[0].items.map(\.id) == ["old", "mid", "new", "none"])
        m.downloadsSort = .size
        #expect(m.downloadSources[0].items.map(\.id) == ["mid", "new", "none", "old"])
        m.downloadsSort = .name
        #expect(m.downloadSources[0].items.map(\.id) == ["mid", "new", "old", "none"])
    }

    @Test func aPlainFolderIsSaidToBeAFolder() {
        let folder = dlItem("f", name: "unpacked") { $0.folder = true; $0.kind = "other" }
        #expect(FilesText.downloadKind(folder) == "Folder")
        #expect(FilesText.downloadKind(dlItem("g")) == "Archive")
    }

    @Test func hostileSourceTextIsShownCleaned() async {
        let evil = "\u{1B}[2J\u{202E}evil\u{200B}\u{7}\nname" + String(repeating: "x", count: 200)
        let cleaned = FilesText.cleanSource(evil)
        #expect(cleaned.unicodeScalars.allSatisfy { $0.value >= 0x20 && $0.value != 0x202E && $0.value != 0x200B && $0.value != 0x7F })
        #expect(cleaned.hasPrefix("[2Jevil name") && cleaned.count <= FilesText.sourceLimit)
        #expect(FilesText.cleanSource("\u{1B}\u{200B}\u{202E}") == "Other")
        #expect(FilesText.cleanSource("   ") == "Other")
        let (m, _) = await dlScanned([dlItem("a", source: evil)])
        let name = m.downloadSources[0].name
        #expect(name == cleaned && !name.contains("\u{1B}") && !name.contains("\u{202E}"))
        #expect(FilesText.sourceLine(dlItem("a", source: evil)) == "From \(cleaned)")
    }

    @Test func theNotesOfTheDownloadsRuleStayOutOfTheLargeAndOldSection() async {
        let notes = [NoteBody(rule: "files.large-old", path: "/Users/t", reason: "hidden", detail: "3 hidden entries skipped"),
                     NoteBody(rule: "files.downloads", path: "Downloads", reason: "hidden", detail: "2 hidden entries skipped"),
                     NoteBody(rule: "files.downloads", path: "Downloads", reason: "unreadable", detail: "1 entry could not be read"),
                     NoteBody(rule: "files.downloads", path: "Downloads", reason: "walk-cap", detail: "40 entries of this folder were not looked at; Downloads shows 5000 entries")]
        let (m, _) = await dlScanned([dlItem("a")], notes: notes)
        #expect(m.noteLines.count == 1)
        let lines = m.downloadNoteLines
        #expect(lines.count == 3)
        #expect(lines.allSatisfy { !FilesText_hasCode($0.text) })
        #expect(lines[1].text.contains("could not be read") && lines[2].text.contains("Some entries are missing"))
    }
}

private func FilesText_hasCode(_ text: String) -> Bool {
    text.range(of: #"\b[a-z]+(-[a-z]+)+\b"#, options: .regularExpression) != nil
}

// MARK: The source tick

@MainActor
struct FilesSourceTickTests {
    private func mix() -> [ItemBody] {
        [dlItem("a", source: "Safari"), dlItem("b", source: "Safari"),
         dlItem("never", source: "Safari", risk: "never-auto") { $0.synced = "icloud" },
         dlItem("cleanup", source: "Safari") { $0.elsewhere = "cleanup" },
         dlItem("open", source: "Safari") { $0.openBy = "Preview" },
         dlItem("m1", source: "Mail"), dlItem("vm", source: "Parallels", risk: "never-auto")]
    }

    @Test func theTickShowsAllSomeOrNoneAndNothingStartsTicked() async {
        let (m, _) = await dlScanned(mix())
        let safari = { m.downloadSources.first { $0.id == "safari" }! }
        #expect(m.selected.isEmpty && m.sourceTick(safari()) == .off)
        m.toggle(m.items.first { $0.id == "a" }!)
        #expect(m.sourceTick(safari()) == .mixed)
        m.toggle(m.items.first { $0.id == "b" }!)
        #expect(m.sourceTick(safari()) == .mixed)
        m.toggle(m.items.first { $0.id == "never" }!)
        #expect(m.sourceTick(safari()) == .on)
    }

    @Test func theTickTakesNeverAutoRowsAndSkipsRowsOfAnotherModule() async {
        let (m, _) = await dlScanned(mix())
        m.toggleSource("safari")
        #expect(m.selected == ["a", "b", "never"])
        #expect(m.selected.isDisjoint(with: ["cleanup", "open", "m1"]))
        // A source with only a never-auto row has a tick.
        let vm = m.downloadSources.first { $0.id == "parallels" }!
        #expect(m.sourceTick(vm) == .off)
        m.toggleSource("parallels")
        #expect(m.selected.contains("vm"))
    }

    @Test func untickingUnticksTheSameRowsAndLeavesTheOthersAsTheyWere() async {
        let (m, _) = await dlScanned(mix())
        m.toggle(m.items.first { $0.id == "m1" }!)
        m.toggleSource("safari")
        #expect(m.selected == ["a", "b", "never", "m1"])
        m.toggleSource("safari")
        #expect(m.selected == ["m1"])
        // A partly ticked source is ticked all, not unticked.
        m.toggle(m.items.first { $0.id == "a" }!)
        m.toggleSource("safari")
        #expect(m.selected == ["a", "b", "never", "m1"])
    }

    @Test func aNeverAutoRowIsCoveredByTheGroupTick() async {
        let items = [dlItem("a", source: "Safari"), dlItem("never", source: "Safari", risk: "never-auto")]
        let (m, _) = await dlScanned(items)
        m.toggle(m.items.first { $0.id == "never" }!)
        m.toggleSource("safari")
        #expect(m.selected == ["a", "never"])
        m.toggleSource("safari")
        #expect(m.selected.isEmpty)
    }
}

// MARK: One item, two lists

@MainActor
struct FilesTwoListsTests {
    private func both() -> [ItemBody] {
        [dlItem("film", source: "Other", mb: 2_000, name: "film.mov") { $0.alsoIn = ["large-old"]; $0.kind = "video" },
         dlItem("dl", source: "Safari"),
         dlItem("clip", mb: 1_500, group: "large-old", name: "clip.mov") { $0.source = "" }]
    }

    @Test func largeAndOldShowsItsOwnItemsAndTheDownloadsItemsThatSayAlsoLargeOld() async {
        let (m, _) = await dlScanned(both())
        #expect(Set(m.largeOldItems.map(\.id)) == ["film", "clip"])
        #expect(Set(m.downloadItems.map(\.id)) == ["film", "dl"])
        #expect(Set(m.rows.map(\.id)) == ["film", "clip"])
        #expect(m.count(for: .all) == 2)
    }

    @Test func oneIdIsOneTickInBothListsAndIsPlannedOnce() async {
        let (m, e) = await dlScanned(both())
        let film = m.items.first { $0.id == "film" }!
        m.toggle(film)
        #expect(m.isSelected(film))
        #expect(m.sourceTick(m.downloadSources.first { $0.id == "other" }!) == .on)
        m.toggleSource("other")
        #expect(!m.isSelected(film) && m.selected.isEmpty)
        m.toggle(film)
        m.toggleSource("safari")
        #expect(m.selected == ["film", "dl"] && m.selection.count == 2)
        e.script("plan", [dlPlan(["film", "dl"])])
        await m.clean()
        let ids = e.requests.compactMap { r -> [String]? in if case .planFiles(_, let i, _, _) = r { i } else { nil } }
        #expect(ids.count == 1 && ids[0].sorted() == ["dl", "film"] && Set(ids[0]).count == ids[0].count)
    }

    @Test func theConfirmationNamesTheSourceOfADownloadsItem() async {
        let (m, e) = await dlScanned(both())
        m.toggleSource("safari")
        e.script("plan", [dlPlan(["dl"])])
        await m.clean()
        guard case .confirm = m.state else { Issue.record("not confirming: \(m.state)"); return }
        let item = m.confirmedItems[0]
        #expect(FilesText.sourceLine(item) == "From Safari")
        #expect(FilesText.sourceLine(dlItem("o", source: "Other")) == "Source not known")
        #expect(FilesText.sourceLine(m.items.first { $0.id == "clip" }!) == nil)
    }

    @Test func aScanStartsOnLargeAndOldAndStartingOverResetsIt() async {
        let (m, _) = await dlScanned(both())
        #expect(m.list == .largeOld)
        m.list = .downloads
        m.startOver()
        #expect(m.list == .largeOld)
    }
}
