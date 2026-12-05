import SwiftUI
import PreenKit

/// The list of the history (design 12.5): one card per app, in the engine's order, the move animated. With the
/// firewall's state at first only the apps with an Internet switch or blocked requests; a quiet line counts the rest.
struct NetworkLiveList: View {
    let model: NetworkModel
    var firewall: FirewallModel? = nil
    /// The window's model, for "Uninstall…" and "Remove…"; nil leaves them out.
    var app: AppModel? = nil
    /// Opens the Block sheet for one request of one app; nil without the firewall.
    var block: ((NetLine, NetGroup) -> Void)? = nil
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.renderNow) private var renderNow

    var body: some View {
        let live = model.live
        let now = renderNow ?? Date()
        let listed = model.listed(firewall: firewall)
        let hidden = model.hiddenCount(firewall: firewall)
        VStack(alignment: .leading, spacing: Gap.s) {
            if let since = live?.since, live?.sizes == true, !model.apps.isEmpty {
                HStack {
                    Spacer(minLength: 0)
                    Text(NetworkText.since(since)).font(Typo.caption).foregroundStyle(Palette.tertiary)
                        .accessibilityIdentifier("network-since")
                }
                .padding(.horizontal, Gap.m)
            }
            if model.apps.isEmpty {
                Text(NetworkText.nothingRecorded).font(Typo.body).foregroundStyle(Palette.secondary)
            }
            ForEach(listed) { a in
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
        .animation(reduceMotion ? nil : .easeInOut(duration: 0.35), value: listed.map(\.key))
        .testMark("network-order", listed.map(\.key).joined(separator: "|"))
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
                    .accessibilityAddTraits(open ? .isSelected : [])
                    .recordFrame("network-app:\(app.key)")
                if let firewall, NetworkModel.internetShown(app, firewall: firewall) {
                    internetSwitch(firewall)
                }
            }
            if let firewall, NetworkModel.internetShown(app, firewall: firewall),
               let line = model.internetLine(app, firewall: firewall) {
                Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .trailing)
                    .testMark("network-internet-line:\(app.key)", line)
            }
            if open {
                VStack(alignment: .leading, spacing: Gap.xs) {
                    ForEach(app.recent.prefix(5)) { r in requestRow(r) }
                }
                .testMark("network-open:\(app.key)", "\(min(5, app.recent.count))")
                HStack(spacing: Gap.s) {
                    Button { Task { await model.openHistory(app) } } label: { Text(NetworkText.openHistory) }
                        .buttonStyle(ChipButtonStyle())
                        .fixedSize()
                        .recordFrame("network-history:\(app.key)")
                    if let window { cardAction(window) }
                }
            }
        }
        .padding(Gap.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .tile()
        .task(id: open) {
            // An open card that is not an app may need the Startup list for "Remove…": read it once, quietly.
            if open, let window, NetworkModel.mayNeedStartup(app) { await window.readStartupForNetwork() }
        }
    }

    /// At most one of "Uninstall…" (an app the Applications screen can remove) and "Remove…" (one startup item the
    /// Startup screen can remove). Each only leads to that screen and its own confirmation.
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
        }
    }

    private var header: some View {
        HStack(alignment: .center, spacing: Gap.s) {
            AppIcon(path: app.path ?? "", name: app.name, size: TileSide.row)
            VStack(alignment: .leading, spacing: 2) {
                Text(DisplayText.safe(app.name)).font(Typo.heading).foregroundStyle(Palette.text).lineLimit(1)
                HStack(spacing: Gap.s) {
                    if let last = app.recent.first {
                        let text = NetworkText.lastRequest(last, now: now)
                        Text(text).font(Typo.caption).foregroundStyle(Palette.secondary)
                            .lineLimit(1).truncationMode(.middle)
                            .testMark("network-last:\(app.key)", text)
                    }
                    if app.blocked > 0 {
                        let text = NetworkText.blockedCount(app.blocked)
                        Text(text).font(Typo.caption).foregroundStyle(Palette.blocked)
                            .lineLimit(1).fixedSize()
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
                    Text(NetworkText.blocked).font(Typo.caption).foregroundStyle(Palette.blocked)
                        .lineLimit(1).fixedSize()
                        .testMark("network-row-blocked:\(app.key):\(r.seq)", NetworkText.blocked)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if sizes {
                Text(NetworkText.size(r.bytes)).font(Typo.caption).foregroundStyle(Palette.secondary).monospacedDigit()
                    .lineLimit(1).frame(width: NetworkColumns.port, alignment: .trailing)
                    .testMark("network-size:\(app.key):\(r.seq)", NetworkText.size(r.bytes))
            }
            Text(NetworkText.time(r.at)).font(Typo.caption).foregroundStyle(Palette.secondary).monospacedDigit()
                .lineLimit(1).frame(width: NetworkColumns.port, alignment: .trailing)
            if let block, FirewallMath.canBlock(line) {
                Button { block(line, group) } label: { Text(FirewallText.blockButton) }
                    .buttonStyle(ChipButtonStyle())
                    .fixedSize()
                    .accessibilityLabel("\(FirewallText.blockButton) \(NetworkText.hostOrAddress(r))")
                    .testMark("fw-block:\(app.key):\(r.seq)", "shown")
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .rowCard(interactive: false)
        .accessibilityElement(children: block == nil ? .combine : .contain)
    }
}

/// The sheet of one app's recorded requests: newest first, loaded 200 at a time as the last row appears (design 23).
/// After a page that could not be read, only "Show more" asks again.
struct NetworkHistorySheet: View {
    let model: NetworkModel
    let sheet: NetworkModel.HistorySheet
    @Environment(\.staticRender) private var staticRender
    static let widths: [CGFloat] = [120, 0, 130, 50, 110, 80, 80]

    var body: some View {
        DialogOverlay(width: 860) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(NetworkText.historyTitle(sheet.app.name)).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .lineLimit(2).fixedSize(horizontal: false, vertical: true)
                HStack(spacing: Gap.s) {
                    ForEach(Array(NetworkText.historyColumns.enumerated()), id: \.offset) { i, title in
                        cell(Text(title).font(Typo.caption).foregroundStyle(Palette.tertiary), i)
                    }
                }
                .testMark("network-history-columns", NetworkText.historyColumns.joined(separator: "|"))
                if !sheet.loaded && sheet.failed == nil {
                    ListLoading(status: NetworkText.readingRequests)
                        .frame(minHeight: 120, maxHeight: 420)
                } else {
                    historyRows
                }
                HStack {
                    Spacer()
                    Button(NetworkText.done) { model.closeHistory() }
                        .buttonStyle(PillButtonStyle())
                        .keyboardShortcut(.defaultAction)
                        .dialogFirstFocus()
                        .recordFrame("network-history-done")
                }
            }
        }
        .testMark("network-history-rows", "\(sheet.rows.count)")
    }

    private var historyRows: some View {
        Scroller {
            LazyVStack(alignment: .leading, spacing: Gap.xs) {
                ForEach(sheet.rows) { r in
                    row(r).onAppear {
                        if !staticRender, r.seq == sheet.rows.last?.seq { Task { await model.loadMoreHistory() } }
                    }
                }
                if sheet.loading && sheet.loaded {
                    ListLoadingRow(status: FirewallText.loadingMore)
                }
                if sheet.loaded && sheet.rows.isEmpty && sheet.failed == nil {
                    Text(NetworkText.nothingRecorded).font(Typo.body).foregroundStyle(Palette.secondary)
                        .accessibilityIdentifier("network-history-empty")
                }
                if let failed = sheet.failed {
                    Text(failed).font(Typo.caption).foregroundStyle(Palette.secondary)
                    if !sheet.rows.isEmpty && !sheet.next.isEmpty {
                        Button { Task { await model.retryMoreHistory() } } label: {
                            Text(FirewallText.showMore).font(Typo.body).foregroundStyle(Palette.secondary)
                                .frame(maxWidth: .infinity).padding(.vertical, Gap.s).contentShape(Rectangle())
                        }
                        .buttonStyle(PressableStyle())
                        .recordFrame("network-history-more")
                        .testMark("network-history-more", "shown")
                    }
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

    @ViewBuilder private func cell(_ content: some View, _ i: Int) -> some View {
        let w = Self.widths[i]
        if w == 0 {
            content.lineLimit(1).truncationMode(.middle).frame(maxWidth: .infinity, alignment: .leading)
        } else {
            content.lineLimit(1).truncationMode(.middle)
                .frame(width: w, alignment: i >= 5 || i == 3 ? .trailing : .leading)
        }
    }

    private func row(_ r: NetRequest) -> some View {
        let sizes = model.live?.sizes ?? false
        let values = [NetworkText.dateTime(r.at), DisplayText.safe(r.host ?? ""), DisplayText.safe(r.ip), "\(r.port)",
                      NetworkText.country(r), sizes ? NetworkText.size(r.bytesIn) : "",
                      sizes ? NetworkText.size(r.bytesOut) : ""]
        return HStack(spacing: Gap.s) {
            ForEach(Array(values.enumerated()), id: \.offset) { i, v in
                cell(Text(v).font(i == 1 ? Typo.body : Typo.caption)
                        .foregroundStyle(i == 1 ? Palette.text : Palette.secondary).monospacedDigit(), i)
            }
        }
        .accessibilityElement(children: .combine)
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
                HStack(spacing: Gap.s) {
                    Spacer()
                    Button(NetworkText.cancel) { model.cancelClear() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("network-clear-cancel")
                    Button { Task { await model.confirmClear() } } label: { Text(NetworkText.clear) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(model.clearing)
                        .recordFrame("network-clear-confirm")
                }
            }
        }
    }
}
