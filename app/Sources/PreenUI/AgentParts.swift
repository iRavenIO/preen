import SwiftUI
import PreenKit

// The small parts the pages of the Agents section share: the round menu, the signs of a kind, a state and a risk.

/// A menu as a round quiet button of the height of every other button. A picture shows the same button.
struct AgentMenu<Items: View>: View {
    let title: String
    /// True beside buttons of the page or a dialog; a filter keeps the smaller words of the filters.
    var action = false
    @ViewBuilder let items: Items
    @Environment(\.isEnabled) private var enabled
    @Environment(\.onCard) private var onCard

    init(_ title: String, action: Bool = false, @ViewBuilder items: () -> Items) {
        self.title = title; self.action = action; self.items = items()
    }

    var body: some View {
        Menu { items } label: { face }
            .menuStyle(.button).buttonStyle(PressableStyle(ringed: true)).menuIndicator(.hidden)
            .fixedSize()
    }

    private var face: some View {
        HStack(spacing: Gap.tight) {
            Text(verbatim: title).foregroundStyle(enabled ? Palette.text : Palette.tertiary)
            Image(systemName: "chevron.down").font(Typo.icon(.s)).foregroundStyle(enabled ? Palette.secondary : Palette.tertiary)
                .accessibilityHidden(true)
        }
        .font(action ? Typo.button : Typo.buttonSmall).lineLimit(1)
        .padding(.horizontal, action ? PartSize.buttonPadding : PartSize.smallPadding)
        .frame(height: Metrics.control)
        .background(Capsule().fill(Palette.chip))
        .overlay(Capsule().strokeBorder(onCard ? Palette.hairline : Color.clear, lineWidth: 1))
        .contentShape(Capsule())
    }
}

/// Back and on in the details of an action or a program.
struct AgentStepArrow: View {
    let symbol, words, frame: String
    let key: KeyEquivalent
    let action: () -> Void

    var body: some View {
        Button(action: action) { Image(systemName: symbol) }
            .buttonStyle(ChipButtonStyle()).fixedSize()
            .keyboardShortcut(key, modifiers: [])
            .help(words).accessibilityLabel(words)
            .recordFrame(frame)
    }
}

/// The turning arc in a line of text.
struct AgentSmallSpinner: View {
    var body: some View { Spinner().scaleEffect(0.32).frame(width: 18, height: 18) }
}

/// What needs a look: always a sign and words, never a colour alone.
enum AgentRisk {
    case high, look

    var symbol: String { self == .high ? "exclamationmark.octagon" : "flag" }
    var colour: Color { self == .high ? Palette.bad : Palette.warn }
    /// The sign of a step that failed.
    static let failedSymbol = "xmark.circle"
}

/// A sign and its words in one colour, for the dense lists.
struct AgentSignWords: View {
    let symbol: String
    let words: String
    let colour: Color

    init(_ risk: AgentRisk, _ words: String) { symbol = risk.symbol; self.words = words; colour = risk.colour }
    init(symbol: String, words: String, colour: Color) { self.symbol = symbol; self.words = words; self.colour = colour }

    var body: some View {
        HStack(spacing: Gap.tight) {
            Image(systemName: symbol).font(Typo.icon(.s)).accessibilityHidden(true)
            Text(verbatim: words).font(Typo.captionStrong.monospacedDigit())
        }
        .foregroundStyle(colour).lineLimit(1).fixedSize()
    }
}

/// Whether a session works, is paused or ended: a sign and the word.
struct AgentStateWords: View {
    let word: String
    let working: Bool
    var paused = false

    var body: some View {
        HStack(spacing: Gap.tight) {
            Group {
                if working && !paused {
                    Circle().fill(Palette.good).frame(width: 7, height: 7)
                } else {
                    Image(systemName: paused ? "pause.fill" : "checkmark").font(Typo.icon(.xs)).foregroundStyle(Palette.secondary)
                }
            }
            .accessibilityHidden(true)
            Text(verbatim: word).foregroundStyle(working || paused ? Palette.text : Palette.secondary)
        }
        .font(Typo.caption).lineLimit(1).fixedSize()
    }
}

/// A page or a list of the agents with nothing to show, in the middle of its room: a symbol, a sentence and at most one
/// button. Without a symbol it still loads and shows the spinner.
struct AgentNote<Action: View>: View {
    let text: String
    let symbol: String?
    let mark: String
    let action: Action

    init(_ text: String, symbol: String?, mark: String, @ViewBuilder action: () -> Action = { EmptyView() }) {
        self.text = text; self.symbol = symbol; self.mark = mark; self.action = action()
    }

    var body: some View {
        VStack(spacing: Gap.sm) {
            if let symbol {
                Image(systemName: symbol).font(Typo.art(32, .regular)).foregroundStyle(Palette.tertiary).accessibilityHidden(true)
            } else {
                Spinner()
            }
            Text(verbatim: text).font(Typo.lead).foregroundStyle(symbol == nil ? Palette.secondary : Palette.text)
                .multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true)
                .testMark(mark, text)
            action
        }
        .frame(maxWidth: Metrics.readable)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// The symbols of `AgentNote`.
enum AgentNoteSymbol {
    static let failed = "exclamationmark.triangle"
    static let filter = "line.3.horizontal.decrease.circle"
    static let list = "list.bullet"
    static let off = "record.circle"
    static let gone = "questionmark.circle"
    static let files = "doc.text"
    static let programs = "terminal"
    static let tokens = "number"
}
