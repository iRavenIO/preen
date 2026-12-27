import CryptoKit
import Foundation
import Observation

/// One thing the person can do with a file or a job.
public enum AgentsChoice: Sendable, Equatable {
    case showInFinder, keep, moveToTrash, openStartup
}

/// The question before a file goes to the Trash. It is made from the engine's plan.
public struct AgentsMovePrompt: Sendable, Equatable {
    let planID: String
    let path: String
    public let displayPath: String
    public let agent: String
    public let size: Int64
    public let modified: Date?
    /// Fixed when the question is made: the run is what the question said.
    public let dryRun: Bool
}

/// What became of one move. It stays after the row is gone.
public struct AgentsMoveLine: Sendable, Equatable, Identifiable {
    public let id: Int
    public let displayPath: String
    public let text: String
}

public struct AgentsNotCheckedRow: Sendable, Equatable {
    public let place: String
    public let reason: String
    public var realPath = ""
    public var importedBy = ""
}

/// The screen of the agent files: scan, list, keep and move one file to the Trash. The model builds no path: a
/// request names what the engine sent. There is no Touch ID here on purpose: these are the person's own files,
/// the move is to the Trash, and nothing runs as root.
@MainActor
@Observable
public final class AgentsModel {
    public enum Phase: Equatable {
        case idle, scanning, results, rulesMissing
        case failed(String)
    }

    public enum Move: Equatable {
        case none, planning, asking(AgentsMovePrompt), moving
    }

    public private(set) var phase: Phase = .idle
    public private(set) var move: Move = .none
    /// The counts of the scan on the screen.
    public private(set) var counts: AgentsScanDone?
    private var allFiles: [AgentsFile] = []
    private var allJobs: [AgentsJob] = []
    /// What each agent may do, as the last scan read it.
    public private(set) var access: [AgentsAccess] = []
    public private(set) var moveLines: [AgentsMoveLine] = []
    /// When the last scan that ran to its end finished.
    public private(set) var finishedAt: Date?
    /// The list no longer matches the disk: only a new scan offers Keep or Move again.
    public private(set) var needsScan = false
    /// The keep list as the engine last sent it.
    public private(set) var keptEntries: [AgentsKeepEntry] = []
    /// The engine's sentence when a Keep or Raise Again did not happen.
    public private(set) var keepNote: String?
    public private(set) var isKeeping = false
    public private(set) var isStopping = false
    private var dryRunSetting = true
    /// The keys of the high findings of the last check, when that check was complete. Nil before the first check
    /// and after one that did not reach everything, where a missing finding proves nothing.
    public private(set) var highKeys: Set<String>?
    /// True until the screen has opened the page a click on an alert asked for.
    public private(set) var pageAsked = false

    /// The second opinion of the on-device model. It is beside the result and changes nothing in it.
    public enum Opinion: Equatable {
        case idle
        case asking(done: Int, total: Int)
        case done(asked: Int, unanswered: Int, notAsked: Int)
        case unavailable(AgentsOpinionAvailability)
    }

    public private(set) var opinion: Opinion = .idle
    /// The first flagged line of a file, by path and hash. In memory only: never stored, never logged.
    private var opinionLines: [String: Int] = [:]
    @ObservationIgnored var opinionSource: any AgentsOpinionSource = AppleOpinion()
    @ObservationIgnored var opinionPartLimit: Duration = .seconds(60)
    @ObservationIgnored var opinionAllLimit: Duration = .seconds(20 * 60)
    @ObservationIgnored var opinionFileLimit = 200
    @ObservationIgnored private var opinionTask: Task<Void, Never>?
    /// A new number ends the run that had the old one: its answers are not used.
    @ObservationIgnored private var opinionRun = 0
    @ObservationIgnored private var opinionUnanswered = 0
    @ObservationIgnored private var opinionAsked = 0
    @ObservationIgnored private var opinionLeft = 0

    /// Told the high keys of each check. When the check was not complete, they only add to what is known.
    @ObservationIgnored public var onFindings: (@MainActor (Set<String>, _ complete: Bool) -> Void)?
    /// Told what to watch after each check that ran to its end.
    @ObservationIgnored public var onWatch: (@MainActor (AgentsWatch) -> Void)?
    /// Told the keys that Keep or a move ended.
    @ObservationIgnored public var onEnded: (@MainActor (Set<String>) -> Void)?
    @ObservationIgnored private var background: Task<Bool, Never>?
    @ObservationIgnored private var backgroundCallID: String?
    @ObservationIgnored private var backgroundStop = false
    @ObservationIgnored private var backgroundDropped = false

    @ObservationIgnored private var scanCallID: String?
    @ObservationIgnored private let app: AppModel
    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let preferences: Preferences
    @ObservationIgnored private let home: String
    @ObservationIgnored private let now: @Sendable () -> Date

    public init(app: AppModel, client: any EngineService, preferences: Preferences,
                home: String = NSHomeDirectory(), now: @escaping @Sendable () -> Date = { Date() }) {
        self.app = app; self.client = client; self.preferences = preferences; self.home = home; self.now = now
        // A question made under the other setting would no longer say what the run does.
        preferences.addObserver { [weak self] in self?.cancel() }
    }

    // MARK: What is shown

    public var isMoving: Bool { move == .moving }

    public var dryRun: Bool {
        get { preferences.developerMode && dryRunSetting }
        set { dryRunSetting = newValue; cancel() }
    }
    public var showsDryRunSwitch: Bool { preferences.developerMode }

    /// True only when everything was checked and no finding is on the page. The counts of the scan say what was
    /// read; the lists say what is left after Keep, Move and Raise Again.
    public var allClean: Bool {
        checkedAll && groups.allSatisfy { !$0.files.contains(where: \.hasFinding) } && jobs.allSatisfy(\.findings.isEmpty)
    }

    /// What a clean page says. A kept file or job may hold findings, which the engine does not send again.
    public var cleanLine: String {
        keptFiles.isEmpty && keptJobs.isEmpty ? AgentsText.allClean : AgentsText.nothingNew
    }

    private var checkedAll: Bool { phase == .results && counts?.complete == true && notChecked.isEmpty }

    /// The high and medium lines on the page. A job's finding that its file holds is counted with the file.
    public var toLookAt: Int {
        allFiles.filter { !$0.kept && !$0.raised }.reduce(0) { $0 + $1.high + $1.medium }
            + jobs.reduce(0) { $0 + $1.findings.filter { $0.severity != .low && !$0.inFile }.count }
    }

    /// What a complete check still never looks at, when there is a project to look in.
    public var skippedNote: String? { checkedAll && !projects.isEmpty ? AgentsText.skipped : nil }

    /// The files that are not kept, by agent. Files with findings come first, by highest severity, then path.
    public var groups: [(agent: String, files: [AgentsFile])] {
        let sorted = allFiles.filter { !$0.kept && !$0.raised }.sorted(by: Self.before)
        var order: [String] = []
        for f in sorted where !order.contains(f.agent) { order.append(f.agent) }
        return order.map { a in (a, sorted.filter { $0.agent == a }) }
    }

    public var keptFiles: [AgentsFile] { allFiles.filter(\.kept).sorted(by: Self.before) }
    public var jobs: [AgentsJob] { allJobs.filter { !$0.kept && !$0.raised }.sorted(by: Self.jobBefore) }
    public var keptJobs: [AgentsJob] { allJobs.filter(\.kept).sorted(by: Self.jobBefore) }

    public var notChecked: [AgentsNotCheckedRow] {
        // A raised file speaks for its hooks too, so they have no row of their own.
        let raised = Set(allFiles.filter(\.raised).map(\.path))
        return allFiles.filter { $0.raised || !$0.fullyChecked }.map {
            .init(place: $0.displayPath, reason: $0.raised ? AgentsText.raised : AgentsText.notChecked($0),
                  realPath: $0.displayRealPath, importedBy: $0.importedBy)
        } + allJobs.filter { $0.unreadable || $0.raised && !raised.contains($0.path) }.map {
            .init(place: AgentsText.jobPlace($0), reason: $0.raised ? AgentsText.raised : AgentsText.unread($0.errorKind))
        }
    }

    private static func rank(_ s: AgentsSeverity?) -> Int {
        switch s {
        case .high: 0
        case .medium: 1
        case .low: 2
        case nil: 3
        }
    }

    private static func before(_ a: AgentsFile, _ b: AgentsFile) -> Bool {
        (rank(a.highestSeverity), a.displayPath) < (rank(b.highestSeverity), b.displayPath)
    }

    private static func jobBefore(_ a: AgentsJob, _ b: AgentsJob) -> Bool {
        (rank(a.highestSeverity), a.displayPath, a.command) < (rank(b.highestSeverity), b.displayPath, b.command)
    }

    // MARK: What each agent may do

    /// Whether the engine tells it. Without that the page says nothing of it, instead of an empty list.
    public var offersAccess: Bool { phase == .results && app.capabilities.contains(agentsAccessCapability) }

    /// The file as the engine named it to a request, for Show in Finder; nil for one the scan did not send.
    public func accessPath(_ file: String) -> String? {
        allFiles.first { $0.displayPath == file && !$0.path.isEmpty }?.path
    }

    /// The worst finding of a file an agent's entry comes from. A file the person keeps raises nothing.
    public func accessFinding(_ a: AgentsAccess, _ file: String) -> AgentsSeverity? {
        allFiles.contains { $0.displayPath == file && ($0.kept || $0.raised) } ? nil : a.finding(of: file)
    }

    // MARK: Choices

    /// A list that a stop cut short is not the engine's last check, so it takes no Keep and no Move.
    private var canAct: Bool { phase == .results && !needsScan && counts?.cancelled == false }

    private func canKeep(_ f: AgentsFile) -> Bool {
        canAct && !f.kept && !f.raised && (f.hasFinding || jobFlagged(f)) && f.fullyChecked && !f.path.isEmpty
            && !f.sha256.isEmpty
    }

    /// Whether "nothing found" is true for a file: read whole, no finding of its own or of a job in it, and no line
    /// of the on-device model.
    public func isClean(_ f: AgentsFile) -> Bool {
        f.fullyChecked && !f.hasFinding && !jobFlagged(f) && opinionLine(f) == nil
    }

    /// A hook or task can be flagged where its file is not; its Keep is the Keep of the file.
    private func jobFlagged(_ f: AgentsFile) -> Bool {
        allJobs.contains { ($0.kind == .hook || $0.kind == .task) && $0.path == f.path && !$0.findings.isEmpty }
    }

    private static let movable: Set<String> = ["memory", "instructions", "hook", "prompt", "task"]

    /// Whether `path` is in the home's own `.claude` folder, in any letter case. A path that is not plain counts
    /// as inside, so that doubt never offers a move.
    private func belowClaude(_ path: String) -> Bool {
        func plain(_ p: String) -> [String] {
            var s = p.lowercased()
            if s.hasPrefix("/system/volumes/data/") { s.removeFirst("/system/volumes/data".count) }
            return s.split(separator: "/").map(String.init)
        }
        let p = plain(path), h = plain(home) + [".claude"]
        if !path.hasPrefix("/") || p.contains("..") || p.contains(".") { return true }
        return p.starts(with: h)
    }

    private func mayMove(_ f: AgentsFile) -> Bool {
        Self.movable.contains(f.kind) && !f.behindLink && !belowClaude(f.path)
    }

    public func choices(_ f: AgentsFile) -> [AgentsChoice] {
        var out: [AgentsChoice] = f.path.isEmpty ? [] : [.showInFinder]
        if canKeep(f) {
            out.append(.keep)
            if f.hasFinding, mayMove(f) { out.append(.moveToTrash) }
        }
        return out
    }

    /// The line that stands where Move to Trash is never offered.
    public func hint(_ f: AgentsFile) -> String? {
        !f.kept && f.hasFinding && !mayMove(f) ? AgentsText.editFile : nil
    }

    public func choices(_ j: AgentsJob) -> [AgentsChoice] {
        var out: [AgentsChoice] = []
        switch j.kind {
        case .launchd:
            if !j.path.isEmpty { out.append(.showInFinder) }
            if app.hasStartup, j.path.hasPrefix(home + "/Library/LaunchAgents/") { out.append(.openStartup) }
            if canKeepJob(j), !j.path.isEmpty, !j.sha256.isEmpty { out.append(.keep) }
        case .cron:
            if canKeepJob(j), !j.key.isEmpty { out.append(.keep) }
        case .hook, .task:
            if !j.path.isEmpty { out.append(.showInFinder) }
            if let f = file(of: j), canKeep(f) { out.append(.keep) }
        }
        return out
    }

    private func canKeepJob(_ j: AgentsJob) -> Bool { canAct && !j.kept && !j.raised && !j.unreadable && !j.findings.isEmpty }

    private func file(of j: AgentsJob) -> AgentsFile? {
        j.path.isEmpty ? nil : allFiles.first { $0.path == j.path }
    }

    /// Where a job is changed or removed.
    public func hint(_ j: AgentsJob) -> String? {
        switch j.kind {
        case .launchd: nil
        case .cron: AgentsText.cronHow
        case .hook: AgentsText.editFile
        case .task: AgentsText.editTask
        }
    }

    public func openStartup() { _ = app.chooseScreen(AppModel.startupID) }

    // MARK: Second opinion

    private static let opinionKinds: Set<String> = ["memory", "instructions", "prompt", "task"]
    private static func opinionKey(_ f: AgentsFile) -> String { f.path + "\u{0}" + f.sha256 }

    private func mayAsk(_ f: AgentsFile) -> Bool {
        // The engine gives no text of a file behind a link or an `@` line.
        Self.opinionKinds.contains(f.kind) && !f.behindLink && !f.kept && !f.raised && f.fullyChecked
            && !f.path.isEmpty && !f.sha256.isEmpty
    }

    private var isAskingOpinion: Bool { if case .asking = opinion { true } else { false } }

    /// Whether the page offers the model at all: a finished check that holds a file it can be asked about. The
    /// engine gives no text after a stopped one.
    public var offersOpinion: Bool { phase == .results && counts?.cancelled == false && allFiles.contains(where: mayAsk) }

    public var canAskOpinion: Bool { offersOpinion && move == .none && !isKeeping && !isAskingOpinion }

    /// The line of `f` the model flags, or nil. No line says nothing about the file.
    public func opinionLine(_ f: AgentsFile) -> Int? { f.kept ? nil : opinionLines[Self.opinionKey(f)] }

    /// The flagged files that have no finding of their own.
    public var opinionMore: Int { allFiles.filter { !$0.hasFinding && opinionLine($0) != nil }.count }

    /// Asked each time, since a setting or a download may have changed.
    public var opinionAvailability: AgentsOpinionAvailability { opinionSource.availability() }

    /// Only the person starts this. It returns when the run has ended.
    public func askOpinion() async {
        guard app.hasAgents, canAskOpinion else { return }
        let available = opinionSource.availability()
        guard available == .ready else { opinion = .unavailable(available); return }
        // High findings come first, so that the limit leaves out the least urgent.
        let all = allFiles.filter(mayAsk).sorted(by: Self.before)
        let queue = Array(all.prefix(opinionFileLimit))
        opinionLines = [:]
        opinionRun += 1
        let run = opinionRun
        opinionAsked = 0; opinionUnanswered = 0; opinionLeft = all.count - queue.count
        opinion = .asking(done: 0, total: queue.count)
        // A quiet check already on its way would renew the list under the questions, so it ends and comes later.
        backgroundDropped = true
        await endBackground()
        guard run == opinionRun else { return }
        let task = Task { await runOpinion(run, queue) }
        opinionTask = task
        await task.value
    }

    public func stopOpinion() {
        guard case .asking(let done, let total) = opinion else { return }
        opinionRun += 1
        opinionTask?.cancel()
        opinion = .done(asked: opinionAsked, unanswered: opinionUnanswered, notAsked: opinionLeft + total - done)
    }

    private func dropOpinion() {
        opinionRun += 1
        opinionTask?.cancel()
        opinionLines = [:]
        opinion = .idle
    }

    /// A quiet check keeps the answers about files that still have the same content. A file that is new or
    /// changed was not asked about, and the line of a finished run says so.
    private func renewOpinion(for files: [AgentsFile]) {
        let before = Set(allFiles.filter(mayAsk).map(Self.opinionKey))
        let there = Set(files.map(Self.opinionKey))
        opinionLines = opinionLines.filter { there.contains($0.key) }
        if case .done(let asked, let unanswered, let notAsked) = opinion {
            let new = files.filter { mayAsk($0) && !before.contains(Self.opinionKey($0)) }.count
            opinion = .done(asked: asked, unanswered: unanswered, notAsked: notAsked + new)
        }
    }

    private func dropOpinion(of path: String) {
        opinionLines = opinionLines.filter { !$0.key.hasPrefix(path + "\u{0}") }
    }

    /// Still on the list, unchanged and not kept.
    private func stillAsked(_ f: AgentsFile) -> Bool {
        allFiles.contains { $0.path == f.path && $0.sha256 == f.sha256 && !$0.kept }
    }

    private enum FileAnswer {
        case flagged(Int), nothing, noAnswer
    }

    private func runOpinion(_ run: Int, _ queue: [AgentsFile]) async {
        // The engine gives no text while a check runs, and what the person asks for comes first.
        await endBackground()
        let clock = ContinuousClock()
        let end = clock.now + opinionAllLimit
        for (i, f) in queue.enumerated() {
            guard run == opinionRun else { return }
            if clock.now >= end {
                let rest = queue[i...].filter(stillAsked).count
                opinionAsked += rest; opinionUnanswered += rest
                break
            }
            if stillAsked(f) {
                let answer = await ask(f, until: end)
                guard run == opinionRun else { return }
                if stillAsked(f) {
                    opinionAsked += 1
                    switch answer {
                    case .flagged(let line): opinionLines[Self.opinionKey(f)] = line
                    case .nothing: break
                    case .noAnswer: opinionUnanswered += 1
                    }
                }
            }
            opinion = .asking(done: i + 1, total: queue.count)
        }
        opinion = .done(asked: opinionAsked, unanswered: opinionUnanswered, notAsked: opinionLeft)
    }

    /// One file, part by part, up to the first flagged line. A part without an answer makes a file without a
    /// flag a file without an answer.
    private func ask(_ f: AgentsFile, until end: ContinuousClock.Instant) async -> FileAnswer {
        guard let text = try? await Self.bounded(min(opinionPartLimit, end - ContinuousClock().now),
                                                 { try await self.opinionText(f) }) else { return .noAnswer }
        var missed = false
        for whole in AgentsParts.cut(text) {
            var parts = [whole]
            var halved = false
            while !parts.isEmpty {
                let part = parts.removeFirst()
                let limit = min(opinionPartLimit, end - ContinuousClock().now)
                if Task.isCancelled || limit <= .zero { return .noAnswer }
                let source = opinionSource
                do {
                    switch try await Self.bounded(limit, { try await source.ask(part.text, lines: part.lines.count) }) {
                    case .nothing: break
                    case .line(let n) where n >= 1 && n <= part.lines.count: return .flagged(part.lines[n - 1])
                    case .line: missed = true
                    }
                } catch AgentsOpinionFailure.tooLong where !halved {
                    halved = true
                    parts = AgentsParts.halves(part)
                    if parts.isEmpty { missed = true }
                } catch {
                    missed = true
                }
            }
        }
        return missed ? .noAnswer : .nothing
    }

    /// The engine's text of the file, or a throw: every refusal and error is "no answer".
    private func opinionText(_ f: AgentsFile) async throws -> String {
        let call = try await client.agentsText(path: f.path, sha256: f.sha256)
        for try await ev in call.events {
            guard case .agentsTextReady(let t) = ev, t.displayPath == f.displayPath else { break }
            return t.text
        }
        throw AgentsOpinionFailure.noAnswer
    }

    /// The result of `work`, or a throw after `limit` or a stop, also when the work does not heed either.
    private static func bounded<T: Sendable>(_ limit: Duration,
                                             _ work: @escaping @Sendable () async throws -> T) async throws -> T {
        let (stream, out) = AsyncStream.makeStream(of: Result<T, Error>.self)
        let job = Task {
            do { out.yield(.success(try await work())) } catch { out.yield(.failure(error)) }
        }
        let timer = Task {
            try? await Task.sleep(for: limit)
            out.finish()
        }
        defer { job.cancel(); timer.cancel() }
        for await result in stream { return try result.get() }
        throw AgentsOpinionFailure.noAnswer
    }

    // MARK: Project folders

    public var projects: [String] { preferences.agentProjects }
    /// False when the folder is not a full path, is already listed or the list is full.
    @discardableResult
    public func addProject(_ path: String) -> Bool { preferences.addAgentProject(path) }
    public func dropProject(_ path: String) { preferences.dropAgentProject(path) }

    // MARK: Scan

    public func scan() async {
        guard app.hasAgents, phase != .scanning, move != .planning, move != .moving, !isKeeping else { return }
        phase = .scanning
        move = .none
        dropOpinion()
        counts = nil; allFiles = []; allJobs = []; access = []; moveLines = []; keepNote = nil; needsScan = false
        isStopping = false
        defer { scanCallID = nil; isStopping = false }
        // The person's check wins: the background one ends first and its result is not used.
        backgroundDropped = true
        await endBackground()
        guard phase == .scanning else { return }
        do {
            let call = try await client.agentsScan(projects: preferences.agentProjects)
            scanCallID = call.id
            // Stop may have been pressed while the request was on its way.
            if isStopping { try? await client.cancel(call.id) }
            guard let answer = try await read(call, while: { self.phase == .scanning }) else { return }
            switch answer {
            case .done(let files, let jobs, let access, let d):
                show(files, jobs, access, d)
                report(files, jobs, complete: d.complete)
                if !d.cancelled, let watch = d.watch { onWatch?(watch) }
            case .error(let e):
                phase = e.code == agentsRulesMissingCode ? .rulesMissing
                    : e.code == "cancelled" ? .idle : .failed(Self.message(e))
            case .fault:
                phase = .failed(AgentsText.fault)
            }
        } catch {
            if phase == .scanning { phase = .failed(Self.describe(error)) }
        }
    }

    /// Whether a quiet check may start now. A new list would drop the answers of the model, so it waits for them.
    public var canCheckQuietly: Bool {
        app.hasAgents && !app.anyBusy && background == nil && phase != .scanning && move == .none && !isKeeping
            && !isAskingOpinion
    }

    /// The scheduled check. The screen stays as it is until the whole result is there, and a failure changes
    /// nothing. True when it ran to its end; false lets the scheduler try again.
    public func backgroundScan() async -> Bool {
        guard canCheckQuietly else { return false }
        backgroundStop = false
        backgroundDropped = false
        let task = Task { await runBackground() }
        background = task
        return await task.value
    }

    private func runBackground() async -> Bool {
        defer { background = nil; backgroundCallID = nil }
        do {
            let call = try await client.agentsScan(projects: preferences.agentProjects)
            backgroundCallID = call.id
            if backgroundStop { try? await client.cancel(call.id) }
            guard case .done(let files, let jobs, let access, let d) = try await read(call, while: { true }),
                  !backgroundDropped, !d.cancelled else { return false }
            report(files, jobs, complete: d.complete)
            if let watch = d.watch { onWatch?(watch) }
            // A question, a move or a Keep speaks about the list on the screen, so that list stays.
            if move == .none, !isKeeping {
                renewOpinion(for: files)
                show(files, jobs, access, d)
                needsScan = false
                keepNote = nil
            }
            return true
        } catch {
            return false
        }
    }

    /// The engine takes one check at a time, and what the person asks for comes first.
    private func endBackground() async {
        guard let task = background else { return }
        backgroundStop = true
        if let id = backgroundCallID { try? await client.cancel(id) }
        _ = await task.value
    }

    private enum Answer {
        case done([AgentsFile], [AgentsJob], [AgentsAccess], AgentsScanDone)
        case error(ErrorEvent)
        case fault
    }

    /// Nothing is handed on before the last event: half a list is never a result. Nil once `live` says that
    /// nobody waits for the answer.
    private func read(_ call: EngineCall, while live: () -> Bool) async throws -> Answer? {
        var files: [AgentsFile] = []
        var jobs: [AgentsJob] = []
        var access: [AgentsAccess] = []
        for try await ev in call.events {
            guard live() else { return nil }
            switch ev {
            case .agentsFile(let f) where files.count < AgentsLimits.files:
                files.append(f)
            case .agentsJob(let j) where jobs.count < AgentsLimits.jobs:
                jobs.append(j)
            case .agentsAccess(let a) where access.count < AgentsLimits.agents && !access.contains { $0.agent == a.agent }:
                access.append(a)
            case .agentsScanDone(let d) where d.files == files.count && d.jobs == jobs.count:
                return .done(files, jobs, access, d)
            case .error(let e):
                return .error(e)
            default:
                return .fault
            }
        }
        return live() ? .fault : nil
    }

    private func show(_ files: [AgentsFile], _ jobs: [AgentsJob], _ access: [AgentsAccess], _ d: AgentsScanDone) {
        allFiles = files; allJobs = jobs; self.access = access; counts = d
        if !d.cancelled { finishedAt = now() }
        phase = .results
    }

    // MARK: Findings for the alert

    private func report(_ files: [AgentsFile], _ jobs: [AgentsJob], complete: Bool) {
        let found = Self.keys(files, jobs)
        highKeys = complete ? found : nil
        onFindings?(found, complete)
    }

    /// Changes the list and says at once which keys ended by it. A raised file's key comes with the next scan.
    private func changeList(_ change: () -> Void) {
        let before = Self.keys(allFiles, allJobs)
        change()
        let after = Self.keys(allFiles, allJobs)
        let ended = before.subtracting(after)
        highKeys?.subtract(ended)
        if !ended.isEmpty { onEnded?(ended) }
    }

    /// One key per high finding that is not kept. It is a hash, so no path is stored with the alert state.
    private static func keys(_ files: [AgentsFile], _ jobs: [AgentsJob]) -> Set<String> {
        func key(_ place: String, _ hash: String, _ rule: String) -> String {
            SHA256.hash(data: Data("\(place)\u{0}\(hash)\u{0}\(rule)".utf8))
                .map { String(format: "%02x", $0) }.joined()
        }
        var out: Set<String> = []
        for f in files where !f.kept && !f.raised {
            for x in f.findings where x.severity == .high {
                out.insert(key(f.path.isEmpty ? f.displayPath : f.path, f.sha256, x.ruleID))
            }
        }
        // A finding marked `inFile` is already counted with its file.
        for j in jobs where !j.kept && !j.raised {
            for x in j.findings where x.severity == .high && !x.inFile {
                out.insert(j.kind == .cron ? key("cron", j.key, x.ruleID) : key(j.path, j.sha256, x.ruleID))
            }
        }
        return out
    }

    /// A click on an alert asks for the page; the screen takes the request once.
    public func askPage() { pageAsked = true }

    public func takePage() -> Bool {
        defer { if pageAsked { pageAsked = false } }
        return pageAsked
    }

    public func stop() async {
        guard phase == .scanning, !isStopping else { return }
        isStopping = true
        if let id = scanCallID { try? await client.cancel(id) }
    }

    /// The engine process ended.
    public func engineDidExit() {
        if case .asking = move { move = .none }
        dropOpinion()
        if phase != .idle { phase = .failed(EngineText.stopped) }
    }

    // MARK: Move to Trash

    /// Asks the engine for a plan. Nothing is moved until `confirm()`.
    public func plan(_ f: AgentsFile) async {
        guard app.hasAgents, move == .none, !isKeeping, choices(f).contains(.moveToTrash) else { return }
        move = .planning
        await endBackground()
        guard move == .planning, phase == .results else { move = .none; return }
        do {
            let call = try await client.agentsPlan(path: f.path, sha256: f.sha256)
            for try await ev in call.events {
                guard move == .planning, phase == .results else { break }
                switch ev {
                // The question names the file that was asked for, or there is none.
                case .agentsPlanReady(let p) where p.displayPath == f.displayPath:
                    move = .asking(.init(planID: p.planID, path: f.path, displayPath: p.displayPath, agent: p.agent,
                                         size: p.size, modified: p.modified, dryRun: dryRun))
                    return
                case .agentsPlanRefused(let r):
                    refused(f.displayPath, reason: r.reason, detail: r.detail)
                case .error(let e):
                    add(f.displayPath, Self.message(e))
                default:
                    add(f.displayPath, AgentsText.unplanned)
                }
                move = .none
                return
            }
            if move == .planning { add(f.displayPath, AgentsText.unplanned) }
        } catch {
            add(f.displayPath, Self.describe(error))
        }
        move = .none
    }

    public func cancel() {
        if case .asking = move { move = .none }
    }

    /// Runs the plan of the question. The state changes before the first wait, so a second press does nothing.
    public func confirm() async {
        guard app.hasAgents, case .asking(let p) = move, phase == .results else { return }
        move = .moving
        defer { move = .none }
        do {
            let call = try await client.agentsExecute(plan: p.planID, dryRun: p.dryRun)
            for try await ev in call.events {
                switch ev {
                case .agentsExecuteDone(let d): finish(p, d)
                case .error(let e): add(p.displayPath, Self.message(e))
                default: lost(p)
                }
                return
            }
            lost(p)
        } catch {
            lost(p)
        }
    }

    private func finish(_ p: AgentsMovePrompt, _ d: AgentsExecuteDone) {
        switch d.state {
        case .trashed:
            changeList {
                allFiles.removeAll { $0.path == p.path }
                allJobs.removeAll { $0.path == p.path }
            }
            dropOpinion(of: p.path)
            add(p.displayPath, d.detail.isEmpty ? AgentsText.moved : d.detail)
        case .wouldMove where p.dryRun:
            add(p.displayPath, AgentsText.wouldMove)
        case .wouldMove:
            lost(p)
        case .refused, .failed:
            refused(p.displayPath, reason: d.reason, detail: d.detail)
        }
    }

    private func lost(_ p: AgentsMovePrompt) {
        needsScan = true
        dropOpinion(of: p.path)
        add(p.displayPath, AgentsText.unknownMove)
    }

    /// The reasons that say the list is old or the file is not the one that was checked.
    private static let stale: Set<String> = ["changed", "not-scanned", "expired", "used", "unknown-plan", "changed-during-trash"]

    private func refused(_ place: String, reason: String, detail: String) {
        if Self.stale.contains(reason) { needsScan = true }
        add(place, detail.isEmpty ? AgentsText.unplanned : detail)
    }

    private func add(_ place: String, _ text: String) {
        moveLines.append(.init(id: moveLines.count, displayPath: place, text: text))
    }

    // MARK: Keep

    public func keep(_ f: AgentsFile) async {
        guard choices(f).contains(.keep) else { return }
        await ignore(.add, .init(path: f.path, sha256: f.sha256))
    }

    public func keep(_ j: AgentsJob) async {
        guard choices(j).contains(.keep) else { return }
        switch j.kind {
        case .cron: await ignore(.add, .init(key: j.key))
        case .launchd: await ignore(.add, .init(path: j.path, sha256: j.sha256))
        case .hook, .task: if let f = file(of: j) { await keep(f) }
        }
    }

    public func raiseAgain(_ entry: AgentsKeepEntry) async { await ignore(.raise, entry) }

    public func raiseAgain(_ f: AgentsFile) async {
        guard f.kept else { return }
        await ignore(.raise, .init(path: f.path, sha256: f.sha256))
    }

    public func raiseAgain(_ j: AgentsJob) async {
        guard j.kept else { return }
        if j.kind == .cron { await ignore(.raise, .init(key: j.key)) } else { await ignore(.raise, .init(path: j.path, sha256: j.sha256)) }
    }

    /// Reads the keep list.
    public func loadKept() async { await ignore(.list, nil) }

    private func ignore(_ action: AgentsIgnoreAction, _ entry: AgentsKeepEntry?) async {
        guard app.hasAgents, !isKeeping, phase != .scanning, move != .planning, move != .moving else { return }
        // A Keep of a file drops the engine's plan, so the question goes too.
        cancel()
        isKeeping = true
        keepNote = nil
        defer { isKeeping = false }
        if action != .list { await endBackground() }
        do {
            let call = try await client.agentsIgnore(action, entry: entry)
            for try await ev in call.events {
                switch ev {
                case .agentsIgnoreDone(let d): apply(d.entries)
                case .error(let e): keepNote = Self.message(e)
                default: keepNote = AgentsText.fault
                }
                return
            }
            keepNote = AgentsText.fault
        } catch {
            keepNote = Self.describe(error)
        }
    }

    /// The engine's list is the truth about what is kept.
    private func apply(_ entries: [AgentsKeepEntry]) {
        keptEntries = entries
        let files = Set(entries.filter { $0.key.isEmpty }.map { $0.path + "\u{0}" + $0.sha256 })
        let keys = Set(entries.map(\.key).filter { !$0.isEmpty })
        for f in allFiles where files.contains(Self.opinionKey(f)) { opinionLines[Self.opinionKey(f)] = nil }
        changeList {
            for i in allFiles.indices {
                let f = allFiles[i], kept = files.contains(f.path + "\u{0}" + f.sha256)
                allFiles[i].raised = !kept && (f.kept || f.raised)
                allFiles[i].kept = kept
            }
            for i in allJobs.indices {
                let j = allJobs[i]
                let kept = j.kind == .cron ? keys.contains(j.key) : files.contains(j.path + "\u{0}" + j.sha256)
                allJobs[i].raised = !kept && (j.kept || j.raised)
                allJobs[i].kept = kept
            }
        }
    }

    private static func message(_ e: ErrorEvent) -> String {
        e.message.isEmpty ? AgentsText.fault : AgentsText.visible(e.message)
    }

    private static func describe(_ error: Error) -> String {
        switch error as? EngineError {
        case .engine(_, let m): AgentsText.visible(m)
        case .engineExited: EngineText.stopped
        default: AgentsText.fault
        }
    }
}
