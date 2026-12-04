import Foundation
import Testing
@testable import PreenKit

// The Large Files module: its wire fields from the recorded streams, the model
// that lists, plans, confirms and runs, and the rules that keep a person's own
// files safe. Each rule has a test of its own, named for the rule.

// MARK: Builders

private let filesHello = HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
    modules: [HelloModule(id: "cleanup", title: "Cleanup"), HelloModule(id: "files", title: "Files")], capabilities: [])

private func fInfo(frees: Int64, _ edit: (inout FilesFields) -> Void = { _ in }) -> FilesFields {
    var f = FilesFields(); f.kind = "video"; f.lastOpenedSource = "spotlight"; f.sharesBlocks = "none"; f.frees = frees
    edit(&f)
    return f
}

/// One item of the Files module. `daysAgo` is its last opening, counted from the clock's start.
private func fItem(_ id: String, mb: Int64 = 100, risk: String = "review", daysAgo: Double = 400,
                   partial: Bool = false, _ edit: (inout FilesFields) -> Void = { _ in }) -> ItemBody {
    let info = fInfo(frees: mb * 1_000_000, edit)
    let when = Date(timeIntervalSince1970: 1_000_000).addingTimeInterval(-daysAgo * 86_400)
    return ItemBody(id: id, path: "/Users/t/Movies/\(id).mov", rule: "files.large-old", module: "files", group: "large-old",
                    title: "\(id).mov", risk: risk, remove: "trash", preselected: false, sizeOnDisk: mb * 1_000_000,
                    nominalSize: mb * 1_000_000, lastUsed: ISO8601DateFormatter().string(from: when), partial: partial, files: info)
}

private func filesScan(_ items: [ItemBody], notes: [NoteBody] = []) -> [Step] {
    items.map { Step.event(.item(ItemEvent(requestID: "x", item: $0))) } + [
        .event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", state: "finished", notes: notes,
                                       groups: [group("large-old", title: "Large and old files", items: items.count, size: 1)],
                                       free: FreeBody(raw: 1000, withPurgeable: 2000))))
    ]
}

private func filesPlan(_ accepted: [String], rejected: [RejectedBody] = [], onDisk: Int64 = 200_000_000, frees: Int64 = 200_000_000,
                       atLeast: Bool = false, countRequired: Bool = false, needed: Int = 0, plan: String = "p1",
                       action: String = "trash", removal: String = "") -> Step {
    .event(.planReady(PlanReadyEvent(
        requestID: "x", plan: plan, accepted: accepted.map { AcceptedBody(item: $0, action: action) }, rejected: rejected,
        removal: removal,
        files: FilesPlanBody(items: accepted.count, files: accepted.count, onDisk: onDisk, frees: frees, freesAtLeast: atLeast,
                             countRequired: countRequired, countNeeded: needed,
                             openNote: "Programs of other users and of the system cannot be seen, so a file one of them has open may be in use.",
                             spaceNote: "These go to the Trash. The space comes back when the Trash is emptied."))))
}

private func filesRun(_ ids: [String], dry: Bool = false, reasons: [String: String] = [:]) -> [Step] {
    ids.map { id in
        let reason = reasons[id] ?? ""
        return Step.event(.result(ResultEvent(requestID: "x", item: id, path: "/Users/t/Movies/\(id).mov",
                                              state: reason.isEmpty ? "trashed" : "skipped", reason: reason,
                                              bytes: 100_000_000, dryRun: dry, trashedTo: dry || !reason.isEmpty ? "" : "/Users/t/.Trash/\(id).mov")))
    } + [.event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(
        trashed: ids.filter { reasons[$0] == nil }.count, skipped: reasons.count, trashedBytes: 100_000_000, dryRun: dry),
        freeBefore: FreeBody(raw: 1000), freeAfter: FreeBody(raw: 1000))))]
}

@MainActor
private func filesModel(_ e: ScriptedEngine, clock: Clock = Clock(), developer: Bool = false) -> FilesModel {
    FilesModel(client: e, now: { clock.date },
               preferences: developer ? kitDevPrefs() : Preferences(store: MemoryPreferenceStore()), home: "/Users/t")
}

/// A model that has scanned `items` in the folder Movies.
@MainActor
private func filesScanned(_ items: [ItemBody], notes: [NoteBody] = [], clock: Clock = Clock(), developer: Bool = false)
    async -> (FilesModel, ScriptedEngine, Clock) {
    let e = ScriptedEngine()
    e.script("scan", filesScan(items, notes: notes))
    let m = filesModel(e, clock: clock, developer: developer)
    m.chooseFolder("/Users/t/Movies")
    await m.scan()
    return (m, e, clock)
}

private func filesHasCode(_ text: String) -> Bool {
    text.range(of: #"\b[a-z]+(-[a-z]+)+\b"#, options: .regularExpression) != nil
}

// MARK: The recorded streams

private func filesRepoRoot(from file: String = #filePath) -> URL? {
    var dir = URL(fileURLWithPath: file).deletingLastPathComponent()
    for _ in 0..<10 {
        if FileManager.default.fileExists(atPath: dir.appendingPathComponent("core/serve/testdata/files").path) { return dir }
        dir.deleteLastPathComponent()
    }
    return nil
}

private func filesFill(_ line: String) -> String {
    var s = line
    s = s.replacingOccurrences(of: "\"$SIZE\"", with: "4096")
    s = s.replacingOccurrences(of: "\"$DATE\"", with: "\"2026-11-13T10:00:00Z\"")
    s = s.replacingOccurrences(of: "$HOME", with: "/Users/test")
    s = s.replacingOccurrences(of: "$PLAN", with: "3f9a1c0de2b45a67")
    s = s.replacingOccurrences(of: "$SESSION", with: "9b8c7d6e5f4a3b21")
    var out = ""
    var rest = Substring(s)
    while let r = rest.range(of: "$ITEM[") {
        out += rest[..<r.lowerBound]
        rest = rest[r.upperBound...]
        let digits = rest.prefix { $0.isNumber }
        rest = rest.dropFirst(digits.count + 1)
        out += "a1b2c3d4e5f6000\(digits)"
    }
    return out + rest
}

private func filesEvents(_ name: String) throws -> [EngineEvent] {
    let root = try #require(filesRepoRoot(), "repo root not found")
    let text = try String(contentsOf: root.appendingPathComponent("core/serve/testdata/files/\(name).out.jsonl"), encoding: .utf8)
    return try text.split(separator: "\n").filter { !$0.isEmpty }.map { try EngineEvent.decode(line: Data(filesFill(String($0)).utf8)) }
}

private func filesItems(_ events: [EngineEvent]) -> [ItemBody] {
    events.compactMap { if case .item(let e) = $0 { e.item } else { nil } }
}

@MainActor
struct FilesGoldenTests {
    @Test func everyRecordedFilesEventDecodesWithItsFilesFields() throws {
        let scan = try filesEvents("scan")
        let items = filesItems(scan)
        #expect(items.count == 4)
        let film = try #require(items.first { $0.title == "film.mov" })
        #expect(film.files.kind == "video" && film.files.lastOpenedSource == "modified" && film.files.sharesBlocks == "none")
        #expect(film.files.frees == 4096 && !film.files.freesUnknown && film.files.added == "2026-11-13T10:00:00Z")
        #expect(film.risk == "review" && film.remove == "trash" && !film.preselected)
        let vm = try #require(items.first { $0.title == "Win.pvm" })
        #expect(vm.files.package && vm.files.elsewhere == "virtual-machines" && vm.risk == "never-auto")
        let kinds = Set(filesItems(try filesEvents("refusals")).map(\.files.kind))
        #expect(kinds.isSuperset(of: ["disk-image", "video"]))
        let refusals = filesItems(try filesEvents("refusals"))
        #expect(refusals.contains { $0.files.openBy == "Preview" })
        #expect(refusals.contains { $0.files.openUnknown })
        #expect(refusals.contains { $0.files.elsewhere == "cleanup" })
        let recent = try #require(filesItems(try filesEvents("recent")).first)
        #expect(recent.files.recent && recent.files.recentDays == 7)
        // Other modules' items carry no Files field.
        let cleanup = try #require(refusals.first { $0.module == "cleanup" })
        #expect(cleanup.files == FilesFields())
    }

    @Test func theNotesOfTheScanAndThePlanBodiesDecode() throws {
        let scan = try filesEvents("scan")
        let notes = scan.compactMap { if case .scanDone(let d) = $0 { d.notes } else { nil } }.flatMap { $0 }
        #expect(Set(notes.map(\.reason)).isSuperset(of: ["hidden", "build-folders", "photos-library"]))
        let plans = try filesEvents("plan").compactMap { if case .planReady(let p) = $0 { p } else { nil } }
        let body = try #require(plans.first?.files)
        #expect(body.items == 2 && body.files == 2 && !body.countRequired && !body.freesAtLeast)
        #expect(body.openNote.hasPrefix("Programs of other users") && body.spaceNote.hasPrefix("These go to the Trash"))
        let counted = try filesEvents("count").compactMap { if case .planReady(let p) = $0 { p } else { nil } }
        let big = try #require(counted.first?.files)
        #expect(big.countRequired && big.countNeeded == 25 && big.items == 25)
        let refused = try filesEvents("refusals").compactMap { if case .planReady(let p) = $0 { p } else { nil } }.first
        #expect(Set(try #require(refused).rejected.map(\.reason)) == ["offered-elsewhere", "file-open", "open-unknown"])
        let errors = try filesEvents("count").compactMap { if case .error(let e) = $0 { e } else { nil } }
        #expect(errors.contains { $0.code == "count-mismatch" })
    }

    @Test func everyRecordedRefusalAndErrorHasWordsAndNoCode() throws {
        for ev in try filesEvents("refusals") + (try filesEvents("recent")) {
            guard case .planReady(let p) = ev else { continue }
            for r in p.rejected {
                let words = OverviewText.rejectionText(reason: r.reason, detail: r.detail)
                #expect(!filesHasCode(words), "\(r.reason): \(words)")
            }
        }
        for ev in try filesEvents("errors") {
            guard case .error(let e) = ev else { continue }
            let words = FilesText.folderRefusal(e.message)
            #expect(!words.contains("scanner") && !words.contains("files option") && !filesHasCode(words), "\(e.message): \(words)")
        }
    }
}

// MARK: Requests

@MainActor
struct FilesRequestTests {
    @Test func aScanSendsTheFolderTheLeastSizeAndTheRecentWindowAndNothingElse() async throws {
        let (m, e, _) = await filesScanned([fItem("a")])
        #expect(m.state == .list)
        guard case .scanFiles(let folder, let min, let days, _, _) = try #require(e.requests.first) else { Issue.record("not a files scan"); return }
        #expect(folder == "/Users/t/Movies" && min == 50_000_000 && days == 7)
        let json = String(decoding: try #require(e.requests.first).encodedForTest(), as: UTF8.self)
        #expect(json.contains("\"modules\":[\"files\"]") && json.contains("\"folder\":\"/Users/t/Movies\"") && json.contains("\"min_size\":50000000"))
        #expect(!json.contains("removal") && !json.contains("delete-permanently"))
    }

    @Test func theSizeAndAgeChoicesAreSentAndTheListSaysWhatOldMeans() async throws {
        let e = ScriptedEngine()
        e.script("scan", filesScan([fItem("a")]))
        let m = filesModel(e)
        m.chooseFolder("/Users/t/Downloads")
        m.setSizeFloor(.gb1); m.setAge(.oneYear)
        await m.scan()
        guard case .scanFiles(_, let min, _, _, _) = try #require(e.requests.first) else { Issue.record("not a files scan"); return }
        #expect(min == 1_000_000_000)
        #expect(m.age == .oneYear)
    }

    @Test func aScanNeedsAFolderTheWindowCanNameNoOtherWay() async {
        let e = ScriptedEngine()
        let m = filesModel(e)
        #expect(!m.canScan)
        await m.scan()
        #expect(e.requests.isEmpty && m.state == .start)
    }

    @Test func theQuickFoldersAreSuggestionsInsideTheHomeAndNothingIsChosenAtTheStart() {
        let m = filesModel(ScriptedEngine())
        #expect(m.folder == nil)
        #expect(m.quickFolders.map(\.path) == ["/Users/t/Desktop", "/Users/t/Documents", "/Users/t/Downloads", "/Users/t/Movies", "/Users/t/Music", "/Users/t/Pictures"])
    }
}

extension EngineRequest {
    fileprivate func encodedForTest() throws -> Data { try encoded(id: "t") }
}

// MARK: The start screen

@MainActor
struct FilesStartTests {
    @Test func aRefusedFolderStaysOnStartWithTheReasonAsASentence() async {
        let e = ScriptedEngine()
        e.script("scan", [engineError("bad-request", "scanner: files option: search folder refused: /etc is not inside the home folder /Users/t")])
        let m = filesModel(e)
        m.chooseFolder("/etc")
        await m.scan()
        #expect(m.state == .start)
        #expect(m.folder == "/etc")
        let said = m.startMessage ?? ""
        #expect(said == "Preen only looks in folders inside your home folder. Choose another folder.")
        #expect(!said.contains("scanner") && !filesHasCode(said))
    }

    @Test func everyRefusalOfTheEngineIsAPlainSentence() {
        for msg in ["scanner: files option: search folder refused: /Users/t/.hidden is in Library or Applications, in a tool's hidden folder, in an app bundle or in node_modules",
                    "scanner: files option: search folder refused: /Users/t/Nowhere does not exist",
                    "scanner: files option: search folder refused: \"relative/path\" is not an absolute path",
                    "scanner: files option: search folder refused: something new"] {
            let words = FilesText.folderRefusal(msg)
            #expect(words.hasSuffix(".") && !filesHasCode(words) && !words.contains("scanner"), Comment(rawValue: words))
        }
    }

    @Test func anotherErrorIsAFailureNotAFolderRefusal() async {
        let e = ScriptedEngine()
        e.script("scan", [engineError("scan-failed", "the disk is gone")])
        let m = filesModel(e)
        m.chooseFolder("/Users/t/Movies")
        await m.scan()
        guard case .failed(let message, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(message == "the disk is gone")
    }

    @Test func chosenFolderCanBeChangedAndAFreshChoiceClearsTheReason() async {
        let e = ScriptedEngine()
        e.script("scan", [engineError("bad-request", "scanner: files option: search folder refused: /etc is not inside the home folder /Users/t")])
        let m = filesModel(e)
        m.chooseFolder("/etc"); await m.scan()
        #expect(m.startMessage != nil)
        m.chooseFolder("/Users/t/Documents")
        #expect(m.startMessage == nil && m.folder == "/Users/t/Documents")
    }
}

// MARK: The list

@MainActor
struct FilesListTests {
    @Test func nothingIsTickedAtTheStartWhateverTheEngineSaysAndNoCallTicksTheWholeList() async {
        var pre = fItem("a"); pre.preselected = true
        let (m, e, _) = await filesScanned([pre, fItem("b"), fItem("c")])
        #expect(m.state == .list && m.selected.isEmpty && m.selection.count == 0)
        #expect(m.selection.line == "Nothing selected")
        // With nothing ticked the main button sends nothing.
        await m.clean()
        #expect(m.state == .list)
        #expect(!e.requests.contains { if case .planFiles = $0 { true } else { false } })
    }

    @Test func eachRowIsTickedOneAtATime() async throws {
        let (m, _, _) = await filesScanned([fItem("a", mb: 100), fItem("b", mb: 300)])
        let a = try #require(m.items.first { $0.id == "a" })
        m.toggle(a)
        #expect(m.selection.count == 1 && m.selection.onDisk == 100_000_000)
        m.toggle(a)
        #expect(m.selected.isEmpty)
    }

    @Test func aRowThatCannotBeSelectedSaysWhyInWordsAndATickDoesNothing() async {
        let items = [
            fItem("open") { $0.openBy = "Preview" }, fItem("unsure") { $0.openUnknown = true },
            fItem("new") { $0.recent = true; $0.recentDays = 7 }, fItem("locked") { $0.locked = "locked" },
            fItem("theirs") { $0.locked = "other-owner" }, fItem("elsewhere") { $0.elsewhere = "virtual-machines" },
            fItem("inside") { $0.elsewhereInside = true }, fItem("partial", partial: true), fItem("fine"),
        ]
        let (m, _, _) = await filesScanned(items)
        for it in m.items where it.id != "fine" {
            let why = m.unselectableReason(it) ?? ""
            #expect(!why.isEmpty && !filesHasCode(why), "\(it.id): \(why)")
            m.toggle(it)
        }
        #expect(m.selected.isEmpty)
        #expect(m.unselectableReason(m.items.first { $0.id == "fine" }!) == nil)
        #expect(m.unselectableReason(m.items.first { $0.id == "open" }!) == "Preview has it open. Close it there, then scan again.")
        #expect(m.unselectableReason(m.items.first { $0.id == "elsewhere" }!)?.hasPrefix("Virtual Machines offers this one") == true)
    }

    @Test func theMarksOfARowAreWordsForEachCase() {
        func texts(_ it: ItemBody) -> [String] { FilesText.marks(it).map(\.text) }
        #expect(texts(fItem("a") { $0.recent = true; $0.recentDays = 7 }) == ["Changed in the last 7 days"])
        #expect(texts(fItem("a") { $0.openBy = "Preview" }) == ["Open in Preview"])
        #expect(texts(fItem("a") { $0.openUnknown = true }) == ["Cannot tell whether it is open"])
        #expect(texts(fItem("a") { $0.locked = "locked" }) == ["Locked"])
        #expect(texts(fItem("a") { $0.locked = "other-owner" }) == ["Belongs to someone else"])
        #expect(texts(fItem("a", risk: "never-auto") { $0.synced = "icloud" }) == ["Synced with iCloud, asks first"])
        #expect(texts(fItem("a", risk: "never-auto") { $0.synced = "unknown" }) == ["May be synced, asks first"])
        #expect(texts(fItem("a", risk: "never-auto") { $0.kind = "library" }) == ["App library, asks first"])
        #expect(texts(fItem("a", risk: "never-auto") { $0.kind = "vm" }) == ["Virtual machine, asks first"])
        #expect(texts(fItem("a") { $0.elsewhere = "cleanup" }) == ["Offered in Junk Files"])
        #expect(texts(fItem("a") { $0.elsewhereInside = true }) == ["Holds an item another module offers"])
        #expect(texts(fItem("a")).isEmpty)
        for it in [fItem("a") { $0.openBy = "Preview" }, fItem("b", risk: "never-auto") { $0.synced = "file-provider" }] {
            for t in texts(it) { #expect(!filesHasCode(t), Comment(rawValue: t)) }
        }
    }

    @Test func whatARowFreesIsInPlainWordsAndNeverAnUnknownZero() {
        #expect(FilesText.frees(fItem("a", mb: 100)) == "frees 100 MB")
        #expect(FilesText.frees(fItem("a") { $0.freesUnknown = true; $0.frees = nil }) == "frees not known")
        #expect(FilesText.frees(fItem("a") { $0.frees = nil }) == "frees not known")
        #expect(FilesText.frees(fItem("a") { $0.hardLinks = 1; $0.frees = 0; $0.freesUnknown = false }) == "frees nothing: another name of this file stays")
        #expect(FilesText.frees(fItem("a") { $0.sharesBlocks = "all"; $0.frees = 0 }) == "frees nothing: shares its space with a copy")
        #expect(FilesText.frees(fItem("a", mb: 100) { $0.sharesBlocks = "some" }).contains("shares space with a copy"))
    }

    // Finding 9: the footer says what is ticked and how big it is on disk, and leaves "frees" to the engine's plan.
    @Test func theFooterCountsWhatIsTickedAndNeverSaysWhatItFrees() async throws {
        let (m, _, _) = await filesScanned([fItem("a", mb: 100), fItem("b", mb: 300) { $0.freesUnknown = true; $0.frees = nil },
                                            fItem("c", mb: 50) { $0.sharesBlocks = "some" }])
        m.toggle(try #require(m.items.first { $0.id == "a" }))
        #expect(m.selection.line == "1 item selected, 100 MB on disk")
        m.toggle(try #require(m.items.first { $0.id == "b" }))
        #expect(m.selection.line == "2 items selected, 400 MB on disk")
        m.toggle(try #require(m.items.first { $0.id == "a" }))
        #expect(m.selection.line == "1 item selected, 300 MB on disk")
        m.toggle(try #require(m.items.first { $0.id == "c" }))
        #expect(!m.selection.line.contains("frees") && !m.selection.line.contains("0 B"))
    }

    // Finding 9, the case the review named: two names of one file, both ticked. The footer's old "frees nothing"
    // was wrong, because the plan frees the whole file once. The footer says nothing about it now.
    @Test func twoNamesOfOneFileTickedTogetherAreNotCalledNothingByTheFooter() async throws {
        let (m, _, _) = await filesScanned([fItem("n1", mb: 700) { $0.hardLinks = 1; $0.frees = 0 },
                                            fItem("n2", mb: 700) { $0.hardLinks = 1; $0.frees = 0 }])
        for it in m.items { m.toggle(it) }
        #expect(m.selection.count == 2 && !m.selection.line.contains("frees"))
    }

    @Test func filtersShowLargeAndOldAndTheOldAgeIsTheOneThePersonChose() async {
        let (m, _, _) = await filesScanned([fItem("big", mb: 2000, daysAgo: 10), fItem("old", mb: 60, daysAgo: 400),
                                            fItem("both", mb: 1500, daysAgo: 900), fItem("small", mb: 70, daysAgo: 5)])
        #expect(m.arranged(filter: .all, sort: .size).map(\.id) == ["big", "both", "small", "old"])
        #expect(m.arranged(filter: .large, sort: .size).map(\.id) == ["big", "both"])
        #expect(Set(m.arranged(filter: .old, sort: .size).map(\.id)) == ["old", "both"])
        m.setAge(.twoYears)
        #expect(m.arranged(filter: .old, sort: .size).map(\.id) == ["both"])
        #expect(m.count(for: .all) == 4 && m.count(for: .large) == 2 && m.count(for: .old) == 1)
    }

    @Test func sortsBySizeLastOpenedAndNameAndTheListIsMadeOncePerInput() async {
        let (m, _, _) = await filesScanned([fItem("b", mb: 100, daysAgo: 30), fItem("a", mb: 300, daysAgo: 500), fItem("c", mb: 200, daysAgo: 900)])
        #expect(m.arranged(filter: .all, sort: .size).map(\.id) == ["a", "c", "b"])
        #expect(m.arranged(filter: .all, sort: .name).map(\.id) == ["a", "b", "c"])
        #expect(m.arranged(filter: .all, sort: .lastOpened).map(\.id) == ["c", "a", "b"])
        let runs = m.arrangeRuns
        _ = m.arranged(filter: .all, sort: .lastOpened); _ = m.arranged(filter: .all, sort: .lastOpened)
        #expect(m.arrangeRuns == runs)
        _ = m.arranged(filter: .old, sort: .lastOpened)
        #expect(m.arrangeRuns == runs + 1)
    }

    @Test func whenAFileWasLastOpenedAndWhereTheDateComesFromIsSaid() {
        let now = Date(timeIntervalSince1970: 1_000_000)
        #expect(FilesText.lastOpened(fItem("a", daysAgo: 400), now: now).hasPrefix("Opened "))
        #expect(FilesText.lastOpened(fItem("a", daysAgo: 400) { $0.lastOpenedSource = "modified" }, now: now).hasPrefix("Changed "))
        #expect(FilesText.lastOpened(fItem("a", daysAgo: 400) { $0.lastOpenedSource = "modified" }, now: now).hasSuffix("no opening date known"))
        var none = fItem("a"); none.lastUsed = nil
        #expect(FilesText.lastOpened(none, now: now) == "Last opened not known")
    }

    @Test func theNotesOfWhatWasNotLookedAtAreInWordsAndNeverHidden() async {
        let notes = [NoteBody(rule: "files.large-old", path: "/Users/t", reason: "hidden", detail: "1 hidden entry skipped"),
                     NoteBody(rule: "files.large-old", path: "/Users/t/Documents", reason: "cloud-only-files", detail: "30 files, 45.5 GB, are kept in the cloud only and use no space on this Mac", bytes: 45_500_000_000),
                     NoteBody(rule: "files.large-old", path: "/Users/t", reason: "build-folders", detail: "1 build folder offered by Developer, not here; size not measured"),
                     NoteBody(rule: "files.large-old", path: "/Users/t/Pictures/Library.photoslibrary", reason: "photos-library"),
                     NoteBody(rule: "files.large-old", path: "/Users/t/Movies", reason: "walk-cap"),
                     NoteBody(rule: "files.large-old", path: "/Users/t", reason: "process-policy"),
                     NoteBody(rule: "files.large-old", path: "/Users/t/Cloud", reason: "cloud-only-folder"),
                     NoteBody(rule: "files.large-old", path: "/Users/t/x", reason: "folder-refused", detail: "it is a link"),
                     NoteBody(rule: "files.large-old", path: "/Users/t", reason: "something-new", detail: "")]
        let (m, _, _) = await filesScanned([fItem("a")], notes: notes)
        let lines = m.noteLines
        #expect(lines.count == notes.count)
        for l in lines {
            #expect(!l.title.isEmpty && !l.text.isEmpty && !filesHasCode(l.title + " " + l.text), "\(l.title): \(l.text)")
        }
        #expect(lines.contains { $0.title == "Stored only in iCloud" && $0.text.contains("45.5 GB") && $0.text.contains("frees nothing") })
        #expect(!lines.contains { $0.text.contains("cloud-only") || $0.text.contains("dataless") })
    }

    @Test func noWordOfTheModuleSaysCloneInodeDatalessOrHardLink() {
        var all: [String] = [FilesText.moduleLine, FilesText.nothingFound, FilesText.countWrongEntry, FilesText.searchNothing]
        for k in ["video", "audio", "image", "archive", "disk-image", "installer", "document", "app", "library", "vm", "package", "other"] { all.append(FilesText.kindName(k)) }
        all += FilesText.reasonSentences.values
        all += FilesText.confirmSentences.values
        all.append(FilesText.frees(fItem("a") { $0.hardLinks = 2; $0.frees = 0 }))
        all.append(FilesText.frees(fItem("a") { $0.sharesBlocks = "all"; $0.frees = 0 }))
        for t in all {
            let l = t.lowercased()
            for bad in ["clone", "inode", "dataless", "hard link", "cloud-only"] { #expect(!l.contains(bad), "\(bad) in: \(t)") }
            #expect(!t.contains("\u{2014}"), Comment(rawValue: t))
        }
    }

    @Test func showInAnotherModuleOnlyWorksWhenThatScreenIsThere() async {
        let (m, _, _) = await filesScanned([fItem("a") { $0.elsewhere = "virtual-machines" }])
        var shown: [String] = []
        m.onShowModule = { shown.append($0) }
        m.showModule("virtual-machines")
        #expect(shown.isEmpty, "no screen to show")
        m.canShowModule = { $0 == "virtual-machines" }
        m.showModule("virtual-machines")
        #expect(shown == ["virtual-machines"])
        #expect(m.state == .list && m.selected.isEmpty)
    }
}

// MARK: The one confirmation

@MainActor
struct FilesConfirmationTests {
    private func ticked(_ ids: [String], _ extra: [ItemBody] = [], clock: Clock = Clock(), developer: Bool = false)
        async -> (FilesModel, ScriptedEngine, Clock) {
        let base = ids.map { fItem($0) }
        let (m, e, c) = await filesScanned(base + extra, clock: clock, developer: developer)
        for id in ids { m.toggle(m.items.first { $0.id == id }!) }
        return (m, e, c)
    }

    private var planRequests: (ScriptedEngine) -> [(items: [String], confirmed: [String: Bool], count: Int?)] {
        { e in e.requests.compactMap { if case .planFiles(_, let i, let c, let n) = $0 { (i, c, n) } else { nil } } }
    }
    private func executes(_ e: ScriptedEngine) -> [EngineRequest] { e.requests.filter { if case .execute = $0 { true } else { false } } }

    @Test func theConfirmationIsMadeFromThePlanAndSendsNothingToRun() async throws {
        let (m, e, _) = await ticked(["a", "b"])
        e.script("plan", [filesPlan(["a", "b"], onDisk: 200_000_000, frees: 150_000_000)])
        await m.clean()
        guard case .confirm(let c) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(c.accepted == ["a", "b"] && c.title == "Move 2 items to the Trash?")
        #expect(c.summary.onDisk == 200_000_000 && c.summary.frees == 150_000_000)
        #expect(FilesText.onDiskLine(items: 2, files: 2, onDisk: 200_000_000) == "2 items, 200 MB on disk")
        #expect(FilesText.freesLine(frees: 150_000_000, atLeast: false) == "Frees 150 MB")
        #expect(FilesText.freesLine(frees: 150_000_000, atLeast: true) == "Frees at least 150 MB")
        #expect(FilesText.freesLine(frees: 0, atLeast: true) == "How much space this frees is not known")
        #expect(c.summary.openNote.hasPrefix("Programs of other users") && c.summary.spaceNote.contains("Trash is emptied"))
        let plans = planRequests(e)
        #expect(plans.count == 1 && plans[0].items == ["a", "b"] && plans[0].confirmed.isEmpty && plans[0].count == nil)
        #expect(executes(e).isEmpty)
    }

    @Test func cancelSendsNothingAndKeepsTheTicks() async {
        let (m, e, _) = await ticked(["a"])
        e.script("plan", [filesPlan(["a"])])
        await m.clean()
        let before = e.requests.count
        m.cancelConfirmation()
        #expect(m.state == .list && m.selected == ["a"])
        #expect(e.requests.count == before)
        await m.confirm()
        #expect(executes(e).isEmpty)
    }

    @Test func theButtonDoesNothingUntilItIsArmedAndThenRunsOneTrashRun() async throws {
        let clock = Clock()
        let (m, e, _) = await ticked(["a", "b"], clock: clock)
        e.script("plan", [filesPlan(["a", "b"])])
        e.script("execute", filesRun(["a", "b"]))
        await m.clean()
        #expect(!m.canConfirm)
        await m.confirm()
        #expect(executes(e).isEmpty, "not armed")
        clock.advance(1)
        m.refreshArming()
        #expect(m.canConfirm)
        await m.confirm()
        let runs = executes(e)
        #expect(runs.count == 1)
        guard case .execute(let plan, let dry, let removal, let permanent) = try #require(runs.first) else { return }
        #expect(plan == "p1" && !dry && removal == .trash && permanent == nil)
        guard case .done(let report) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(report.trashed == 2 && !report.dryRun)
        #expect(m.doneNote.contains("Trash is emptied"))
        #expect(m.selected.isEmpty)
    }

    @Test func nothingPermanentIsEverSentFromThisScreen() async throws {
        let clock = Clock()
        let (m, e, _) = await ticked(["a"], clock: clock)
        e.script("plan", [filesPlan(["a"])])
        e.script("execute", filesRun(["a"]))
        await m.clean(); clock.advance(1); m.refreshArming(); await m.confirm()
        for r in e.requests {
            let json = String(decoding: try r.encoded(id: "t"), as: UTF8.self)
            #expect(!json.contains("delete-permanently") && !json.contains("confirmed_permanent") && !json.contains("\"removal\""), Comment(rawValue: json))
            if case .execute(_, _, let removal, let permanent) = r { #expect(removal == .trash && permanent == nil) }
        }
    }

    @Test func aDryRunIsTheDeveloperModeChoiceAndSaysSo() async throws {
        let clock = Clock()
        let (m, e, _) = await ticked(["a"], clock: clock, developer: true)
        #expect(m.showsDryRunSwitch && m.dryRun)
        e.script("plan", [filesPlan(["a"])])
        e.script("execute", filesRun(["a"], dry: true))
        await m.clean()
        guard case .confirm(let c) = m.state else { Issue.record("not confirming"); return }
        #expect(c.dryRun)
        clock.advance(1); m.refreshArming(); await m.confirm()
        guard case .execute(_, let dry, _, _) = try #require(executes(e).first) else { return }
        #expect(dry)
        let off = filesModel(ScriptedEngine())
        #expect(!off.showsDryRunSwitch && !off.dryRun)
        off.dryRun = true
        #expect(!off.dryRun, "without developer mode a clean is real")
    }

    @Test func aPlanThatAcceptsAnItemThatWasNotTickedIsNeverShownOrRun() async {
        let (m, e, _) = await ticked(["a"], [fItem("z")])
        e.script("plan", [filesPlan(["a", "z"])])
        await m.clean()
        guard case .failed = m.state else { Issue.record("shown: \(m.state)"); return }
        #expect(executes(e).isEmpty)
    }

    @Test func aPlanThatIsNotATrashPlanIsNeverShownOrRun() async {
        for (action, removal) in [("delete", ""), ("delete-permanently", ""), ("trash", "delete-permanently")] {
            let (m, e, _) = await ticked(["a"])
            e.script("plan", [filesPlan(["a"], action: action, removal: removal)])
            await m.clean()
            guard case .failed = m.state else { Issue.record("shown for \(action)/\(removal): \(m.state)"); continue }
            #expect(executes(e).isEmpty)
        }
    }

    @Test func everyRefusedItemIsListedWithItsReasonInWords() async {
        let (m, e, _) = await ticked(["a", "b", "c", "d"])
        e.script("plan", [filesPlan(["a"], rejected: [
            RejectedBody(item: "b", reason: "file-open", detail: "Preview has it open"),
            RejectedBody(item: "c", reason: "recently-changed", detail: "changed within the last 7 days"),
            RejectedBody(item: "d", reason: "offered-elsewhere", detail: "offered in cleanup")])])
        await m.clean()
        guard case .confirm(let c) = m.state else { Issue.record("not confirming"); return }
        #expect(c.refused.map(\.id) == ["b", "c", "d"])
        // Before the yes nothing has been done, so the confirmation says "stays" (finding 5).
        #expect(c.refused.map(\.text) == [
            "Preview has it open, so it stays. Close the file there and scan again.",
            "It changed within the last 7 days, so it stays for now.",
            "Junk Files offers this one, so it stays here. Clean it there."])
        #expect(!c.refused.contains { $0.text.contains("was left alone") || $0.text.contains("were") })
        #expect(c.accepted == ["a"])
    }

    @Test func anItemThatAsksFirstNeedsItsSwitchAndTheSwitchMakesANewPlan() async throws {
        let clock = Clock()
        let lib = fItem("lib", risk: "never-auto") { $0.kind = "library" }
        let (m, e, _) = await ticked(["a", "lib"].filter { $0 != "lib" }, [lib], clock: clock)
        m.toggle(m.items.first { $0.id == "lib" }!)
        #expect(m.selected == ["a", "lib"])
        e.scriptEach("plan", [
            [filesPlan(["a"], rejected: [RejectedBody(item: "lib", reason: "needs-confirmation")], plan: "p1")],
            [filesPlan(["a", "lib"], plan: "p2")],
        ])
        e.script("execute", filesRun(["a", "lib"]))
        await m.clean()
        guard case .confirm(let c) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(c.asks.map(\.id) == ["lib"] && c.askOn.isEmpty && c.accepted == ["a"])
        #expect(c.refused.isEmpty, "an item that asks first is a switch, not a refusal")
        #expect(!m.isAskOn("lib"))
        #expect(planRequests(e)[0].confirmed.isEmpty)
        // Off, the item is not in the plan that would run.
        await m.setAsk("lib", on: true)
        guard case .confirm(let c2) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(c2.accepted == ["a", "lib"] && c2.askOn == ["lib"] && m.isAskOn("lib"))
        #expect(planRequests(e).map(\.confirmed) == [[:], ["lib": true]])
        #expect(!m.canConfirm, "a new plan arms again")
        clock.advance(1); m.refreshArming()
        await m.confirm()
        guard case .execute(let plan, _, _, _) = try #require(executes(e).first) else { return }
        #expect(plan == "p2" && executes(e).count == 1)
    }

    @Test func aPlanThatAcceptsAnItemThatAsksFirstWithoutItsSwitchIsRefused() async {
        let lib = fItem("lib", risk: "never-auto") { $0.kind = "library" }
        let (m, e, _) = await ticked([], [lib])
        m.toggle(m.items.first { $0.id == "lib" }!)
        e.script("plan", [filesPlan(["lib"])])
        await m.clean()
        guard case .failed = m.state else { Issue.record("shown: \(m.state)"); return }
        #expect(executes(e).isEmpty)
    }

    @Test func aSwitchLeftOffIsReportedAsLeftByChoice() async throws {
        let clock = Clock()
        let lib = fItem("lib", risk: "never-auto") { $0.kind = "library" }
        let (m, e, _) = await ticked(["a"], [lib], clock: clock)
        m.toggle(m.items.first { $0.id == "lib" }!)
        e.script("plan", [filesPlan(["a"], rejected: [RejectedBody(item: "lib", reason: "needs-confirmation")])])
        e.script("execute", filesRun(["a"]))
        await m.clean(); clock.advance(1); m.refreshArming(); await m.confirm()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.leftByChoice.map(\.itemID) == ["lib"])
        #expect(r.leftAlone.contains { $0.text == "You left this one off, so it was not cleaned." })
    }

    @Test func aPlanOf25ItemsNeedsTheTypedCountAndASecondPlanCarriesIt() async throws {
        let clock = Clock()
        let ids = (0..<25).map { "f\($0)" }
        let (m, e, _) = await ticked(ids, clock: clock)
        e.scriptEach("plan", [[filesPlan(ids, countRequired: true, needed: 25, plan: "p1")], [filesPlan(ids, countRequired: true, needed: 25, plan: "p2")]])
        e.script("execute", filesRun(ids))
        await m.clean()
        clock.advance(1); m.refreshArming()
        #expect(!m.canConfirm, "no count typed")
        m.setTypedCount("24"); #expect(!m.canConfirm && !m.countIsRight)
        m.setTypedCount("two five"); #expect(!m.canConfirm && m.typedCountValue == nil)
        m.setTypedCount("-25"); #expect(!m.canConfirm)
        m.setTypedCount("025x"); #expect(!m.canConfirm)
        await m.confirm()
        #expect(executes(e).isEmpty && planRequests(e).count == 1)
        m.setTypedCount("25")
        #expect(m.canConfirm)
        await m.confirm()
        let plans = planRequests(e)
        #expect(plans.count == 2 && plans[0].count == nil && plans[1].count == 25 && plans[1].items == ids)
        #expect(executes(e).count == 1)
        guard case .execute(let plan, _, let removal, _) = try #require(executes(e).first) else { return }
        #expect(plan == "p2" && removal == .trash)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.trashed == 25)
    }

    @Test func aSecondPlanThatAcceptsOtherItemsThanTheOneShownNeverRuns() async throws {
        let clock = Clock()
        let ids = (0..<25).map { "f\($0)" }
        let (m, e, _) = await ticked(ids, clock: clock)
        e.scriptEach("plan", [[filesPlan(ids, countRequired: true, needed: 25, plan: "p1")],
                              [filesPlan(Array(ids.dropLast()), countRequired: true, needed: 24, plan: "p2")]])
        await m.clean()
        clock.advance(1); m.refreshArming(); m.setTypedCount("25")
        await m.confirm()
        #expect(executes(e).isEmpty)
        #expect(m.state == .list && m.listNotice == FilesText.planChanged)
    }

    @Test func aPlanThatDoesNotNeedACountSendsNoCountAtAll() async throws {
        let clock = Clock()
        let (m, e, _) = await ticked(["a"], clock: clock)
        e.script("plan", [filesPlan(["a"])])
        e.script("execute", filesRun(["a"]))
        await m.clean(); clock.advance(1); m.refreshArming()
        #expect(m.canConfirm)
        await m.confirm()
        #expect(planRequests(e).count == 1 && planRequests(e)[0].count == nil)
    }

    @Test func tooManyItemsAndAStaleScanAreSaidInWords() async {
        let (m, e, _) = await ticked(["a"])
        e.script("plan", [engineError("too-many-items", "plan: too many")])
        await m.clean()
        #expect(m.state == .list && m.listNotice == "That is too many items for one clean. Tick up to 500 at a time.")
        let clock = Clock()
        let (m2, e2, _) = await ticked(["a"], clock: clock)
        clock.advance(enginePlanLimit + 1)
        await m2.clean()
        #expect(m2.state == .needsNewScan && !e2.requests.contains { if case .planFiles = $0 { true } else { false } })
    }

    @Test func aRunThatEndsWithoutAnAnswerIsAnInterruptionNotASuccess() async {
        let clock = Clock()
        let (m, e, _) = await ticked(["a", "b"], clock: clock)
        e.script("plan", [filesPlan(["a", "b"])])
        e.script("execute", [filesRun(["a"]).first!])
        await m.clean(); clock.advance(1); m.refreshArming(); await m.confirm()
        guard case .interrupted(let text, _, let outcomes, _) = m.state else { Issue.record("not interrupted: \(m.state)"); return }
        #expect(outcomes.count == 1 && text.contains("not resumed"))
    }
}

// MARK: After the run

@MainActor
struct FilesDoneTests {
    @Test func theDoneScreenSaysWhatWasMovedAndWhatWasLeftAloneWithReasonsInWords() async throws {
        let clock = Clock()
        let (m, e, _) = await filesScanned([fItem("a"), fItem("b"), fItem("c"), fItem("d")], clock: clock)
        for id in ["a", "b", "c", "d"] { m.toggle(m.items.first { $0.id == id }!) }
        e.script("plan", [filesPlan(["a", "b", "c", "d"], rejected: [])])
        e.script("execute", filesRun(["a", "b", "c", "d"], reasons: ["b": "changed", "c": "cloud-only", "d": "file-open"]))
        await m.clean(); clock.advance(1); m.refreshArming(); await m.confirm()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.trashed == 1 && r.skipped == 3 && r.title.hasPrefix("Cleaned"))
        let left = r.leftAlone.map(\.text)
        #expect(left.count == 3)
        #expect(left.contains { $0.hasPrefix("It changed after the scan") })
        #expect(left.contains { $0.hasPrefix("It is stored only in iCloud now") })
        #expect(left.contains { $0.hasPrefix("An app has it open") })
        for t in left { #expect(!filesHasCode(t), Comment(rawValue: t)) }
        #expect(r.heroLabel == "In the Trash")
    }

    @Test func everyReasonOfTheFilesModuleHasASentenceWithNoCode() throws {
        // The Go readers of the reason fixtures do not parse core/executor/files.go and core/plan/files.go yet, so this list is the Swift test's own.
        let codes = ["file-open", "open-unknown", "recently-changed", "offered-elsewhere", "duplicate-path", "locked", "cloud-only", "changed", "no-copy-left", "last-copy", "inside-selected"]
        for code in codes {
            let words = ResultText.words(reason: code)
            #expect(ResultText.sentence(code) != nil, "\(code) has no sentence of its own")
            #expect(!filesHasCode(words) && !(code.contains("-") && words.contains(code)), "\(code): \(words)")
            let outcome = ItemOutcome(itemID: "a", path: "/p", state: "skipped", reason: code, bytes: 0, trashedTo: "")
            #expect(!filesHasCode(outcome.reasonText), "\(code) on the Done screen: \(outcome.reasonText)")
            #expect(!filesHasCode(OverviewText.rejectionText(reason: code, detail: "")), "\(code) in a refusal")
        }
        #expect(Set(FilesText.reasonCodes).isSuperset(of: ["file-open", "open-unknown", "recently-changed", "offered-elsewhere", "duplicate-path", "locked", "cloud-only"]))
        // Whatever reasons the engine's own files name are covered too, when the sources can be read.
        if let root = filesRepoRoot() {
            let re = try NSRegularExpression(pattern: #"\bReason\w*\s+(?:Reason\s+)?=\s+"([a-z][a-z0-9-]*)""#)
            for f in ["core/executor/files.go", "core/plan/files.go"] {
                guard let text = try? String(contentsOf: root.appendingPathComponent(f), encoding: .utf8) else { continue }
                for m in re.matches(in: text, range: NSRange(text.startIndex..., in: text)) {
                    guard let r = Range(m.range(at: 1), in: text) else { continue }
                    let code = String(text[r])
                    #expect(ResultText.sentence(code) != nil, "\(f): \(code) has no sentence")
                }
            }
        }
    }

    @Test func aFileOpenReasonNamesTheAppFromTheEnginesRemark() {
        #expect(ResultText.text(reason: "file-open", detail: "Preview has it open") == "Preview has it open, so it was left alone. Close the file there and scan again.")
        #expect(ResultText.text(reason: "file-open", detail: "") == "An app has it open, so it was left alone. Close it there and scan again.")
        #expect(ResultText.text(reason: "recently-changed", detail: "changed within the last 7 days") == "It changed within the last 7 days, so it was left alone for now.")
    }
}

// MARK: In the window's model

@MainActor
struct FilesWindowTests {
    private func start(_ modules: [HelloModule]) async -> (AppModel, ScriptedEngine) {
        let e = ScriptedEngine()
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t", modules: modules, capabilities: []))
        let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()))
        await app.start()
        return (app, e)
    }

    @Test func theModuleShowsOnlyWhenHelloListsItAndNeverAsAGenericModule() async {
        let (with, _) = await start([HelloModule(id: "cleanup", title: "Cleanup"), HelloModule(id: "files", title: "Files")])
        #expect(with.files != nil && with.hasFiles)
        #expect(!with.modules.contains { $0.id == "files" })
        let space = ModuleNames.layout(available: with.sidebarOrder).first { $0.title == "Space" }
        #expect(space?.ids == ["cleanup", "files"])
        #expect(with.screenName("files") == "Large Files")
        let (without, _) = await start([HelloModule(id: "cleanup", title: "Cleanup")])
        #expect(without.files == nil && !without.sidebarOrder.contains("files"))
    }

    @Test func theSidebarIsBlockedWhileALargeFilesScanRuns() async {
        let (app, e) = await start([HelloModule(id: "cleanup", title: "Cleanup"), HelloModule(id: "files", title: "Files")])
        e.script("scan", [.hold])
        let f = app.files!
        f.chooseFolder("/Users/t/Movies")
        let t = Task { await f.scan() }
        await waitUntil("scanning") { if case .scanning = f.state { true } else { false } }
        #expect(app.anyBusy && !app.canSwitchScreen && app.switchBlockedReason == "A scan is running. Stop it or wait until it ends to switch screens.")
        e.finishHeld()
        await finish(t)
    }

    @Test func showInAnotherModuleChoosesItsScreen() async {
        let (app, _) = await start([HelloModule(id: "cleanup", title: "Cleanup"), HelloModule(id: "virtual-machines", title: "VMs"),
                                    HelloModule(id: "files", title: "Files")])
        app.chooseScreen("files")
        let f = app.files!
        #expect(app.filesSelected && f.canShowModule("virtual-machines") && !f.canShowModule("nothing") && !f.canShowModule("files"))
        f.showModule("virtual-machines")
        #expect(app.selectedModuleID == "virtual-machines")
    }

    @Test func theKindsOfFileAndTheModuleHaveSymbolsInTheTable() {
        #expect(ModuleNames.names["files"] == "Large Files")
        #expect(FilesText.kindName("disk-image") == "Disk image" && FilesText.kindName("nonsense") == "File")
    }
}

// MARK: The review of the window (findings 1 to 14)

@MainActor
struct FilesReviewFixTests {
    private let engineNote = "These go to the Trash. The space comes back when the Trash is emptied."

    private func event(_ s: Step) -> EngineEvent {
        if case .event(let e) = s { return e }
        preconditionFailure("not an event")
    }

    private func planRequests(_ e: ScriptedEngine) -> [(items: [String], confirmed: [String: Bool], count: Int?)] {
        e.requests.compactMap { if case .planFiles(_, let i, let c, let n) = $0 { (i, c, n) } else { nil } }
    }
    private func executes(_ e: ScriptedEngine) -> [EngineRequest] { e.requests.filter { if case .execute = $0 { true } else { false } } }

    /// A model that scanned `items` and has `tick` ticked.
    private func ticked(_ items: [ItemBody], tick: [String], clock: Clock = Clock()) async -> (FilesModel, ScriptedEngine, Clock) {
        let (m, e, c) = await filesScanned(items, clock: clock)
        for id in tick { m.toggle(m.items.first { $0.id == id }!) }
        return (m, e, c)
    }

    private func armed(_ m: FilesModel, _ clock: Clock) { clock.advance(1); m.refreshArming() }

    // Finding 1 (the blocker)

    @Test func theConfirmationNamesEveryAcceptedItemEvenWhenTheFilterShowsOnlySomeOfThem() async throws {
        let big = ["a", "b"], small = ["c", "d", "e"]
        let items = big.map { fItem($0, mb: 2_000) } + small.map { fItem($0, mb: 100) }
        let (m, e, _) = await ticked(items, tick: big + small)
        #expect(m.selected.count == 5)
        m.filter = .large
        #expect(m.rows.map(\.id).sorted() == big)
        e.script("plan", [filesPlan(big + small, onDisk: 4_300_000_000, frees: 4_300_000_000)])
        await m.clean()
        guard case .confirm(let c) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(c.accepted.count == 5 && c.title == "Move 5 items to the Trash?")
        // All five are named, in the order of the plan, though the list behind shows two.
        #expect(m.confirmedItems.map(\.id) == c.accepted)
        #expect(Set(m.confirmedItems.map(\.id)) == Set(big + small))
        #expect(m.confirmedHiddenCount == 3)
        #expect(FilesText.hiddenLine(items: 5, hidden: 3) == "5 items, including 3 not shown in the list behind")
        #expect(FilesText.hiddenLine(items: 1, hidden: 1) == "1 item, including 1 not shown in the list behind")
        #expect(FilesText.hiddenLine(items: 5, hidden: 0) == nil)
    }

    @Test func noLineAboutHiddenItemsWhenTheListShowsAllOfThem() async throws {
        let (m, e, _) = await ticked([fItem("a"), fItem("b")], tick: ["a", "b"])
        e.script("plan", [filesPlan(["a", "b"])])
        await m.clean()
        #expect(m.confirmedItems.count == 2 && m.confirmedHiddenCount == 0)
    }

    @Test func aSearchThatHidesTickedItemsIsCountedLikeAFilter() async throws {
        let (m, e, _) = await ticked([fItem("a"), fItem("b"), fItem("c")], tick: ["a", "b", "c"])
        m.query = "c.mov"
        #expect(m.rows.map(\.id) == ["c"])
        e.script("plan", [filesPlan(["a", "b", "c"])])
        await m.clean()
        #expect(m.confirmedItems.count == 3 && m.confirmedHiddenCount == 2)
    }

    @Test func theConfirmationNeverNamesAnItemThePlanDidNotAccept() async throws {
        let (m, e, _) = await ticked([fItem("a"), fItem("b"), fItem("c")], tick: ["a", "b", "c"])
        e.script("plan", [filesPlan(["a", "c"], rejected: [RejectedBody(item: "b", reason: "file-open", detail: "Preview has it open")])])
        await m.clean()
        #expect(m.confirmedItems.map(\.id) == ["a", "c"])
    }

    @Test func aPathIsShownFromTheHomeAndOnlyForTheHomeItself() {
        #expect(FilesText.homePath("/Users/t/Movies/a.mov", home: "/Users/t") == "~/Movies/a.mov")
        #expect(FilesText.homePath("/Users/t", home: "/Users/t") == "~")
        // Finding 13: a folder next to the home folder is not inside it.
        #expect(FilesText.homePath("/Users/t2/Movies", home: "/Users/t") == "/Users/t2/Movies")
        #expect(FilesText.homePath("/Users/tx", home: "/Users/t") == "/Users/tx")
        let long = "/Users/t/" + String(repeating: "deep/", count: 40) + "file.mov"
        let shown = FilesText.homePath(long, home: "/Users/t", limit: 60)
        #expect(shown.count == 60 && shown.hasPrefix("~/") && shown.hasSuffix("file.mov") && shown.contains("\u{2026}"))
        #expect(!FilesText.homePath("/Users/t/a\u{202E}b.mov", home: "/Users/t").contains("\u{202E}"))
    }

    // Finding 2

    private func countSetup(clock: Clock = Clock()) async -> (FilesModel, ScriptedEngine, [String]) {
        let ids = (0..<25).map { "f\($0)" }
        let (m, e, _) = await ticked(ids.map { fItem($0) }, tick: ids, clock: clock)
        e.scriptEach("plan", [[filesPlan(ids, countRequired: true, needed: 25, plan: "p1")],
                              [filesPlan(ids, countRequired: true, needed: 25, plan: "p2")]])
        e.script("execute", filesRun(ids))
        await m.clean()
        armed(m, clock)
        return (m, e, ids)
    }

    @Test func theCountArmsOnlyWhenTheTextIsExactlyTheDigitsOfTheCount() async throws {
        let clock = Clock()
        let (m, e, _) = await countSetup(clock: clock)
        let wrong = ["025", "0025", "2 5", "25x", "x25", "+25", "25.0", "2,5", "\u{0662}\u{0665}", "\u{06F2}\u{06F5}", "\u{FF12}\u{FF15}", "24", "250", ""]
        for t in wrong {
            m.setTypedCount(t)
            #expect(!m.countIsRight && !m.canConfirm, "armed by \(t.debugDescription)")
            await m.confirm()
        }
        #expect(executes(e).isEmpty && planRequests(e).count == 1, "a wrong count sent something")
        for t in ["25", " 25", "25 ", " 25 "] {
            m.setTypedCount(t)
            #expect(m.countIsRight && m.canConfirm, "not armed by \(t.debugDescription)")
        }
    }

    @Test func aWrongEntryGetsTheHintAboutDigitsAndAnEmptyOrShortOneDoesNot() async throws {
        let (m, _, _) = await countSetup()
        for t in ["", "2", " "] { m.setTypedCount(t); #expect(!m.countEntryIsWrong, "hint at \(t.debugDescription)") }
        for t in ["25"] { m.setTypedCount(t); #expect(!m.countEntryIsWrong) }
        for t in ["030", "x", "26", "2 5", "\u{06F2}\u{06F5}", "250"] { m.setTypedCount(t); #expect(m.countEntryIsWrong, "no hint at \(t.debugDescription)") }
        #expect(FilesText.countWrongEntry.contains("digits 0 to 9"))
    }

    // Finding 3

    @Test func aTypedCountIsClearedWhenANewPlanAcceptsOtherItemsEvenWithTheSameCount() async throws {
        let clock = Clock()
        let ids = (0..<25).map { "f\($0)" }
        let lib = fItem("lib", risk: "never-auto") { $0.kind = "library" }
        let (m, e, _) = await ticked(ids.map { fItem($0) } + [lib], tick: ids + ["lib"], clock: clock)
        e.scriptEach("plan", [
            [filesPlan(ids, rejected: [RejectedBody(item: "lib", reason: "needs-confirmation")], countRequired: true, needed: 25, plan: "p1")],
            // With the switch on, "lib" is in and "f24" is out: the count is still 25, the items are not the same.
            [filesPlan(Array(ids.dropLast()) + ["lib"], rejected: [RejectedBody(item: "f24", reason: "file-open", detail: "Preview has it open")],
                       countRequired: true, needed: 25, plan: "p2")],
        ])
        await m.clean(); armed(m, clock)
        m.setTypedCount("25")
        #expect(m.countIsRight)
        await m.setAsk("lib", on: true)
        guard case .confirm(let c) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(c.summary.countNeeded == 25 && c.accepted.contains("lib") && !c.accepted.contains("f24"))
        #expect(m.typedCount == "" && !m.countIsRight, "the old 25 still armed a different set")
    }

    @Test func aTypedCountStaysWhenTheNewPlanAcceptsExactlyTheSameItems() async throws {
        let clock = Clock()
        let ids = (0..<25).map { "f\($0)" }
        let lib = fItem("lib", risk: "never-auto") { $0.kind = "library" }
        let (m, e, _) = await ticked(ids.map { fItem($0) } + [lib], tick: ids + ["lib"], clock: clock)
        e.scriptEach("plan", [
            [filesPlan(ids, rejected: [RejectedBody(item: "lib", reason: "needs-confirmation")], countRequired: true, needed: 25, plan: "p1")],
            [filesPlan(ids, rejected: [RejectedBody(item: "lib", reason: "file-open", detail: "Preview has it open")],
                       countRequired: true, needed: 25, plan: "p2")],
        ])
        await m.clean(); armed(m, clock)
        m.setTypedCount("25")
        await m.setAsk("lib", on: true)
        #expect(m.typedCount == "25")
    }

    // Finding 4

    @Test func aPlanThatMovesItemsAndSaysNothingAboutWhatItFreesIsNeverShownOrRun() async throws {
        let clock = Clock()
        let (m, e, _) = await ticked([fItem("a")], tick: ["a"], clock: clock)
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1", accepted: [AcceptedBody(item: "a", action: "trash")])))])
        e.script("execute", filesRun(["a"]))
        await m.clean()
        guard case .failed(let message, _) = m.state else { Issue.record("shown: \(m.state)"); return }
        #expect(message == "Preen's helper did not say what the plan frees. Nothing was moved.")
        armed(m, clock); await m.confirm()
        #expect(executes(e).isEmpty)
    }

    @Test func aPlanThatAcceptsNothingNeedsNoFilesPart() async throws {
        let (m, e, _) = await ticked([fItem("a")], tick: ["a"])
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
            rejected: [RejectedBody(item: "a", reason: "file-open", detail: "Preview has it open")])))])
        await m.clean()
        guard case .confirm(let c) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(!c.canRunAtAll && !m.canConfirm && c.refused.map(\.id) == ["a"])
    }

    // Finding 5

    @Test func everyReasonOfAPlanIsInThePresentTenseInTheConfirmation() {
        for code in ["file-open", "open-unknown", "recently-changed", "offered-elsewhere", "duplicate-path", "locked",
                     "unknown-item", "partial", "protected", "ignored", "policy", "not-in-scope"] {
            let t = FilesText.confirmReason(code, detail: "")
            #expect(t.contains("stays") || t.contains("moves once"), "\(code): \(t)")
            #expect(!t.contains("was left") && !t.contains("were left") && !filesHasCode(t) && !t.contains("\u{2014}"), "\(code): \(t)")
        }
        // The Done screen keeps its past tense: there the item really was left alone.
        #expect(ResultText.text(reason: "file-open", detail: "") == "An app has it open, so it was left alone. Close it there and scan again.")
    }

    // Finding 6

    @Test func theConfirmationCarriesTheEnginesNotesAndInventsNone() async throws {
        let (m, e, _) = await ticked([fItem("a")], tick: ["a"])
        e.script("plan", [filesPlan(["a"])])
        await m.clean()
        guard case .confirm(let c) = m.state else { Issue.record("not confirming"); return }
        #expect(c.summary.spaceNote == engineNote && c.summary.openNote.hasPrefix("Programs of other users"))
        let (m2, e2, _) = await ticked([fItem("a")], tick: ["a"])
        e2.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1", accepted: [AcceptedBody(item: "a", action: "trash")],
            files: FilesPlanBody(items: 1, files: 1, onDisk: 1, frees: 1))))])
        await m2.clean()
        guard case .confirm(let c2) = m2.state else { Issue.record("not confirming"); return }
        #expect(c2.summary.spaceNote.isEmpty && c2.summary.openNote.isEmpty)
    }

    // Finding 8

    @Test func theChosenFolderAndTheHomeAreTakenOutOfTheEnginesLineBeforeItsWordsAreRead() {
        let home = "/Users/t"
        // A folder with "link" in its path is not "reached through a link".
        let pkg = "scanner: files option: search folder refused: /Users/t/Movies/linked/Cut.fcpbundle is inside a package, an app library or a virtual machine (linked)"
        let said = FilesText.folderRefusal(pkg, folder: "/Users/t/Movies/linked/Cut.fcpbundle", home: home)
        #expect(said == "Preen does not look inside packages, app libraries or virtual machines. Choose another folder.")
        #expect(!said.contains("link"))
        // A real link still says so, even when the path holds other cue words.
        let link = FilesText.folderRefusal("scanner: files option: search folder refused: /Users/t/My hidden folder/x is a link",
                                           folder: "/Users/t/My hidden folder/x", home: home)
        #expect(link == "That folder is reached through a link, which Preen never follows. Choose the real folder.")
        // A user named "linked" and a folder that does not exist.
        let gone = FilesText.folderRefusal("scanner: files option: search folder refused: /Users/linked/Nowhere does not exist",
                                           folder: "/Users/linked/Nowhere", home: "/Users/linked")
        #expect(gone == "That folder is not there any more. Choose another folder.")
        let notFolder = FilesText.folderRefusal("search folder refused: /Users/t/a.txt is not a folder", folder: "/Users/t/a.txt", home: home)
        #expect(notFolder == "That is not a folder. Choose a folder.")
        let protected = FilesText.folderRefusal("search folder refused: /Users/t/x is refused: protected (Keychains)", folder: "/Users/t/x", home: home)
        #expect(protected.contains("protected") && !filesHasCode(protected))
    }

    @Test func aFolderMacOSWillNotLetPreenReadOffersAllowAccessAndNothingElseDoes() async {
        let folder = "/Users/t/Desktop"
        let denied = "scanner: files option: search folder refused: \(folder) cannot be read: lstat \(folder): operation not permitted"
        #expect(FilesText.folderNeedsAccess(denied, folder: folder, home: "/Users/t"))
        #expect(FilesText.folderRefusal(denied, folder: folder, home: "/Users/t").contains("Allow Access"))
        let other = "scanner: files option: search folder refused: \(folder) cannot be read: input/output error"
        #expect(!FilesText.folderNeedsAccess(other, folder: folder, home: "/Users/t"))
        #expect(!FilesText.folderNeedsAccess("search folder refused: /Users/t/Allowed access denied is a link", folder: "/Users/t/Allowed access denied", home: "/Users/t"))
        let e = ScriptedEngine()
        e.script("scan", [engineError("bad-request", denied)])
        let m = filesModel(e)
        m.chooseFolder(folder)
        await m.scan()
        #expect(m.state == .start && m.startNeedsAccess && (m.startMessage ?? "").contains("Allow Access"))
        m.chooseFolder("/Users/t/Movies")
        #expect(!m.startNeedsAccess && m.startMessage == nil)
        let e2 = ScriptedEngine()
        e2.script("scan", [engineError("bad-request", "scanner: files option: search folder refused: /etc is not inside the home folder /Users/t")])
        let m2 = filesModel(e2)
        m2.chooseFolder("/etc"); await m2.scan()
        #expect(!m2.startNeedsAccess)
    }

    // Finding 11 and the stale plan of point 11

    @Test func aLateAnswerOfAnOlderPlanRequestDoesNotClearTheFlagOfANewerOne() async throws {
        let clock = Clock()
        let lib = fItem("lib", risk: "never-auto") { $0.kind = "library" }
        let (m, e, _) = await ticked([fItem("a"), lib], tick: ["a", "lib"], clock: clock)
        let ask = [RejectedBody(item: "lib", reason: "needs-confirmation")]
        e.scriptEach("plan", [
            [filesPlan(["a"], rejected: ask, plan: "p1")],   // the first clean
            [.hold],                                         // switch on, request 1: answers late
            [filesPlan(["a"], rejected: ask, plan: "p3")],   // the second clean
            [.hold],                                         // switch on, request 2: the newer one
        ])
        await m.clean()
        let first = Task { await m.setAsk("lib", on: true) }
        await waitUntil("the first request") { m.planning }
        m.cancelConfirmation()
        await m.clean()
        guard case .confirm = m.state else { Issue.record("not confirming: \(m.state)"); return }
        let second = Task { await m.setAsk("lib", on: true) }
        await waitUntil("the second request") { m.planning }
        // The first request answers now, after it was dropped.
        e.releaseHeld(at: 0, events: [event(filesPlan(["a", "lib"], plan: "late"))])
        await finish(first)
        #expect(m.planning, "the late answer cleared the flag of the newer request")
        armed(m, clock)
        #expect(!m.canConfirm)
        guard case .confirm(let c) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(c.accepted == ["a"] && c.askOn.isEmpty && c.plan == "p3", "a late plan was shown")
        e.releaseHeld(at: 1, events: [event(filesPlan(["a", "lib"], plan: "p4"))])
        await finish(second)
        #expect(!m.planning)
        guard case .confirm(let c2) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(c2.accepted == ["a", "lib"] && c2.plan == "p4" && c2.askOn == ["lib"])
        #expect(executes(e).isEmpty)
    }

    @Test func aSwitchFromAnEarlierConfirmationDoesNotSurviveTheNextOne() async throws {
        let clock = Clock()
        let lib = fItem("lib", risk: "never-auto") { $0.kind = "library" }
        let (m, e, _) = await ticked([fItem("a"), lib], tick: ["a", "lib"], clock: clock)
        let ask = [RejectedBody(item: "lib", reason: "needs-confirmation")]
        e.scriptEach("plan", [[filesPlan(["a"], rejected: ask, plan: "p1")], [filesPlan(["a", "lib"], plan: "p2")],
                              [filesPlan(["a"], rejected: ask, plan: "p3")]])
        await m.clean()
        await m.setAsk("lib", on: true)
        #expect(m.isAskOn("lib"))
        m.cancelConfirmation()
        await m.clean()
        #expect(!m.isAskOn("lib"))
        guard case .confirm(let c) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(c.askOn.isEmpty && c.accepted == ["a"])
        #expect(planRequests(e).map(\.confirmed) == [[:], ["lib": true], [:]])
    }

    @Test func aSecondPlanWithTheSameCountButOtherItemsNeverRuns() async throws {
        let clock = Clock()
        let ids = (0..<26).map { "f\($0)" }
        let (m, e, _) = await ticked(ids.map { fItem($0) }, tick: ids, clock: clock)
        let first = Array(ids.prefix(25)), second = Array(ids.suffix(25))
        e.scriptEach("plan", [
            [filesPlan(first, rejected: [RejectedBody(item: "f25", reason: "file-open", detail: "Preview has it open")], countRequired: true, needed: 25, plan: "p1")],
            [filesPlan(second, rejected: [RejectedBody(item: "f0", reason: "file-open", detail: "Preview has it open")], countRequired: true, needed: 25, plan: "p2")],
        ])
        e.script("execute", filesRun(ids))
        await m.clean(); armed(m, clock)
        m.setTypedCount("25")
        await m.confirm()
        #expect(executes(e).isEmpty, "the plan that ran was not the plan shown")
        #expect(m.state == .list && m.listNotice == FilesText.planChanged && m.typedCount == "")
    }

    @Test func aDeveloperModeChangeClosesTheConfirmationAndSendsNothing() async throws {
        let prefs = Preferences(store: MemoryPreferenceStore())
        let e = ScriptedEngine()
        e.script("scan", filesScan([fItem("a")]))
        let clock = Clock()
        let m = FilesModel(client: e, now: { clock.date }, preferences: prefs, home: "/Users/t")
        m.chooseFolder("/Users/t/Movies"); await m.scan()
        m.toggle(m.items[0])
        e.script("plan", [filesPlan(["a"])])
        e.script("execute", filesRun(["a"]))
        await m.clean(); armed(m, clock)
        #expect(m.canConfirm)
        prefs.developerMode = true
        #expect(m.state == .list && !m.canConfirm && m.selected == ["a"])
        await m.confirm()
        #expect(executes(e).isEmpty)
    }

    // Finding 12

    @Test func theFolderCanOnlyBeChosenOnTheStartScreen() async {
        let (m, _, _) = await filesScanned([fItem("a")])
        #expect(m.state == .list && m.folder == "/Users/t/Movies")
        m.chooseFolder("/Users/t/Documents")
        #expect(m.folder == "/Users/t/Movies")
        m.startOver()
        m.chooseFolder("/Users/t/Documents")
        #expect(m.folder == "/Users/t/Documents")
    }

    // Select All and Find stay away from Files

    @Test func selectAllAndSelectNoneNeverReachTheLargeFilesList() async {
        let e = ScriptedEngine()
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
            modules: [HelloModule(id: "cleanup", title: "Cleanup"), HelloModule(id: "files", title: "Files")], capabilities: []))
        e.script("scan", filesScan([fItem("a"), fItem("b")]))
        let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()))
        await app.start()
        app.chooseScreen("files")
        let f = app.files!
        f.chooseFolder("/Users/t/Movies"); await f.scan()
        #expect(f.state == .list && app.filesSelected)
        #expect(!app.canSelectAll)
        app.selectAll()
        #expect(f.selected.isEmpty)
        f.toggle(f.items[0])
        app.selectNone()
        #expect(f.selected.count == 1, "Select None changed the ticks of Large Files")
    }

    // Finding 14

    @Test func theSearchMatchesNameAndPathIgnoringCaseAndAccentsAndTheChipsCountWhatItShows() async throws {
        let a = fItem("alpha") { $0.kind = "video" }
        var b = fItem("beta"); b.path = "/Users/t/Documents/Caf\u{E9} menu.mov"; b.title = "Caf\u{E9} menu.mov"
        let (m, _, _) = await filesScanned([a, b, fItem("gamma")])
        #expect(m.rows.count == 3)
        m.query = "ALP"
        #expect(m.rows.map(\.id) == ["alpha"] && m.count(for: .all) == 1)
        m.query = "cafe"
        #expect(m.rows.map(\.id) == ["beta"])
        m.query = "documents"
        #expect(m.rows.map(\.id) == ["beta"], "the path is searched too")
        m.query = "  gamma  "
        #expect(m.rows.map(\.id) == ["gamma"])
        m.query = "nothing like it"
        #expect(m.rows.isEmpty)
        m.query = ""
        #expect(m.rows.count == 3)
        m.query = "alpha"; m.startOver()
        #expect(m.query == "", "a new scan starts with no search")
    }

    @Test func theTenMegabyteAndFiveGigabyteChoicesAreSentAsTheyAreCalled() async throws {
        #expect(FilesText.SizeFloor.allCases.map(\.title) == ["10 MB", "50 MB", "100 MB", "500 MB", "1 GB", "5 GB"])
        #expect(FilesText.SizeFloor.allCases.map(\.rawValue) == [10_000_000, 50_000_000, 100_000_000, 500_000_000, 1_000_000_000, 5_000_000_000])
        for (choice, bytes) in [(FilesText.SizeFloor.mb10, Int64(10_000_000)), (.gb5, 5_000_000_000)] {
            let e = ScriptedEngine()
            e.script("scan", filesScan([fItem("a")]))
            let m = filesModel(e)
            m.chooseFolder("/Users/t/Pictures"); m.setSizeFloor(choice)
            await m.scan()
            guard case .scanFiles(_, let min, _, _, _) = try #require(e.requests.first) else { Issue.record("not a files scan"); return }
            #expect(min == bytes)
        }
    }

    @Test func theCardSaysHowManyRowsShowAndTheDoneNoteIsInThePastNotThePlanTense() async throws {
        #expect(FilesText.scrollLine(shown: 6, total: 9) == "Showing 6 of 9. Scroll for the rest.")
        #expect(FilesText.searchCaption("mov") == "Files with \u{201C}mov\u{201D} in the name or the path.")
        let clock = Clock()
        let (m, e, _) = await ticked([fItem("a")], tick: ["a"], clock: clock)
        e.script("plan", [filesPlan(["a"])])
        e.script("execute", filesRun(["a"]))
        await m.clean(); armed(m, clock); await m.confirm()
        #expect(m.doneNote == FilesText.doneSpaceNote && !m.doneNote.hasPrefix("These go"))
    }
}
