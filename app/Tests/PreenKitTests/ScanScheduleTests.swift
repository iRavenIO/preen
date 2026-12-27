import Foundation
import Testing
@testable import PreenKit

struct ScanScheduleTests {
    let cal: Calendar = {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = TimeZone(identifier: "America/New_York")!
        return c
    }()
    func d(_ y: Int, _ mo: Int, _ day: Int, _ h: Int = 0, _ mi: Int = 0) -> Date {
        cal.date(from: DateComponents(year: y, month: mo, day: day, hour: h, minute: mi))!
    }
    /// Only Protection on, daily at 12:00.
    func only(_ s: ScheduleSetting) -> ScanSchedules {
        var x = ScanSchedules()
        x.protectionQuick = s
        x.agentCheck = ScheduleSetting(.off)
        x.cleanupSize = ScheduleSetting(.off)
        return x
    }
    func due(_ x: ScanSchedules, now: Date, last: Date?, launch: Date) -> [ScheduleKind] {
        x.due(now: now, lastRun: last.map { [.protectionQuick: $0] } ?? [:], launch: launch, calendar: cal)
    }

    @Test func defaults() {
        let s = ScanSchedules()
        #expect(s.protectionQuick.frequency == .daily)
        #expect(s.agentCheck.frequency == .daily)
        #expect(s.cleanupSize.frequency == .weekly)
    }

    @Test func dailyDueAfterSlotOnly() {
        let s = only(ScheduleSetting(.daily, hour: 12))
        let launch = d(2026, 5, 1, 8)
        let last = d(2026, 5, 1, 12)
        #expect(due(s, now: d(2026, 5, 2, 11, 59), last: last, launch: launch).isEmpty)
        #expect(due(s, now: d(2026, 5, 2, 12, 0), last: last, launch: launch) == [.protectionQuick])
        #expect(due(s, now: d(2026, 5, 2, 12, 1), last: d(2026, 5, 2, 12, 0), launch: launch).isEmpty)
    }

    @Test func offIsNeverDue() {
        let s = only(ScheduleSetting(.off))
        #expect(due(s, now: d(2026, 5, 9, 12), last: d(2026, 1, 1), launch: d(2026, 5, 1)).isEmpty)
    }

    @Test func missedAtStartLessThanADayWaits() {
        let s = only(ScheduleSetting(.daily, hour: 12))
        // the slot of May 2, 12:00 passed while the app was off; it starts May 2, 20:00
        let launch = d(2026, 5, 2, 20)
        let last = d(2026, 5, 1, 12)
        #expect(due(s, now: launch, last: last, launch: launch).isEmpty)
        #expect(due(s, now: d(2026, 5, 3, 11, 59), last: last, launch: launch).isEmpty)
        #expect(due(s, now: d(2026, 5, 3, 12), last: last, launch: launch) == [.protectionQuick])
    }

    @Test func missedAtStartMoreThanADayRuns() {
        let s = only(ScheduleSetting(.daily, hour: 12))
        let last = d(2026, 5, 1, 12)
        let launch = d(2026, 5, 4, 8)          // the slot of May 2 is 44 hours late
        #expect(due(s, now: launch, last: last, launch: launch) == [.protectionQuick])
        // exactly a day late is not more than a day
        let edge = d(2026, 5, 3, 12)
        #expect(due(s, now: edge, last: last, launch: edge).isEmpty)
    }

    @Test func neverRunWaitsForNextSlot() {
        let s = only(ScheduleSetting(.daily, hour: 12))
        let launch = d(2026, 5, 2, 20)
        #expect(due(s, now: launch, last: nil, launch: launch).isEmpty)
        #expect(due(s, now: d(2026, 5, 3, 12), last: nil, launch: launch) == [.protectionQuick])
    }

    @Test func asleepAcrossManySlotsGivesOneRun() {
        let s = only(ScheduleSetting(.daily, hour: 12))
        let launch = d(2026, 5, 1, 8)
        let last = d(2026, 5, 1, 12)
        let wake = d(2026, 5, 9, 9)
        #expect(due(s, now: wake, last: last, launch: launch) == [.protectionQuick])
        // after that one run is recorded, nothing more is due until the next slot
        #expect(due(s, now: wake.addingTimeInterval(60), last: wake, launch: launch).isEmpty)
        #expect(due(s, now: d(2026, 5, 9, 12), last: wake, launch: launch) == [.protectionQuick])
    }

    @Test func weeklyWeekday() {
        // 2026-05-04 is a Monday; weekday 2
        let s = only(ScheduleSetting(.weekly, hour: 9, minute: 30, weekday: 2))
        let launch = d(2026, 5, 1, 8)
        let last = d(2026, 5, 4, 9, 30)
        #expect(due(s, now: d(2026, 5, 10, 23), last: last, launch: launch).isEmpty)
        #expect(due(s, now: d(2026, 5, 11, 9, 29), last: last, launch: launch).isEmpty)
        #expect(due(s, now: d(2026, 5, 11, 9, 30), last: last, launch: launch) == [.protectionQuick])
        // weekly, missed by less than a day at start waits; by more runs
        #expect(due(s, now: d(2026, 5, 11, 20), last: last, launch: d(2026, 5, 11, 20)).isEmpty)
        #expect(due(s, now: d(2026, 5, 13, 8), last: last, launch: d(2026, 5, 13, 8)) == [.protectionQuick])
    }

    @Test func springForwardDay() {
        // 2026-03-08: New York clocks jump from 02:00 to 03:00; the day has 23 hours
        let s = only(ScheduleSetting(.daily, hour: 12))
        let launch = d(2026, 3, 1)
        let last = d(2026, 3, 7, 12)
        #expect(due(s, now: d(2026, 3, 8, 11, 59), last: last, launch: launch).isEmpty)
        #expect(due(s, now: d(2026, 3, 8, 12), last: last, launch: launch) == [.protectionQuick])
        #expect(due(s, now: d(2026, 3, 8, 12, 30), last: d(2026, 3, 8, 12), launch: launch).isEmpty)
        #expect(due(s, now: d(2026, 3, 9, 12), last: d(2026, 3, 8, 12), launch: launch) == [.protectionQuick])
    }

    @Test func slotInTheSkippedHourRunsOnce() {
        // 02:30 does not exist on 2026-03-08; it must still run once and not twice
        let s = only(ScheduleSetting(.daily, hour: 2, minute: 30))
        let launch = d(2026, 3, 1)
        let last = d(2026, 3, 7, 3)
        let now = d(2026, 3, 8, 4)
        #expect(due(s, now: now, last: last, launch: launch) == [.protectionQuick])
        #expect(due(s, now: d(2026, 3, 8, 12), last: now, launch: launch).isEmpty)
    }

    @Test func fallBackDay() {
        // 2026-11-01: 01:00 to 02:00 happens twice; the day has 25 hours
        let s = only(ScheduleSetting(.daily, hour: 1, minute: 30))
        let launch = d(2026, 10, 25)
        let last = d(2026, 10, 31, 1, 30)
        let first = Date(timeIntervalSince1970: d(2026, 11, 1).timeIntervalSince1970 + 5400)  // 01:30 EDT
        let r1 = due(s, now: first.addingTimeInterval(60), last: last, launch: launch)
        #expect(r1 == [.protectionQuick])
        // once it ran at the first 01:30, the repeated hour does not run it again
        let again = first.addingTimeInterval(3600 + 60)
        #expect(due(s, now: again, last: first.addingTimeInterval(60), launch: launch).isEmpty)
    }

    @Test func eachScheduleIsIndependent() {
        let s = ScanSchedules()
        let now = d(2026, 5, 5, 13)   // Tuesday, after the slots of all three
        let launch = d(2026, 5, 5, 8)
        let last: [ScheduleKind: Date] = [.protectionQuick: d(2026, 5, 5, 12, 5), .agentCheck: d(2026, 5, 4, 12, 15),
                                          .cleanupSize: d(2026, 5, 4, 12, 30)]
        #expect(s.due(now: now, lastRun: last, launch: launch, calendar: cal) == [.agentCheck])
    }

    @Test func settingsRoundTrip() {
        let store = MemoryPreferenceStore()
        #expect(ScanSchedules.load(from: store) == ScanSchedules())
        var s = ScanSchedules()
        s[.agentCheck] = ScheduleSetting(.weekly, hour: 7, minute: 5, weekday: 6)
        s.save(to: store)
        #expect(ScanSchedules.load(from: store) == s)
        let runs: [ScheduleKind: Date] = [.cleanupSize: Date(timeIntervalSince1970: 1_700_000_000)]
        ScanSchedules.saveLastRuns(runs, to: store)
        #expect(ScanSchedules.loadLastRuns(from: store) == runs)
    }
}
