/// The processes that are followed: the ones the helper named and every child of theirs.
struct FollowTree {
    static let maxProcesses = 65_536

    /// Each followed process with the root it came from.
    private var rootOf: [ProcKey: ProcKey] = [:]
    /// Roots that ended. Their children stay followed while the helper still names anyone.
    private var ended: Set<ProcKey> = []
    /// Each process that only forked, with the nearest process above it that the helper was told.
    private var above: [ProcKey: ProcKey] = [:]
    /// The earlier versions of living roots, each with the version it has now.
    private var earlier: [ProcKey: ProcKey] = [:]
    /// Processes that did not fit.
    private(set) var refused: UInt64 = 0

    var isEmpty: Bool { rootOf.isEmpty && ended.isEmpty }
    var count: Int { rootOf.count }

    func contains(_ key: ProcKey) -> Bool { rootOf[key] != nil }

    /// Whether the process only forked, so that the helper does not know it.
    func onlyForked(_ key: ProcKey) -> Bool { above[key] != nil }

    /// The process the helper is told of when this one does something.
    func standsFor(_ key: ProcKey) -> ProcKey { above[key] ?? key }

    /// The parent to name for a start, when the one macOS names, or the process itself, only forked.
    func above(old: ProcKey?, parent: ProcKey?) -> ProcKey? {
        old.flatMap { above[$0] } ?? parent.flatMap { above[$0] }
    }

    /// Takes the helper's list, which replaces the whole set of roots. A child stays when its root is still
    /// named or has ended; an empty list ends everything.
    mutating func replace(roots: [ProcKey]) {
        guard !roots.isEmpty else {
            rootOf = [:]
            ended = []
            above = [:]
            earlier = [:]
            return
        }
        // The helper learns of a new version later than the monitor: an old one means the process as it is now.
        let roots = roots.map { earlier[$0] ?? $0 }
        let named = Set(roots)
        rootOf = rootOf.filter { named.contains($0.value) || ended.contains($0.value) }
        for root in roots.prefix(Self.maxProcesses) {
            if rootOf[root] == nil, rootOf.count >= Self.maxProcesses { break }
            rootOf[root] = root
            above[root] = nil
        }
        above = above.filter { rootOf[$0.key] != nil }
    }

    /// Whether the process is followed, joining it by its parent when it is a child of one.
    mutating func join(_ key: ProcKey, parent: ProcKey?) -> Bool {
        if rootOf[key] != nil { return true }
        guard let parent, let root = rootOf[parent] else { return false }
        return add(key, root)
    }

    /// A process was forked. True when it is followed.
    mutating func forked(_ child: ProcKey, parent: ProcKey) -> Bool {
        if rootOf[child] != nil { return true }
        guard join(child, parent: parent) else { return false }
        above[child] = standsFor(parent)
        return true
    }

    /// A program started: the same process has a new version.
    mutating func started(old: ProcKey?, key: ProcKey, parent: ProcKey?) -> Bool {
        if let old, old != key, let root = rootOf.removeValue(forKey: old) {
            above[old] = nil
            rootOf[key] = root == old ? key : root
            if root == old {
                for (before, now) in earlier where now == old { earlier[before] = key }
                if earlier.count < Self.maxProcesses { earlier[old] = key }
                // The children name their root by its new version from now on.
                for (child, value) in rootOf where value == old { rootOf[child] = key }
            }
            return true
        }
        return join(key, parent: parent)
    }

    /// True when it was followed. Its children stay.
    mutating func exited(_ key: ProcKey) -> Bool {
        guard let root = rootOf.removeValue(forKey: key) else { return false }
        above[key] = nil
        if root == key {
            ended.insert(key)
            earlier = earlier.filter { $0.value != key }
        }
        // An ended root with no child left is forgotten.
        if ended.contains(root), !rootOf.values.contains(root) { ended.remove(root) }
        return true
    }

    private mutating func add(_ key: ProcKey, _ root: ProcKey) -> Bool {
        guard rootOf.count < Self.maxProcesses else {
            refused += 1
            return false
        }
        rootOf[key] = root
        return true
    }
}

/// The starts and ends of the last 10 seconds, in memory only, so that the children an agent started before
/// it was named are told as well.
struct FollowRing {
    static let seconds: UInt64 = 10
    static let maxFacts = 20_000
    /// The most bytes of arguments kept, of all facts together.
    static let maxArgsBytes = 16 << 20

    enum Fact {
        case exec(FollowExec)
        case forkedOff(ProcKey, parent: ProcKey)
        case exit(ProcKey, time: Int64, code: Int32)
    }

    // `head` is the oldest fact kept; what is before it is let go of at once.
    private var facts: [(at: UInt64, fact: Fact?)] = []
    private var head = 0
    private(set) var argsBytes = 0

    /// When the oldest fact kept was added.
    var oldest: UInt64? { head < facts.count ? facts[head].at : nil }

    private static func bytes(_ fact: Fact?) -> Int {
        guard case .exec(let e) = fact else { return 0 }
        return e.args.reduce(0) { $0 + $1.utf8.count }
    }

    var count: Int { facts.count - head }

    mutating func add(_ fact: Fact, now: UInt64) {
        expire(now: now)
        if count >= Self.maxFacts { drop() }
        let size = Self.bytes(fact)
        while head < facts.count, argsBytes + size > Self.maxArgsBytes { drop() }
        argsBytes += size
        facts.append((now, fact))
    }

    mutating func expire(now: UInt64) {
        let age = Self.seconds * 1_000_000_000
        while head < facts.count, now >= facts[head].at, now - facts[head].at >= age { drop() }
    }

    private mutating func drop() {
        // The arguments go now, not when the list is next shortened.
        argsBytes -= Self.bytes(facts[head].fact)
        facts[head].fact = nil
        head += 1
        if head > 1024, head > facts.count / 2 {
            facts.removeFirst(head)
            head = 0
        }
    }

    /// Takes out, in order, what `take` says is now followed.
    mutating func take(_ take: (Fact) -> Bool) -> [Fact] {
        var taken: [Fact] = []
        var kept: [(at: UInt64, fact: Fact?)] = []
        for i in head..<facts.count {
            guard let fact = facts[i].fact else { continue }
            if take(fact) {
                taken.append(fact)
                argsBytes -= Self.bytes(fact)
            } else { kept.append(facts[i]) }
        }
        facts = kept
        head = 0
        return taken
    }
}
