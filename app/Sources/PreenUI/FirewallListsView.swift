import AppKit
import SwiftUI
import PreenKit

/// The Lists section of the Firewall screen: one row per category with its name, "n of m on", an arrow
/// and its switch, closed at first. An open row shows its lists, each with its switch and its menu; Custom shows the
/// person's lists, then the person's rules, then "Add List…" and "Add Rule…". An engine without `firewall-lists`
/// shows the lists and their switches only.
struct FirewallListsView: View {
    @Environment(ServerModel.self) private var server: ServerModel?
    private var signedIn: Bool { server?.account?.user != nil }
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

    /// Counts the timed allows that ended while the page was open, so that their rows go at that moment.
    @State private var ended = 0

    private var groups: [FwListGroup] {
        _ = ended
        // A timed allow whose time has passed is not shown: the next state drops it.
        return FirewallLists.groups(of: state.lists, rules: FirewallTimedAllow.shown(state.rules, now: renderNow ?? Date()))
    }

    var body: some View {
        let groups = self.groups
        VStack(alignment: .leading, spacing: Gap.s) {
            SectionTitle(title: FirewallText.listsSection)
            ListCard(groups) { g in group(g) }
            denied
            if let line = model.listsLine {
                Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("fw-lists-line", line)
            }
        }
        .task(id: FirewallTimedAllow.nextEnd(state.rules, now: Date())) {
            guard let end = FirewallTimedAllow.nextEnd(state.rules, now: Date()) else { return }
            do { try await Task.sleep(for: .seconds(max(0, end.timeIntervalSinceNow))) } catch { return }
            ended += 1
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
                        Text(DisplayText.safe(Punycode.shown(n))).font(Typo.body).foregroundStyle(Palette.text)
                            .lineLimit(1).truncationMode(.middle)
                        Spacer()
                        Button(FirewallAsk.askAgain) { model.askAgain(n) }
                            .buttonStyle(PillButtonStyle(prominent: false))
                            .accessibilityLabel("\(FirewallAsk.askAgain) \(DisplayText.safe(Punycode.shown(n)))")
                    }
                }
            }
            .padding(.top, Gap.s)
            .testMark("fw-denied", names.joined(separator: "|"))
        }
    }

    private func group(_ g: FwListGroup) -> some View {
        let open = model.isOpen(g.category)
        return VStack(alignment: .leading, spacing: 0) {
            FirewallCategoryHead(open: open) { header(g, open: open) }
            if open {
                VStack(alignment: .leading, spacing: Gap.xs) {
                    if g.category == "custom" {
                        custom(g)
                    } else {
                        ListCard(g.lists, bare: true, lineEnd: Gap.m) { l in row(l) }
                    }
                }
                .padding(.leading, Gap.m).padding(.bottom, Gap.s)
                .transition(.opacity.combined(with: .offset(y: -Motion.slide)))
            }
        }
    }

    /// The row of one category: a click anywhere but the switch opens or closes it.
    private func header(_ g: FwListGroup, open: Bool) -> some View {
        let custom = g.category == "custom"
        let canSwitch = model.hasLists && (custom || !g.lists.isEmpty)
        let count = FirewallLists.count(g)
        let block = FirewallLists.state(g)
        return HStack(alignment: .center, spacing: Gap.m) {
            Button {
                withMotion(.snappy, reduce: reduceMotion) { model.toggleOpen(g.category) }
            } label: {
                HStack(alignment: .center, spacing: Gap.s) {
                    Image(systemName: "chevron.right").font(Typo.icon(.xs)).foregroundStyle(Palette.secondary)
                        .rotationEffect(.degrees(open ? 90 : 0))
                        .frame(width: 12)
                    Text(g.heading).font(Typo.heading).foregroundStyle(Palette.text)
                        .accessibilityAddTraits(.isHeader)
                    if !g.isEmpty {
                        Text(count).font(Typo.caption).foregroundStyle(Palette.secondary).monospacedDigit()
                    }
                    Spacer(minLength: Gap.m)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .accessibilityValue(open ? FirewallText.opened : FirewallText.closed)
            .recordFrame("firewall-category-row:\(g.category)")
            askColumn(offersAsk(g)) {
                let ask = model.askState(group: g)
                FirewallSwitch(state: ask, enabled: !model.busy && block != .off,
                               label: "\(FirewallAsk.askCaption) \(g.heading)") { new in
                    setGroupAsk(g, on: new)
                }
                .testMark("fw-ask:cat:\(g.category)", ask.mark)
            }
            blockColumn(canSwitch, caption: FirewallAsk.blockCaption) {
                FirewallSwitch(state: block, enabled: !model.busy && !(custom && g.isEmpty), label: "\(FirewallAsk.blockCaption) \(g.heading)") { new in
                    Task { await model.setCategory(g.category, on: new) }
                }
                .testMark("fw-category:\(g.category)", block.mark)
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .rowCard()
        .rowTap { withMotion(.snappy, reduce: reduceMotion) { model.toggleOpen(g.category) } }
        .testMark("fw-category-row:\(g.category)", "\(g.heading)|\(g.isEmpty ? "" : count)|\(open ? "open" : "closed")")
    }

    @ViewBuilder private func custom(_ g: FwListGroup) -> some View {
        if g.isEmpty {
            Text(FirewallText.noOwnLists).font(Typo.caption).foregroundStyle(Palette.secondary)
                .padding(.leading, Gap.m)
                .testMark("fw-no-own-lists", "shown")
        }
        ListCard(g.lists, bare: true, lineStart: Gap.m, lineEnd: Gap.m) { l in row(l) }
        ListCard(g.rules, bare: true, lineStart: Gap.m, lineEnd: Gap.m) { r in ruleRow(r) }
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
        .padding(.top, Gap.xxs).padding(.leading, Gap.m)
        .testMark("fw-custom", (g.lists.map { "list:\($0.id)" } + g.rules.map { "rule:\($0.id)" }).joined(separator: "|"))
    }

    private func row(_ l: FwList) -> some View {
        let name = FirewallLists.name(l)
        let detail = [FirewallLists.detail(l, signedIn: signedIn), FirewallLists.added(l)].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
        let names = model.hasLists && FirewallAsk.namesOffered(l)
        let canExport = model.hasLists && (!l.builtin || l.available) && !FirewallLists.isGeography(l)
        // A geography list, an allow list and a list with no data offer no Ask.
        let offersAsk = model.hasLists && FirewallAsk.offersAsk(l)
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
                Text(detail).font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.tail)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if names || canExport {
                moreMenu(label: FirewallText.listMenu(name), frame: "firewall-list-menu:\(l.id)") {
                    if names { Button(FirewallText.showNames) { showNames(l) } }
                    if canExport { Button(FirewallText.export) { export(l) } }
                    if canExport && !l.builtin { Button(FirewallText.removeList) { askRemove(l) } }
                }
            }
            askColumn(offersAsk) {
                FirewallSwitch(on: ask, enabled: !model.busy && l.on, label: "\(FirewallAsk.askCaption) \(name)") { new in
                    setAsk(FirewallAsk.listKey(l.id), name: name, category: l.category, on: new)
                }
            }
            blockColumn(true, caption: FirewallText.action(l.allows ? "allow" : "block")) {
                FirewallSwitch(on: l.on, enabled: !model.busy,
                               label: "\(FirewallText.action(l.allows ? "allow" : "block")) \(name)") { on in
                    Task { await model.setList(l.id, on: on) }
                }
                .recordFrame("firewall-list:\(l.id)")
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .rowCard(interactive: false)
        .testMark("fw-list-row:\(l.id)", "\(name)|\(detail)")
        .testMark("fw-ask:list:\(l.id)", offersAsk ? (ask ? "on" : "off") : "none")
    }

    /// One rule of the person's with its Ask switch; an allow rule blocks nothing and offers none.
    private func ruleRow(_ r: FwRule) -> some View {
        let offersAsk = model.hasLists && FirewallAsk.offersAsk(r)
        let ask = offersAsk && model.askOn(rule: r)
        let value = FirewallText.value(r)
        return FirewallRuleRow(model: model, rule: r, ask: offersAsk ? AnyView(
            FirewallSwitch(on: ask, enabled: !model.busy && !r.off, label: "\(FirewallAsk.askCaption) \(value)") { new in
                setAsk(FirewallAsk.ruleKey(r.id), name: value, category: "custom", on: new)
            }) : nil)
        .testMark("fw-ask:rule:\(r.id)", offersAsk ? (ask ? "on" : "off") : "none")
    }

    /// A group whose rows can ask: one that holds a list or rule that offers Ask.
    private func offersAsk(_ g: FwListGroup) -> Bool { model.hasLists && FirewallAsk.offersAsk(g) }

    /// The Ask switch with its caption, or the gap it leaves when the row offers no Ask.
    @ViewBuilder private func askColumn<S: View>(_ shown: Bool, @ViewBuilder _ sw: @escaping () -> S) -> some View {
        if shown {
            FirewallSwitchColumn(caption: FirewallAsk.askCaption, width: FirewallColumns.ask, content: sw)
        } else {
            Color.clear.frame(width: FirewallColumns.ask, height: 1)
        }
    }

    /// The block switch with its caption, or its gap.
    @ViewBuilder private func blockColumn<S: View>(_ shown: Bool, caption: String, @ViewBuilder _ sw: @escaping () -> S) -> some View {
        if shown {
            FirewallSwitchColumn(caption: caption, width: FirewallColumns.block, content: sw)
        } else {
            Color.clear.frame(width: FirewallColumns.block, height: 1)
        }
    }

    /// A group's Ask: on (from off or mixed) asks first outside Content, then sets the category and drops the own
    /// choices of its lists and rules; off never asks.
    private func setGroupAsk(_ g: FwListGroup, on: Bool) {
        if on && FirewallAsk.needsWarning(category: g.category) {
            askWarning(FirewallAskRequest(key: FirewallAsk.categoryKey(g.category), name: g.heading, category: g.category))
        } else {
            model.setGroupAsk(category: g.category, on: on)
        }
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
                    .accessibilityAddTraits(.isHeader)
                    .fixedSize(horizontal: false, vertical: true)
                Text(text).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                DialogButtons {
                    Button(FirewallText.cancel) { close() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .disabled(model.busy)
                        .recordFrame("firewall-remove-list-cancel")
                } main: {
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

/// The head of a category in the card: open, its lower corners are square, as its lists stand below it.
private struct FirewallCategoryHead<Head: View>: View {
    let open: Bool
    @ViewBuilder var head: Head
    @Environment(\.cardPlace) private var place

    var body: some View { head.environment(\.cardPlace, open ? place?.opened : place) }
}
