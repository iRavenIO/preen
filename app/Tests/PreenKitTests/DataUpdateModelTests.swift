import Foundation
import Testing
@testable import PreenKit

/// The engine, the server and the helper of one test, with what they were asked.
final class DataWorld: DataEngine, DataSource, HelperDataInstalling, @unchecked Sendable {
    struct Script {
        var kinds = ["malware", "geomap", "blocklist-trackers"]
        var newer: [DataIndexEntry] = []
        var indexFails: (any Error)?
        var index = Data(#"{"format":1,"kinds":[]}"#.utf8)
        var body: [String: Data] = [:]
        var installFails: [String: String] = [:]
        var source: String?
        var helper: HelperDataProblem?
        var gate: AccountHold?
        var incoming = ""
    }
    private let lock = NSLock()
    private var script = Script()
    private var log: [String] = []
    let folder: URL

    init() {
        folder = FileManager.default.temporaryDirectory.appendingPathComponent("preen-data-\(UUID().uuidString)", isDirectory: true)
        try? FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        script.incoming = folder.path
    }
    deinit { try? FileManager.default.removeItem(at: folder) }

    func set(_ change: (inout Script) -> Void) { lock.withLock { change(&script) } }
    var calls: [String] { lock.withLock { log } }
    var left: [String] { (try? FileManager.default.contentsOfDirectory(atPath: folder.path)) ?? [] }
    private func note(_ s: String) -> Script { lock.withLock { log.append(s); return script } }

    /// A newer file of `size` bytes, of which the server gives `body`.
    func offer(_ kind: String, size: Int = 4, body: Int? = nil) {
        set {
            $0.newer.append(DataIndexEntry(kind: kind, version: 7, file: kind + "-7.pdat", size: Int64(size)))
            $0.body[kind + "-7.pdat"] = Data(repeating: 1, count: body ?? size)
        }
    }

    func dataState() async throws -> DataState {
        let s = note("state")
        return DataState(incoming: s.incoming, kinds: s.kinds.map { .init(kind: $0, version: 1, date: "2026-01-01", source: s.source) })
    }
    func dataIndex(_ index: String) async throws -> [DataIndexEntry] { note("data_index").newer }
    func dataInstall(kind: String, file: String) async throws {
        if let code = note("install " + kind).installFails[kind] { throw EngineError.engine(code: code, message: "server words") }
    }
    func dataClear() async throws {
        let folder = lock.withLock { script.incoming }
        for name in (try? FileManager.default.contentsOfDirectory(atPath: folder)) ?? [] {
            try FileManager.default.removeItem(atPath: folder + "/" + name)
        }
    }
    func index() async throws -> Data {
        let s = note("index")
        if let gate = s.gate { await gate.wait() }
        if let e = s.indexFails { throw e }
        return s.index
    }
    func fetch(file: String, size: Int64, to: URL) async throws {
        guard let body = note("fetch " + file).body[file] else { throw DataFetchProblem.notThere }
        try body.write(to: to)
        if body.count > size { throw DataFetchProblem.tooLarge }
    }
    func ready() async -> Bool { lock.withLock { script.helper != .notInstalled } }
    func install(kind: String, file: URL) async throws {
        if let problem = note("helper " + kind).helper { throw problem }
    }
}

@MainActor private final class Heard {
    var kinds: [String] = []
    nonisolated init() {}
}

private final class Who: @unchecked Sendable { var id: String? = "usr_1" }

@MainActor
private func model(_ world: DataWorld, who: Who = Who(), store: MemoryPreferenceStore = MemoryPreferenceStore(),
                   helper: Bool = true, now: @escaping @Sendable () -> Date = { Date(timeIntervalSince1970: 1_000_000) },
                   chance: @escaping @Sendable () -> Double = { 0 },
                   sleep: @escaping @Sendable (TimeInterval) async throws -> Void = { _ in throw CancellationError() }) -> DataUpdateModel {
    DataUpdateModel(engine: world, source: world, helper: helper ? world : nil, store: store, user: { who.id },
                    now: now, chance: chance, sleep: sleep)
}

private func state(_ m: DataUpdateModel, _ kind: String) async -> DataRow.State? { await m.rows.first { $0.kind == kind }?.state }

@MainActor
struct DataUpdateModelTests {
    @Test func newerFilesAreInstalledAndRemoved() async {
        let world = DataWorld()
        world.offer("malware")
        world.offer("geomap")
        let m = model(world)
        await m.update(byHand: true)
        #expect(await state(m, "malware") == .updated)
        #expect(await state(m, "geomap") == .updated)
        #expect(await state(m, "blocklist-trackers") == .upToDate)
        // Root reads the malware rules and the world map.
        #expect(world.calls.contains("helper malware"))
        #expect(world.calls.contains("helper geomap"))
        #expect(world.left.isEmpty)
        #expect(!m.running)
    }

    @Test func nothingIsFetchedWithoutASignIn() async {
        let world = DataWorld()
        world.offer("malware")
        let who = Who()
        who.id = nil
        let m = model(world, who: who)
        await m.update(byHand: true)
        m.start()
        for _ in 0..<50 { await Task.yield() }
        #expect(world.calls.isEmpty)
        m.stop()
    }

    @Test func oneBadFileDoesNotStopTheOthers() async {
        let world = DataWorld()
        world.offer("malware", size: 4, body: 9)
        world.offer("geomap", size: 9, body: 4)
        world.offer("blocklist-trackers")
        let m = model(world)
        await m.update(byHand: true)
        #expect(await state(m, "malware") == .failed(DataUpdateText.wrongSize))
        #expect(await state(m, "geomap") == .failed(DataUpdateText.wrongSize))
        #expect(await state(m, "blocklist-trackers") == .updated)
        #expect(!world.calls.contains("install malware") && !world.calls.contains("install geomap"))
        #expect(!world.calls.contains("helper malware"))
        #expect(world.left.isEmpty)
    }

    @Test(arguments: [("bad-signature", "The file is not signed by Preen"), ("too-new", "Update Preen to get this data"),
                      ("bad-entry", "The file is damaged"), ("unsafe-place", "The update folder is not safe"),
                      ("something-else", "The update could not be installed")])
    func aRefusalIsSaidInPlainWordsAndNeverReachesTheHelper(_ code: String, _ words: String) async {
        let world = DataWorld()
        world.offer("malware")
        world.set { $0.installFails["malware"] = code }
        let m = model(world)
        await m.update(byHand: true)
        #expect(await state(m, "malware") == .failed(words))
        #expect(!world.calls.contains("helper malware"))
        #expect(world.left.isEmpty)
    }

    @Test func notNewerIsUpToDate() async {
        let world = DataWorld()
        world.offer("malware")
        world.set { $0.installFails["malware"] = "not-newer" }
        let m = model(world)
        await m.update(byHand: true)
        #expect(await state(m, "malware") == .upToDate)
    }

    /// A file the helper is owed, and no helper yet.
    private func owed(_ world: DataWorld, store: MemoryPreferenceStore = MemoryPreferenceStore(),
                      who: Who = Who()) async -> DataUpdateModel {
        world.offer("malware")
        world.set { $0.helper = .notInstalled }
        let m = model(world, who: who, store: store)
        await m.update(byHand: true)
        world.set { $0.newer = [] }
        return m
    }

    private func count(_ world: DataWorld, _ prefix: String) -> Int {
        world.calls.filter { $0.hasPrefix(prefix) }.count
    }

    @Test func nothingIsFetchedForAHelperThatIsNotThere() async {
        let world = DataWorld()
        let m = await owed(world)
        await m.update(byHand: true)
        await m.sendBehind()
        #expect(count(world, "fetch") == 1)
    }

    @Test func whatWaitedGoesWhenTheHelperIsReady() async {
        let world = DataWorld()
        let m = await owed(world)
        world.set { $0.helper = nil }
        await m.sendBehind()
        #expect(count(world, "fetch") == 2)
        #expect(count(world, "helper malware") == 2)
        #expect(count(world, "index") == 1)
        #expect(m.rows.first { $0.kind == "malware" }?.helperNote == nil)
        await m.sendBehind()
        #expect(count(world, "fetch") == 2)
    }

    @Test func whatWaitedGoesAfterTheAccountWasReadAlsoWithTheSwitchOff() async {
        let world = DataWorld(), store = MemoryPreferenceStore(), who = Who()
        let m = await owed(world, store: store, who: who)
        m.byItself = false
        world.set { $0.helper = nil }
        who.id = nil
        await m.sendBehind()
        #expect(count(world, "fetch") == 1)
        who.id = "usr_1"
        m.start()
        await waitUntil("the helper is sent the file") { count(world, "helper malware") >= 2 && !m.running }
        #expect(count(world, "fetch") == 2)
        #expect(count(world, "index") == 1)
        m.stop()
    }

    @Test func aHelperThatIsReadyDuringARunIsServedWhenTheRunEnds() async {
        let world = DataWorld()
        let m = await owed(world)
        let gate = AccountHold()
        world.set { $0.gate = gate; $0.indexFails = AccountProblem.offline }
        let run = Task { await m.update(byHand: true) }
        await gate.untilArrived()
        // This run has asked nothing of the helper yet, and fails at the index.
        world.set { $0.helper = nil }
        let send = Task { await m.sendBehind() }
        for _ in 0..<50 { await Task.yield() }
        #expect(count(world, "fetch") == 1)
        await gate.release()
        await run.value
        await send.value
        #expect(count(world, "helper malware") == 2)
    }

    @Test func otherBytesThanTheEngineInstalledNeverReachTheHelper() async {
        let world = DataWorld()
        world.offer("malware")
        world.set { $0.helper = .notInstalled }
        let m = model(world)
        await m.update(byHand: true)
        world.set { s in
            s.newer = []
            s.helper = nil
            s.body = s.body.mapValues { Data(repeating: 9, count: $0.count) }
        }
        await m.update(byHand: true)
        #expect(world.calls.filter { $0 == "helper malware" }.count == 1)
    }

    @Test func rowsSayUpToDateOnlyAfterTheIndexWasRead() async {
        let world = DataWorld()
        world.offer("malware")
        world.set { $0.installFails["malware"] = "bad-signature" }
        let m = model(world)
        await m.refresh()
        #expect(await state(m, "geomap") == .notChecked)
        world.set { $0.indexFails = AccountProblem.offline }
        await m.update(byHand: true)
        #expect(await state(m, "geomap") == .notChecked)
        world.set { $0.indexFails = nil }
        await m.update(byHand: true)
        #expect(await state(m, "geomap") == .upToDate)
        let refused = await state(m, "malware")
        world.set { $0.indexFails = AccountProblem.offline }
        await m.update(byHand: true)
        #expect(await state(m, "malware") == refused)
    }

    @Test func aRefusedFileIsFetchedAgainOnlyByHandOrAsAnotherVersion() async {
        let world = DataWorld()
        world.offer("malware")
        world.set { $0.installFails["malware"] = "bad-signature" }
        let m = model(world)
        func fetches() -> Int { world.calls.filter { $0.hasPrefix("fetch") }.count }
        await m.update(byHand: false)
        await m.update(byHand: false)
        #expect(fetches() == 1)
        #expect(await state(m, "malware") == .failed("The file is not signed by Preen"))
        await m.update(byHand: true)
        #expect(fetches() == 2)
        world.set { $0.newer[0].version += 1 }
        await m.update(byHand: false)
        #expect(fetches() == 3)
    }

    @Test func aFailedLookIsTriedAfterOneHourThenFourThenDaily() async {
        let world = DataWorld()
        world.set { $0.indexFails = AccountProblem.offline }
        let waits = SleepSpy(limit: 3)
        let m = model(world, sleep: { try waits.sleep($0) })
        m.start()
        await waitUntil("four waits") { waits.all.count >= 4 }
        #expect(waits.all == [3600, 14400, 86400, 86400].map(TimeInterval.init))
        m.stop()
    }

    @Test func aNameWithAPathIsNotFetched() async {
        let world = DataWorld()
        for name in ["../x", "/etc/x", "a/b", ".hidden", ""] {
            world.set { $0.newer.append(DataIndexEntry(kind: "malware", version: 7, file: name, size: 4)) }
        }
        let m = model(world)
        await m.update(byHand: true)
        #expect(!world.calls.contains { $0.hasPrefix("fetch") })
        #expect(await state(m, "malware") == .failed(DataUpdateText.failed))
    }

    @Test(arguments: [HelperDataProblem.unavailable, .busy, .refused("bad-signature"), .notInstalled])
    func aHelperThatIsAwayOrRefusesGetsItLater(_ problem: HelperDataProblem) async {
        let world = DataWorld()
        world.offer("malware")
        world.set { $0.helper = problem }
        let store = MemoryPreferenceStore()
        let m = model(world, store: store)
        await m.update(byHand: true)
        #expect(await state(m, "malware") == .updated)
        let note = m.rows.first { $0.kind == "malware" }?.helperNote
        switch problem {
        case .notInstalled: #expect(note == DataUpdateText.helperWaits)
        case .busy: #expect(note == DataUpdateText.helperBusy)
        case .unavailable: #expect(note == DataUpdateText.helperBehind)
        default: #expect(note == DataUpdateText.helperBehind)
        }
        // The next look: the person has it, the helper does not.
        world.set { $0.newer = []; if problem != .notInstalled { $0.helper = nil } }
        let again = model(world, store: store)
        await again.update(byHand: true)
        // A file the helper judged is not sent again by itself; by hand it is.
        #expect(world.calls.filter { $0 == "helper malware" }.count == (problem == .notInstalled ? 1 : 2))
        #expect(world.calls.filter { $0.hasPrefix("fetch") }.count == (problem == .notInstalled ? 1 : 2))
        #expect(world.calls.filter { $0 == "install malware" }.count == 1)
        #expect(again.rows.first { $0.kind == "malware" }?.helperNote == (problem == .notInstalled ? DataUpdateText.helperWaits : nil))
        if case .refused = problem {
            // A new refusal, then a look nobody asked for: the file is not sent again.
            world.set { $0.helper = problem; $0.newer = [] }
            world.offer("malware")
            await again.update(byHand: true)
            let sent = count(world, "helper malware")
            world.set { $0.newer = [] }
            await again.update(byHand: false)
            #expect(count(world, "helper malware") == sent)
        }
    }

    @Test(arguments: [(AccountProblem.offline as any Error, "No connection. Try again later."),
                      (DataFetchProblem.tooLarge as any Error, "The file is not the size the server named")])
    func aFailedIndexLeavesTheData(_ error: any Error, _ words: String) async {
        let world = DataWorld()
        world.offer("malware")
        world.set { $0.indexFails = error }
        let m = model(world)
        await m.update(byHand: true)
        #expect(m.problem == words)
        #expect(!world.calls.contains("data_index"))
    }

    @Test func anIndexOverTheLimitIsNotHandedToTheEngine() async {
        let world = DataWorld()
        world.set { $0.index = Data(repeating: 0x20, count: DataSources.maxIndex + 1) }
        let m = model(world)
        await m.update(byHand: true)
        #expect(!world.calls.contains("data_index"))
        #expect(m.problem == DataUpdateText.failed)
    }

    @Test func twoCallsMakeOneRun() async {
        let world = DataWorld()
        let gate = AccountHold()
        world.set { $0.gate = gate }
        let m = model(world)
        let first = Task { await m.update(byHand: true) }
        await gate.untilArrived()
        let second = Task { await m.update(byHand: true) }
        await Task.yield()
        await gate.release()
        await first.value
        await second.value
        #expect(world.calls.filter { $0 == "index" }.count == 1)
    }

    @Test(arguments: [true, false])
    func aSignOutInTheMiddleEndsTheRun(_ byCancel: Bool) async {
        let world = DataWorld()
        world.offer("malware")
        let gate = AccountHold()
        world.set { $0.gate = gate }
        let who = Who()
        let m = model(world, who: who)
        let task = Task { await m.update(byHand: true) }
        await gate.untilArrived()
        who.id = nil
        if byCancel { m.cancel() }
        await gate.release()
        await task.value
        #expect(!world.calls.contains { $0.hasPrefix("fetch") || $0.hasPrefix("install") || $0 == "data_index" })
        #expect(!m.running)
    }

    @Test func aLookComesAtTheStartThenDailyWithChance() async {
        let world = DataWorld()
        let store = MemoryPreferenceStore()
        store.set(String(1_000_000 - 3600), forKey: DataUpdateModel.lastLookKey)
        let waits = SleepSpy()
        let m = model(world, store: store, chance: { 1 }, sleep: { try waits.sleep($0) })
        m.start()
        await waitUntil("three waits") { waits.all.count >= 3 }
        #expect(waits.all.first == TimeInterval(26 * 3600))
        #expect(world.calls.filter { $0 == "index" }.count == 3)
        m.stop()
    }

    @Test(arguments: ["geoip", "geomap", "geoshapes"])
    func theHelperIsOwedEveryTableRootReads(kind: String) async {
        #expect(DataUpdateText.rootReads(kind))
        // Installed before, never given to the helper.
        let world = DataWorld()
        world.set {
            $0.kinds = [kind]
            $0.source = "update"
            $0.index = Data(#"{"format":1,"kinds":[{"kind":"\#(kind)","version":1,"file":"\#(kind)-1.pdat","size":4}]}"#.utf8)
            $0.body["\(kind)-1.pdat"] = Data(repeating: 1, count: 4)
        }
        let store = MemoryPreferenceStore()
        let m = model(world, store: store)
        await m.update(byHand: true)
        await m.update(byHand: true)
        #expect(world.calls.filter { $0 == "helper \(kind)" }.count == 1)
        #expect(!world.calls.contains("install \(kind)"))
    }

    @Test func anOlderHelperThatRefusesATableIsNoError() async {
        let world = DataWorld()
        world.offer("geomap")
        world.set { $0.helper = .refused("bad-request") }
        let m = model(world)
        await m.update(byHand: true)
        #expect(await state(m, "geomap") == .updated)
        #expect(await m.problem == nil)
        #expect(await m.rows.first { $0.kind == "geomap" }?.helperNote == DataUpdateText.helperOld)
    }

    @Test func anOlderHelperIsNotAskedAgainUntilItChanged() async {
        let world = DataWorld()
        let store = MemoryPreferenceStore()
        world.offer("geomap")
        world.set { $0.helper = .refused("bad-request") }
        let m = model(world, store: store)
        await m.update(byHand: true)
        world.set { $0.newer = [] }
        await m.sendBehind()
        await m.update(byHand: true)
        #expect(world.calls.filter { $0 == "helper geomap" }.count == 1)
        store.set("2", forKey: DataUpdateModel.helperBuildKey)
        await m.sendBehind()
        #expect(world.calls.filter { $0 == "helper geomap" }.count == 2)
    }

    @Test func theWindowHearsAgainWhenTheHelperHasTheFile() async {
        let world = DataWorld()
        world.offer("blocklist-trackers")
        world.set { $0.helper = .unavailable }
        let m = model(world)
        let heard = Heard()
        await MainActor.run { m.onInstalled = { heard.kinds.append($0) } }
        await m.update(byHand: true)
        #expect(await MainActor.run { heard.kinds } == ["blocklist-trackers"])
        world.set { $0.helper = nil; $0.newer = [] }
        await m.sendBehind()
        #expect(await MainActor.run { heard.kinds } == ["blocklist-trackers", "blocklist-trackers"])
    }

    @Test func aKindTheServerDoesNotOfferStaysMissing() async {
        let world = DataWorld()
        world.set { $0.source = "none" }
        let m = model(world)
        await m.update(byHand: true)
        #expect(await state(m, "geomap") == .notOffered)
        #expect(await m.lookResult == DataPageText.upToDateHere)
    }

    @Test func aDownloadThatFailsIsTriedAgainAfterAnHour() async {
        let world = DataWorld()
        world.offer("malware")
        world.set { $0.body = [:] }
        let waits = SleepSpy(limit: 2)
        let m = model(world, sleep: { try waits.sleep($0) })
        m.start()
        await waitUntil("three waits") { waits.all.count >= 3 }
        #expect(waits.all == [3600, 14400, 86400].map(TimeInterval.init))
        m.stop()
    }

    @Test func aFailedLookKeepsItsTimeAndASignInDropsSignedOut() async {
        let world = DataWorld()
        world.set { $0.indexFails = AccountProblem.signedOut }
        let m = model(world)
        await m.update(byHand: true)
        #expect(await m.lastLook != nil)
        #expect(await m.lookResult == AccountText.words(.signedOut))
        m.byItself = false
        m.start()
        #expect(await m.lookResult == nil)
        m.stop()
    }

    @Test func theSwitchStopsTheLooksByItself() async {
        let world = DataWorld()
        let store = MemoryPreferenceStore()
        #expect(model(world, store: store).byItself)
        let m = model(world, store: store)
        m.byItself = false
        #expect(!model(world, store: store).byItself)
        await m.update(byHand: false)
        #expect(world.calls.isEmpty)
        await m.update(byHand: true)
        #expect(world.calls.contains("index"))
    }
}

final class SleepSpy: @unchecked Sendable {
    private let lock = NSLock()
    private let limit: Int
    private var list: [TimeInterval] = []
    init(limit: Int = 2) { self.limit = limit }
    var all: [TimeInterval] { lock.withLock { list } }
    func sleep(_ seconds: TimeInterval) throws {
        try lock.withLock {
            list.append(seconds)
            if list.count > limit { throw CancellationError() }
        }
    }
}
