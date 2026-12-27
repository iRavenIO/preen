import Foundation
import Observation

/// One scheduled scan. True when it ran; false when it was put off, so the next check tries again.
public typealias ScheduledRun = @MainActor @Sendable () async -> Bool

/// Checks the scan schedules once a minute and runs the scans that are due. A scheduled scan only
/// measures: it never cleans and never makes a plan. A kind without a runner is skipped.
@MainActor
@Observable
public final class ScanScheduler {
    /// How often the schedules are checked.
    public static let every: Duration = .seconds(60)

    /// The person's schedules, saved on each change.
    public var schedules: ScanSchedules {
        didSet {
            guard schedules != oldValue else { return }
            schedules.save(to: store)
        }
    }
    /// The time each scan last ran.
    public private(set) var lastRuns: [ScheduleKind: Date]
    /// The scans running now.
    public private(set) var running: Set<ScheduleKind> = []
    /// The time the scheduler was made: the start of the app.
    public let launch: Date

    @ObservationIgnored private var runners: [ScheduleKind: ScheduledRun] = [:]
    @ObservationIgnored private var checking = false
    @ObservationIgnored private let store: any PreferenceStore
    @ObservationIgnored private let ticker: any MemoryTicker
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private let calendar: Calendar
    @ObservationIgnored private var loop: Task<Void, Never>?

    public init(store: PreferenceStore, ticker: any MemoryTicker = SystemTicker(),
                now: @escaping @Sendable () -> Date = Date.init, calendar: Calendar = .current) {
        self.store = store; self.ticker = ticker; self.now = now; self.calendar = calendar
        schedules = ScanSchedules.load(from: store)
        lastRuns = ScanSchedules.loadLastRuns(from: store)
        launch = now()
    }

    public func setRunner(_ kind: ScheduleKind, _ run: @escaping ScheduledRun) {
        runners[kind] = run
    }

    public func hasRunner(_ kind: ScheduleKind) -> Bool {
        runners[kind] != nil
    }

    /// Runs one scan outside its times, under the same lock as the scheduled one. False when it did not run.
    public func runNow(_ kind: ScheduleKind) async -> Bool {
        guard let run = runners[kind], !running.contains(kind) else { return false }
        running.insert(kind)
        let ran = await run()
        running.remove(kind)
        if ran {
            lastRuns[kind] = now()
            ScanSchedules.saveLastRuns(lastRuns, to: store)
        }
        return ran
    }

    /// Runs each due scan, one at a time. A check while another is in flight returns at once.
    public func check() async {
        guard !checking else { return }
        checking = true
        defer { checking = false }
        let due = schedules.due(now: now(), lastRun: lastRuns, launch: launch, calendar: calendar)
        for kind in ScheduleKind.allCases where due.contains(kind) {
            _ = await runNow(kind)
        }
    }

    /// Starts the one loop. A second call does nothing.
    public func start() {
        guard loop == nil else { return }
        loop = Task { [weak self] in
            while !Task.isCancelled {
                guard let self else { return }
                await self.check()
                do { try await self.ticker.sleep(Self.every) } catch { return }
            }
        }
    }

    public func stop() {
        loop?.cancel()
        loop = nil
    }
}
