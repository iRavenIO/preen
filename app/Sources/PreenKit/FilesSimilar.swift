import CoreGraphics
import Foundation

// Similar photos of the Files module: the engine lists the pictures of the folder, this Mac compares them and
// the person ticks what goes. Nothing is ticked at the start and one picture of each group always stays.

/// Where the Similar photos page is.
public enum SimilarStage: Equatable, Sendable {
    case notStarted
    case listing
    case comparing(done: Int, total: Int)
    /// Every picture is measured and they are being put into groups.
    case grouping
    case result
    case empty
    case cancelled
    case failed(String)
}

/// The facts of the confirmation that only a clean of similar photos states.
public struct SimilarConfirmation: Equatable, Sendable {
    public var lines: [String]
}

extension FilesModel {
    /// The listed pictures, whatever group the engine put each in.
    public var similarItems: [ItemBody] { items.filter { $0.files.fileID != nil } }

    public func similarItem(_ id: String) -> ItemBody? { itemsByID[id] }

    /// The notes of the scan that belong to Similar photos.
    public var similarNoteLines: [FilesText.NoteLine] {
        notes.filter { $0.rule == filesSimilarRule }.enumerated().map { FilesText.similarNoteLine($1, index: $0) }
    }

    /// Scans the same folder again for pictures and then compares them. Only from the list.
    public func scanSimilar() async {
        guard state == .list, offersSimilar else { return }
        await scan(duplicates: false, images: true)
    }

    // MARK: Comparing

    func compareSimilar() async {
        let inputs = items.compactMap(PictureInput.init)
        similarRun += 1
        let run = similarRun
        guard inputs.count > 1 else { similarStage = .empty; return }
        similarStage = .comparing(done: 0, total: inputs.count)
        let compare = comparer
        let task = Task { [weak self] in
            try await compare.run(inputs, progress: { done, total in
                Task { @MainActor in self?.similarProgress(done, total, run: run) }
            }, grouping: {
                Task { @MainActor in self?.similarGroupingBegan(run: run) }
            })
        }
        comparing = task
        do {
            let result = try await task.value
            guard run == similarRun else { return }
            comparing = nil
            similarGroups = result.groups
            similarFailures = result.failures
            similarCapped = result.capped
            similarStage = result.groups.isEmpty ? .empty : .result
        } catch {
            guard run == similarRun else { return }
            comparing = nil
            similarStage = error is CancellationError ? .cancelled : .failed(error.localizedDescription)
        }
    }

    private func similarProgress(_ done: Int, _ total: Int, run: Int) {
        guard run == similarRun, case .comparing(let old, _) = similarStage, done > old else { return }
        similarStage = .comparing(done: done, total: total)
    }

    private func similarGroupingBegan(run: Int) {
        guard run == similarRun, case .comparing = similarStage else { return }
        similarStage = .grouping
    }

    /// Stops a comparison. The list stays and nothing of the run is kept.
    public func cancelComparing() {
        switch similarStage {
        case .comparing, .grouping: break
        default: return
        }
        dropSimilar()
        similarStage = .cancelled
    }

    /// Lets go of the groups and pictures, and makes any late answer of an old run count for nothing.
    func dropSimilar() {
        similarRun += 1
        comparing?.cancel(); comparing = nil
        similarStage = .notStarted
        similarGroups = []; similarFailures = [:]; similarTicked = []; planGroups = nil
        similarCapped = false
        thumbnails.drop()
        thumbnails = PictureThumbnails(load: pictureLoad)
    }

    // MARK: The choice

    /// True when another picture of the group of `id` is not ticked.
    private func leavesOne(_ id: String) -> Bool {
        guard let at = groupIndex[id] else { return false }
        return similarGroups[at].members.contains { $0.id != id && !similarTicked.contains($0.id) }
    }

    public func canTickSimilar(_ id: String) -> Bool {
        guard let item = itemsByID[id], FilesText.unselectableReason(item) == nil else { return false }
        return similarTicked.contains(id) || leavesOne(id)
    }

    /// The quiet line under a picture that cannot be ticked, or nil.
    public func similarReason(_ id: String) -> String? {
        guard let item = itemsByID[id] else { return nil }
        if let r = FilesText.unselectableReason(item) { return r }
        return canTickSimilar(id) ? nil : FilesText.similarLastOne
    }

    /// The quiet line under a picture that would also leave other devices, or nil. It says "if", because the
    /// picture that stays has it too.
    public func similarSyncLine(_ id: String) -> String? {
        switch itemsByID[id]?.files.synced {
        case "icloud", "file-provider": FilesText.similarIfRemoved
        case "unknown": FilesText.similarIfRemovedMaybe
        default: nil
        }
    }

    /// True when the picture stands in a group of the Similar photos page.
    func inSimilarGroup(_ id: String) -> Bool { similarGroups.indices.contains(groupIndex[id] ?? -1) }

    /// True for a picture that can be ticked in no list now: it was listed to be compared and is in no group.
    private func needsNewScanToTick(_ item: ItemBody) -> Bool {
        item.files.fileID != nil && !inSimilarGroup(item.id) && FilesText.unselectableReason(item) == nil
    }

    /// True when the open list holds such a picture, so that it offers the scan once.
    public var offersScanAgain: Bool {
        guard list == .largeOld || list == .downloads else { return false }
        return visibleIDs.contains { itemsByID[$0].map(needsNewScanToTick) ?? false }
    }

    /// The ordinary scan of the same folder, size and age.
    public func scanAgain() async {
        guard state == .list else { return }
        startOver()
        await scan()
    }

    public func toggleSimilar(_ id: String) {
        guard state == .list, similarStage == .result, canTickSimilar(id) else { return }
        if similarTicked.contains(id) { similarTicked.remove(id) } else { similarTicked.insert(id) }
        listNotice = nil
    }

    /// Ticks every picture of one group but the suggested one. There is no such action over all groups.
    public func selectAllButSuggested(_ group: PictureGroup) {
        guard state == .list, similarGroups.contains(group) else { return }
        similarTicked.remove(group.keep)
        for m in group.members where m.id != group.keep {
            if let item = itemsByID[m.id], FilesText.unselectableReason(item) == nil { similarTicked.insert(m.id) }
        }
        listNotice = nil
    }

    public var similarSelection: FilesSelection {
        var s = FilesSelection()
        for id in similarTicked {
            guard let it = itemsByID[id] else { continue }
            s.count += 1; s.onDisk += it.sizeOnDisk
        }
        return s
    }

    /// One entry for each group with a tick: what stays and what goes, by id.
    var similarPlanGroups: [SimilarGroup] {
        similarGroups.compactMap { group in
            let ids = group.members.map(\.id)
            let remove = ids.filter { similarTicked.contains($0) }
            guard !remove.isEmpty else { return nil }
            return SimilarGroup(keep: ids.filter { !similarTicked.contains($0) }, remove: remove)
        }
    }

    /// The main button of the page. It makes the plan and shows what the plan says. Nothing is moved by it.
    public func cleanSimilar() async {
        guard state == .list, similarStage == .result else { return }
        let groups = similarPlanGroups
        let remove = groups.flatMap(\.remove)
        // A group with nothing kept is never sent, however the ticks came to be.
        guard !remove.isEmpty, groups.allSatisfy({ !$0.keep.isEmpty }) else { return }
        let ids = groups.reduce(0) { $0 + $1.keep.count + $1.remove.count }
        guard remove.count <= filesPlanItemLimit, groups.count <= SimilarGroup.maxGroups, ids <= SimilarGroup.maxIDs else {
            listNotice = FilesText.similarTooMany
            return
        }
        if isSimilarScanExpired { state = .needsNewScan; return }
        startPlan(groups)
        await makeConfirmation(ids: remove, on: Set(remove))
    }

    /// What the confirmation says besides the plan's figures.
    func similarFacts(accepted: [String]) -> SimilarConfirmation {
        let moved = accepted.compactMap { itemsByID[$0] }
        var lines = [FilesText.similarKeepsOne, FilesText.similarTrashLine]
        let synced = moved.filter { $0.files.synced == "icloud" || $0.files.synced == "file-provider" }.count
        if synced > 0 { lines.append(FilesText.similarAlsoRemoved(synced)) }
        let unknown = moved.filter { $0.files.synced == "unknown" }.count
        if unknown > 0 { lines.append(FilesText.similarMayBeSynced(unknown)) }
        var folders: [String] = []
        for item in moved {
            let folder = FilesText.homePath((item.path as NSString).deletingLastPathComponent, home: home, limit: 60)
            if !folders.contains(folder) { folders.append(folder) }
        }
        if !folders.isEmpty { lines.append(FilesText.similarFolders(folders)) }
        if moved.contains(where: \.files.live) { lines.append(FilesText.similarLiveStays) }
        return SimilarConfirmation(lines: lines)
    }
}

/// The note rule of the engine for Similar photos, and the most items one Files plan holds.
let filesSimilarRule = "files.similar-photos"
let filesPlanItemLimit = 500

extension FilesText {
    public static let similarTitle = "Similar photos"
    public static let findSimilar = "Find Similar Photos"
    public static let similarIntro = "Preen looks for pictures that look alike in this folder. This reads every picture, so it takes a while."
    public static let similarPrivacy = "The pictures are compared on this Mac and are not sent anywhere."
    /// The least size the engine lists as a picture.
    public static let similarFloor = "50 KB"
    public static let similarUnsupported = "This version of Preen's helper cannot do this."
    public static let similarListing = "Listing the pictures"
    public static let similarNothing = "No pictures in this folder look alike."
    public static let similarCancelled = "The comparison was stopped."
    public static let similarLastOne = "One picture of each group always stays."
    public static let similarSelectOthers = "Select All but the Suggested"
    public static let suggestedMark = "Suggested to keep"
    public static let sameFileMark = "Same file"
    public static let liveMark = "Has a Live Photo film"
    public static let similarKeepsOne = "One picture of each group stays."
    public static let similarLiveStays = "A Live Photo film stays. Only the picture moves."
    public static let similarTooMany = "That is too many pictures for one clean. Tick up to 500 at a time."

    public static let similarTrashLine = "They go to the Trash, where you can put them back."
    public static let similarIfRemoved = "If you remove it, it also goes from iCloud and your other devices."
    public static let similarIfRemovedMaybe = "It may be synced. If you remove it, it may also go from your other devices."
    public static let similarGrouping = "Grouping"
    public static let similarCapped = "There are very many alike pictures here, so some groups may be missing. Pick a smaller folder."

    public static func similarAlsoRemoved(_ n: Int) -> String {
        n == 1 ? "1 picture is also removed from iCloud and your other devices. It goes to the Trash here."
               : "\(n.formatted()) pictures are also removed from iCloud and your other devices. They go to the Trash here."
    }

    public static func similarMayBeSynced(_ n: Int) -> String {
        n == 1 ? "1 picture may be synced, so it may also go from your other devices. It goes to the Trash here."
               : "\(n.formatted()) pictures may be synced, so they may also go from your other devices. They go to the Trash here."
    }

    /// The mark of a picture with a twin. The sets are numbered only when a group holds more than one.
    public static func sameFileMark(_ member: PictureMember, in group: PictureGroup) -> String {
        group.members.contains { $0.sameSet > 1 } ? "\(sameFileMark) \(member.sameSet)" : sameFileMark
    }

    public static func similarFolders(_ folders: [String]) -> String {
        let shown = folders.prefix(3).joined(separator: ", ")
        let more = folders.count > 3 ? " and \(count(folders.count - 3, "more folder", "more folders"))" : ""
        return "From \(shown)\(more)."
    }

    public static func similarComparing(done: Int, total: Int) -> String {
        "Comparing \(done.formatted()) of \(total.formatted())"
    }

    static func similarNoteLine(_ n: NoteBody, index: Int) -> NoteLine {
        let detail = DisplayText.safe(n.detail)
        return NoteLine(id: "sim\(index):\(n.reason):\(n.path)", title: similarTitle,
                        text: detail.isEmpty ? "Some pictures were not listed." : ResultText.sentence(fromDetail: detail))
    }

    /// What happened to a picture, after "N pictures".
    public static func pictureFailure(_ f: PictureFailure) -> String {
        switch f {
        case .notOpened: "could not be opened"
        case .link: "turned into a link"
        case .notAFile: "stopped being a plain file"
        case .moved: "moved behind a link"
        case .changed: "changed since the scan"
        case .cloudOnly: "stayed in iCloud"
        case .tooLarge: "had more than 200 MB"
        case .unreadable: "could not be read as a picture"
        case .tooManyPixels: "had too many pixels"
        case .noPrint: "could not be measured"
        case .timedOut: "took too long"
        }
    }

    /// The pictures that were not compared: those only in iCloud on a line of their own.
    public static func similarFailureLines(_ failures: [PictureFailure: Int]) -> [String] {
        var lines: [String] = []
        let other = PictureFailure.allCases.filter { $0 != .cloudOnly && (failures[$0] ?? 0) > 0 }
        let total = other.reduce(0) { $0 + failures[$1]! }
        if total > 0 {
            let why = other.map { "\(failures[$0]!.formatted()) \(pictureFailure($0))" }.joined(separator: ", ")
            lines.append("\(count(total, "picture", "pictures")) could not be compared: \(why).")
        }
        if let cloud = failures[.cloudOnly], cloud > 0 {
            lines.append("\(count(cloud, "picture is", "pictures are")) only in iCloud, so not compared. Nothing was downloaded.")
        }
        return lines
    }
}

/// The small pictures of the rows. They are made only through `PictureReader`, a few at a time, and are kept in
/// memory up to a fixed size. Nothing is written anywhere.
@MainActor
@Observable
public final class PictureThumbnails {
    public static let byteLimit = 64 << 20
    static let atOnce = 2
    /// The same bound on threads left behind as the comparison has.
    static let maxLeftBehind = 4

    public typealias Load = @Sendable (PictureInput) -> CGImage?

    private var images: [String: CGImage] = [:]
    private var failed: Set<String> = []
    /// Oldest use first.
    @ObservationIgnored private var order: [String] = []
    @ObservationIgnored private var waiting: [PictureInput] = []
    @ObservationIgnored private(set) var running: Set<String> = []
    @ObservationIgnored private(set) var bytes = 0
    @ObservationIgnored private var dropped = false
    @ObservationIgnored private let limit: Int
    @ObservationIgnored private let load: Load
    @ObservationIgnored private let timeLimit: Duration
    @ObservationIgnored private let stragglers: PictureStragglers

    public convenience init(limit: Int = PictureThumbnails.byteLimit, load: @escaping Load = PictureThumbnails.read) {
        self.init(limit: limit, timeLimit: .seconds(10), stragglers: .shared, load: load)
    }

    init(limit: Int = PictureThumbnails.byteLimit, timeLimit: Duration, stragglers: PictureStragglers,
         load: @escaping Load) {
        self.limit = limit
        self.load = load
        self.timeLimit = timeLimit
        self.stragglers = stragglers
    }

    /// The same checks as the comparison: the open file must still be the listed one.
    nonisolated public static let read: Load = read(home: NSHomeDirectory())

    nonisolated static func read(home: String) -> Load {
        { input in
            autoreleasepool {
                let reader = PictureReader(home: home)
                guard let data = try? reader.read(path: input.path, identity: input.identity) else { return nil }
                return (try? reader.decode(data))?.image
            }
        }
    }

    public func image(_ id: String) -> CGImage? { images[id] }
    public func cannotShow(_ id: String) -> Bool { failed.contains(id) }
    var held: Int { images.count }
    var isIdle: Bool { running.isEmpty && waiting.isEmpty }

    /// A row came into view.
    public func want(_ input: PictureInput) {
        guard !dropped, !failed.contains(input.id), !running.contains(input.id) else { return }
        if images[input.id] != nil {
            order.removeAll { $0 == input.id }; order.append(input.id)
            return
        }
        waiting.removeAll { $0.id == input.id }
        waiting.append(input)
        pump()
    }

    /// The newest wish first: it is the row on screen.
    private func pump() {
        while running.count < Self.atOnce, let input = waiting.popLast() {
            // With too many threads stuck, no more are started. The wish is dropped, not marked as failed: the row
            // asks again when it comes back into view.
            guard stragglers.left <= Self.maxLeftBehind else { continue }
            running.insert(input.id)
            let load = self.load, timeLimit = self.timeLimit, stragglers = self.stragglers
            Task.detached(priority: .utility) { [weak self] in
                let answer = await pictureThread(limit: timeLimit, stragglers: stragglers) { load(input) }
                await self?.finish(input.id, (try? answer.get()) ?? nil)
            }
        }
    }

    private func finish(_ id: String, _ image: CGImage?) {
        running.remove(id)
        guard !dropped else { return }
        if let image {
            images[id] = image
            order.append(id)
            bytes += image.bytesPerRow * image.height
            while bytes > limit, let old = order.first {
                order.removeFirst()
                if let gone = images.removeValue(forKey: old) { bytes -= gone.bytesPerRow * gone.height }
            }
        } else {
            failed.insert(id)
        }
        pump()
    }

    /// The run is over: nothing more is made and nothing is kept.
    public func drop() {
        dropped = true
        images = [:]; failed = []; order = []; waiting = []; bytes = 0
    }
}
