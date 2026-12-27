import Foundation
import Testing
@testable import PreenKit

@Suite struct WhenTextTests {
    private let zone = TimeZone(secondsFromGMT: 2 * 3600)!

    private func date(_ s: String) -> Date { ISO8601DateFormatter().date(from: s)! }

    @Test func todayYesterdayAndEarlier() {
        let now = date("2026-12-23T00:30:00+02:00")
        func when(_ d: Date) -> String { NetworkText.when(d, now: now, timeZone: zone) }
        let today = date("2026-12-23T00:05:00+02:00")
        let yesterday = date("2026-12-22T23:55:00+02:00")
        let earlier = date("2026-12-21T23:55:00+02:00")
        #expect(when(today) == DateText.time(today, timeZone: zone))
        #expect(when(yesterday) == "Yesterday, " + DateText.time(yesterday, timeZone: zone))
        #expect(when(earlier).hasPrefix("21 December, "))
        // Another year is named.
        #expect(when(date("2025-01-15T12:00:00+02:00")).hasPrefix("15 January 2025, "))
    }

    @Test func aRecordedRequestHasItsDateInWords() {
        // Noon in the zone of the Mac, so the day is the same wherever the test runs.
        func noon(_ year: Int, _ month: Int, _ day: Int) -> Date {
            Calendar.current.date(from: DateComponents(year: year, month: month, day: day, hour: 12))!
        }
        let now = noon(2026, 12, 23)
        #expect(NetworkText.dateTime(noon(2026, 6, 15), now: now).hasPrefix("15 June, "))
        #expect(NetworkText.dateTime(noon(2025, 6, 15), now: now).hasPrefix("15 June 2025, "))
    }
}
