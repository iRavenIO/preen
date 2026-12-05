import SwiftUI
import PreenKit

/// The Network screen: the header with its one quiet line, the map when it is installed, then one card per app.
/// It only reads.
struct NetworkView: View {
    let model: NetworkModel
    /// The firewall, when the engine offers it: each remote line then has Block.
    var firewall: FirewallModel? = nil
    /// The line whose Block sheet is open, with its choices.
    @State private var blocking: [FirewallChoice]?
    /// The quiet line after a rule was added from this page.
    @State private var blockedLine: String?

    var body: some View {
        ZStack {
            Scroller {
                VStack(alignment: .leading, spacing: Gap.l) {
                    header
                    content
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, Gap.xl).padding(.vertical, Gap.l)
            }
            .disabled(blocking != nil)
            if let firewall, let choices = blocking {
                FirewallBlockSheet(model: firewall, choices: choices) { done in
                    blocking = nil
                    if done { blockedLine = FirewallText.blocked }
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .onAppear { model.start() }
        .onDisappear { model.stop() }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Text(NetworkText.title).font(Typo.title).foregroundStyle(Palette.text)
            Text(NetworkText.subtitle).font(Typo.lead).foregroundStyle(Palette.secondary)
            if model.phase == .shown, let line = model.notesLine {
                Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .frame(maxWidth: Metrics.readable, alignment: .leading)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.top, Gap.xs)
                    .accessibilityIdentifier("network-notes")
            }
            if let blockedLine {
                Text(blockedLine).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.top, Gap.xs)
                    .testMark("fw-blocked", "quiet")
            }
        }
    }

    @ViewBuilder private var content: some View {
        switch model.phase {
        case .idle, .loading:
            HStack(spacing: Gap.m) {
                Spinner().scaleEffect(0.5).frame(width: 24, height: 24)
                Text(NetworkText.loading).font(Typo.caption).foregroundStyle(Palette.secondary)
            }
        case .failed(let message):
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(message).font(Typo.body).foregroundStyle(Palette.secondary)
                Button { Task { await model.retry() } } label: { Text(NetworkText.tryAgain) }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .recordFrame("network-try-again")
            }
        case .shown:
            // The map takes space only when it is drawn.
            if let map = model.map, map.available {
                NetworkMapView(map: map, points: model.points)
            }
            if model.groups.isEmpty {
                Text(NetworkText.empty).font(Typo.body).foregroundStyle(Palette.secondary)
            } else {
                VStack(alignment: .leading, spacing: Gap.m) {
                    ForEach(model.groups) { g in
                        NetworkGroupView(group: g, block: firewall == nil ? nil : { line in
                            blockedLine = nil
                            blocking = FirewallMath.choices(for: line, in: g)
                        })
                    }
                }
            }
        }
    }
}

/// The widths of the columns, the same in every card so they line up.
enum NetworkColumns {
    static let place: CGFloat = 150
    static let port: CGFloat = 90
    static let kind: CGFloat = 110
}

/// One app and its connections, as a card.
struct NetworkGroupView: View {
    let group: NetGroup
    /// Opens the Block sheet for a line; nil without the firewall.
    var block: ((NetLine) -> Void)? = nil

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.sm) {
            HStack(spacing: Gap.s) {
                // The engine sends no path of the app, so the icon is the app's letter.
                AppIcon(path: "", name: group.name, size: TileSide.row)
                Text(DisplayText.safe(group.name)).font(Typo.heading).foregroundStyle(Palette.text).lineLimit(1)
                Text(NetworkText.connections(group.rows.count)).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .monospacedDigit()
                Spacer(minLength: 0)
            }
            .accessibilityElement(children: .combine)
            VStack(alignment: .leading, spacing: Gap.xs) {
                ForEach(group.lines) { l in
                    NetworkLineView(line: l, block: block.map { b in { b(l) } })
                }
            }
        }
        .padding(Gap.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .tile()
    }
}

/// One line: host, address, country, port and kind, and how many connections it stands for.
struct NetworkLineView: View {
    let line: NetLine
    /// Opens the Block sheet; nil without the firewall.
    var block: (() -> Void)? = nil

    var body: some View {
        HStack(alignment: .center, spacing: Gap.m) {
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: Gap.s) {
                    Text(DisplayText.safe(NetworkText.host(line))).font(Typo.rowTitle)
                        .foregroundStyle(line.host?.isEmpty == false ? Palette.text : Palette.secondary)
                        .lineLimit(1).truncationMode(.middle)
                    if let times = NetworkText.times(line.count) {
                        Text(times).font(Typo.tag).monospacedDigit().foregroundStyle(Palette.secondary)
                            .padding(.horizontal, 6).padding(.vertical, 1)
                            .background(Capsule().fill(Palette.chip))
                            .fixedSize()
                    }
                }
                Text(NetworkText.addresses(line)).font(Typo.path).foregroundStyle(Palette.tertiary)
                    .lineLimit(1).truncationMode(.middle).textSelection(.enabled)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            Text(DisplayText.safe(NetworkText.place(line))).font(Typo.caption).foregroundStyle(Palette.secondary)
                .lineLimit(1).frame(width: NetworkColumns.place, alignment: .leading)
            Text(DisplayText.safe(NetworkText.port(line))).font(Typo.caption).foregroundStyle(Palette.secondary)
                .monospacedDigit().lineLimit(1).frame(width: NetworkColumns.port, alignment: .leading)
            Text(NetworkText.kind(line)).font(Typo.caption).foregroundStyle(Palette.secondary)
                .lineLimit(1).frame(width: NetworkColumns.kind, alignment: .leading)
            if let block, FirewallMath.canBlock(line) {
                Button(action: block) { Text(FirewallText.blockButton) }
                    .buttonStyle(ChipButtonStyle())
                    .fixedSize()
                    .accessibilityLabel("\(FirewallText.blockButton) \(NetworkText.host(line))")
                    .testMark("fw-block:\(line.id)", "shown")
                    .recordFrame("network-block:\(line.id)")
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .rowCard(interactive: false)
        .accessibilityElement(children: block == nil ? .combine : .contain)
    }
}
