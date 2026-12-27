import Foundation

/// A remote end, as the filter knows it. A name can change between two answers, so it is not part of it.
public struct AgentHostKey: Hashable, Sendable {
    public var address, proto: String
    public var port: Int

    public init(_ h: AgentLogHost) { address = h.address; proto = h.proto; port = h.port }
    public var id: String { "\(address):\(port):\(proto)" }
}

/// What the tree is narrowed to.
public struct AgentProgramFilter: Equatable, Sendable {
    public var search = ""
    public var running = false, unlogged = false
    public var host: AgentHostKey?

    public init() {}
    public var isSet: Bool { !search.isEmpty || running || unlogged || host != nil }

    public func matches(_ p: AgentLogProgram) -> Bool {
        if running, !p.running { return false }
        if unlogged, !p.unlogged { return false }
        if let host, !p.hosts.contains(where: { AgentHostKey($0) == host }) { return false }
        guard !search.isEmpty else { return true }
        func has(_ s: String) -> Bool { s.range(of: search, options: .caseInsensitive) != nil }
        return has(p.name) || has(p.args) || has(p.path) || p.hosts.contains { has($0.host) || has($0.address) }
    }
}

/// One line of the tree as it is shown: a program, or equal programs as one line.
public struct AgentProgramLine: Equatable, Sendable, Identifiable {
    public enum Kind: Equatable, Sendable {
        /// `open` is nil when there is nothing below it.
        case program(open: Bool?)
        case group(open: Bool, count: Int, unlogged: Int)
    }

    public var id: String
    public var kind: Kind
    public var depth: Int
    /// Of a group: the first of them.
    public var program: AgentLogProgram

    public var open: Bool? {
        switch kind {
        case .program(let open): open
        case .group(let open, _, _): open
        }
    }
    public var isGroup: Bool { if case .group = kind { true } else { false } }
}

/// The programs as a tree, in the order of the answer: parents first, then by start.
public struct AgentProgramTree: Sendable {
    /// More than this many equal finished children in a row become one line.
    static let groupOver = 3

    public let programs: [AgentLogProgram]
    private var parent: [Int?]
    private var children: [[Int]]
    private var roots: [Int] = []
    private var index: [String: Int] = [:]

    public init(_ programs: [AgentLogProgram]) {
        self.programs = programs
        parent = Array(repeating: nil, count: programs.count)
        children = Array(repeating: [], count: programs.count)
        for (i, p) in programs.enumerated() {
            // Only a parent that came before counts, so there can be no circle.
            if let up = index[p.parent] {
                parent[i] = up
                children[up].append(i)
            } else {
                roots.append(i)
            }
            index[p.id] = i
        }
    }

    public func program(_ id: String) -> AgentLogProgram? { index[id].map { programs[$0] } }
    public func parentOf(_ id: String) -> AgentLogProgram? { index[id].flatMap { parent[$0] }.map { programs[$0] } }

    /// The lines that have to be open so that `id` is in the list.
    public func ancestors(_ id: String) -> [String] {
        var out: [String] = []
        var at = index[id]
        while let i = at {
            let siblings = parent[i].map { children[$0] } ?? []
            if let run = runs(siblings).first(where: { $0.count > Self.groupOver && $0.contains(i) }) {
                out.append("g:" + programs[run[0]].id)
            }
            if i != index[id] { out.append(programs[i].id) }
            at = parent[i]
        }
        return out
    }

    private func finishedLeaf(_ i: Int) -> Bool {
        !programs[i].running && !programs[i].endUnknown && children[i].isEmpty
    }

    /// Siblings cut into rows of equal finished ones; every other one stands alone.
    private func runs(_ list: [Int]) -> [[Int]] {
        var out: [[Int]] = []
        for i in list {
            if let last = out.last?.last, finishedLeaf(i), finishedLeaf(last), programs[i].name == programs[last].name {
                out[out.count - 1].append(i)
            } else {
                out.append([i])
            }
        }
        return out
    }

    /// The lines from the top, without what closed lines hold. With a filter only the hits and the way to them.
    public func lines(_ filter: AgentProgramFilter, open opens: (_ id: String, _ depth: Int) -> Bool) -> [AgentProgramLine] {
        var shown = Array(repeating: !filter.isSet, count: programs.count)
        if filter.isSet {
            for (i, p) in programs.enumerated() where filter.matches(p) {
                var at: Int? = i
                while let k = at, !shown[k] { shown[k] = true; at = parent[k] }
            }
        }
        var out: [AgentProgramLine] = []
        // A stack and no recursion: the depth comes from outside.
        enum Item { case program(Int, Int), run([Int], Int) }
        var stack: [Item] = []
        func push(_ list: [Int], _ depth: Int, group: Bool) {
            let visible = list.filter { shown[$0] }
            let items: [Item] = group
                ? runs(visible).flatMap { run in
                    run.count > Self.groupOver ? [Item.run(run, depth)] : run.map { Item.program($0, depth) }
                }
                : visible.map { .program($0, depth) }
            stack += items.reversed()
        }
        push(roots, 0, group: false)
        while let item = stack.popLast() {
            switch item {
            case .program(let i, let depth):
                let id = programs[i].id
                let below = children[i].contains { shown[$0] }
                let isOpen = below && opens(id, depth)
                out.append(AgentProgramLine(id: id, kind: .program(open: below ? isOpen : nil), depth: depth,
                                            program: programs[i]))
                if isOpen { push(children[i], depth + 1, group: true) }
            case .run(let run, let depth):
                let first = programs[run[0]]
                let id = "g:" + first.id
                let isOpen = opens(id, depth)
                out.append(AgentProgramLine(
                    id: id, kind: .group(open: isOpen, count: run.count,
                                         unlogged: run.reduce(0) { $0 + (programs[$1].unlogged ? 1 : 0) }),
                    depth: depth, program: first))
                if isOpen { stack += run.reversed().map { .program($0, depth + 1) } }
            }
        }
        return out
    }
}
