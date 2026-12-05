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
            if let line = model.listsLine {
                Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("fw-lists-line", line)
            }
        }
        .testMark("fw-list-groups", groups.map(\.heading).joined(separator: "|"))
        .testMark("fw-open-groups", groups.filter { model.isOpen($0.category) }.map(\.category).joined(separator: "|"))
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
                    Spacer(minLength: Gap.m)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .accessibilityValue(open ? FirewallText.opened : FirewallText.closed)
            .recordFrame("firewall-category-row:\(g.category)")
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
        ForEach(g.rules) { r in FirewallRuleRow(model: model, rule: r) }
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
        return HStack(spacing: Gap.m) {
            VStack(alignment: .leading, spacing: 2) {
                Text(name).font(Typo.rowTitle).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.tail)
                Text(detail).font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.tail)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if model.hasLists && (!l.builtin || l.available) && !FirewallLists.isGeography(l) {
                let dots = Image(systemName: "ellipsis").font(Typo.body).foregroundStyle(Palette.secondary)
                    .frame(width: 24, height: 24).contentShape(Rectangle())
                Group {
                    if staticRender {
                        dots
                    } else {
                        Menu {
                            Button(FirewallText.export) { export(l) }
                            if !l.builtin { Button(FirewallText.removeList) { askRemove(l) } }
                        } label: { dots }
                        .menuStyle(.borderlessButton)
                        .menuIndicator(.hidden)
                    }
                }
                .fixedSize()
                .disabled(model.busy)
                .accessibilityLabel(FirewallText.listMenu(name))
                .recordFrame("firewall-list-menu:\(l.id)")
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
