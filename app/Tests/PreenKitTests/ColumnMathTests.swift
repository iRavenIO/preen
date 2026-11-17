import Foundation
import Testing
@testable import PreenKit

// The arithmetic of the Overview's layout in columns. On macOS 26 SwiftUI asked the layout for its size with
// a width without end; the count of columns was made from it and the app stopped (crash of 0.1.1, 2026-11-16).
// Nothing here may trap, whatever width is offered.

struct ColumnMathTests {
    @Test func aWidthWithoutEndOrNotANumberIsOneColumnWide() {
        for offered in [Double.infinity, -Double.infinity, Double.nan, Double.signalingNaN, 0, -1, -Double.greatestFiniteMagnitude] {
            #expect(ColumnMath.usableWidth(offered, minColumn: 380) == 380, "offered \(offered)")
        }
        #expect(ColumnMath.usableWidth(nil, minColumn: 380) == 380)
        #expect(ColumnMath.usableWidth(900, minColumn: 380) == 900)
        #expect(ColumnMath.usableWidth(Double.greatestFiniteMagnitude, minColumn: 380) == Double.greatestFiniteMagnitude)
    }

    @Test func aColumnThatIsNotAWidthStillGivesAWidth() {
        for minColumn in [Double.infinity, Double.nan, 0, -5] {
            #expect(ColumnMath.usableWidth(nil, minColumn: minColumn) == 1, "min column \(minColumn)")
            #expect(ColumnMath.usableWidth(Double.infinity, minColumn: minColumn) == 1, "min column \(minColumn)")
        }
    }

    @Test func theCountOfColumnsNeverTraps() {
        let odd: [Double] = [.infinity, -.infinity, .nan, .signalingNaN, 0, -1, -1e300, 1e300, .greatestFiniteMagnitude,
                             .leastNonzeroMagnitude, 379, 380, 381]
        for width in odd {
            for minColumn in odd {
                for spacing in odd {
                    let n = ColumnMath.columns(width: width, minColumn: minColumn, spacing: spacing)
                    #expect(n >= 1 && n <= ColumnMath.maxColumns, "width \(width), min \(minColumn), spacing \(spacing) gave \(n)")
                }
            }
        }
    }

    @Test func theCountOfColumnsIsWhatFits() {
        #expect(ColumnMath.columns(width: 379, minColumn: 380, spacing: 16) == 1)
        #expect(ColumnMath.columns(width: 380, minColumn: 380, spacing: 16) == 1)
        #expect(ColumnMath.columns(width: 775, minColumn: 380, spacing: 16) == 1)
        #expect(ColumnMath.columns(width: 776, minColumn: 380, spacing: 16) == 2)
        #expect(ColumnMath.columns(width: 1172, minColumn: 380, spacing: 16) == 3)
        #expect(ColumnMath.columns(width: 1e9, minColumn: 380, spacing: 16) == ColumnMath.maxColumns)
        #expect(ColumnMath.columns(width: .infinity, minColumn: 380, spacing: 16) == 1)
    }

    @Test func theWidthOfAColumnIsNeverBelowZeroAndAlwaysANumber() {
        #expect(ColumnMath.columnWidth(width: 776, columns: 2, spacing: 16) == 380)
        #expect(ColumnMath.columnWidth(width: 380, columns: 1, spacing: 16) == 380)
        #expect(ColumnMath.columnWidth(width: 10, columns: 3, spacing: 16) == 0)
        #expect(ColumnMath.columnWidth(width: 380, columns: 0, spacing: 16) == 380)
        #expect(ColumnMath.columnWidth(width: 380, columns: -4, spacing: 16) == 380)
        for width in [Double.infinity, Double.nan, -Double.infinity] {
            #expect(ColumnMath.columnWidth(width: width, columns: 2, spacing: 16) == 0, "width \(width)")
        }
    }

    /// The whole path of the layout for the offer that stopped the app: every figure is a plain number.
    @Test func theOfferThatStoppedTheAppGivesPlainNumbers() {
        for offered in [Double?.some(.infinity), .some(.nan), nil, .some(0)] {
            let width = ColumnMath.usableWidth(offered, minColumn: 380)
            let n = ColumnMath.columns(width: width, minColumn: 380, spacing: 16)
            let w = ColumnMath.columnWidth(width: width, columns: n, spacing: 16)
            #expect(width == 380 && n == 1 && w == 380, "offered \(String(describing: offered))")
        }
    }

    @Test func aHeightThatIsNotANumberCountsAsZero() {
        #expect(ColumnMath.height(120) == 120)
        for h in [Double.infinity, Double.nan, -3, -Double.infinity] { #expect(ColumnMath.height(h) == 0, "height \(h)") }
    }

    @Test func aShareThatIsNotANumberIsZeroPercent() {
        #expect(ColumnMath.percent(0.337) == 34)
        #expect(ColumnMath.percent(1) == 100)
        #expect(ColumnMath.percent(7) == 100)
        #expect(ColumnMath.percent(-1) == 0)
        for s in [Double.nan, Double.infinity, -Double.infinity] { #expect(ColumnMath.percent(s) == 0, "share \(s)") }
        #expect(OverviewText.share(.nan) == "0%")
        #expect(OverviewText.share(0.10) == "a tenth")
    }
}
