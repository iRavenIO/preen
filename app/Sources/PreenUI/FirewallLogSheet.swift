import SwiftUI
import PreenKit

/// The firewall's log (design 17.5): a sheet of 720 by 520 that scrolls up and down only. A filter at the top, the
/// blocked requests newest first, "Show more" while there is a next page, and Done.
struct FirewallLogSheet: View {
    let log: FirewallLogModel
    /// The Network screen's model, for the apps' icons. Nil without it.
    var network: NetworkModel? = nil
    let close: () -> Void
    @Environment(\.staticRender) private var staticRender

    static let size = CGSize(width: 720, height: 520)

    var body: some View {
        DialogOverlay(width: Self.size.width) {
            VStack(alignment: .leading, spacing: Gap.m) {
                HStack(alignment: .center, spacing: Gap.m) {
                    Text(FirewallText.logTitle).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    Spacer(minLength: Gap.m)
                    filter
                }
                PageLoad(moduleID: AppModel.firewallID, status: FirewallText.readingLog, answered: log.phase != .loading) {
                    Scroller { rows }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                HStack {
                    Spacer()
                    Button(FirewallText.done) { close() }
                        .buttonStyle(PillButtonStyle())
                        .keyboardShortcut(.defaultAction)
                        .dialogFirstFocus()
                        .recordFrame("firewall-log-done")
                }
            }
            .frame(height: Self.size.height - 2 * Gap.l)
        }
        .task { if !staticRender, log.phase == .loading { await log.sheetAppeared() } }
        .testMark("fw-log-filter", log.filter)
    }

    private var filter: some View {
        let choices = log.filters
        let current = choices.first { $0.id == log.filter }?.title ?? FirewallText.filterAll
        let label = HStack(spacing: Gap.xs) {
            Text("\(FirewallText.filterLabel): \(current)").font(Typo.buttonSmall).foregroundStyle(Palette.text)
                .lineLimit(1)
            Image(systemName: "chevron.down").font(.system(size: 9, weight: .semibold)).foregroundStyle(Palette.secondary)
        }
        .padding(.horizontal, Gap.sm).padding(.vertical, Gap.xs)
        .background(Capsule().fill(Palette.chip))
        return Group {
            if staticRender {
                label
            } else {
                Menu {
                    ForEach(choices) { f in
                        Button(f.title) { Task { await log.setFilter(f.id) } }
                    }
                } label: { label }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
            }
        }
        .fixedSize()
        .accessibilityLabel(FirewallText.filterLabel)
        .accessibilityValue(current)
        .recordFrame("firewall-log-filter")
        .testMark("fw-log-filters", choices.map(\.title).joined(separator: "|"))
    }

    /// A lazy stack in the window; a plain one in a picture, where a lazy stack draws nothing.
    @ViewBuilder private var rows: some View {
        if staticRender {
            VStack(alignment: .leading, spacing: Gap.xs) { rowsContent }
                .frame(maxWidth: .infinity, alignment: .leading)
                .testMark("fw-log-rows", log.rows.map { "\($0.seq)" }.joined(separator: "|"))
        } else {
            LazyVStack(alignment: .leading, spacing: Gap.xs) { rowsContent }
                .frame(maxWidth: .infinity, alignment: .leading)
                .testMark("fw-log-rows", log.rows.map { "\($0.seq)" }.joined(separator: "|"))
        }
    }

    @ViewBuilder private var rowsContent: some View {
        Group {
            if case .failed(let words) = log.phase {
                Text(words).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("fw-log-failed", words)
            } else if log.rows.isEmpty {
                let empty = FirewallText.logEmpty(filtered: !log.filter.isEmpty)
                Text(empty).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("fw-log-empty", empty)
            }
            ForEach(log.rows) { r in FirewallLogRow(log: log, network: network, request: r) }
            if !log.next.isEmpty {
                Button { Task { await log.loadMore() } } label: {
                    Text(FirewallText.showMore).font(Typo.body).foregroundStyle(Palette.secondary)
                        .frame(maxWidth: .infinity).padding(.vertical, Gap.s).contentShape(Rectangle())
                }
                .buttonStyle(PressableStyle())
                .disabled(log.loadingMore)
                .recordFrame("firewall-log-more")
                .testMark("fw-log-more", "shown")
            }
            if let line = log.line {
                Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }
}

/// One request of the log: when, the domain else the address, the country, the app with its icon, and what blocked it.
struct FirewallLogRow: View {
    let log: FirewallLogModel
    let network: NetworkModel?
    let request: NetRequest

    var body: some View {
        let time = NetworkText.dateTime(request.at)
        let what = NetworkPlaces.blockedWhat(request)
        let country = NetworkText.country(request)
        let app = DisplayText.safe(request.name ?? "")
        let by = log.blockedBy(request) ?? ""
        HStack(alignment: .center, spacing: Gap.m) {
            Text(time).font(Typo.caption).foregroundStyle(Palette.secondary).monospacedDigit()
                .lineLimit(1).frame(width: 118, alignment: .leading)
            Text(what).font(Typo.rowTitle).foregroundStyle(Palette.text)
                .lineLimit(1).truncationMode(.middle)
                .frame(maxWidth: .infinity, alignment: .leading)
            Text(country).font(Typo.caption).foregroundStyle(Palette.secondary)
                .lineLimit(1).truncationMode(.tail).frame(width: 96, alignment: .leading)
            HStack(spacing: Gap.xs) {
                AppIcon(path: network?.appPath(key: request.app) ?? "", name: app, size: TileSide.row)
                Text(app).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .lineLimit(1).truncationMode(.tail)
            }
            .frame(width: 120, alignment: .leading)
            Text(by).font(Typo.caption).foregroundStyle(Palette.secondary)
                .lineLimit(1).truncationMode(.middle).frame(width: 130, alignment: .leading)
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .rowCard(interactive: false)
        .accessibilityElement(children: .combine)
        .testMark("fw-log-row:\(request.seq)", [time, what, country, app, by].joined(separator: "|"))
    }
}
