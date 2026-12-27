import SwiftUI
import PreenKit

/// The list of the history: one card, a row for each app, in the engine's order, the move animated. With the
/// firewall's state at first only the apps with an Internet switch or blocked requests; a quiet line counts the rest.
struct NetworkLiveList: View {
    let model: NetworkModel
    var firewall: FirewallModel? = nil
    /// The window's model, for "Uninstall…" and "Remove…"; nil leaves them out.
    var app: AppModel? = nil
    var query = ""
    var sort = NetworkSort.recent
    /// Opens the Block sheet for one request of one app; nil without the firewall.
    var block: ((NetLine, NetGroup) -> Void)? = nil
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.renderNow) private var renderNow

    var body: some View {
        let live = model.live
        let now = renderNow ?? Date()
        // A search looks through every app, also those the list leaves out at first.
        let searching = !query.trimmingCharacters(in: .whitespaces).isEmpty
        let listed = NetworkListing.apps(searching ? model.apps : model.listed(firewall: firewall),
                                         query: query, sort: sort)
        let hidden = searching ? 0 : model.hiddenCount(firewall: firewall)
        VStack(alignment: .leading, spacing: Gap.s) {
            if model.apps.isEmpty {
                EmptyState(symbol: "network", title: NetworkText.nothingRecorded,
                           // With the record off nothing will come: the note at the top says so.
                           detail: model.recordState == "on" ? NetworkText.emptyDetail : "", mark: "network-empty")
                    .frame(minHeight: NetworkView.emptyHeight)
            }
            if searching && listed.isEmpty && !model.apps.isEmpty {
                Text(NetworkText.noMatch(query)).font(Typo.body).foregroundStyle(Palette.secondary)
                    .testMark("network-no-match", "shown")
            }
            ListCard(listed, id: \.key) { a in
                NetworkAppCard(model: model, app: a, sizes: live?.sizes ?? false, now: now, firewall: firewall,
                               open: model.opened.contains(a.key),
                               toggle: { model.toggleOpen(a.key) },
                               block: block, window: app)
            }
            if hidden > 0 {
                Text(NetworkText.hiddenApps(hidden)).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .padding(.horizontal, Gap.m)
                    .testMark("network-hidden", NetworkText.hiddenApps(hidden))
            }
        }
        .animation(reduceMotion ? nil : Motion.emphasis, value: listed.map(\.key))
        .testMark("network-order", listed.map(\.key).joined(separator: "|"))
    }
}

/// A word about blocked requests, with the sign of the map before it: never told by the colour alone.
struct BlockedWord: View {
    let text: String
    var body: some View {
        HStack(spacing: Gap.xs) {
            Image(systemName: "nosign").font(Typo.icon(.xs)).accessibilityHidden(true)
            Text(text).font(Typo.caption).lineLimit(1)
        }
        .foregroundStyle(Palette.blocked)
        .fixedSize()
        .accessibilityElement(children: .combine)
    }
}

/// One app of the history: closed, its icon, name, last request and total; opened, its last five requests.
struct NetworkAppCard: View {
    let model: NetworkModel
    let app: NetLiveApp
    let sizes: Bool
    let now: Date
    var firewall: FirewallModel?
    let open: Bool
    let toggle: () -> Void
    var block: ((NetLine, NetGroup) -> Void)?
    /// The window's model, for "Uninstall…" and "Remove…"; nil leaves them out.
    var window: AppModel? = nil

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.sm) {
            HStack(alignment: .center, spacing: Gap.m) {
                Button(action: toggle) { header.contentShape(Rectangle()) }
                    .buttonStyle(PressableStyle())
                    .accessibilityValue(open ? "Open" : "Closed")
                    .recordFrame("network-app:\(app.key)")
                if let firewall, NetworkModel.internetShown(app, firewall: firewall) {
                    internetSwitch(firewall)
                }
            }
            .padding(.horizontal, Gap.m).padding(.vertical, Gap.xs)
            .frame(minHeight: Metrics.rowTwo)
            // The whole row opens it, not only the words.
            .rowTap(toggle)
            .padding(.horizontal, -Gap.m)
            if let firewall, NetworkModel.internetShown(app, firewall: firewall),
               let line = model.internetLine(app, firewall: firewall) {
                HStack(spacing: Gap.s) {
                    Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .testMark("network-internet-line:\(app.key)", line)
                    if line == FirewallText.needsFilter && firewall.filter != nil {
                        Button { firewall.showFilter() } label: { Text(FilterText.show) }
                            .buttonStyle(ChipButtonStyle()).fixedSize()
                            .recordFrame("network-show-filter:\(app.key)")
                    }
                }
                .frame(maxWidth: .infinity, alignment: .trailing)
                .padding(.top, -Gap.sm).padding(.bottom, open ? 0 : Gap.sm)
            }
            if open {
                VStack(alignment: .leading, spacing: Gap.xs) {
                    ForEach(app.recent.prefix(5)) { r in requestRow(r) }
                }
                .testMark("network-open:\(app.key)", "\(min(5, app.recent.count))")
                HStack(spacing: Gap.s) {
                    if app.key != NetworkModel.otherKey {
                        Button { Task { await model.openHistory(app) } } label: { Text(NetworkText.openHistory) }
                            .buttonStyle(ChipButtonStyle())
                            .fixedSize()
                            .recordFrame("network-history:\(app.key)")
                    }
                    if let window { cardAction(window) }
                }
            }
        }
        .padding(.horizontal, Gap.m)
        .padding(.bottom, open ? Gap.m : 0)
        .frame(maxWidth: .infinity, alignment: .leading)
        .task(id: open) {
            // An open card that is not an app may need the Startup list for "Remove…": read it once, quietly.
            if open, let window, NetworkModel.mayNeedStartup(app) { await window.readStartupForNetwork() }
        }
    }

    /// At most one of "Uninstall…" (an app the Applications screen can remove) and "Remove…" (one startup item the
    /// Startup screen can remove), or "Show in Finder" for a person's own launch agent. Each only leads to that screen and its own confirmation.
    @ViewBuilder private func cardAction(_ window: AppModel) -> some View {
        if NetworkModel.canUninstall(app) {
            Button { window.showInApplications(app) } label: { Text(NetworkText.uninstallApp) }
                .buttonStyle(ChipButtonStyle())
                .fixedSize()
                .disabled(!window.canSwitchScreen)
                .accessibilityLabel("\(NetworkText.uninstallApp) \(DisplayText.safe(app.name))")
                .recordFrame("network-uninstall:\(app.key)")
                .testMark("network-uninstall:\(app.key)", window.canSwitchScreen ? "enabled" : "disabled")
        } else if window.startupRow(for: app) != nil {
            let enabled = window.canSwitchScreen && window.startup?.canAsk == true
            Button { window.removeFromStartup(app) } label: { Text(NetworkText.removeStartup) }
                .buttonStyle(ChipButtonStyle())
                .fixedSize()
                .disabled(!enabled)
                .accessibilityLabel("\(NetworkText.removeStartup) \(DisplayText.safe(app.name))")
                .recordFrame("network-remove:\(app.key)")
                .testMark("network-remove:\(app.key)", enabled ? "enabled" : "disabled")
        } else if let file = window.ownAgentFile(for: app) {
            Button { FinderReveal.show(path: file) } label: { Text(NetworkText.showInFinder) }
                .buttonStyle(ChipButtonStyle())
                .fixedSize()
                .accessibilityLabel("\(NetworkText.showInFinder) \(DisplayText.safe(app.name))")
                .recordFrame("network-finder:\(app.key)")
                .testMark("network-finder:\(app.key)", "enabled")
        }
    }

    private var header: some View {
        HStack(alignment: .center, spacing: Gap.s) {
            AppIcon(path: app.path ?? "", name: app.name, size: TileSide.group)
            VStack(alignment: .leading, spacing: 2) {
                Text(DisplayText.safe(app.name)).font(Typo.rowTitle).foregroundStyle(Palette.text).lineLimit(1)
                HStack(spacing: Gap.s) {
                    if let last = app.recent.first {
                        let text = NetworkText.lastRequest(last, now: now)
                        Text(text).font(Typo.caption).foregroundStyle(Palette.secondary)
                            .lineLimit(1).truncationMode(.middle)
                            .testMark("network-last:\(app.key)", text)
                    }
                    if app.blocked > 0 {
                        let text = NetworkText.blockedCount(app.blocked)
                        BlockedWord(text: text)
                            .testMark("network-blocked:\(app.key)", text)
                    }
                }
            }
            Spacer(minLength: 0)
            if sizes {
                let total = NetworkText.size(app.bytes)
                Text(total).font(Typo.caption).foregroundStyle(Palette.secondary).monospacedDigit()
                    .fixedSize()
                    .testMark("network-total:\(app.key)", total)
            }
        }
    }

    private func internetSwitch(_ firewall: FirewallModel) -> some View {
        let on = NetworkModel.internetOn(app, firewall: firewall)
        let enabled = !firewall.busy
        return Button {
            Task { await model.setInternet(!on, for: app, firewall: firewall) }
        } label: {
            HStack(spacing: Gap.s) {
                Text(NetworkText.internet).font(Typo.buttonSmall).foregroundStyle(Palette.text)
                ToggleCapsule(on: on)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(PressableStyle())
        .disabled(!enabled)
        .opacity(enabled ? 1 : 0.45)
        .fixedSize()
        .accessibilityLabel("\(NetworkText.internet) \(DisplayText.safe(app.name))")
        .accessibilityValue(on ? "On" : "Off")
        .testMark("network-internet:\(app.key)", on ? "on" : "off")
        .recordFrame("network-internet:\(app.key)")
    }

    private func requestRow(_ r: NetRequest) -> some View {
        let line = NetLine(host: r.host?.isEmpty == false ? r.host : nil, ips: [r.ip], country: r.country,
                           countryName: r.countryName, port: r.port, proto: r.proto, direction: r.direction, count: 1)
        let group = NetGroup(key: app.key, name: app.name, bundleID: app.bundle, rows: [])
        return HStack(alignment: .center, spacing: Gap.m) {
            HStack(spacing: Gap.s) {
                Text(NetworkText.hostOrAddress(r)).font(Typo.rowTitle)
                    .foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                if r.blocked {
                    BlockedWord(text: NetworkText.blocked)
                        .testMark("network-row-blocked:\(app.key):\(r.seq)", NetworkText.blocked)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if sizes {
                Text(NetworkText.size(r.bytes)).font(Typo.caption).foregroundStyle(Palette.secondary).monospacedDigit()
                    .lineLimit(1).frame(width: NetworkColumns.port, alignment: .trailing)
                    .testMark("network-size:\(app.key):\(r.seq)", NetworkText.size(r.bytes))
            }
            Text(NetworkText.when(r.at, now: now)).font(Typo.caption).foregroundStyle(Palette.secondary).monospacedDigit()
                .lineLimit(1).fixedSize().frame(minWidth: NetworkColumns.port, alignment: .trailing)
            // A request that was blocked offers no "Block…".
            if let block, !r.blocked, FirewallMath.canBlock(line) {
                Button { block(line, group) } label: { Text(FirewallText.blockButton) }
                    .buttonStyle(ChipButtonStyle())
                    .fixedSize()
                    .accessibilityLabel("\(FirewallText.blockButton) \(NetworkText.hostOrAddress(r))")
                    .testMark("fw-block:\(app.key):\(r.seq)", "shown")
            }
        }
        .padding(.vertical, Gap.xs)
        .frame(maxWidth: .infinity, minHeight: Metrics.row, alignment: .leading)
        .accessibilityElement(children: block == nil ? .combine : .contain)
    }
}

/// The sheet of one app's recorded requests: newest first, loaded 200 at a time as the last row appears.
/// After a page that could not be read, only "Show More" asks again.
struct NetworkHistorySheet: View {
    let model: NetworkModel
    let sheet: NetworkModel.HistorySheet
    @Environment(\.renderNow) private var renderNow
    @Environment(\.staticRender) private var staticRender
    static let widths: [CGFloat] = [160, 0, 130, 50, 110, 80, 80]
    /// The time column of the narrow sheet, where the day stands over the clock.
    static let narrowTime: CGFloat = 120
    static func timeLines(_ d: Date, now: Date, narrow: Bool) -> [String] {
        narrow ? [DateText.day(d, now: now), DateText.time(d)] : [NetworkText.dateTime(d, now: now)]
    }
    static let widest: CGFloat = 860

    /// The room of the page less 32 at each side.
    static func width(in room: CGFloat) -> CGFloat { min(widest, room - 2 * Gap.xl) }
    /// The columns shown: a sheet that is narrower leaves out the address and the port, which are in the help of the row.
    static func columns(_ width: CGFloat) -> [Int] { width < widest ? [0, 1, 4, 5, 6] : Array(widths.indices) }

    var body: some View {
        GeometryReader { g in
            let width = Self.width(in: g.size.width)
            sheet(width: width, columns: Self.columns(width)).frame(width: g.size.width, height: g.size.height)
        }
    }

    private func sheet(width: CGFloat, columns: [Int]) -> some View {
        DialogOverlay(width: width) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(NetworkText.historyTitle(sheet.app.name)).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .lineLimit(2).fixedSize(horizontal: false, vertical: true)
                HStack(spacing: Gap.s) {
                    ForEach(columns, id: \.self) { i in
                        cell(Text(NetworkText.historyColumns[i]).font(Typo.caption).foregroundStyle(Palette.secondary), i,
                                 narrow: !columns.contains(2))
                    }
                }
                .testMark("network-history-columns", columns.map { NetworkText.historyColumns[$0] }.joined(separator: "|"))
                if !sheet.loaded && sheet.failed == nil {
                    ListLoading(status: NetworkText.readingRequests)
                        .frame(minHeight: 120, maxHeight: 420)
                } else {
                    historyRows(columns)
                }
                HStack {
                    Spacer()
                    Button(NetworkText.done) { model.closeHistory() }
                        .buttonStyle(PillButtonStyle(prominent: false))
                        .keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .returnKeyDoes { model.closeHistory() }
                        .recordFrame("network-history-done")
                }
            }
        }
        .testMark("network-history-rows", "\(sheet.rows.count)")
    }

    private func historyRows(_ columns: [Int]) -> some View {
        Scroller {
            LazyVStack(alignment: .leading, spacing: Gap.xs) {
                ForEach(sheet.rows) { r in
                    VStack(spacing: Gap.xs) {
                        if r.seq != sheet.rows.first?.seq { Rectangle().fill(Palette.hairline).frame(height: 1) }
                        row(r, columns)
                    }
                    .onAppear {
                        if !staticRender, r.seq == sheet.rows.last?.seq { Task { await model.loadMoreHistory() } }
                    }
                }
                if sheet.loading && sheet.loaded {
                    ListLoadingRow(status: FirewallText.loadingMore)
                }
                if sheet.loaded && sheet.rows.isEmpty && sheet.failed == nil && sheet.next.isEmpty {
                    Text(NetworkText.nothingRecorded).font(Typo.body).foregroundStyle(Palette.secondary)
                        .accessibilityIdentifier("network-history-empty")
                }
                if let failed = sheet.failed {
                    Text(failed).font(Typo.caption).foregroundStyle(Palette.secondary)
                    if !sheet.next.isEmpty {
                        Button(FirewallText.showMore) { Task { await model.retryMoreHistory() } }
                        .buttonStyle(ChipButtonStyle())
                        .frame(maxWidth: .infinity)
                        .recordFrame("network-history-more")
                        .testMark("network-history-more", "shown")
                    }
                }
                if sheet.stalled && !sheet.loading {
                    Button(FirewallText.showMore) { Task { await model.showMoreHistory() } }
                    .buttonStyle(ChipButtonStyle())
                    .frame(maxWidth: .infinity)
                    .recordFrame("network-history-more")
                    .testMark("network-history-more", "shown")
                }
                if let d = sheet.droppedBefore, sheet.loaded, sheet.next.isEmpty {
                    Text(NetworkText.droppedBefore(d)).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .testMark("network-history-dropped", NetworkText.droppedBefore(d))
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .frame(minHeight: 120, maxHeight: 420)
    }

    @ViewBuilder private func cell(_ content: some View, _ i: Int, narrow: Bool) -> some View {
        let w = i == 0 && narrow ? Self.narrowTime : Self.widths[i]
        if w == 0 {
            content.lineLimit(1).truncationMode(.middle).frame(maxWidth: .infinity, alignment: .leading)
        } else {
            content.lineLimit(1).truncationMode(.middle)
                .frame(width: w, alignment: i >= 5 || i == 3 ? .trailing : .leading)
        }
    }

    private func row(_ r: NetRequest, _ columns: [Int]) -> some View {
        let sizes = model.live?.sizes ?? false
        let host = DisplayText.safe(r.host ?? ""), nameless = host.isEmpty
        // A request without a host name shows its address there, in the quiet colour.
        let values = [NetworkText.dateTime(r.at, now: renderNow ?? Date()), nameless ? DisplayText.safe(r.ip) : host, DisplayText.safe(r.ip), "\(r.port)",
                      NetworkText.country(r), sizes ? NetworkText.size(r.bytesIn) : "",
                      sizes ? NetworkText.size(r.bytesOut) : ""]
        return HStack(spacing: Gap.s) {
            ForEach(columns, id: \.self) { i in
                let name = Text(values[i]).font(i == 1 ? Typo.body : Typo.caption)
                    .foregroundStyle(i == 1 && !nameless ? Palette.text : Palette.secondary).monospacedDigit()
                // A narrow sheet has no columns for the address and the port: they stand under the host.
                let narrow = !columns.contains(2)
                if i == 0 && narrow {
                    cell(VStack(alignment: .leading, spacing: 2) {
                        ForEach(Self.timeLines(r.at, now: renderNow ?? Date(), narrow: true), id: \.self) {
                            Text($0).font(Typo.caption).foregroundStyle(Palette.secondary).monospacedDigit()
                        }
                    }, i, narrow: true)
                } else if i == 1 && narrow {
                    cell(VStack(alignment: .leading, spacing: 2) {
                        name
                        Text(nameless ? "port \(values[3])" : "\(values[2]), port \(values[3])")
                            .font(Typo.caption).foregroundStyle(Palette.secondary).monospacedDigit()
                    }, i, narrow: true)
                } else {
                    cell(name, i, narrow: narrow)
                }
            }
        }
        .contentShape(Rectangle())
        .testMark("network-history-host:\(r.seq)", values[1])
        .help(NetworkHistorySheet.whole(host: host, address: values[2], port: values[3]))
        .accessibilityElement(children: .combine)
    }

    static func whole(host: String, address: String, port: String) -> String {
        [host, "\(address), port \(port)"].filter { !$0.isEmpty }.joined(separator: "\n")
    }
}

/// The confirmation of Clear History, in the calm look.
struct NetworkClearSheet: View {
    let model: NetworkModel

    var body: some View {
        DialogOverlay(width: 460) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(NetworkText.clearQuestion(since: model.live?.since, size: model.live?.total ?? 0))
                    .font(Typo.body).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("network-clear-question")
                    .accessibilityAddTraits(.isHeader)
                DialogButtons {
                    Button(NetworkText.cancel) { model.cancelClear() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("network-clear-cancel")
                } main: {
                    Button { Task { await model.confirmClear() } } label: { Text(NetworkText.clear) }
                        .buttonStyle(DestructiveButtonStyle())
                        .disabled(model.clearing)
                        .recordFrame("network-clear-confirm")
                }
            }
        }
    }
}
