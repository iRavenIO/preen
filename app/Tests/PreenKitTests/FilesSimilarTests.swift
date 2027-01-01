import CoreGraphics
import Foundation
import ImageIO
import UniformTypeIdentifiers
import Testing
@testable import PreenKit

// Similar photos: the states of the page, the choice, the plan that is sent and the words. The engine is a
// script, the print reads one pixel and every picture is drawn here.

/// Numbers from the colour of the middle pixel: the same colour is at no distance, two colours are far apart.
private struct ColourPrint: PicturePrinting {
    var wait: DispatchSemaphore?
    func vector(of image: CGImage) throws -> [Float] {
        wait?.wait()
        var p = [UInt8](repeating: 0, count: 4)
        let c = CGContext(data: &p, width: 1, height: 1, bitsPerComponent: 8, bytesPerRow: 4,
                          space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)!
        c.draw(image, in: CGRect(x: 0, y: 0, width: 1, height: 1))
        return [Float(p[0]) / 100, Float(p[1]) / 100, Float(p[2]) / 100]
    }
}

/// A folder of made pictures, removed when the test ends.
private final class Made {
    let dir: String
    private var count = 0
    init() {
        let url = FileManager.default.temporaryDirectory.appendingPathComponent("preen-similar-\(UUID().uuidString)")
        try! FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
        dir = String(cString: realpath(url.path, nil)!)
    }
    deinit { try? FileManager.default.removeItem(atPath: dir) }

    func item(_ id: String, _ red: CGFloat, _ green: CGFloat, width: Int = 80, live: Bool = false,
              locked: String = "") -> ItemBody {
        let c = CGContext(data: nil, width: width, height: width * 3 / 4, bitsPerComponent: 8, bytesPerRow: 0,
                          space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)!
        c.setFillColor(CGColor(red: red, green: green, blue: 0, alpha: 1))
        c.fill(CGRect(x: 0, y: 0, width: width, height: width))
        let path = "\(dir)/\(id).png"
        let to = CGImageDestinationCreateWithURL(URL(fileURLWithPath: path) as CFURL, UTType.png.identifier as CFString, 1, nil)!
        CGImageDestinationAddImage(to, c.makeImage()!, nil)
        CGImageDestinationFinalize(to)
        var s = stat()
        lstat(path, &s)
        var f = FilesFields()
        f.kind = "image"; f.live = live; f.locked = locked; f.frees = s.st_size; f.modified = "2026-01-01T00:00:00Z"
        f.fileID = PictureFileID(device: UInt64(UInt32(bitPattern: s.st_dev)), inode: s.st_ino, size: s.st_size,
                                 ctimeNs: Int64(s.st_ctimespec.tv_sec) * 1_000_000_000 + Int64(s.st_ctimespec.tv_nsec))
        return ItemBody(id: id, path: path, rule: "files.similar-photos", module: "files", group: "similar-photos",
                        title: "\(id).png", risk: "never-auto", remove: "trash", preselected: false,
                        sizeOnDisk: s.st_size, nominalSize: s.st_size, lastUsed: f.modified, files: f)
    }

    /// Three red ones (a the largest), two green ones, one of its own colour.
    func mix() -> [ItemBody] {
        [item("a", 1, 0, width: 400), item("b", 1, 0, width: 200, live: true), item("c", 1, 0, width: 100),
         item("d", 0, 1, width: 300), item("e", 0, 1, width: 120), item("f", 1, 1)]
    }
}

private func scanSteps(_ items: [ItemBody]) -> [Step] {
    items.map { Step.event(.item(ItemEvent(requestID: "x", item: $0))) } + [
        .event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", state: "finished", notes: [],
                                       groups: [], free: FreeBody(raw: 1000, withPurgeable: 2000))))
    ]
}

private func planStep(_ accepted: [String], count: Int? = nil) -> Step {
    .event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
        accepted: accepted.map { AcceptedBody(item: $0, action: "trash") }, rejected: [],
        files: FilesPlanBody(items: accepted.count, files: accepted.count, onDisk: 10, frees: 10,
                             countRequired: count != nil, countNeeded: count ?? 0))))
}

/// A model on the list of a first scan.
@MainActor
private func listed(_ items: [ItemBody], clock: Clock = Clock(), printing: ColourPrint = ColourPrint())
    async -> (FilesModel, ScriptedEngine) {
    let e = ScriptedEngine()
    e.script("scan", scanSteps(items))
    let m = FilesModel(client: e, now: { clock.date }, preferences: Preferences(store: MemoryPreferenceStore()), home: "/Users/t")
    m.comparer.printing = printing
    m.comparer.stragglers = PictureStragglers()
    m.chooseFolder("/Users/t/Pictures")
    await m.scan()
    return (m, e)
}

@MainActor
private func compared(_ items: [ItemBody], clock: Clock = Clock()) async -> (FilesModel, ScriptedEngine) {
    let (m, e) = await listed(items, clock: clock)
    await m.scanSimilar()
    return (m, e)
}

private func planned(_ e: ScriptedEngine) -> [(groups: [SimilarGroup], confirmed: [String: Bool], count: Int?)] {
    e.requests.compactMap {
        if case .planSimilar(_, let g, let c, let n) = $0 { return (g, c, n) }
        return nil
    }
}

@Suite(.serialized) @MainActor
struct FilesSimilarTests {
    @Test func theRunGoesFromListingThroughComparingToGroups() async {
        let made = Made()
        let wait = DispatchSemaphore(value: 0)
        let (m, e) = await listed(made.mix(), printing: ColourPrint(wait: wait))
        #expect(m.similarStage == .notStarted)
        e.script("scan", [.hold])
        let run = Task { await m.scanSimilar() }
        await waitUntil("the listing") { m.similarStage == .listing }
        // The stage is set before the request goes out.
        await waitUntil("the request") {
            e.requests.contains(.scanImages(folder: "/Users/t/Pictures", minSize: 50_000_000, recentDays: 7))
        }
        for s in scanSteps(made.mix()) { if case .event(let ev) = s { e.push(ev) } }
        e.releaseHeld(at: 0)
        await waitUntil("comparing") { m.similarStage == .comparing(done: 0, total: 6) }
        #expect(m.state == .list && m.list == .similar)
        for _ in 0..<6 { wait.signal() }
        await run.value
        #expect(m.similarStage == .result)
        #expect(m.similarGroups.map(\.keep).sorted() == ["a", "d"])
        #expect(m.similarTicked.isEmpty && m.selected.isEmpty)
    }

    @Test func noGroupIsAnEmptyResult() async {
        let made = Made()
        let (m, _) = await compared([made.item("a", 1, 0), made.item("b", 0, 1)])
        #expect(m.similarStage == .empty && m.similarGroups.isEmpty)
        let (one, _) = await compared([made.item("c", 1, 0)])
        #expect(one.similarStage == .empty)
    }

    @Test func anEngineWithoutTheCapabilityIsNotAsked() async {
        let made = Made()
        let (m, e) = await listed(made.mix())
        m.offersSimilar = false
        let before = e.requests.count
        await m.scanSimilar()
        #expect(e.requests.count == before && m.similarStage == .notStarted)
    }

    @Test func theAppTellsTheModelWhatTheEngineOffers() async {
        for offers in [true, false] {
            let e = ScriptedEngine()
            e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                modules: [HelloModule(id: "files", title: "Files")], capabilities: offers ? [similarPhotosCapability] : []))
            let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()))
            await app.start()
            #expect(app.files?.offersSimilar == offers)
        }
    }

    @Test func cancelWhileListingGoesBackToTheStart() async {
        let made = Made()
        let (m, e) = await listed(made.mix())
        e.script("scan", [.hold])
        e.onCancel = [scanDone()]
        let run = Task { await m.scanSimilar() }
        await waitUntil("the listing") { m.similarStage == .listing }
        await m.cancel()
        await run.value
        #expect(m.state == .start && m.similarStage == .notStarted && m.similarGroups.isEmpty)
    }

    @Test func cancelWhileComparingKeepsTheListAndNothingElse() async {
        let made = Made()
        let wait = DispatchSemaphore(value: 0)
        let (m, _) = await listed(made.mix(), printing: ColourPrint(wait: wait))
        let run = Task { await m.scanSimilar() }
        await waitUntil("comparing") { if case .comparing = m.similarStage { true } else { false } }
        await m.cancel()
        await run.value
        for _ in 0..<6 { wait.signal() }
        #expect(m.similarStage == .cancelled && m.state == .list && m.similarGroups.isEmpty)
    }

    @Test func aLateResultOfAnOldRunCountsForNothing() async {
        let made = Made()
        let wait = DispatchSemaphore(value: 0)
        let (m, _) = await listed(made.mix(), printing: ColourPrint(wait: wait))
        let run = Task { await m.scanSimilar() }
        await waitUntil("comparing") { if case .comparing = m.similarStage { true } else { false } }
        let old = m.comparing
        m.startOver()
        for _ in 0..<6 { wait.signal() }
        _ = await old?.result
        await run.value
        #expect(m.state == .start && m.similarStage == .notStarted && m.similarGroups.isEmpty && m.comparing == nil)
    }

    @Test func aNewScanOrAStoppedEngineThrowsTheGroupsAway() async {
        let made = Made()
        let (m, _) = await compared(made.mix())
        m.toggleSimilar("b")
        let pictures = m.thumbnails
        m.startOver()
        #expect(m.similarGroups.isEmpty && m.similarTicked.isEmpty && m.thumbnails !== pictures)
        let (n, _) = await compared(made.mix())
        await n.engineDidExit(EngineExit(status: 1, requested: false))
        #expect(n.similarGroups.isEmpty && n.similarStage == .notStarted)
    }

    @Test func theLastUntickedPictureCannotBeTicked() async {
        let made = Made()
        let (m, _) = await compared(made.mix())
        for id in ["a", "b", "c"] { m.toggleSimilar(id) }
        #expect(m.similarTicked == ["a", "b"])
        #expect(!m.canTickSimilar("c") && m.similarReason("c") == FilesText.similarLastOne)
        #expect(m.canTickSimilar("a"), "a ticked one can still be unticked")
    }

    @Test func allButTheSuggestedIsOneGroupAtATime() async {
        let made = Made()
        let (m, _) = await compared(made.mix())
        let red = m.similarGroups.first { $0.keep == "a" }!
        m.toggleSimilar("a")
        m.selectAllButSuggested(red)
        #expect(m.similarTicked == ["b", "c"])
    }

    @Test func aPictureCannotBeTickedInTheOtherLists() async {
        let made = Made()
        let (m, _) = await compared(made.mix())
        let item = m.items[0]
        m.toggle(item)
        #expect(!m.canSelect(item) && m.selected.isEmpty)
    }

    @Test func thePlanNamesEachTickedGroupAndNoOther() async {
        let made = Made()
        let (m, e) = await compared(made.mix())
        m.toggleSimilar("a")
        m.toggleSimilar("c")
        e.script("plan", [planStep(["a", "c"])])
        await m.cleanSimilar()
        let sent = planned(e)
        #expect(sent.count == 1)
        #expect(sent.first?.groups == [SimilarGroup(keep: ["b"], remove: ["a", "c"])])
        #expect(sent.first?.confirmed == ["a": true, "c": true] && sent.first?.count == nil)
        guard case .confirm(let c) = m.state else { Issue.record("no confirmation: \(m.state)"); return }
        #expect(c.asks.isEmpty && c.accepted == ["a", "c"])
    }

    @Test func twoTickedGroupsKeepTheSuggestedOneOfEach() async {
        let made = Made()
        let (m, e) = await compared(made.mix())
        for g in m.similarGroups { m.selectAllButSuggested(g) }
        e.script("plan", [planStep(["b", "c", "e"])])
        await m.cleanSimilar()
        let groups = planned(e).first?.groups ?? []
        #expect(groups.count == 2)
        #expect(Set(groups.map(\.keep)) == [["a"], ["d"]])
        #expect(Set(groups.flatMap(\.remove)) == ["b", "c", "e"])
    }

    @Test func nothingTickedSendsNothing() async {
        let made = Made()
        let (m, e) = await compared(made.mix())
        await m.cleanSimilar()
        #expect(planned(e).isEmpty && m.state == .list)
    }

    @Test func theConfirmationSaysWhatStaysAndWhereTheRestGoes() async {
        let made = Made()
        let (m, e) = await compared(made.mix())
        m.toggleSimilar("b")
        e.script("plan", [planStep(["b"])])
        await m.cleanSimilar()
        guard case .confirm(let c) = m.state, let facts = c.similar else { Issue.record("no confirmation"); return }
        #expect(facts.lines.contains(FilesText.similarKeepsOne))
        #expect(facts.lines.contains(FilesText.similarTrashLine))
        #expect(facts.lines.filter { $0 == FilesText.similarLiveStays }.count == 1)
        #expect(facts.lines.contains { $0.hasPrefix("From ") })
        #expect(c.title == "Move 1 item to the Trash?")
    }

    @Test func aLargeCleanSendsTheTypedCount() async {
        let made = Made()
        let clock = Clock()
        let items = (0..<27).map { made.item("p\($0)", 1, 0, width: 80 + $0) }
        let (m, e) = await compared(items, clock: clock)
        m.selectAllButSuggested(m.similarGroups[0])
        let ids = m.similarPlanGroups[0].remove
        e.script("plan", [planStep(ids, count: 26)])
        await m.cleanSimilar()
        clock.advance(2)
        m.setTypedCount("26")
        #expect(m.canConfirm)
        e.script("execute", [.hold])
        let run = Task { await m.confirm() }
        await waitUntil("the second plan") { planned(e).count == 2 }
        #expect(planned(e).last?.count == 26 && planned(e).last?.groups == planned(e).first?.groups)
        await waitUntil("the run") { e.requests.contains { $0.type == "execute" } }
        e.releaseHeld(at: 0)
        await run.value
    }

    @Test func theCountGoesOnTheWire() throws {
        let group = SimilarGroup(keep: ["a"], remove: ["b"])
        let with = try EngineRequest.planSimilar(session: "s", groups: [group], confirmed: [:], confirmedCount: 30)
            .encoded(id: "r")
        #expect(String(decoding: with, as: UTF8.self).contains("\"confirmed_count\":30"))
    }

    // MARK: Words

    @Test func everySkipReasonAFileCanHaveHasWords() {
        // The reasons of core/executor that can end the move of one file of the person.
        var codes = ["cancelled", "link", "gone", "protected", "changed", "other-device", "policy", "trash-failed",
                     "changed-during-trash", "log-failed", "open-failed", "panic", "ignored", "unverified", "file-open",
                     "open-unknown", "recently-changed", "cloud-only", "offered-elsewhere", "locked", "no-copy-left",
                     "no-kept-picture"]
        codes.sort()
        for code in codes {
            #expect(ResultText.sentence(code) != nil, "\(code) has no sentence")
        }
    }

    @Test func everyPictureFailureHasWords() {
        var seen: Set<String> = []
        for f in PictureFailure.allCases {
            let words = FilesText.pictureFailure(f)
            #expect(!words.isEmpty && seen.insert(words).inserted, "\(f.rawValue)")
            #expect(!FilesText.similarFailureLines([f: 2]).isEmpty, "\(f.rawValue)")
        }
    }

    @Test func pictureOnlyInICloudAreSaidApart() {
        let lines = FilesText.similarFailureLines([.cloudOnly: 2, .unreadable: 1, .changed: 3])
        #expect(lines.count == 2)
        #expect(lines[0] == "4 pictures could not be compared: 3 changed since the scan, 1 could not be read as a picture.")
        #expect(lines[1].hasPrefix("2 pictures are only in iCloud"))
    }

    // MARK: The small pictures

    @Test func thumbnailsStayUnderTheirLimit() async {
        let made = Made()
        let inputs = (0..<8).compactMap { PictureInput(made.item("t\($0)", 1, 0, width: 400)) }
        // One made picture takes about 299 x 224 x 4 bytes, so two fit.
        let limit = 600_000
        let cache = PictureThumbnails(limit: limit)
        for i in inputs { cache.want(i) }
        await waitUntil("the pictures") { cache.isIdle }
        #expect(cache.bytes <= limit && cache.held == 2 && cache.bytes > 0)
        cache.drop()
        #expect(cache.held == 0 && cache.bytes == 0)
    }

    @Test func atMostTwoPicturesAreReadAtATime() async {
        final class Count: @unchecked Sendable {
            let lock = NSLock()
            var now = 0, most = 0
        }
        let made = Made()
        let count = Count()
        let gate = DispatchSemaphore(value: 0)
        let cache = PictureThumbnails { _ in
            count.lock.withLock { count.now += 1; count.most = max(count.most, count.now) }
            gate.wait()
            count.lock.withLock { count.now -= 1 }
            return nil
        }
        let inputs = (0..<5).compactMap { PictureInput(made.item("u\($0)", 1, 0)) }
        for i in inputs { cache.want(i) }
        await waitUntil("two readers") { count.lock.withLock { count.now } == 2 }
        #expect(cache.running.count == 2)
        for _ in 0..<5 { gate.signal() }
        await waitUntil("all read") { cache.isIdle }
        #expect(count.most == 2 && cache.cannotShow("u0"))
    }

    @Test func aPictureThatChangedHasNoSmallCopy() async {
        let made = Made()
        var input = PictureInput(made.item("x", 1, 0))!
        input.identity.size += 1
        let cache = PictureThumbnails()
        cache.want(input)
        await waitUntil("the read") { cache.isIdle }
        #expect(cache.image("x") == nil && cache.cannotShow("x"))
    }

    // MARK: Synced pictures

    private func synced(_ items: [ItemBody], _ id: String, _ value: String) -> [ItemBody] {
        items.map { var i = $0; if i.id == id { i.files.synced = value }; return i }
    }

    @Test(arguments: ["icloud", "file-provider", "unknown", ""])
    func theConfirmationAndTheTileSayWhereASyncedPictureAlsoGoes(_ value: String) async {
        let made = Made()
        let (m, e) = await compared(synced(made.mix(), "b", value))
        m.toggleSimilar("b")
        e.script("plan", [planStep(["b"])])
        await m.cleanSimilar()
        guard case .confirm(let c) = m.state, let lines = c.similar?.lines else { Issue.record("no confirmation"); return }
        let gone = "1 picture is also removed from iCloud and your other devices. It goes to the Trash here."
        let may = "1 picture may be synced, so it may also go from your other devices. It goes to the Trash here."
        #expect(lines.contains(gone) == (value == "icloud" || value == "file-provider"))
        #expect(lines.contains(may) == (value == "unknown"))
        let tile: String? = switch value {
        case "": nil
        case "unknown": "It may be synced. If you remove it, it may also go from your other devices."
        default: "If you remove it, it also goes from iCloud and your other devices."
        }
        #expect(m.similarSyncLine("b") == tile)
        #expect(m.similarSyncLine("a") == nil)
    }

    // MARK: The other lists

    @Test func aPictureInNoGroupAsksForANewScan() async {
        let made = Made()
        // As the engine sends them: large pictures stand in Large and old too.
        let listed = made.mix().map { var i = $0; i.files.alsoIn = ["large-old"]; return i }
        let (m, e) = await compared(listed)
        m.list = .largeOld
        let alone = m.similarItem("f")!, grouped = m.similarItem("a")!
        #expect(m.unselectableReason(alone) == FilesText.similarScanFirst)
        #expect(m.unselectableReason(grouped) == FilesText.similarChooseThere)
        #expect(m.offersScanAgain)
        m.setSizeFloor(.mb500)
        e.script("scan", scanSteps(made.mix()))
        await m.scanAgain()
        guard case .scanFiles(let folder, let size, let days, let duplicates, let sizes) = e.requests.last(where: { $0.type == "scan" }) else {
            Issue.record("no ordinary scan"); return
        }
        #expect(folder == "/Users/t/Pictures" && size == FilesText.SizeFloor.mb50.rawValue && days == FilesModel.recentDays)
        #expect(!duplicates && !sizes && m.state == .list && m.similarGroups.isEmpty)
    }

    @Test func thePictureScanSendsTheChosenSize() async {
        let made = Made()
        let e = ScriptedEngine()
        e.script("scan", scanSteps(made.mix()))
        let m = FilesModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()), home: "/Users/t")
        m.comparer.printing = ColourPrint()
        m.setSizeFloor(.mb500)
        m.chooseFolder("/Users/t/Pictures")
        await m.scan()
        await m.scanSimilar()
        #expect(e.requests.contains(.scanImages(folder: "/Users/t/Pictures", minSize: FilesText.SizeFloor.mb500.rawValue,
                                                recentDays: FilesModel.recentDays)))
    }

    // MARK: How long a scan holds

    /// The clock moves while the pictures are compared.
    private func comparedLate(_ items: [ItemBody], after seconds: TimeInterval) async -> (FilesModel, ScriptedEngine) {
        let clock = Clock()
        let wait = DispatchSemaphore(value: 0)
        let (m, e) = await listed(items, clock: clock, printing: ColourPrint(wait: wait))
        let run = Task { await m.scanSimilar() }
        await waitUntil("comparing") { if case .comparing = m.similarStage { true } else { false } }
        clock.advance(seconds)
        for _ in 0..<items.count { wait.signal() }
        await run.value
        return (m, e)
    }

    @Test(arguments: [(960.0, true), (7260.0, false)] as [(Double, Bool)])
    func aScanForPicturesHoldsTwoHoursForAPlanOfSimilarPhotos(_ seconds: Double, _ sent: Bool) async {
        let made = Made()
        let (m, e) = await comparedLate(made.mix(), after: seconds)
        m.toggleSimilar("b")
        e.script("plan", [planStep(["b"])])
        await m.cleanSimilar()
        #expect(planned(e).count == (sent ? 1 : 0))
        if sent {
            guard case .confirm = m.state else { Issue.record("\(m.state)"); return }
        } else {
            #expect(m.state == .needsNewScan)
        }
    }

    @Test func anOrdinaryCleanStillHoldsFifteenMinutes() async {
        let made = Made()
        var plain = made.item("z", 0, 0)
        plain.files.fileID = nil
        plain.risk = "safe"
        let (m, e) = await comparedLate(made.mix() + [plain], after: 16 * 60)
        // A plan of pictures made and left before must not lend its limit.
        m.toggleSimilar("b")
        e.script("plan", [planStep(["b"])])
        await m.cleanSimilar()
        m.cancelConfirmation()
        m.list = .largeOld
        m.toggle(plain)
        #expect(m.selected == ["z"])
        await m.clean()
        #expect(m.state == .needsNewScan)
        #expect(!e.requests.contains { $0.type == "plan" && !isSimilar($0) })
    }

    private func isSimilar(_ r: EngineRequest) -> Bool { if case .planSimilar = r { true } else { false } }

    // MARK: Result lines

    @Test func aSkippedPictureSaysWhatHappenedToIt() async {
        let made = Made()
        let clock = Clock()
        let (m, e) = await compared(made.mix(), clock: clock)
        m.toggleSimilar("b")
        m.toggleSimilar("c")
        e.script("plan", [planStep(["b", "c"])])
        e.script("execute", [
            .event(.result(ResultEvent(requestID: "x", item: "b", path: "/p/b", state: "skipped", reason: "changed"))),
            .event(.result(ResultEvent(requestID: "x", item: "c", path: "/p/c", state: "skipped", reason: "no-kept-picture"))),
            .event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(deleted: 0, trashed: 0, skipped: 2, failed: 0, freedBytes: 0, trashedBytes: 0, dryRun: false))))
        ])
        await m.cleanSimilar()
        clock.advance(2)
        await m.confirm()
        guard case .done(let report) = m.state else { Issue.record("\(m.state)"); return }
        let lines = report.results.map { ResultText.text(reason: $0.reason, detail: $0.detail) }
        #expect(lines == [
            "It was opened or changed after the comparison. Find similar photos again.",
            "The picture of its group that was to stay was opened, changed or moved after the comparison, so this one was left alone. Find similar photos again.",
        ])
    }

    // MARK: Many groups, grouping, stopping

    @Test func aTickWithManyGroupsIsQuick() async {
        let made = Made()
        let (m, _) = await compared(made.mix())
        let items = (0..<20_000).map { n -> ItemBody in var i = m.items[0]; i.id = "n\(n)"; return i }
        m.items = items
        m.similarGroups = (0..<5_000).map { g in
            PictureGroup(members: (0..<4).map { PictureMember(id: "n\(g * 4 + $0)", pixelWidth: 1, pixelHeight: 1, sameFile: false) })
        }
        // The time of this thread's own work, not the wait for a busy Mac.
        let start = clock_gettime_nsec_np(CLOCK_THREAD_CPUTIME_ID)
        m.toggleSimilar("n19999")
        for n in 19_976..<20_000 {
            _ = m.canTickSimilar("n\(n)")
            _ = m.similarReason("n\(n)")
            _ = m.similarSyncLine("n\(n)")
        }
        let took = Double(clock_gettime_nsec_np(CLOCK_THREAD_CPUTIME_ID) - start) / 1e6
        #expect(m.similarTicked == ["n19999"])
        quick(.seconds(took / 1000), under: .milliseconds(40))
    }

    @Test func theGroupingHasAStageAndCanBeStopped() async {
        let made = Made()
        let (m, _) = await compared(made.mix())
        m.similarStage = .grouping
        await m.cancel()
        #expect(m.similarStage == .cancelled && m.similarGroups.isEmpty)
    }

    @Test func aCleanStopsAComparison() async {
        let made = Made()
        var plain = made.item("z", 0, 0)
        plain.files.fileID = nil
        plain.risk = "safe"
        let wait = DispatchSemaphore(value: 0)
        let (m, e) = await listed(made.mix() + [plain], printing: ColourPrint(wait: wait))
        let run = Task { await m.scanSimilar() }
        await waitUntil("comparing") { if case .comparing = m.similarStage { true } else { false } }
        m.list = .largeOld
        m.toggle(plain)
        e.script("plan", [planStep(["z"])])
        await m.clean()
        await run.value
        for _ in 0..<8 { wait.signal() }
        #expect(m.similarStage == .cancelled && m.comparing == nil)
    }

    @Test func leavingTheModuleLetsAComparisonGoOn() async {
        let made = Made()
        let wait = DispatchSemaphore(value: 0)
        let e = ScriptedEngine()
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
            modules: [HelloModule(id: "files", title: "Files"), HelloModule(id: "cleanup", title: "Cleanup")],
            capabilities: [similarPhotosCapability]))
        e.script("scan", scanSteps(made.mix()))
        let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()))
        await app.start()
        #expect(app.chooseScreen("files"))
        let m = app.files!
        m.comparer.printing = ColourPrint(wait: wait)
        m.comparer.stragglers = PictureStragglers()
        m.chooseFolder("/Users/t/Pictures")
        await m.scan()
        let run = Task { await m.scanSimilar() }
        await waitUntil("comparing") { if case .comparing = m.similarStage { true } else { false } }
        #expect(app.chooseScreen("cleanup"))
        if case .comparing = m.similarStage {} else { Issue.record("the comparison was dropped") }
        for _ in 0..<8 { wait.signal() }
        await run.value
        #expect(m.similarStage == .result && !m.similarGroups.isEmpty)
    }

    // MARK: A small picture that hangs

    @Test(.timeLimit(.minutes(1))) func aHungSmallPictureShowsThePlaceholderAndTheOthersGoOn() async {
        let made = Made()
        let inputs = (0..<5).compactMap { PictureInput(made.item("h\($0)", 1, 0)) }
        let gate = DispatchSemaphore(value: 0)
        let stragglers = PictureStragglers()
        let cache = PictureThumbnails(timeLimit: .milliseconds(200), stragglers: stragglers) { input in
            if input.id == "h0" || input.id == "h1" { gate.wait(); return nil }
            return PictureThumbnails.read(input)
        }
        for i in inputs.reversed() { cache.want(i) }
        await waitUntil("all answered") { cache.isIdle }
        #expect(cache.cannotShow("h0") && cache.cannotShow("h1") && cache.held == 3)
        #expect(stragglers.left == 2)
        gate.signal(); gate.signal()
        await waitUntil("the threads end") { stragglers.left == 0 }
    }

    @Test(.timeLimit(.minutes(1))) func withTooManyThreadsStuckNoMoreAreStarted() async {
        let made = Made()
        let stragglers = PictureStragglers()
        stragglers.add(PictureThumbnails.maxLeftBehind + 1)
        let cache = PictureThumbnails(timeLimit: .seconds(10), stragglers: stragglers) { input in
            if stragglers.left > 0 { Issue.record("a thread was started") }
            return PictureThumbnails.read(input)
        }
        let x = PictureInput(made.item("x", 1, 0))!
        cache.want(x)
        #expect(!cache.cannotShow("x") && cache.held == 0 && cache.isIdle)
        // The jam has passed and the row comes into view again.
        stragglers.add(-(PictureThumbnails.maxLeftBehind + 1))
        cache.want(x)
        await waitUntil("the picture") { cache.isIdle }
        #expect(cache.held == 1)
    }
}
