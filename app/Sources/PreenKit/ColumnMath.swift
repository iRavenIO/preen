import Foundation

/// The arithmetic of a layout in columns. It lives here, away from the views, so that it can be tested:
/// a layout is asked for its size with widths that are missing, zero, negative or without end, and a
/// number that is not finite must never be turned into a count.
public enum ColumnMath {
    /// More columns than this are never made, however wide the offer.
    public static let maxColumns = 12

    /// The width to lay out in. An offer that is missing, not a number, without end, or not above zero
    /// counts as one column of `minColumn`.
    public static func usableWidth(_ offered: Double?, minColumn: Double) -> Double {
        let floor = minColumn.isFinite && minColumn > 0 ? minColumn : 1
        guard let offered, offered.isFinite, offered > 0 else { return floor }
        return offered
    }

    /// How many columns of at least `minColumn` fit in `width`, with `spacing` between them: at least one,
    /// at most `maxColumns`. It never traps, whatever it is given.
    public static func columns(width: Double, minColumn: Double, spacing: Double) -> Int {
        let step = minColumn + spacing
        guard width.isFinite, step.isFinite, step > 0 else { return 1 }
        let raw = ((width + spacing) / step).rounded(.down)
        guard raw.isFinite, raw >= 1 else { return 1 }
        return Int(min(raw, Double(maxColumns)))
    }

    /// The width of one column, never below zero.
    public static func columnWidth(width: Double, columns: Int, spacing: Double) -> Double {
        let n = max(1, columns)
        let w = (width - spacing * Double(n - 1)) / Double(n)
        return w.isFinite && w > 0 ? w : 0
    }

    /// A height a child answered with, as a number that can be added up: not a number, without end and
    /// below zero count as zero.
    public static func height(_ h: Double) -> Double { h.isFinite && h > 0 ? h : 0 }

    /// A share between 0 and 1 as a whole percentage. A share that is not a number counts as zero.
    public static func percent(_ share: Double) -> Int {
        guard share.isFinite else { return 0 }
        return Int((min(max(share, 0), 1) * 100).rounded())
    }
}
