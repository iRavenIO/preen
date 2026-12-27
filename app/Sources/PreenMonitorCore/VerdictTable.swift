/// The most paths held for one file.
public let heldPathsPerFile = 64

/// The verdicts held in memory. A denied value is the family name.
public struct VerdictTable: Sendable {
    public private(set) var rulesVersion: UInt64
    public let cleanLimit: Int
    public private(set) var deniedFiles: [FileIdentity: String] = [:]
    public private(set) var deniedCDHashes: [String: String] = [:]
    public private(set) var deniedTeams: [String: String] = [:]
    public private(set) var keptFiles: Set<FileIdentity> = []

    // Denied and not kept, by the file on disk, whatever its size or change time.
    private struct Node: Hashable, Sendable {
        var device: Int64
        var inode: UInt64
    }
    private var held: [Node: Set<FileIdentity>] = [:]
    private var paths: [Node: Set<String>] = [:]
    // For each path of a held file, the number of held files that have it.
    private var shown: [String: Int] = [:]
    // Paths that may have come or gone since `takeHeldChanges`.
    private var touched: Set<String> = []
    private var unheld: UInt64 = 0

    // Each clean file maps to the number of its live entry in `order`.
    // Entries of removed files stay in `order` until skipped or compacted.
    private var clean: [FileIdentity: UInt64] = [:]
    private var order: [(file: FileIdentity, number: UInt64)] = []
    private var head = 0
    private var nextNumber: UInt64 = 0

    public init(rulesVersion: UInt64, cleanLimit: Int = 50_000) {
        self.rulesVersion = rulesVersion
        self.cleanLimit = max(0, cleanLimit)
    }

    public var cleanCount: Int { clean.count }

    public func isClean(_ file: FileIdentity) -> Bool { clean[file] != nil }

    /// A verdict made with other rules is ignored.
    public mutating func markClean(_ file: FileIdentity, rulesVersion: UInt64) {
        guard rulesVersion == self.rulesVersion, cleanLimit > 0, clean[file] == nil else { return }
        if clean.count >= cleanLimit { dropOldest() }
        clean[file] = nextNumber
        order.append((file, nextNumber))
        nextNumber += 1
        compactIfNeeded()
    }

    public mutating func deny(file: FileIdentity, family: String, path: String? = nil) {
        deniedFiles[file] = family
        let node = Node(device: file.device, inode: file.inode)
        if !keptFiles.contains(file) {
            if held[node] == nil { count(paths[node] ?? [], 1) }
            held[node, default: []].insert(file)
        }
        if let path { add(path, to: node) }
        removeClean(file)
    }

    public mutating func deny(cdhash: String, family: String) {
        guard !cdhash.isEmpty else { return }
        deniedCDHashes[cdhash] = family
    }

    public mutating func deny(team: String, family: String) {
        guard !team.isEmpty else { return }
        deniedTeams[team] = family
    }

    /// The helper holds this version: an earlier Keep of the file ends.
    public mutating func hold(file: FileIdentity, family: String, path: String? = nil) {
        let node = Node(device: file.device, inode: file.inode)
        keptFiles = keptFiles.filter { Node(device: $0.device, inode: $0.inode) != node }
        deny(file: file, family: family, path: path)
    }

    /// The helper released this version: it starts and opens whatever its team
    /// or hash.
    public mutating func release(_ file: FileIdentity) { keep(file) }

    /// The helper's table takes the place of all but the clean marks, and of
    /// those too when the rules differ.
    public mutating func replaceAll(
        rulesVersion: UInt64, teams: [String: String], cdhashes: [String: String], held files: [HeldFile],
        kept: [FileIdentity]
    ) {
        setRulesVersion(rulesVersion)
        deniedFiles = [:]
        deniedTeams = [:]
        deniedCDHashes = [:]
        touched.formUnion(shown.keys)
        shown = [:]
        held = [:]
        // The paths seen here stay: the helper's table does not know every name a file has.
        let seen = paths
        paths = [:]
        keptFiles = Set(kept)
        for (team, family) in teams { deny(team: team, family: family) }
        for (cdhash, family) in cdhashes { deny(cdhash: cdhash, family: family) }
        for item in files { deny(file: item.file, family: item.family, path: item.path) }
        for (node, old) in seen where held[node] != nil {
            for path in old.sorted() { add(path, to: node) }
        }
    }

    /// Takes the clean mark only: a deny and a Keep stay.
    public mutating func unmarkClean(_ file: FileIdentity) { removeClean(file) }

    /// A held file was seen at another path: that path is held too, in place of `old` when it has moved.
    public mutating func notePath(_ path: String, of file: FileIdentity, from old: String? = nil) {
        let node = Node(device: file.device, inode: file.inode)
        guard held[node] != nil else { return }
        if let old { take(old, from: node) }
        add(path, to: node)
    }

    /// A folder moved: every path below it moves with it.
    public mutating func folderMoved(from old: String, to new: String) {
        let prefix = (old + "/").utf8
        for (node, known) in paths {
            for path in known where path.utf8.starts(with: prefix) {
                take(path, from: node)
                add(new + "/" + String(decoding: path.utf8.dropFirst(prefix.count), as: UTF8.self), to: node)
            }
        }
    }

    /// A name of a file was removed. The file stays held while it has another.
    public mutating func removeName(of file: FileIdentity, path: String?, links: UInt64) {
        guard links > 1 else { return forget(file) }
        if let path { take(path, from: Node(device: file.device, inode: file.inode)) }
        removeClean(file)
    }

    public var heldPaths: Set<String> { Set(shown.keys) }

    /// What to add to and take from `told`, the paths as last told. It looks only at what changed.
    public mutating func takeHeldChanges(_ told: inout Set<String>) -> (add: [String], remove: [String]) {
        var add: [String] = []
        var remove: [String] = []
        for path in touched {
            if shown[path] != nil {
                if told.insert(path).inserted { add.append(path) }
            } else if told.remove(path) != nil {
                remove.append(path)
            }
        }
        touched = []
        return (add.sorted(), remove.sorted())
    }

    /// Everything held counts as changed, for a new listener.
    public mutating func tellAll() { touched = Set(shown.keys) }

    /// The paths that found no room since the last call.
    public mutating func takeUnheld() -> UInt64 {
        defer { unheld = 0 }
        return unheld
    }

    private mutating func add(_ path: String, to node: Node) {
        if paths[node]?.contains(path) == true { return }
        guard paths[node]?.count ?? 0 < heldPathsPerFile else {
            unheld += 1
            return
        }
        paths[node, default: []].insert(path)
        if held[node] != nil { count([path], 1) }
    }

    private mutating func take(_ path: String, from node: Node) {
        guard paths[node]?.remove(path) != nil else { return }
        if held[node] != nil { count([path], -1) }
    }

    private mutating func count(_ changed: Set<String>, _ by: Int) {
        for path in changed {
            let number = (shown[path] ?? 0) + by
            shown[path] = number > 0 ? number : nil
            touched.insert(path)
        }
    }

    /// The family of a held file, nil when it is not held.
    public func heldFamily(device: Int64, inode: UInt64) -> String? {
        held[Node(device: device, inode: inode)]?.lazy.compactMap { deniedFiles[$0] }.first
    }

    public mutating func keep(_ file: FileIdentity) {
        keptFiles.insert(file)
        unhold(file)
    }

    public mutating func forget(_ file: FileIdentity) {
        deniedFiles[file] = nil
        keptFiles.remove(file)
        unhold(file)
        let node = Node(device: file.device, inode: file.inode)
        if held[node] == nil { paths[node] = nil }
        removeClean(file)
    }

    /// True when the file on disk has a denied version that is not kept.
    public func isHeld(device: Int64, inode: UInt64) -> Bool {
        held[Node(device: device, inode: inode)] != nil
    }

    public mutating func setRulesVersion(_ version: UInt64) {
        guard version != rulesVersion else { return }
        rulesVersion = version
        clean = [:]
        order = []
        head = 0
    }

    private mutating func unhold(_ file: FileIdentity) {
        let node = Node(device: file.device, inode: file.inode)
        held[node]?.remove(file)
        if held[node]?.isEmpty == true {
            held[node] = nil
            count(paths[node] ?? [], -1)
        }
    }

    private mutating func removeClean(_ file: FileIdentity) {
        clean[file] = nil
        compactIfNeeded()
    }

    private mutating func dropOldest() {
        while head < order.count {
            let entry = order[head]
            head += 1
            if clean[entry.file] == entry.number {
                clean[entry.file] = nil
                return
            }
        }
    }

    // Runs only after the dead entries outnumber the live ones, so the cost
    // per change stays constant on average.
    private mutating func compactIfNeeded() {
        guard order.count > 2 * clean.count + 16 else { return }
        order = order[head...].filter { clean[$0.file] == $0.number }
        head = 0
    }
}
