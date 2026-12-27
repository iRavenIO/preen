import SwiftUI
import PreenKit

/// The firewall's log: a sheet of 720 by 520 that scrolls up and down only. A filter at the top, the
/// blocked requests newest first, read a page at a time as the last row appears, and Done. "Show More"
/// shows only after a page could not be read or a read added no row while older pages remain.
struct FirewallLogSheet: View {
    let log: FirewallLogModel
    /// The Network screen's model, for the apps' icons. Nil without it.
    var network: NetworkModel? = nil
    let close: () -> Void
    @Environment(\.staticRender) private var staticRender

    static let size = CGSize(width: 720, height: 520)

    /// A sheet that is narrower shows the country under the address, so that the address keeps its room.
    static func isNarrow(page: CGFloat) -> Bool { page - 2 * Gap.xl < size.width }

    var body: some View {
        GeometryReader { g in
            sheet.environment(\.logIsNarrow, Self.isNarrow(page: g.size.width)).frame(width: g.size.width, height: g.size.height)
        }
        .task { if !staticRender, log.phase == .loading { await log.sheetAppeared() } }
        .testMark("fw-log-filter", log.filter)
    }

    private var sheet: some View {
        DialogOverlay(width: Self.size.width) {
            VStack(alignment: .leading, spacing: Gap.m) {
                HStack(alignment: .center, spacing: Gap.m) {
                    Text(FirewallText.logTitle).font(Typo.dialogTitle).foregroundStyle(Palette.text).fixedSize()
                        .accessibilityAddTraits(.isHeader)
                    if let g = log.group {
                        // Narrowed to one card: the quiet words of the group and a way back to the whole log.
                        let words = FirewallText.logFor(app: g.appName, destination: g.destination)
                        Text(words).font(Typo.caption).foregroundStyle(Palette.secondary)
                            .lineLimit(1).truncationMode(.tail)
                            .testMark("fw-log-group", words)
                        Spacer(minLength: Gap.m)
                        Button { Task { await log.showAll() } } label: { Text(FirewallText.showAll) }
                            .buttonStyle(ChipButtonStyle())
                            .fixedSize()
                            .recordFrame("firewall-log-show-all")
                    } else {
                        Spacer(minLength: Gap.m)
                        filter
                    }
                }
                PageLoad(moduleID: AppModel.firewallID, status: FirewallText.readingLog, answered: log.phase != .loading) {
                    VStack(alignment: .leading, spacing: Gap.xs) {
                        // The headings stay in place while the rows scroll.
                        if !log.rows.isEmpty { FirewallLogHeadings().padding(.horizontal, -Gap.s) }
                        if isEmpty {
                            let filtered = !log.filter.isEmpty || log.group != nil
                            EmptyState(symbol: "shield", title: FirewallText.logEmpty(filtered: filtered),
                                       detail: filtered ? "" : FirewallText.logEmptyDetail, mark: "fw-log-empty")
                        } else {
                            Scroller { rows }
                        }
                    }
                    // A short log stands at the top of the sheet, not in its middle.
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                HStack {
                    Spacer()
                    Button(FirewallText.done) { close() }
                        .buttonStyle(PillButtonStyle(prominent: false))
                        .keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .returnKeyDoes { close() }
                        .recordFrame("firewall-log-done")
                }
            }
            .frame(height: Self.size.height - 2 * Gap.l)
            .environment(\.onRaised, true)
        }
    }

    /// The log was read and holds nothing.
    private var isEmpty: Bool {
        if case .failed = log.phase { return false }
        return log.rows.isEmpty && log.next.isEmpty && log.line == nil && !log.loadingMore
    }

    /// The last row appeared: read the next page, unless there is none, one is being read or the last one failed.
    /// Never in a picture.
    private func loadMore() {
        guard !staticRender, !log.next.isEmpty, !log.loadingMore, !log.moreFailed, !log.moreIdle else { return }
        Task { await log.loadMore() }
    }

    private var filter: some View {
        let choices = log.filters
        let current = choices.first { $0.id == log.filter }?.title ?? FirewallText.filterAll
        let label = HStack(spacing: Gap.xs) {
            Text("\(FirewallText.filterLabel): \(current)").font(Typo.buttonSmall).foregroundStyle(Palette.text)
                .lineLimit(1)
            Image(systemName: "chevron.down").font(Typo.icon(.xs)).foregroundStyle(Palette.secondary)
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

    /// The list builds its rows as they scroll into view; a picture builds all at once.
    private var rows: some View {
        VStack(alignment: .leading, spacing: Gap.xs) { rowsContent }
            .frame(maxWidth: .infinity, alignment: .leading)
            .testMark("fw-log-rows", log.rows.map { "\($0.seq)" }.joined(separator: "|"))
    }

    @ViewBuilder private var rowsContent: some View {
        Group {
            if case .failed(let words) = log.phase {
                Text(words).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("fw-log-failed", words)
            }
            ListCard(log.rows, bare: true, lazy: true) { r in
                FirewallLogRow(log: log, network: network, request: r)
                    .onAppear { if r.seq == log.rows.last?.seq { loadMore() } }
            }
            .padding(.horizontal, -Gap.s)
            if log.loadingMore {
                ListLoadingRow(status: FirewallText.loadingMore)
            }
            if let line = log.line {
                Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if (log.moreFailed || log.moreIdle) && !log.next.isEmpty && !log.loadingMore {
                Button(FirewallText.showMore) { Task { await log.loadMore() } }
                .buttonStyle(ChipButtonStyle())
                .frame(maxWidth: .infinity)
                .recordFrame("firewall-log-more")
                .testMark("fw-log-more", "shown")
            }
        }
    }
}

private struct LogIsNarrowKey: EnvironmentKey { static let defaultValue = false }

extension EnvironmentValues {
    /// Set by the log's sheet for its headings and rows.
    fileprivate(set) var logIsNarrow: Bool {
        get { self[LogIsNarrowKey.self] }
        set { self[LogIsNarrowKey.self] = newValue }
    }
}

/// The widths of the log's columns, the same in the headings and in every row so they line up.
enum FirewallLogColumns {
    static let time: CGFloat = 136
    static let country: CGFloat = 96
    static let app: CGFloat = 120
    static let by: CGFloat = 130
}

/// One quiet row of column headings above the log's rows.
struct FirewallLogHeadings: View {
    @Environment(\.logIsNarrow) private var narrow

    var body: some View {
        let t = FirewallText.logColumns
        HStack(alignment: .center, spacing: Gap.sm) {
            heading(t[0]).frame(width: FirewallLogColumns.time, alignment: .leading)
            heading(narrow ? "\(t[1]), \(t[2].lowercased())" : t[1]).frame(maxWidth: .infinity, alignment: .leading)
            if !narrow { heading(t[2]).frame(width: FirewallLogColumns.country, alignment: .leading) }
            heading(t[3]).frame(width: FirewallLogColumns.app, alignment: .leading)
            heading(t[4]).frame(width: FirewallLogColumns.by, alignment: .leading)
        }
        .padding(.horizontal, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .combine)
        .recordFrame("fw-log-headings")
        .testMark("fw-log-columns", t.joined(separator: "|"))
    }

    private func heading(_ s: String) -> some View {
        Text(s).font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1)
    }
}

/// One request of the log: when, the domain else the address, the country, the app with its icon, and what blocked it.
struct FirewallLogRow: View {
    let log: FirewallLogModel
    let network: NetworkModel?
    let request: NetRequest
    @Environment(\.renderNow) private var renderNow
    @Environment(\.logIsNarrow) private var narrow

    var body: some View {
        let time = NetworkText.dateTime(request.at, now: renderNow ?? Date())
        let what = Punycode.shown(NetworkPlaces.blockedWhat(request))
        let country = NetworkText.country(request)
        let app = DisplayText.safe(request.name ?? "")
        let by = log.blockedBy(request).map(FirewallLists.blockedByColumn) ?? ""
        HStack(alignment: .center, spacing: Gap.sm) {
            Text(time).font(Typo.caption).foregroundStyle(Palette.secondary).monospacedDigit()
                .lineLimit(1).frame(width: FirewallLogColumns.time, alignment: .leading)
            VStack(alignment: .leading, spacing: Gap.xxs) {
                Text(what).font(Typo.rowTitle).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                if narrow, !country.isEmpty {
                    Text(country).font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1)
                }
            }
            .help(what)
            .frame(maxWidth: .infinity, alignment: .leading)
            if !narrow { Text(country).font(Typo.caption).foregroundStyle(Palette.secondary)
                .lineLimit(1).truncationMode(.tail).frame(width: FirewallLogColumns.country, alignment: .leading) }
            HStack(spacing: Gap.xs) {
                AppIcon(path: network?.appPath(key: request.app) ?? "", name: app, size: TileSide.row)
                Text(app).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .lineLimit(1).truncationMode(.tail)
            }
            .frame(width: FirewallLogColumns.app, alignment: .leading)
            Text(by).font(Typo.caption).foregroundStyle(Palette.secondary)
                .lineLimit(1).truncationMode(.middle).frame(width: FirewallLogColumns.by, alignment: .leading)
        }
        .padding(.horizontal, Gap.s).padding(.vertical, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .rowCard(interactive: false)
        .accessibilityElement(children: .combine)
        .testMark("fw-log-row:\(request.seq)", [time, what, country, app, by].joined(separator: "|"))
    }
}
