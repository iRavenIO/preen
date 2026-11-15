import SwiftUI
import PreenKit

/// Colours, spacing and text formats for every screen. Nothing else in this
/// target holds a colour or spacing literal.
enum Palette {
    // The icon's colours (app/Tools/make-icon.swift).
    static let purple = Color(red: 0.36, green: 0.16, blue: 0.78)
    static let pink = Color(red: 0.93, green: 0.30, blue: 0.62)
    static let base = Color(red: 0.05, green: 0.035, blue: 0.10)
    static let sidebarFallback = Color(red: 0.09, green: 0.065, blue: 0.16)
    /// A light violet for icons and marks on the dark ground.
    static let lilac = Color(red: 0.74, green: 0.62, blue: 1.0)

    static let tile = Color.white.opacity(0.065)
    static let tileStroke = Color.white.opacity(0.13)
    static let hairline = Color.white.opacity(0.08)
    static let row = Color.white.opacity(0.05)
    static let rowHover = Color.white.opacity(0.095)
    static let chip = Color.white.opacity(0.11)
    static let chipHover = Color.white.opacity(0.18)
    static let scrim = Color.black.opacity(0.55)
    static let focus = Color(red: 0.62, green: 0.78, blue: 1.0)

    static let text = Color.white
    static let secondary = Color.white.opacity(0.68)
    static let tertiary = Color.white.opacity(0.5)
    static let good = Color(red: 0.45, green: 0.88, blue: 0.62)
    static let warn = Color(red: 1.0, green: 0.78, blue: 0.36)
    static let bad = Color(red: 1.0, green: 0.46, blue: 0.52)

    static var accent: LinearGradient {
        LinearGradient(colors: [purple, pink], startPoint: .topLeading, endPoint: .bottomTrailing)
    }

    /// The soft light along the top edge of a card.
    static var edge: LinearGradient {
        LinearGradient(colors: [Color.white.opacity(0.22), Color.white.opacity(0.05)], startPoint: .top, endPoint: .bottom)
    }
}

enum Gap {
    static let xs: CGFloat = 4
    static let s: CGFloat = 8
    static let m: CGFloat = 16
    static let l: CGFloat = 24
    static let xl: CGFloat = 36
}

enum Radius {
    /// Cards and dialogs.
    static let tile: CGFloat = 18
    /// Rows, fields and banners.
    static let small: CGFloat = 12
    /// The icon of an app, and other small marks.
    static let mark: CGFloat = 9
}

enum Metrics {
    static let sidebarWidth: CGFloat = 220
    static let minWidth: CGFloat = 900
    static let minHeight: CGFloat = 600
    static let scanButton: CGFloat = 140
    static let maxListedOutcomes = 200
    /// The height kept free at the top of the window for the traffic lights.
    static let titleBar: CGFloat = 30
    /// The side of an app icon in a list row.
    static let appIcon: CGFloat = 38
    /// The side of an app icon beside a confirmation line.
    static let appIconSmall: CGFloat = 30
}

/// Fonts. Sizes are points; digits that line up use a monospaced digit font.
enum Typo {
    static let display = Font.system(size: 34, weight: .bold, design: .rounded)
    static let title = Font.system(size: 28, weight: .semibold, design: .rounded)
    static let heading = Font.system(size: 16, weight: .semibold)
    static let rowTitle = Font.system(size: 14, weight: .semibold)
    static let body = Font.system(size: 13)
    static let caption = Font.system(size: 12)
    static let small = Font.system(size: 11)
    static let tag = Font.system(size: 11, weight: .semibold)
    static let section = Font.system(size: 12, weight: .semibold)
    static let path = Font.system(size: 11, design: .monospaced)
    static let figure = Font.system(size: 14, weight: .semibold).monospacedDigit()
    static let button = Font.system(size: 14, weight: .semibold)
    static let buttonSmall = Font.system(size: 12, weight: .medium)
}

/// Text formats. Sizes use the file style (powers of 1000, as Finder does).
enum Format {
    /// One format for every figure: decimal units, three significant digits
    /// (1.84 GB, 48.2 GB, 620 MB), so figures on one screen line up.
    static func size(_ bytes: Int64) -> String { SizeText.format(bytes) }

    static func count(_ n: Int, _ one: String, _ many: String) -> String {
        n == 1 ? "1 \(one)" : "\(n) \(many)"
    }

    /// The engine sends `last_used` as an RFC 3339 time.
    static func date(_ iso: String?) -> Date? {
        guard let iso, !iso.isEmpty else { return nil }
        let a = ISO8601DateFormatter()
        a.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let d = a.date(from: iso) { return d }
        let b = ISO8601DateFormatter()
        b.formatOptions = [.withInternetDateTime]
        return b.date(from: iso)
    }

    static func relative(_ iso: String?, now: Date = Date()) -> String {
        guard let d = date(iso) else { return "Last use unknown" }
        if now.timeIntervalSince(d) < 60 { return "Just now" }
        let f = RelativeDateTimeFormatter()
        f.unitsStyle = .full
        return f.localizedString(for: d, relativeTo: now)
    }

    static func name(_ path: String) -> String {
        let n = (path as NSString).lastPathComponent
        return n.isEmpty ? path : n
    }
}
