import AppKit
import SwiftUI
import PreenKit

// MARK: Ground and cards

/// The window's background: the flat ground.
struct Backdrop: View {
    var body: some View { Palette.base.ignoresSafeArea() }
}

struct TileBackground: ViewModifier {
    @Environment(\.inDialog) private var inDialog
    func body(content: Content) -> some View {
        content
            .environment(\.onCard, true)
            // A box in a dialog is sunken: a card there would be lighter than the dialog, or a card on a card.
            .background(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous).fill(inDialog ? Palette.well : Palette.tile))
            .overlay(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous)
                .strokeBorder(Palette.hairline, lineWidth: 1))
    }
}

private struct InDialogKey: EnvironmentKey { static let defaultValue = false }

extension EnvironmentValues {
    /// True for what stands in a dialog: its boxes are sunken (`well`) and its lists are as tall as their content.
    var inDialog: Bool {
        get { self[InDialogKey.self] }
        set { self[InDialogKey.self] = newValue }
    }
}

/// The raised surface of a dialog. The shadow is on the surface alone, so that nothing on it casts one.
struct DialogSurface: View {
    var body: some View {
        RoundedRectangle(cornerRadius: Radius.dialog, style: .continuous).fill(Palette.surfaceDialog)
            .shadow(color: Palette.dialogShadow, radius: 30, y: 14)
    }
}

/// The card of a dialog: the raised surface and a shadow, and read as one modal group.
struct DialogCard: ViewModifier {
    var width: CGFloat
    func body(content: Content) -> some View {
        content
            .environment(\.onCard, true)
            .environment(\.inDialog, true)
            .padding(Gap.l)
            // As wide as it wants to be, and never nearer to the edge of its page than 32.
            .frame(minWidth: 0, idealWidth: width, maxWidth: width)
            .background(DialogSurface())
            .accessibilityElement(children: .contain)
            .accessibilityAddTraits(.isModal)
            .padding(.horizontal, Gap.xl)
    }
}

/// Set while a dialog with its scrim is shown: the scrim alone dims the sidebar then.
struct ScrimShownKey: PreferenceKey {
    static let defaultValue = false
    static func reduce(value: inout Bool, nextValue: () -> Bool) { value = value || nextValue() }
}

/// The dimmed ground behind a dialog: one ground over the whole window, also when the dialog belongs to a part of a
/// page: the top edge, the sidebar and what stands above that part (their clicks are the window's own affair). On the page it takes every click, so nothing under the dialog can be reached.
struct Scrim: View {
    var body: some View {
        Color.clear
            .contentShape(Rectangle())
            .onTapGesture {}
            .background {
                Palette.scrim.padding(-PartSize.scrimReach).allowsHitTesting(false)
            }
            .preference(key: ScrimShownKey.self, value: true)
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
                    ScrollView(.vertical, showsIndicators: false) { content.environment(\.onCard, true).environment(\.inDialog, true).padding(Gap.l) }
                        .scrollIndicators(.hidden)
                        .frame(width: min(width, max(0, g.size.width - 2 * Gap.xl)), height: max(200, g.size.height - 2 * Gap.xl))
                        .background(DialogSurface())
                        .accessibilityElement(children: .contain)
                        .accessibilityAddTraits(.isModal)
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
    /// The hint of an empty text field, in the quietest text colour. The field gives its own name to the screen reader.
    func fieldHint(_ hint: String, shown: Bool) -> some View {
        overlay(alignment: .leading) {
            if shown {
                Text(hint).font(Typo.body).foregroundStyle(Palette.tertiary).lineLimit(1).recordFrame("search-hint")
                    .allowsHitTesting(false).accessibilityHidden(true)
            }
        }
    }
    func dialogCard(width: CGFloat) -> some View { modifier(DialogCard(width: width)) }
    func tile() -> some View { modifier(TileBackground()) }
    /// A list row: a card that lights up under the pointer. `tint` marks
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
    @Environment(\.forcedState) private var forcedState
    @Environment(\.cardPlace) private var place
    @Environment(\.inDialog) private var inDialog
    func body(content: Content) -> some View {
        let lit = (hover || forcedState == .hover) && interactive
        content
            .frame(minHeight: Metrics.row)
            // A row keeps the height of its words, also where the list is offered less room.
            .fixedSize(horizontal: false, vertical: true)
            .background {
                // In a `ListCard` the card is the ground, and the light follows its corners.
                if let place {
                    ground(place.shape, own: false, lit: lit)
                } else {
                    ground(RoundedRectangle(cornerRadius: Radius.small, style: .continuous), own: true, lit: lit)
                }
            }
            .onHover { hover = $0 }
            .motion(.hover, value: hover)
    }

    private func ground(_ shape: some Shape, own: Bool, lit: Bool) -> some View {
        ZStack {
            if own { shape.fill(inDialog ? Palette.well : Palette.row) }
            if let tint { shape.fill(tint) }
            shape.fill(Palette.rowHover).opacity(lit ? 1 : 0)
        }
    }
}

// MARK: Clicks on rows

private struct ClickCountKey: EnvironmentKey {
    /// How many clicks the click being handled is part of: the application's
    /// current event says it. A test that sends events straight to a window
    /// replaces it.
    static let defaultValue: @MainActor @Sendable () -> Int = { clicks(of: NSApp.currentEvent) }
}

/// Only an event of a mouse button has a count of clicks. AppKit throws when another one is asked, such as the
/// space bar on a tick box. That is one click.
func clicks(of event: NSEvent?) -> Int {
    switch event?.type {
    case .leftMouseDown, .leftMouseUp, .rightMouseDown, .rightMouseUp, .otherMouseDown, .otherMouseUp:
        event?.clickCount ?? 1
    default: 1
    }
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
    /// A row that opens on a press anywhere. The screen reader finds one control as large as the row, with its name and
    /// whether it is open; what stands in the row keeps its own press. The name and the arrow in the row are hidden from it.
    func rowOpens(_ name: String, open: Bool, _ action: @escaping () -> Void) -> some View {
        rowTap(action).background {
            Color.clear.accessibilityElement()
                .accessibilityLabel(name)
                .accessibilityValue(open ? "Open" : "Closed")
                .accessibilityAddTraits(.isButton)
                .accessibilityAction { action() }
        }
    }
    /// A quiet ground for a list or a result inside a dialog: never a card on the raised surface.
    func dialogWell() -> some View {
        padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.well))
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
        Button { if clickCount() <= 1 { action() } } label: { TickBox(state: state, enabled: enabled, atEdge: false) }
            .buttonStyle(PressableStyle(ringed: true)).disabled(!enabled)
            .accessibilityLabel(label)
            .accessibilityValue(value)
            .help(label)
            // The circle, with its focus ring, begins where the text of the card begins.
            .padding(.leading, -TickBox.inset).padding(.trailing, TickBox.inset)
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

/// The kinds of button, all of one height. Primary: the one action of a screen. Secondary: any other action.
/// Destructive: what removes something or cannot be undone, an outline and words in `bad`, never filled, so that it is
/// never taken for the main action.
enum ButtonKind { case primary, secondary, destructive }

private struct WideButtonsKey: EnvironmentKey { static let defaultValue = false }

extension EnvironmentValues {
    /// True where the buttons of a dialog stand one above the other: each is as wide as the dialog.
    var wideButtons: Bool {
        get { self[WideButtonsKey.self] }
        set { self[WideButtonsKey.self] = newValue }
    }
}

/// The two buttons of a dialog: the way back at the left, the main one at the right. When the words of both do not fit
/// on one line they stand one above the other in full width, the main one first. A word never breaks.
struct DialogButtons<Back: View, Main: View>: View {
    @ViewBuilder var back: Back
    @ViewBuilder var main: Main

    var body: some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: 0) {
                back
                Spacer(minLength: Gap.sm)
                main
            }
            VStack(spacing: Gap.s) {
                main
                back
            }
            .environment(\.wideButtons, true)
        }
    }
}

/// The way out of a dialog that asks nothing, as "Done" or "Close": the quiet button at the right edge. Escape and Return
/// press it.
struct DialogClose: View {
    let title: String
    var frame = "dialog-close"
    let action: () -> Void

    var body: some View {
        HStack(spacing: 0) {
            Spacer(minLength: 0)
            Button(title, action: action)
                .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                .background {
                    Button("", action: action).keyboardShortcut(.defaultAction)
                        .opacity(0).allowsHitTesting(false).accessibilityHidden(true)
                }
                .dialogFirstFocus()
                .recordFrame(frame)
        }
    }
}

/// The keyboard focus ring: 2 wide and 2 away from the control.
struct FocusRing<S: InsettableShape>: View {
    var shape: S
    var shown: Bool
    var body: some View {
        shape.strokeBorder(Palette.focus, lineWidth: PartSize.ring)
            .padding(-(PartSize.ring + PartSize.ringGap))
            .opacity(shown ? 1 : 0)
            .allowsHitTesting(false)
    }
}

/// The label of a button that can be busy. It keeps the width of the wider of its two faces, and while busy it
/// says what it is doing.
struct BusyLabel: View {
    var title: String
    var busyTitle: String
    var busy: Bool

    var body: some View {
        ZStack {
            Text(title).opacity(busy ? 0 : 1).accessibilityHidden(busy)
            HStack(spacing: Gap.s) {
                Spinner().scaleEffect(0.27).frame(width: 12, height: 12).accessibilityHidden(true)
                Text(busyTitle)
            }
            .opacity(busy ? 1 : 0).accessibilityHidden(!busy)
        }
        .lineLimit(1)
    }
}

struct StyledButton: View {
    let configuration: ButtonStyleConfiguration
    let kind: ButtonKind
    /// A second action that is on, as Reset of an app that is chosen for it.
    var chosen = false
    @Environment(\.isEnabled) private var enabled
    @Environment(\.isFocused) private var focused
    @Environment(\.forceFocusRing) private var forced
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.forcedState) private var forcedState
    @Environment(\.onCard) private var onCard
    @Environment(\.wideButtons) private var wide
    @State private var pointer = false

    private var hover: Bool { pointer || forcedState == .hover }

    /// Off is quiet: no accent and no strength of its own, so the eye never goes there first.
    private var foreground: Color {
        guard enabled else { return Palette.tertiary }
        return switch kind {
        case .destructive: Palette.bad
        case .primary: Palette.onAccent
        case .secondary: Palette.text
        }
    }

    private func fill(pressed: Bool) -> Color {
        guard enabled else { return kind == .primary ? Palette.chipHover : kind == .secondary ? Palette.chip : Color.clear }
        return switch kind {
        case .primary: pressed ? Palette.accentPressed : hover ? Palette.accentHover : Palette.accent
        case .secondary: chosen ? Palette.chosen : pressed || hover ? Palette.chipHover : Palette.chip
        case .destructive: pressed ? Palette.chipHover : hover ? Palette.chip : Color.clear
        }
    }

    private var stroke: Color {
        switch kind {
        case .primary: Color.clear
        case .secondary: onCard ? Palette.hairline : Color.clear
        case .destructive: enabled ? Palette.bad : Palette.hairline
        }
    }

    var body: some View {
        let pressed = (configuration.isPressed || forcedState == .pressed) && enabled
        configuration.label
            .font(Typo.button)
            .foregroundStyle(foreground)
            // The words stay on one line. Only a button as wide as its dialog may break them, so that none is lost.
            .lineLimit(wide ? nil : 1)
            .padding(.horizontal, PartSize.buttonPadding)
            .padding(.vertical, Gap.xxs)
            .frame(maxWidth: wide ? .infinity : nil, minHeight: Metrics.control)
            .background(Capsule().fill(fill(pressed: pressed)))
            .overlay(Capsule().strokeBorder(stroke, lineWidth: 1))
            .overlay(FocusRing(shape: Capsule(), shown: (focused || forced) && enabled))
            .contentShape(Capsule())
            .scaleEffect(pressed && !reduceMotion ? Motion.pressScale : 1)
            .onHover { pointer = $0 }
            .motion(.hover, value: hover)
            .motion(.hover, value: enabled)
            .motion(.press, value: pressed)
            .focusEffectDisabled()
    }
}

/// The press of a row, a tile or a link: it sinks a little while the button is
/// down, the same everywhere. Under Reduce Motion it does not move. The whole
/// label takes the click.
struct PressableStyle: ButtonStyle {
    /// A small control, as a tick or a switch, draws this window's focus ring instead of the system's.
    var ringed = false
    func makeBody(configuration: Configuration) -> some View {
        PressableBody(configuration: configuration, ringed: ringed)
    }
}

private struct PressableBody: View {
    let configuration: ButtonStyleConfiguration
    let ringed: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.isFocused) private var focused
    @Environment(\.forceFocusRing) private var forced
    var body: some View {
        let pressed = configuration.isPressed
        configuration.label
            .contentShape(Rectangle())
            .overlay(FocusRing(shape: Capsule(), shown: ringed && (focused || forced)))
            .focusEffectDisabled(ringed)
            .scaleEffect(pressed && !reduceMotion ? Motion.pressScale : 1)
            .motion(.press, value: pressed)
    }
}

/// The main action (`prominent`), or a second action.
struct PillButtonStyle: ButtonStyle {
    var prominent = true
    func makeBody(configuration: Configuration) -> some View {
        StyledButton(configuration: configuration, kind: prominent ? .primary : .secondary)
    }
}

/// The yes of a run that cannot be undone: an outline in `bad`. Return is never bound to it.
struct WarningButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        StyledButton(configuration: configuration, kind: .destructive)
    }
}

/// An action beside a row or on a card. `chosen` marks one that is on.
struct ChipButtonStyle: ButtonStyle {
    var chosen = false
    func makeBody(configuration: Configuration) -> some View {
        StyledButton(configuration: configuration, kind: .secondary, chosen: chosen)
    }
}

/// An action that removes something: an outline and words in `bad`.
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
    @Environment(\.forcedState) private var forcedState
    @Environment(\.isEnabled) private var enabled
    @State private var hover = false

    var body: some View {
        let pressed = configuration.isPressed || forcedState == .pressed
        let ring = focused || forced
        configuration.label
            .font(chosen ? Typo.captionStrong : Typo.buttonSmall)
            .foregroundStyle(chosen ? Palette.text : Palette.secondary)
            .padding(.horizontal, PartSize.smallPadding)
            .frame(minHeight: PartSize.small)
            .background(Capsule().fill(chosen ? Palette.chosen : (hover || forcedState == .hover ? Palette.chip : Color.clear)))
            .overlay(FocusRing(shape: Capsule(), shown: ring && enabled))
            .contentShape(Capsule())
            .scaleEffect(pressed && !reduceMotion ? Motion.pressScale : 1)
            .opacity(enabled ? 1 : PartSize.off)
            .onHover { hover = $0 }
            .motion(.hover, value: hover)
            .motion(.press, value: pressed)
            .testMark("ring:chip:\(chosen)", ring ? "shown" : "hidden")
    }
}

/// A row of `ChipChoice` parts on one track.
struct SegmentedGroup<Content: View>: View {
    @ViewBuilder var content: Content
    var body: some View {
        HStack(spacing: Gap.xxs) { content }
            .padding(3)
            .background(Capsule().fill(Palette.track))
    }
}

// MARK: Ticks and switches

/// A tick drawn for this app: empty, ticked or mixed.
struct TickBox: View {
    /// The side of the square that takes a click.
    static let target: CGFloat = PartSize.tickTarget
    var state: TickState
    var enabled = true
    /// The circle begins where the square does, so that ticks stand in the column of the text of a card.
    var atEdge = true
    @State private var hover = false
    @Environment(\.forcedState) private var forcedState
    /// The free room around the circle in its square.
    static let inset = (PartSize.tickTarget - PartSize.tick) / 2

    var body: some View {
        ZStack {
            Circle().fill(state != .off ? Palette.mark : (hover || forcedState == .hover) && enabled ? Palette.chipHover : Color.clear)
            if state == .off { Circle().strokeBorder(Palette.fieldBorder, lineWidth: 1.5) }
            if state == .on {
                Image(systemName: "checkmark").font(Typo.icon(.s, .bold))
                    .transition(.scale(scale: 0.3).combined(with: .opacity))
            }
            if state == .mixed {
                Image(systemName: "minus").font(Typo.icon(.s, .bold))
                    .transition(.scale(scale: 0.3).combined(with: .opacity))
            }
        }
        .frame(width: PartSize.tick, height: PartSize.tick)
        .foregroundStyle(Palette.base)
        .opacity(enabled ? 1 : PartSize.off)
        .animation(reduceMotion ? nil : Motion.tick, value: state)
        // The drawing is 22 points; the target is 28 and all of it takes the
        // click, also inside the empty ring of an unticked box. A plain button
        // hits only where its label draws, so this must say so.
        .frame(width: TickBox.target, height: TickBox.target)
        .contentShape(Rectangle())
        .onHover { hover = $0 }
        .motion(.hover, value: hover)
        .padding(.leading, atEdge ? -Self.inset : 0).padding(.trailing, atEdge ? Self.inset : 0)
        .accessibilityHidden(true)
    }

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
}

/// A box to tick with its words, for a `Toggle`: the tick of the lists, not the one of the system.
struct TickToggleStyle: ToggleStyle {
    func makeBody(configuration: Configuration) -> some View {
        Button { configuration.isOn.toggle() } label: {
            HStack(spacing: Gap.xs) {
                TickBox(state: configuration.isOn ? .on : .off)
                configuration.label
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(PressableStyle(ringed: true))
        .accessibilityRepresentation { Toggle(isOn: configuration.$isOn) { configuration.label } }
    }
}

/// One of several choices where only one holds: a ring, and a dot in `mark` when it is the chosen one.
struct RadioMark: View {
    var chosen: Bool
    var body: some View {
        ZStack {
            Circle().strokeBorder(chosen ? Palette.mark : Palette.fieldBorder, lineWidth: 1.5)
            Circle().fill(Palette.mark).padding(Gap.xxs + 1).opacity(chosen ? 1 : 0)
        }
        .frame(width: PartSize.tick - 2, height: PartSize.tick - 2)
        .accessibilityHidden(true)
    }
}

/// The capsule of a switch: the knob slides, unless Reduce Motion is on.
struct ToggleCapsule: View {
    var on: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    var body: some View {
        ZStack(alignment: on ? .trailing : .leading) {
            Capsule().fill(on ? Palette.mark : Palette.fieldBorder)
            Circle().fill(Palette.base).padding(2)
        }
        .frame(width: PartSize.switchWidth, height: PartSize.switchHeight)
        .animation(reduceMotion ? nil : Motion.knob, value: on)
    }
}

/// What the switch turns: a module's model, or Protection's.
@MainActor
protocol DryRunning: AnyObject {
    var showsDryRunSwitch: Bool { get }
    var canChangeDryRun: Bool { get }
    var dryRun: Bool { get set }
}
extension ModuleModel: DryRunning {}
extension ProtectionModel: DryRunning {}

/// The dry-run switch, drawn here so it looks the same everywhere.
struct DryRunSwitch: View {
    let model: any DryRunning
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
        .buttonStyle(PressableStyle(ringed: true))
        .disabled(!model.canChangeDryRun)
        .opacity(model.canChangeDryRun ? 1 : PartSize.off)
        .accessibilityLabel("Dry Run")
        .accessibilityValue(on ? "On" : "Off")
        .help("A dry run shows what would be removed and removes nothing.")
    }
}

/// The choice between the Trash and deleting for good, with the one sentence
/// that says what it changes beside it, where there is room. Shown only when the engine offers it, and only on
/// the screens that start a clean. It is never remembered.
struct RemovalChoice: View {
    let model: ModuleModel
    /// False where the words already stand beside it, as in the bar of Applications: the choice is alone then.
    var sentence = true
    var body: some View {
        if model.supportsPermanentDelete { content }
    }

    private var content: some View {
        let permanent = model.removal == .deletePermanently
        let line = sentence ? RemovalText.explanation(permanent: permanent, selected: model.items.filter { model.selected.contains($0.id) }) : nil
        // "Delete Permanently is on" outlasts the sentence that explains it. The choice itself is never cut.
        let warns = model.choosesPermanent && !model.dryRun
        return ViewThatFits(in: .horizontal) {
            HStack(spacing: Gap.sm) {
                choice
                if warns { PermanentCaption().fixedSize() }
                if let line { Text(line).font(Typo.small).foregroundStyle(Palette.secondary).lineLimit(1).fixedSize() }
            }
            // Where the caption does not fit beside the choice it stands on its own line, whole.
            if warns {
                HStack(spacing: Gap.sm) {
                    choice
                    PermanentCaption().fixedSize()
                }
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    choice
                    PermanentCaption().fixedSize()
                }
            } else {
                choice
            }
        }
    }

    private var choice: some View {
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
        .accessibilityElement(children: .contain)
        .accessibilityLabel("What a clean does with what it removes")
        .help(RemovalText.explanationDetail)
    }
}

// MARK: Messages and chips

struct Banner: View {
    /// `note` and `info` are the calm kinds: plain secondary text with a small neutral glyph, no box and no colour. Most lines that
    /// tell the person something belong here. `warning` is only for what costs data or changed the Mac in a way they
    /// must know; `bad` is for a failure.
    enum Kind { case note, info, warning, bad }
    var kind: Kind
    var text: String
    var body: some View {
        if kind == .note || kind == .info {
            HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
                Image(systemName: "info.circle").font(Typo.icon(.s)).foregroundStyle(Palette.secondary)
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
        // Only for loss of data or a failure that changed the Mac.
        let colour = kind == .bad ? Palette.bad : Palette.warn
        let symbol = kind == .bad ? "xmark.octagon" : "exclamationmark.triangle"
        return HStack(alignment: .top, spacing: Gap.cozy) {
            Image(systemName: symbol).font(Typo.icon(.l)).foregroundStyle(colour).padding(.top, 1)
                .accessibilityHidden(true)
            Text(text).font(Typo.body).foregroundStyle(Palette.text)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.sm)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(colour.opacity(Palette.stateGround)))
        .accessibilityElement(children: .combine)
    }
}

/// A small label with an icon: a warning, a reason, a state. The text is
/// always shown; the colour only helps.
struct StatusChip: View {
    var text: String
    /// A state always has a picture beside its word.
    var symbol: String? = nil
    var tint: Color = Palette.secondary
    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Gap.xs) {
            Image(systemName: symbol ?? "info.circle").font(Typo.icon(.xs)).accessibilityHidden(true)
            Text(text).font(Typo.tag).fixedSize(horizontal: false, vertical: true)
        }
        .foregroundStyle(tint)
        .padding(.horizontal, Gap.s).padding(.vertical, 3)
        .background(RoundedRectangle(cornerRadius: Radius.status, style: .continuous).fill(tint.opacity(Palette.stateGround)))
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
    /// An outcome that is known to have worked.
    case done

    var symbol: String {
        switch self {
        case .note: "info.circle"
        case .caution: "arrow.right.circle"
        case .locked: "lock"
        case .failed: "xmark.octagon"
        case .done: "checkmark.circle"
        }
    }

    var tint: Color {
        switch self {
        case .note, .locked: Palette.secondary
        case .caution: Palette.secondary
        case .failed: Palette.bad
        case .done: Palette.good
        }
    }

    /// Said before the text by a screen reader, where the colour would carry it.
    var spoken: String {
        switch self {
        case .note: ""
        case .caution: "Note. "
        case .locked: "Locked. "
        case .failed: "Failed. "
        case .done: "Done. "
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
            Image(systemName: tier.symbol).font(Typo.icon(.xs)).foregroundStyle(tier.tint)
                .accessibilityHidden(true)
            // A failure is plain text with a small red sign; the colour is for the sign only.
            Text(text).font(Typo.caption).foregroundStyle(tier == .failed || tier == .done ? Palette.text : tier.tint)
                .lineLimit(lineLimit)
                .fixedSize(horizontal: false, vertical: true)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(tier.spoken + text)
    }
}

/// What happened to one thing: the sign, its name, and the words of the outcome under it.
struct ResultRow: View {
    var tier: ReasonTier
    var name: String
    var line: String
    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Gap.tight) {
            Image(systemName: tier.symbol).font(Typo.icon(.s)).foregroundStyle(tier.tint).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: Gap.xxs) {
                Text(name).font(Typo.body).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
                Text(line).font(Typo.caption).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(tier.spoken)\(name). \(line)")
    }
}

/// The heading of a part of a list, with a count.
struct SectionTitle: View {
    var title: String
    var count: Int? = nil
    var detail: String? = nil
    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xxs) {
            HStack(spacing: Gap.s) {
                Text(title).font(Typo.heading).foregroundStyle(Palette.text)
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

/// The symbol of each module's loading, scanning and running picture. The small symbol of a module, in the
/// sidebar and on its tiles, is in `CategorySymbol`.
@MainActor
enum ModuleSymbol {
    static func symbol(_ id: String) -> String {
        switch id {
        case "cleanup": "sparkles"
        case "developer": "hammer"
        case "virtual-machines": "cube"
        case "ai-models": "cpu"
        case extensionsModuleID: "puzzlepiece.extension"
        case "applications": "square.grid.2x2"
        case AppModel.memoryID: "memorychip"
        case AppModel.startupID: "power"
        case updatesPageID: "arrow.down.app"
        case filesModuleID: "scalemass"
        case AppModel.overviewID: "gauge.with.dots.needle.67percent"
        case AppModel.protectionID: "shield"
        case AppModel.networkID: "network"
        case AppModel.firewallID: "lock.shield"
        case AppModel.agentsID: "person.badge.clock"
        default: "sparkles"
        }
    }
}

/// The two pale rings around a round accent shape of the given side. They breathe while `moving`; under Reduce
/// Motion and in a picture they stand still.
struct BreathingRings: View {
    var side: CGFloat
    var moving = true
    @Environment(\.staticRender) private var staticRender
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var grown = false

    private var moves: Bool { moving && !staticRender && !reduceMotion }

    var body: some View {
        ZStack {
            Circle().fill(Palette.accent.opacity(PartSize.ringOuterStrength))
                .frame(width: side + 2 * PartSize.ringOuter, height: side + 2 * PartSize.ringOuter)
            Circle().fill(Palette.accent.opacity(PartSize.ringInnerStrength))
                .frame(width: side + 2 * PartSize.ringInner, height: side + 2 * PartSize.ringInner)
        }
        .scaleEffect(moves && grown ? PartSize.ringBreath : 1)
        .animation(moves ? Motion.breathe : nil, value: grown)
        .frame(width: side, height: side)
        .allowsHitTesting(false)
        .accessibilityHidden(true)
        .onAppear { if moves { grown = true } }
    }
}

/// The calm picture of a scan: the module's symbol in `mark` with the breathing rings. It is no button, so it is never
/// filled with the accent. Beside it the words say what goes on.
struct ScanPulse: View {
    var symbol: String

    var body: some View {
        ZStack {
            BreathingRings(side: 120)
            Circle().fill(Palette.accent.opacity(PartSize.ringInnerStrength))
                .overlay(Image(systemName: symbol).font(Typo.art(44, .regular)).foregroundStyle(Palette.mark))
                .frame(width: 120, height: 120)
        }
        .frame(width: 250, height: 250)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Scanning")
    }
}

/// A slim bar. Progress is `mark`; a meter, which says how much of something is used or taken, is `data1`.
struct ProgressBar: View {
    var fraction: Double
    var tint = Palette.mark
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    var body: some View {
        GeometryReader { g in
            ZStack(alignment: .leading) {
                Capsule().fill(Palette.chip)
                Capsule().fill(tint).frame(width: max(8, g.size.width * min(1, max(0, fraction))))
                    .animation(reduceMotion ? Motion.fade : Motion.standard, value: fraction)
            }
        }
        .frame(height: PartSize.meter)
    }
}

/// The space of a disk: the used part, then the part macOS can free in a softer colour, on the quiet track. Hidden from
/// accessibility: the words beside it say the same.
struct DiskSpaceBar: View {
    var bar: MenuDiskBar
    var body: some View {
        GeometryReader { g in
            ZStack(alignment: .leading) {
                Capsule().fill(Palette.chip)
                Capsule().fill(Palette.data3)
                    .frame(width: g.size.width * min(1, bar.used + bar.purgeable))
                Capsule().fill(Palette.data1)
                    .frame(width: g.size.width * bar.used)
            }
        }
        .frame(height: PartSize.meter)
        .accessibilityHidden(true)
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
            .stroke(Palette.mark, style: StrokeStyle(lineWidth: 5, lineCap: .round))
            .frame(width: 44, height: 44)
            .rotationEffect(.degrees(turn && moves ? 360 : 0))
            .animation(moves ? Motion.spin : nil, value: turn)
            .onAppear { if moves { turn = true } }
            .accessibilityLabel("Working")
    }
}

/// The shape of the rows that are on their way. It comes after a short wait, so that a quick answer draws nothing.
/// The rows stand still; the words with them say what goes on.
struct LoadingShape: View {
    var rows = 4
    var body: some View {
        ListCard(Array(0..<rows), id: \.self) { _ in
            HStack(spacing: Gap.sm) {
                Circle().fill(Palette.chip).frame(width: PartSize.tick, height: PartSize.tick)
                VStack(alignment: .leading, spacing: Gap.s) {
                    Capsule().fill(Palette.chip).frame(width: 160, height: PartSize.meter)
                    Capsule().fill(Palette.chip).frame(width: 96, height: PartSize.meter)
                }
                Spacer(minLength: 0)
                Capsule().fill(Palette.chip).frame(width: 56, height: PartSize.meter)
            }
            .padding(.horizontal, Gap.m)
            .frame(height: Metrics.rowTwo)
        }
        .frame(maxWidth: Metrics.readable)
        .accessibilityHidden(true)
    }
}

/// Holds back its content for `PartSize.loadingDelay`, in the room it will take. A picture shows it at once.
struct AfterLoadingDelay: ViewModifier {
    @Environment(\.staticRender) private var staticRender
    @State private var due = false
    func body(content: Content) -> some View {
        content.opacity(due || staticRender ? 1 : 0)
            .task {
                try? await Task.sleep(for: .seconds(PartSize.loadingDelay))
                due = true
            }
    }
}

/// A page or a list with nothing to show: empty, failed or without its data. An icon, a sentence, one line on what to
/// do and at most one button, in the middle of the room it is given.
struct EmptyState: View {
    let symbol: String
    let title: String
    var detail = ""
    var button = ""
    /// Names the sentence and the button for the tests: `mark` and `mark-button`.
    var mark = "empty-state"
    /// The name of the button for the tests, when it has one of its own.
    var buttonFrame: String?
    var action: () -> Void = {}

    var body: some View {
        VStack(spacing: Gap.sm) {
            Image(systemName: symbol).font(Typo.art(32, .regular)).foregroundStyle(Palette.tertiary).accessibilityHidden(true)
            VStack(spacing: Gap.xs) {
                Text(verbatim: title).font(Typo.lead).foregroundStyle(Palette.text).testMark(mark, title)
                if !detail.isEmpty { Text(verbatim: detail).font(Typo.body).foregroundStyle(Palette.secondary) }
            }
            .multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true)
            .accessibilityElement(children: .combine)
            if !button.isEmpty {
                Button(button, action: action).buttonStyle(PillButtonStyle(prominent: false))
                    .padding(.top, Gap.xs).recordFrame(buttonFrame ?? "\(mark)-button")
            }
        }
        .frame(maxWidth: Metrics.readable)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .padding(.vertical, Gap.l)
    }
}

/// The first read of a long list: the shape of the rows over one quiet line, centred in all the space the
/// rows would take.
struct ListLoading: View {
    let status: String
    var body: some View {
        VStack(spacing: Gap.m) {
            LoadingShape().modifier(AfterLoadingDelay())
            Text(status).font(Typo.caption).foregroundStyle(Palette.secondary)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .center)
        .accessibilityElement(children: .combine)
        .testMark("list-loading", status)
    }
}

/// A next page of a long list: a small turning arc beside one quiet line, under the last row.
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
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.well))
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
    @Environment(\.forceFocusRing) private var forcedRing
    @FocusState private var focused: Bool

    var body: some View {
        HStack(spacing: Gap.s) {
            Image(systemName: "magnifyingglass").font(Typo.icon(.m))
                .foregroundStyle(Palette.secondary).accessibilityHidden(true)
            if staticRender {
                Text(text.isEmpty ? prompt : text).font(Typo.body)
                    .foregroundStyle(text.isEmpty ? Palette.tertiary : Palette.text)
                    .frame(maxWidth: .infinity, alignment: .leading)
            } else {
                // The hint is drawn here: the system draws its own in a grey too faint to read.
                TextField("", text: $text).textFieldStyle(.plain)
                    .font(Typo.body).foregroundStyle(Palette.text)
                    .focused($focused)
                    .fieldHint(prompt, shown: text.isEmpty)
                    .onExitCommand { escape() }
                    .accessibilityLabel(prompt)
            }
            if !text.isEmpty {
                Button { text = "" } label: {
                    Image(systemName: "xmark.circle.fill").font(Typo.icon(.l)).foregroundStyle(Palette.secondary)
                        .frame(width: 24, height: 24).contentShape(Rectangle())
                }
                .buttonStyle(PressableStyle())
                .accessibilityLabel("Clear the search")
                .help("Clear the search")
            }
        }
        .padding(.horizontal, PartSize.smallPadding)
        .frame(height: Metrics.control)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.field))
        .overlay(RoundedRectangle(cornerRadius: Radius.small, style: .continuous)
            .strokeBorder(Palette.fieldBorder, lineWidth: 1))
        .overlay(FocusRing(shape: RoundedRectangle(cornerRadius: Radius.small + PartSize.ring + PartSize.ringGap,
                                                   style: .continuous), shown: focused || forcedRing))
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
    /// A view beside the content that sets nothing can still bring the default here, before or after the frame of the
    /// content. The default is not a frame and never takes the place of one.
    static func reduce(value: inout CGRect, nextValue: () -> CGRect) {
        let next = nextValue()
        if next != defaultValue { value = next }
    }
}

/// Watches how far a page is scrolled and says at which edge more follows.
private struct ScrollEdges: ViewModifier {
    @Binding var fade: (top: Bool, bottom: Bool)
    let content: ScrollContentKey.Type
    @State private var frame = CGRect.zero
    @State private var viewport: CGFloat = 0

    private struct Edges: Equatable { var top = false, bottom = false }

    private func set(_ offset: CGFloat, _ height: CGFloat, _ room: CGFloat) {
        let e = ScrollFadeMath.edges(offset: Double(offset), content: Double(height), viewport: Double(room))
        if e.top != fade.top || e.bottom != fade.bottom { fade = (e.top, e.bottom) }
    }

    func body(content view: Content) -> some View {
        if #available(macOS 15, *) {
            view.onScrollGeometryChange(for: Edges.self) { g in
                let e = ScrollFadeMath.edges(offset: Double(g.contentOffset.y + g.contentInsets.top), content: Double(g.contentSize.height),
                                             viewport: Double(g.containerSize.height - g.contentInsets.top - g.contentInsets.bottom))
                return Edges(top: e.top, bottom: e.bottom)
            } action: { _, e in fade = (e.top, e.bottom) }
        } else {
            // macOS 14 has no such call: the frame of the content in the scroll view says the same.
            view
                .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { viewport = $0; set(-frame.minY, frame.height, $0) }
                .onPreferenceChange(content) { frame = $0; set(-$0.minY, $0.height, viewport) }
        }
    }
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
    @Environment(\.inDialog) private var inDialog
    @State private var fade = (top: false, bottom: false)
    /// In a dialog: how tall the content is. The list takes no more, so that no hole stands above the buttons.
    @State private var natural: CGFloat?
    var centered = false
    @ViewBuilder var content: Content

    var body: some View {
        if inDialog && staticRender && !fullHeight {
            ViewThatFits(in: .vertical) {
                VStack(spacing: 0) { content }.frame(maxWidth: .infinity)
                // The list is longer than its room: the picture has the fade that the window shows.
                if forced == nil { list.modifier(EdgeFade(top: false, bottom: true)) } else { list }
            }
        } else {
            list.frame(maxHeight: inDialog && !centered ? natural : nil)
        }
    }

    @ViewBuilder private var list: some View {
        if staticRender && fullHeight {
            // As in the window: a page that is shorter than its room begins at the top.
            VStack(spacing: 0) { content }
                .frame(maxWidth: .infinity, maxHeight: inDialog && !centered ? nil : .infinity, alignment: centered ? .center : .top)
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
                    probe?(g.size.width, r.width)
                    if inDialog, r.height > 0, natural != r.height { natural = r.height }
                }
                .modifier(ScrollEdges(fade: $fade, content: ScrollContentKey.self))
                .modifier(EdgeFade(top: fade.top, bottom: fade.bottom))
                .testMark("scroll-fade", "\(fade.top) \(fade.bottom)")
            }
        }
    }
}

extension Scroller {
    /// At most this high, and no higher than its content. The `frame(maxHeight:)` of SwiftUI takes the whole height it
    /// is offered and puts a short list in the middle of it, with a hole above and below; so a `Scroller` has its own.
    func frame(maxHeight: CGFloat?) -> some View { ScrollerRoom(most: maxHeight ?? .infinity) { self } }
    func frame(minHeight: CGFloat, maxHeight: CGFloat) -> some View {
        ScrollerRoom(least: minHeight, most: maxHeight) { self }
    }
}

/// Offers its one child at most `most` points of height and takes the height the child answers with, at least `least`.
/// The child stands at the top.
private struct ScrollerRoom: Layout {
    var least: CGFloat = 0
    var most: CGFloat
    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let child = subviews.first else { return .zero }
        let size = child.sizeThatFits(ProposedViewSize(width: proposal.width, height: proposal.height.map { min($0, most) }))
        return CGSize(width: size.width, height: max(size.height, least))
    }
    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        subviews.first?.place(at: bounds.origin, anchor: .topLeading,
                              proposal: ProposedViewSize(width: bounds.width, height: bounds.height))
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

/// A test hook: a part is drawn as if the pointer were over it, or as if it were held down, as a picture has
/// no pointer.
enum ForcedState { case hover, pressed }

private struct ForcedStateKey: EnvironmentKey { static let defaultValue: ForcedState? = nil }

extension EnvironmentValues {
    var forcedState: ForcedState? {
        get { self[ForcedStateKey.self] }
        set { self[ForcedStateKey.self] = newValue }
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
