import Accelerate
import CoreGraphics
import CryptoKit
import Foundation

/// One listed picture to compare.
public struct PictureInput: Sendable, Equatable {
    public var id: String
    public var path: String
    public var identity: PictureFileID
    public var shot: String
    public var modified: Date?

    public init(id: String, path: String, identity: PictureFileID, shot: String = "", modified: Date? = nil) {
        self.id = id; self.path = path; self.identity = identity; self.shot = shot; self.modified = modified
    }
    /// Nil for an item that is not a picture of Similar photos.
    public init?(_ item: ItemBody) {
        guard let identity = item.files.fileID else { return nil }
        self.init(id: item.id, path: item.path, identity: identity, shot: item.files.shot,
                  modified: AppList.date(item.files.modified))
    }
}

/// What was learned from one picture. The picture itself is let go.
public struct PicturePrinted: Sendable, Equatable {
    public var input: PictureInput
    public var pixelWidth: Int
    public var pixelHeight: Int
    public var vector: [Float]
    /// SHA-256 of the bytes that were read.
    public var digest: Data

    public init(input: PictureInput, pixelWidth: Int, pixelHeight: Int, vector: [Float], digest: Data) {
        self.input = input; self.pixelWidth = pixelWidth; self.pixelHeight = pixelHeight
        self.vector = vector; self.digest = digest
    }
}

/// Pictures that are each similar to all others in the group.
public struct PictureGroup: Sendable, Equatable {
    /// The suggested one first, then by the same order of choice.
    public var members: [PictureMember]
    /// The id to suggest keeping.
    public var keep: String { members[0].id }
}

public struct PictureMember: Sendable, Equatable {
    public var id: String
    public var pixelWidth: Int
    public var pixelHeight: Int
    /// Another picture of the group has the same bytes.
    public var sameFile: Bool
    /// Which set of equal files of the group it is in, from 1 in the order of the members. 0 without a twin.
    public var sameSet = 0
}

public struct PictureResult: Sendable, Equatable {
    public var groups: [PictureGroup]
    public var compared: Int
    /// How many pictures could not be compared, by reason. A reason with none is absent.
    public var failures: [PictureFailure: Int]
    /// There were more near pairs than are kept, so a group may be missing.
    public var capped = false
    public var notCompared: Int { failures.values.reduce(0, +) }
}

public struct PictureCompareError: Error, Equatable, LocalizedError {
    public var errorDescription: String? {
        "Too many pictures did not finish reading, so the comparison was stopped."
    }
}

/// The threads that were given up on and have not ended. A thread cannot be stopped, so their number is bounded.
final class PictureStragglers: @unchecked Sendable {
    static let shared = PictureStragglers()
    private let lock = NSLock()
    private var count = 0
    var left: Int { lock.withLock { count } }
    func add(_ n: Int) { lock.withLock { count += n } }
}

/// One answer for one file: from its thread, from the clock or from a cancel, whichever comes first.
private final class PictureSlot<Value: Sendable>: @unchecked Sendable {
    private let lock = NSLock()
    private var waiting: CheckedContinuation<Result<Value, Error>, Never>?
    private var answer: Result<Value, Error>?
    private var given = false
    private var abandoned = false
    private let stragglers: PictureStragglers

    init(_ stragglers: PictureStragglers) { self.stragglers = stragglers }

    func wait(_ c: CheckedContinuation<Result<Value, Error>, Never>) {
        let ready: Result<Value, Error>? = lock.withLock {
            if let answer { return answer }
            waiting = c
            return nil
        }
        if let ready { c.resume(returning: ready) }
    }

    /// The thread is done.
    func finish(_ r: Result<Value, Error>) {
        let c: CheckedContinuation<Result<Value, Error>, Never>? = lock.withLock {
            if abandoned { stragglers.add(-1); return nil }
            return take(r)
        }
        c?.resume(returning: r)
    }

    /// The clock or a cancel: the thread is left behind.
    func abandon(_ error: Error) {
        let r = Result<Value, Error>.failure(error)
        let c: CheckedContinuation<Result<Value, Error>, Never>? = lock.withLock {
            guard !given else { return nil }
            abandoned = true
            stragglers.add(1)
            return take(r)
        }
        c?.resume(returning: r)
    }

    private func take(_ r: Result<Value, Error>) -> CheckedContinuation<Result<Value, Error>, Never>? {
        given = true
        answer = r
        defer { waiting = nil }
        return waiting
    }
}

/// Runs `work` on a thread of its own and waits for it no longer than the limit. A thread that is given up on
/// is counted until it ends. A cancel of the calling task gives up at once.
func pictureThread<Value: Sendable>(limit: Duration, stragglers: PictureStragglers,
                                    _ work: @escaping @Sendable () throws -> Value) async -> Result<Value, Error> {
    let slot = PictureSlot<Value>(stragglers)
    let thread = Thread { slot.finish(Result { try autoreleasepool(invoking: work) }) }
    thread.qualityOfService = .utility
    let clock = Task {
        try await Task.sleep(for: limit)
        slot.abandon(PictureFailure.timedOut)
    }
    defer { clock.cancel() }
    return await withTaskCancellationHandler {
        thread.start()
        return await withCheckedContinuation { slot.wait($0) }
    } onCancel: {
        slot.abandon(CancellationError())
    }
}

/// Two units within the threshold. The order is the distance, then the places in the list by path.
private struct PicturePair: Comparable {
    var distance: Float
    var first: Int32
    var second: Int32
    static func < (a: PicturePair, b: PicturePair) -> Bool {
        (a.distance, a.first, a.second) < (b.distance, b.first, b.second)
    }
}

/// The closest pairs, never many more than `most` in memory.
private struct PicturePairs {
    let most: Int
    private var kept: [PicturePair] = []
    private var bound: PicturePair?

    init(most: Int) { self.most = max(1, most) }

    /// True once a pair was dropped. Known after `closestFirst`.
    var dropped: Bool { bound != nil }

    mutating func add(_ p: PicturePair) {
        if let bound, !(p < bound) { return }
        kept.append(p)
        if kept.count >= 2 * most { trim() }
    }

    private mutating func trim() {
        kept.sort()
        guard kept.count > most else { return }
        bound = kept[most]
        kept.removeSubrange(most...)
    }

    mutating func closestFirst() -> [PicturePair] {
        trim()
        return kept
    }
}

/// Compares the listed pictures on this Mac, one file at a time. Numbers and pictures stay in memory.
public struct PictureCompare: Sendable {
    /// Two pictures at most this far apart are similar. Set with drawn pictures (see the tests): changed copies
    /// of one scene are mostly within it, and the closest two different scenes were 0.53 apart. Pictures of pure
    /// noise are the exception, about 0.1 apart: texture without a subject looks alike to the print.
    public static let threshold: Float = 0.35

    var reader = PictureReader()
    var printing: any PicturePrinting
    var timeLimit: Duration = .seconds(10)
    var maxLeftBehind = 4
    var threshold = PictureCompare.threshold
    var stragglers = PictureStragglers.shared
    var maxPairs = PictureCompare.maxPairs

    /// The most near pairs that are kept to be joined, the closest ones. Over it the farther pairs are dropped:
    /// a group may then be missed, and no wrong one is made, since every join is measured in full.
    public static let maxPairs = 2_000_000

    public init(printing: any PicturePrinting = VisionPicturePrint()) { self.printing = printing }

    /// `progress` is told after each file and `grouping` once, before the pictures are put into groups. A cancel of the calling task ends the run at once.
    public func run(_ inputs: [PictureInput],
                    progress: @escaping @Sendable (_ done: Int, _ total: Int) -> Void = { _, _ in },
                    grouping: @escaping @Sendable () -> Void = {}) async throws -> PictureResult {
        let work = Task.detached(priority: .utility) { try await compare(inputs, progress: progress, grouping: grouping) }
        return try await withTaskCancellationHandler { try await work.value } onCancel: { work.cancel() }
    }

    private func compare(_ inputs: [PictureInput], progress: @Sendable (Int, Int) -> Void,
                         grouping: @Sendable () -> Void) async throws -> PictureResult {
        var printed: [PicturePrinted] = []
        var failures: [PictureFailure: Int] = [:]
        for (i, input) in inputs.enumerated() {
            try Task.checkCancellation()
            guard stragglers.left <= maxLeftBehind else { throw PictureCompareError() }
            switch await one(input) {
            case .success(let p): printed.append(p)
            case .failure(let e):
                try Task.checkCancellation()
                failures[e as? PictureFailure ?? .noPrint, default: 0] += 1
            }
            progress(i + 1, inputs.count)
        }
        guard stragglers.left <= maxLeftBehind else { throw PictureCompareError() }
        grouping()
        let joined = try Self.join(printed, threshold: threshold, maxPairs: maxPairs)
        try Task.checkCancellation()
        return PictureResult(groups: joined.groups, compared: printed.count, failures: failures, capped: joined.capped)
    }

    /// Reads, decodes and prints one file on a thread of its own, within the time limit.
    private func one(_ input: PictureInput) async -> Result<PicturePrinted, Error> {
        let reader = self.reader, printing = self.printing
        return await pictureThread(limit: timeLimit, stragglers: stragglers) {
            let data = try reader.read(path: input.path, identity: input.identity)
            let picture = try reader.decode(data)
            return PicturePrinted(input: input, pixelWidth: picture.pixelWidth, pixelHeight: picture.pixelHeight,
                                  vector: try printing.vector(of: picture.image),
                                  digest: Data(SHA256.hash(data: data)))
        }
    }

    // MARK: Groups

    /// The order of choice: most pixels, then the largest file, then the newest, then the path.
    static func better(_ a: PicturePrinted, _ b: PicturePrinted) -> Bool {
        let pa = a.pixelWidth * a.pixelHeight, pb = b.pixelWidth * b.pixelHeight
        if pa != pb { return pa > pb }
        if a.input.identity.size != b.input.identity.size { return a.input.identity.size > b.input.identity.size }
        let da = a.input.modified ?? .distantPast, db = b.input.modified ?? .distantPast
        if da != db { return da > db }
        return before(a, b)
    }

    private static func before(_ a: PicturePrinted, _ b: PicturePrinted) -> Bool {
        if a.input.path != b.input.path { return a.input.path.utf8.lexicographicallyPrecedes(b.input.path.utf8) }
        return a.input.id < b.input.id
    }

    /// Tells, for each row in turn, which earlier rows are within the limit, with their squared distance. The
    /// products of many rows are made at once, so that 20000 pictures take seconds. Parts of the result with
    /// nothing near are passed over, and each pair that may be near is measured again on its own.
    private static func nearPairs(_ block: [Float], rows: Int, length: Int, limit: Float,
                                  each: (Int, [(Int, Float)]) -> Void) throws {
        let batch = 32, step = 128
        var norms = [Float](repeating: 0, count: rows)
        var turned = [Float](repeating: 0, count: length * batch)
        var products = [Float](repeating: 0, count: rows * batch)
        var far = [Float](repeating: 0, count: rows)
        try block.withUnsafeBufferPointer { all in
            let base = all.baseAddress!
            for r in 0..<rows { vDSP_svesq(base + r * length, 1, &norms[r], vDSP_Length(length)) }
            for first in stride(from: 0, to: rows, by: batch) {
                try Task.checkCancellation()
                let n = min(batch, rows - first), m = first + n
                vDSP_mtrans(base + first * length, 1, &turned, 1, vDSP_Length(length), vDSP_Length(n))
                vDSP_mmul(base, 1, turned, 1, &products, 1, vDSP_Length(m), vDSP_Length(n), vDSP_Length(length))
                for column in 0..<n {
                    let u = first + column
                    var near: [(Int, Float)] = []
                    if u > 0 {
                        var scale: Float = -2, own = norms[u]
                        // Rounding in the products must not lose a pair, so the first look is wider.
                        let wide = limit + 1e-4 * (1 + 2 * own)
                        products.withUnsafeBufferPointer {
                            vDSP_vsma($0.baseAddress! + column, n, &scale, norms, 1, &far, 1, vDSP_Length(u))
                        }
                        far.withUnsafeMutableBufferPointer { f in
                            let p = f.baseAddress!
                            vDSP_vsadd(p, 1, &own, p, 1, vDSP_Length(u))
                            for start in stride(from: 0, to: u, by: step) {
                                let count = min(step, u - start)
                                var least: Float = 0
                                vDSP_minv(p + start, 1, &least, vDSP_Length(count))
                                if least > wide { continue }
                                for v in start..<(start + count) where p[v] <= wide {
                                    var exact: Float = 0
                                    vDSP_distancesq(base + u * length, 1, base + v * length, 1, &exact, vDSP_Length(length))
                                    if exact <= limit { near.append((v, exact)) }
                                }
                            }
                        }
                    }
                    each(u, near)
                }
            }
        }
    }

    /// The closest pairs are joined first, ties by path. Two groups become one only when every picture of one is
    /// within the threshold of every picture of the other, so a chain of small changes does not join two scenes.
    /// The order of the input does not matter. Equal files go together first. Two pictures of one shot are never
    /// in one group.
    static func groups(_ unordered: [PicturePrinted], threshold: Float,
                       maxPairs: Int = PictureCompare.maxPairs) throws -> [PictureGroup] {
        try join(unordered, threshold: threshold, maxPairs: maxPairs).groups
    }

    /// The groups, and whether pairs were dropped over the bound.
    static func join(_ unordered: [PicturePrinted], threshold: Float,
                     maxPairs: Int) throws -> (groups: [PictureGroup], capped: Bool) {
        let pictures = unordered.sorted(by: before)
        guard let length = pictures.first?.vector.count, length > 0 else { return ([], false) }
        let usable = pictures.filter { $0.vector.count == length }

        // Equal files are one unit: they are at no distance from each other.
        var units: [[Int]] = []
        var byDigest: [Data: [Int]] = [:]
        for (i, p) in usable.enumerated() {
            let found = byDigest[p.digest, default: []].first { u in
                p.input.shot.isEmpty || !units[u].contains { usable[$0].input.shot == p.input.shot }
            }
            if let u = found { units[u].append(i) } else { byDigest[p.digest, default: []].append(units.count); units.append([i]) }
        }

        // All numbers in one block, one row for each unit.
        var block = [Float]()
        block.reserveCapacity(units.count * length)
        for u in units { block.append(contentsOf: usable[u[0]].vector) }

        let limit = threshold * threshold
        var pairs = PicturePairs(most: maxPairs)
        try nearPairs(block, rows: units.count, length: length, limit: limit) { u, near in
            for (v, d) in near { pairs.add(PicturePair(distance: d, first: Int32(v), second: Int32(u))) }
        }

        var clusters = units.indices.map { [$0] }
        var clusterOf = Array(units.indices)
        var shots = units.map { u in Set(u.compactMap { usable[$0].input.shot.isEmpty ? nil : usable[$0].input.shot }) }
        try block.withUnsafeBufferPointer { all in
            let base = all.baseAddress!
            func near(_ a: Int, _ b: Int) -> Bool {
                var d: Float = 0
                vDSP_distancesq(base + a * length, 1, base + b * length, 1, &d, vDSP_Length(length))
                return d <= limit
            }
            // Two clusters that could not be joined never can be: they only grow. So each two are measured once.
            var apart = Set<UInt64>()
            for (n, pair) in pairs.closestFirst().enumerated() {
                if n % 4096 == 0 { try Task.checkCancellation() }
                let a = clusterOf[Int(pair.first)], b = clusterOf[Int(pair.second)]
                guard a != b, shots[a].isDisjoint(with: shots[b]) else { continue }
                let both = UInt64(min(a, b)) << 32 | UInt64(max(a, b))
                if apart.contains(both) { continue }
                guard clusters[a].allSatisfy({ x in clusters[b].allSatisfy { near(x, $0) } }) else {
                    apart.insert(both)
                    continue
                }
                for x in clusters[b] { clusterOf[x] = a }
                clusters[a] += clusters[b]
                clusters[b] = []
                shots[a].formUnion(shots[b])
            }
        }

        let groups = clusters.compactMap { cluster -> PictureGroup? in
            let ids = cluster.flatMap { units[$0] }
            guard ids.count > 1 else { return nil }
            var copies: [Data: Int] = [:]
            for i in ids { copies[usable[i].digest, default: 0] += 1 }
            var sets: [Data: Int] = [:]
            let members = ids.map { usable[$0] }.sorted(by: better).map { p in
                let same = copies[p.digest]! > 1
                if same, sets[p.digest] == nil { sets[p.digest] = sets.count + 1 }
                return PictureMember(id: p.input.id, pixelWidth: p.pixelWidth, pixelHeight: p.pixelHeight,
                                     sameFile: same, sameSet: sets[p.digest] ?? 0)
            }
            return PictureGroup(members: members)
        }
        return (groups, pairs.dropped)
    }
}
