import SwiftUI
import AppKit
import PreenKit

/// Colours, spacing, type, radii, elevation and motion for every screen.
/// Nothing else in this target holds a colour, a point size or a duration.
/// Every colour of the window has a light and a dark value (Aviary's set);
/// the system's appearance, or the person's choice in Settings, picks one.
enum Palette {
    /// A colour with one value for a light appearance and one for a dark one.
    static func dynamic(_ light: NSColor, _ dark: NSColor) -> Color {
        Color(nsColor: NSColor(name: nil) { appearance in
            appearance.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua ? dark : light
        })
    }
    static func dynamic(_ light: UInt32, _ dark: UInt32) -> Color { dynamic(hex(light), hex(dark)) }
    static func hex(_ value: UInt32, _ alpha: CGFloat = 1) -> NSColor {
        NSColor(srgbRed: CGFloat((value >> 16) & 0xFF) / 255, green: CGFloat((value >> 8) & 0xFF) / 255,
                blue: CGFloat(value & 0xFF) / 255, alpha: alpha)
    }
    /// Black on a light ground, white on a dark one, each at its own strength.
    static func ink(light: CGFloat, dark: CGFloat) -> Color {
        dynamic(NSColor.black.withAlphaComponent(light), NSColor.white.withAlphaComponent(dark))
    }

    // The accent (Aviary's violet), its chart shade and its quiet fill.
    static let purple = dynamic(0x5B2FC2, 0x6335C4)
    static let pink = dynamic(0x6B3FD4, 0x8E5BEB)
    static let accentMuted = dynamic(0xE7E1FA, 0x3E2E74)
    /// The raven's violet, for its glow. The line itself takes its colour from
    /// `BrandRaven`.
    static let ravenViolet = Color(nsColor: hex(0xCB5EEE))
    /// The ground of the window.
    static let base = dynamic(0xFFFFFF, 0x14151F)
    /// A dialog's own surface, and the sidebar when no material can draw.
    static let surfaceDialog = dynamic(0xFFFFFF, 0x161D30)
    static let sidebarFallback = dynamic(0xF4F3F8, 0x151720)
    /// The violet for icons and marks, and for links.
    static let lilac = dynamic(0x5B2FC2, 0xBD9EFF)

    // Surfaces: card and row (level 1), hover and raised (level 2).
    static let tile = dynamic(hex(0xF5F4FA), hex(0x1D202E, 0.85))
    static let tileStroke = dynamic(0xE2E1EA, 0x2C2F40)
    static let hairline = dynamic(0xE2E1EA, 0x262837)
    static let stroke = dynamic(0xE2E1EA, 0x262837)
    static let row = ink(light: 0.03, dark: 0.05)
    static let rowHover = ink(light: 0.06, dark: 0.09)
    static let rowHoverStroke = ink(light: 0.09, dark: 0.14)
    static let chip = ink(light: 0.06, dark: 0.11)
    static let chipHover = ink(light: 0.10, dark: 0.18)
    /// A sunken well inside a card, behind a list.
    static let well = dynamic(NSColor.black.withAlphaComponent(0.035), NSColor.black.withAlphaComponent(0.12))
    /// A deeper inset: a code line, a field, a count label.
    static let sunken = dynamic(NSColor.black.withAlphaComponent(0.05), NSColor.black.withAlphaComponent(0.26))
    /// The soft glow of the window's ground, and the glow under an accent shape.
    static let glow = dynamic(hex(0x5B2FC2, 0.07), hex(0x6335C4, 0.30))
    static let glowFaint = dynamic(hex(0x58E4EF, 0.06), hex(0x8E5BEB, 0.10))
    static let accentShadow = dynamic(hex(0x5B2FC2, 0.22), hex(0x8E5BEB, 0.40))
    /// The shadow of a dialog.
    static let dialogShadow = dynamic(NSColor.black.withAlphaComponent(0.16), NSColor.black.withAlphaComponent(0.5))
    /// Text and marks on the accent: white in both appearances.
    static let onAccent = Color.white
    /// The chosen part of a segmented choice.
    static let chipChosen = dynamic(hex(0xFFFFFF), hex(0xFFFFFF, 0.2))
    static let chipChosenStroke = ink(light: 0.08, dark: 0.18)
    /// Laid over the sidebar's material so it reads as Aviary's sidebar.
    static let sidebarTint = dynamic(hex(0xF4F3F8, 0.55), NSColor.black.withAlphaComponent(0.28))
    /// The quiet fill of a chosen row of the sidebar, and its hover.
    static let selection = dynamic(hex(0xE7E1FA), hex(0xFFFFFF, 0.10))
    static let selectionStroke = ink(light: 0.0, dark: 0.08)
    static let sidebarHover = ink(light: 0.04, dark: 0.05)
    static let scrim = dynamic(NSColor.black.withAlphaComponent(0.30), NSColor.black.withAlphaComponent(0.55))
    static let focus = dynamic(0x2F6FD0, 0x9EC7FF)

    static let text = dynamic(0x1B1C24, 0xF0F2F3)
    static let secondary = dynamic(0x5E6270, 0xA8AEB4)
    /// The system red, only for what the firewall blocked: it states a fact, it is no warning.
    static let blocked = Color(nsColor: .systemRed)
    static let tertiary = dynamic(0x686A73, 0x8A8E99)

    // Status colours: they only mean status. Categories use `Tint`.
    static let good = dynamic(0x2E8B4E, 0x72E09E)
    static let warn = dynamic(0x9A6A00, 0xFFC75C)
    static let bad = dynamic(0xC2352A, 0xF4675A)
    static let info = dynamic(0x2F6FD0, 0x80B3FF)

    /// The accent: the main action and what is selected, nothing else.
    static var accent: LinearGradient {
        LinearGradient(colors: [purple, pink], startPoint: .topLeading, endPoint: .bottomTrailing)
    }

    /// The soft light along the top edge of a card.
    static var edge: LinearGradient {
        LinearGradient(colors: [ink(light: 0.06, dark: 0.12), ink(light: 0.02, dark: 0.03)],
                       startPoint: .top, endPoint: .bottom)
    }
}

/// Puts the person's appearance choice on the whole app: every window, panel
/// and the menu bar panel. `system` lets macOS decide.
@MainActor
public enum AppAppearance {
    public static func apply(_ choice: Preferences.Appearance) {
        switch choice {
        case .system: NSApp.appearance = nil
        case .light: NSApp.appearance = NSAppearance(named: .aqua)
        case .dark: NSApp.appearance = NSAppearance(named: .darkAqua)
        }
    }
}

/// The colours of the category tiles and of the memory chart. They are the
/// same in every appearance, and they never stand for a status.
enum Tint {
    static let pink = Color(red: 0.925, green: 0.282, blue: 0.600)      // EC4899
    static let orange = Color(red: 0.976, green: 0.451, blue: 0.086)    // F97316
    static let brown = Color(red: 0.718, green: 0.475, blue: 0.247)     // B7793F
    static let blue = Color(red: 0.231, green: 0.510, blue: 0.965)      // 3B82F6
    static let sky = Color(red: 0.055, green: 0.647, blue: 0.914)       // 0EA5E9
    static let cyan = Color(red: 0.024, green: 0.714, blue: 0.831)      // 06B6D4
    static let teal = Color(red: 0.078, green: 0.722, blue: 0.651)      // 14B8A6
    static let indigo = Color(red: 0.388, green: 0.400, blue: 0.945)    // 6366F1
    static let violet = Color(red: 0.545, green: 0.361, blue: 0.965)    // 8B5CF6
    static let purple = Color(red: 0.659, green: 0.333, blue: 0.969)    // A855F7
    static let slate = Color(red: 0.392, green: 0.455, blue: 0.545)     // 64748B
    /// The mark of a failure, and of an interruption.
    static let red = Color(red: 0.898, green: 0.282, blue: 0.302)       // E5484D
    static let amber = Color(red: 0.961, green: 0.647, blue: 0.145)     // F5A524
}

/// Spacing, in points.
enum Gap {
    static let xxs: CGFloat = 2
    static let xs: CGFloat = 4
    /// Between rows.
    static let tight: CGFloat = 6
    static let s: CGFloat = 8
    /// Inside a row, vertically.
    static let cozy: CGFloat = 10
    static let sm: CGFloat = 12
    static let m: CGFloat = 16
    static let ml: CGFloat = 20
    static let l: CGFloat = 24
    static let xl: CGFloat = 32
    static let xxl: CGFloat = 40
}

enum Radius {
    /// Cards.
    static let tile: CGFloat = 16
    /// Dialogs.
    static let dialog: CGFloat = 20
    /// Rows, fields and banners.
    static let small: CGFloat = 10
    /// A status label.
    static let status: CGFloat = 6
    /// The icon of an app, and other small marks.
    static let mark: CGFloat = 9
    /// The corner of an icon tile of the given side.
    static func tile(side: CGFloat) -> CGFloat { side * 0.28 }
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
    /// The height of one row of the sidebar.
    static let sidebarRow: CGFloat = 32
    /// The height of a result tile.
    static let resultTile: CGFloat = 136
    /// The width of the group list of the review.
    static let groupList: CGFloat = 232
    /// The widest a line of reading text runs.
    static let readable: CGFloat = 560
}

/// The sides of the icon tiles.
enum TileSide {
    static let chip: CGFloat = 16
    static let sidebar: CGFloat = 20
    static let list: CGFloat = 24
    static let row: CGFloat = 28
    static let group: CGFloat = 32
    static let header: CGFloat = 40
    static let message: CGFloat = 72
}

/// The sizes of a symbol set beside text.
enum IconSize: CGFloat {
    case xs = 10, s = 11, m = 12, l = 14, xl = 15, xxl = 16
}

/// Fonts. Sizes are points; digits that line up use a monospaced digit font.
/// Rounded is for figures, display text and titles only.
enum Typo {
    static let hero = Font.system(size: 56, weight: .bold, design: .rounded)
    static let heroUnit = Font.system(size: 28, weight: .semibold, design: .rounded)
    static let display = Font.system(size: 34, weight: .bold, design: .rounded)
    static let title = Font.system(size: 26, weight: .semibold, design: .rounded)
    static let dialogTitle = Font.system(size: 20, weight: .semibold, design: .rounded)
    static let tileFigure = Font.system(size: 30, weight: .bold, design: .rounded)
    static let tileUnit = Font.system(size: 17, weight: .semibold, design: .rounded)
    static let rowFigure = Font.system(size: 14, weight: .semibold, design: .rounded)
    static let statValue = Font.system(size: 15, weight: .semibold, design: .rounded)
    static let heading = Font.system(size: 15, weight: .semibold)
    static let lead = Font.system(size: 15)
    static let rowTitle = Font.system(size: 13, weight: .semibold)
    static let body = Font.system(size: 13)
    static let bodyMedium = Font.system(size: 13, weight: .medium)
    static let caption = Font.system(size: 12)
    static let captionStrong = Font.system(size: 12, weight: .semibold)
    static let small = Font.system(size: 11)
    static let tag = Font.system(size: 11, weight: .semibold)
    static let section = Font.system(size: 11, weight: .semibold)
    static let path = Font.system(size: 11, design: .monospaced)
    static let pathLarge = Font.system(size: 12, design: .monospaced)
    static let figure = Font.system(size: 14, weight: .semibold).monospacedDigit()
    static let button = Font.system(size: 14, weight: .semibold)
    static let buttonSmall = Font.system(size: 12, weight: .medium)
    static let brand = Font.system(size: 20, weight: .bold, design: .rounded)
    static let scan = Font.system(size: 24, weight: .semibold, design: .rounded)
    static let sidebar = Font.system(size: 13, weight: .medium)
    static let sidebarChosen = Font.system(size: 13, weight: .semibold)

    /// A symbol beside text.
    static func icon(_ size: IconSize = .m, _ weight: Font.Weight = .semibold) -> Font {
        .system(size: size.rawValue, weight: weight)
    }

    /// The symbol in a tile of the given side.
    static func tileSymbol(_ side: CGFloat) -> Font { .system(size: side * 0.5, weight: .semibold) }

    /// The letter of an app's stand-in icon.
    static func letter(_ side: CGFloat) -> Font { .system(size: side * 0.42, weight: .semibold, design: .rounded) }

    /// A symbol drawn large as part of a picture.
    static func art(_ size: CGFloat, _ weight: Font.Weight = .medium) -> Font { .system(size: size, weight: weight) }
}

/// Text formats. Sizes use the file style (powers of 1000, as Finder does).
/// "8 months ago", from one formatter that is made once.
enum RelativeText {
    nonisolated(unsafe) private static let formatter: RelativeDateTimeFormatter = {
        let f = RelativeDateTimeFormatter()
        f.unitsStyle = .full
        return f
    }()

    static func format(_ date: Date, now: Date) -> String { formatter.localizedString(for: date, relativeTo: now) }
}

enum Format {
    /// One format for every figure: decimal units, three significant digits
    /// (1.84 GB, 48.2 GB, 620 MB), so figures on one screen line up.
    static func size(_ bytes: Int64) -> String { SizeText.format(bytes) }

    /// A size split into its digits and its unit ("1.84", "GB"), for a figure
    /// that sets the unit smaller. "0 bytes" gives ("0", "bytes").
    static func sizeParts(_ bytes: Int64) -> (digits: String, unit: String) {
        let s = size(bytes)
        guard let i = s.lastIndex(of: " ") else { return (s, "") }
        return (String(s[..<i]), String(s[s.index(after: i)...]))
    }

    static func count(_ n: Int, _ one: String, _ many: String) -> String {
        n == 1 ? "1 \(one)" : "\(n) \(many)"
    }

    /// The engine sends `last_used` as an RFC 3339 time. One shared reader.
    static func date(_ iso: String?) -> Date? { AppList.date(iso) }

    static func relative(_ iso: String?, now: Date = Date()) -> String {
        guard let d = date(iso) else { return "Last use unknown" }
        if now.timeIntervalSince(d) < 60 { return "Just now" }
        return RelativeText.format(d, now: now)
    }

    static func name(_ path: String) -> String {
        let n = (path as NSString).lastPathComponent
        return n.isEmpty ? path : n
    }
}

// MARK: Motion

/// Every animation of the window. Each curve has a form for Reduce Motion:
/// a plain fade, or nothing where the movement is the whole point.
enum Motion {
    static let hover = Animation.easeOut(duration: 0.12)
    static let press = Animation.easeOut(duration: 0.08)
    static let snappy = Animation.spring(response: 0.28, dampingFraction: 0.86)
    static let standard = Animation.spring(response: 0.36, dampingFraction: 0.86)
    static let emphasis = Animation.spring(response: 0.50, dampingFraction: 0.72)
    static let screen = Animation.easeInOut(duration: 0.28)
    /// The stand-in for every curve under Reduce Motion.
    static let fade = Animation.easeOut(duration: 0.15)
    static let scrimIn = Animation.easeOut(duration: 0.18)
    static let dialogOut = Animation.easeIn(duration: 0.14)
    static let tick = Animation.spring(response: 0.28, dampingFraction: 0.62)
    static let knob = Animation.spring(response: 0.26, dampingFraction: 0.8)
    static let chevron = Animation.easeOut(duration: 0.16)
    static let draw = Animation.easeOut(duration: 0.45)
    static let breathe = Animation.easeInOut(duration: 3).repeatForever(autoreverses: true)
    static let breatheFast = Animation.easeInOut(duration: 1.6).repeatForever(autoreverses: true)
    /// Digits of a figure rolling to a new value.
    static let roll = Animation.snappy(duration: 0.25)
    static let scanRing = Animation.easeOut(duration: 2.7)
    static let spin = Animation.linear(duration: 1).repeatForever(autoreverses: false)
    static let dot = Animation.linear(duration: 0.4)
    static let glowIn = Animation.easeOut(duration: 0.45)
    static let glowOut = Animation.easeIn(duration: 0.45)
    static let countUpCurve = Animation.easeOut(duration: 0.8)
    static let countUp: Double = 0.8
    static let stagger: Double = 0.035
    /// How many tiles of a row are staggered at most.
    static let staggerLimit = 8
    /// How far a tile rises as it comes in, in points.
    static let rise: CGFloat = 8
    /// How far a disclosure moves as it opens, in points.
    static let slide: CGFloat = 6
    /// The scale a screen starts from when it fades in.
    static let screenScale: CGFloat = 0.985
    static let dialogScale: CGFloat = 0.96
    static let pressScale: CGFloat = 0.985

    /// The named curves, with the form each takes under Reduce Motion.
    enum Curve {
        case hover, press, snappy, standard, emphasis, screen, fade, roll

        var animation: Animation {
            switch self {
            case .hover: Motion.hover
            case .press: Motion.press
            case .snappy: Motion.snappy
            case .standard: Motion.standard
            case .emphasis: Motion.emphasis
            case .screen: Motion.screen
            case .fade: Motion.fade
            case .roll: Motion.roll
            }
        }

        /// The animation to use. Colour changes keep their curve; a press has
        /// no movement left; every other curve becomes a plain fade.
        func resolved(reduceMotion: Bool) -> Animation? {
            guard reduceMotion else { return animation }
            switch self {
            case .hover: return Motion.hover
            case .press, .roll: return nil
            default: return Motion.fade
            }
        }
    }
}

/// Animates a change of `value` with a named curve, and with its Reduce Motion
/// form when that setting is on.
private struct MotionModifier<V: Equatable>: ViewModifier {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let curve: Motion.Curve
    let value: V
    func body(content: Content) -> some View {
        content.animation(curve.resolved(reduceMotion: reduceMotion), value: value)
    }
}

extension View {
    func motion<V: Equatable>(_ curve: Motion.Curve, value: V) -> some View {
        modifier(MotionModifier(curve: curve, value: value))
    }
}

/// Runs `body` in a named animation, in its Reduce Motion form when `reduce` is true.
@MainActor
func withMotion(_ curve: Motion.Curve, reduce: Bool, _ body: () -> Void) {
    withAnimation(curve.resolved(reduceMotion: reduce), body)
}
