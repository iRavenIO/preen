import SwiftUI
import PreenKit

/// Colours, spacing and text formats for every screen. Nothing else in this
/// target holds a colour or spacing literal.
enum Palette {
    // The icon's colours (app/Tools/make-icon.swift).
    static let purple = Color(red: 0.36, green: 0.16, blue: 0.78)
    static let pink = Color(red: 0.93, green: 0.30, blue: 0.62)
    static let base = Color(red: 0.06, green: 0.04, blue: 0.11)
    static let sidebarFallback = Color(red: 0.11, green: 0.08, blue: 0.19)

    static let tile = Color.white.opacity(0.08)
    static let tileStroke = Color.white.opacity(0.14)
    static let row = Color.white.opacity(0.05)
    static let chip = Color.white.opacity(0.12)
    static let scrim = Color.black.opacity(0.55)

    static let text = Color.white
    static let secondary = Color.white.opacity(0.62)
    static let good = Color(red: 0.45, green: 0.88, blue: 0.62)
    static let warn = Color(red: 1.0, green: 0.78, blue: 0.36)
    static let bad = Color(red: 1.0, green: 0.46, blue: 0.52)

    static var accent: LinearGradient {
        LinearGradient(colors: [purple, pink], startPoint: .topLeading, endPoint: .bottomTrailing)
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
    static let tile: CGFloat = 22
    static let small: CGFloat = 12
}

enum Metrics {
    static let sidebarWidth: CGFloat = 210
    static let minWidth: CGFloat = 900
    static let minHeight: CGFloat = 600
    static let scanButton: CGFloat = 140
    static let maxListedOutcomes = 200
}

/// Text formats. Sizes use the file style (powers of 1000, as Finder does).
enum Format {
    /// One format for every figure: decimal units, three significant digits
    /// (1.84 GB, 48.2 GB, 620 MB), so figures on one screen line up.
    static func size(_ bytes: Int64) -> String {
        if bytes < 1_000 { return bytes == 1 ? "1 byte" : "\(max(0, bytes)) bytes" }
        let units = ["KB", "MB", "GB", "TB", "PB"]
        var value = Double(bytes) / 1_000
        var i = 0
        while true {
            let text = digits(value)
            if Double(text) ?? 0 < 1_000 || i == units.count - 1 { return "\(text) \(units[i])" }
            value /= 1_000; i += 1
        }
    }

    private static func digits(_ v: Double) -> String {
        let places = v < 10 ? 2 : (v < 100 ? 1 : 0)
        return String(format: "%.\(places)f", v)
    }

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
