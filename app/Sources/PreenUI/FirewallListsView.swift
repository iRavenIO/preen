import AppKit
import SwiftUI
import PreenKit

/// The Lists section of the Firewall screen (design 17.5): one group per category with its count and its switch,
/// one calm row per list with its switch and its menu. An engine without `firewall-lists` shows the lists and their
/// switches only.
struct FirewallListsView: View {
    let model: FirewallModel
    let state: FwState
    /// Opens the Add List sheet.
    let addList: () -> Void
    /// Asks to remove one own list.
    let askRemove: (FwList) -> Void
    @Environment(\.staticRender) private var staticRender

    private var groups: [FwListGroup] {
        FirewallLists.groups(of: state.lists).filter { model.hasLists || !$0.lists.isEmpty }
    }

    var body: some View {
        let groups = self.groups
        VStack(alignment: .leading, spacing: Gap.m) {
            SectionTitle(title: FirewallText.listsSection)
            ForEach(groups) { g in group(g) }
            if let line = model.listsLine {
                Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("fw-lists-line", line)
            }
        }
        .testMark("fw-list-groups", groups.map(\.heading).joined(separator: "|"))
    }

    private func group(_ g: FwListGroup) -> some View {
        let canSwitch = model.hasLists && g.lists.contains(where: \.available)
        return VStack(alignment: .leading, spacing: Gap.xs) {
            HStack(alignment: .center, spacing: Gap.m) {
                Text(g.heading).font(Typo.heading).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                if !g.lists.isEmpty {
                    Text(FirewallLists.categoryCount(g)).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .monospacedDigit()
                }
                Spacer(minLength: Gap.m)
                if model.hasLists && g.category == "custom" {
                    Button(action: addList) { Text(FirewallText.addList) }
                        .buttonStyle(ChipButtonStyle())
                        .disabled(model.busy)
                        .recordFrame("firewall-add-list")
                }
                if canSwitch {
                    let on = FirewallLists.categoryOn(g)
                    FirewallSwitch(on: on, enabled: !model.busy, label: g.heading) { new in
                        Task { await model.setCategory(g.category, on: new) }
                    }
                    .testMark("fw-category:\(g.category)", on ? "on" : "off")
                }
            }
            if g.lists.isEmpty {
                Text(FirewallText.noOwnLists).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .testMark("fw-no-own-lists", "shown")
            }
            ForEach(g.lists) { l in row(l) }
        }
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
            if model.hasLists && (!l.builtin || l.available) {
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
