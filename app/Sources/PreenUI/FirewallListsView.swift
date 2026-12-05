import AppKit
import SwiftUI
import PreenKit

/// The Lists section of the Firewall screen (design 18.4): one row per category with its name, "n of m on", an arrow
/// and its switch, closed at first. An open row shows its lists, each with its switch and its menu; Custom shows the
/// person's lists, then the person's rules, then "Add List…" and "Add Rule…". An engine without `firewall-lists`
/// shows the lists and their switches only.
struct FirewallListsView: View {
    let model: FirewallModel
    let state: FwState
    /// Opens the Add List sheet.
    let addList: () -> Void
    /// Opens the Add Rule sheet.
    var addRule: () -> Void = {}
    /// Asks to remove one own list.
    let askRemove: (FwList) -> Void
    /// Opens the names sheet of one list.
    var showNames: (FwList) -> Void = { _ in }
    /// Shows the confirmation before Ask is turned on outside Content.
    var askWarning: (FirewallAskRequest) -> Void = { _ in }
    @Environment(\.staticRender) private var staticRender
    @Environment(\.renderNow) private var renderNow
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var groups: [FwListGroup] {
        // A timed allow whose time has passed is not shown: the next state drops it.
        FirewallLists.groups(of: state.lists, rules: FirewallTimedAllow.shown(state.rules, now: renderNow ?? Date()))
    }

    var body: some View {
        let groups = self.groups
        VStack(alignment: .leading, spacing: Gap.s) {
            SectionTitle(title: FirewallText.listsSection)
            ForEach(groups) { g in group(g) }
            denied
            if let line = model.listsLine {
                Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("fw-lists-line", line)
            }
        }
        .testMark("fw-list-groups", groups.map(\.heading).joined(separator: "|"))
        .testMark("fw-open-groups", groups.filter { model.isOpen($0.category) }.map(\.category).joined(separator: "|"))
    }

    /// The names the person denied from the ask panel: each can be asked about again.
    @ViewBuilder private var denied: some View {
        let names = model.deniedNames
        if !names.isEmpty {
            VStack(alignment: .leading, spacing: Gap.xs) {
                Text(FirewallAsk.deniedHeading).font(Typo.body).foregroundStyle(Palette.text)
                Text(FirewallAsk.deniedDetail).font(Typo.caption).foregroundStyle(Palette.secondary)
                ForEach(names, id: \.self) { n in
                    HStack(spacing: Gap.s) {
                        Text(DisplayText.safe(n)).font(Typo.body).foregroundStyle(Palette.text)
                            .lineLimit(1).truncationMode(.middle)
                        Spacer()
                        Button(FirewallAsk.askAgain) { model.askAgain(n) }
                            .buttonStyle(PillButtonStyle(prominent: false))
                    }
                }
            }
            .padding(.top, Gap.s)
            .testMark("fw-denied", names.joined(separator: "|"))
        }
    }

    private func group(_ g: FwListGroup) -> some View {
        let open = model.isOpen(g.category)
        return VStack(alignment: .leading, spacing: Gap.xs) {
            header(g, open: open)
            if open {
                VStack(alignment: .leading, spacing: Gap.xs) {
                    if g.category == "custom" {
                        custom(g)
                    } else {
                        ForEach(g.lists) { l in row(l) }
                    }
                }
                .padding(.leading, Gap.m)
                .transition(.opacity.combined(with: .offset(y: -Motion.slide)))
            }
        }
    }

    /// The row of one category: a click anywhere but the switch opens or closes it.
    private func header(_ g: FwListGroup, open: Bool) -> some View {
        let custom = g.category == "custom"
        let canSwitch = model.hasLists && (custom || g.lists.contains(where: \.available))
        let count = FirewallLists.count(g)
        return HStack(alignment: .center, spacing: Gap.m) {
            Button {
                withMotion(.snappy, reduce: reduceMotion) { model.toggleOpen(g.category) }
            } label: {
                HStack(alignment: .center, spacing: Gap.s) {
                    Image(systemName: "chevron.right").font(Typo.icon(.xs, .bold)).foregroundStyle(Palette.secondary)
                        .rotationEffect(.degrees(open ? 90 : 0))
                        .frame(width: 12)
                    Text(g.heading).font(Typo.heading).foregroundStyle(Palette.text)
                        .accessibilityAddTraits(.isHeader)
                    if !g.isEmpty {
                        Text(count).font(Typo.caption).foregroundStyle(Palette.secondary).monospacedDigit()
                    }
                    if offersAsk(g), model.askOn(category: g.category) { asksWord("cat:\(g.category)") }
                    Spacer(minLength: Gap.m)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .accessibilityValue(open ? FirewallText.opened : FirewallText.closed)
            .recordFrame("firewall-category-row:\(g.category)")
            if offersAsk(g) {
                let ask = model.askOn(category: g.category)
                moreMenu(label: FirewallText.listMenu(g.heading), frame: "firewall-category-menu:\(g.category)") {
                    askItem(on: ask) { new in
                        setAsk(FirewallAsk.categoryKey(g.category), name: g.heading, category: g.category, on: new)
                    }
                }
                .testMark("fw-ask:cat:\(g.category)", ask ? "on" : "off")
            }
            if canSwitch {
                let on = custom ? FirewallLists.customOn(g) : FirewallLists.categoryOn(g)
                FirewallSwitch(on: on, enabled: !model.busy && !(custom && g.isEmpty), label: g.heading) { new in
                    Task { await model.setCategory(g.category, on: new) }
                }
                .testMark("fw-category:\(g.category)", on ? "on" : "off")
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .rowCard(interactive: false)
        .testMark("fw-category-row:\(g.category)", "\(g.heading)|\(g.isEmpty ? "" : count)|\(open ? "open" : "closed")")
    }

    @ViewBuilder private func custom(_ g: FwListGroup) -> some View {
        if g.isEmpty {
            Text(FirewallText.noOwnLists).font(Typo.caption).foregroundStyle(Palette.secondary)
                .testMark("fw-no-own-lists", "shown")
        }
        ForEach(g.lists) { l in row(l) }
        ForEach(g.rules) { r in ruleRow(r) }
        HStack(spacing: Gap.s) {
            if model.hasLists {
                Button(action: addList) { Text(FirewallText.addList) }
                    .buttonStyle(ChipButtonStyle())
                    .disabled(model.busy)
                    .recordFrame("firewall-add-list")
            }
            Button(action: addRule) { Text(FirewallText.addRule) }
                .buttonStyle(ChipButtonStyle())
                .disabled(model.busy)
                .recordFrame("firewall-add")
        }
        .padding(.top, Gap.xxs)
        .testMark("fw-custom", (g.lists.map { "list:\($0.id)" } + g.rules.map { "rule:\($0.id)" }).joined(separator: "|"))
    }

    private func row(_ l: FwList) -> some View {
        let name = FirewallLists.name(l)
        let detail = FirewallLists.detail(l)
        let names = model.hasLists && FirewallAsk.namesOffered(l)
        let canExport = model.hasLists && (!l.builtin || l.available) && !FirewallLists.isGeography(l)
        // A geography list and a list with no data keep no menu: their category's Ask decides for them.
        let offersAsk = model.hasLists && !l.allows && l.available && !FirewallLists.isGeography(l)
        let ask = offersAsk && model.askOn(list: l)
        return HStack(spacing: Gap.m) {
            VStack(alignment: .leading, spacing: 2) {
                let title = Text(name).font(Typo.rowTitle).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.tail)
                if names {
                    Button { showNames(l) } label: { title }
                        .buttonStyle(PressableStyle())
                        .accessibilityHint(FirewallText.showNames)
                        .recordFrame("firewall-list-name:\(l.id)")
                } else {
                    title
                }
                HStack(spacing: Gap.s) {
                    Text(detail).font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.tail)
                    if ask { asksWord("list:\(l.id)") }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if names || canExport || offersAsk {
                moreMenu(label: FirewallText.listMenu(name), frame: "firewall-list-menu:\(l.id)") {
                    if names { Button(FirewallText.showNames) { showNames(l) } }
                    if canExport { Button(FirewallText.export) { export(l) } }
                    if canExport && !l.builtin { Button(FirewallText.removeList) { askRemove(l) } }
                    if offersAsk {
                        askItem(on: ask) { new in
                            setAsk(FirewallAsk.listKey(l.id), name: name, category: l.category, on: new)
                        }
                    }
                }
            }
            FirewallSwitch(on: l.on, enabled: !model.busy && l.available, label: name) { on in
                Task { await model.setList(l.id, on: on) }
            }
            .recordFrame("firewall-list:\(l.id)")
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .rowCard(interactive: false)
        .testMark("fw-list-row:\(l.id)", "\(name)|\(detail)")
        .testMark("fw-ask:list:\(l.id)", offersAsk ? (ask ? "on" : "off") : "none")
    }

    /// One rule of the person's with its Ask item; an allow rule blocks nothing and offers none.
    private func ruleRow(_ r: FwRule) -> some View {
        let offersAsk = model.hasLists && r.action != "allow"
        let ask = offersAsk && model.askOn(rule: r)
        return FirewallRuleRow(model: model, rule: r, asks: ask, askMenu: offersAsk ? AnyView(
            moreMenu(label: FirewallText.listMenu(FirewallText.value(r)), frame: "firewall-rule-menu:\(r.id)") {
                askItem(on: ask) { new in
                    setAsk(FirewallAsk.ruleKey(r.id), name: FirewallText.value(r), category: "custom", on: new)
                }
            }) : nil)
        .testMark("fw-ask:rule:\(r.id)", offersAsk ? (ask ? "on" : "off") : "none")
    }

    /// A category whose lists can ask: one that holds a block list or, for Custom, a block rule.
    private func offersAsk(_ g: FwListGroup) -> Bool {
        model.hasLists && (g.lists.contains { !$0.allows } || g.rules.contains { $0.action != "allow" })
    }

    /// The quiet word beside a row's detail when Ask is on.
    private func asksWord(_ id: String) -> some View {
        Text(FirewallAsk.asksWord).font(Typo.caption).foregroundStyle(Palette.tertiary).lineLimit(1).fixedSize()
            .testMark("fw-asks:\(id)", FirewallAsk.asksWord)
    }

    /// The "Ask to Allow" item: a check mark when on.
    private func askItem(on: Bool, set: @escaping (Bool) -> Void) -> some View {
        Toggle(FirewallAsk.menuItem, isOn: Binding(get: { on }, set: { set($0) }))
    }

    /// Turning Ask on outside Content asks first; turning it off never does.
    private func setAsk(_ key: String, name: String, category: String, on: Bool) {
        if on && FirewallAsk.needsWarning(category: category) {
            askWarning(FirewallAskRequest(key: key, name: name, category: category))
        } else {
            model.setAsk(key, on: on)
        }
    }

    /// The row's "…" menu; in a picture the dots alone.
    private func moreMenu<Items: View>(label: String, frame: String, @ViewBuilder items: () -> Items) -> some View {
        let dots = Image(systemName: "ellipsis").font(Typo.body).foregroundStyle(Palette.secondary)
            .frame(width: 24, height: 24).contentShape(Rectangle())
        return Group {
            if staticRender {
                dots
            } else {
                Menu { items() } label: { dots }
                    .menuStyle(.borderlessButton)
                    .menuIndicator(.hidden)
            }
        }
        .fixedSize()
        .disabled(model.busy)
        .accessibilityLabel(label)
        .recordFrame(frame)
    }

    /// The save panel, then the export to the chosen path.
    private func export(_ l: FwList) {
        let panel = NSSavePanel()
        panel.nameFieldStringValue = FirewallLists.exportName(l)
        panel.canCreateDirectories = true
        guard panel.runModal() == .OK, let url = panel.url else { return }
        let path = (url.path as NSString).standardizingPath
        Task { await model.exportList(id: l.id, path: path) }
    }
}

/// The confirmation of removing one own list, in the calm look.
struct FirewallRemoveListSheet: View {
    let model: FirewallModel
    let list: FwList
    let close: () -> Void

    var body: some View {
        let title = FirewallText.removeTitle(FirewallLists.name(list))
        let text = FirewallText.removeText(count: list.domains, allows: list.allows)
        DialogOverlay(width: 460) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(title).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                Text(text).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                HStack(spacing: Gap.s) {
                    Spacer()
                    Button(FirewallText.cancel) { close() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("firewall-remove-list-cancel")
                    Button {
                        Task {
                            await model.removeList(id: list.id)
                            close()
                        }
                    } label: { Text(FirewallText.removeButton) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(model.busy)
                        .recordFrame("firewall-remove-list-confirm")
                }
            }
        }
        .testMark("fw-remove-words", "\(title)|\(text)")
    }
}
