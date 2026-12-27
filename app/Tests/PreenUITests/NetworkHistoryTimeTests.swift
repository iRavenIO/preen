import AppKit
import Foundation
import Testing
@testable import PreenKit
@testable import PreenUI

/// The time of a recorded request is never cut: a day of another year is the longest.
@MainActor
struct NetworkHistoryTimeTests {
    @Test func aDayOfTheYearBeforeFitsItsColumn() throws {
        let calendar = Calendar.current
        let now = try #require(calendar.date(from: DateComponents(year: 2027, month: 1, day: 15, hour: 9)))
        let then = try #require(calendar.date(from: DateComponents(year: 2026, month: 9, day: 28, hour: 8, minute: 50)))
        let font = NSFont.monospacedDigitSystemFont(ofSize: 12, weight: .regular)
        func width(_ s: String) -> CGFloat { (s as NSString).size(withAttributes: [.font: font]).width }
        let narrow = NetworkHistorySheet.timeLines(then, now: now, narrow: true)
        #expect(narrow.count == 2 && narrow[0].contains("2026"))
        for line in narrow { #expect(width(line) <= NetworkHistorySheet.narrowTime, "\(line)") }
        let wide = NetworkHistorySheet.timeLines(then, now: now, narrow: false)
        #expect(wide.count == 1)
        for line in wide { #expect(width(line) <= NetworkHistorySheet.widths[0], "\(line)") }
    }
}
