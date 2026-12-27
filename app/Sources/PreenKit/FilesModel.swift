import Foundation
import Observation

public enum FilesFilter: String, CaseIterable, Identifiable, Sendable { case all, large, old; public var id: String { rawValue } }
public enum FilesSort: String, CaseIterable, Identifiable, Sendable { case size, lastOpened, name; public var id: String { rawValue } }

/// A plan's refusal of one item, in words.
public struct FilesRefusal: Equatable, Sendable, Identifiable {
    public var id: String
    public var name: String
    public var path: String
    public var reason: String
    public var detail: String
    /// The reason in words, in the present tense: before the yes, nothing has been done yet. Never a code.
    public var text: String { FilesText.confirmReason(reason, detail: detail) }
}

/// One item that asks first, in the confirmation: its switch starts off.
public struct FilesAsk: Equatable, Sendable, Identifiable {
    public var id: String
    public var name: String
    public var path: String
    public var size: Int64
    public var goes: String
    /// The same item as the question of a clean words it, for the shared switch row.
    public var confirmation: Confirmation {
        Confirmation(itemID: id, title: name, path: path, size: size, label: "", remove: "trash")
    }
}

/// The one confirmation of a Files clean. It is built from the engine's plan
/// and never from the selection alone: what it shows is what runs.
public struct FilesConfirmation: Equatable, Sendable {
    public var plan: String
    /// The ids the plan accepted, in the order of the list.
    public var accepted: [String]
    public var summary: FilesPlanBody
    public var asks: [FilesAsk]
    public var askOn: Set<String>
    public var refused: [FilesRefusal]
    public var dryRun: Bool
    /// Set for a clean of similar photos.
    public var similar: SimilarConfirmation?

    public var title: String { FilesText.confirmTitle(items: accepted.count) }
    public var canRunAtAll: Bool { !accepted.isEmpty }
}

/// What the footer says about the ticked items: how many and how big they are
/// on disk. It never says what they free: that figure comes only from the
/// engine's plan, which counts a file with two names once and knows what
/// shares space (the confirmation shows it).
public struct FilesSelection: Equatable, Sendable {
    public var count = 0
    public var onDisk: Int64 = 0

    public var line: String {
        if count == 0 { return "Nothing selected" }
        let n = count == 1 ? "1 item selected" : "\(count.formatted()) items selected"
        return "\(n), \(SizeText.format(onDisk)) on disk"
    }
}

/// Screen logic of the Large Files module. It sends requests and keeps what
/// the engine says; it never touches a file. Files is Trash only: nothing here
/// asks for a removal other than the Trash.
@MainActor
@Observable
public final class FilesModel {
    public enum State: Equatable, Sendable {
        case start
        case scanning(items: Int, bytes: Int64)
        case list
        /// The plan is made and nothing has run: the person reads what goes to the Trash.
        case confirm(FilesConfirmation)
        case running(done: Int, total: Int, current: String, dryRun: Bool)
        case done(DoneReport)
        case needsNewScan
        case failed(message: String, logTail: [String])
        case interrupted(message: String, logTail: [String], outcomes: [ItemOutcome], dryRun: Bool)
    }

    public let id = filesModuleID
    public let title: String
    public let summary: String
    public let preferences: Preferences
    public let home: String

    public internal(set) var state: State = .start

    // The start screen.
    public private(set) var folder: String?
    public private(set) var sizeFloor = FilesText.SizeFloor.mb50
    public private(set) var age = FilesText.AgeChoice.sixMonths
    /// Why the last folder was refused, or another remark for the start screen.
    public private(set) var startMessage: String?
    /// True when the folder was refused because macOS does not let Preen read it: the start screen offers Allow Access.
    public private(set) var startNeedsAccess = false

    // The list.
    public internal(set) var items: [ItemBody] = [] {
        didSet { itemsVersion += 1; byID = Dictionary(items.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a }) }
    }
    public internal(set) var notes: [NoteBody] = []
    public internal(set) var free = FreeBody()
    public private(set) var selected: Set<String> = []
    public var filter = FilesFilter.all
    public var sort = FilesSort.size
    /// A plan of the ticked folders is asked and not yet answered.
    @ObservationIgnored var sizePlanOut = false
    /// Which list the screen shows after a scan.
    public var list = FilesList.largeOld
    /// How the rows inside one Downloads source are ordered.
    public var downloadsSort = DownloadsSort.added
    /// What the person typed in the search field over the list: a part of a name or of a path.
    public var query = ""
    public private(set) var scanFinishedAt: Date?
    public private(set) var scanLooksStalled = false
    /// A remark over the list: a plan that could not be used, a count that was refused.
    public internal(set) var listNotice: String?
    /// True after a scan that asked for duplicates finished: the Duplicates list shows what it found.
    public internal(set) var duplicatesScanned = false
    /// The copy the person chose to keep, per duplicates group. A group not named here keeps the engine's suggestion.
    var keptByGroup: [String: String] = [:]
    /// While the engine compares contents: the bytes read so far and about how many are left. Nil outside that stage.
    public internal(set) var dupRead: Int64?
    public internal(set) var dupLeft: Int64?
    /// The one duplicates group the list shows open, or none. Closed at first.
    public var openDuplicateGroup: String?
    /// The Folder sizes tree of the last scan that asked for it, in the order the engine sent it.
    public internal(set) var sizeNodes: [SizeNode] = []
    /// The volume of the measured folder, as it was at the scan; nil when the engine did not say.
    public internal(set) var sizesVolume: VolumeBody?
    /// The node ids the person ticked to move to the Trash, the question about them, and the quiet line that
    /// says what became of the last move.
    public internal(set) var sizeTicked: Set<Int> = []
    public internal(set) var sizeQuestion: SizeQuestion?
    public internal(set) var sizeNotice: String?
    /// The last finished move, item by item. It is shown while `sizeNotice` still says the same.
    public internal(set) var sizeReport: SizeReport?
    /// True after a scan that asked for folder sizes finished: the Folder sizes list shows the tree.
    public internal(set) var sizesScanned = false
    /// The folder whose list was opened from its map. The remembered choice stays, and another folder shows its map.
    var sizesListOf: Int?
    /// Counts the trees kept, so that the disk map knows a new one.
    @ObservationIgnored var sizesVersion = 0
    /// While the engine measures folders: the items and bytes counted so far. Nil outside that stage.
    public internal(set) var sizeCount: Int?
    public internal(set) var sizeBytes: Int64?
    /// The node ids from the root to the folder the Folder sizes list shows, and the trails Back and Forward return to.
    var sizeTrail: [Int] = []
    var sizeBack: [[Int]] = []
    var sizeForward: [[Int]] = []

    // Similar photos.
    public internal(set) var similarStage = SimilarStage.notStarted
    public internal(set) var similarGroups: [PictureGroup] = [] {
        didSet {
            groupIndex = [:]
            for (at, group) in similarGroups.enumerated() { for m in group.members { groupIndex[m.id] = at } }
        }
    }
    /// The place in `similarGroups` of each grouped picture, made once with the groups.
    @ObservationIgnored private(set) var groupIndex: [String: Int] = [:]
    /// True when pairs of alike pictures were dropped over the bound.
    public internal(set) var similarCapped = false
    public internal(set) var similarFailures: [PictureFailure: Int] = [:]
    public internal(set) var similarTicked: Set<String> = []
    /// False when the engine does not list the capability.
    public internal(set) var offersSimilar = true
    /// The small pictures of the rows of the current run.
    public internal(set) var thumbnails = PictureThumbnails()
    @ObservationIgnored var comparer = PictureCompare()
    @ObservationIgnored var comparing: Task<PictureResult, Error>?
    @ObservationIgnored var similarRun = 0
    @ObservationIgnored var pictureLoad = PictureThumbnails.read
    /// The groups of the plan that is being made, or nil for a plan of ticked items.
    @ObservationIgnored var planGroups: [SimilarGroup]?

    // The confirmation.
    public private(set) var typedCount = ""
    public private(set) var confirmShownAt: Date?
    public internal(set) var armingTick = 0
    /// The request that makes the plan again after a switch, while it is out. Only that request clears it.
    @ObservationIgnored private var planningFor: Int? { didSet { planningTick += 1 } }
    private var planningTick = 0
    /// True while the plan is made again after a switch.
    public var planning: Bool { _ = planningTick; return planningFor != nil }

    // After a run.
    public private(set) var notice: String?
    public private(set) var doneNote = ""
    public internal(set) var logPath: String?
    public internal(set) var engineStopped = false
    @ObservationIgnored public var onRestart: (@MainActor () async -> Void)?
    public var canRestart: Bool { onRestart != nil }
    public func restart() async { await onRestart?() }

    /// Set by the window: whether another module has a screen to show, and how to show it.
    @ObservationIgnored public var canShowModule: @MainActor (String) -> Bool = { _ in false }
    @ObservationIgnored public var onShowModule: (@MainActor (String) -> Void)?

    @ObservationIgnored let client: any EngineService
    @ObservationIgnored let now: @Sendable () -> Date
    @ObservationIgnored var session = ""
    @ObservationIgnored var generation = 0
    @ObservationIgnored var currentCallID: String?
    @ObservationIgnored var cancelRequested = false
    @ObservationIgnored var executeSent = false
    @ObservationIgnored var runOutcomes: [ItemOutcome] = []
    @ObservationIgnored private(set) var lastEventAt: Date?
    @ObservationIgnored private var dryRunSetting = true
    @ObservationIgnored private var runDry = true
    @ObservationIgnored private var itemsVersion = 0
    @ObservationIgnored private var byID: [String: ItemBody] = [:]
    @ObservationIgnored private var cache: (key: String, rows: [ItemBody])?
    @ObservationIgnored public private(set) var arrangeRuns = 0
    /// What the plan of the open confirmation was made from.
    @ObservationIgnored private var planItems: [String] = []
    @ObservationIgnored private var planRejected: [RejectedBody] = []

    /// The recent rule's window in days, sent with every scan.
    public static let recentDays = 7

    public init(title: String = FilesText.moduleName, summary: String = FilesText.moduleLine,
                client: any EngineService, now: @escaping @Sendable () -> Date = { Date() },
                preferences: Preferences = Preferences(), home: String = NSHomeDirectory()) {
        self.title = title; self.summary = summary; self.client = client; self.now = now
        self.preferences = preferences; self.home = home
        comparer.reader = PictureReader(home: home)
        pictureLoad = PictureThumbnails.read(home: home)
        thumbnails = PictureThumbnails(load: pictureLoad)
        preferences.addObserver { [weak self] in self?.developerModeChanged() }
    }

    // MARK: Dry run (developer mode only)

    public var dryRun: Bool {
        get { preferences.developerMode && dryRunSetting }
        set { if canChangeDryRun { dryRunSetting = newValue } }
    }
    public var showsDryRunSwitch: Bool { preferences.developerMode }
    public var canChangeDryRun: Bool {
        guard preferences.developerMode else { return false }
        switch state {
        case .start, .list: return true
        default: return false
        }
    }

    /// A change of developer mode closes a confirmation made under the old setting. Nothing is sent.
    private func developerModeChanged() {
        if case .confirm = state { cancelConfirmation() }
    }

    // MARK: The start screen

    public var quickFolders: [(name: String, path: String)] { FilesText.quickFolders(home: home) }

    public var canScan: Bool { state == .start && folder != nil }

    /// Chooses the folder of the next scan. Only the start screen does: a list always belongs to the folder it was scanned in.
    public func chooseFolder(_ path: String) {
        guard state == .start else { return }
        folder = path
        startMessage = nil
        startNeedsAccess = false
    }

    public func setSizeFloor(_ f: FilesText.SizeFloor) { if state == .start { sizeFloor = f } }
    public func setAge(_ a: FilesText.AgeChoice) { if state == .start || state == .list { age = a; cache = nil } }

    /// Back to the start screen, dropping the last scan. The folder and the choices stay.
    public func startOver() {
        switch state {
        case .scanning, .running: return
        case .confirm: return
        default: break
        }
        generation += 1
        resetResults()
        state = .start
    }

    private func resetResults() {
        items = []; notes = []; free = FreeBody(); selected = []; scanFinishedAt = nil; list = .largeOld
        session = ""; currentCallID = nil; cancelRequested = false; executeSent = false
        runOutcomes = []; listNotice = nil; typedCount = ""; confirmShownAt = nil; planningFor = nil; query = ""
        notice = nil; doneNote = ""; lastEventAt = nil; scanLooksStalled = false; cache = nil
        planItems = []; planRejected = []
        duplicatesScanned = false; keptByGroup = [:]; dupRead = nil; dupLeft = nil; openDuplicateGroup = nil
        sizeNodes = []; sizesVolume = nil; sizesScanned = false; sizeTicked = []; sizeQuestion = nil; sizeNotice = nil; sizeCount = nil; sizeBytes = nil; sizeTrail = []; sizeBack = []; sizeForward = []
        dropSimilar()
    }

    // MARK: Scan

    public static let stallAfter: TimeInterval = 20

    public func refreshStall() {
        guard case .scanning = state, let t = lastEventAt else {
            if scanLooksStalled { scanLooksStalled = false }
            return
        }
        let stalled = now().timeIntervalSince(t) >= Self.stallAfter
        if stalled != scanLooksStalled { scanLooksStalled = stalled }
    }

    private func noteEvent() {
        lastEventAt = now()
        if scanLooksStalled { scanLooksStalled = false }
    }

    public func scan() async { await scan(duplicates: false) }

    /// The scan of the folder. With `duplicates` the engine compares contents too; with `sizes` it measures every
    /// folder below. Those scans start from the list and their results replace the list's.
    func scan(duplicates: Bool, sizes: Bool = false, images: Bool = false) async {
        guard state == (duplicates || sizes || images ? .list : .start), let folder else { return }
        generation += 1
        let g = generation
        resetResults()
        startMessage = nil; startNeedsAccess = false
        state = .scanning(items: 0, bytes: 0)
        if images { similarStage = .listing }
        noteEvent()
        var found: [ItemBody] = []
        var nodes: [SizeNode] = []
        var bytes: Int64 = 0
        var lastShown = ContinuousClock.now
        func show() {
            guard case .scanning = state else { return }
            state = .scanning(items: found.count, bytes: bytes)
            lastShown = ContinuousClock.now
        }
        do {
            let call = images ? try await client.scanImages(folder: folder, minSize: sizeFloor.rawValue,
                                                             recentDays: Self.recentDays)
                : try await client.scanFiles(folder: folder, minSize: sizeFloor.rawValue, recentDays: Self.recentDays,
                                             duplicates: duplicates, sizes: sizes)
            guard g == generation else { return }
            currentCallID = call.id
            if cancelRequested { try? await client.cancel(call.id) }
            var finished = false
            for try await ev in call.events {
                guard g == generation else { return }
                noteEvent()
                switch ev {
                case .progress(let p):
                    if p.stage == .duplicates, let read = p.readBytes {
                        dupRead = read; dupLeft = p.readLeft
                    }
                    if p.stage == .sizes {
                        sizeCount = p.items; sizeBytes = p.bytes
                    } else if sizeCount != nil {
                        sizeCount = nil; sizeBytes = nil
                    }
                    state = .scanning(items: max(p.items, found.count), bytes: max(p.bytes, bytes))
                case .item(let e):
                    guard e.item.module == filesModuleID || e.item.module.isEmpty else { continue }
                    found.append(e.item); bytes += e.item.sizeOnDisk
                    if ContinuousClock.now - lastShown >= .milliseconds(100) { show() }
                case .node(let n):
                    nodes.append(n.node)
                case .scanDone(let d):
                    finished = true
                    if d.state == "cancelled" || cancelRequested {
                        generation += 1; resetResults(); state = .start
                    } else {
                        finishScan(d, items: found)
                        if duplicates { list = .duplicates; duplicatesScanned = true }
                        if sizes { finishSizes(nodes); sizesVolume = d.volume }
                        if images { list = .similar; similarStage = .listing }
                    }
                case .error(let e):
                    await failScan(code: e.code, message: e.message, generation: g)
                    return
                default: break
                }
            }
            guard g == generation else { return }
            if !finished { await fail(message: "Preen's helper ended the scan without an answer.", generation: g) }
            else if images, state == .list { await compareSimilar() }
        } catch {
            await handle(error, generation: g, scanning: true)
        }
    }

    private func finishScan(_ d: ScanDoneEvent, items found: [ItemBody]) {
        session = d.session
        notes = d.notes
        free = d.free
        scanFinishedAt = now()
        dupRead = nil; dupLeft = nil; sizeCount = nil; sizeBytes = nil
        items = found
        // Nothing is ticked at the start, whatever an item says.
        selected = []
        state = .list
    }

    public func cancel() async {
        if state == .list { cancelComparing(); return }
        switch state {
        case .scanning, .running: break
        default: return
        }
        guard !cancelRequested else { return }
        cancelRequested = true
        if let id = currentCallID { try? await client.cancel(id) }
    }

    public var isStopping: Bool {
        guard cancelRequested else { return false }
        switch state {
        case .scanning, .running: return true
        default: return false
        }
    }

    public var isPreparingPlan: Bool {
        if case .running = state, !executeSent { return true }
        return false
    }

    public var isBusy: Bool {
        switch state {
        case .scanning, .running, .confirm: return true
        default: return false
        }
    }

    public var isScanExpired: Bool {
        guard let t = scanFinishedAt else { return true }
        return now().timeIntervalSince(t) > enginePlanLimit
    }

    /// The longer limit, for a plan of similar photos and nothing else.
    var isSimilarScanExpired: Bool {
        guard let t = scanFinishedAt else { return true }
        return now().timeIntervalSince(t) > similarPlanLimit
    }

    // MARK: The list

    var itemsByID: [String: ItemBody] { byID }

    public func canSelect(_ item: ItemBody) -> Bool { unselectableReason(item) == nil }
    /// A listed picture goes only as part of a group that keeps one: the engine refuses it anywhere else.
    public func unselectableReason(_ item: ItemBody) -> String? {
        if let r = FilesText.unselectableReason(item) { return r }
        guard item.files.fileID != nil else { return nil }
        return inSimilarGroup(item.id) ? FilesText.similarChooseThere : FilesText.similarScanFirst
    }
    public func isSelected(_ item: ItemBody) -> Bool { selected.contains(item.id) }
    func isSelectedID(_ id: String) -> Bool { selected.contains(id) }

    /// Ticks or unticks the ids that belong to this scan. One id is one tick, whichever list shows it.
    func setSelected(_ ids: [String], on: Bool) {
        let known = itemsByID
        for id in ids where known[id] != nil {
            if on { selected.insert(id) } else { selected.remove(id) }
        }
        listNotice = nil
    }

    /// Ticks or unticks one item. There is no way to tick the whole list.
    public func toggle(_ item: ItemBody) {
        guard state == .list, canSelect(item), itemsByID[item.id] != nil else { return }
        if !selected.contains(item.id), leavesNoCopy(item) { return }
        if selected.contains(item.id) { selected.remove(item.id) } else { selected.insert(item.id) }
        listNotice = nil
    }

    /// The ticked items, in the order of the list as the engine sent them.
    public var selectedItems: [ItemBody] { items.filter { selected.contains($0.id) } }

    /// The items the open confirmation names, in the order of the plan. This is what runs, whatever the list behind shows.
    public var confirmedItems: [ItemBody] {
        guard case .confirm(let c) = state else { return [] }
        let by = itemsByID
        return c.accepted.compactMap { by[$0] }
    }

    /// How many of the items the confirmation names the list behind does not show now (a filter or the search hides them).
    public var confirmedHiddenCount: Int {
        guard case .confirm(let c) = state else { return 0 }
        let shown = Set(visibleIDs)
        return c.accepted.filter { !shown.contains($0) }.count
    }

    public var selection: FilesSelection {
        var s = FilesSelection()
        for id in selected {
            guard let it = itemsByID[id] else { continue }
            s.count += 1; s.onDisk += it.sizeOnDisk
        }
        return s
    }

    /// The items under the filter and the sort. Made once for these inputs and
    /// these items, then kept until one of them changes.
    public func arranged(filter f: FilesFilter, sort s: FilesSort, query q: String = "") -> [ItemBody] {
        let day = Int(now().timeIntervalSince1970 / 86_400)
        let key = "\(f.rawValue)|\(s.rawValue)|\(age.months)|\(itemsVersion)|\(day)|\(q)"
        if let c = cache, c.key == key { return c.rows }
        arrangeRuns += 1
        let rows = Self.arrange(largeOldItems, filter: f, sort: s, ageMonths: age.months, now: now(), query: q)
        cache = (key, rows)
        return rows
    }

    public var rows: [ItemBody] { arranged(filter: filter, sort: sort, query: query) }

    /// The ids of the rows the open list shows.
    var visibleIDs: [String] {
        switch list {
        case .downloads: downloadSources.flatMap { $0.items.map(\.id) }
        case .duplicates: shownDuplicateGroups.flatMap { $0.copies.map(\.id) }
        case .sizes: []
        case .similar: similarGroups.flatMap { $0.members.map(\.id) }
        case .largeOld: rows.map(\.id)
        }
    }

    /// How many items each filter shows, so the chips can say so.
    public func count(for f: FilesFilter) -> Int {
        let cutoff = Self.cutoff(months: age.months, now: now())
        let q = Self.cleanQuery(query)
        return largeOldItems.filter { Self.passes($0, f, cutoff: cutoff) && Self.matches($0, q) }.count
    }

    static func cutoff(months: Int, now: Date) -> Date {
        Calendar(identifier: .gregorian).date(byAdding: .month, value: -months, to: now) ?? now
    }

    /// True when the item is old: its last opening (or its last change, when no opening date is known) is before the cutoff.
    static func isOld(_ item: ItemBody, cutoff: Date) -> Bool {
        guard let d = AppList.date(item.lastUsed) else { return false }
        return d < cutoff
    }

    static func passes(_ item: ItemBody, _ f: FilesFilter, cutoff: Date) -> Bool {
        switch f {
        case .all: true
        case .large: item.sizeOnDisk >= largeLimit
        case .old: isOld(item, cutoff: cutoff)
        }
    }

    /// The Large filter shows files of 1 GB or more (decimal, as Finder counts).
    public static let largeLimit: Int64 = 1_000_000_000

    /// The words of a search, without the spaces around them.
    static func cleanQuery(_ q: String) -> String { q.trimmingCharacters(in: .whitespacesAndNewlines) }

    /// True when the item's name or its path holds the search text, ignoring case and accents. An empty search matches all.
    static func matches(_ item: ItemBody, _ q: String) -> Bool {
        if q.isEmpty { return true }
        let opts: String.CompareOptions = [.caseInsensitive, .diacriticInsensitive]
        return item.displayName.range(of: q, options: opts) != nil || item.path.range(of: q, options: opts) != nil
    }

    static func arrange(_ items: [ItemBody], filter f: FilesFilter, sort s: FilesSort, ageMonths: Int, now: Date,
                        query: String = "") -> [ItemBody] {
        let cutoff = cutoff(months: ageMonths, now: now)
        let q = cleanQuery(query)
        let shown = (f == .all && q.isEmpty) ? items : items.filter { passes($0, f, cutoff: cutoff) && matches($0, q) }
        switch s {
        case .size:
            return shown.sorted { ($0.sizeOnDisk, $1.path) > ($1.sizeOnDisk, $0.path) }
        case .name:
            return shown.map { (name: $0.displayName, item: $0) }.sorted {
                let c = $0.name.localizedStandardCompare($1.name)
                return c == .orderedSame ? $0.item.path < $1.item.path : c == .orderedAscending
            }.map(\.item)
        case .lastOpened:
            // The longest unopened first, which is what a clean-out looks for; items with no date last.
            return shown.map { (date: AppList.date($0.lastUsed), item: $0) }.sorted {
                switch ($0.date, $1.date) {
                case (nil, nil): return $0.item.path < $1.item.path
                case (nil, _): return false
                case (_, nil): return true
                case (let x?, let y?): return x == y ? $0.item.path < $1.item.path : x < y
                }
            }.map(\.item)
        }
    }

    /// The notes of the scan as lines, for the "Not Looked At" section.
    public var noteLines: [FilesText.NoteLine] {
        notes.filter { $0.rule != filesDownloadsRule && $0.rule != filesDuplicatesRule && $0.rule != filesSizesRule }.enumerated().map { FilesText.noteLine($1, index: $0) }
    }

    /// Opens the screen of the module that offers an item. Nothing is removed by it.
    public func showModule(_ id: String) {
        guard canShowModule(id) else { return }
        onShowModule?(id)
    }

    // MARK: The one confirmation

    /// How long a confirmation waits before its button works.
    public static let armAfter: TimeInterval = ModuleModel.armAfter

    public func refreshArming() { armingTick += 1 }

    public var promptIsArmed: Bool {
        _ = armingTick
        guard case .confirm = state, let t = confirmShownAt else { return false }
        return now().timeIntervalSince(t) >= Self.armAfter
    }

    /// The text of the field without the spaces around it.
    private var typedCountText: String { typedCount.trimmingCharacters(in: .whitespaces) }

    /// The number the person typed, or nil when the field holds anything but the digits 0 to 9.
    public var typedCountValue: Int? {
        let t = typedCountText
        guard !t.isEmpty, t.allSatisfy({ $0.isASCII && $0.isNumber }) else { return nil }
        return Int(t)
    }

    public func setTypedCount(_ s: String) {
        guard case .confirm = state else { return }
        typedCount = String(s.prefix(9))
    }

    /// True when the typed text is exactly the digits of the number the engine asked for, as the
    /// command line reads it: "30" arms a count of 30; "030", "3 0" and digits of another script do not.
    public var countIsRight: Bool {
        guard case .confirm(let c) = state else { return false }
        guard c.summary.countRequired else { return true }
        return typedCountText == String(c.summary.countNeeded)
    }

    /// True when the field holds an entry that cannot become the right count by typing on: it
    /// is as long as the number or longer, or it holds something other than the digits 0 to 9.
    public var countEntryIsWrong: Bool {
        guard case .confirm(let c) = state, c.summary.countRequired, !countIsRight else { return false }
        let t = typedCountText
        if t.isEmpty { return false }
        if !t.allSatisfy({ $0.isASCII && $0.isNumber }) { return true }
        return t.count >= String(c.summary.countNeeded).count
    }

    /// True when the button works: armed, something to move, no plan being made, and the right count typed.
    public var canConfirm: Bool {
        guard case .confirm(let c) = state, !planning else { return false }
        return promptIsArmed && c.canRunAtAll && countIsRight
    }

    private var askMap: [String: Bool] {
        guard case .confirm(let c) = state else { return [:] }
        return Dictionary(uniqueKeysWithValues: c.askOn.map { ($0, true) })
    }

    /// The main button of the list. It makes the plan and shows what the plan
    /// says. Nothing is moved by it.
    public func clean() async {
        guard state == .list else { return }
        let ticked = selectedItems.filter { canSelect($0) }
        guard !ticked.isEmpty else { return }
        cancelComparing()
        if isScanExpired { state = .needsNewScan; return }
        runDry = dryRun
        listNotice = nil
        typedCount = ""
        planGroups = nil
        await makeConfirmation(ids: ticked.map(\.id), on: [])
    }

    /// The start of a plan of similar photos: the same settings of this run as `clean` takes.
    func startPlan(_ groups: [SimilarGroup]) {
        runDry = dryRun
        listNotice = nil
        typedCount = ""
        planGroups = groups
    }

    /// Plans the ids with the yeses of the switches that are on, checks the plan against what was asked, and shows it.
    func makeConfirmation(ids: [String], on: Set<String>) async {
        generation += 1
        let g = generation
        let before = state
        planItems = ids
        var shownAccepted: Set<String>?
        if case .confirm(let shown) = before { planningFor = g; shownAccepted = Set(shown.accepted) } else {
            state = .running(done: 0, total: ids.count, current: "", dryRun: runDry)
            executeSent = false; cancelRequested = false; currentCallID = nil
        }
        // Only the request that set the flag clears it: a late answer of an older request must not.
        defer { if planningFor == g { planningFor = nil } }
        guard let plan = await requestPlan(ids: ids, confirmed: Dictionary(uniqueKeysWithValues: on.map { ($0, true) }),
                                           count: nil, generation: g) else { return }
        guard g == generation else { return }
        if let problem = Self.check(plan, asked: ids, on: on, byID: itemsByID) {
            await fail(message: problem, generation: g)
            return
        }
        if cancelRequested { cancelRequested = false; state = .list; return }
        let c = confirmation(from: plan, ids: ids, on: on)
        planRejected = plan.rejected
        // A count typed for one set of items never carries over to another set.
        if shownAccepted != Set(c.accepted) { typedCount = "" }
        state = .confirm(c)
        confirmShownAt = now()
        armingTick += 1
    }

    /// The plan must be one the person asked for: only ticked items, only the Trash,
    /// and an item that asks first only with its switch on.
    static func check(_ plan: PlanReadyEvent, asked ids: [String], on: Set<String>, byID: [String: ItemBody]) -> String? {
        let asked = Set(ids)
        // The engine's figures are the only ones shown. A plan that moves items and says nothing about what it frees is not used.
        if !plan.accepted.isEmpty && plan.files == nil {
            return "Preen's helper did not say what the plan frees. Nothing was moved."
        }
        if !plan.removal.isEmpty && plan.removal != Removal.trash.rawValue {
            return "Preen's helper did not make a Trash plan. Nothing was moved."
        }
        for a in plan.accepted {
            if a.action != "trash" { return "Preen's helper made a plan that does more than move to the Trash. Nothing was moved." }
            if !asked.contains(a.item) { return "Preen's helper made a plan with an item you did not tick. Nothing was moved." }
            if byID[a.item]?.risk == "never-auto", !on.contains(a.item) {
                return "Preen's helper made a plan with an item you did not switch on. Nothing was moved."
            }
        }
        return nil
    }

    private func confirmation(from plan: PlanReadyEvent, ids: [String], on: Set<String>) -> FilesConfirmation {
        let by = itemsByID
        let order = Dictionary(uniqueKeysWithValues: ids.enumerated().map { ($1, $0) })
        let accepted = plan.accepted.map(\.item).sorted { (order[$0] ?? 0) < (order[$1] ?? 0) }
        // An item that asks first and was refused only for want of its yes is a switch, not a refusal.
        var asks: [FilesAsk] = []
        var refused: [FilesRefusal] = []
        let rejected = Dictionary(plan.rejected.map { ($0.item, $0) }, uniquingKeysWith: { a, _ in a })
        for id in ids {
            // The tick of a picture is its yes: a plan of similar photos has no switches.
            guard planGroups == nil, let it = by[id], it.risk == "never-auto" else { continue }
            if let r = rejected[id], r.reason != "needs-confirmation" { continue }
            asks.append(FilesAsk(id: id, name: DisplayText.safe(it.displayName), path: it.path, size: it.sizeOnDisk,
                                 goes: FilesText.askGoes(it)))
        }
        let askIDs = Set(asks.map(\.id))
        for r in plan.rejected where !(askIDs.contains(r.item) && r.reason == "needs-confirmation") {
            let it = by[r.item]
            refused.append(FilesRefusal(id: r.item, name: DisplayText.safe(it?.displayName ?? r.item), path: it?.path ?? "",
                                        reason: planGroups == nil ? r.reason : FilesText.pictureReason(r.reason), detail: r.detail))
        }
        // `check` has refused a plan with accepted items and no Files part; an empty plan has nothing to total.
        return FilesConfirmation(plan: plan.plan, accepted: accepted, summary: plan.files ?? FilesPlanBody(), asks: asks,
                                 askOn: on, refused: refused, dryRun: runDry,
                                 similar: planGroups == nil ? nil : similarFacts(accepted: accepted))
    }

    /// Switches one item that asks first on or off. The plan is made again with the
    /// new yeses and shown again; nothing runs.
    public func setAsk(_ id: String, on: Bool) async {
        guard case .confirm(let c) = state, !planning, c.asks.contains(where: { $0.id == id }) else { return }
        var set = c.askOn
        if on { set.insert(id) } else { set.remove(id) }
        guard set != c.askOn else { return }
        await makeConfirmation(ids: planItems, on: set)
    }

    public func isAskOn(_ id: String) -> Bool {
        if case .confirm(let c) = state { return c.askOn.contains(id) }
        return false
    }

    /// The person's no. Nothing is sent and the ticks stay.
    public func cancelConfirmation() {
        guard case .confirm = state else { return }
        generation += 1
        state = .list
        typedCount = ""; confirmShownAt = nil; planningFor = nil
    }

    /// The person's yes. Only the button of the confirmation calls it.
    public func confirm() async {
        guard case .confirm(let c) = state, canConfirm else { return }
        guard dryRun == c.dryRun else { cancelConfirmation(); return }
        if planGroups == nil ? isScanExpired : isSimilarScanExpired { generation += 1; state = .needsNewScan; return }
        var planID = c.plan
        if c.summary.countRequired {
            // The count is part of the plan: the plan is made again with the number
            // the person typed, and must accept exactly what was shown.
            guard countIsRight else { return }
            let typed = c.summary.countNeeded
            generation += 1
            let g = generation
            let asked = planItems, on = c.askOn
            state = .running(done: 0, total: c.accepted.count, current: "", dryRun: c.dryRun)
            executeSent = false; cancelRequested = false; currentCallID = nil
            guard let again = await requestPlan(ids: asked, confirmed: Dictionary(uniqueKeysWithValues: on.map { ($0, true) }),
                                                count: typed, generation: g) else { return }
            guard g == generation else { return }
            // Stop pressed while the plan was made again: nothing is sent.
            if cancelRequested { cancelRequested = false; typedCount = ""; state = .list; return }
            if let problem = Self.check(again, asked: asked, on: on, byID: itemsByID) {
                await fail(message: problem, generation: g); return
            }
            guard Set(again.accepted.map(\.item)) == Set(c.accepted) else {
                listNotice = FilesText.planChanged
                state = .list; typedCount = ""
                return
            }
            planID = again.plan
        }
        generation += 1
        await execute(plan: planID, confirmation: c, generation: generation)
    }

    // MARK: Plan and run

    /// Sends one plan request and returns what came back, or nil after the state was set.
    private func requestPlan(ids: [String], confirmed: [String: Bool], count: Int?, generation g: Int) async -> PlanReadyEvent? {
        do {
            let call = if let planGroups {
                try await client.planSimilar(session: session, groups: planGroups, confirmed: confirmed, confirmedCount: count)
            } else {
                try await client.planFiles(session: session, items: ids, confirmed: confirmed, confirmedCount: count)
            }
            guard g == generation else { return nil }
            var got: PlanReadyEvent?
            for try await ev in call.events {
                guard g == generation else { return nil }
                switch ev {
                case .planReady(let p): got = p
                case .error(let e):
                    await planFailed(code: e.code, message: e.message, generation: g)
                    return nil
                default: break
                }
            }
            guard g == generation else { return nil }
            guard let got else {
                await fail(message: "Preen's helper ended the plan without an answer.", generation: g)
                return nil
            }
            return got
        } catch {
            await handle(error, generation: g, scanning: false)
            return nil
        }
    }

    private func planFailed(code: String, message: String, generation g: Int) async {
        switch code {
        case "plan-expired", "scan-expired", "unknown-session", "scan-not-finished":
            generation += 1; state = .needsNewScan
        case "too-many-items":
            generation += 1
            listNotice = "That is too many items for one clean. Tick up to 500 at a time."
            state = .list
        case "count-mismatch":
            generation += 1
            listNotice = FilesText.countWrong
            state = .list
        default:
            await fail(message: message.isEmpty ? "Preen's helper reported an error." : message, generation: g)
        }
    }

    private func execute(plan: String, confirmation c: FilesConfirmation, generation g: Int) async {
        let total = c.accepted.count
        let dry = c.dryRun
        let by = itemsByID
        state = .running(done: 0, total: total, current: "", dryRun: dry)
        executeSent = true
        runOutcomes = []
        let before = free
        // The kinds of removal: the Trash, always. Nothing here names another.
        do {
            let call = try await client.execute(plan: plan, dryRun: dry, removal: .trash, confirmedPermanent: nil)
            guard g == generation else { return }
            currentCallID = call.id
            if cancelRequested { try? await client.cancel(call.id) }
            for try await ev in call.events {
                guard g == generation else { return }
                switch ev {
                case .result(let r):
                    let path = r.path.isEmpty ? (by[r.item]?.path ?? "") : r.path
                    let reason = c.similar == nil ? r.reason : FilesText.pictureReason(r.reason)
                    runOutcomes.append(ItemOutcome(itemID: r.item, path: path, state: r.state, reason: reason, bytes: r.bytes,
                                                   trashedTo: r.trashedTo, detail: r.detail, label: "", action: r.action))
                    if r.dryRun != dry {
                        // Something may have moved, also when a dry run was asked for.
                        await interrupt(message: dry ? "A dry run was asked for, but Preen's helper reported a real run."
                                                      : "A real run was asked for, but Preen's helper reported a dry run.",
                                        dryRun: false, generation: g)
                        return
                    }
                    state = .running(done: runOutcomes.count, total: total, current: path, dryRun: dry)
                case .runDone(let d):
                    let s = d.summary
                    if s.dryRun != dry {
                        await interrupt(message: "The helper's report did not match the run that was asked for.", dryRun: dry, generation: g)
                        return
                    }
                    finishRun(d, confirmation: c, before: before, by: by)
                    return
                case .error(let e):
                    let said = e.message.isEmpty ? "Preen's helper reported an error." : e.message
                    if runOutcomes.isEmpty, ["plan-expired", "unknown-plan", "plan-used"].contains(e.code) {
                        generation += 1; state = .needsNewScan
                    } else if runOutcomes.isEmpty, e.code == "count-mismatch" {
                        generation += 1; listNotice = FilesText.countWrong; state = .list
                    } else if runOutcomes.isEmpty {
                        await fail(message: said, generation: g)
                    } else {
                        await interrupt(message: said, dryRun: dry, generation: g)
                    }
                    return
                default: break
                }
            }
            guard g == generation else { return }
            await interrupt(message: "Preen's helper ended the run without a summary.", dryRun: dry, generation: g)
        } catch {
            guard g == generation else { return }
            switch error as? EngineError {
            case .engineExited(let e)?:
                engineStopped = true
                await interrupt(message: EngineText.exitMessage(e), dryRun: dry, generation: g)
            case .helloRequired?, .notStarted?:
                await fail(message: "Preen's helper could not be reached.", generation: g)
            default:
                await interrupt(message: "The connection to Preen's helper failed.", dryRun: dry, generation: g)
            }
        }
    }

    private func finishRun(_ d: RunDoneEvent, confirmation c: FilesConfirmation, before: FreeBody, by: [String: ItemBody]) {
        let s = d.summary
        let refused = Self.refusals(c, by: by)
        var report = DoneReport(deleted: s.deleted, trashed: s.trashed, skipped: s.skipped, failed: s.failed,
                                freedBytes: s.freedBytes, trashedBytes: s.trashedBytes, dryRun: s.dryRun,
                                results: runOutcomes, rejections: refused,
                                freeBefore: d.freeBefore ?? before, freeAfter: d.freeAfter, error: d.error,
                                cancelledBeforeRun: false)
        report.leftByChoice = c.asks.filter { !c.askOn.contains($0.id) }.map {
            $0.confirmation
        }
        // After the run the report says where the space comes back, in the Done screen's own words.
        doneNote = FilesText.doneSpaceNote
        state = .done(report)
        // The ticks are spent: a second run starts from a new scan.
        selected = []
        similarTicked = []
    }

    /// What the plan left alone, as the Done screen lists it.
    private static func refusals(_ c: FilesConfirmation, by: [String: ItemBody]) -> [Rejection] {
        c.refused.map { r in
            Rejection(itemID: r.id, path: r.path, title: r.name, reason: r.reason, detail: r.detail)
        }
    }

    // MARK: Failure

    public func engineDidExit(_ exit: EngineExit) async {
        dropSimilar()
        if exit.requested { return }
        engineStopped = true
        switch state {
        case .failed, .interrupted: return
        case .done:
            notice = "This report is complete. Preen's helper stopped: restart it to scan again."
        case .running(_, _, _, let dry) where executeSent:
            generation += 1
            await interrupt(message: EngineText.exitMessage(exit), dryRun: dry, generation: generation)
        default:
            generation += 1
            await fail(message: EngineText.exitMessage(exit), generation: generation)
        }
    }

    private func failScan(code: String, message: String, generation g: Int) async {
        // The engine refuses a folder before it looks at anything: the person stays on the start screen with the reason.
        if code == "bad-request", message.lowercased().contains("folder") || message.lowercased().contains("files option") {
            generation += 1
            let refused = folder
            resetResults()
            startMessage = FilesText.folderRefusal(message, folder: refused ?? "", home: home)
            startNeedsAccess = FilesText.folderNeedsAccess(message, folder: refused ?? "", home: home)
            state = .start
            return
        }
        await fail(message: message.isEmpty ? "Preen's helper reported an error." : message, generation: g)
    }

    private func handle(_ error: Error, generation g: Int, scanning: Bool) async {
        guard g == generation else { return }
        switch error as? EngineError {
        case .engineExited(let e)?:
            engineStopped = true
            await fail(message: EngineText.exitMessage(e), generation: g)
        case .engine(let code, let m)?:
            if scanning { await failScan(code: code, message: m, generation: g) }
            else { await planFailed(code: code, message: m, generation: g) }
        case .protocolMismatch?:
            await fail(message: "This app and its helper do not match.", generation: g)
        case .some:
            await fail(message: "Preen's helper could not be reached.", generation: g)
        case nil:
            await fail(message: error.localizedDescription, generation: g)
        }
    }

    private func fail(message: String, generation g: Int) async {
        guard g == generation else { return }
        let tail = Array((await client.recentLog()).suffix(20))
        guard g == generation else { return }
        generation += 1
        planningFor = nil
        state = .failed(message: message, logTail: tail)
    }

    func interrupt(message: String, dryRun: Bool, generation g: Int) async {
        guard g == generation else { return }
        generation += 1
        let mine = generation
        planningFor = nil
        let text = dryRun
            ? "\(message) The dry run was interrupted and is not resumed. Nothing was moved. Preen's log shows what happened."
            : "\(message) The clean was interrupted and is not resumed. Some items may already be in the Trash. Preen's log shows what happened."
        let done = runOutcomes
        state = .interrupted(message: text, logTail: [], outcomes: done, dryRun: dryRun)
        if let id = currentCallID { try? await client.cancel(id) }
        let tail = Array((await client.recentLog()).suffix(20))
        if mine == generation { state = .interrupted(message: text, logTail: tail, outcomes: done, dryRun: dryRun) }
    }
}
