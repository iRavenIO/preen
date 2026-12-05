import SwiftUI
import PreenKit

/// The Firewall screen: the switch and its quiet status line, the map of the blocked places and the list of the
/// blocked requests, the rules by kind, the built-in lists. The only warning look on the page is for rules the helper
/// could not apply: then the Mac is not protected as set.
struct FirewallView: View {
    let model: FirewallModel
    /// The Network screen's model: its `net_live` answers give the blocked requests. Nil without `network`.
    var network: NetworkModel? = nil
    /// The helper of Settings: without the helper, the page turns it on from here. Nil sends the person to Settings.
    var helper: HelperModel? = nil
    @State private var adding = false
    /// The Add List sheet is open; `listPath` is the file the person chose.
    @State private var addingList = false
    @State private var listPath: String?
    @State private var removing: FwList?
    @State private var log: FirewallLogModel?
    @Environment(\.staticRender) private var staticRender

    private var sheetOpen: Bool { adding || addingList || removing != nil || log != nil }

    /// The history is there: the map and the list of blocked requests are shown.
    private var history: NetworkModel? { network?.history == true ? network : nil }

    var body: some View {
        ZStack {
            PageLoad(moduleID: AppModel.firewallID, status: FirewallText.reading, answered: model.firstAnswerCame) {
                Scroller {
                    VStack(alignment: .leading, spacing: Gap.l) {
                        header
                        blocked
                        content
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, Gap.xl).padding(.vertical, Gap.l)
                }
            }
            .disabled(sheetOpen)
            sheets
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        // A still picture is not "coming into view": it reads nothing, as the Startup screen does.
        .task { if !staticRender { await model.screenAppeared() } }
        .onAppear { history?.start(for: NetworkModel.firewallScreen) }
        .onDisappear { history?.stop(for: NetworkModel.firewallScreen) }
    }

    @ViewBuilder private var blocked: some View {
        if let history {
            let canLog = model.hasLists && model.current != nil
            FirewallBlockedPart(network: history, openLog: canLog ? { openLog() } : nil)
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
    }

    private func openLog() {
        log = model.makeLog()
    }

    /// The file panel first, then the sheet with the file's name as the list's name (design 17.5).
    private func addList() {
        guard let p = FirewallListFilePanel.choose() else { return }
        listPath = p
        addingList = true
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            HStack(alignment: .center) {
                Text(FirewallText.title).font(Typo.title).foregroundStyle(Palette.text)
                Spacer(minLength: Gap.m)
                if let s = model.current {
                    FirewallSwitch(on: s.enabled, enabled: !model.busy) { on in Task { await model.setOn(on) } }
                }
            }
            if let s = model.current, let status = FirewallText.status(s) {
                Text(status).font(Typo.lead).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("firewall-status")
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
                Text(message).font(Typo.body).foregroundStyle(Palette.secondary)
                Button { Task { await model.screenAppeared() } } label: { Text(FirewallText.tryAgain) }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .recordFrame("firewall-try-again")
            }
        case .ready(let s):
            FirewallStateView(model: model, state: s, add: { adding = true }, addList: addList,
                              askRemove: { removing = $0 })
        }
    }
}

/// The blocked part of the Firewall screen: the world map with only the blocked places, when the map is installed,
/// then the list "Blocked", newest first.
struct FirewallBlockedPart: View {
    let network: NetworkModel
    /// Opens the log; nil without `firewall-lists`.
    var openLog: (() -> Void)? = nil

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.m) {
            if let map = network.map, map.available {
                NetworkMapView(map: map, places: network.places, onlyBlocked: true)
            }
            HStack {
                SectionTitle(title: FirewallText.blockedSection,
                             count: network.blocked.isEmpty ? nil : network.blocked.count)
                Spacer(minLength: Gap.m)
                if let openLog {
                    Button(action: openLog) { Text(FirewallText.openLog) }
                        .buttonStyle(ChipButtonStyle())
                        .recordFrame("firewall-open-log")
                }
            }
            if network.blocked.isEmpty {
                Text(FirewallText.nothingBlocked).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("fw-blocked-empty", "shown")
            } else {
                LazyVStack(alignment: .leading, spacing: Gap.xs) {
                    ForEach(network.blocked) { r in FirewallBlockedRow(network: network, request: r) }
                }
            }
        }
        .testMark("fw-blocked-list", network.blocked.map { "\($0.seq)" }.joined(separator: "|"))
    }
}

/// One blocked request: its time, what blocked it, its country and its app with the app's icon.
struct FirewallBlockedRow: View {
    let network: NetworkModel
    let request: NetRequest

    var body: some View {
        let what = NetworkPlaces.blockedWhat(request)
        let country = NetworkText.country(request)
        let app = DisplayText.safe(request.name ?? "")
        let by = NetworkPlaces.blockedBy(request).map(FirewallText.blockedBy) ?? ""
        HStack(alignment: .center, spacing: Gap.m) {
            Text(NetworkText.time(request.at)).font(Typo.caption).foregroundStyle(Palette.secondary).monospacedDigit()
                .lineLimit(1).fixedSize()
            Text(what).font(Typo.rowTitle).foregroundStyle(Palette.text)
                .lineLimit(1).truncationMode(.middle)
                .frame(maxWidth: .infinity, alignment: .leading)
            if !country.isEmpty {
                Text(country).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .lineLimit(1).truncationMode(.tail).frame(maxWidth: 140, alignment: .trailing)
            }
            HStack(spacing: Gap.xs) {
                AppIcon(path: network.appPath(key: request.app) ?? "", name: app, size: TileSide.row)
                Text(app).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .lineLimit(1).truncationMode(.tail)
            }
            .frame(maxWidth: 180, alignment: .leading)
            if !by.isEmpty {
                Text(by).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .lineLimit(1).truncationMode(.middle).frame(maxWidth: 200, alignment: .leading)
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .rowCard(interactive: false)
        .accessibilityElement(children: .combine)
        .testMark("fw-blocked-row:\(request.seq)", [NetworkText.time(request.at), what, country, app, by].joined(separator: "|"))
    }
}

/// The page once the state is read.
struct FirewallStateView: View {
    let model: FirewallModel
    let state: FwState
    let add: () -> Void
    var addList: () -> Void = {}
    var askRemove: (FwList) -> Void = { _ in }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.l) {
            if let e = state.error?.trimmingCharacters(in: .whitespaces), !e.isEmpty {
                // The one warning look: the firewall failed and the Mac is not protected as set.
                Banner(kind: .warning, text: FirewallText.errorLine(DisplayText.safe(e)))
                    .frame(maxWidth: Metrics.readable, alignment: .leading)
                    .testMark("fw-error", "warning")
            }
            if state.truncated || state.cut {
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    if state.truncated { Text(FirewallText.truncated) }
                    if state.cut { Text(FirewallText.cut) }
                }
                .font(Typo.caption).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
                .testMark("fw-limits", "quiet")
            }
            if !state.lists.isEmpty || model.hasLists {
                FirewallListsView(model: model, state: state, addList: addList, askRemove: askRemove)
            }
            rules
        }
    }

    private var rules: some View {
        let groups = FirewallText.groups(state.rules)
        return VStack(alignment: .leading, spacing: Gap.m) {
            HStack {
                SectionTitle(title: FirewallText.rulesSection, count: state.rules.isEmpty ? nil : state.rules.count)
                Spacer(minLength: Gap.m)
                Button(action: add) { Text(FirewallText.addRule) }
                    .buttonStyle(ChipButtonStyle())
                    .disabled(model.busy)
                    .recordFrame("firewall-add")
            }
            if groups.isEmpty {
                Text(FirewallText.noRules).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("fw-no-rules", "shown")
            }
            ForEach(groups) { g in
                VStack(alignment: .leading, spacing: Gap.xs) {
                    Text(g.heading).font(Typo.heading).foregroundStyle(Palette.text)
                        .accessibilityAddTraits(.isHeader)
                    ForEach(g.rules) { r in FirewallRuleRow(model: model, rule: r) }
                }
            }
        }
        .testMark("fw-groups", groups.map(\.heading).joined(separator: "|"))
    }
}

/// One rule: the action, the target, the direction, the app it is limited to, the note, and Remove. Under it,
/// quiet, why pf does not carry it out.
struct FirewallRuleRow: View {
    let model: FirewallModel
    let rule: FwRule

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
                if let reason = FirewallText.reason(rule) {
                    Text(reason).font(Typo.caption).foregroundStyle(Palette.tertiary)
                        .fixedSize(horizontal: false, vertical: true)
                        .testMark("fw-reason:\(rule.id)", "quiet")
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            Button { Task { await model.remove(id: rule.id) } } label: { Text(FirewallText.remove) }
                .buttonStyle(ChipButtonStyle())
                .disabled(model.busy)
                .accessibilityLabel("\(FirewallText.remove) \(FirewallText.value(rule))")
                .recordFrame("firewall-remove:\(rule.id)")
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .rowCard(interactive: false)
    }
}

/// The page without the helper: one quiet line and its button. With the helper of Settings at hand, the button turns
/// the helper on from here with the same action as Settings (the system asks for the administrator), then reads the
/// firewall again. Without it, the button opens Settings.
struct FirewallNoHelper: View {
    var model: FirewallModel? = nil
    var helper: HelperModel? = nil
    @Environment(\.openSettings) private var openSettings

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.m) {
            Text(helper == nil ? FirewallText.noHelper : FirewallText.noHelperHere).font(Typo.body)
                .foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
            if let helper {
                if let message = helper.message {
                    Text(message).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Button {
                    Task {
                        await helper.installHelper()
                        await model?.screenAppeared()
                    }
                } label: { Text(FirewallText.turnOnHelper) }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .disabled(helper.busy)
                    .recordFrame("firewall-turn-on-helper")
            } else {
                Button { openSettings() } label: { Text(FirewallText.openSettings) }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .recordFrame("firewall-open-settings")
            }
        }
        .testMark("fw-no-helper", helper == nil ? "shown" : "turn-on")
    }
}

/// A switch drawn as the window's other switches are.
struct FirewallSwitch: View {
    let on: Bool
    var enabled = true
    var label = FirewallText.switchLabel
    let set: (Bool) -> Void

    var body: some View {
        Button { set(!on) } label: {
            HStack(spacing: Gap.s) {
                if label == FirewallText.switchLabel {
                    Text(label).font(Typo.buttonSmall).foregroundStyle(Palette.text)
                }
                ToggleCapsule(on: on)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(PressableStyle())
        .disabled(!enabled)
        .opacity(enabled ? 1 : 0.45)
        .accessibilityLabel(label)
        .accessibilityValue(on ? "On" : "Off")
        .recordFrame(label == FirewallText.switchLabel ? "firewall-switch" : "firewall-switch:\(label)")
    }
}

/// The Add Rule sheet: action, kind, value, direction. Add is off while the value is empty. A rule the engine
/// refuses keeps the sheet open with the engine's words.
struct FirewallAddSheet: View {
    let model: FirewallModel
    let close: () -> Void
    @Environment(\.staticRender) private var staticRender
    @State private var action = "block"
    @State private var kind = "domain"
    @State private var value = ""
    @State private var direction = "out"
    @State private var refusal: String?

    private var trimmed: String { value.trimmingCharacters(in: .whitespaces) }

    var body: some View {
        DialogOverlay(width: 560) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(FirewallText.addTitle).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                row(FirewallText.actionLabel) {
                    ChipChoice(title: FirewallText.block, chosen: action == "block") { action = "block" }
                    ChipChoice(title: FirewallText.allow, chosen: action == "allow") { action = "allow" }
                }
                row(FirewallText.kindLabel) {
                    ForEach(FirewallText.addKinds, id: \.kind) { k in
                        ChipChoice(title: k.name, chosen: kind == k.kind) { kind = k.kind }
                    }
                }
                row(FirewallText.valueLabel) { field }
                row(FirewallText.directionLabel) {
                    ForEach(FirewallText.directions, id: \.value) { d in
                        ChipChoice(title: d.name, chosen: direction == d.value) { direction = d.value }
                    }
                }
                if let refusal {
                    Text(refusal).font(Typo.body).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("firewall-add-refusal")
                }
                HStack(spacing: Gap.s) {
                    Spacer()
                    Button(FirewallText.cancel) { close() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("firewall-add-cancel")
                    Button { Task { await submit() } } label: { Text(FirewallText.add) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(trimmed.isEmpty || model.busy)
                        .recordFrame("firewall-add-confirm")
                }
            }
        }
    }

    private func row<C: View>(_ title: String, @ViewBuilder _ content: () -> C) -> some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Text(title).font(Typo.captionStrong).foregroundStyle(Palette.secondary)
            HStack(spacing: Gap.xs) { content() }
        }
    }

    @ViewBuilder private var field: some View {
        let prompt = FirewallText.placeholder(kind)
        Group {
            if staticRender {
                Text(value.isEmpty ? prompt : value).font(Typo.body)
                    .foregroundStyle(value.isEmpty ? Palette.tertiary : Palette.text)
            } else {
                TextField(prompt, text: $value).textFieldStyle(.plain).font(Typo.body)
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
        guard !trimmed.isEmpty else { return }
        let rule = FwNewRule(action: action, kind: kind, value: trimmed, direction: direction)
        switch await model.add(rule) {
        case .done: close()
        case .badRequest(let words), .notApproved(let words): refusal = words
        case .busy: break
        case .failed: close()
        }
    }
}
