import SwiftUI
import PreenKit

/// The Firewall screen: the switch and its quiet status line, the map of the blocked places, then
/// "Lists" by category with the person's rules under Custom, then "Blocked" as one card with a row per app and destination.
/// The only warning look on the page is for rules the helper could not apply: then the Mac is not protected as set.
struct FirewallView: View {
    @Environment(ServerModel.self) private var server: ServerModel?
    private var signedIn: Bool { server?.account?.user != nil }
    let model: FirewallModel
    /// The Network screen's model: its `net_live` answers give the blocked requests. Nil without `network`.
    var network: NetworkModel? = nil
    /// The helper of Settings: without the helper, the page turns it on from here. Nil sends the person to Settings.
    var helper: HelperModel? = nil
    /// In developer mode the words of the helper stand under a failure.
    var developer = false
    @State private var adding = false
    /// The Add List sheet is open; `listPath` is the file the person chose.
    @State private var addingList = false
    @State private var listPath: String?
    @State private var removing: FwList?
    @State private var log: FirewallLogModel?
    /// The list whose names sheet is shown, and the Ask confirmation shown.
    @State private var naming: FwList?
    @State private var asking: FirewallAskRequest?
    @Environment(\.staticRender) private var staticRender

    private var sheetOpen: Bool {
        adding || addingList || removing != nil || log != nil || model.allowing != nil || naming != nil || asking != nil
    }

    /// The history is there: the map and the list of blocked requests are shown.
    private var history: NetworkModel? { network?.history == true ? network : nil }

    var body: some View {
        ZStack {
            PageLoad(moduleID: AppModel.firewallID, status: FirewallText.reading, answered: model.firstAnswerCame) {
                ScrollViewReader { proxy in Scroller {
                    VStack(alignment: .leading, spacing: Gap.l) {
                        header
                        filterPart
                        mapPart
                        content
                        blocked
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, Metrics.pageEdge).pageTop().padding(.bottom, Gap.l)
                }
                .onAppear { showFilter(proxy) }
                .onChange(of: model.filterAsked) { showFilter(proxy) }
                }
            }
            .disabled(sheetOpen)
            sheets
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .safeAreaInset(edge: .bottom, spacing: 0) { NewerRulesLine() }
        // A still picture is not "coming into view": it reads nothing, as the Startup screen does.
        .task { if !staticRender { await model.screenAppeared() } }
        .onAppear { history?.start(for: NetworkModel.firewallScreen) }
        .onDisappear { history?.stop(for: NetworkModel.firewallScreen) }
    }

    private static let filterAnchor = "firewall-filter"

    @ViewBuilder private var filterPart: some View {
        if let filter = model.filter {
            FilterRowView(filter: filter, hasAppRules: model.current?.rules.contains { $0.app != nil && !$0.off } ?? false, firewall: model)
                .id(Self.filterAnchor)
        }
    }

    /// "Show" was pressed, here or on another screen.
    private func showFilter(_ proxy: ScrollViewProxy) {
        if model.takeFilterAsked() { proxy.scrollTo(Self.filterAnchor, anchor: .top) }
    }

    @ViewBuilder private var mapPart: some View {
        if let history, !history.countriesKnown {
            MissingDataLine(words: NetworkText.countriesUnknown(signedIn: signedIn))
                .testMark("fw-no-countries", "shown")
        } else if model.shapesMissing || history?.map?.available == false {
            MissingDataLine(words: NetworkText.mapMissing(signedIn: signedIn))
                .testMark("fw-no-map", "shown")
        } else if model.listsWait {
            MissingDataLine(words: FirewallText.listsWait(signedIn: signedIn))
                .testMark("fw-lists-wait", "shown")
        }
        if let history, !history.mapLacksData, !model.shapesMissing, let map = history.map, map.available {
            NetworkMapView(map: map, places: history.places, onlyBlocked: true, geoBlocked: model.geoBlocked,
                           shapes: model.shapes, moreLine: model.geoBlockedMoreLine)
        }
    }

    @ViewBuilder private var blocked: some View {
        if let history {
            let canLog = model.hasLists && model.current != nil
            FirewallBlockedPart(network: history, firewall: model, openLog: canLog ? { openLog($0) } : nil)
        }
    }

    @ViewBuilder private var sheets: some View {
        if adding {
            FirewallAddSheet(model: model) { adding = false }
        }
        if addingList {
            FirewallListSheet(model: model, path: listPath) { addingList = false; listPath = nil }
        }
        if let removing {
            FirewallRemoveListSheet(model: model, list: removing) { self.removing = nil }
        }
        if let log {
            FirewallLogSheet(log: log, network: network) { self.log = nil }
        }
        if let g = model.allowing {
            FirewallAllowSheet(model: model, group: g) { model.closeAllow() }
                .id(g.id)
        }
        if let naming {
            FirewallNamesSheet(model: model, list: naming) { self.naming = nil }
                .id(naming.id)
        }
        if let asking {
            FirewallAskSheet(model: model, request: asking) { self.asking = nil }
        }
    }

    /// Opens the whole log, or the log narrowed to one card.
    private func openLog(_ group: FwBlockedGroup?) {
        log = group.map { model.makeLog(group: $0) } ?? model.makeLog()
    }

    /// The file panel first, then the sheet with the file's name as the list's name.
    private func addList() {
        guard let p = FirewallListFilePanel.choose() else { return }
        listPath = p
        addingList = true
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            PageHead(title: FirewallText.title,
                     lead: model.current.flatMap(FirewallText.status) ?? "") {
                if let s = model.current {
                    FirewallSwitch(on: s.enabled && !FirewallText.isPFOff(s), enabled: !model.busy) { on in Task { await model.setOn(on) } }
                }
            }
            if let line = model.line {
                Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .frame(maxWidth: Metrics.readable, alignment: .leading)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.top, Gap.xs)
                    .accessibilityIdentifier("firewall-line")
            }
        }
    }

    @ViewBuilder private var content: some View {
        switch model.state {
        case .loading:
            HStack(spacing: Gap.m) {
                Spinner().scaleEffect(0.5).frame(width: 24, height: 24)
                Text(FirewallText.loading).font(Typo.caption).foregroundStyle(Palette.secondary)
            }
        case .noHelper:
            FirewallNoHelper(model: model, helper: helper)
        case .failed(let message):
            VStack(alignment: .leading, spacing: Gap.m) {
                if model.rulesUnreadable {
                    // The Mac is without its protection: the warning look, as for rules that could not be applied.
                    Banner(kind: .warning, text: FirewallText.rulesUnreadable)
                        .frame(maxWidth: Metrics.readable, alignment: .leading)
                        .testMark("fw-unreadable", "warning")
                } else {
                    Text(message).font(Typo.body).foregroundStyle(Palette.secondary)
                }
                Button { Task { await model.screenAppeared() } } label: { Text(FirewallText.tryAgain) }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .recordFrame("firewall-try-again")
            }
        case .ready(let s):
            FirewallStateView(model: model, state: s, developer: developer, add: { adding = true }, addList: addList,
                              askRemove: { removing = $0 }, showNames: { naming = $0 }, askWarning: { asking = $0 })
        }
    }
}

/// The part "Blocked" of the Firewall screen: one card per app and destination, newest first, kept current from
/// `net_live`, and "Open Log…" at the title. More than ten cards: a quiet line says the log has the rest.
struct FirewallBlockedPart: View {
    let network: NetworkModel
    let firewall: FirewallModel
    /// Opens the log, whole (nil) or narrowed to one card; nil without `firewall-lists`.
    var openLog: ((FwBlockedGroup?) -> Void)? = nil
    @Environment(\.renderNow) private var renderNow

    var body: some View {
        let all = firewall.blockedGroups(from: network)
        let shown = Array(all.prefix(FirewallBlockedGroups.limit))
        let now = renderNow ?? Date()
        VStack(alignment: .leading, spacing: Gap.m) {
            HStack {
                SectionTitle(title: FirewallText.blockedSection,
                             count: network.blocked.isEmpty ? nil : network.blocked.count)
                Spacer(minLength: Gap.m)
                if let openLog {
                    Button { openLog(nil) } label: { Text(FirewallText.openLog) }
                        .buttonStyle(ChipButtonStyle())
                        .recordFrame("firewall-open-log")
                }
            }
            if shown.isEmpty {
                Text(FirewallText.nothingBlockedNow).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("fw-blocked-empty", "shown")
            } else {
                ListCard(shown) { g in
                    FirewallBlockedCard(firewall: firewall, group: g, now: now, openLog: openLog)
                }
                if all.count > shown.count {
                    Text(FirewallText.logHasRest).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .testMark("fw-blocked-rest", FirewallText.logHasRest)
                }
            }
        }
        .testMark("fw-blocked-list", shown.map { "\($0.newestSeq)" }.joined(separator: "|"))
    }
}

/// One row of "Blocked": the requests of one app to one destination. Closed, the app, the destination with its
/// countries and when, the count in red and what blocked it; open, the five newest requests and "Open Log…".
struct FirewallBlockedCard: View {
    let firewall: FirewallModel
    let group: FwBlockedGroup
    let now: Date
    var openLog: ((FwBlockedGroup?) -> Void)?
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    /// The key of the card in the test marks: the app's key and the destination.
    static func key(_ g: FwBlockedGroup) -> String { "\(g.appKey)|\(g.destination)" }

    var body: some View {
        let open = firewall.openBlocked.contains(group.id)
        let key = Self.key(group)
        let summary = FirewallBlockedGroups.summary(group, now: now)
        let by = firewall.blockerLine(group)
        let count = FirewallText.blockedCount(group.count)
        VStack(alignment: .leading, spacing: Gap.sm) {
            Button {
                withMotion(.snappy, reduce: reduceMotion) { firewall.toggleBlocked(group.id) }
            } label: {
                HStack(alignment: .center, spacing: Gap.s) {
                    Image(systemName: "chevron.right").font(Typo.icon(.xs)).foregroundStyle(Palette.secondary)
                        .rotationEffect(.degrees(open ? 90 : 0))
                        .frame(width: 12)
                    AppIcon(path: group.appPath, name: group.appName, size: TileSide.row)
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
                            Text(group.appName).font(Typo.heading).foregroundStyle(Palette.text).lineLimit(1)
                            Spacer(minLength: Gap.s)
                            BlockedWord(text: count).monospacedDigit()
                        }
                        Text(summary).font(Typo.caption).foregroundStyle(Palette.secondary)
                            .lineLimit(1).truncationMode(.tail)
                        Text(by).font(Typo.caption).foregroundStyle(Palette.secondary)
                            .lineLimit(2).fixedSize(horizontal: false, vertical: true)
                    }
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .accessibilityElement(children: .combine)
            .accessibilityValue(open ? FirewallText.opened : FirewallText.closed)
            .recordFrame("fw-blocked-card:\(key)")
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding([.horizontal, .top], Gap.m)
            .padding(.bottom, open ? 0 : Gap.m)
            .rowTap { withMotion(.snappy, reduce: reduceMotion) { firewall.toggleBlocked(group.id) } }
            .padding([.horizontal, .top], -Gap.m)
            .padding(.bottom, open ? 0 : -Gap.m)
            if open {
                let canAllow = firewall.current != nil && firewall.canAllow(group)
                VStack(alignment: .leading, spacing: Gap.xs) {
                    ListCard(group.recent, bare: true) { r in FirewallBlockedRequestRow(request: r) }.padding(.horizontal, -Gap.s)
                    if openLog != nil || canAllow {
                        HStack(spacing: Gap.s) {
                            if let openLog {
                                Button { openLog(group) } label: { Text(FirewallText.openLog) }
                                    .buttonStyle(ChipButtonStyle())
                                    .fixedSize()
                                    .recordFrame("fw-blocked-log:\(key)")
                            }
                            if canAllow {
                                Button { firewall.openAllow(group) } label: { Text(FirewallTimedAllow.button) }
                                    .buttonStyle(ChipButtonStyle())
                                    .fixedSize()
                                    .disabled(firewall.busy)
                                    .accessibilityLabel("\(FirewallTimedAllow.allow) \(group.destination)")
                                    .recordFrame("fw-blocked-allow:\(key)")
                            }
                        }
                        .padding(.top, Gap.xs)
                    }
                }
                .transition(.opacity.combined(with: .offset(y: -Motion.slide)))
                .testMark("fw-blocked-open:\(key)", group.recent.map { "\($0.seq)" }.joined(separator: "|"))
            }
        }
        .padding(Gap.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .testMark("fw-blocked-card:\(key)", [group.appName, summary, count, by, open ? "open" : "closed"]
            .joined(separator: "|"))
    }
}

/// One request of an open card: when, the full address, port and protocol, direction and country. A blocked request
/// moved no data, so it shows no size.
struct FirewallBlockedRequestRow: View {
    let request: NetRequest
    @Environment(\.renderNow) private var renderNow

    var body: some View {
        let time = NetworkText.when(request.at, now: renderNow ?? Date())
        let what = Punycode.shown(NetworkPlaces.blockedWhat(request))
        let port = FirewallText.portProto(request.port, request.proto)
        let direction = FirewallText.requestDirection(request.direction)
        let country = NetworkText.country(request)
        HStack(alignment: .firstTextBaseline, spacing: Gap.m) {
            Text(time).font(Typo.caption).foregroundStyle(Palette.secondary).monospacedDigit()
                .lineLimit(1).fixedSize()
            Text(what).font(Typo.rowTitle).foregroundStyle(Palette.text)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
            Text(port).font(Typo.caption).foregroundStyle(Palette.secondary).monospacedDigit()
                .lineLimit(1).fixedSize()
            Text(direction).font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1).fixedSize()
            Text(country).font(Typo.caption).foregroundStyle(Palette.secondary)
                .lineLimit(1).truncationMode(.tail).frame(maxWidth: 140, alignment: .trailing)
        }
        .padding(.horizontal, Gap.s).padding(.vertical, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .rowCard(interactive: false)
        .accessibilityElement(children: .combine)
        .testMark("fw-blocked-req:\(request.seq)", [time, what, port, direction, country].joined(separator: "|"))
    }
}

/// The page once the state is read.
struct FirewallStateView: View {
    let model: FirewallModel
    let state: FwState
    var developer = false
    let add: () -> Void
    var addList: () -> Void = {}
    var askRemove: (FwList) -> Void = { _ in }
    var showNames: (FwList) -> Void = { _ in }
    var askWarning: (FirewallAskRequest) -> Void = { _ in }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.l) {
            if let e = state.error?.trimmingCharacters(in: .whitespaces), !e.isEmpty {
                // The one warning look: the firewall failed and the Mac is not protected as set.
                VStack(alignment: .leading, spacing: Gap.sm) {
                    Banner(kind: .warning, text: FirewallText.errorLine(state))
                        .testMark("fw-error", "warning")
                        .testMark("fw-error-words", FirewallText.errorLine(state))
                    if developer && !FirewallText.isPFOff(state) {
                        Text(DisplayText.safe(e)).font(Typo.caption).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                            .testMark("fw-error-detail", DisplayText.safe(e))
                    }
                    // The switch as it stands, sent once more: the helper then loads the rules again, or clears them.
                    Button { Task { await model.setOn(state.enabled) } } label: {
                        Text(FirewallText.isPFOff(state) ? FirewallText.turnOn : FirewallText.tryAgain)
                    }
                        .buttonStyle(PillButtonStyle(prominent: false))
                        .disabled(model.busy)
                        .recordFrame("firewall-load-again")
                }
                .frame(maxWidth: Metrics.readable, alignment: .leading)
            }
            if state.truncated || state.cut || state.guarded || state.repairedFrom != nil || state.until != nil {
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    if state.truncated { Text(FirewallText.truncated) }
                    if state.cut { Text(FirewallText.cut) }
                    if state.cut {
                        ForEach(Array(FirewallText.cutLines(state.cutSources, lists: state.lists).enumerated()), id: \.offset) { _, line in
                            Text(line)
                        }
                    }
                    if let from = state.repairedFrom { Text(FirewallText.repaired(from, unsaved: state.repairUnsaved == true)) }
                    if let until = state.until { Text(FirewallText.until(until, on: state.enabled)) }
                    if state.guarded { Text(FirewallText.guarded(state.guardedNames)) }
                }
                .font(Typo.caption).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
                .testMark("fw-limits", "quiet")
            }
            FirewallListsView(model: model, state: state, addList: addList, addRule: add, askRemove: askRemove,
                              showNames: showNames, askWarning: askWarning)
        }
    }
}

/// One rule: the action, the target, the direction, the app it is limited to, the note, and Remove. Under it,
/// quiet, why pf does not carry it out.
struct FirewallRuleRow: View {
    @Environment(ServerModel.self) private var server: ServerModel?
    private var signedIn: Bool { server?.account?.user != nil }
    let model: FirewallModel
    let rule: FwRule
    /// The rule's Ask switch; nil keeps its gap, so that the block switches line up.
    var ask: AnyView? = nil
    @Environment(\.renderNow) private var renderNow

    var body: some View {
        HStack(alignment: .center, spacing: Gap.m) {
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: Gap.s) {
                    Text(FirewallText.action(rule.action)).font(Typo.tag).foregroundStyle(Palette.secondary)
                        .padding(.horizontal, 6).padding(.vertical, 1)
                        .background(Capsule().fill(Palette.chip))
                        .fixedSize()
                    Text(FirewallText.value(rule)).font(Typo.rowTitle).foregroundStyle(Palette.text)
                        .lineLimit(1).truncationMode(.middle)
                    Text(FirewallText.direction(rule.direction)).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .lineLimit(1).fixedSize()
                }
                let extra = [FirewallText.onlyFor(rule), rule.note.flatMap { $0.isEmpty ? nil : DisplayText.safe($0) }]
                    .compactMap { $0 }
                if !extra.isEmpty {
                    Text(extra.joined(separator: " · ")).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .lineLimit(2).fixedSize(horizontal: false, vertical: true)
                }
                if let reason = FirewallText.reason(rule, signedIn: signedIn) {
                    HStack(spacing: Gap.s) {
                        Text(reason).font(Typo.caption).foregroundStyle(Palette.tertiary)
                            .fixedSize(horizontal: false, vertical: true)
                            .testMark("fw-reason:\(rule.id)", "quiet")
                        if reason == FirewallText.needsFilter && model.filter != nil {
                            Button { model.showFilter() } label: { Text(FilterText.show) }
                                .buttonStyle(ChipButtonStyle()).fixedSize()
                                .recordFrame("fw-show-filter:\(rule.id)")
                        }
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .opacity(rule.off ? 0.5 : 1)
            Button { Task { await model.remove(id: rule.id) } } label: { Text(FirewallText.remove) }
                .buttonStyle(ChipButtonStyle())
                .disabled(model.busy)
                .accessibilityLabel("\(FirewallText.remove) \(FirewallText.value(rule))")
                .recordFrame("firewall-remove:\(rule.id)")
            if !model.hasLists && !model.hasPlaces && rule.until == 0 {
                // No row has a switch: Remove stands at the right edge.
                EmptyView()
            } else if let ask {
                FirewallSwitchColumn(caption: FirewallAsk.askCaption, width: FirewallColumns.ask) { ask }
            } else {
                Color.clear.frame(width: FirewallColumns.ask, height: 1)
            }
            if rule.until > 0 {
                // A timed allow ends by itself: its end takes the switch's place.
                let words = FirewallTimedAllow.allowedUntil(rule, now: renderNow ?? Date())
                Text(words).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .lineLimit(1).fixedSize()
                    .testMark("fw-rule-until:\(rule.id)", words)
            } else if model.hasPlaces {
                FirewallSwitchColumn(caption: FirewallText.action(rule.action), width: FirewallColumns.block) {
                    FirewallSwitch(on: !rule.off, enabled: !model.busy, label: FirewallText.ruleSwitch(rule)) { on in
                        Task { await model.setRule(id: rule.id, on: on) }
                    }
                    .recordFrame("firewall-rule:\(rule.id)")
                }
            } else if model.hasLists {
                Color.clear.frame(width: FirewallColumns.block, height: 1)
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .rowCard(interactive: false)
        .testMark("fw-rule-row:\(rule.id)", "\(FirewallText.value(rule))|\(rule.off ? "off" : "on")")
    }
}

/// The page without the helper: the empty state with its button. With the helper of Settings at hand, the button turns
/// the helper on from here with the same action as Settings (the system asks for the administrator), then reads the
/// firewall again. Without it, the button opens Settings.
struct FirewallNoHelper: View {
    var model: FirewallModel? = nil
    var helper: HelperModel? = nil
    @Environment(\.openSettings) private var openSettings

    var body: some View {
        Group {
            if let helper, helper.state == .starting || helper.state == .updating {
                VStack(spacing: Gap.m) {
                    Spinner().scaleEffect(0.5).frame(width: 24, height: 24)
                    Text(FirewallText.helperStarting).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    Text(FirewallText.helperStartingDetail).font(Typo.caption).foregroundStyle(Palette.secondary)
                }
                .frame(maxWidth: .infinity)
                .testMark("fw-helper-starting", FirewallText.helperStarting)
            } else if let helper {
                EmptyState(symbol: "shield", title: FirewallText.noHelper, detail: helper.message ?? "",
                           button: FirewallText.setUpHelper, mark: "fw-no-helper-words", buttonFrame: "firewall-turn-on-helper") {
                    Task {
                        await helper.installHelper()
                        await model?.screenAppeared()
                    }
                }
                .disabled(helper.busy)
            } else {
                EmptyState(symbol: "shield", title: FirewallText.noHelper, detail: FirewallText.noHelperDetail,
                           button: FirewallText.openSettings, mark: "fw-no-helper-words", buttonFrame: "firewall-open-settings") {
                    openSettings()
                }
            }
        }
        .frame(minHeight: 360)
        .testMark("fw-no-helper", helper == nil ? "shown" : "turn-on")
        .onChange(of: helper?.state) { _, now in
            if now == .ready { Task { await model?.screenAppeared() } }
        }
    }
}

/// A switch drawn as the window's other switches are. A mixed switch stands in the on position with an
/// amber track; a click on off or mixed reports true, on reports false.
struct FirewallSwitch: View {
    let state: FwSwitchState
    var enabled = true
    var label = FirewallText.switchLabel
    let set: (Bool) -> Void

    init(state: FwSwitchState, enabled: Bool = true, label: String = FirewallText.switchLabel,
         set: @escaping (Bool) -> Void) {
        self.state = state; self.enabled = enabled; self.label = label; self.set = set
    }

    init(on: Bool, enabled: Bool = true, label: String = FirewallText.switchLabel, set: @escaping (Bool) -> Void) {
        self.init(state: on ? .on : .off, enabled: enabled, label: label, set: set)
    }

    var body: some View {
        Button { set(state.clickTurnsOn) } label: {
            HStack(spacing: Gap.s) {
                if label == FirewallText.switchLabel {
                    Text(label).font(Typo.buttonSmall).foregroundStyle(Palette.text)
                }
                if state == .mixed { mixed } else { ToggleCapsule(on: state == .on) }
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(PressableStyle())
        .disabled(!enabled)
        .opacity(enabled ? 1 : 0.45)
        .accessibilityLabel(label)
        .accessibilityValue(state == .mixed ? FirewallAsk.someOn : state == .on ? "On" : "Off")
        .recordFrame(label == FirewallText.switchLabel ? "firewall-switch" : "firewall-switch:\(label)")
    }

    /// The capsule of a mixed switch: the knob on the on side, the track amber.
    private var mixed: some View {
        ZStack(alignment: .trailing) {
            Capsule().fill(Palette.warn)
            Circle().fill(Palette.base).padding(2)
        }
        .frame(width: 38, height: 22)
        .overlay(Capsule().strokeBorder(Palette.hairline, lineWidth: 1))
    }
}

/// A switch with its caption under it, in a column of a fixed width so that the switches of the rows line up.
struct FirewallSwitchColumn<Content: View>: View {
    let caption: String
    let width: CGFloat
    @ViewBuilder let content: () -> Content

    var body: some View {
        VStack(spacing: 2) {
            content()
            Text(caption).font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1).fixedSize()
                .accessibilityHidden(true)
        }
        .frame(width: width)
    }
}

/// The widths of a row's Ask column and block column.
enum FirewallColumns {
    static let ask: CGFloat = 108
    static let block: CGFloat = 60
}

/// The Add Rule sheet: action, kind, value, direction. Add is off while the value is empty, and for a place until
/// one is picked from the search. A rule the engine refuses keeps the sheet open with the engine's words.
struct FirewallAddSheet: View {
    @Environment(ServerModel.self) private var server: ServerModel?
    private var signedIn: Bool { server?.account?.user != nil }
    let model: FirewallModel
    let close: () -> Void
    @Environment(\.staticRender) private var staticRender
    @State private var action = "block"
    @State private var kind: String
    @State private var value = ""
    @State private var direction = "out"
    @State private var refusal: String?
    /// The Place search; made when the sheet opens with `geo-places`.
    @State private var search: GeoSearchModel?
    /// The app the rule is for; nil for every app.
    @State private var app: FwApp?
    /// The app picked last, so that a click on "Every app" does not lose it.
    @State private var lastApp: FwApp?

    /// `kind` and `search` let a picture open the sheet on the Place field with matches.
    init(model: FirewallModel, kind: String = "domain", search: GeoSearchModel? = nil, app: FwApp? = nil, close: @escaping () -> Void) {
        self.model = model; self.close = close
        _app = State(initialValue: app); _lastApp = State(initialValue: app)
        _kind = State(initialValue: kind)
        _search = State(initialValue: search ?? (model.hasPlaces ? model.makePlaceSearch() : nil))
    }

    private var trimmed: String { value.trimmingCharacters(in: .whitespaces) }
    private var isPlace: Bool { kind == FirewallText.placeKind }
    private var isEverything: Bool { kind == "app" }
    private var ready: Bool { isEverything ? app != nil : isPlace ? search?.picked != nil : !trimmed.isEmpty }
    private var kinds: [(kind: String, name: String, placeholder: String)] {
        app == nil ? FirewallText.addKinds(places: model.hasPlaces) : FirewallText.addKindsForApp
    }

    /// Limits the rule to an app, or to none. A kind the new choice does not have gives way to a domain.
    private func limit(to new: FwApp?) {
        app = new
        if let new { lastApp = new }
        refusal = nil
        if !kinds.contains(where: { $0.kind == kind }) { kind = "domain" }
    }

    private func chooseApp() {
        guard let path = FirewallAppPanel.choose() else { return }
        Task {
            // Read from the disk, so not on the main thread.
            let found = await Task.detached { FwApp.read(bundle: path) }.value
            if let found { limit(to: found) } else { refusal = FirewallText.notAnApp }
        }
    }

    var body: some View {
        DialogOverlay(width: 560) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(FirewallText.addTitle).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                row(FirewallText.actionLabel) {
                    ChipChoice(title: FirewallText.block, chosen: action == "block") { action = "block" }
                    ChipChoice(title: FirewallText.allow, chosen: action == "allow") { action = "allow" }
                }
                if model.current?.canLimitToApp == true || app != nil {
                    row(FirewallText.scopeLabel) {
                        ChipChoice(title: FirewallText.everyApp, chosen: app == nil) { limit(to: nil) }
                            .recordFrame("firewall-add-every")
                        if let lastApp {
                            ChipChoice(title: FirewallText.onlyApp(lastApp.name.shownName), chosen: app != nil) { limit(to: lastApp) }
                                .recordFrame("firewall-add-only")
                        }
                        ChipChoice(title: FirewallText.chooseApp, chosen: false) { chooseApp() }
                            .recordFrame("firewall-add-app")
                    }
                    .testMark("fw-add-app", app?.bundleID ?? "")
                }
                row(FirewallText.kindLabel) {
                    ForEach(kinds, id: \.kind) { k in
                        ChipChoice(title: k.name, chosen: kind == k.kind) { kind = k.kind }
                    }
                }
                .testMark("fw-add-kinds", kinds.map(\.kind).joined(separator: "|"))
                row(FirewallText.valueLabel) {
                    if isEverything {
                        Text(FirewallText.everythingNote).font(Typo.body).foregroundStyle(Palette.secondary)
                    } else if isPlace, let search {
                        FirewallPlaceField(search: search)
                    } else {
                        field
                    }
                }
                if app != nil, kind == "host" || kind == "domain" {
                    Text(FirewallText.appNameNote).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                row(FirewallText.directionLabel) {
                    ForEach(FirewallText.directions, id: \.value) { d in
                        ChipChoice(title: d.name, chosen: direction == d.value) { direction = d.value }
                    }
                }
                if isPlace, let search, search.picked?.isCity == false, !search.countriesAvailable || model.countriesWait {
                    Text(FirewallText.ruleWaits(signedIn: signedIn)).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .testMark("fw-add-waits", "shown")
                }
                if let refusal {
                    Text(refusal).font(Typo.body).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("firewall-add-refusal")
                }
                DialogButtons {
                    Button(FirewallText.cancel) { close() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .disabled(model.busy)
                        .recordFrame("firewall-add-cancel")
                } main: {
                    Button { Task { await submit() } } label: { Text(FirewallText.add) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(!ready || model.busy)
                        .recordFrame("firewall-add-confirm")
                }
            }
        }
    }

    private func row<C: View>(_ title: String, @ViewBuilder _ content: () -> C) -> some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Text(title).font(Typo.captionStrong).foregroundStyle(Palette.secondary)
            HStack(alignment: .top, spacing: Gap.xs) { content() }
        }
    }

    @ViewBuilder private var field: some View {
        let prompt = FirewallText.placeholder(kind)
        Group {
            if staticRender {
                Text(value.isEmpty ? prompt : value).font(Typo.body)
                    .foregroundStyle(value.isEmpty ? Palette.tertiary : Palette.text)
            } else {
                TextField("", text: $value).textFieldStyle(.plain).font(Typo.body).fieldHint(prompt, shown: value.isEmpty)
                    .foregroundStyle(Palette.text)
                    .accessibilityLabel(FirewallText.valueLabel)
                    .onSubmit { if !trimmed.isEmpty { Task { await submit() } } }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.chip))
    }

    private func submit() async {
        guard ready else { return }
        if let app, action == "allow", !app.canBeAllowed { refusal = FirewallText.allowNeedsTeam; return }
        let built = isPlace ? search?.rule(action: action, direction: direction)
            : FwNewRule(action: action, kind: kind, value: isEverything ? "" : trimmed, direction: direction, app: app)
        guard let rule = built else { return }
        switch await model.add(rule) {
        case .done: close()
        case .badRequest(let words), .notApproved(let words): refusal = words
        case .busy: break
        case .failed: close()
        }
    }
}
