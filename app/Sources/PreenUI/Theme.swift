import SwiftUI
import AppKit
import PreenKit

/// Colours, spacing, type, radii, elevation and motion for every screen.
/// Nothing else in this target holds a colour, a point size or a duration.
/// The values are those of the iRaven design (`design/iraven/tokens/tokens.json`, product `preen`).
/// Every colour of the window has a light and a dark value;
/// the system's appearance, or the person's choice in Settings, picks one.
enum Palette {
    /// A colour with one value for a light appearance and one for a dark one.
    static func dynamic(_ light: NSColor, _ dark: NSColor) -> Color {
        Color(nsColor: NSColor(name: nil) { appearance in
            appearance.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua ? dark : light
        })
    }
    static func dynamic(_ light: UInt32, _ dark: UInt32) -> Color { dynamic(hex(light), hex(dark)) }
    static func dynamic(_ pair: (light: UInt32, dark: UInt32)) -> Color { dynamic(pair.light, pair.dark) }
    static func hex(_ value: UInt32, _ alpha: CGFloat = 1) -> NSColor {
        NSColor(srgbRed: CGFloat((value >> 16) & 0xFF) / 255, green: CGFloat((value >> 8) & 0xFF) / 255,
                blue: CGFloat(value & 0xFF) / 255, alpha: alpha)
    }
    /// One colour for both appearances.
    private static func flat(_ value: UInt32) -> Color { Color(nsColor: hex(value)) }
    /// The ink of a light appearance and the pale text of a dark one, each at its own strength.
    private static func veil(light: CGFloat, dark: CGFloat) -> Color {
        dynamic(hex(0x24102F, light), hex(0xF5EFF7, dark))
    }

    // The accent (orange) fills the one main action of a view and nothing else. It is never text, never a thin line
    // and never what is chosen: that is `chosen`. Ticks, switches, sliders and progress are `mark`.
    static let accent = dynamic(0xFF8A5C, 0xF5885D)
    static let accentHover = dynamic(0xF47A4A, 0xF79C78)
    static let accentPressed = dynamic(0xEC6F3F, 0xE8794D)
    /// Text on the accent: ink in both appearances.
    static let onAccent = flat(0x0C2029)
    /// Ticks, radio buttons, switches, sliders, progress and the icon of the chosen place. What stands on it is `base`.
    static let mark = dynamic(0xC4481A, 0xF5885D)

    // Surfaces, steps of one family: the sidebar, the ground of the window, a card, what floats.
    static let side = dynamic(0xF0EAF1, 0x150D1B)
    static let base = dynamic(0xF8F5F8, 0x1B1222)
    static let tileHex: (light: UInt32, dark: UInt32) = (0xFFFFFF, 0x271B30)
    static let tile = dynamic(tileHex)
    static let surfaceDialog = dynamic(0xFFFFFF, 0x34253F)
    /// The ground of a field.
    static let field = dynamic(0xFFFFFF, 0x170F1D)

    static let hairline = dynamic(0xE5DCE7, 0x3A2A46)
    /// The same line on the raised surface: in the dark look it is `fieldBorder` made weak, as `hairline` is lost there.
    static let hairlineRaised = dynamic(hex(0xE5DCE7, 1), hex(0x8D7799, 0.40))
    /// The edge of a field and of an empty box to tick, and the track of a switch that is off.
    static let fieldBorder = dynamic(0x8A7891, 0x8D7799)

    /// The ground of what is chosen: a place, a tab, a segment, a filter, a row. What stands on it is `text`,
    /// semibold; the quiet text on it is `secondary`, never `tertiary`.
    static let chosen = dynamic(0xE2D6E6, 0x352541)

    // Quiet grounds over any surface.
    static let row = veil(light: 0.05, dark: 0.05)
    static let rowHover = veil(light: 0.07, dark: 0.08)
    static let chip = veil(light: 0.05, dark: 0.05)
    static let chipHover = veil(light: 0.07, dark: 0.08)
    /// A sunken well inside a card: a code line, a log, a list in a dialog.
    static let well = dynamic(hex(0x24102F, 0.04), hex(0x000000, 0.20))
    /// The track of tabs and segments. In a dark appearance it is sunken, so that the chosen part stands out from it.
    static let track = dynamic(hex(0x24102F, 0.05), hex(0x000000, 0.20))
    static let scrim = dynamic(hex(0x24102F, 0.32), hex(0x060308, 0.60))
    static let focus = dynamic(0x6B3490, 0xCFA6EA)
    /// The shadow below a dialog, a panel over the screen and a menu. Nothing else casts one.
    static let dialogShadow = dynamic(hex(0x040C10, 0.22), hex(0x040C10, 0.50))

    static let text = dynamic(0x24102F, 0xF5EFF7)
    static let secondaryHex: (light: UInt32, dark: UInt32) = (0x5E4B68, 0xC2B2CB)
    static let secondary = dynamic(secondaryHex)
    /// The quietest text and the line icons: on the sidebar, the ground and a card only.
    static let tertiary = dynamic(0x6C5A76, 0xAA98B5)
    /// Links only.
    static let link = dynamic(0x6B3490, 0xCFA6EA)

    // The four states. They only mean a state, always with an icon and a word.
    static let good = dynamic(0x1A6F43, 0x7CCFA0)
    static let warnHex: (light: UInt32, dark: UInt32) = (0x7A5A00, 0xE3C063)
    static let warn = dynamic(warnHex)
    static let badHex: (light: UInt32, dark: UInt32) = (0xB0204A, 0xF48FA1)
    static let bad = dynamic(badHex)
    /// What the firewall blocked. It states a fact, it is no warning.
    static let blocked = dynamic(badHex)
    static let info = dynamic(0x17617C, 0x8CC8E0)
    /// The strength of a state's colour as a ground behind its own icon and word.
    static let stateGround: Double = 0.12

    // Charts, meters and usage, the strongest first. The second and the third are soft: a name or a value stands beside them.
    static let data1Hex: (light: UInt32, dark: UInt32) = (0x7B45A0, 0xBE8FE0)
    static let data2Hex: (light: UInt32, dark: UInt32) = (0xA67DC2, 0x8F63B0)
    static let data3Hex: (light: UInt32, dark: UInt32) = (0xD0B8DE, 0x64437D)
    static let data4Hex: (light: UInt32, dark: UInt32) = (0x8E8094, 0x95859E)
    static let data1 = dynamic(data1Hex)
    static let data2 = dynamic(data2Hex)
    static let data3 = dynamic(data3Hex)
    static let data4 = dynamic(data4Hex)
}

/// The six kinds of thing: kinds of files, the lanes of a session, what a field of the disk map is. Each is a quiet
/// ground with a word or an icon in its own colour. A kind is never a state, and where a word already says it there is none.
enum Kind: String, CaseIterable {
    case sea, violet, green, sand, rose, slate

    var groundHex: (light: UInt32, dark: UInt32) {
        switch self {
        case .sea: (0xDCE9F2, 0x1B3344)
        case .violet: (0xE8E1F3, 0x2E2644)
        case .green: (0xDDEDE5, 0x1A372D)
        case .sand: (0xF1E8D6, 0x382F1D)
        case .rose: (0xF4E1E7, 0x3D252F)
        case .slate: (0xE4E8EA, 0x293237)
        }
    }
    var wordHex: (light: UInt32, dark: UInt32) {
        switch self {
        case .sea: (0x26587A, 0xA3C9E4)
        case .violet: (0x5E4390, 0xC5B2E8)
        case .green: (0x24644C, 0x9AD2B8)
        case .sand: (0x6E5219, 0xDCC38E)
        case .rose: (0x87405C, 0xE3AEC0)
        case .slate: (0x47565D, 0xB4C1C7)
        }
    }
    var ground: Color { Palette.dynamic(groundHex) }
    var word: Color { Palette.dynamic(wordHex) }

    /// The kind of a field of the disk map. Its name on it is `text`.
    static func map(_ kind: DiskMapKind) -> Kind {
        switch kind {
        case .folder: .violet
        case .package: .sea
        case .file: .green
        case .rest: .slate
        }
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

/// Spacing, in points.
enum Gap {
    static let xxs: CGFloat = 4
    static let xs: CGFloat = 4
    /// Between rows.
    static let tight: CGFloat = 4
    static let s: CGFloat = 8
    /// Inside a row, vertically.
    static let cozy: CGFloat = 8
    static let sm: CGFloat = 12
    static let m: CGFloat = 16
    static let l: CGFloat = 24
    static let xl: CGFloat = 32
    static let xxl: CGFloat = 48
}

enum Radius {
    /// Cards.
    static let tile: CGFloat = 16
    /// Dialogs.
    static let dialog: CGFloat = 20
    /// Rows, fields and banners.
    static let small: CGFloat = 10
    /// A status label, and a row of a dense list.
    static let status: CGFloat = 6
    /// The icon of an app, and other small marks.
    static let mark: CGFloat = 10
    /// A cell of a chart or of the disk map, too small for a badge's corner.
    static let cell: CGFloat = 4
    /// The corner of the ground behind an icon, of the given side.
    static func tile(side: CGFloat) -> CGFloat { side * 0.28 }
}

enum Metrics {
    static let sidebarWidth: CGFloat = 220
    /// Under this width the sidebar is a rail of icons, this wide.
    static let railBelow: CGFloat = 900
    static let railWidth: CGFloat = 64
    static func sidebar(in window: CGFloat) -> CGFloat { window < railBelow ? railWidth : sidebarWidth }
    static let minWidth: CGFloat = 760
    static let minHeight: CGFloat = 560
    /// The space left and right of a page and of its bottom bar.
    static let pageEdge: CGFloat = 32
    /// Between the rows of a list.
    static let rowGap: CGFloat = Gap.sm
    static let scanButton: CGFloat = 140
    static let maxListedOutcomes = 200
    /// The height of a control: a button, a field.
    static let control: CGFloat = 32
    /// The height of a row, and of a row with two lines.
    static let row: CGFloat = 40
    static let rowTwo: CGFloat = 52
    /// The height kept free at the top of the window for the traffic lights.
    static let titleBar: CGFloat = 30
    /// Where the raven and the name begin, and how high they are.
    static let brandTop: CGFloat = 36
    static let brand: CGFloat = 30
    /// The first line of a page is 48 from the top of the window: this strip, then the page's own `pageTop`. A page under
    /// another first line keeps 24 to it.
    static let pageStrip: CGFloat = 8
    static let pageTop: CGFloat = 40
    static let pageTopNext: CGFloat = 24
    /// The height of the bar at the bottom of every page.
    static let bottomBar: CGFloat = 64
    /// The side of an app icon in a list row.
    static let appIcon: CGFloat = 38
    /// The side of an app icon beside a confirmation line.
    static let appIconSmall: CGFloat = 30
    /// The height of one row of the sidebar.
    static let sidebarRow: CGFloat = 32
    /// The name of a section of the sidebar: 36 from the middle of the last place to its middle, 28 to the next place.
    static let sidebarSection: CGFloat = 32
    /// The height of a result tile.
    static let resultTile: CGFloat = 144
    /// The width of the group list of the review.
    static let groupList: CGFloat = 232
    /// The widest a line of reading text runs.
    static let readable: CGFloat = 560
}

/// The sides of the squares that hold an icon.
enum TileSide {
    static let chip: CGFloat = 16
    static let sidebar: CGFloat = 22
    static let list: CGFloat = 24
    static let row: CGFloat = 28
    static let group: CGFloat = 32
    static let header: CGFloat = 40
    static let message: CGFloat = 72
    /// The width kept for a line icon without a ground, so that the names beside it stand in one column.
    static func column(_ side: CGFloat) -> CGFloat { (side * 0.82).rounded() }
}

/// The sizes of a symbol set beside text.
enum IconSize: CaseIterable {
    case xs, s, m, l, xl, xxl
    /// A symbol beside text is never smaller than the smallest text, 12.
    var points: CGFloat {
        switch self {
        case .xs, .s, .m: 12
        case .l: 14
        case .xl: 15
        case .xxl: 16
        }
    }
}

/// Fonts. Sizes are points; digits that line up use a monospaced digit font,
/// but never in the brand's font.
/// The name of the product, titles of pages and dialogs and large numbers, with their units, are in the brand's
/// font (`BrandFont`). Everything else is the system's font. No text is smaller than 12.
enum Typo {
    static let hero = BrandFont.font(56)
    static let heroUnit = BrandFont.font(28)
    static let display = BrandFont.font(36)
    static let title = BrandFont.font(27)
    static let dialogTitle = BrandFont.font(20)
    static let tileFigure = BrandFont.font(30)
    static let tileUnit = BrandFont.font(17)
    static let rowFigure = Font.system(size: 14, weight: .semibold)
    static let statValue = Font.system(size: 15, weight: .semibold)
    static let heading = Font.system(size: 15, weight: .semibold)
    static let lead = Font.system(size: 15)
    static let rowTitle = Font.system(size: 13, weight: .semibold)
    static let body = Font.system(size: 13)
    static let bodyMedium = Font.system(size: 13, weight: .medium)
    static let caption = Font.system(size: 12)
    static let captionStrong = Font.system(size: 12, weight: .semibold)
    static let small = Font.system(size: 12)
    static let tag = Font.system(size: 12, weight: .semibold)
    static let section = Font.system(size: 12, weight: .semibold)
    static let path = Font.system(size: 12, design: .monospaced)
    static let pathLarge = Font.system(size: 12, design: .monospaced)
    static let figure = Font.system(size: 14, weight: .semibold).monospacedDigit()
    static let button = Font.system(size: 14, weight: .semibold)
    static let buttonSmall = Font.system(size: 12, weight: .medium)
    static let brand = BrandFont.font(21)
    static let scan = Font.system(size: 24, weight: .semibold)
    static let sidebar = Font.system(size: 13, weight: .medium)
    static let sidebarChosen = Font.system(size: 13, weight: .semibold)

    /// A symbol beside text.
    static func icon(_ size: IconSize = .m, _ weight: Font.Weight = .medium) -> Font {
        .system(size: size.points, weight: weight)
    }

    /// The line icon in a square of the given side: on a ground it leaves room, without one it fills more. 17 in the sidebar.
    static func tileSymbol(_ side: CGFloat, grounded: Bool) -> Font {
        .system(size: grounded ? side * 0.5 : min(side * 0.77, 17 + max(0, side - 24) * 0.35), weight: .medium)
    }

    /// The letter of an app's stand-in icon.
    static func letter(_ side: CGFloat) -> Font { .system(size: side * 0.42, weight: .semibold) }

    /// A symbol drawn large as part of a picture.
    static func art(_ size: CGFloat, _ weight: Font.Weight = .medium) -> Font { .system(size: size, weight: weight) }
}

/// "8 months ago", from one formatter that is made once.
enum RelativeText {
    nonisolated(unsafe) private static let formatter: RelativeDateTimeFormatter = {
        let f = RelativeDateTimeFormatter()
        f.unitsStyle = .full
        return f
    }()

    static func format(_ date: Date, now: Date) -> String { formatter.localizedString(for: date, relativeTo: now) }
}

/// Text formats. Sizes use the file style (powers of 1000, as Finder does).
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
    /// The three durations: what answers the pointer, what opens, what moves. Each starts fast and ends slowly.
    static let fast = 0.12
    static let normal = 0.2
    static let move = 0.3
    static let hover = Animation.easeOut(duration: fast)
    static let press = Animation.easeOut(duration: fast)
    static let snappy = Animation.easeOut(duration: normal)
    static let standard = Animation.easeOut(duration: normal)
    static let emphasis = Animation.easeOut(duration: move)
    static let screen = Animation.easeOut(duration: move)
    /// The stand-in for every curve under Reduce Motion.
    static let fade = Animation.easeOut(duration: normal)
    static let scrimIn = Animation.easeOut(duration: normal)
    static let dialogOut = Animation.easeIn(duration: fast)
    static let tick = Animation.easeOut(duration: fast)
    static let knob = Animation.easeOut(duration: normal)
    static let chevron = Animation.easeOut(duration: normal)
    static let draw = Animation.easeOut(duration: move)
    static let breathe = Animation.easeInOut(duration: 3).repeatForever(autoreverses: true)
    static let breatheFast = Animation.easeInOut(duration: 1.6).repeatForever(autoreverses: true)
    /// Digits of a figure rolling to a new value.
    static let roll = Animation.easeOut(duration: normal)
    static let spin = Animation.linear(duration: 1).repeatForever(autoreverses: false)
    static let dot = Animation.linear(duration: 0.4)
    static let countUpCurve = Animation.easeOut(duration: move)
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

// MARK: The fade at a scrolling edge

/// The soft fade: the page's own pixels fade out over a few points at an edge, so it suits any background. It is
/// a mask, so it takes no click and draws no line. The mask is always there and only its colours change, so the
/// page below it keeps its identity (and its scroll position) when a fade comes or goes. Where nothing lies
/// beyond, the edge is left whole. The colours of a mask are not seen: only their strength counts.
struct EdgeFade: ViewModifier {
    var top: Bool
    var bottom: Bool
    func body(content: Content) -> some View {
        let d = CGFloat(ScrollFadeMath.depth)
        content.mask(
            VStack(spacing: 0) {
                LinearGradient(colors: top ? [.clear, .black] : [.black, .black], startPoint: .top, endPoint: .bottom)
                    .frame(height: d)
                Color.black
                LinearGradient(colors: bottom ? [.black, .clear] : [.black, .black], startPoint: .top, endPoint: .bottom)
                    .frame(height: d)
            }
        )
    }
}

// MARK: The sizes of the shared parts

/// The measures of buttons, chips, fields, ticks and meters (`design/iraven/ui.css`).
enum PartSize {
    /// How far the ground behind a dialog reaches beyond the part of the page the dialog belongs to; the window cuts it.
    static let scrimReach: CGFloat = 4000
    /// A part of a segmented group; its track is as high as a button.
    static let small: CGFloat = 26
    /// The padding at the ends of a button, and of a part of a segmented group.
    static let buttonPadding: CGFloat = 16
    static let smallPadding: CGFloat = 11
    /// The keyboard focus ring: its width, and the gap between it and the control.
    static let ring: CGFloat = 2
    static let ringGap: CGFloat = 2
    /// A tick, a switch or a tab that is off keeps its shape at this strength. A button has its own quiet look.
    static let off: Double = 0.45
    /// The round tick, and the square around it that takes a click.
    static let tick: CGFloat = 22
    static let tickTarget: CGFloat = 28
    static let switchWidth: CGFloat = 34
    static let switchHeight: CGFloat = 20
    /// A progress bar and a meter.
    static let meter: CGFloat = 6
    /// The two pale rings around the scan button: how far each reaches, and how strong it is.
    static let ringInner: CGFloat = 16
    static let ringOuter: CGFloat = 34
    static let ringInnerStrength: Double = 0.14
    static let ringOuterStrength: Double = 0.07
    /// How much the rings grow at the top of a breath.
    static let ringBreath: CGFloat = 1.05
    /// A load shows its shape only after this long, so that a quick answer draws nothing.
    static let loadingDelay: Double = 0.4
}

// MARK: The top of a page

private struct PageTopKey: EnvironmentKey { static let defaultValue: CGFloat = Metrics.pageTop }
private struct OnCardKey: EnvironmentKey { static let defaultValue = false }
private struct OnRaisedKey: EnvironmentKey { static let defaultValue = false }

extension EnvironmentValues {
    /// The room a page keeps above its first line. Less when a line of its own stands above the page.
    var pageTop: CGFloat {
        get { self[PageTopKey.self] }
        set { self[PageTopKey.self] = newValue }
    }
    /// True on a card and on a dialog: a quiet button there has a line, as its ground alone would hardly be seen.
    var onCard: Bool {
        get { self[OnCardKey.self] }
        set { self[OnCardKey.self] = newValue }
    }
    /// True on the panel of the menu bar: a list there draws a hairline that is seen on the raised surface.
    var onRaised: Bool {
        get { self[OnRaisedKey.self] }
        set { self[OnRaisedKey.self] = newValue }
    }
}

private struct PageTopPadding: ViewModifier {
    @Environment(\.pageTop) private var top
    func body(content: Content) -> some View { content.padding(.top, top) }
}

extension View {
    /// The room above the first line of a page, the same on every page.
    func pageTop() -> some View { modifier(PageTopPadding()) }
}
