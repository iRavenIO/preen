import SwiftUI
import PreenKit

/// The "Allow…" sheet of a card of "Blocked": the destination, what blocked it, a slider of six stops,
/// until when, and "Allow" and "Close". "Allow" asks the owner check, then adds a timed allow rule; the end is
/// computed after the check. Not approved or refused: the sheet stays with one quiet line.
struct FirewallAllowSheet: View {
    let model: FirewallModel
    let group: FwBlockedGroup
    let close: () -> Void
    @State private var stop: Int
    @State private var refusal: String?
    @Environment(\.renderNow) private var renderNow

    init(model: FirewallModel, group: FwBlockedGroup, stop: Int = FirewallTimedAllow.startStop,
         close: @escaping () -> Void) {
        self.model = model; self.group = group; self.close = close
        _stop = State(initialValue: stop)
    }

    var body: some View {
        // Drawn again each minute, so that the line of the end time stays true while the sheet is open.
        TimelineView(.everyMinute) { context in
            content(now: renderNow ?? context.date)
        }
    }

    @ViewBuilder
    private func content(now: Date) -> some View {
        let title = FirewallTimedAllow.title(group.destination)
        let by = FirewallTimedAllow.blockedBy(model.blockerLine(group))
        let words = FirewallTimedAllow.stop(stop).words
        let until = FirewallTimedAllow.untilLine(now: now, stop: stop)
        DialogOverlay(width: 520) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(title).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                    .fixedSize(horizontal: false, vertical: true)
                Text(by).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                HStack(alignment: .center, spacing: Gap.m) {
                    StopSlider(index: $stop, count: FirewallTimedAllow.stops.count,
                               label: FirewallTimedAllow.durationLabel, value: words)
                        .frame(maxWidth: .infinity)
                    Text(words).font(Typo.body).foregroundStyle(Palette.text).monospacedDigit()
                        .lineLimit(1).fixedSize()
                        .frame(minWidth: 90, alignment: .trailing)
                }
                Text(until).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                if FirewallTimedAllow.isHostName(group.destination.trimmingCharacters(in: .whitespaces)) {
                    Text(FirewallText.allowByAddress).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .testMark("fw-allow-by-address", "quiet")
                }
                if let refusal {
                    Text(refusal).font(Typo.body).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .testMark("fw-allow-refusal", refusal)
                }
                DialogButtons {
                    EmptyView()
                } main: {
                    // "Allow" lets a blocked connection through: "Close" is the main answer and the one of Return.
                    HStack(spacing: Gap.s) {
                        Button { Task { await submit() } } label: { Text(FirewallTimedAllow.allow) }
                            .buttonStyle(WarningButtonStyle())
                            .disabled(model.busy)
                            .recordFrame("fw-allow-confirm")
                        Button(FirewallTimedAllow.close) { close() }
                            .buttonStyle(PillButtonStyle()).keyboardShortcut(.cancelAction)
                            .background {
                                Button("") { close() }.keyboardShortcut(.defaultAction)
                                    .opacity(0).allowsHitTesting(false).accessibilityHidden(true)
                            }
                            .dialogFirstFocus()
                            .disabled(model.busy)
                            .recordFrame("fw-allow-close")
                    }
                }
            }
            .testMark("fw-allow-sheet", [title, by, words, until].joined(separator: "|"))
        }
    }

    private func submit() async {
        switch await model.allow(group, stop: stop) {
        case .done: close()
        case .busy: break
        case .notApproved(let words), .badRequest(let words), .failed(let words): refusal = words
        }
    }
}

/// A slider of a few stops, drawn as the window's other controls are: a track, one dot per stop and a knob. A click
/// or a drag picks the nearest stop; VoiceOver adjusts it one stop at a time.
struct StopSlider: View {
    @Binding var index: Int
    let count: Int
    let label: String
    let value: String

    var body: some View {
        GeometryReader { geo in
            let knob: CGFloat = 18
            let width = max(geo.size.width - knob, 1)
            let step = count > 1 ? width / CGFloat(count - 1) : 0
            let x = knob / 2 + step * CGFloat(index)
            ZStack(alignment: .leading) {
                Capsule().fill(Palette.chip).frame(height: 4)
                    .padding(.horizontal, knob / 2)
                Capsule().fill(Palette.mark).frame(width: max(x - knob / 2, 0), height: 4)
                    .offset(x: knob / 2)
                ForEach(0..<count, id: \.self) { i in
                    Circle().fill(i <= index ? Palette.mark : Palette.secondary.opacity(0.5))
                        .frame(width: 6, height: 6)
                        .position(x: knob / 2 + step * CGFloat(i), y: geo.size.height / 2)
                }
                Circle().fill(Palette.base).frame(width: knob, height: knob)
                    .overlay(Circle().strokeBorder(Palette.mark, lineWidth: 2))
                    .position(x: x, y: geo.size.height / 2)
            }
            .contentShape(Rectangle())
            .gesture(DragGesture(minimumDistance: 0).onChanged { g in
                guard step > 0 else { return }
                let i = Int(((g.location.x - knob / 2) / step).rounded())
                let picked = min(max(i, 0), count - 1)
                if picked != index { index = picked }
            })
        }
        .frame(height: 24)
        .accessibilityElement()
        .accessibilityLabel(label)
        .accessibilityValue(value)
        .accessibilityAdjustableAction { d in
            switch d {
            case .increment: index = min(index + 1, count - 1)
            case .decrement: index = max(index - 1, 0)
            @unknown default: break
            }
        }
        .recordFrame("fw-allow-slider")
        .testMark("fw-allow-stop", "\(index)")
    }
}
