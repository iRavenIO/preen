/// The files that were let start before a verdict came, so that a later finding of
/// one is told as a program that ran. A file is its device and inode: a new mode or
/// attribute gives it a new version, and the program that ran is still this file.
/// The oldest is forgotten first.
struct Unchecked: Sendable {
    static let limit = 4096
    /// The most versions of one file that wait for a clean answer.
    static let versions = 8

    private struct Node: Hashable, Sendable {
        var device: Int64
        var inode: UInt64
        init(_ file: FileIdentity) {
            device = file.device
            inode = file.inode
        }
    }

    private struct Entry: Sendable {
        var path: String
        var ran: Set<FileIdentity>
        var told = false
        var slot: Int
    }
    private var entries: [Node: Entry] = [:]
    private var ring: [Node] = []
    private var next = 0

    /// Gives the path when it is to be told at once, because the file is known
    /// to be harmful already.
    mutating func letThrough(_ file: FileIdentity, path: String, harmful: Bool) -> String? {
        let node = Node(file)
        if let old = entries[node] {
            if old.ran.count < Self.versions { entries[node]?.ran.insert(file) }
        } else {
            insert(node, file, path)
        }
        return harmful ? found(file) : nil
    }

    /// The path, once, for a file that ran and is now found harmful.
    mutating func found(_ file: FileIdentity) -> String? {
        let node = Node(file)
        guard let entry = entries[node], !entry.told else { return nil }
        entries[node]?.told = true
        return entry.path
    }

    /// The check of a version that ran found nothing. A clean answer for any other
    /// version says nothing of it, and what was told stays told.
    mutating func cleared(_ file: FileIdentity) {
        let node = Node(file)
        guard entries[node]?.told == false else { return }
        entries[node]?.ran.remove(file)
        if entries[node]?.ran.isEmpty == true { entries[node] = nil }
    }

    private mutating func insert(_ node: Node, _ file: FileIdentity, _ path: String) {
        if ring.count < Self.limit {
            entries[node] = Entry(path: path, ran: [file], slot: ring.count)
            ring.append(node)
            return
        }
        // A slot can be stale: its file was cleared and came again elsewhere.
        if entries[ring[next]]?.slot == next { entries[ring[next]] = nil }
        entries[node] = Entry(path: path, ran: [file], slot: next)
        ring[next] = node
        next = (next + 1) % Self.limit
    }
}
