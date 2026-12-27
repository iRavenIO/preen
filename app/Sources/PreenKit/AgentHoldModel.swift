import Foundation
import Observation

public enum AgentHoldGroup: String, Sendable { case made, perhaps, notHeld }

/// One line of the sheet: the head of a group, or a file. Every word in it is safe to draw.
public struct AgentHoldRow: Equatable, Sendable, Identifiable {
    public enum Kind: Equatable, Sendable {
        case group(open: Bool)
        case file
    }

    public var id: String
    public var kind: Kind
    public var group: AgentHoldGroup
    /// The group's title, or the file's name.
    public var name: String
    /// The group's note, or the file's folder.
    public var folder: String
    public var type = "", size = "", why = ""
    public var can = false
}

/// How a hold ended.
public struct AgentHoldSummary: Equatable, Sendable {
    public var headline: String
    /// "name: why", for each file that stayed.
    public var failed: [String] = []
    public var loaded = false
    /// Kept for a result that is shown later: the agent ran when the list was read.
    var running = false
}

/// The sheet "Hold files of this session". It lives with the log model, so a move goes on when the sheet is left.
/// Nothing is ever sent twice by itself, and only ids of the list the person saw are sent.
@MainActor @Observable
public final class AgentHoldModel {
    /// The engine takes no more in one run.
    static let most = 500

    public private(set) var shown = false
    public private(set) var key: AgentControlKey?
    public private(set) var reading = false
    public private(set) var confirming = false
    public private(set) var moving = false
    /// Why there is no list.
    public private(set) var failure: String?
    /// A quiet line above the list.
    public private(set) var note: String?
    public private(set) var result: AgentHoldSummary?
    public private(set) var ticks: Set<String> = []
    public private(set) var search = ""
    public private(set) var notHeldOpen = false
    public private(set) var rows: [AgentHoldRow] = []
    /// The files that can be ticked.
    public private(set) var holdable = 0
    public private(set) var loaded = false
    public private(set) var cut = false
    private var running = false

    @ObservationIgnored private var files: [AgentLogHoldFile] = []
    @ObservationIgnored private var byID: [String: AgentLogHoldFile] = [:]
    @ObservationIgnored private var plan = ""
    @ObservationIgnored private var expires: Date?
    /// Counts the lists asked for; an answer to an older one is dropped.
    @ObservationIgnored private var asked = 0
    /// Results that came while the sheet was closed, shown when it opens again.
    @ObservationIgnored private var unseen: [AgentControlKey: AgentHoldSummary] = [:]
    @ObservationIgnored private weak var log: AgentLogModel?
    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let home: String
    @ObservationIgnored private let now: @Sendable () -> Date

    init(log: AgentLogModel, client: any EngineService, home: String, now: @escaping @Sendable () -> Date) {
        self.log = log; self.client = client; self.home = home; self.now = now
    }

    public var agent: String { AgentLogText.line(key?.agent ?? "", limit: 60) }

    /// The session's title when the window has read it.
    public var sessionTitle: String {
        guard let session = key?.session else { return "" }
        let title = log?.sessions.rows.first { $0.ref.session == session }?.title
            ?? log?.control.held.first { $0.key.session == session }?.title
            ?? (log?.session.ref?.session == session ? log?.session.head?.title : nil)
        return AgentLogText.line(title ?? "", limit: 120)
    }

    /// The agent can write again: it runs and Preen has not paused it.
    public var offersPause: Bool {
        guard running, let key else { return false }
        return log?.control.isPaused(key, otherwise: false) == false
    }

    /// Why Pause did not work.
    public var pauseLine: String? { key.flatMap { log?.control.answers[$0]?.spoken } }
    public var pausing: Bool { key.map { log?.control.running[$0] != nil } ?? false }

    public var tickedSize: Int64 { ticks.reduce(0) { $0 + (byID[$1]?.size ?? 0) } }

    public var canHold: Bool { !ticks.isEmpty && !moving && !reading && !plan.isEmpty }

    // MARK: Opening and reading

    public func open(_ new: AgentControlKey) async {
        // One move at a time: while it runs, the sheet shows that one.
        if moving { shown = true; return }
        if shown && key == new { return }
        reset()
        key = new
        shown = true
        await log?.control.readHeld()
        guard key == new, shown else { return }
        if let summary = unseen.removeValue(forKey: new) { running = summary.running; result = summary; return }
        await read(keeping: nil)
    }

    public func close() {
        shown = false
        confirming = false
        if !moving { reset() }
    }

    private func reset() {
        asked += 1
        key = nil; reading = false; confirming = false; failure = nil; note = nil; result = nil
        search = ""; notHeldOpen = false
        drop()
    }

    private func drop() {
        files = []; byID = [:]; plan = ""; expires = nil; ticks = []; holdable = 0
        loaded = false; cut = false; running = false; rows = []
    }

    public func readAgain() async {
        guard !moving, !reading else { return }
        failure = nil; note = nil
        await read(keeping: nil)
    }

    /// `keeping` holds the state of each ticked file, so that a second list keeps the ticks that still mean the same.
    private func read(keeping: [String: String]?) async {
        guard let key else { return }
        asked += 1
        let mine = asked
        reading = true
        do {
            let list = try await client.agentlogHoldList(agent: key.agent, session: key.session)
            guard mine == asked else { return }
            files = list.files
            byID = Dictionary(files.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
            plan = list.plan; expires = list.expires; running = list.running; cut = list.cut
            holdable = files.count(where: Self.canTick)
            let picked = files.filter { f in
                Self.canTick(f) && (keeping.map { $0[f.id] == f.state } ?? f.ticked)
            }
            ticks = Set(picked.prefix(Self.most).map(\.id))
            loaded = true
        } catch {
            guard mine == asked else { return }
            drop()
            failure = Self.words(error)
        }
        reading = false
        build()
    }

    private static func words(_ error: Error) -> String {
        if case EngineError.engine(let code, let message) = error, code != "no-answer" {
            return AgentLogText.line(message, limit: 300)
        }
        return EngineText.stopped
    }

    public func engineDidExit() {
        // A move that is under way ends through its own answer.
        guard !moving else { return }
        asked += 1
        reading = false; confirming = false
        drop()
        if shown { failure = EngineText.stopped }
    }

    // MARK: Ticking

    /// A file of a state this app does not know is not offered, whatever the engine says.
    private static func canTick(_ f: AgentLogHoldFile) -> Bool { f.can && (f.state == "made" || f.state == "perhaps") }

    public func toggle(_ id: String) {
        guard !moving, let f = byID[id], Self.canTick(f) else { return }
        note = nil
        if ticks.remove(id) != nil { return }
        guard ticks.count < Self.most else { note = AgentHoldText.tooMany; return }
        ticks.insert(id)
    }

    public func tickAllMade() {
        guard !moving else { return }
        note = nil
        for f in files where f.state == "made" && Self.canTick(f) && !ticks.contains(f.id) {
            guard ticks.count < Self.most else { note = AgentHoldText.tooMany; return }
            ticks.insert(f.id)
        }
    }

    public func setSearch(_ text: String) {
        guard text != search else { return }
        search = text
        build()
    }

    public func toggleNotHeld() {
        notHeldOpen.toggle()
        build()
    }

    // MARK: Holding

    public func ask() {
        guard canHold else { return }
        note = nil
        confirming = true
    }

    public func cancel() { confirming = false }

    public func hold() async {
        guard confirming, canHold, let key else { return }
        confirming = false
        if let expires, expires <= now() { await stale(key, AgentHoldText.stale); return }
        let ids = files.filter { ticks.contains($0.id) && Self.canTick($0) }.map(\.id)
        moving = true
        do {
            let answer = try await client.agentlogHold(plan: plan, ids: ids, apply: true)
            moving = false
            finish(summary(answer), for: key)
        } catch EngineError.engine(let code, let message) where code == "bad-request" {
            moving = false
            let old = message.contains("too old") || message.contains("already run")
            await stale(key, old ? AgentHoldText.stale : AgentLogText.line(message, limit: 300))
        } catch EngineError.engine(let code, let message) where code != "no-answer" {
            // The plan stands, so the person can press again.
            moving = false
            let line = AgentLogText.line(message, limit: 300)
            if shown { note = line } else { unseen[key] = AgentHoldSummary(headline: line) }
        } catch {
            moving = false
            finish(AgentHoldSummary(headline: AgentHoldText.lost), for: key)
        }
    }

    /// The list could not be run. It is read again and nothing is sent until the person presses again.
    private func stale(_ key: AgentControlKey, _ line: String) async {
        guard shown else {
            // Nothing reads the list again for a closed sheet, so the line must not say so.
            unseen[key] = AgentHoldSummary(headline: line == AgentHoldText.stale ? AgentHoldText.staleClosed : line)
            return
        }
        note = line
        let kept = Dictionary(ticks.compactMap { id in byID[id].map { (id, $0.state) } }, uniquingKeysWith: { a, _ in a })
        plan = ""
        await read(keeping: kept)
    }

    private func summary(_ r: AgentLogHoldResult) -> AgentHoldSummary {
        guard !r.dryRun else { return AgentHoldSummary(headline: AgentHoldText.held(0)) }
        let failed = r.failed.map { f in
            let name = byID[f.id].map { AgentLogText.line($0.name, limit: 120) } ?? f.id
            let why = f.line.isEmpty ? AgentHoldText.reason(f.reason) : AgentLogText.line(f.line, limit: 300)
            return AgentHoldText.failedLine(name, why)
        }
        return AgentHoldSummary(headline: AgentHoldText.held(r.moved.count), failed: failed, loaded: r.loadedMaybe)
    }

    private func finish(_ summary: AgentHoldSummary, for key: AgentControlKey) {
        guard shown else {
            var later = summary
            later.running = running
            unseen[key] = later
            reset()
            return
        }
        // The plan ran; the list is not offered a second time.
        plan = ""; ticks = []; note = nil
        result = summary
    }

    public func pauseFirst() async {
        guard let key, offersPause else { return }
        await log?.control.pause(key)
    }

    // MARK: The lines

    private func build() {
        var groups: [AgentHoldGroup: [AgentLogHoldFile]] = [:]
        for f in files where search.isEmpty || f.path.localizedCaseInsensitiveContains(search) {
            let group: AgentHoldGroup = !Self.canTick(f) ? .notHeld : f.state == "made" ? .made : .perhaps
            groups[group, default: []].append(f)
        }
        var out: [AgentHoldRow] = []
        for (group, title, about) in [(AgentHoldGroup.made, AgentHoldText.made, ""),
                                      (.perhaps, AgentHoldText.perhaps, AgentHoldText.perhapsNote),
                                      (.notHeld, AgentHoldText.notHeld, "")] {
            guard let list = groups[group] else { continue }
            // The third group is closed at first; a search opens it, or its matches would be hidden.
            let open = group != .notHeld || notHeldOpen || !search.isEmpty
            out.append(AgentHoldRow(id: "g:" + group.rawValue, kind: .group(open: open), group: group,
                                    name: "\(title) (\(list.count))", folder: about))
            guard open else { continue }
            out += list.map { row($0, group) }
        }
        rows = out
    }

    private func row(_ f: AgentLogHoldFile, _ group: AgentHoldGroup) -> AgentHoldRow {
        let folder = AgentFileTree.shortened((f.path as NSString).deletingLastPathComponent, home: home)
        var row = AgentHoldRow(id: f.id, kind: .file, group: group, name: AgentLogText.line(f.name, limit: 200),
                               folder: AgentLogText.line(folder, limit: 400))
        row.type = AgentHoldText.kind(f.kind)
        row.size = f.state == "gone" || f.size <= 0 ? "" : SizeText.format(f.size)
        row.can = group != .notHeld
        row.why = row.can ? "" : AgentHoldText.reason(f.reason.isEmpty ? f.state : f.reason)
        return row
    }
}
