import Foundation
import Observation

/// What a file, or the files of a folder together, had done to them.
public struct AgentFileSums: Equatable, Sendable {
    public var reads = 0, changes = 0, failed = 0, added = 0, removed = 0, marked = 0, high = 0
    public var atLeast = false
    public var first, last: Date?

    public init() {}

    init(_ f: AgentLogFile) {
        reads = f.reads; changes = f.changes; failed = f.failed; added = f.added; removed = f.removed
        marked = f.marked; high = f.high; atLeast = f.atLeast; first = f.first; last = f.last
    }

    mutating func add(_ s: AgentFileSums) {
        reads += s.reads; changes += s.changes; failed += s.failed; added += s.added; removed += s.removed
        marked += s.marked; high += s.high; atLeast = atLeast || s.atLeast
        if let a = s.first { first = first.map { min($0, a) } ?? a }
        if let b = s.last { last = last.map { max($0, b) } ?? b }
    }

    public var counts: String { AgentLogText.fileCounts(reads: reads, changes: changes) }
    public var lines: String {
        AgentLogText.changedLines(added: added, removed: removed, atLeast: atLeast, changes: changes)
    }
    public func times(timeZone: TimeZone = .current) -> String { AgentLogText.times(first, last, timeZone: timeZone) }
}

/// One line of the tree as it is shown.
public struct AgentFileLine: Equatable, Sendable, Identifiable {
    public enum Kind: Equatable, Sendable {
        case group, folder(open: Bool), file
        /// A folder whose files are only counted: one line that does not open.
        case counted
    }

    public var id: String
    public var kind: Kind
    public var depth: Int
    /// Raw: the view cleans it. `fullPath` is what the help text says.
    public var name, fullPath: String
    /// Of a file: its path as the engine gave it.
    public var path: String
    public var outside: Bool
    public var sums: AgentFileSums
    /// What is said of a file that only the monitor knows; empty for others.
    public var note = ""

    public var shownName: String { AgentLogText.line(name) }
    public var isFolder: Bool { if case .folder = kind { true } else { false } }
}

/// The files as folders under the project, then those outside it. A chain of folders with one folder each is one
/// line, folders stand before files, and names are in the order of the Finder.
public struct AgentFileTree: Sendable {
    public struct Folder: Sendable {
        public var id, name, fullPath: String
        public var folders: [Folder]
        public var files: [File]
        public var sums: AgentFileSums
    }

    public struct File: Sendable {
        public var id, name, fullPath, path: String
        public var outside: Bool
        public var sums: AgentFileSums
        public var note = ""
        public var counted = false
    }

    public var project: Folder
    public var outside: Folder

    private final class Node {
        var folders: [String: Node] = [:]
        var files: [(name: String, file: AgentLogFile)] = []
    }

    /// The home folder is written as "~".
    static func shortened(_ path: String, home: String) -> String {
        guard home.count > 1, path == home || path.hasPrefix(home + "/") else { return path }
        return "~" + path.dropFirst(home.count)
    }

    public init(_ files: [AgentLogFile], home: String) {
        let inside = Node(), out = Node()
        for f in files {
            let shown = f.outside ? Self.shortened(f.path, home: home) : f.path
            var parts = shown.split(separator: "/", omittingEmptySubsequences: true).map(String.init)
            guard !parts.isEmpty else { continue }
            // The first part of a whole path keeps its slash.
            if shown.hasPrefix("/") { parts[0] = "/" + parts[0] }
            var node = f.outside ? out : inside
            for part in parts.dropLast() {
                if let next = node.folders[part] {
                    node = next
                } else {
                    let next = Node()
                    node.folders[part] = next
                    node = next
                }
            }
            node.files.append((parts[parts.count - 1], f))
        }
        project = Self.folder(inside, group: "p", path: "", name: "")
        outside = Self.folder(out, group: "o", path: "", name: "")
    }

    private static func folder(_ node: Node, group: String, path: String, name: String) -> Folder {
        func before(_ a: String, _ b: String) -> Bool { a.localizedStandardCompare(b) == .orderedAscending }
        var sums = AgentFileSums()
        let folders = node.folders.sorted { before($0.key, $1.key) }.map { key, child -> Folder in
            var joined = key, last = child
            while last.files.isEmpty, last.folders.count == 1, let (next, node) = last.folders.first {
                joined += "/" + next
                last = node
            }
            return folder(last, group: group, path: path.isEmpty ? joined : path + "/" + joined, name: joined)
        }
        let files = node.files.sorted { before($0.name, $1.name) }.map { name, f in
            File(id: "f:\(group):\(f.path)",
                 name: f.counted ? AgentLogText.countedFolder(name, f.changes) : name,
                 fullPath: path.isEmpty ? name : path + "/" + name,
                 path: f.path, outside: f.outside, sums: AgentFileSums(f),
                 note: f.macOnly && !f.counted ? AgentLogText.changedBy(f.byProgram) : "", counted: f.counted)
        }
        for f in folders { sums.add(f.sums) }
        for f in files { sums.add(f.sums) }
        return Folder(id: "d:\(group):\(path)", name: name, fullPath: path, folders: folders, files: files, sums: sums)
    }

    /// The lines from the top, without what closed folders hold.
    public func lines(open: (_ id: String, _ depth: Int) -> Bool) -> [AgentFileLine] {
        var out: [AgentFileLine] = []
        func walk(_ folder: Folder, _ depth: Int) {
            for f in folder.folders {
                let isOpen = open(f.id, depth)
                out.append(AgentFileLine(id: f.id, kind: .folder(open: isOpen), depth: depth, name: f.name,
                                         fullPath: f.fullPath, path: "", outside: false, sums: f.sums))
                if isOpen { walk(f, depth + 1) }
            }
            for f in folder.files {
                out.append(AgentFileLine(id: f.id, kind: f.counted ? .counted : .file, depth: depth, name: f.name,
                                         fullPath: f.fullPath, path: f.path, outside: f.outside, sums: f.sums,
                                         note: f.note))
            }
        }
        walk(project, 0)
        if !outside.folders.isEmpty || !outside.files.isEmpty {
            out.append(AgentFileLine(id: "group:outside", kind: .group, depth: 0, name: AgentLogText.outsideProject,
                                     fullPath: "", path: "", outside: true, sums: outside.sums))
            walk(outside, 0)
        }
        return out
    }
}

/// The keys the tree reads.
public enum AgentTreeKey: Sendable { case up, down, left, right }

/// The page Files.
@MainActor @Observable
public final class AgentFilesModel {
    /// Up to this many files every folder is open at the start.
    static let allOpenUpTo = 200

    public let load: AgentPageLoader<AgentLogFiles>
    public private(set) var search = ""
    public private(set) var changedOnly = false
    public private(set) var notInLogOnly = false
    public private(set) var lines: [AgentFileLine] = []
    public private(set) var selected: String?

    @ObservationIgnored private let home: String
    @ObservationIgnored private var tree = AgentFileTree([], home: "")
    /// Folders the person opened or closed; the others follow the rule of the start.
    @ObservationIgnored private var chosen: [String: Bool] = [:]

    init(client: any EngineService, home: String, now: @escaping @Sendable () -> Date,
         sleep: @escaping AgentLogSleep) {
        self.home = home
        load = AgentPageLoader(client: client, now: now, sleep: sleep) { client, ref, span in
            try await client.agentlogFiles(agent: ref.agent, session: ref.session, span: span)
        }
        load.changed = { [weak self] in
            guard let self else { return }
            // Nothing was read: it is another session.
            if load.value == nil, load.failure == nil {
                search = ""; changedOnly = false; notInLogOnly = false; chosen = [:]; selected = nil
            }
            build()
        }
    }

    func reset() { load.reset() }

    public var state: AgentPageState {
        if let value = load.value { return value.files.isEmpty ? .empty : .ready }
        if let failure = load.failure { return .failed(failure) }
        return .loading
    }

    /// Quiet lines above the list.
    public var notes: [String] {
        guard let value = load.value else { return [] }
        return [value.cut ? AgentLogText.filesCut : "", value.helpersCut ? AgentLogText.helpersCut : ""]
            .filter { !$0.isEmpty }
    }

    /// The switch shows only when there is such a file.
    public var hasNotInLog: Bool { load.value?.files.contains(where: \.macOnly) ?? false }

    public func setNotInLogOnly(_ on: Bool) {
        guard on != notInLogOnly else { return }
        notInLogOnly = on
        build()
    }

    public func setSearch(_ text: String) {
        guard text != search else { return }
        search = text
        chosen = [:]
        build()
    }

    public func setChangedOnly(_ on: Bool) {
        guard on != changedOnly else { return }
        changedOnly = on
        build()
    }

    private func build() {
        var files = load.value?.files ?? []
        if changedOnly { files = files.filter { $0.changes > 0 } }
        if notInLogOnly, hasNotInLog { files = files.filter(\.macOnly) }
        if !search.isEmpty {
            let home = home
            files = files.filter {
                ($0.outside ? AgentFileTree.shortened($0.path, home: home) : $0.path)
                    .localizedCaseInsensitiveContains(search)
            }
        }
        tree = AgentFileTree(files, home: home)
        flatten()
    }

    private func flatten() {
        let all = !search.isEmpty || (load.value?.files.count ?? 0) <= Self.allOpenUpTo
        lines = tree.lines { id, depth in chosen[id] ?? (all || depth == 0) }
    }

    public func select(_ id: String?) { selected = id }

    public func toggle(_ id: String) {
        guard let line = lines.first(where: { $0.id == id }), case .folder(let open) = line.kind else { return }
        selected = id
        chosen[id] = !open
        flatten()
    }

    public var selectedLine: AgentFileLine? { lines.first { $0.id == selected } }

    /// Walks from the selected line, so a long tree is not copied for every key.
    public func key(_ key: AgentTreeKey) {
        func open(_ i: Int) -> Bool { lines[i].kind != .group }
        guard let at = lines.firstIndex(where: { $0.id == selected }) else {
            selected = lines.first { $0.kind != .group }?.id
            return
        }
        let line = lines[at]
        switch key {
        case .up: selected = (0..<at).last(where: open).map { lines[$0].id } ?? line.id
        case .down: selected = ((at + 1)..<lines.count).first(where: open).map { lines[$0].id } ?? line.id
        case .right:
            if case .folder(false) = line.kind { toggle(line.id) }
        case .left:
            if case .folder(true) = line.kind {
                toggle(line.id)
            } else if let parent = (0..<at).last(where: { lines[$0].isFolder && lines[$0].depth < line.depth }) {
                selected = lines[parent].id
            }
        }
    }
}
