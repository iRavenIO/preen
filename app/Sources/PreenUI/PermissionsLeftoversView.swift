import SwiftUI
import PreenKit

/// The group "Leftover permissions" of the Permissions filter, and "Command line tools" under it. Both are read
/// only: a row opens a page of System Settings and says what to do there. Nothing here resets or removes anything.
struct LeftoverGroupsView: View {
    let model: PermissionsModel

    var body: some View {
        if model.showsLeftovers {
            leftovers
            if !model.toolRows.isEmpty { tools }
        }
    }

    @ViewBuilder private var leftovers: some View {
        SectionTitle(title: PermissionsText.leftoversTitle, count: model.leftoverRows.count, detail: PermissionsText.leftoversDetail)
            .padding(.top, Gap.m)
        if let why = model.leftoversReasonText {
            // No rows, only the reason: a list that could not be made is never shown as an empty one.
            ReasonLine(text: why, tier: .caution)
        } else if model.leftoverRows.isEmpty, model.leftoversUnknownLine == nil {
            Text(PermissionsText.leftoversNone).font(Typo.caption).foregroundStyle(Palette.secondary)
        }
        ForEach(model.leftoverSections) { section in
            VStack(alignment: .leading, spacing: Gap.xs) {
                HStack(spacing: Gap.s) {
                    Text(PermissionsText.shown(section.title).shownName).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    Text(PermissionsText.apps(Set(section.rows.map(\.client)).count)).font(Typo.caption).foregroundStyle(Palette.secondary)
                }
                .padding(.top, Gap.xs)
                .accessibilityAddTraits(.isHeader)
                ListCard(section.rows) { LeftoverGrantRow(model: model, row: $0) }
            }
        }
        if let line = model.leftoversUnknownLine {
            Text(line).font(Typo.caption).foregroundStyle(Palette.tertiary).fixedSize(horizontal: false, vertical: true)
                .accessibilityIdentifier("leftovers-unknown")
        }
    }

    @ViewBuilder private var tools: some View {
        SectionTitle(title: PermissionsText.toolsTitle, count: model.toolRows.count, detail: PermissionsText.toolsDetail)
            .padding(.top, Gap.m)
        ListCard(model.toolRows) { LeftoverGrantRow(model: model, row: $0) }
    }
}

/// One leftover grant: the permission, the client, its state, what to do in System Settings, and the button.
/// A program is named by the last part of its path, with the whole path in small text.
struct LeftoverGrantRow: View {
    let model: PermissionsModel
    let row: PermRowBody

    var body: some View {
        let kind = model.kind(of: row)
        let permission = PermissionsText.shown(row.plain)
        HStack(alignment: .top, spacing: Gap.m) {
            VStack(alignment: .leading, spacing: Gap.xxs) {
                Text(permission.shownName).font(Typo.caption).foregroundStyle(Palette.secondary)
                if kind == .tool {
                    Text(PermissionsText.toolName(row.client)).font(Typo.rowTitle).foregroundStyle(Palette.text)
                        .lineLimit(1).truncationMode(.middle)
                    Text(row.client.shownPath).font(Typo.path).foregroundStyle(Palette.tertiary)
                        .lineLimit(1).truncationMode(.middle).help(row.client.shownPath).textSelection(.enabled)
                } else {
                    Text((row.app.isEmpty ? row.client : row.app).shownName).font(Typo.rowTitle).foregroundStyle(Palette.text)
                        .lineLimit(1).truncationMode(.middle)
                }
                Text(guidance(kind, permission)).font(Typo.small).foregroundStyle(Palette.tertiary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: Gap.s)
            if row.state != "has-settings" { PermissionStateChip(state: row.state) }
            PaneButton(pane: pane(kind), about: paneName(kind, permission), frameName: "leftover-pane:\(row.id)")
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.cozy)
        .rowCard(interactive: false)
        .recordFrame("leftover-row:\(row.id)")
    }

    /// The page the button opens. A system extension opens Login Items and Extensions, a VPN the VPN page.
    private func pane(_ kind: LeftoverKind) -> String {
        switch kind {
        case .systemExtension: "extensions"
        case .vpn: "vpn"
        default: row.pane.isEmpty ? "privacy" : row.pane
        }
    }

    private func paneName(_ kind: LeftoverKind, _ permission: String) -> String {
        switch kind {
        case .systemExtension: "Login Items and Extensions"
        case .vpn: "VPN"
        default: permission
        }
    }

    private func guidance(_ kind: LeftoverKind, _ permission: String) -> String {
        switch kind {
        case .tool:
            return PermissionsText.toolGuidance(tool: PermissionsText.toolName(row.client), pane: permission, missing: row.tool == "missing")
        case .systemExtension: return PermissionsText.extensionGuidance
        case .vpn: return PermissionsText.vpnGuidance
        case .bundle: return PermissionsText.bundleGuidance(pane: permission)
        }
    }
}

/// In the Leftovers filter: one read-only card that says how many leftover grants there are and leads to the
/// Permissions filter, where they are listed. The Leftovers filter does no action of its own for them.
struct LeftoverPermissionsLink: View {
    let model: PermissionsModel
    var show: () -> Void

    var body: some View {
        Group {
            if model.showsLeftovers {
                HStack(alignment: .center, spacing: Gap.m) {
                    VStack(alignment: .leading, spacing: Gap.xxs) {
                        Text(PermissionsText.leftoversTitle).font(Typo.rowTitle).foregroundStyle(Palette.text)
                        Text(line).font(Typo.caption).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                    }
                    Spacer(minLength: Gap.s)
                    Button(PermissionsText.openPermissions, action: show).buttonStyle(ChipButtonStyle())
                        .recordFrame("leftover-permissions-link")
                }
                .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
                .padding(.horizontal, Metrics.pageEdge)
            }
        }
        .task { await model.loadIfNeeded() }
    }

    private var line: String {
        if let why = model.leftoversReasonText { return why }
        if model.leftoverRows.isEmpty, let unknown = model.leftoversUnknownLine { return unknown }
        if model.leftoverRows.isEmpty { return PermissionsText.leftoversNone }
        let n = model.leftoverCount
        return "\(PermissionsText.grants(n)) of apps and tools that are no longer on this Mac. \(n == 1 ? "It is" : "They are") listed under Permissions."
    }
}
