import SwiftUI
import PreenKit

/// The ask panel under Preen's item in the menu bar: the app's icon, "<destination> was blocked", what
/// blocked it, a choice of time, one quiet line, and "Keep Blocked" and "Allow". "Allow" hands the stop back; the owner check
/// and the rule are the controller's and the model's. The window's calm look: no warning colour, no triangle.
public struct FirewallAskPanelView: View {
    public static let width: CGFloat = 340

    let card: FwAskCard
    /// The part of the panel's time left, from 1 to 0.
    let fraction: Double
    /// What the last "Allow" answered when it did not add the rule.
    let refusal: String?
    /// True while an "Allow" runs.
    let busy: Bool
    let allow: (Int) -> Void
    let deny: () -> Void
    let hover: (Bool) -> Void
    @State private var stop: Int

    public init(card: FwAskCard, fraction: Double, refusal: String? = nil, busy: Bool = false,
                stop: Int = FirewallTimedAllow.startStop, allow: @escaping (Int) -> Void,
                deny: @escaping () -> Void, hover: @escaping (Bool) -> Void = { _ in }) {
        self.card = card; self.fraction = fraction; self.refusal = refusal; self.busy = busy
        self.allow = allow; self.deny = deny; self.hover = hover
        _stop = State(initialValue: stop)
    }

    public var body: some View {
        let words = FirewallTimedAllow.stop(stop).words
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(alignment: .center, spacing: Gap.cozy) {
                AppIcon(path: card.group.appPath, name: card.group.appName, size: 32)
                VStack(alignment: .leading, spacing: 3) {
                    Text(card.title).font(Typo.rowTitle).foregroundStyle(Palette.text)
                        .lineLimit(2).truncationMode(.middle)
                        .fixedSize(horizontal: false, vertical: true)
                    Text(card.asker).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .lineLimit(2).truncationMode(.middle)
                        .fixedSize(horizontal: false, vertical: true)
                        .testMark("fw-ask-app", card.asker)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            Text(card.by).font(Typo.caption).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
            HStack(spacing: Gap.s) {
                Text(FirewallAsk.panelAllowFor).font(Typo.body).foregroundStyle(Palette.text)
                Spacer(minLength: 0)
                Picker(FirewallAsk.panelAllowFor, selection: $stop) {
                    ForEach(FirewallTimedAllow.stops.indices, id: \.self) { i in
                        Text(FirewallTimedAllow.stops[i].words).tag(i)
                    }
                }
                .pickerStyle(.menu).labelsHidden().fixedSize()
                .disabled(busy)
                .recordFrame("fw-ask-stop")
            }
            Text(FirewallAsk.panelNoAnswer).font(Typo.caption).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
            Text(FirewallAsk.panelReload).font(Typo.caption).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
            if let refusal {
                Text(refusal).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("fw-ask-refusal", refusal)
            }
            HStack(spacing: Gap.s) {
                Spacer()
                Button(FirewallAsk.panelDeny) { deny() }
                    .buttonStyle(PillButtonStyle())
                    .disabled(busy)
                    .recordFrame("fw-ask-deny")
                Button(FirewallAsk.panelAllow) { allow(stop) }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .disabled(busy)
                    .recordFrame("fw-ask-allow")
            }
        }
        .askPanelChrome(fraction: fraction, hover: hover)
        .testMark("fw-ask-panel", [card.title, card.by, words].joined(separator: "|"))
    }
}

extension View {
    /// The frame the panels under the menu bar share: the card, the thin line of the time left and the pointer's report.
    func askPanelChrome(fraction: Double, width: CGFloat = FirewallAskPanelView.width,
                        hover: @escaping (Bool) -> Void) -> some View {
        self
        .padding(Gap.m)
        .padding(.bottom, 3)
        .frame(width: width, alignment: .leading)
        .overlay(alignment: .bottomLeading) {
            // The time left: a thin line that shortens while the person is there.
            GeometryReader { geo in
                Capsule().fill(Palette.mark)
                    .frame(width: max(0, geo.size.width * CGFloat(min(max(fraction, 0), 1))), height: 2)
                    .frame(maxHeight: .infinity, alignment: .bottom)
            }
            .frame(height: 2)
            .padding(.horizontal, 14)
            .padding(.bottom, 4)
        }
        .background(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous).fill(Palette.surfaceDialog))
        .overlay(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous).strokeBorder(Palette.hairline, lineWidth: 1))
        .clipShape(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous))
        .contentShape(Rectangle())
        .onHover { hover($0) }
    }
}

/// The panel of one question of strict mode, in the look of the site panel. It decides nothing: the model says what
/// shows, and takes "Block", "Allow" and "Always". No button answers Return or Escape.
public struct StrictAskPanelView: View {
    let ask: FwAsk
    let fraction: Double
    let secondsLeft: Int
    let always: Bool
    /// Why the last answer did not go through.
    let line: String?
    let busy: Bool
    /// "Always" can be offered: the model knows whether a rule can be made now.
    let canAlways: Bool
    /// The questions that wait behind this one.
    let more: Int
    let setAlways: (Bool) -> Void
    let answer: (Bool) -> Void

    public init(ask: FwAsk, fraction: Double, secondsLeft: Int, always: Bool = false, line: String? = nil,
                busy: Bool = false, canAlways: Bool? = nil, more: Int = 0, setAlways: @escaping (Bool) -> Void, answer: @escaping (Bool) -> Void) {
        self.ask = ask; self.fraction = fraction; self.secondsLeft = secondsLeft; self.always = always
        self.line = line; self.busy = busy; self.canAlways = canAlways ?? ask.canAlways; self.more = more
        self.setAlways = setAlways; self.answer = answer
    }

    public var body: some View {
        let title = StrictText.title(ask)
        let to = StrictText.to(ask)
        VStack(alignment: .leading, spacing: Gap.s) {
            VStack(alignment: .leading, spacing: 3) {
                Text(title).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    .lineLimit(2).truncationMode(.middle)
                    .fixedSize(horizontal: false, vertical: true)
                Text(to).font(Typo.body).foregroundStyle(Palette.text)
                    .lineLimit(2).truncationMode(.middle)
                    .fixedSize(horizontal: false, vertical: true)
                if let port = StrictText.port(ask) { quiet(port) }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if ask.team?.isEmpty != false { quiet(StrictText.unknownMaker).testMark("strict-unknown", "shown") }
            quiet(StrictText.answerLine(ask, always: always))
                .lineLimit(2).truncationMode(.middle)
                .testMark("strict-answer-line", StrictText.answerLine(ask, always: always))
            quiet(StrictText.noAnswer).testMark("strict-no-answer", StrictText.noAnswer)
            if canAlways {
                Toggle(StrictText.always, isOn: Binding(get: { always }, set: { setAlways($0) }))
                    .toggleStyle(TickToggleStyle())
                    .font(Typo.body).foregroundStyle(Palette.text)
                    .disabled(busy)
                    .accessibilityValue(Text(verbatim: always ? "ticked" : "not ticked"))
                    .testMark("strict-always", always ? "on" : "off")
                    .recordFrame("strict-always")
            }
            if let line { quiet(line).testMark("strict-line", line) }
            if let waiting = StrictText.more(more) { quiet(waiting).testMark("strict-more", waiting) }
            HStack(spacing: Gap.s) {
                quiet(StrictText.secondsLeft(secondsLeft))
                Spacer()
                Button(StrictText.block) { answer(false) }
                    .buttonStyle(PillButtonStyle())
                    .disabled(busy)
                    .recordFrame("strict-block")
                Button(StrictText.allow) { answer(true) }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .disabled(busy)
                    .recordFrame("strict-allow")
            }
        }
        .askPanelChrome(fraction: fraction, hover: { _ in })
        .testMark("strict-panel", [title, to, StrictText.port(ask) ?? ""].joined(separator: "|"))
    }

    private func quiet(_ text: String) -> some View {
        Text(text).font(Typo.caption).foregroundStyle(Palette.secondary)
            .fixedSize(horizontal: false, vertical: true)
    }
}
