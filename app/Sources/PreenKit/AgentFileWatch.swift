import Darwin
import Foundation

/// One changed path as the system reported it. Only the name is read, never the content.
public struct FolderChange: Sendable, Equatable {
    public var path: String
    /// The path is a folder that got a new name or place, so its files get no report of their own.
    public var movedFolder: Bool
    /// The system dropped reports, so anything below may have changed.
    public var mustScan: Bool

    public init(_ path: String, movedFolder: Bool = false, mustScan: Bool = false) {
        self.path = path; self.movedFolder = movedFolder; self.mustScan = mustScan
    }
}

/// Watches folders and files and hands over the changed paths.
@MainActor
public protocol FolderWatching: AnyObject {
    /// Replaces what was watched before.
    func start(_ paths: [String], changed: @escaping @Sendable ([FolderChange]) -> Void)
    func stop()
}

/// While Preen runs, a changed agent file is checked soon after: 10 seconds after
/// the last change and at the latest a minute after the first one, at most one check in 5 minutes, never beside
/// a running check. The agents rewrite single files such as `~/.claude.json` all the time, so when only those
/// (`AgentsWatch.files`) changed, the check waits for 30 minutes since the one before. It is off when the daily agent check is off.
/// What to watch is only known from a check. So after a start, and after it is switched on again, one quiet check
/// runs a minute later when nothing is watched yet.
@MainActor
public final class AgentFileWatch {
    static let quiet: TimeInterval = 10
    static let latest: TimeInterval = 60
    static let apart: TimeInterval = 300
    static let filesApart: TimeInterval = 1800
    static let afterStart: TimeInterval = 60
    static let retryAfter: TimeInterval = 300

    private let watcher: any FolderWatching
    private let ticker: any MemoryTicker
    private let now: @Sendable () -> Date
    private let busy: @MainActor () -> Bool
    private let check: @MainActor () async -> Bool

    private var enabled = false
    private var watch: AgentsWatch?
    /// A report of a stream that was stopped or replaced is not used.
    private var generation = 0
    private var firstChange: Date?
    private var lastChange: Date?
    private var lastStart: Date?
    /// Whether a waiting change is more than a rewrite of a watched file.
    private var folderChanged = false
    private var loop: Task<Void, Never>?
    /// The loop's wait, ended early when a change makes the check due sooner.
    private var pause: Task<Void, Never>?
    /// The wait for the first check, while nothing is watched.
    private var first: Task<Void, Never>?

    /// `check` runs one quiet check and says whether it ran to its end. `busy` says that one cannot start now.
    public init(watcher: any FolderWatching, ticker: any MemoryTicker = SystemTicker(),
                now: @escaping @Sendable () -> Date = Date.init,
                busy: @escaping @MainActor () -> Bool, check: @escaping @MainActor () async -> Bool) {
        self.watcher = watcher; self.ticker = ticker; self.now = now; self.busy = busy; self.check = check
    }

    /// Follows the daily agent check of the schedules, now and on each change.
    public func follow(_ scans: ScanScheduler) {
        let on = withObservationTracking { scans.schedules.agentCheck.frequency != .off } onChange: { [weak self, weak scans] in
            Task { @MainActor in if let self, let scans { self.follow(scans) } }
        }
        setEnabled(on)
    }

    /// Off forgets what was watched: it starts again after the next check.
    public func setEnabled(_ on: Bool) {
        let turnedOn = on && !enabled
        enabled = on
        if !on { stop() } else if turnedOn && watch == nil { checkFirst() }
    }

    private func checkFirst(after start: TimeInterval = AgentFileWatch.afterStart) {
        first?.cancel()
        first = Task { [weak self, ticker] in
            var wait = start
            while true {
                do { try await ticker.sleep(.seconds(wait)) } catch { return }
                guard let self, !Task.isCancelled, self.enabled, self.watch == nil else { return }
                if self.busy() { wait = Self.quiet; continue }
                // The check hands over what to watch, which must not cancel the check itself.
                self.first = nil
                self.lastStart = self.now()
                _ = await self.check()
                // A check that failed gave nothing to watch: try again later.
                if self.enabled, self.watch == nil, self.first == nil { self.checkFirst(after: Self.retryAfter) }
                return
            }
        }
    }

    /// What a finished check says to watch.
    public func take(_ new: AgentsWatch) {
        guard enabled, new != watch else { return }
        first?.cancel()
        first = nil
        watch = new
        generation += 1
        watcher.stop()
        let paths = new.folders + new.files
        guard !paths.isEmpty else { return }
        let current = generation
        watcher.start(paths) { [weak self] changes in
            Task { @MainActor in self?.changed(changes, current) }
        }
    }

    public func stop() {
        generation += 1
        watcher.stop()
        watch = nil
        loop?.cancel()
        loop = nil
        pause?.cancel()
        first?.cancel()
        first = nil
        firstChange = nil; lastChange = nil; folderChanged = false
    }

    private func changed(_ changes: [FolderChange], _ from: Int) {
        guard enabled, from == generation, let watch else { return }
        let counted = changes.filter { Self.counts($0, watch) }
        guard !counted.isEmpty else { return }
        let t = now()
        let folder = counted.contains { c in
            c.mustScan || !watch.files.contains { $0.caseInsensitiveCompare(c.path) == .orderedSame }
        }
        // The first folder change starts its own minute, and takes the waiting file changes with it.
        if folder, !folderChanged {
            folderChanged = true
            firstChange = t
            pause?.cancel()
        }
        firstChange = firstChange ?? t
        lastChange = t
        guard loop == nil else { return }
        loop = Task { [weak self] in await self?.wait() }
    }

    /// Waits until the remembered change is due and checks, until none is left.
    private func wait() async {
        while !Task.isCancelled, let first = firstChange, let last = lastChange {
            var due = min(last.addingTimeInterval(Self.quiet), first.addingTimeInterval(Self.latest))
            if let lastStart { due = max(due, lastStart.addingTimeInterval(folderChanged ? Self.apart : Self.filesApart)) }
            var left = due.timeIntervalSince(now())
            if left <= 0, busy() { left = Self.quiet }
            if left > 0 {
                let sleep = Task { [ticker] in _ = try? await ticker.sleep(.seconds(left)) }
                pause = sleep
                await sleep.value
                continue
            }
            let folder = folderChanged
            firstChange = nil; lastChange = nil; folderChanged = false
            lastStart = now()
            let ran = await check()
            // A stop during the check ended this loop, and a new one may have begun.
            if Task.isCancelled { return }
            // A check that did not end is tried again after the usual pause.
            if !ran {
                firstChange = firstChange ?? first; lastChange = lastChange ?? last
                folderChanged = folderChanged || folder
            }
        }
        if !Task.isCancelled { loop = nil }
    }

    // MARK: What counts

    /// Whether a change could be a change of a place. Session history and logs are not.
    static func counts(_ c: FolderChange, _ w: AgentsWatch) -> Bool {
        if c.mustScan { return true }
        let path = parts(c.path)
        if w.home.contains(where: { matches(parts($0)[...], path[...], orAbove: c.movedFolder) }) { return true }
        for root in w.projects {
            let r = parts(root)
            guard path.count > r.count, zip(r, path).allSatisfy({ $0.caseInsensitiveCompare($1) == .orderedSame })
            else { continue }
            let rel = path.dropFirst(r.count)
            if rel.dropLast().contains(where: w.skip.contains) { continue }
            for pattern in w.inside {
                let p = parts(pattern)
                if matches((["**"] + p)[...], rel, orAbove: false) { return true }
                // A moved folder may bring a place with it when it is one of the folders a place is in.
                if c.movedFolder, let name = rel.last,
                   p.dropLast().contains(where: { $0 != "**" && $0 != "*" && fits($0, name) }) { return true }
            }
        }
        return false
    }

    private static func parts(_ path: String) -> [String] { path.split(separator: "/").map(String.init) }

    private static func fits(_ pattern: String, _ name: String) -> Bool {
        fnmatch(pattern, name, FNM_CASEFOLD) == 0
    }

    /// `**` is any number of names. With `orAbove`, a path that a matching one could be below counts too.
    private static func matches(_ pattern: ArraySlice<String>, _ path: ArraySlice<String>, orAbove: Bool) -> Bool {
        guard let seg = pattern.first else { return path.isEmpty }
        if path.isEmpty { return orAbove || pattern.allSatisfy { $0 == "**" } }
        if seg == "**" {
            return matches(pattern.dropFirst(), path, orAbove: orAbove)
                || matches(pattern, path.dropFirst(), orAbove: orAbove)
        }
        return fits(seg, path.first!) && matches(pattern.dropFirst(), path.dropFirst(), orAbove: orAbove)
    }
}
