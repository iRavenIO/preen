import Foundation
import Observation

/// The page Programs and Network: what the session really started, and the hosts it reached.
@MainActor @Observable
public final class AgentProgramsModel {
    /// Up to this many programs the tree is open at the start; above, two levels are shown.
    static let allOpenUpTo = 200
    /// An answer can take half a second, so it is not asked for more often than this.
    static let seconds: TimeInterval = 10

    public let load: AgentPageLoader<AgentLogPrograms>
    public private(set) var filter = AgentProgramFilter()
    public private(set) var lines: [AgentProgramLine] = []
    public private(set) var hosts: [AgentLogHost] = []
    /// The chosen line of the tree.
    public private(set) var selected: String?
    /// The program whose details are shown.
    public private(set) var openedID: String?
    /// When what is shown was read: a running program has run this long.
    public private(set) var readAt = Date.distantPast

    @ObservationIgnored private let sleep: AgentLogSleep
    @ObservationIgnored private var tree = AgentProgramTree([])
    /// Lines the person opened or closed; the others follow the rule of the start.
    @ObservationIgnored private var chosen: [String: Bool] = [:]
    @ObservationIgnored private var ticker: Task<Void, Never>?
    /// Whether the session works now.
    @ObservationIgnored var working: () -> Bool = { false }
    /// Whether the watch says that the monitor was lost.
    @ObservationIgnored var monitorLost: () -> Bool = { false }

    init(client: any EngineService, now: @escaping @Sendable () -> Date, sleep: @escaping AgentLogSleep) {
        self.sleep = sleep
        load = AgentPageLoader(client: client, now: now, sleep: sleep, seconds: Self.seconds, spaced: true) {
            client, ref, span in
            try await client.agentlogPrograms(agent: ref.agent, session: ref.session, span: span)
        }
        load.changed = { [weak self] in
            guard let self else { return }
            // Nothing was read: it is another session.
            if load.value == nil, load.failure == nil {
                filter = AgentProgramFilter(); chosen = [:]; selected = nil; openedID = nil
            }
            readAt = now()
            tree = AgentProgramTree(load.value?.programs ?? [])
            hosts = load.value?.hosts ?? []
            if let openedID, tree.program(openedID) == nil { self.openedID = nil }
            flatten()
        }
    }

    func seen(_ ref: AgentLogSessionRef, _ span: AgentLogSpan?) {
        load.seen(ref, span)
        guard ticker == nil else { return }
        let sleep = sleep
        // Nothing says when a program ends in silence, so a session that works is asked again.
        ticker = Task { [weak self] in
            while !Task.isCancelled {
                do { try await sleep(.seconds(Self.seconds)) } catch { break }
                guard let self else { break }
                if working() { load.grew() }
            }
        }
    }

    func hide() { stopTicking(); load.hide() }
    func cancel() { stopTicking(); load.cancel() }
    func reset() { stopTicking(); load.reset() }

    private func stopTicking() {
        ticker?.cancel()
        ticker = nil
    }

    public var state: AgentPageState {
        if let value = load.value { return value.programs.isEmpty && value.hosts.isEmpty ? .empty : .ready }
        if let failure = load.failure { return .failed(failure) }
        return .loading
    }

    /// Quiet lines above the lists.
    public func notes(timeZone: TimeZone = .current) -> [String] {
        guard let value = load.value else { return [] }
        return [AgentLogText.sourceLine(value.source, since: value.monitorSince, lost: monitorLost(), timeZone: timeZone),
                value.since.map { AgentLogText.programsSince($0, timeZone: timeZone) } ?? "",
                value.leftOut > 0 ? AgentLogText.programsLeftOut(value.leftOut) : "",
                value.cut ? AgentLogText.programsCut : ""].filter { !$0.isEmpty }
    }

    public func setSearch(_ text: String) {
        guard text != filter.search else { return }
        narrow { $0.search = text }
    }

    public func toggleRunning() { narrow { $0.running.toggle() } }
    public func toggleUnlogged() { narrow { $0.unlogged.toggle() } }

    /// A click on a host; on the chosen one it takes the filter away.
    public func choose(host: AgentHostKey?) { narrow { $0.host = $0.host == host ? nil : host } }

    public var chosenHost: AgentLogHost? { hosts.first { AgentHostKey($0) == filter.host } }

    private func narrow(_ edit: (inout AgentProgramFilter) -> Void) {
        edit(&filter)
        chosen = [:]
        flatten()
    }

    private func flatten() {
        let all = filter.isSet || tree.programs.count <= Self.allOpenUpTo
        lines = tree.lines(filter) { id, depth in
            // A group is closed until it is opened, unless a filter looks for what is in it.
            chosen[id] ?? (id.hasPrefix("g:") ? filter.isSet : all || depth == 0)
        }
    }

    public func select(_ id: String?) { selected = id }

    public func toggle(_ id: String) {
        guard let open = lines.first(where: { $0.id == id })?.open else { return }
        selected = id
        chosen[id] = !open
        flatten()
    }

    public var selectedLine: AgentProgramLine? { lines.first { $0.id == selected } }

    public func key(_ key: AgentTreeKey) {
        guard let at = lines.firstIndex(where: { $0.id == selected }) else {
            selected = lines.first?.id
            return
        }
        let line = lines[at]
        switch key {
        case .up: selected = lines[max(0, at - 1)].id
        case .down: selected = lines[min(lines.count - 1, at + 1)].id
        case .right:
            if line.open == false { toggle(line.id) }
        case .left:
            if line.open == true {
                toggle(line.id)
            } else if let parent = (0..<at).last(where: { lines[$0].depth < line.depth }) {
                selected = lines[parent].id
            }
        }
    }

    // MARK: The details

    public var opened: AgentLogProgram? { openedID.flatMap(tree.program) }
    public var openedParent: AgentLogProgram? { openedID.flatMap(tree.parentOf) }

    public func open(_ id: String) {
        guard tree.program(id) != nil else { return }
        selected = id
        openedID = id
    }

    public func closeDetails() { openedID = nil }

    /// The parent of the open program. The filter goes when it hides it, and the way to it opens.
    public func openParent() {
        guard let parent = openedParent else { return }
        if !lines.contains(where: { $0.id == parent.id }) {
            if filter.isSet, !filter.matches(parent) { filter = AgentProgramFilter() }
            for id in tree.ancestors(parent.id) { chosen[id] = true }
            flatten()
        }
        open(parent.id)
    }

    private func neighbour(_ step: Int) -> String? {
        let ids = lines.filter { !$0.isGroup }.map(\.id)
        guard let openedID, let at = ids.firstIndex(of: openedID), ids.indices.contains(at + step) else { return nil }
        return ids[at + step]
    }

    public var hasPrevious: Bool { neighbour(-1) != nil }
    public var hasNext: Bool { neighbour(1) != nil }
    public func openPrevious() { if let id = neighbour(-1) { open(id) } }
    public func openNext() { if let id = neighbour(1) { open(id) } }
}
