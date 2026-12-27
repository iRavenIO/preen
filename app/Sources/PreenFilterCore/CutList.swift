import Foundation

/// A process as the kernel names it: its number and the version of that number, which macOS never gives twice.
public struct CutProc: Hashable, Sendable {
    public var pid: Int32
    public var version: UInt32

    public init(pid: Int32, version: UInt32) {
        self.pid = pid
        self.version = version
    }
}

public enum CutState: Equatable, Sendable {
    case cut, clear, unknown
}

/// Where the list stood when a question went out.
public struct CutStamp: Equatable, Sendable {
    /// Counts the times a new process was cut.
    var epoch: UInt64 = 0
    /// Counts every list.
    var lists: UInt64 = 0
}

public let cutMaxKnown = 4096
/// All processes of one list, over its parts. The helper holds no more.
public let cutMaxProcs = 65_536

/// Which processes are cut from the network: the helper's list, and the answers to the questions about
/// processes that are not in it. No clock and no system call.
public struct CutList: Sendable {
    private var listed: Set<CutProc> = []
    private var known: [CutProc: Bool] = [:]
    /// The keys of `known`, oldest first.
    private var order: [CutProc] = []
    /// An answer asked for before a later list may be out of date.
    public private(set) var stamp = CutStamp()

    public init() {}

    public var isEmpty: Bool { listed.isEmpty }
    public var knownCount: Int { known.count }

    public func decide(_ proc: CutProc) -> CutState {
        if listed.isEmpty { return .clear }
        if listed.contains(proc) { return .cut }
        guard let cut = known[proc] else { return .unknown }
        return cut ? .cut : .clear
    }

    /// The whole list of the helper takes the place of the last one.
    public mutating func replace(_ procs: [CutProc]) {
        let new = Set(procs)
        stamp.lists &+= 1
        // A parent of a process that was clear can have been cut since, so no "clear" answer holds. A "cut"
        // answer holds only while the list has the process.
        if !new.isSubset(of: listed) {
            stamp.epoch &+= 1
            keep { $0.value ? new.contains($0.key) : false }
        } else {
            keep { $0.value ? new.contains($0.key) : true }
        }
        listed = new
        if listed.isEmpty { keep { _ in false } }
    }

    /// `asked` is `stamp` as it was when the question went out. False when the answer is out of date: a
    /// "clear" from before a new cut, or a "cut" from before the last list, which does not hold the process
    /// and so may have taken it back.
    @discardableResult
    public mutating func answer(_ proc: CutProc, cut: Bool, asked: CutStamp) -> Bool {
        if !cut, asked.epoch != stamp.epoch { return false }
        if cut, asked.lists != stamp.lists, !listed.contains(proc) { return false }
        if known.updateValue(cut, forKey: proc) == nil { order.append(proc) }
        if order.count > cutMaxKnown { known.removeValue(forKey: order.removeFirst()) }
        return true
    }

    private mutating func keep(_ holds: ((key: CutProc, value: Bool)) -> Bool) {
        known = known.filter(holds)
        order.removeAll { known[$0] == nil }
    }
}

/// Joins the parts of the helper's list. A list counts only when it is complete.
struct CutAssembly {
    enum Step: Equatable {
        case waiting
        case complete([CutProc])
        case dropped
    }

    private var revision: UInt64?
    private var next = 0
    private var procs: [CutProc] = []

    mutating func reset() {
        revision = nil
        next = 0
        procs = []
    }

    mutating func take(_ part: CutsPart) -> Step {
        // Part 0 starts a list, and one that was not finished is out of date.
        if part.part == 0 {
            reset()
            revision = part.revision
        } else if revision != part.revision || part.part != next {
            reset()
            return .dropped
        }
        guard procs.count + part.procs.count <= cutMaxProcs else {
            reset()
            return .dropped
        }
        procs += part.procs
        if part.last {
            let whole = procs
            reset()
            return .complete(whole)
        }
        next += 1
        return .waiting
    }
}
