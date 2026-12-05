import AppKit
import SwiftUI
import PreenKit

// MARK: Ground and cards

/// The window's background: the ground with one soft glow at the top
/// left and a faint one at the bottom right. The accent colour is kept for the
/// main action and for what is selected.
struct Backdrop: View {
    var body: some View {
        ZStack {
            Palette.base
            RadialGradient(colors: [Palette.glow, .clear], center: .topLeading,
                           startRadius: 0, endRadius: 640)
            RadialGradient(colors: [Palette.glowFaint, .clear], center: .bottomTrailing,
                           startRadius: 0, endRadius: 520)
        }
        .ignoresSafeArea()
    }
}

struct TileBackground: ViewModifier {
    func body(content: Content) -> some View {
        content
            .background(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous).fill(Palette.tile))
            .overlay(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous)
                .strokeBorder(Palette.edge, lineWidth: 1))
    }
}

/// The card of a dialog: opaque, with a soft edge and a shadow, and read as one modal group.
struct DialogCard: ViewModifier {
    var width: CGFloat
    func body(content: Content) -> some View {
        content
            .padding(Gap.l)
            .frame(width: width)
            .background(RoundedRectangle(cornerRadius: Radius.dialog, style: .continuous).fill(Palette.surfaceDialog))
            .overlay(RoundedRectangle(cornerRadius: Radius.dialog, style: .continuous).strokeBorder(Palette.edge, lineWidth: 1))
            .shadow(color: Palette.dialogShadow, radius: 30, y: 14)
            .accessibilityElement(children: .contain)
            .accessibilityAddTraits(.isModal)
    }
}

/// The dimmed ground behind a dialog. It reaches up over the strip that is
/// kept free at the top of the window (the strip only moves the window), and
/// it takes every click, so nothing under the dialog can be reached.
struct Scrim: View {
    var body: some View {
        Color.clear
            .contentShape(Rectangle())
            .onTapGesture {}
            .background(Palette.scrim.padding(.top, -Metrics.titleBar).allowsHitTesting(false))
    }
}

/// A dialog over the window: the scrim fades in, the card rises from a slightly
/// smaller size. With Reduce Motion both only fade. A picture shows it at rest.
struct DialogOverlay<Content: View>: View {
    var width: CGFloat
    /// Space kept free above and below the card, for a card that may be as tall as the window.
    var edgeMargin: CGFloat = 0
    @ViewBuilder var content: Content
    @Environment(\.staticRender) private var staticRender
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var shown = false

    /// The card as it is, or, when it would be taller than the window, the same card with its content scrolling.
    /// A card that sizes itself to the window (`edgeMargin` above zero) has its own scroll view.
    @ViewBuilder private var fitted: some View {
        if staticRender || edgeMargin > 0 {
            content.dialogCard(width: width)
        } else {
            GeometryReader { g in
                ViewThatFits(in: .vertical) {
                    content.dialogCard(width: width)
                    ScrollView(.vertical, showsIndicators: false) { content.padding(Gap.l).frame(width: width) }
                        .scrollIndicators(.hidden)
                        .frame(width: width, height: max(200, g.size.height - 2 * Gap.xl))
                        .background(RoundedRectangle(cornerRadius: Radius.dialog, style: .continuous).fill(Palette.surfaceDialog))
                        .overlay(RoundedRectangle(cornerRadius: Radius.dialog, style: .continuous).strokeBorder(Palette.edge, lineWidth: 1))
                        .shadow(color: Palette.dialogShadow, radius: 30, y: 14)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
    }

    var body: some View {
        let on = shown || staticRender
        ZStack {
            Scrim()
                .opacity(on ? 1 : 0)
                .animation(reduceMotion ? Motion.fade : Motion.scrimIn, value: shown)
            fitted
                .padding(.vertical, edgeMargin)
                .opacity(on ? 1 : 0)
                .scaleEffect(on || reduceMotion ? 1 : Motion.dialogScale)
                .animation(reduceMotion ? Motion.fade : Motion.standard, value: shown)
        }
        .onAppear { shown = true }
    }
}

extension View {
    func dialogCard(width: CGFloat) -> some View { modifier(DialogCard(width: width)) }
    func tile() -> some View { modifier(TileBackground()) }
    /// A list row: a soft card that lights up under the pointer. `tint` marks
    /// a row that needs a look, such as a heavy or a broken one.
    func rowCard(tint: Color? = nil, interactive: Bool = true) -> some View { modifier(RowCard(tint: tint, interactive: interactive)) }
    /// A tile or row coming in: it rises a little and fades in, one after the
    /// other by `index`. It stands at once in pictures and under Reduce Motion
    /// (which only fades).
    func risesIn(index: Int) -> some View { modifier(RiseIn(index: index)) }
}

struct RowCard: ViewModifier {
    var tint: Color?
    /// A row that takes a click lights up under the pointer. A row that takes
    /// none (a step, a memory reading) does not, so the light never promises a click.
    var interactive = true
    @State private var hover = false
    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: Radius.small, style: .continuous)
        let lit = hover && interactive
        content
            .background {
                ZStack {
                    shape.fill(Palette.row)
                    if let tint { shape.fill(tint) }
                    shape.fill(Palette.rowHover).opacity(lit ? 1 : 0)
                }
            }
            .overlay(shape.strokeBorder(lit ? Palette.rowHoverStroke : Palette.hairline, lineWidth: 1))
            .onHover { hover = $0 }
            .motion(.hover, value: hover)
    }
}

// MARK: Clicks on rows

private struct ClickCountKey: EnvironmentKey {
    /// How many clicks the click being handled is part of: the application's
    /// current event says it. A test that sends events straight to a window
    /// replaces it.
    static let defaultValue: @MainActor @Sendable () -> Int = { NSApp.currentEvent?.clickCount ?? 1 }
}

extension EnvironmentValues {
    var clickCount: @MainActor @Sendable () -> Int {
        get { self[ClickCountKey.self] }
        set { self[ClickCountKey.self] = newValue }
    }
}

/// A click anywhere on the row does `action`, as its hover promises. The
/// second click of a double click is ignored, so a double click never undoes
/// itself. A button inside the row keeps its own click.
struct RowTap: ViewModifier {
    var enabled = true
    let action: () -> Void
    @Environment(\.clickCount) private var clickCount

    func body(content: Content) -> some View {
        content
            .contentShape(Rectangle())
            .onTapGesture {
                guard enabled, clickCount() <= 1 else { return }
                action()
            }
    }
}

extension View {
    func rowTap(enabled: Bool = true, _ action: @escaping () -> Void) -> some View {
        modifier(RowTap(enabled: enabled, action: action))
    }
}

/// The tick of a row: one button, the whole square takes the click, and the
/// second click of a double click is ignored. It says what it does in a
/// tooltip, as it has no words of its own.
struct TickButton: View {
    var state: TickState
    var enabled = true
    var label: String
    var value: String
    var action: () -> Void
    @Environment(\.clickCount) private var clickCount

    var body: some View {
        Button { if clickCount() <= 1 { action() } } label: { TickBox(state: state, enabled: enabled) }
            .buttonStyle(PressableStyle()).disabled(!enabled)
            .accessibilityLabel(label)
            .accessibilityValue(value)
            .help(label)
    }
}

struct RiseIn: ViewModifier {
    let index: Int
    @Environment(\.staticRender) private var staticRender
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var shown = false

    func body(content: Content) -> some View {
        let on = shown || staticRender
        content
            .opacity(on ? 1 : 0)
            .offset(y: on || reduceMotion ? 0 : Motion.rise)
            .onAppear {
                guard !shown, !staticRender else { return }
                let delay = Motion.stagger * Double(min(index, Motion.staggerLimit))
                withAnimation((reduceMotion ? Motion.fade : Motion.standard).delay(delay)) { shown = true }
            }
    }
}

/// How a closed part opens: it fades in and moves down a few points.
struct RevealModifier: ViewModifier {
    var offset: CGFloat
    var opacity: Double
    func body(content: Content) -> some View { content.opacity(opacity).offset(y: offset) }
}

extension AnyTransition {
    /// For a disclosure: fade and move a few points. Reduce Motion uses `.opacity`.
    static var reveal: AnyTransition {
        .modifier(active: RevealModifier(offset: -Motion.slide, opacity: 0), identity: RevealModifier(offset: 0, opacity: 1))
    }
}

/// Puts the keyboard on the safe answer of a dialog when it opens, so the
/// focus moves into the dialog and Space answers Cancel, never the removal.
struct DialogFirstFocus: ViewModifier {
    @FocusState private var focused: Bool
    func body(content: Content) -> some View {
        content
            .focused($focused)
            .onAppear { DispatchQueue.main.async { focused = true } }
    }
}

extension View {
    /// For the Cancel (or Back, or Close) button of a dialog.
    func dialogFirstFocus() -> some View { modifier(DialogFirstFocus()) }
}

// MARK: Buttons

/// The four kinds of button. Primary: the one action of a screen. Secondary:
/// another action of equal size. Quiet: a small action beside a row.
/// Destructive: a small action that removes something.
enum ButtonKind { case primary, secondary, quiet, destructive, warning }

struct StyledButton: View {
    let configuration: ButtonStyleConfiguration
    let kind: ButtonKind
    @Environment(\.isEnabled) private var enabled
    @Environment(\.isFocused) private var focused
    @Environment(\.forceFocusRing) private var forced
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var hover = false

    private var large: Bool { kind == .primary || kind == .secondary || kind == .warning }

    private var foreground: Color {
        switch kind {
        case .destructive: Palette.bad
        case .warning: Color.black.opacity(0.85)
        case .primary: Palette.onAccent
        default: Palette.text
        }
    }

    private var fill: AnyShapeStyle {
        switch kind {
        case .primary: AnyShapeStyle(Palette.accent)
        case .secondary: AnyShapeStyle(hover ? Palette.chipHover : Palette.chip)
        case .quiet: AnyShapeStyle(hover ? Palette.chipHover : Palette.chip.opacity(0.8))
        case .destructive: AnyShapeStyle(Palette.bad.opacity(hover ? 0.26 : 0.16))
        case .warning: AnyShapeStyle(Palette.warn.opacity(hover ? 1 : 0.92))
        }
    }

    private var stroke: Color {
        switch kind {
        case .primary: Color.white.opacity(0.28)
        case .destructive: Palette.bad.opacity(0.5)
        case .warning: Color.white.opacity(0.4)
        default: Palette.hairline
        }
    }

    var body: some View {
        let pressed = configuration.isPressed
        configuration.label
            .font(large ? Typo.button : Typo.buttonSmall)
            .foregroundStyle(foreground)
            .padding(.horizontal, large ? Gap.l : Gap.m)
            .padding(.vertical, large ? Gap.sm : Gap.tight)
            .background {
                ZStack {
                    Capsule().fill(fill)
                    if kind == .primary {
                        Capsule().fill(Color.white).opacity(pressed ? 0 : (hover ? 0.14 : 0))
                        Capsule().fill(Color.black).opacity(pressed ? 0.16 : 0)
                    }
                }
            }
            .overlay(Capsule().strokeBorder(stroke, lineWidth: 1))
            .overlay(Capsule().strokeBorder(Palette.focus, lineWidth: 2).padding(-3).opacity((focused || forced) && enabled ? 1 : 0))
            .shadow(color: kind == .primary && enabled ? Palette.purple.opacity(hover ? 0.38 : 0.22) : .clear,
                    radius: hover ? 14 : 9, y: 3)
            .contentShape(Capsule())
            .scaleEffect(pressed && !reduceMotion ? Motion.pressScale : 1)
            .opacity(enabled ? 1 : 0.4)
            .onHover { hover = $0 }
            .motion(.hover, value: hover)
            .motion(.press, value: pressed)
            .focusEffectDisabled()
    }
}

/// The press of a row, a tile or a link: it sinks a little while the button is
/// down, the same everywhere. Under Reduce Motion it does not move. The whole
/// label takes the click.
struct PressableStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        PressableBody(configuration: configuration)
    }
}

private struct PressableBody: View {
    let configuration: ButtonStyleConfiguration
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    var body: some View {
        let pressed = configuration.isPressed
        configuration.label
            .contentShape(Rectangle())
            .scaleEffect(pressed && !reduceMotion ? Motion.pressScale : 1)
            .motion(.press, value: pressed)
    }
}

/// The main action (`prominent`), or a second action of the same size.
struct PillButtonStyle: ButtonStyle {
    var prominent = true
    func makeBody(configuration: Configuration) -> some View {
        StyledButton(configuration: configuration, kind: prominent ? .primary : .secondary)
    }
}

/// The main action of a run that cannot be undone: a warning colour.
struct WarningButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        StyledButton(configuration: configuration, kind: .warning)
    }
}

/// A small, quiet action.
struct ChipButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        StyledButton(configuration: configuration, kind: .quiet)
    }
}

/// A small action that removes something: red text on a faint red.
struct DestructiveButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        StyledButton(configuration: configuration, kind: .destructive)
    }
}

/// A choice among a few, drawn as one part of a segmented group.
struct ChipChoice: View {
    let title: String
    let chosen: Bool
    let action: () -> Void

    var body: some View {
        // The padding and the pill are in the style: the whole pill takes the click.
        Button(action: action) { Text(title) }
            .buttonStyle(ChipChoiceStyle(chosen: chosen))
            .focusEffectDisabled()
            .accessibilityAddTraits(chosen ? .isSelected : [])
    }
}

/// The look of a `ChipChoice`: its pill, its hover, its press and its keyboard
/// focus ring. The ring is drawn here, inside the style, where the button's
/// focus is known; the system's own ring is switched off on the button.
struct ChipChoiceStyle: ButtonStyle {
    var chosen: Bool
    func makeBody(configuration: Configuration) -> some View {
        ChipChoiceBody(configuration: configuration, chosen: chosen)
    }
}

private struct ChipChoiceBody: View {
    let configuration: ButtonStyleConfiguration
    let chosen: Bool
    @Environment(\.isFocused) private var focused
    @Environment(\.forceFocusRing) private var forced
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var hover = false

    var body: some View {
        let pressed = configuration.isPressed
        let ring = focused || forced
        configuration.label
            .font(Typo.buttonSmall)
            .foregroundStyle(chosen ? Palette.text : Palette.secondary)
            .padding(.horizontal, Gap.m).padding(.vertical, Gap.tight)
            .background(Capsule().fill(chosen ? Palette.chipChosen : (hover ? Palette.chip : Color.clear)))
            .overlay(Capsule().strokeBorder(chosen ? Palette.chipChosenStroke : Color.clear, lineWidth: 1))
            .overlay(Capsule().strokeBorder(Palette.focus, lineWidth: 2).opacity(ring ? 1 : 0))
            .contentShape(Capsule())
            .scaleEffect(pressed && !reduceMotion ? Motion.pressScale : 1)
            .onHover { hover = $0 }
            .motion(.hover, value: hover)
            .motion(.press, value: pressed)
            .testMark("ring:chip:\(chosen)", ring ? "shown" : "hidden")
    }
}

/// A row of `ChipChoice` parts on one dark track.
struct SegmentedGroup<Content: View>: View {
    @ViewBuilder var content: Content
    var body: some View {
        HStack(spacing: Gap.xxs) { content }
            .padding(3)
            .background(Capsule().fill(Palette.sunken))
            .overlay(Capsule().strokeBorder(Palette.hairline, lineWidth: 1))
    }
}

// MARK: Ticks and switches

/// A tick drawn for this app: empty, ticked or mixed.
struct TickBox: View {
    /// The side of the square that takes a click.
    static let target: CGFloat = 28
    var state: TickState
    var enabled = true
    @State private var hover = false

    var body: some View {
        ZStack {
            Circle().fill(state == .off ? AnyShapeStyle(hover && enabled ? Palette.chipHover : Palette.row)
                                        : AnyShapeStyle(Palette.accent))
            Circle().strokeBorder(state == .off ? Palette.secondary : Color.white.opacity(0.4),
                                  lineWidth: state == .off ? 1.5 : 1)
            if state == .on {
                Image(systemName: "checkmark").font(Typo.icon(.s, .heavy))
                    .transition(.scale(scale: 0.3).combined(with: .opacity))
            }
            if state == .mixed {
                Image(systemName: "minus").font(Typo.icon(.s, .heavy))
                    .transition(.scale(scale: 0.3).combined(with: .opacity))
            }
        }
        .frame(width: 22, height: 22)
        .foregroundStyle(Palette.onAccent)
        .opacity(enabled ? 1 : 0.35)
        .animation(reduceMotion ? nil : Motion.tick, value: state)
        // The drawing is 22 points; the target is 28 and all of it takes the
        // click, also inside the empty ring of an unticked box. A plain button
        // hits only where its label draws, so this must say so.
        .frame(width: TickBox.target, height: TickBox.target)
        .contentShape(Rectangle())
        .onHover { hover = $0 }
        .motion(.hover, value: hover)
        .accessibilityHidden(true)
    }

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
}

/// The capsule of a switch: the knob slides, unless Reduce Motion is on.
struct ToggleCapsule: View {
    var on: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    var body: some View {
        ZStack(alignment: on ? .trailing : .leading) {
            Capsule().fill(on ? AnyShapeStyle(Palette.accent) : AnyShapeStyle(Palette.chipHover))
            Circle().fill(Palette.onAccent).padding(2).shadow(color: Color.black.opacity(0.25), radius: 1.5, y: 1)
        }
        .frame(width: 38, height: 22)
        .overlay(Capsule().strokeBorder(Palette.hairline, lineWidth: 1))
        .animation(reduceMotion ? nil : Motion.knob, value: on)
    }
}

/// The dry-run switch, drawn here so it looks the same everywhere.
struct DryRunSwitch: View {
    let model: ModuleModel
    var body: some View {
        // Only in developer mode; otherwise nothing is drawn.
        if model.showsDryRunSwitch { switchView }
    }

    private var switchView: some View {
        let on = model.dryRun
        return Button {
            model.dryRun.toggle()
        } label: {
            HStack(spacing: Gap.s) {
                ToggleCapsule(on: on)
                Text("Dry Run").font(Typo.buttonSmall)
                    .foregroundStyle(Palette.text)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(PressableStyle())
        .disabled(!model.canChangeDryRun)
        .opacity(model.canChangeDryRun ? 1 : 0.45)
        .accessibilityLabel("Dry Run")
        .accessibilityValue(on ? "On" : "Off")
        .help("A dry run shows what would be removed and removes nothing.")
    }
}

/// The choice between the Trash and deleting for good, with the one sentence
/// that says what it changes. Shown only when the engine offers it, and only on
/// the screens that start a clean. It is never remembered.
struct RemovalChoice: View {
    let model: ModuleModel
    var body: some View {
        if model.supportsPermanentDelete { content }
    }

    private var content: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            SegmentedGroup {
                ChipChoice(title: RemovalText.trashChoice, chosen: model.removal == .trash) { model.setRemoval(.trash) }
                    .recordFrame("removal-trash")
                ChipChoice(title: RemovalText.permanentChoice, chosen: model.removal == .deletePermanently) {
                    model.setRemoval(.deletePermanently)
                }
                .recordFrame("removal-permanent")
            }
            .fixedSize()
            .disabled(!model.canChangeRemoval)
            .opacity(model.canChangeRemoval ? 1 : 0.55)
            .accessibilityElement(children: .contain)
            .accessibilityLabel("What a clean does with what it removes")
            .help(RemovalText.explanationDetail)
            Text(RemovalText.explanation)
                .font(Typo.small).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: 420, alignment: .leading)
        }
    }
}

// MARK: Messages and chips

struct Banner: View {
    /// `note` is the calm kind: plain secondary text with a small neutral glyph, no box and no colour. Most lines that
    /// tell the person something belong here. `warning` is only for what costs data or changed the Mac in a way they
    /// must know; `bad` is for a failure.
    enum Kind { case note, info, warning, bad }
    var kind: Kind
    var text: String
    var body: some View {
        if kind == .note {
            HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
                Image(systemName: "info.circle").font(Typo.icon(.s, .regular)).foregroundStyle(Palette.secondary)
                    .accessibilityHidden(true)
                Text(text).font(Typo.small).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 0)
            }
            .accessibilityElement(children: .combine)
        } else {
            boxed
        }
    }

    private var boxed: some View {
        let colour: Color = switch kind { case .note, .info: Palette.info; case .warning: Palette.warn; case .bad: Palette.bad }
        let symbol = switch kind { case .note, .info: "info.circle.fill"; case .warning: "exclamationmark.triangle.fill"; case .bad: "xmark.octagon.fill" }
        return HStack(alignment: .top, spacing: Gap.cozy) {
            Image(systemName: symbol).font(Typo.icon(.l, .regular)).foregroundStyle(colour).padding(.top, 1)
                .accessibilityHidden(true)
            Text(text).font(Typo.body).foregroundStyle(Palette.text)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.sm)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(colour.opacity(0.12)))
        .overlay(RoundedRectangle(cornerRadius: Radius.small, style: .continuous)
            .strokeBorder(colour.opacity(0.4), lineWidth: 1))
        .accessibilityElement(children: .combine)
    }
}

/// A small label with an icon: a warning, a reason, a state. The text is
/// always shown; the colour only helps.
struct StatusChip: View {
    var text: String
    var symbol: String? = nil
    var tint: Color = Palette.secondary
    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Gap.xs) {
            if let symbol {
                Image(systemName: symbol).font(Typo.icon(.xs, .bold)).accessibilityHidden(true)
            }
            Text(text).font(Typo.tag).fixedSize(horizontal: false, vertical: true)
        }
        .foregroundStyle(tint)
        .padding(.horizontal, Gap.s).padding(.vertical, 3)
        .background(RoundedRectangle(cornerRadius: Radius.status, style: .continuous).fill(tint.opacity(0.16)))
    }
}

/// How serious a line of explanation is. Plain facts are not warnings.
enum ReasonTier {
    /// A fact: shared, asked one at a time, held back by name.
    case note
    /// Something to act on: quit the app, a part that could not be read. Shown calmly, like a note.
    case caution
    /// Needs an administrator, protected, a system file.
    case locked
    /// A failed outcome.
    case failed

    var symbol: String {
        switch self {
        case .note: "info.circle"
        case .caution: "arrow.right.circle"
        case .locked: "lock.fill"
        case .failed: "xmark.octagon.fill"
        }
    }

    var tint: Color {
        switch self {
        case .note, .locked: Palette.secondary
        case .caution: Palette.secondary
        case .failed: Palette.bad
        }
    }

    /// Said before the text by a screen reader, where the colour would carry it.
    var spoken: String {
        switch self {
        case .note: ""
        case .caution: "Note. "
        case .locked: "Locked. "
        case .failed: "Failed. "
        }
    }
}

/// A quiet line of explanation with a small icon, for the reason a row is
/// locked or a part is held back. Full sentences stay readable.
struct ReasonLine: View {
    var text: String
    var tier: ReasonTier = .caution
    /// Most lines the text may take; nil for all of them.
    var lineLimit: Int? = nil
    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Gap.tight) {
            Image(systemName: tier.symbol).font(Typo.icon(.xs, .bold)).foregroundStyle(tier.tint)
                .accessibilityHidden(true)
            // A failure is plain text with a small red sign; the colour is for the sign only.
            Text(text).font(Typo.caption).foregroundStyle(tier == .failed ? Palette.text : tier.tint.opacity(0.95))
                .lineLimit(lineLimit)
                .fixedSize(horizontal: false, vertical: true)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(tier.spoken + text)
    }
}

/// The heading of a part of a list: small capitals, with a count.
struct SectionTitle: View {
    var title: String
    var count: Int? = nil
    var detail: String? = nil
    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xxs) {
            HStack(spacing: Gap.s) {
                Text(title).font(Typo.section).textCase(.uppercase).tracking(0.6).foregroundStyle(Palette.secondary)
                if let count {
                    Text("\(count)").font(Typo.tag).monospacedDigit().foregroundStyle(Palette.secondary)
                        .padding(.horizontal, 7).padding(.vertical, 1)
                        .background(Capsule().fill(Palette.chip))
                }
            }
            if let detail { Text(detail).font(Typo.caption).foregroundStyle(Palette.tertiary) }
        }
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isHeader)
    }
}

// MARK: Pictures

/// The symbols of each module's picture. The small symbol of a module, in the
/// sidebar and on its tiles, is in `CategorySymbol`.
@MainActor
enum ModuleSymbol {
    /// The big symbol and the two small ones that make the module's picture.
    static func art(_ id: String) -> (main: String, left: String, right: String) {
        switch id {
        case "cleanup": ("sparkles", "trash", "doc.text")
        case "developer": ("hammer.fill", "terminal", "shippingbox")
        case "virtual-machines": ("cube.fill", "externaldrive", "display")
        case "ai-models": ("cpu.fill", "brain", "bolt")
        case "applications": ("square.grid.2x2.fill", "app.dashed", "arrow.uturn.backward")
        case AppModel.memoryID: ("memorychip.fill", "speedometer", "arrow.triangle.2.circlepath")
        case AppModel.startupID: ("power", "clock", "bolt")
        case filesModuleID: ("scalemass.fill", "film", "archivebox")
        case AppModel.overviewID: ("gauge.with.dots.needle.67percent", "internaldrive", "sparkles")
        case AppModel.protectionID: ("shield.fill", "ladybug", "lock")
        case AppModel.networkID: ("network", "globe", "antenna.radiowaves.left.and.right")
        case AppModel.firewallID: ("lock.shield.fill", "network", "hand.raised.fill")
        default: ("sparkles", "trash", "doc.text")
        }
    }

    /// Small differences of tilt, so the pictures do not look stamped.
    static func variant(_ id: String) -> Int {
        ["cleanup", "developer", "virtual-machines", "ai-models", "applications", AppModel.memoryID, AppModel.startupID, filesModuleID,
         AppModel.overviewID, AppModel.protectionID, AppModel.networkID, AppModel.firewallID]
            .firstIndex(of: id) ?? 0
    }
}

/// The picture of a module: a glass tile with its symbol, two smaller tiles
/// that hint at what the module handles, and a few sparkles. Drawn from shapes
/// and system symbols, in this app's own style.
struct ModuleArt: View {
    var moduleID: String
    /// A symbol for the big tile instead of the module's own.
    var mainSymbol: String? = nil

    private func small(_ symbol: String, _ side: CGFloat) -> some View {
        RoundedRectangle(cornerRadius: side * 0.3, style: .continuous)
            .fill(LinearGradient(colors: [Palette.chipHover, Palette.row],
                                 startPoint: .top, endPoint: .bottom))
            .overlay(RoundedRectangle(cornerRadius: side * 0.3, style: .continuous).strokeBorder(Palette.edge, lineWidth: 1))
            .overlay(Image(systemName: symbol).font(Typo.art(side * 0.42)).foregroundStyle(Palette.lilac))
            .frame(width: side, height: side)
    }

    var body: some View {
        let s = ModuleSymbol.art(moduleID)
        let v = ModuleSymbol.variant(moduleID)
        let flip: CGFloat = v % 2 == 0 ? 1 : -1
        ZStack {
            Circle().fill(RadialGradient(colors: [Palette.glow, .clear], center: .center,
                                         startRadius: 4, endRadius: 120))
            small(s.left, 58).rotationEffect(.degrees(-9 * Double(flip))).offset(x: -84 * flip, y: 38)
            small(s.right, 50).rotationEffect(.degrees(8 * Double(flip))).offset(x: 88 * flip, y: -34)
            RoundedRectangle(cornerRadius: 34, style: .continuous).fill(Palette.accent)
                .overlay(RoundedRectangle(cornerRadius: 34, style: .continuous).strokeBorder(Palette.edge, lineWidth: 1.5))
                .overlay(Image(systemName: mainSymbol ?? s.main).font(Typo.art(56)).foregroundStyle(Palette.onAccent)
                    .shadow(color: Color.black.opacity(0.25), radius: 3, y: 2))
                .frame(width: 124, height: 124)
                .rotationEffect(.degrees(Double((v % 3) - 1) * 3))
                .shadow(color: Palette.accentShadow, radius: 26, y: 12)
            Sparkle().fill(Palette.lilac).frame(width: 26, height: 26).offset(x: 70 * flip, y: -66)
            Sparkle().fill(Palette.lilac.opacity(0.7)).frame(width: 14, height: 14).offset(x: -68 * flip, y: -48)
        }
        .frame(width: 260, height: 200)
        .accessibilityHidden(true)
    }
}

/// A four-pointed star.
struct Sparkle: Shape {
    func path(in r: CGRect) -> Path {
        var p = Path()
        let c = CGPoint(x: r.midX, y: r.midY)
        let o = min(r.width, r.height) / 2
        let i = o * 0.22
        for k in 0..<8 {
            let a = Double(k) * .pi / 4 - .pi / 2
            let rad = k % 2 == 0 ? o : i
            let pt = CGPoint(x: c.x + CGFloat(cos(a)) * rad, y: c.y + CGFloat(sin(a)) * rad)
            if k == 0 { p.move(to: pt) } else { p.addLine(to: pt) }
        }
        p.closeSubpath()
        return p
    }
}

/// The calm picture of a scan: rings that widen and fade around the module's
/// symbol. It stands still when Reduce Motion is on and in pictures.
struct ScanPulse: View {
    var symbol: String
    @Environment(\.staticRender) private var staticRender
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var on = false

    private var moves: Bool { !staticRender && !reduceMotion }

    var body: some View {
        ZStack {
            ForEach(0..<3, id: \.self) { i in
                Circle().strokeBorder(Palette.lilac, lineWidth: 1.5)
                    .frame(width: 120, height: 120)
                    .scaleEffect(moves ? (on ? 2.0 : 1.0) : 1.0 + 0.3 * CGFloat(i))
                    .opacity(moves ? (on ? 0 : 0.5) : 0.34 - 0.1 * Double(i))
                    .animation(moves ? Motion.scanRing.repeatForever(autoreverses: false).delay(0.9 * Double(i)) : nil,
                               value: on)
            }
            RoundedRectangle(cornerRadius: 28, style: .continuous).fill(Palette.accent)
                .overlay(RoundedRectangle(cornerRadius: 28, style: .continuous).strokeBorder(Palette.edge, lineWidth: 1.5))
                .overlay(Image(systemName: symbol).font(Typo.art(44)).foregroundStyle(Palette.onAccent))
                .frame(width: 100, height: 100)
                .shadow(color: Palette.accentShadow, radius: 22, y: 8)
        }
        .frame(width: 250, height: 250)
        .onAppear { if moves { on = true } }
        .accessibilityLabel("Scanning")
    }
}

/// A slim progress bar.
struct ProgressBar: View {
    var fraction: Double
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    var body: some View {
        GeometryReader { g in
            ZStack(alignment: .leading) {
                Capsule().fill(Palette.chip)
                Capsule().fill(Palette.accent).frame(width: max(8, g.size.width * min(1, max(0, fraction))))
                    .animation(reduceMotion ? Motion.fade : Motion.standard, value: fraction)
            }
        }
        .frame(height: 8)
    }
}

/// A turning arc for work of unknown length.
struct Spinner: View {
    @State private var turn = false
    @Environment(\.staticRender) private var staticRender
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    var body: some View {
        let moves = !staticRender && !reduceMotion
        Circle().trim(from: 0.05, to: 0.7)
            .stroke(Palette.accent, style: StrokeStyle(lineWidth: 5, lineCap: .round))
            .frame(width: 44, height: 44)
            .rotationEffect(.degrees(turn && moves ? 360 : 0))
            .animation(moves ? Motion.spin : nil, value: turn)
            .onAppear { if moves { turn = true } }
            .accessibilityLabel("Working")
    }
}

/// The first read of a long list (design 23): the turning arc over one quiet line, centred in all the space the
/// rows would take.
struct ListLoading: View {
    let status: String
    var body: some View {
        VStack(spacing: Gap.s) {
            Spinner().scaleEffect(0.6).frame(width: 30, height: 30)
            Text(status).font(Typo.caption).foregroundStyle(Palette.secondary)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .center)
        .accessibilityElement(children: .combine)
        .testMark("list-loading", status)
    }
}

/// A next page of a long list (design 23): a small turning arc beside one quiet line, under the last row.
struct ListLoadingRow: View {
    let status: String
    var body: some View {
        HStack(spacing: Gap.xs) {
            Spinner().scaleEffect(0.32).frame(width: 18, height: 18)
            Text(status).font(Typo.caption).foregroundStyle(Palette.secondary)
        }
        .frame(maxWidth: .infinity, alignment: .center)
        .padding(.vertical, Gap.s)
        .accessibilityElement(children: .combine)
        .testMark("list-loading-row", status)
    }
}

/// A block of monospaced lines, for log tails.
struct LogLines: View {
    var lines: [String]
    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            ForEach(Array(lines.enumerated()), id: \.offset) { _, l in
                Text(l).font(Typo.path).foregroundStyle(Palette.secondary)
                    .lineLimit(2).textSelection(.enabled)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(Gap.m)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.sunken))
    }
}

// MARK: Search

/// A search field: a magnifier, the text, and a clear button. Pictures draw
/// a plain stand-in, as a text field draws nothing there. Escape clears the
/// text first; only an empty field passes Escape on (`onEscape`, for Back).
/// Find (Command-F) puts the cursor in it.
struct SearchField: View {
    let prompt: String
    @Binding var text: String
    /// Set while the field has the keyboard, so a Back button can give up its
    /// own Escape key to the field.
    var focus: Binding<Bool>? = nil
    /// What Escape does when the field is already empty.
    var onEscape: (() -> Void)? = nil
    @Environment(\.staticRender) private var staticRender
    @Environment(\.findCount) private var findCount
    @FocusState private var focused: Bool

    var body: some View {
        HStack(spacing: Gap.s) {
            Image(systemName: "magnifyingglass").font(Typo.icon(.m, .medium))
                .foregroundStyle(Palette.secondary).accessibilityHidden(true)
            if staticRender {
                Text(text.isEmpty ? prompt : text).font(Typo.body)
                    .foregroundStyle(text.isEmpty ? Palette.tertiary : Palette.text)
                    .frame(maxWidth: .infinity, alignment: .leading)
            } else {
                TextField(prompt, text: $text).textFieldStyle(.plain)
                    .font(Typo.body).foregroundStyle(Palette.text)
                    .focused($focused)
                    .onExitCommand { escape() }
                    .accessibilityLabel(prompt)
            }
            if !text.isEmpty {
                Button { text = "" } label: {
                    Image(systemName: "xmark.circle.fill").font(Typo.icon(.l, .regular)).foregroundStyle(Palette.secondary)
                        .frame(width: 24, height: 24).contentShape(Rectangle())
                }
                .buttonStyle(PressableStyle())
                .accessibilityLabel("Clear the search")
                .help("Clear the search")
            }
        }
        .padding(.horizontal, Gap.sm).padding(.vertical, Gap.tight)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.sunken))
        .overlay(RoundedRectangle(cornerRadius: Radius.small, style: .continuous)
            .strokeBorder(focused ? Palette.focus : Palette.hairline, lineWidth: focused ? 2 : 1))
        .contentShape(Rectangle())
        .onTapGesture { focused = true }
        .onChange(of: focused) { _, now in focus?.wrappedValue = now }
        .onChange(of: findCount) { _, _ in focused = true }
        .testMark("search-focused", focused ? "yes" : "no")
    }

    /// Escape: the text goes first; an empty field lets go of the keyboard and
    /// passes the key on.
    private func escape() {
        if !text.isEmpty { text = ""; return }
        focused = false
        onEscape?()
    }
}

// MARK: Window

/// A strip that moves the window when it is dragged: the window has no title
/// bar, so the top of the window must say so. Pictures draw nothing for it.
struct DragStrip: View {
    @Environment(\.staticRender) private var staticRender
    var body: some View {
        if staticRender { Color.clear } else { DragStripView() }
    }
}

private struct DragStripView: NSViewRepresentable {
    final class Strip: NSView {
        override var mouseDownCanMoveWindow: Bool { true }
    }
    func makeNSView(context: Context) -> Strip { Strip() }
    func updateNSView(_ nsView: Strip, context: Context) {}
}

/// Remembers the window's place and size between launches: the system saves
/// and restores the frame under one name. The window can never be made smaller than its minimum, and a
/// saved frame that is smaller than that, or that lies off the screen, is grown or moved back.
private struct WindowFrameKeeper: NSViewRepresentable {
    let name: String
    final class Keeper: NSView {
        var name = ""
        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            guard let w = window else { return }
            if !name.isEmpty, w.frameAutosaveName != name { w.setFrameAutosaveName(name) }
            let content = NSSize(width: Metrics.minWidth, height: Metrics.minHeight)
            w.contentMinSize = content
            let frameMin = w.frameRect(forContentRect: NSRect(origin: .zero, size: content)).size
            w.minSize = frameMin
            let visible = (w.screen ?? NSScreen.main)?.visibleFrame ?? NSRect(x: 0, y: 0, width: 1440, height: 900)
            let fitted = WindowFrameMath.fit(frame: w.frame, minSize: frameMin, visible: visible)
            if fitted != w.frame { w.setFrame(fitted, display: true) }
        }
    }
    func makeNSView(context: Context) -> Keeper { let k = Keeper(); k.name = name; return k }
    func updateNSView(_ nsView: Keeper, context: Context) {}
}

extension View {
    /// Keeps the window's frame between launches. Only the app's window asks for it.
    public func remembersWindowFrame(_ name: String = "PreenMainWindow") -> some View {
        background(WindowFrameKeeper(name: name))
    }
}

// MARK: Environment and test hooks

private struct StaticRenderKey: EnvironmentKey { static let defaultValue = false }

extension EnvironmentValues {
    /// True only when a test renders a screen to an image: ScrollView and
    /// TextField draw nothing there, so the views use plain stand-ins, and no
    /// bundle is read for an icon.
    var staticRender: Bool {
        get { self[StaticRenderKey.self] }
        set { self[StaticRenderKey.self] = newValue }
    }
}

private struct RenderNowKey: EnvironmentKey { static let defaultValue: Date? = nil }

extension EnvironmentValues {
    /// A fixed "now" for relative dates. Only tests set it, so pictures repeat.
    var renderNow: Date? {
        get { self[RenderNowKey.self] }
        set { self[RenderNowKey.self] = newValue }
    }
}

private struct StaticFullHeightKey: EnvironmentKey { static let defaultValue = false }

extension EnvironmentValues {
    /// With `staticRender`: show the whole content instead of clipping it.
    var staticFullHeight: Bool {
        get { self[StaticFullHeightKey.self] }
        set { self[StaticFullHeightKey.self] = newValue }
    }
}

private struct ScrollFadeForceKey: EnvironmentKey { static let defaultValue: ScrollFadeForce? = nil }
private struct ScrollProbeKey: EnvironmentKey { static let defaultValue: (@Sendable (CGFloat, CGFloat) -> Void)? = nil }

/// A test hook: shows the soft fades at the edges of a page that is drawn as a picture, where nothing scrolls.
struct ScrollFadeForce: Sendable { var top = false; var bottom = false }

extension EnvironmentValues {
    var scrollFadeForce: ScrollFadeForce? {
        get { self[ScrollFadeForceKey.self] }
        set { self[ScrollFadeForceKey.self] = newValue }
    }

    /// A test hook: told the width of the page's viewport and the width its content really takes, so a test
    /// can prove that a page never needs to scroll sideways.
    var scrollProbe: (@Sendable (CGFloat, CGFloat) -> Void)? {
        get { self[ScrollProbeKey.self] }
        set { self[ScrollProbeKey.self] = newValue }
    }
}

/// Where the content of a page lies in its scroll view: its top edge and its height.
private struct ScrollContentKey: PreferenceKey {
    static let defaultValue = CGRect.zero
    static func reduce(value: inout CGRect, nextValue: () -> CGRect) { value = nextValue() }
}

/// Turns the scroll bars of the scroll view around it off, whatever the system setting "Show scroll bars" says,
/// and keeps it from moving sideways. Scrolling with the wheel, the trackpad and the keyboard is not touched.
private struct ScrollBarsOff: NSViewRepresentable {
    final class Finder: NSView {
        override func viewDidMoveToWindow() { super.viewDidMoveToWindow(); apply() }
        override func layout() { super.layout(); apply() }
        func apply() {
            var v: NSView? = superview
            while let cur = v {
                if let sv = cur as? NSScrollView {
                    sv.hasVerticalScroller = false
                    sv.hasHorizontalScroller = false
                    sv.horizontalScrollElasticity = .none
                    sv.autohidesScrollers = true
                    return
                }
                v = cur.superview
            }
        }
    }
    func makeNSView(context: Context) -> Finder { Finder() }
    func updateNSView(_ nsView: Finder, context: Context) { nsView.apply() }
}

/// A page that scrolls up and down and never sideways, with no scroll bar. A soft fade at the top and bottom edge
/// says that more lies beyond; it shows only while there is more, and it never takes a click. In image tests the
/// scroll view becomes a clipped, top-aligned stack. With `centered` the content stands in the middle of the
/// space when it is shorter than the screen, and scrolls when it is longer.
struct Scroller<Content: View>: View {
    @Environment(\.staticRender) private var staticRender
    @Environment(\.staticFullHeight) private var fullHeight
    @Environment(\.scrollFadeForce) private var forced
    @Environment(\.scrollProbe) private var probe
    @State private var fade = (top: false, bottom: false)
    var centered = false
    @ViewBuilder var content: Content

    var body: some View {
        if staticRender && fullHeight {
            VStack(spacing: 0) { content }.frame(maxWidth: .infinity)
        } else if staticRender {
            let page = Color.clear.frame(maxWidth: .infinity, maxHeight: .infinity)
                .overlay(alignment: centered ? .center : .top) { content.fixedSize(horizontal: false, vertical: true) }
                .clipped()
            if let forced {
                page.modifier(EdgeFade(top: forced.top, bottom: forced.bottom))
            } else {
                page
            }
        } else {
            GeometryReader { g in
                ScrollView(.vertical, showsIndicators: false) {
                    content
                        .frame(maxWidth: .infinity, minHeight: centered ? g.size.height : nil)
                        .background(GeometryReader { c in
                            Color.clear.preference(key: ScrollContentKey.self, value: c.frame(in: .named("scroller")))
                        })
                }
                .scrollIndicators(.hidden)
                .coordinateSpace(name: "scroller")
                .background(ScrollBarsOff())
                .onPreferenceChange(ScrollContentKey.self) { r in
                    let e = ScrollFadeMath.edges(offset: Double(-r.minY), content: Double(r.height), viewport: Double(g.size.height))
                    if e.top != fade.top || e.bottom != fade.bottom { fade = (e.top, e.bottom) }
                    probe?(g.size.width, r.width)
                }
                .modifier(EdgeFade(top: fade.top, bottom: fade.bottom))
            }
        }
    }
}

/// The soft fade: the page's own pixels fade out over a few points at an edge, so it suits any background. It is
/// a mask, so it takes no click and draws no line. The mask is always there and only its colours change, so the
/// page below it keeps its identity (and its scroll position) when a fade comes or goes. Where nothing lies
/// beyond, the edge is left whole.
private struct EdgeFade: ViewModifier {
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

extension View {
    /// This page scrolls up and down when it is taller than the window, and stays in the middle when it is not.
    func scrolling() -> some View { Scroller(centered: true) { self } }
}

private struct RootStepsOpenKey: EnvironmentKey { static let defaultValue = false }

extension EnvironmentValues {
    /// A test hook: the steps of the helper's dry run are shown open in a picture of the confirmation.
    var rootStepsOpen: Bool {
        get { self[RootStepsOpenKey.self] }
        set { self[RootStepsOpenKey.self] = newValue }
    }
}

private struct ForceFocusRingKey: EnvironmentKey { static let defaultValue = false }
private struct FindCountKey: EnvironmentKey { static let defaultValue = 0 }

extension EnvironmentValues {
    /// A test hook: draws the keyboard focus ring as if the control had the
    /// keyboard, as a picture or a test cannot press Tab.
    var forceFocusRing: Bool {
        get { self[ForceFocusRingKey.self] }
        set { self[ForceFocusRingKey.self] = newValue }
    }

    /// Counts Find (Command-F) requests. A search field that changes with it takes focus.
    var findCount: Int {
        get { self[FindCountKey.self] }
        set { self[FindCountKey.self] = newValue }
    }
}

/// A test hook: it tells a test where a control is on screen, so a click test
/// aims at the control and not at a guess. The app sets no recorder, and the
/// modifier then adds nothing at all.
final class FrameRecorder: @unchecked Sendable {
    /// Frames by name, in the window's space with the origin at the top left.
    var frames: [String: CGRect] = [:]
    /// Facts a view reports about itself (a ring shown, a field focused), by name.
    var marks: [String: String] = [:]
}

private struct FrameRecorderKey: EnvironmentKey { static let defaultValue: FrameRecorder? = nil }

extension EnvironmentValues {
    var frameRecorder: FrameRecorder? {
        get { self[FrameRecorderKey.self] }
        set { self[FrameRecorderKey.self] = newValue }
    }
}

private struct RecordFrame: ViewModifier {
    @Environment(\.frameRecorder) private var recorder
    let name: String
    func body(content: Content) -> some View {
        if let recorder {
            content.background {
                GeometryReader { g in
                    Color.clear.onChange(of: g.frame(in: .global), initial: true) { _, f in recorder.frames[name] = f }
                }
            }
        } else {
            content
        }
    }
}

private struct TestMark: ViewModifier {
    @Environment(\.frameRecorder) private var recorder
    let name: String
    let value: String
    func body(content: Content) -> some View {
        if let recorder {
            content.onAppear { recorder.marks[name] = value }
                .onChange(of: value) { _, v in recorder.marks[name] = v }
        } else {
            content
        }
    }
}

extension View {
    func recordFrame(_ name: String) -> some View { modifier(RecordFrame(name: name)) }
    /// Tells a test a fact about this view. The app sets no recorder, and nothing is added.
    func testMark(_ name: String, _ value: String) -> some View { modifier(TestMark(name: name, value: value)) }
}

// MARK: Names and paths on the screen

extension String {
    /// A name from disk, safe to show: no character that reorders the text or hides one.
    var shownName: String { DisplayText.safe(self) }
    /// A path from disk, safe to show, and cut in the middle when it is absurdly long.
    var shownPath: String { DisplayText.path(self) }
}

extension ItemBody {
    /// The row's name and path as they are shown. Copy actions use the raw path.
    var shownName: String { DisplayText.safe(displayName) }
    var shownPath: String { DisplayText.path(path) }
}
