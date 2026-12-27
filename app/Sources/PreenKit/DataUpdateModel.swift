import Foundation
import Observation

/// One row of the account page.
public struct DataRow: Sendable, Equatable, Identifiable {
    /// `notChecked` until the server's index was read for it.
    public enum State: Sendable, Equatable { case notChecked, upToDate, notOffered, updating, updated, failed(String) }
    public var kind: String
    public var date: String?
    public var version: Int64?
    /// "built-in", "update" or "none"; nil from an older engine.
    public var source: String?
    public var state: State
    /// The helper's words, or nil when it has this data or reads none of it.
    public var helperNote: String?
    public var id: String { kind }
    public var name: String { DataUpdateText.name(of: kind) }

    public init(kind: String, date: String? = nil, version: Int64? = nil, source: String? = nil,
                state: State = .notChecked, helperNote: String? = nil) {
        self.kind = kind; self.date = date; self.version = version; self.source = source; self.state = state; self.helperNote = helperNote
    }
}

/// Gets newer data: the index, the engine's choice, then one file after the other.
/// The app only carries bytes. The engine and the helper check them.
/// Nothing is fetched without a sign-in.
@MainActor
@Observable
public final class DataUpdateModel {
    public static let automaticKey = "dataUpdateByItself"
    static let lastLookKey = "dataUpdateLastLook"
    static let behindKey = "dataUpdateHelperBehind"
    static let refusedKey = "dataUpdateRefused"
    static let resultKey = "dataUpdateResult"
    /// The versions the helper is known to have.
    static let helperHasKey = "dataUpdateHelperHas"
    /// The build of the helper as last heard, so that an older one is asked again only after it changed.
    static let helperBuildKey = "dataUpdateHelperBuild"
    /// The waits after a first and a second failed look. Then daily again.
    static let retries: [TimeInterval] = [3600, 4 * 3600]
    /// Refusals that are about the file itself: the same file gets the same answer.
    static let final: Set<String> = ["bad-signature", "too-new", "bad-format", "too-large", "bad-entry", "wrong-kind"]

    /// Bytes the engine installed that the helper does not have yet.
    struct Behind: Codable, Equatable {
        enum Why: String, Codable { case waiting, busy, failed, refused, old }
        var entry: DataIndexEntry
        var sum: String
        var why: Why
        /// For `old`: the build of the helper that did not know the kind.
        var helper: String?
    }

    /// A file that was refused: not fetched again by itself.
    struct Refused: Codable, Equatable {
        var kind: String
        var version: Int64
        var size: Int64
        var preen: String
        var words: String
    }
    static let every: TimeInterval = 24 * 3600
    static let spread: TimeInterval = 2 * 3600

    public private(set) var rows: [DataRow] = []
    public private(set) var problem: String?
    public private(set) var running = false
    /// The sentence about the last look; nil when none was made with this server.
    public private(set) var lookResult: String?
    /// Nil while nothing is planned.
    public private(set) var nextLook: Date?
    public var byItself: Bool {
        didSet { store.set(byItself, forKey: Self.automaticKey) }
    }

    @ObservationIgnored private let engine: DataEngine
    @ObservationIgnored private let source: DataSource
    @ObservationIgnored private let helper: HelperDataInstalling?
    @ObservationIgnored private let user: @MainActor () -> String?
    @ObservationIgnored public var onSignedOut: (@MainActor () -> Void)?
    /// Told each kind the engine installed.
    @ObservationIgnored public var onInstalled: (@MainActor (String) -> Void)?
    @ObservationIgnored private let store: PreferenceStore
    @ObservationIgnored private let now: @Sendable () -> Date
    /// From -1 to 1.
    @ObservationIgnored private let chance: @Sendable () -> Double
    @ObservationIgnored private let sleep: @Sendable (TimeInterval) async throws -> Void
    @ObservationIgnored private var run: Task<Void, Never>?
    @ObservationIgnored private var timer: Task<Void, Never>?
    /// Grows with every stop: a run that was stopped writes nothing more.
    @ObservationIgnored private var generation = 0
    /// A cancelled run that has not ended yet.
    @ObservationIgnored private var previous: Task<Void, Never>?
    /// The run in flight only sends to the helper.
    @ObservationIgnored private var sendsOnly = false
    @ObservationIgnored private var failures = 0
    /// A file of the run in flight did not arrive.
    @ObservationIgnored private var downloadFailed = false

    /// `user` gives the id of who is signed in, or nil.
    public init(engine: DataEngine, source: DataSource, helper: HelperDataInstalling?, store: PreferenceStore,
                user: @escaping @MainActor () -> String?,
                now: @escaping @Sendable () -> Date = { Date() },
                chance: @escaping @Sendable () -> Double = { Double.random(in: -1...1) },
                sleep: @escaping @Sendable (TimeInterval) async throws -> Void = { try await Task.sleep(for: .seconds($0)) }) {
        self.engine = engine; self.source = source; self.helper = helper; self.store = store
        self.user = user; self.now = now; self.chance = chance; self.sleep = sleep
        byItself = store.object(forKey: Self.automaticKey) == nil || store.bool(forKey: Self.automaticKey)
        lookResult = store.string(forKey: Self.resultKey)
    }

    /// A look is in flight; a send to the helper alone is not one.
    public var looking: Bool { running && !sendsOnly }

    public var lastLook: Date? {
        store.string(forKey: Self.lastLookKey).flatMap { TimeInterval($0) }.map { Date(timeIntervalSince1970: $0) }
    }

    /// Reads the data in use, for the page. No connection.
    public func refresh() async {
        guard !running, let state = try? await engine.dataState(), !running else { return }
        rows = state.kinds.map { k in
            var row = rows.first { $0.kind == k.kind } ?? DataRow(kind: k.kind)
            row.date = k.date; row.version = k.version; row.source = k.source
            return row
        }
    }

    /// Looks at once, then about once a day.
    public func start() {
        timer?.cancel()
        if lookResult == AccountText.words(.signedOut) {
            lookResult = nil
            store.set(nil as String?, forKey: Self.resultKey)
        }
        timer = Task { [weak self] in
            guard let self else { return }
            // A look sends what waits for the helper; without one it goes alone.
            if self.byItself { await self.update(byHand: false) } else { await self.sendBehind() }
            await self.looks()
        }
    }

    private func looks() async {
        while !Task.isCancelled {
            let n = failures
            let wait = n > 0 && n <= Self.retries.count ? Self.retries[n - 1] : Self.every + chance() * Self.spread
            nextLook = now().addingTimeInterval(wait)
            do { try await sleep(wait) } catch { return }
            if Task.isCancelled { return }
            await update(byHand: false)
        }
    }

    /// One run at a time: a second call waits for the first.
    public func update(byHand: Bool) async {
        while let run {
            // A send to the helper is not a look: the look follows it.
            let other = sendsOnly
            await run.value
            if !other { return }
        }
        guard user() != nil, byHand || byItself else { return }
        problem = nil
        await begin(sendsOnly: false) { await self.work($0, byHand: byHand) }
        // A failed look by hand is tried again like any other.
        if byHand, failures > 0, timer != nil {
            timer?.cancel()
            timer = Task { [weak self] in await self?.looks() }
        }
    }

    /// Sends what waits for the helper and looks for nothing newer, whatever the
    /// switch says. It comes after a run in flight has ended.
    public func sendBehind() async {
        while let run { await run.value }
        let due: @MainActor (Behind) -> Bool = { self.repeats($0, byHand: false) }
        guard user() != nil, behind.contains(where: due) else { return }
        await begin(sendsOnly: true) { await self.send($0, due) }
    }

    private func begin(sendsOnly: Bool, _ body: @escaping @MainActor (Int) async -> Void) async {
        let mine = generation
        self.sendsOnly = sendsOnly
        running = true
        // The end of a cancelled run empties the folder: not under this one.
        let old = previous
        previous = nil
        let task = Task {
            await old?.value
            await body(mine)
            // Cleared here, so that whoever waited finds no run.
            if mine == generation { run = nil; running = false }
        }
        run = task
        await task.value
    }

    /// Ends the run in flight. The timer stays; it does nothing without a sign-in.
    public func cancel() {
        generation += 1
        run?.cancel()
        previous = run ?? previous
        run = nil
        running = false
        problem = nil
        for i in rows.indices where rows[i].state == .updating { rows[i].state = .notChecked }
    }

    /// At quit.
    public func stop() {
        timer?.cancel()
        timer = nil
        nextLook = nil
        cancel()
    }

    /// Stops and returns when the run in flight has ended.
    public func end() async {
        stop()
        await previous?.value
    }

    /// The last look and what came with it belong to one server.
    static func forget(in store: PreferenceStore) {
        for key in [lastLookKey, behindKey, refusedKey, resultKey, helperHasKey] { store.set(nil as String?, forKey: key) }
    }

    private func goesOn(_ mine: Int, _ who: String) -> Bool {
        mine == generation && !Task.isCancelled && user() == who
    }

    private func work(_ mine: Int, byHand: Bool) async {
        guard let who = user(), goesOn(mine, who) else { return }
        downloadFailed = false
        defer {
            // A run that stopped on the way leaves no row "Updating".
            if mine == generation {
                for i in rows.indices where rows[i].state == .updating { rows[i].state = .notChecked }
            }
        }
        let state: DataState
        let newer: [DataIndexEntry]
        let index: Data
        do {
            state = try await engine.dataState()
            guard goesOn(mine, who) else { return }
            show(state)
            guard !state.incoming.isEmpty else { return failedLook(DataUpdateText.unsafeFolder) }
            index = try await source.index()
            guard goesOn(mine, who) else { return }
            guard index.count <= DataSources.maxIndex, let text = String(data: index, encoding: .utf8) else {
                return failedLook(DataUpdateText.failed)
            }
            newer = try await engine.dataIndex(text)
            guard goesOn(mine, who) else { return }
        } catch {
            if mine == generation { failedLook(words(error)) }
            return
        }
        store.set(String(now().timeIntervalSince1970), forKey: Self.lastLookKey)
        for row in rows where !newer.contains(where: { $0.kind == row.kind }) {
            set(row.kind, row.source == "none" ? .notOffered : .upToDate)
        }

        let folder = URL(fileURLWithPath: state.incoming, isDirectory: true)
        // What an earlier run left.
        await clear()
        for entry in newer {
            guard goesOn(mine, who) else { return }
            if !byHand, let no = refused.first(where: { Self.same($0, entry) }) {
                set(entry.kind, .failed(no.words))
                continue
            }
            await one(entry, in: folder, mine: mine, who: who, sum: nil)
        }
        oweHelper(state, index: index)
        // What the helper missed before is sent again.
        let waiting = behind.filter { !newer.contains($0.entry) && repeats($0, byHand: byHand) }
        await resend(waiting, in: folder, mine: mine, who: who)
        if goesOn(mine, who) {
            failures = downloadFailed ? failures + 1 : 0
            conclude()
        }
        guard goesOn(mine, who), let after = try? await engine.dataState(), goesOn(mine, who) else { return }
        for k in after.kinds {
            if let i = rows.firstIndex(where: { $0.kind == k.kind }) {
                rows[i].date = k.date; rows[i].version = k.version; rows[i].source = k.source
            }
        }
    }

    /// A geo table installed here that the helper was never given, from before it
    /// took them: it is owed, and sent like anything else that waits. The app has
    /// no copy, so it is fetched again, and the helper checks it as every file.
    private func oweHelper(_ state: DataState, index: Data) {
        guard helper != nil,
              let listed = (try? JSONDecoder().decode(Listed.self, from: index))?.kinds else { return }
        let has = helperHas
        for kind in state.kinds where DataUpdateText.newToHelper.contains(kind.kind) {
            guard kind.source != "built-in", kind.source != "none", let version = kind.version,
                  has[kind.kind] != version, !behind.contains(where: { $0.entry.kind == kind.kind }),
                  let entry = listed.first(where: { $0.kind == kind.kind && $0.version == version }),
                  entry.isUsable else { continue }
            keep(Behind(entry: entry, sum: "", why: .waiting), for: kind.kind)
        }
    }

    private var helperHas: [String: Int64] {
        store.string(forKey: Self.helperHasKey)
            .flatMap { try? JSONDecoder().decode([String: Int64].self, from: Data($0.utf8)) } ?? [:]
    }

    private func record(helperHas entry: DataIndexEntry) {
        var has = helperHas
        has[entry.kind] = entry.version
        store.set((try? JSONEncoder().encode(has)).map { String(decoding: $0, as: UTF8.self) }, forKey: Self.helperHasKey)
    }

    private struct Listed: Decodable { var kinds: [DataIndexEntry] }

    private func show(_ state: DataState) {
        rows = state.kinds.map { k in
            var row = rows.first { $0.kind == k.kind } ?? DataRow(kind: k.kind)
            row.date = k.date; row.version = k.version; row.source = k.source
            row.helperNote = note(behind: k.kind)
            return row
        }
    }

    /// Fetches only when the helper can take the files, asked once.
    private func resend(_ items: [Behind], in folder: URL, mine: Int, who: String) async {
        guard !items.isEmpty, let helper, await helper.ready() else { return }
        for item in items {
            guard goesOn(mine, who) else { return }
            await one(item.entry, in: folder, mine: mine, who: who, sum: item.sum)
        }
    }

    private func send(_ mine: Int, _ due: @MainActor (Behind) -> Bool) async {
        guard let who = user(), let state = try? await engine.dataState(), goesOn(mine, who),
              !state.incoming.isEmpty else { return }
        show(state)
        await clear()
        await resend(behind.filter(due),
                     in: URL(fileURLWithPath: state.incoming, isDirectory: true), mine: mine, who: who)
    }

    private func conclude() {
        for row in rows {
            if case .failed(let words) = row.state {
                return say("\(row.name) could not be updated. \(words)")
            }
        }
        let new = rows.filter { $0.state == .updated }.count
        let lacking = rows.contains { $0.state == .notOffered }
        say(new == 0 && lacking ? DataPageText.upToDateHere : DataPageText.installed(new))
    }

    private func say(_ words: String) {
        lookResult = words
        store.set(words, forKey: Self.resultKey)
    }

    private func failedLook(_ words: String) {
        failures += 1
        problem = words
        store.set(String(now().timeIntervalSince1970), forKey: Self.lastLookKey)
        say(words == AccountText.words(.offline) ? DataPageText.serverAway : words)
    }

    /// The engine empties the folder afterwards, also after a failure or a cancel.
    /// With `sum` the engine has the data already and only the helper gets the file,
    /// and only when it holds the bytes the engine installed.
    private func one(_ entry: DataIndexEntry, in folder: URL, mine: Int, who: String, sum: String?) async {
        await carry(entry, in: folder, mine: mine, who: who, sum: sum)
        await clear()
    }

    /// A task of its own, so that a cancelled run still clears.
    private func clear() async {
        let engine = engine
        await Task { try? await engine.dataClear() }.value
    }

    private func carry(_ entry: DataIndexEntry, in folder: URL, mine: Int, who: String, sum: String?) async {
        guard rows.contains(where: { $0.kind == entry.kind }) else { return }
        guard entry.isUsable else { set(entry.kind, .failed(DataUpdateText.failed)); return }
        let file = folder.appendingPathComponent(entry.file, isDirectory: false)
        if sum == nil { set(entry.kind, .updating) }
        do {
            try await source.fetch(file: entry.file, size: entry.size, to: file)
            guard goesOn(mine, who) else { return }
            let size = try FileManager.default.attributesOfItem(atPath: file.path)[.size] as? Int64
            guard size == entry.size else {
                if sum == nil { refuse(entry, DataUpdateText.wrongSize) }
                return
            }
            if let sum {
                // No sum: nothing was installed from these bytes here.
                if !sum.isEmpty, await Self.sum(of: file) != sum { return }
                await give(Behind(entry: entry, sum: sum, why: .waiting), file)
                return
            }
            do {
                try await engine.dataInstall(kind: entry.kind, file: entry.file)
            } catch EngineError.engine(let code, _) where code == "not-newer" {
                // Not these bytes, so the helper does not get them.
                if mine == generation { set(entry.kind, .upToDate) }
                return
            }
            // Kept before anything can stop the run: the helper is owed these bytes.
            var item: Behind?
            if DataUpdateText.rootReads(entry.kind), helper != nil, let sum = await Self.sum(of: file) {
                let installed = Behind(entry: entry, sum: sum, why: .waiting)
                keep(installed, for: entry.kind)
                item = installed
            }
            guard mine == generation else { return }
            refused = refused.filter { $0.kind != entry.kind }
            set(entry.kind, .updated)
            onInstalled?(entry.kind)
            guard goesOn(mine, who), let item else { return }
            await give(item, file)
        } catch {
            guard mine == generation else { return }
            if !(error is EngineError) { downloadFailed = true }
            guard sum == nil else { return }
            if case EngineError.engine(let code, _) = error, Self.final.contains(code) {
                refuse(entry, words(error))
            } else {
                set(entry.kind, .failed(words(error)))
            }
        }
    }

    /// The SHA-256, read piece by piece and not on the main actor. Nil when the
    /// file cannot be read: then there is nothing for the helper.
    private static func sum(of file: URL) async -> String? {
        await Task.detached { try? DataSum.of(file).1 }.value
    }

    /// The same bytes to the helper.
    private func give(_ item: Behind, _ file: URL) async {
        guard let helper else { return }
        var left: Behind? = item
        do {
            try await helper.install(kind: item.entry.kind, file: file)
            left = nil
        } catch HelperDataProblem.notInstalled {
            left?.why = .waiting
        } catch HelperDataProblem.refused("bad-request") where DataUpdateText.newToHelper.contains(item.entry.kind) {
            left?.why = .old
            left?.helper = helperBuild
        } catch HelperDataProblem.refused("not-newer") {
            left = nil
        } catch HelperDataProblem.refused(let code) where Self.final.contains(code) {
            left?.why = .refused
        } catch HelperDataProblem.busy {
            left?.why = .busy
        } catch {
            left?.why = .failed
        }
        keep(left, for: item.entry.kind)
        if left == nil {
            record(helperHas: item.entry)
            onInstalled?(item.entry.kind)
        }
        if let i = rows.firstIndex(where: { $0.kind == item.entry.kind }) {
            rows[i].helperNote = note(behind: item.entry.kind)
        }
    }

    private var helperBuild: String { store.string(forKey: Self.helperBuildKey) ?? "" }

    /// Whether what the helper is owed is tried again.
    private func repeats(_ item: Behind, byHand: Bool) -> Bool {
        switch item.why {
        case .refused: byHand
        case .old: item.helper != helperBuild
        case .waiting, .busy, .failed: true
        }
    }

    private var behind: [Behind] {
        get { read(Self.behindKey) }
        set { write(newValue, Self.behindKey) }
    }

    private var refused: [Refused] {
        get { read(Self.refusedKey) }
        set { write(newValue, Self.refusedKey) }
    }

    private func read<T: Decodable>(_ key: String) -> [T] {
        guard let text = store.string(forKey: key) else { return [] }
        return (try? JSONDecoder().decode([T].self, from: Data(text.utf8))) ?? []
    }

    private func write<T: Encodable>(_ list: [T], _ key: String) {
        let text = (try? JSONEncoder().encode(list)).map { String(decoding: $0, as: UTF8.self) }
        store.set(list.isEmpty ? nil : text, forKey: key)
    }

    private func keep(_ item: Behind?, for kind: String) {
        behind = behind.filter { $0.entry.kind != kind } + (item.map { [$0] } ?? [])
    }

    /// The build of this Preen: a newer one tries a refused data file again.
    private static let preenBuild = Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? ""

    private func refuse(_ entry: DataIndexEntry, _ words: String) {
        refused = refused.filter { $0.kind != entry.kind }
            + [Refused(kind: entry.kind, version: entry.version, size: entry.size, preen: Self.preenBuild, words: words)]
        set(entry.kind, .failed(words))
    }

    private static func same(_ no: Refused, _ entry: DataIndexEntry) -> Bool {
        no.kind == entry.kind && no.version == entry.version && no.size == entry.size && no.preen == preenBuild
    }

    private func note(behind kind: String) -> String? {
        switch behind.first(where: { $0.entry.kind == kind })?.why {
        case nil: nil
        case .waiting: DataUpdateText.helperWaits
        case .old: DataUpdateText.helperOld
        case .busy: DataUpdateText.helperBusy
        case .failed, .refused: DataUpdateText.helperBehind
        }
    }

    private func set(_ kind: String, _ state: DataRow.State) {
        if let i = rows.firstIndex(where: { $0.kind == kind }) { rows[i].state = state }
    }

    /// Never the words of the server, and never an error's own text.
    private func words(_ error: Error) -> String {
        switch error {
        case DataFetchProblem.tooLarge: return DataUpdateText.wrongSize
        case DataFetchProblem.notThere: return DataUpdateText.notThere
        case DataFetchProblem.tooSlow: return DataUpdateText.tooSlow
        case let p as AccountProblem:
            if p == .signedOut { onSignedOut?() }
            return AccountText.words(p)
        case EngineError.engine(let code, _): return DataUpdateText.words(code: code)
        default: return DataUpdateText.failed
        }
    }
}
