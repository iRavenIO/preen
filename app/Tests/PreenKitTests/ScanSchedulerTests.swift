import Foundation
import Testing
@testable import PreenKit

// The scan scheduler: a fake clock, an in-memory store and a UTC calendar. The runners only count.

@MainActor private var schedulerKeep: [AnyObject] = []

private let utc: Calendar = {
    var c = Calendar(identifier: .gregorian)
    c.timeZone = TimeZone(identifier: "UTC")!
    return c
}()

private func at(_ y: Int, _ mo: Int, _ d: Int, _ h: Int = 0, _ mi: Int = 0) -> Date {
    utc.date(from: DateComponents(year: y, month: mo, day: d, hour: h, minute: mi))!
}

/// A clock the test sets by hand.
private final class HandClock: @unchecked Sendable {
    private let lock = NSLock()
    private var t: Date
    init(_ t: Date) { self.t = t }
    var date: Date { get { lock.withLock { t } } set { lock.withLock { t = newValue } } }
}

/// What the runners saw, kept on the main actor.
@MainActor private final class Count {
    var n = 0
    var list: [Bool] = []
    var c: CheckedContinuation<Void, Never>?
}

/// Only Cleanup size on, daily at 12:00; the others off.
private func onlySize(_ s: ScheduleSetting = ScheduleSetting(.daily, hour: 12, minute: 0)) -> ScanSchedules {
    var x = ScanSchedules()
    x.protectionQuick = ScheduleSetting(.off)
    x.agentCheck = ScheduleSetting(.off)
    x.cleanupSize = s
    return x
}

@MainActor
private func makeScheduler(_ store: MemoryPreferenceStore, _ clock: HandClock,
                           schedules: ScanSchedules? = nil) -> ScanScheduler {
    if let schedules { schedules.save(to: store) }
    let s = ScanScheduler(store: store, ticker: MemoryClock(), now: { clock.date }, calendar: utc)
    schedulerKeep.append(s)
    return s
}

@MainActor
@Suite(.timeLimit(.minutes(1))) struct ScanSchedulerTests {

    @Test func dueRunnerRunsOnceAndSavesTheTime() async {
        let store = MemoryPreferenceStore()
        let clock = HandClock(at(2026, 5, 1, 8))
        let s = makeScheduler(store, clock, schedules: onlySize())
        let runs = Count()
        s.setRunner(.cleanupSize) { runs.n += 1; return true }
        await s.check()
        #expect(runs.n == 0)
        clock.date = at(2026, 5, 1, 12, 1)
        await s.check()
        await s.check()
        #expect(runs.n == 1)
        #expect(s.lastRuns[.cleanupSize] == at(2026, 5, 1, 12, 1))
        #expect(ScanSchedules.loadLastRuns(from: store)[.cleanupSize] == at(2026, 5, 1, 12, 1))
    }

    @Test func putOffRunIsTriedAgain() async {
        let store = MemoryPreferenceStore()
        let clock = HandClock(at(2026, 5, 1, 8))
        let s = makeScheduler(store, clock, schedules: onlySize())
        let answers = Count(); answers.list = [false, true]
        let runs = Count()
        s.setRunner(.cleanupSize) { runs.n += 1; return answers.list.removeFirst() }
        clock.date = at(2026, 5, 1, 12, 1)
        await s.check()
        #expect(runs.n == 1)
        #expect(s.lastRuns[.cleanupSize] == nil)
        #expect(ScanSchedules.loadLastRuns(from: store).isEmpty)
        clock.date = at(2026, 5, 1, 12, 2)
        await s.check()
        #expect(runs.n == 2)
        #expect(s.lastRuns[.cleanupSize] == at(2026, 5, 1, 12, 2))
        await s.check()
        #expect(runs.n == 2)
    }

    @Test func kindWithoutRunnerIsSkipped() async {
        let store = MemoryPreferenceStore()
        let clock = HandClock(at(2026, 5, 1, 8))
        var x = onlySize()
        x.protectionQuick = ScheduleSetting(.daily, hour: 12, minute: 0)
        let s = makeScheduler(store, clock, schedules: x)
        let runs = Count()
        s.setRunner(.cleanupSize) { runs.n += 1; return true }
        #expect(s.hasRunner(.cleanupSize))
        #expect(!s.hasRunner(.protectionQuick))
        clock.date = at(2026, 5, 1, 12, 1)
        await s.check()
        #expect(runs.n == 1)
        #expect(s.lastRuns[.protectionQuick] == nil)
        #expect(s.lastRuns[.cleanupSize] != nil)
    }

    @Test func offIsNeverRun() async {
        let store = MemoryPreferenceStore()
        let clock = HandClock(at(2026, 5, 1, 8))
        let s = makeScheduler(store, clock, schedules: onlySize(ScheduleSetting(.off)))
        let runs = Count()
        s.setRunner(.cleanupSize) { runs.n += 1; return true }
        for day in 1...10 {
            clock.date = at(2026, 5, day, 12, 30)
            await s.check()
        }
        #expect(runs.n == 0)
        #expect(s.lastRuns.isEmpty)
    }

    @Test func sleptThroughManySlotsRunsOnce() async {
        let store = MemoryPreferenceStore()
        let clock = HandClock(at(2026, 5, 1, 8))
        let s = makeScheduler(store, clock, schedules: onlySize())
        let runs = Count()
        s.setRunner(.cleanupSize) { runs.n += 1; return true }
        clock.date = at(2026, 5, 1, 12, 1)
        await s.check()
        #expect(runs.n == 1)
        // The Mac slept five days.
        clock.date = at(2026, 5, 6, 15)
        await s.check()
        await s.check()
        #expect(runs.n == 2)
        #expect(s.lastRuns[.cleanupSize] == at(2026, 5, 6, 15))
    }

    @Test func lastRunsSurviveANewScheduler() async {
        let store = MemoryPreferenceStore()
        let clock = HandClock(at(2026, 5, 1, 8))
        let first = makeScheduler(store, clock, schedules: onlySize())
        first.setRunner(.cleanupSize) { true }
        clock.date = at(2026, 5, 1, 12, 1)
        await first.check()
        let second = makeScheduler(store, clock)
        #expect(second.lastRuns[.cleanupSize] == at(2026, 5, 1, 12, 1))
        let runs = Count()
        second.setRunner(.cleanupSize) { runs.n += 1; return true }
        await second.check()
        #expect(runs.n == 0)
    }

    @Test func settingsAreSaved() {
        let store = MemoryPreferenceStore()
        let clock = HandClock(at(2026, 5, 1, 8))
        let s = makeScheduler(store, clock)
        #expect(s.schedules == ScanSchedules())
        s.schedules[.cleanupSize] = ScheduleSetting(.weekly, hour: 9, minute: 30, weekday: 4)
        s.schedules[.agentCheck].frequency = .off
        let loaded = ScanSchedules.load(from: store)
        #expect(loaded.cleanupSize == ScheduleSetting(.weekly, hour: 9, minute: 30, weekday: 4))
        #expect(loaded.agentCheck.frequency == .off)
        #expect(makeScheduler(store, clock).schedules == loaded)
    }

    @Test func secondCheckWhileRunningDoesNothing() async {
        let store = MemoryPreferenceStore()
        let clock = HandClock(at(2026, 5, 1, 8))
        let s = makeScheduler(store, clock, schedules: onlySize())
        let runs = Count()
        let release = Count()
        s.setRunner(.cleanupSize) {
            runs.n += 1
            await withCheckedContinuation { release.c = $0 }
            return true
        }
        clock.date = at(2026, 5, 1, 12, 1)
        let first = Task { await s.check() }
        await waitUntil("the run to start") { s.running.contains(.cleanupSize) && release.c != nil }
        await s.check()
        #expect(runs.n == 1)
        #expect(s.lastRuns[.cleanupSize] == nil)
        release.c?.resume()
        await first.value
        #expect(runs.n == 1)
        #expect(s.running.isEmpty)
        #expect(s.lastRuns[.cleanupSize] != nil)
    }
}
