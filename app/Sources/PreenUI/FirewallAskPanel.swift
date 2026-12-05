import SwiftUI
import PreenKit

/// The ask panel under Preen's item in the menu bar (design 22): the app's icon, "<destination> was blocked", what
/// blocked it, a choice of time, one quiet line, and "Deny" and "Allow". "Allow" hands the stop back; the owner check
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
                Text(card.title).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    .lineLimit(2).truncationMode(.middle)
                    .fixedSize(horizontal: false, vertical: true)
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
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .disabled(busy)
                    .recordFrame("fw-ask-deny")
                Button(FirewallAsk.panelAllow) { allow(stop) }
                    .buttonStyle(PillButtonStyle())
                    .disabled(busy)
                    .recordFrame("fw-ask-allow")
            }
        }
        .padding(Gap.m)
        .padding(.bottom, 3)
        .frame(width: Self.width, alignment: .leading)
        .overlay(alignment: .bottomLeading) {
            // The time left: a thin line that shortens while the person is there.
            GeometryReader { geo in
                Capsule().fill(Palette.purple.opacity(0.7))
                    .frame(width: max(0, geo.size.width * CGFloat(min(max(fraction, 0), 1))), height: 2)
                    .frame(maxHeight: .infinity, alignment: .bottom)
            }
            .frame(height: 2)
            .padding(.horizontal, 14)
            .padding(.bottom, 4)
        }
        .background(RoundedRectangle(cornerRadius: 14, style: .continuous).fill(Palette.surfaceDialog))
        .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).strokeBorder(Palette.edge, lineWidth: 1))
        .clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous))
        .contentShape(Rectangle())
        .onHover { hover($0) }
        .testMark("fw-ask-panel", [card.title, card.by, words].joined(separator: "|"))
    }
}
